// UI Milestone 78 offscreen tests: the Settings address-family preference loads
// the daemon's Core M39 status, saves the choice and surfaces restart/fallback.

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
    void expose(QObject* bridge, QObject* audio)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), audio);
    }
    std::unique_ptr<QQmlComponent> comp(const QString& typeName)
    {
        auto c = std::make_unique<QQmlComponent>(&engine);
        c->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return c;
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};
class Host {
public:
    Host() { window.resize(1180, 760); window.show(); }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};
QQuickItem* findByName(QObject* root, const QString& name)
{
    if (!root) return nullptr;
    for (QQuickItem* item : root->findChildren<QQuickItem*>())
        if (item->objectName() == name) return item;
    return nullptr;
}
} // namespace

class TestM78Ui : public QObject {
    Q_OBJECT
private slots:
    void networkPreferenceLoadsStatus();
    void networkPreferenceSavesAndReportsRestart();
};

void TestM78Ui::networkPreferenceLoadsStatus()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());
    auto component = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> settings(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(settings != nullptr);
    settings->setParentItem(host.window.contentItem());
    settings->setSize(QSizeF(1180, 760));
    QVERIFY(QMetaObject::invokeMethod(settings.get(), "loadAll"));
    const QString req = bridge.lastRequestIdFor(QStringLiteral("network.ip_preference.get"));
    QVERIFY(!req.isEmpty());
    bridge.reply(req, QStringLiteral("network.ip_preference.get"), QVariantMap{
        {QStringLiteral("ip_preference"), QStringLiteral("ipv6")},
        {QStringLiteral("ip_fallback"), true},
        {QStringLiteral("listen_families"), QVariantList{QStringLiteral("ipv4")}},
        {QStringLiteral("announce_families"), QVariantList{QStringLiteral("ipv4")}},
    });
    QTest::qWait(30);
    QCOMPARE(settings->property("ipPreference").toString(), QStringLiteral("ipv6"));
    QCOMPARE(settings->property("ipFallback").toBool(), true);
    QQuickItem* combo = findByName(settings.get(), QStringLiteral("settingsIPPreferenceCombo"));
    QVERIFY(combo != nullptr);
    QCOMPARE(combo->property("currentIndex").toInt(), 2);
    QQuickItem* status = findByName(settings.get(), QStringLiteral("settingsIPPreferenceStatus"));
    QVERIFY(status != nullptr);
    QVERIFY(status->property("text").toString().contains(QStringLiteral("fallback")));
}

void TestM78Ui::networkPreferenceSavesAndReportsRestart()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());
    auto component = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> settings(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(settings != nullptr);
    settings->setParentItem(host.window.contentItem());
    settings->setSize(QSizeF(1180, 760));
    QVERIFY(QMetaObject::invokeMethod(settings.get(), "loadAll"));
    const QString getReq = bridge.lastRequestIdFor(QStringLiteral("network.ip_preference.get"));
    QVERIFY(!getReq.isEmpty());
    bridge.reply(getReq, QStringLiteral("network.ip_preference.get"), QVariantMap{
        {QStringLiteral("ip_preference"), QStringLiteral("auto")},
        {QStringLiteral("listen_families"), QVariantList{QStringLiteral("ipv4")}},
        {QStringLiteral("announce_families"), QVariantList{QStringLiteral("ipv4")}},
    });
    QTest::qWait(30);

    settings->setProperty("ipPreference", QStringLiteral("ipv4"));
    QQuickItem* save = findByName(settings.get(), QStringLiteral("settingsIPPreferenceSave"));
    QVERIFY(save != nullptr);
    QVERIFY(QMetaObject::invokeMethod(settings.get(), "saveIPPreference",
                                      Q_ARG(QVariant, QVariant(QStringLiteral("ipv4")))));
    QTRY_VERIFY(bridge.lastCallFor(QStringLiteral("network.ip_preference.set")) != nullptr);
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("network.ip_preference.set"));
    QCOMPARE(call->params.value(QStringLiteral("preference")).toString(), QStringLiteral("ipv4"));
    const QString setReq = bridge.lastRequestIdFor(QStringLiteral("network.ip_preference.set"));
    bridge.reply(setReq, QStringLiteral("network.ip_preference.set"), QVariantMap{
        {QStringLiteral("ip_preference"), QStringLiteral("ipv4")},
        {QStringLiteral("restart_required"), true},
        {QStringLiteral("listen_families"), QVariantList{QStringLiteral("ipv4")}},
        {QStringLiteral("announce_families"), QVariantList{QStringLiteral("ipv4")}},
    });
    QTest::qWait(30);
    QCOMPARE(settings->property("ipRestartRequired").toBool(), true);
    QQuickItem* status = findByName(settings.get(), QStringLiteral("settingsIPPreferenceStatus"));
    QVERIFY(status != nullptr);
    QVERIFY(status->property("text").toString().contains(QStringLiteral("Restart")));
}

QTEST_MAIN(TestM78Ui)
#include "test_m78_ui.moc"
