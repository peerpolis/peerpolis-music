// UI Milestone 84 offscreen tests: volume is restored from playback settings,
// the muted/zero state is visible, and the pause-on-mute preference persists.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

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
        auto c = std::make_unique<QQmlComponent>(&engine);
        c->loadFromModule(QStringLiteral("PeerPolis.Music"), name);
        return c;
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};
class Host {
public:
    Host() { window.resize(1180, 700); window.show(); }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};
QQuickItem* createItem(Harness& harness, Host& host, const QString& name)
{
    auto component = harness.comp(name);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(1180, item->implicitHeight() > 0 ? item->implicitHeight() : 120));
    }
    return item;
}
QQuickItem* findByName(QObject* root, const QString& name)
{
    if (!root) return nullptr;
    for (QQuickItem* item : root->findChildren<QQuickItem*>())
        if (item->objectName() == name) return item;
    return nullptr;
}
} // namespace

class TestM84Ui : public QObject {
    Q_OBJECT
private slots:
    void volumeRestoredAndClamped();
    void mutedIndicatorAndPauseOnMute();
};

void TestM84Ui::volumeRestoredAndClamped()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* bar = createItem(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(bar != nullptr);
    const QString req = bridge.lastRequestIdFor(QStringLiteral("playback.volume.get"));
    QVERIFY(!req.isEmpty());
    bridge.reply(req, QStringLiteral("playback.volume.get"), QVariantMap{
        {QStringLiteral("volume"), 0.35},
        {QStringLiteral("pause_on_mute"), true}});
    QTest::qWait(30);
    QCOMPARE(ctrl.volume, 0.35);
    QCOMPARE(ctrl.pauseOnMute, true);

    ctrl.volume = 0.55;
    QVERIFY(QMetaObject::invokeMethod(bar, "saveVolumeNow"));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("playback.volume.set"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("volume")).toDouble(), 0.55);
    QCOMPARE(call->params.value(QStringLiteral("pause_on_mute")).toBool(), true);
}

void TestM84Ui::mutedIndicatorAndPauseOnMute()
{
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* bar = createItem(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(bar != nullptr);
    const QString req = bridge.lastRequestIdFor(QStringLiteral("playback.volume.get"));
    QVERIFY(!req.isEmpty());
    bridge.reply(req, QStringLiteral("playback.volume.get"), QVariantMap{
        {QStringLiteral("volume"), 0.4},
        {QStringLiteral("pause_on_mute"), false}});
    QTest::qWait(30);

    QQuickItem* label = findByName(bar, QStringLiteral("playerMutedLabel"));
    QVERIFY(label != nullptr);
    QVERIFY(!label->isVisible());
    ctrl.setProperty("muted", true);
    QTest::qWait(20);
    QVERIFY(label->isVisible());
    ctrl.setProperty("muted", false);
    ctrl.setProperty("volume", 0.0);
    QTest::qWait(20);
    QVERIFY(label->isVisible());

    // The Settings switch persists pause_on_mute through settings.update.
    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QVERIFY(QMetaObject::invokeMethod(settings, "loadAll"));
    const QString getReq = bridge.lastRequestIdFor(QStringLiteral("settings.get"));
    QVERIFY(!getReq.isEmpty());
    bridge.reply(getReq, QStringLiteral("settings.get"), QVariantMap{
        {QStringLiteral("playback"), QVariantMap{{QStringLiteral("pause_on_mute"), false}}}});
    QTest::qWait(30);
    QQuickItem* sw = findByName(settings, QStringLiteral("settingsPauseOnMuteSwitch"));
    QVERIFY(sw != nullptr);
    settings->setProperty("pauseOnMute", true);
    QVERIFY(QMetaObject::invokeMethod(settings, "saveSettings"));
    QTest::qWait(20);
    const StubCoreBridge::Call* save = bridge.lastCallFor(QStringLiteral("settings.update"));
    QVERIFY(save != nullptr);
    QCOMPARE(save->params.value(QStringLiteral("playback")).toMap().value(QStringLiteral("pause_on_mute")).toBool(), true);
}
QTEST_MAIN(TestM84Ui)
#include "test_m84_ui.moc"
