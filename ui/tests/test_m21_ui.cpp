// UI Milestone 21 offscreen QML tests: buffered timeline layers, overlay text and
// no-layout-shift contract for PlayerBar. Uses the shared StubCoreBridge /
// StubAudioController doubles and a headless QQuickWindow (see test_m12_ui.cpp).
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

QQuickItem* findOne(QQuickItem* root, const QString& name) {
    const QList<QQuickItem*> items = findItems(root, name);
    if (items.size() != 1) {
        qWarning("expected exactly one '%s', found %lld",
                 qPrintable(name), static_cast<long long>(items.size()));
        return nullptr;
    }
    return items.first();
}

void verifyNoWarnings(const QList<QQmlError>& warnings) {
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

QVariantMap makeTrack() {
    QVariantMap track;
    track.insert(QStringLiteral("track_key"), QStringLiteral("rec-1"));
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-1"));
    track.insert(QStringLiteral("title"), QStringLiteral("One More Time"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    track.insert(QStringLiteral("album_mbid"), QStringLiteral("alb-1"));
    track.insert(QStringLiteral("duration_ms"), 120000);
    return track;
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
    Host() { window.resize(1200, 720); window.show(); }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    void attach(QQuickItem* item) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(1200, 84));
    }
    QQuickWindow window;
};

} // namespace

class TestM21Ui : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void bufferedRangeLayers();
    void bufferHiddenForFullUnknownAndLocal();
    void miniPlayerBufferedLayer();
    void noLayoutShiftForBufferAndOverlay();
    void bufferingTextAndAccessibility();
    void bufferHiddenWhileDragging();
};

void TestM21Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM21Ui::bufferedRangeLayers() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    ctrl.setNowPlayingTrack(makeTrack(), true, false);
    ctrl.setPlaybackProgress(30000, 120000);
    ctrl.setBufferState(QStringLiteral("partial"), 60000);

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

    QCOMPARE(view->property("bufferVisible").toBool(), true);
    QCOMPARE(view->property("bufferFraction").toDouble(), 0.5);
    QCOMPARE(view->property("bufferAheadMs").toDouble(), 30000.0);

    QQuickItem* track = findOne(view.get(), QStringLiteral("seekTrack"));
    QQuickItem* played = findOne(view.get(), QStringLiteral("seekPlayed"));
    QQuickItem* buffered = findOne(view.get(), QStringLiteral("seekBuffered"));
    QVERIFY(track != nullptr && played != nullptr && buffered != nullptr);
    QCOMPARE(buffered->isVisible(), true);
    QCOMPARE(buffered->height(), 4.0);
    const qreal trackWidth = track->width();
    QVERIFY(trackWidth > 100.0);
    QVERIFY(qAbs(played->width() - trackWidth * 0.25) <= 2.0);
    QVERIFY(qAbs(buffered->x() - (played->width() + 1.0)) <= 1.0);
    QVERIFY(qAbs(buffered->width() - (trackWidth * 0.5 - played->width() - 1.0)) <= 2.0);
    QCOMPARE(findOne(view.get(), QStringLiteral("seekSlider"))->implicitHeight(), 40.0);

    verifyNoWarnings(harness.warnings);
}

void TestM21Ui::bufferHiddenForFullUnknownAndLocal() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    ctrl.setNowPlayingTrack(makeTrack(), true, false);
    ctrl.setPlaybackProgress(30000, 120000);
    ctrl.setBufferState(QStringLiteral("full"), 120000);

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

    QQuickItem* buffered = findOne(view.get(), QStringLiteral("seekBuffered"));
    QVERIFY(buffered != nullptr);
    QCOMPARE(view->property("bufferVisible").toBool(), false);
    QCOMPARE(buffered->isVisible(), false);

    ctrl.setBufferState(QStringLiteral("unknown"), -1);
    QTest::qWait(30);
    QCOMPARE(view->property("bufferVisible").toBool(), false);
    QCOMPARE(buffered->isVisible(), false);

    ctrl.setBufferState(QStringLiteral("local"), 120000);
    QTest::qWait(30);
    QCOMPARE(view->property("bufferVisible").toBool(), false);
    QCOMPARE(buffered->isVisible(), false);

    verifyNoWarnings(harness.warnings);
}

void TestM21Ui::miniPlayerBufferedLayer() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    ctrl.setNowPlayingTrack(makeTrack(), true, false);
    ctrl.setPlaybackProgress(30000, 120000);
    ctrl.setBufferState(QStringLiteral("partial"), 60000);

    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setProperty("compactLayout", true);
    host.attach(view.get());
    QTest::qWait(30);

    QQuickItem* track = findOne(view.get(), QStringLiteral("miniSeekTrack"));
    QQuickItem* buffered = findOne(view.get(), QStringLiteral("miniSeekBuffered"));
    QQuickItem* played = findOne(view.get(), QStringLiteral("miniSeekPlayed"));
    QVERIFY(track != nullptr && buffered != nullptr && played != nullptr);
    QCOMPARE(track->height(), 2.0);
    QCOMPARE(view->implicitHeight(), 64.0);
    QCOMPARE(buffered->isVisible(), true);
    QVERIFY(qAbs(buffered->x() - track->width() * 0.25) <= 2.0);
    QVERIFY(qAbs(buffered->width() - track->width() * 0.25) <= 2.0);

    verifyNoWarnings(harness.warnings);
}

void TestM21Ui::noLayoutShiftForBufferAndOverlay() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    ctrl.setNowPlayingTrack(makeTrack(), true, false);
    ctrl.setPlaybackProgress(30000, 120000);
    ctrl.setBufferState(QStringLiteral("unknown"), -1);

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

    QQuickItem* slider = findOne(view.get(), QStringLiteral("seekSlider"));
    QQuickItem* center = findOne(view.get(), QStringLiteral("centerControls"));
    QQuickItem* overlay = findOne(view.get(), QStringLiteral("bufferStatusOverlay"));
    QVERIFY(slider != nullptr && center != nullptr && overlay != nullptr);
    const qreal sliderY = slider->y();
    const qreal sliderHeight = slider->height();
    const qreal centerHeight = center->height();
    const qreal barHeight = view->height();
    QCOMPARE(overlay->isVisible(), false);

    // Show the buffered layer and the overlay text.
    ctrl.setBufferState(QStringLiteral("partial"), 35000);
    ctrl.isBuffering = true;
    ctrl.bufferStatusText = QStringLiteral("Buffering 64% • 2.4 MiB/s");
    ctrl.setBufferState(QStringLiteral("partial"), 35000);
    QTest::qWait(30);
    QCOMPARE(overlay->isVisible(), true);
    QCOMPARE(slider->y(), sliderY);
    QCOMPARE(slider->height(), sliderHeight);
    QCOMPARE(center->height(), centerHeight);
    QCOMPARE(view->height(), barHeight);

    // Hide everything again; geometry must be identical.
    ctrl.isBuffering = false;
    ctrl.bufferStatusText.clear();
    ctrl.setBufferState(QStringLiteral("unknown"), -1);
    QTest::qWait(30);
    QCOMPARE(overlay->isVisible(), false);
    QCOMPARE(slider->y(), sliderY);
    QCOMPARE(slider->height(), sliderHeight);
    QCOMPARE(center->height(), centerHeight);
    QCOMPARE(view->height(), barHeight);

    verifyNoWarnings(harness.warnings);
}

void TestM21Ui::bufferingTextAndAccessibility() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    ctrl.setNowPlayingTrack(makeTrack(), true, false);
    ctrl.setPlaybackProgress(30000, 120000);
    ctrl.isBuffering = true;
    ctrl.bufferStatusText = QStringLiteral("Buffering 64% • 2.4 MiB/s");
    ctrl.setBufferState(QStringLiteral("unknown"), -1);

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

    QQuickItem* label = findOne(view.get(), QStringLiteral("bufferStatusLabel"));
    QVERIFY(label != nullptr);
    QCOMPARE(label->property("text").toString(), QStringLiteral("Buffering 64% • 2.4 MiB/s"));
    QCOMPARE(view->property("seekAccessibleName").toString(), QStringLiteral("Seek"));
    QVERIFY(view->property("seekAccessibleDescription").toString().contains(QStringLiteral("Position")));

    // Low-buffer partial state: buffering spinner off, 5 s ahead.
    ctrl.isBuffering = false;
    ctrl.bufferStatusText.clear();
    ctrl.setPlaybackProgress(30000, 120000);
    ctrl.setBufferState(QStringLiteral("partial"), 35000);
    QTest::qWait(30);
    QVERIFY(label->property("text").toString().contains(QStringLiteral("Low buffer")));
    QVERIFY(view->property("seekAccessibleDescription").toString().contains(QStringLiteral("Buffered ahead")));

    verifyNoWarnings(harness.warnings);
}

void TestM21Ui::bufferHiddenWhileDragging() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    ctrl.setNowPlayingTrack(makeTrack(), true, false);
    ctrl.setPlaybackProgress(30000, 120000);
    ctrl.setBufferState(QStringLiteral("partial"), 60000);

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

    QQuickItem* slider = findOne(view.get(), QStringLiteral("seekSlider"));
    QQuickItem* buffered = findOne(view.get(), QStringLiteral("seekBuffered"));
    QVERIFY(slider != nullptr && buffered != nullptr);
    QVERIFY(slider->isEnabled());
    QCOMPARE(buffered->isVisible(), true);

    const QPointF center = slider->mapToScene(QPointF(slider->width() / 2.0, slider->height() / 2.0));
    QTest::mousePress(&host.window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(30);
    QCOMPARE(buffered->isVisible(), false);
    QTest::mouseRelease(&host.window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(30);
    // The release performs a real seek; re-publish the playback position and range that the
    // drag started from so the post-drag layer state is deterministic.
    ctrl.setPlaybackProgress(30000, 120000);
    ctrl.setBufferState(QStringLiteral("partial"), 60000);
    QTest::qWait(30);
    QCOMPARE(buffered->isVisible(), true);

    verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM21Ui)
#include "test_m21_ui.moc"
