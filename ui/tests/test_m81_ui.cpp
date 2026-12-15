// UI Milestone 81 offscreen tests: fullscreen karaoke lyrics.
//
// Covers open/close and Escape, click-to-seek, plain/instrumental/error/idle
// states, explicit-only retry, reduced motion, high contrast, chrome idle and
// the screen-reader announcement throttle. It also proves that opening the
// surface never issues a core call (no background lyrics fetch).

#include "platform_accessibility.h"
#include "stub_core_bridge.h"

#include <QGuiApplication>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlEngine>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QStyleHints>
#include <QtTest/QtTest>

#if QT_VERSION >= QT_VERSION_CHECK(6, 10, 0)
#include <QAccessibilityHints>
#endif

#include <memory>

namespace {

class Harness {
public:
    Harness()
    {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }
    void expose(QObject* bridge, QObject* ctrl)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), ctrl);
    }
    std::unique_ptr<QQmlComponent> comp(const QString& name)
    {
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), name);
        return component;
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

QVariantMap makeLyricLine(qint64 timestampMs, const QString& text)
{
    QVariantMap line;
    line.insert(QStringLiteral("timestamp_ms"), timestampMs);
    line.insert(QStringLiteral("text"), text);
    return line;
}

QVariantList syncedFixture()
{
    return QVariantList{
        makeLyricLine(2000, QStringLiteral("Line one")),
        makeLyricLine(3000, QStringLiteral("")),
        makeLyricLine(4000, QStringLiteral("Line two")),
        makeLyricLine(20000, QStringLiteral("Line three")),
    };
}

QVariantMap makeTrack()
{
    QVariantMap track;
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-1"));
    track.insert(QStringLiteral("title"), QStringLiteral("One More Time"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    track.insert(QStringLiteral("duration_ms"), 200000);
    return track;
}

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    if (!root) return nullptr;
    if (root->objectName() == name) return root;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* found = findVisualByName(child, name)) return found;
    }
    return nullptr;
}

QQuickItem* findItem(QObject* root, const QString& name)
{
    auto* window = qobject_cast<QQuickWindow*>(root);
    if (window) return findVisualByName(window->contentItem(), name);
    auto* item = qobject_cast<QQuickItem*>(root);
    return item ? findVisualByName(item, name) : nullptr;
}

QQuickItem* findVisibleLineIn(QQuickItem* root, const QString& text)
{
    if (!root) return nullptr;
    if (root->objectName() == QStringLiteral("fullscreenLyricsLine")
            && root->isVisible()
            && root->property("text").toString() == text) {
        return root;
    }
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* found = findVisibleLineIn(child, text)) return found;
    }
    return nullptr;
}

QQuickItem* findVisibleLine(QQuickWindow* window, const QString& text)
{
    return window ? findVisibleLineIn(window->contentItem(), text) : nullptr;
}

QPoint centerOf(QQuickItem* item)
{
    if (!item) return QPoint();
    const QPointF scene = item->mapToScene(QPointF(item->width() / 2.0, item->height() / 2.0));
    return scene.toPoint();
}

void verifyNoWarnings(const QList<QQmlError>& warnings)
{
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

class LyricsSurface {
public:
    bool create(Harness& harness)
    {
        auto component = harness.comp(QStringLiteral("FullscreenLyrics"));
        if (component->status() != QQmlComponent::Ready) {
            qWarning() << component->errorString();
            return false;
        }
        root.reset(component->create(harness.engine.rootContext()));
        window = qobject_cast<QQuickWindow*>(root.get());
        return window != nullptr;
    }
    QVariant property(const char* name) const
    {
        return root ? root->property(name) : QVariant();
    }
    bool invoke(const char* method)
    {
        return root && QMetaObject::invokeMethod(root.get(), method);
    }
    std::unique_ptr<QObject> root;
    QQuickWindow* window = nullptr;
};

} // namespace

class TestM81Ui : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void openCloseEscapeAndNoFetch();
    void escapeInMainWindowClosesFullscreenLyrics();
    void clickLineSeeks();
    void plainInstrumentalAndErrorStates();
    void idleLoadAndProviderDisabled();
    void reducedMotionHighContrastAndFontScale();
    void chromeIdleHidesChrome();
    void announcementsFollowActiveLine();
    void platformAccessibilityAdapter();
};

void TestM81Ui::initTestCase()
{
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM81Ui::openCloseEscapeAndNoFetch()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    ctrl.currentTrack = makeTrack();
    ctrl.hasCurrentTrack = true;
    ctrl.durationMs = 200000;
    ctrl.setLyricsFixture(QStringLiteral("synced"), syncedFixture(), QString(), false);
    ctrl.setActiveLyricIndex(0);

    LyricsSurface surface;
    QVERIFY(surface.create(harness));
    QVERIFY(!surface.window->isVisible());
    // Opening the surface cannot produce a core call: the controller owns fetch.
    QVERIFY(bridge.calls().isEmpty());

    QVERIFY(surface.invoke("requestOpen"));
    QTest::qWait(40);
    QVERIFY(surface.window->isVisible());
    QVERIFY(bridge.calls().isEmpty());

    QTest::keyClick(surface.window, Qt::Key_Escape);
    QTest::qWait(40);
    QVERIFY(!surface.window->isVisible());
    QVERIFY(bridge.calls().isEmpty());

    QVERIFY(surface.invoke("requestOpen"));
    QTest::qWait(40);
    QVERIFY(surface.window->isVisible());
    QVERIFY(QTest::qWaitForWindowActive(surface.window, 2000));
    QTest::keyClick(surface.window, Qt::Key_F11);
    QTest::qWait(40);
    QVERIFY(!surface.window->isVisible());
    QVERIFY(bridge.calls().isEmpty());
    verifyNoWarnings(harness.warnings);
}

void TestM81Ui::escapeInMainWindowClosesFullscreenLyrics()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    ctrl.currentTrack = makeTrack();
    ctrl.hasCurrentTrack = true;
    ctrl.durationMs = 200000;
    ctrl.setLyricsFixture(QStringLiteral("synced"), syncedFixture(), QString(), false);
    ctrl.setActiveLyricIndex(0);

    auto component = harness.comp(QStringLiteral("Main"));
    QVERIFY2(component->status() == QQmlComponent::Ready,
             qPrintable(component->errorString()));
    std::unique_ptr<QObject> root(component->create(harness.engine.rootContext()));
    QVERIFY(root != nullptr);
    auto* mainWindow = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(mainWindow != nullptr);
    mainWindow->show();
    QVERIFY(QTest::qWaitForWindowActive(mainWindow, 2000));

    QQuickWindow* lyricsWindow = qobject_cast<QQuickWindow*>(
        mainWindow->findChild<QObject*>(QStringLiteral("fullscreenLyricsWindow")));
    if (!lyricsWindow) {
        for (QWindow* w : QGuiApplication::allWindows()) {
            if (w->objectName() == QStringLiteral("fullscreenLyricsWindow")) {
                lyricsWindow = qobject_cast<QQuickWindow*>(w);
                break;
            }
        }
    }
    QVERIFY(lyricsWindow != nullptr);
    QVERIFY(!lyricsWindow->isVisible());

    QVERIFY(QMetaObject::invokeMethod(mainWindow, "toggleFullscreenLyrics"));
    QTest::qWait(40);
    QVERIFY(lyricsWindow->isVisible());

    // Wayland may ignore the lyrics window's requestActivate(); keyboard focus
    // therefore stays on the main window while the lyrics cover the screen.
    mainWindow->requestActivate();
    QVERIFY(QTest::qWaitForWindowActive(mainWindow, 2000));
    QTest::keyClick(mainWindow, Qt::Key_Escape);
    QTest::qWait(40);
    QVERIFY(!lyricsWindow->isVisible());
    verifyNoWarnings(harness.warnings);
}

void TestM81Ui::clickLineSeeks()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    ctrl.currentTrack = makeTrack();
    ctrl.hasCurrentTrack = true;
    ctrl.durationMs = 200000;
    ctrl.setLyricsFixture(QStringLiteral("synced"), syncedFixture(), QString(), false);
    ctrl.setActiveLyricIndex(0);

    LyricsSurface surface;
    QVERIFY(surface.create(harness));
    surface.root->setProperty("chromeIdleMs", 60000);
    QVERIFY(surface.invoke("requestOpen"));
    QTest::qWait(60);
    QVERIFY(QTest::qWaitForWindowActive(surface.window, 2000));

    QQuickItem* line = findVisibleLine(surface.window, QStringLiteral("Line two"));
    QVERIFY(line != nullptr);
    const QPoint center = centerOf(line);
    QVERIFY(surface.window->geometry().contains(center));
    QTest::mouseClick(surface.window, Qt::LeftButton, Qt::NoModifier, center);
    QTest::qWait(30);
    QCOMPARE(ctrl.seekToLyricCalls, 1);
    QCOMPARE(ctrl.lastLyricIndex, 2);

    // Keyboard path: select the third line and activate it.
    QQuickItem* list = findItem(surface.window, QStringLiteral("fullscreenLyricsList"));
    QVERIFY(list != nullptr);
    list->setProperty("currentIndex", 3);
    QVERIFY(surface.invoke("seekToSelectedLine"));
    QTest::qWait(20);
    QCOMPARE(ctrl.seekToLyricCalls, 2);
    QCOMPARE(ctrl.lastLyricIndex, 3);

    // Gap markers cannot become the selection target: moving up from line two
    // (index 2) skips the empty spacer entry (index 1) and lands on index 0.
    list->setProperty("currentIndex", 2);
    QVERIFY(QMetaObject::invokeMethod(surface.root.get(), "moveSelection",
                                      Q_ARG(QVariant, -1)));
    QCOMPARE(list->property("currentIndex").toInt(), 0);
    QTest::qWait(10);
    QVERIFY(bridge.calls().isEmpty());
    verifyNoWarnings(harness.warnings);
}

void TestM81Ui::plainInstrumentalAndErrorStates()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    ctrl.currentTrack = makeTrack();
    ctrl.hasCurrentTrack = true;

    LyricsSurface surface;
    QVERIFY(surface.create(harness));
    QVERIFY(surface.invoke("requestOpen"));
    QTest::qWait(30);

    ctrl.setLyricsFixture(QStringLiteral("plain"), QVariantList(),
                          QStringLiteral("Line one\nLine two"), false);
    QTest::qWait(20);
    QCOMPARE(surface.property("plain").toBool(), true);
    QCOMPARE(surface.property("synced").toBool(), false);
    QQuickItem* plainScroll = findItem(surface.window, QStringLiteral("fullscreenLyricsPlainScroll"));
    QVERIFY(plainScroll != nullptr);
    QVERIFY(plainScroll->isVisible());

    ctrl.setLyricsFixture(QStringLiteral("instrumental"), QVariantList(), QString(), true);
    QTest::qWait(20);
    QCOMPARE(surface.property("instrumental").toBool(), true);
    QCOMPARE(surface.property("stateTitle").toString(), QStringLiteral("Instrumental track"));

    ctrl.setLyricsFixture(QStringLiteral("not_found"), QVariantList(), QString(), false);
    QTest::qWait(20);
    QCOMPARE(surface.property("notFound").toBool(), true);
    QQuickItem* retry = findItem(surface.window, QStringLiteral("fullscreenLyricsRetryButton"));
    QVERIFY(retry != nullptr);
    QVERIFY(retry->isVisible());
    QMetaObject::invokeMethod(retry, "clicked");
    QTest::qWait(20);
    QCOMPARE(ctrl.reloadLyricsCalls, 1);

    ctrl.setLyricsFixture(QStringLiteral("unavailable"), QVariantList(), QString(), false,
                          QStringLiteral("lyrics_unavailable"));
    QTest::qWait(20);
    QCOMPARE(surface.property("unavailable").toBool(), true);
    QCOMPARE(surface.property("stateTitle").toString(), QStringLiteral("Couldn't load lyrics"));
    QCOMPARE(retry->isVisible(), true);

    surface.root->setProperty("offline", true);
    QTest::qWait(20);
    QCOMPARE(surface.property("stateTitle").toString(), QStringLiteral("Lyrics unavailable offline"));

    // An explicit retry is the only thing that can fetch again.
    QMetaObject::invokeMethod(retry, "clicked");
    QTest::qWait(20);
    QCOMPARE(ctrl.reloadLyricsCalls, 2);
    QVERIFY(bridge.calls().isEmpty());
    verifyNoWarnings(harness.warnings);
}

void TestM81Ui::idleLoadAndProviderDisabled()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    ctrl.currentTrack = makeTrack();
    ctrl.hasCurrentTrack = true;
    ctrl.setLyricsFixture(QStringLiteral("idle"), QVariantList(), QString(), false);

    LyricsSurface surface;
    QVERIFY(surface.create(harness));
    QVERIFY(surface.invoke("requestOpen"));
    QTest::qWait(30);

    QQuickItem* load = findItem(surface.window, QStringLiteral("fullscreenLyricsLoadButton"));
    QVERIFY(load != nullptr);
    QVERIFY(load->isVisible());
    QMetaObject::invokeMethod(load, "clicked");
    QTest::qWait(20);
    QCOMPARE(ctrl.reloadLyricsCalls, 1);

    QSignalSpy settingsSpy(surface.root.get(), SIGNAL(openSettingsRequested()));
    ctrl.setLyricsFixture(QStringLiteral("unavailable"), QVariantList(), QString(), false,
                          QStringLiteral("lyrics_provider_disabled"));
    QTest::qWait(20);
    QCOMPARE(surface.property("providerDisabled").toBool(), true);
    QQuickItem* openSettings = findItem(surface.window, QStringLiteral("fullscreenLyricsOpenSettingsButton"));
    QQuickItem* retry = findItem(surface.window, QStringLiteral("fullscreenLyricsRetryButton"));
    QVERIFY(openSettings != nullptr);
    QVERIFY(openSettings->isVisible());
    QVERIFY(retry != nullptr);
    QVERIFY(!retry->isVisible());
    QMetaObject::invokeMethod(openSettings, "clicked");
    QTest::qWait(20);
    QCOMPARE(settingsSpy.count(), 1);

    // A track with no current track renders the no_track state instead of asking.
    ctrl.currentTrack = QVariantMap();
    ctrl.hasCurrentTrack = false;
    ctrl.setLyricsFixture(QStringLiteral("idle"), QVariantList(), QString(), false);
    QTest::qWait(20);
    QCOMPARE(surface.property("noTrack").toBool(), true);
    QCOMPARE(surface.property("stateTitle").toString(), QStringLiteral("Nothing playing"));
    QCOMPARE(ctrl.reloadLyricsCalls, 1);
    verifyNoWarnings(harness.warnings);
}

void TestM81Ui::reducedMotionHighContrastAndFontScale()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    ctrl.currentTrack = makeTrack();
    ctrl.hasCurrentTrack = true;
    ctrl.setLyricsFixture(QStringLiteral("synced"), syncedFixture(), QString(), false);

    LyricsSurface surface;
    QVERIFY(surface.create(harness));
    QVERIFY(surface.invoke("requestOpen"));
    QTest::qWait(30);

    QCOMPARE(surface.property("animationsEnabled").toBool(), true);
    surface.root->setProperty("reduceMotion", true);
    QTest::qWait(20);
    QCOMPARE(surface.property("animationsEnabled").toBool(), false);
    QCOMPARE(surface.property("reduceMotion").toBool(), true);

    surface.root->setProperty("highContrast", true);
    QTest::qWait(20);
    QQuickItem* artwork = findItem(surface.window, QStringLiteral("fullscreenLyricsArtwork"));
    QQuickItem* scrim = findItem(surface.window, QStringLiteral("fullscreenLyricsScrim"));
    QVERIFY(artwork != nullptr);
    QVERIFY(scrim != nullptr);
    QVERIFY(!artwork->isVisible());
    QVERIFY(!scrim->isVisible());

    // Font scale is a session-local control with bounded steps.
    const qreal initialScale = surface.property("fontScale").toReal();
    QQuickItem* increase = findItem(surface.window, QStringLiteral("fullscreenLyricsFontIncreaseButton"));
    QQuickItem* decrease = findItem(surface.window, QStringLiteral("fullscreenLyricsFontDecreaseButton"));
    QVERIFY(increase != nullptr);
    QVERIFY(decrease != nullptr);
    QMetaObject::invokeMethod(increase, "clicked");
    QTest::qWait(20);
    QVERIFY(surface.property("fontScale").toReal() > initialScale);
    QMetaObject::invokeMethod(decrease, "clicked");
    QMetaObject::invokeMethod(decrease, "clicked");
    QTest::qWait(20);
    QVERIFY(surface.property("fontScale").toReal() >= 0.8);
    verifyNoWarnings(harness.warnings);
}

void TestM81Ui::chromeIdleHidesChrome()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    ctrl.currentTrack = makeTrack();
    ctrl.hasCurrentTrack = true;
    ctrl.playing = true;
    ctrl.setLyricsFixture(QStringLiteral("synced"), syncedFixture(), QString(), false);
    emit ctrl.propertyChanged();

    LyricsSurface surface;
    QVERIFY(surface.create(harness));
    surface.root->setProperty("chromeIdleMs", 30);
    surface.root->setProperty("reduceMotion", true);
    QVERIFY(surface.invoke("requestOpen"));
    QTest::qWait(20);
    QQuickItem* topBar = findItem(surface.window, QStringLiteral("fullscreenLyricsTopBar"));
    QVERIFY(topBar != nullptr);
    QVERIFY(topBar->isVisible());
    QTRY_VERIFY_WITH_TIMEOUT(surface.property("chromeIdle").toBool(), 1000);
    QVERIFY(!topBar->isVisible());

    // Any key press restores the chrome immediately.
    QTest::keyClick(surface.window, Qt::Key_Space);
    QTest::qWait(30);
    QCOMPARE(surface.property("chromeIdle").toBool(), false);
    QVERIFY(topBar->isVisible());
    verifyNoWarnings(harness.warnings);
}

void TestM81Ui::announcementsFollowActiveLine()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    ctrl.currentTrack = makeTrack();
    ctrl.hasCurrentTrack = true;
    ctrl.durationMs = 200000;
    ctrl.setLyricsFixture(QStringLiteral("synced"), syncedFixture(), QString(), false);
    ctrl.setActiveLyricIndex(0);

    LyricsSurface surface;
    QVERIFY(surface.create(harness));
    surface.root->setProperty("announceMinIntervalMs", 0);
    QVERIFY(surface.invoke("requestOpen"));
    QTest::qWait(50);
    QVERIFY(QTest::qWaitForWindowActive(surface.window, 2000));

    ctrl.setActiveLyricIndex(2);
    QTest::qWait(400);
    QCOMPARE(surface.property("lastAnnouncement").toString(), QStringLiteral("Line two"));

    ctrl.setActiveLyricIndex(3);
    QTest::qWait(400);
    QCOMPARE(surface.property("lastAnnouncement").toString(), QStringLiteral("Line three"));

    // Reviewing a line suspends announcements so the reader is never spammed.
    QQuickItem* list = findItem(surface.window, QStringLiteral("fullscreenLyricsList"));
    QVERIFY(list != nullptr);
    QVERIFY(QMetaObject::invokeMethod(surface.root.get(), "suspendFollow"));
    ctrl.setActiveLyricIndex(0);
    QTest::qWait(400);
    QCOMPARE(surface.property("lastAnnouncement").toString(), QStringLiteral("Line three"));
    verifyNoWarnings(harness.warnings);
}

void TestM81Ui::platformAccessibilityAdapter()
{
    PlatformAccessibility adapter;
    const QString expectedSource =
#if QT_VERSION >= QT_VERSION_CHECK(6, 12, 0)
        QStringLiteral("qt-stylehints");
#elif QT_VERSION >= QT_VERSION_CHECK(6, 10, 0)
        QStringLiteral("qt-stylehints-contrast-only");
#else
        QStringLiteral("unavailable");
#endif
    QCOMPARE(adapter.source(), expectedSource);
#if QT_VERSION >= QT_VERSION_CHECK(6, 12, 0)
    const QAccessibilityHints* hints = QGuiApplication::styleHints()->accessibility();
    QVERIFY(hints != nullptr);
    QCOMPARE(adapter.reduceMotion(),
             hints->motionPreference() == Qt::MotionPreference::ReducedMotion);
    QCOMPARE(adapter.highContrast(),
             hints->contrastPreference() == Qt::ContrastPreference::HighContrast);
#endif
}

QTEST_MAIN(TestM81Ui)
#include "test_m81_ui.moc"
