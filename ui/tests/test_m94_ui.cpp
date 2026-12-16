// UI Milestone 94 offscreen tests: Auto-Radio badge/stop button, QueuePanel
// radio header & mode switcher, and Main radio.start metadata/toast handling.
#include "fake_desktop_integration.h"
#include "test_keyboard_harness.h"

#include <QQmlComponent>
#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>
#include <memory>

namespace {

QQuickItem* findByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findByName(child, name)) return hit;
    }
    return nullptr;
}

QStringList visibleTexts(QQuickItem* root)
{
    QStringList texts;
    if (root == nullptr) return texts;
    for (QQuickItem* item : root->findChildren<QQuickItem*>()) {
        const QVariant text = item->property("text");
        if (text.isValid() && item->isVisible()) texts.append(text.toString());
    }
    return texts;
}

class Host {
public:
    explicit Host(int width = 1280, int height = 760)
    {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

void clickButton(QObject* button)
{
    QVERIFY(button != nullptr);
    QVERIFY(QMetaObject::invokeMethod(button, "click"));
}

void clickCenter(QQuickWindow* window, QQuickItem* item)
{
    const QPointF center = item->mapToScene(QPointF(item->width() / 2.0, item->height() / 2.0));
    QTest::mouseClick(window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
}

} // namespace

class TestM94Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void playerBarRadioBadgeTooltipAndStop();
    void queuePanelRadioHeaderAndModeSwitcher();
    void mainRadioStartPassesMetadataAndShowsToast();
};

void TestM94Ui::playerBarRadioBadgeTooltipAndStop()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    ctrl.hasCurrentTrack = true;
    ctrl.currentTrack = m16::makeTrack(1);
    ctrl.radioActive = true;
    ctrl.radioSeedLabel = QStringLiteral("Seed Radio");
    ctrl.radioMode = QStringLiteral("focused");
    ctrl.radioProvidersSummary = QStringLiteral("ListenBrainz, Deezer");
    ctrl.radioDegraded = true;
    ctrl.radioWarning = QStringLiteral("Using local tags");

    Host host;
    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> bar(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(bar != nullptr);
    bar->setParentItem(host.window.contentItem());
    bar->setSize(QSizeF(1280, 220));
    QVERIFY(host.ready());
    QTest::qWait(40);

    QQuickItem* badge = findByName(bar.get(), QStringLiteral("playerRadioBadge"));
    QVERIFY2(badge != nullptr, "playerRadioBadge missing");
    QVERIFY(badge->isVisible());
    QQuickItem* tip = badge->findChild<QQuickItem*>(QStringLiteral("hoverToolTip"));
    QVERIFY2(tip != nullptr, "radio badge tooltip missing");
    const QString tipText = tip->property("text").toString();
    QVERIFY2(tipText.contains(QStringLiteral("focused")) && tipText.contains(QStringLiteral("ListenBrainz")),
             qPrintable(tipText));
    QVERIFY2(tipText.contains(QStringLiteral("Using local tags")), qPrintable(tipText));

    QQuickItem* stop = findByName(bar.get(), QStringLiteral("playerRadioStopButton"));
    QVERIFY2(stop != nullptr, "playerRadioStopButton missing");
    clickCenter(&host.window, stop);
    QTest::qWait(30);
    QCOMPARE(ctrl.stopRadioCalls, 1);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM94Ui::queuePanelRadioHeaderAndModeSwitcher()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    ctrl.hasCurrentTrack = true;
    ctrl.currentTrack = m16::makeTrack(1);
    ctrl.radioActive = true;
    ctrl.radioSeedLabel = QStringLiteral("Seed Radio");
    ctrl.radioMode = QStringLiteral("balanced");
    ctrl.radioProvidersSummary = QStringLiteral("ListenBrainz, Deezer");
    ctrl.radioDegraded = true;
    ctrl.radioWarning = QStringLiteral("Using local genre tags (Jazz)");

    Host host(1200, 900);
    auto component = harness.comp(QStringLiteral("QueuePanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> panel(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(panel != nullptr);
    panel->setParentItem(host.window.contentItem());
    panel->setSize(QSizeF(1200, 900));
    QVERIFY(host.ready());
    QTest::qWait(50);

    QQuickItem* focused = findByName(panel.get(), QStringLiteral("queueRadioModeFocused"));
    QQuickItem* balanced = findByName(panel.get(), QStringLiteral("queueRadioModeBalanced"));
    QQuickItem* discovery = findByName(panel.get(), QStringLiteral("queueRadioModeDiscovery"));
    QVERIFY2(focused && balanced && discovery, "radio mode buttons missing");
    QVERIFY(focused->isVisible() && balanced->isVisible() && discovery->isVisible());
    const QStringList texts = visibleTexts(panel.get());
    bool sawProviders = false;
    bool sawWarning = false;
    for (const QString& t : texts) {
        if (t.contains(QStringLiteral("ListenBrainz, Deezer"))) sawProviders = true;
        if (t.contains(QStringLiteral("Using local genre tags"))) sawWarning = true;
    }
    QVERIFY2(sawProviders, "provider attribution missing in QueuePanel radio header");
    QVERIFY2(sawWarning, "degraded warning missing in QueuePanel radio header");

    clickButton(focused);
    QTest::qWait(20);
    QCOMPARE(ctrl.setRadioModeCalls, 1);
    QCOMPARE(ctrl.lastRadioMode, QStringLiteral("focused"));
    QCOMPARE(ctrl.radioMode, QStringLiteral("focused"));
    clickButton(discovery);
    QTest::qWait(20);
    QCOMPARE(ctrl.setRadioModeCalls, 2);
    QCOMPARE(ctrl.lastRadioMode, QStringLiteral("discovery"));

    // Header is hidden when radio is inactive.
    ctrl.radioActive = false;
    emit ctrl.propertyChanged();
    QTest::qWait(30);
    QVERIFY(!findByName(panel.get(), QStringLiteral("queueRadioModeFocused"))->isVisible());

    m16::verifyNoWarnings(harness.warnings);
}

void TestM94Ui::mainRadioStartPassesMetadataAndShowsToast()
{
    FakeDesktopIntegration desktop;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    m16::Harness harness;
    harness.expose(&bridge, &ctrl);
    harness.engine.rootContext()->setContextProperty(QStringLiteral("desktopIntegration"), &desktop);

    auto component = harness.comp(QStringLiteral("Main"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> root(component->create(harness.engine.rootContext()));
    QVERIFY(root != nullptr);
    auto* window = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(window != nullptr);
    window->show();
    QVERIFY(QTest::qWaitForWindowExposed(window));
    QTest::qWait(80);

    QObject* toastService = harness.singleton(QStringLiteral("ToastService"));
    QVERIFY(toastService != nullptr);

    QVariantMap track = m16::makeTrack(1);
    QVERIFY(QMetaObject::invokeMethod(root.get(), "startRadioFromTrack",
                                      Q_ARG(QVariant, QVariant::fromValue(track))));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("radio.start"));
    QVERIFY2(call != nullptr, "radio.start was not requested");
    QVariantMap trackData;
    trackData.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-1"));
    trackData.insert(QStringLiteral("title"), QStringLiteral("Track 1"));
    trackData.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    QVariantMap data;
    data.insert(QStringLiteral("session_id"), QStringLiteral("radio-s1"));
    data.insert(QStringLiteral("seed_label"), QStringLiteral("Seed Radio"));
    data.insert(QStringLiteral("seed"), QVariantMap{{QStringLiteral("seed_type"), QStringLiteral("track")}});
    data.insert(QStringLiteral("tracks"), QVariantList{QVariantMap{trackData}});
    data.insert(QStringLiteral("mode"), QStringLiteral("focused"));
    data.insert(QStringLiteral("providers_used"), QVariantList{QStringLiteral("listenbrainz"), QStringLiteral("deezer")});
    data.insert(QStringLiteral("degraded"), true);
    data.insert(QStringLiteral("warning"), QStringLiteral("Using local tags"));
    const QString reqId = call->requestId;
    bridge.reply(reqId, QStringLiteral("radio.start"), data);
    QTest::qWait(40);

    QCOMPARE(ctrl.radioStartCalls, 1);
    QCOMPARE(ctrl.lastRadioMode, QStringLiteral("focused"));
    QCOMPARE(ctrl.radioProvidersSummary, QStringLiteral("ListenBrainz, Deezer"));
    QVERIFY(ctrl.lastRadioDegraded);
    QCOMPARE(ctrl.lastRadioWarning, QStringLiteral("Using local tags"));
    bool sawToast = false;
    for (const QVariant& t : toastService->property("toasts").toList()) {
        if (t.toMap().value(QStringLiteral("message")).toString().contains(QStringLiteral("Using local tags"))) {
            sawToast = true;
        }
    }
    QVERIFY2(sawToast, "radio.start warning toast was not shown");

    // Empty tracks response must surface a non-blocking warning toast and not call startRadioQueue.
    QVERIFY(QMetaObject::invokeMethod(root.get(), "startRadioFromTrack",
                                      Q_ARG(QVariant, QVariant::fromValue(track))));
    const StubCoreBridge::Call* call2 = bridge.lastCallFor(QStringLiteral("radio.start"));
    QVERIFY(call2 != nullptr);
    QVariantMap emptyData;
    emptyData.insert(QStringLiteral("tracks"), QVariantList{});
    emptyData.insert(QStringLiteral("warning"), QString());
    bridge.reply(call2->requestId, QStringLiteral("radio.start"), emptyData);
    QTest::qWait(40);
    QCOMPARE(ctrl.radioStartCalls, 1);
    bool sawEmptyToast = false;
    for (const QVariant& t : toastService->property("toasts").toList()) {
        if (t.toMap().value(QStringLiteral("message")).toString().contains(QStringLiteral("No radio tracks found"))) {
            sawEmptyToast = true;
        }
    }
    QVERIFY2(sawEmptyToast, "empty radio.start did not show an actionable toast");
}

QTEST_MAIN(TestM94Ui)
#include "test_m94_ui.moc"
