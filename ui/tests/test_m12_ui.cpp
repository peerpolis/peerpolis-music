// UI Milestone 12 offscreen QML tests.
#include "stub_core_bridge.h"

#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

void collect(QQuickItem* root, const QString& name, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collect(child, name, out);
}

QList<QQuickItem*> findItems(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collect(root, name, out);
    return out;
}

QStringList renderedTexts(QQuickItem* root) {
    QStringList out;
    if (root == nullptr) return out;
    if (root->metaObject()->indexOfProperty("text") >= 0) {
        const QString text = root->property("text").toString();
        if (!text.isEmpty()) out.append(text);
    }
    for (QQuickItem* child : root->childItems()) out.append(renderedTexts(child));
    return out;
}

void verifyNoWarnings(const QList<QQmlError>& warnings) {
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

class Harness {
public:
    Harness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }
    void expose(QObject* bridge, QObject* ctrl) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), ctrl);
    }
    std::unique_ptr<QQmlComponent> comp(const QString& name) {
        auto c = std::make_unique<QQmlComponent>(&engine);
        c->loadFromModule(QStringLiteral("PeerPolis.Music"), name);
        return c;
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host() { window.resize(960, 720); window.show(); }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    void attach(QQuickItem* item) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(960, 720));
    }
    QQuickWindow window;
};

} // namespace

class TestM12Ui : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void albumOfflineProgressAndScopeState();
    void trackRowNowPlayingAndDownloadBadge();
    void trackRowReactiveNowPlaying();
    void playerBarBufferAndTransfersButton();
    void m18WiredSurfacesLoad();
    void tooltipDefaults();
};

void TestM12Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM12Ui::albumOfflineProgressAndScopeState() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    auto component = harness.comp(QStringLiteral("AlbumView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(20);

    view->setProperty("albumMbid", QStringLiteral("alb-1"));
    QVariantMap progress;
    progress.insert(QStringLiteral("scope_key"), QStringLiteral("album:alb-1"));
    progress.insert(QStringLiteral("scope_state"), QStringLiteral("downloading"));
    progress.insert(QStringLiteral("progress_text"), QStringLiteral("4/12 • 38%"));
    progress.insert(QStringLiteral("percent"), 38);
    progress.insert(QStringLiteral("tracks"), QVariantList{});
    view->setProperty("offlineProgress", progress);
    view->setProperty("pinnedScopeTracks", QVariantMap{});
    QTest::qWait(20);

    const auto buttons = findItems(view.get(), QStringLiteral("albumPinButton"));
    QCOMPARE(buttons.size(), 1);
    QCOMPARE(buttons.first()->property("text").toString(), QStringLiteral("Cancel Download"));
    const auto progressTexts = findItems(view.get(), QStringLiteral("offlineProgressText"));
    QCOMPARE(progressTexts.size(), 1);
    QCOMPARE(progressTexts.first()->property("text").toString(), QStringLiteral("4/12 • 38%"));
    QCOMPARE(view->property("isAlbumPinned").toBool(), false);

    // Individual/other-scope pins must not make the album look complete.
    QVariantMap pinned;
    pinned.insert(QStringLiteral("rec-1"), true);
    view->setProperty("pinnedTrackKeys", pinned);
    view->setProperty("offlineProgress", QVariant());
    QTest::qWait(10);
    QCOMPARE(view->property("isAlbumPinned").toBool(), false);

    verifyNoWarnings(harness.warnings);
}

void TestM12Ui::trackRowNowPlayingAndDownloadBadge() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    auto component = harness.comp(QStringLiteral("TrackRow"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    view->setProperty("title", QStringLiteral("One More Time"));
    view->setProperty("artistName", QStringLiteral("Daft Punk"));
    view->setProperty("forcedCurrent", true);  // M18: isCurrent is derived; forcedCurrent pins the preview state
    view->setProperty("downloadStatus", QStringLiteral("downloading"));
    view->setProperty("downloadPercent", 62);
    view->setProperty("downloadText", QStringLiteral("62%"));
    QTest::qWait(20);

    const auto indicators = findItems(view.get(), QStringLiteral("nowPlayingIndicator"));
    QCOMPARE(indicators.size(), 1);
    QCOMPARE(indicators.first()->property("visible").toBool(), true);
    QCOMPARE(indicators.first()->property("active").toBool(), true);

    const auto badges = findItems(view.get(), QStringLiteral("trackDownloadBadge"));
    QCOMPARE(badges.size(), 1);
    QCOMPARE(badges.first()->property("visible").toBool(), true);
    QVERIFY(renderedTexts(view.get()).contains(QStringLiteral("62%")));

    QVERIFY(QMetaObject::invokeMethod(view.get(), "openTrackMenu", Q_ARG(QVariant, 10), Q_ARG(QVariant, 10)));
    QTest::qWait(20);
    QObject* menu = view->findChild<QObject*>(QStringLiteral("contextMenuHelper"));
    QVERIFY(menu != nullptr);
    QVERIFY(menu->property("actions").toList().size() >= 8);

    verifyNoWarnings(harness.warnings);
}

// UI Milestone 18 regression guard: TrackRow derives isCurrent/isCurrentPaused from the
// reactive AudioController contract (currentTrackRevision + nowPlayingActive + paused) through
// NowPlayingScope, so a playback transition re-evaluates the row binding. nowPlayingActive is
// the stop gate; paused must never be derived from !playing.
void TestM12Ui::trackRowReactiveNowPlaying() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    auto component = harness.comp(QStringLiteral("TrackRow"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    view->setProperty("title", QStringLiteral("One More Time"));
    view->setProperty("artistName", QStringLiteral("Daft Punk"));
    view->setProperty("trackKey", QStringLiteral("rec-1"));
    QTest::qWait(20);

    QVariantMap track;
    track.insert(QStringLiteral("title"), QStringLiteral("One More Time"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    track.insert(QStringLiteral("track_key"), QStringLiteral("rec-1"));
    QCOMPARE(view->property("isCurrent").toBool(), false);

    ctrl.setNowPlayingTrack(track, true, false);
    QTest::qWait(20);
    QCOMPARE(view->property("isCurrent").toBool(), true);
    QCOMPARE(view->property("isCurrentPaused").toBool(), false);
    auto indicators = findItems(view.get(), QStringLiteral("nowPlayingIndicator"));
    QCOMPARE(indicators.size(), 1);
    QCOMPARE(indicators.first()->property("visible").toBool(), true);
    QCOMPARE(indicators.first()->property("paused").toBool(), false);

    // Pause keeps the row current but shows the static indicator.
    ctrl.setNowPlayingTrack(track, true, true);
    QTest::qWait(20);
    QCOMPARE(view->property("isCurrent").toBool(), true);
    QCOMPARE(view->property("isCurrentPaused").toBool(), true);
    QCOMPARE(indicators.first()->property("paused").toBool(), true);

    // Advancing to a different track moves the highlight off this row.
    QVariantMap other = track;
    other.insert(QStringLiteral("track_key"), QStringLiteral("rec-2"));
    other.insert(QStringLiteral("title"), QStringLiteral("Aerodynamic"));
    ctrl.setNowPlayingTrack(other, true, false);
    QTest::qWait(20);
    QCOMPARE(view->property("isCurrent").toBool(), false);
    QCOMPARE(view->property("isCurrentPaused").toBool(), false);
    QCOMPARE(indicators.first()->property("visible").toBool(), false);

    // Stop clears the highlight (nowPlayingActive gate) while the track stays retained.
    ctrl.setNowPlayingTrack(track, false, false);
    QTest::qWait(20);
    QCOMPARE(view->property("isCurrent").toBool(), false);

    // Play restores the highlight for the retained track.
    ctrl.setNowPlayingTrack(track, true, false);
    QTest::qWait(20);
    QCOMPARE(view->property("isCurrent").toBool(), true);
    QCOMPARE(indicators.first()->property("visible").toBool(), true);

    verifyNoWarnings(harness.warnings);
}

void TestM12Ui::playerBarBufferAndTransfersButton() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    ctrl.isBuffering = true;
    ctrl.bufferStatusText = QStringLiteral("Buffering 64% • 2.4 MiB/s");
    ctrl.activeDownloadsCount = 2;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(30);

    const auto buttons = findItems(view.get(), QStringLiteral("transfersButton"));
    QCOMPARE(buttons.size(), 1);
    const auto labels = findItems(view.get(), QStringLiteral("bufferStatusLabel"));
    QCOMPARE(labels.size(), 1);
    QCOMPARE(labels.first()->property("text").toString(), QStringLiteral("Buffering 64% • 2.4 MiB/s"));

    verifyNoWarnings(harness.warnings);
}

// UI Milestone 18: every wired row surface must still instantiate cleanly with the reactive
// scope embedded (LibraryView liked + playlist rows, ChannelsView inline rows, PartyView
// collaborative queue, QueuePanel manual/up-next rows, Album/Artist TrackRow delegates).
void TestM12Ui::m18WiredSurfacesLoad() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    // Publish one active track and populate both queue models before the views load so the
    // delegate-embedded NowPlayingScope instances are actually materialized.
    QVariantMap track;
    track.insert(QStringLiteral("title"), QStringLiteral("One More Time"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    track.insert(QStringLiteral("track_key"), QStringLiteral("rec-1"));
    ctrl.setNowPlayingTrack(track, true, false);
    ctrl.setManualQueue(QVariantList{track});
    ctrl.setUpNext(QVariantList{track});
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    const QStringList surfaces = {
        QStringLiteral("LibraryView"),
        QStringLiteral("ChannelsView"),
        QStringLiteral("PartyView"),
        QStringLiteral("QueuePanel"),
        QStringLiteral("AlbumView"),
        QStringLiteral("ArtistView"),
    };
    for (const QString& name : surfaces) {
        auto component = harness.comp(name);
        QVERIFY2(component->status() == QQmlComponent::Ready,
                 qPrintable(QStringLiteral("%1: %2").arg(name, component->errorString())));
        QScopedPointer<QObject> object(component->create(harness.engine.rootContext()));
        QVERIFY2(object != nullptr, qPrintable(name));
        if (auto* item = qobject_cast<QQuickItem*>(object.data())) {
            host.attach(item);
        }
        QTest::qWait(10);
    }
    verifyNoWarnings(harness.warnings);
}

void TestM12Ui::tooltipDefaults() {
    Harness harness;
    auto component = harness.comp(QStringLiteral("HoverToolTip"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> object(component->create(harness.engine.rootContext()));
    QVERIFY(object != nullptr);
    QCOMPARE(object->property("delay").toInt(), 500);
    QCOMPARE(object->property("maxWidth").toInt(), 320);
    object->setProperty("text", QStringLiteral("Play / Pause"));
    object->setProperty("shortcut", QStringLiteral("Space"));
    QCOMPARE(object->property("text").toString(), QStringLiteral("Play / Pause"));
    verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM12Ui)
#include "test_m12_ui.moc"
