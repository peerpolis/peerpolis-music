// UI Milestone 17 offscreen QML tests: AboutSection version rows, +dev channel
// rendering, ABI independence, legacy daemon compatibility copy, and SettingsView embedding.
#include "peerpolis_version.h"
#include "stub_core_bridge.h"

#include <QGuiApplication>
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

QQuickItem* findFirst(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collect(root, name, out);
    return out.isEmpty() ? nullptr : out.first();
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

class TestM17UI : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
        QGuiApplication::setApplicationVersion(QStringLiteral(PEERPOLIS_APP_VERSION));
    }

    void aboutSectionRendersVersionsAndLegacyCompatibility() {
        Harness harness;
        StubCoreBridge bridge;
        StubAudioController audio;

        bridge.coreVersion = QStringLiteral(PEERPOLIS_APP_VERSION);
        bridge.abiVersion = 1;
        bridge.goVersion = QStringLiteral("go1.26.6");
        bridge.daemonVersion = QStringLiteral("0.10.0-dev");
        bridge.setDaemonConnected(true);
        QVariantMap legacyCompat;
        legacyCompat.insert(QStringLiteral("state"), QStringLiteral("legacy"));
        legacyCompat.insert(QStringLiteral("daemon_version"), QStringLiteral("0.10.0-dev"));
        legacyCompat.insert(QStringLiteral("parsed_version"), QStringLiteral("0.10.0"));
        legacyCompat.insert(QStringLiteral("legacy"), true);
        legacyCompat.insert(QStringLiteral("message"),
                            QStringLiteral("Legacy peerpolisd build (reports 0.10.0-dev); features are probed individually."));
        bridge.setDaemonCompatibility(legacyCompat);

        harness.expose(&bridge, &audio);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("AboutSection"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> item(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(item != nullptr);
        host.attach(item.get());
        QCoreApplication::processEvents();

        auto* clientVer = findFirst(item.get(), QStringLiteral("aboutClientVersion"));
        auto* coreVer = findFirst(item.get(), QStringLiteral("aboutCoreVersion"));
        auto* abiVer = findFirst(item.get(), QStringLiteral("aboutAbiVersion"));
        auto* goVer = findFirst(item.get(), QStringLiteral("aboutGoVersion"));
        auto* daemonVer = findFirst(item.get(), QStringLiteral("aboutDaemonVersion"));
        auto* compat = findFirst(item.get(), QStringLiteral("aboutCompatibility"));

        QVERIFY(clientVer != nullptr);
        QVERIFY(coreVer != nullptr);
        QVERIFY(abiVer != nullptr);
        QVERIFY(goVer != nullptr);
        QVERIFY(daemonVer != nullptr);
        QVERIFY(compat != nullptr);

        QCOMPARE(clientVer->property("text").toString(), QStringLiteral(PEERPOLIS_APP_VERSION));
        QCOMPARE(coreVer->property("text").toString(), QStringLiteral(PEERPOLIS_APP_VERSION));
        QCOMPARE(abiVer->property("text").toString(), QStringLiteral("1"));
        QCOMPARE(goVer->property("text").toString(), QStringLiteral("go1.26.6"));
        QCOMPARE(daemonVer->property("text").toString(), QStringLiteral("0.10.0-dev"));
        QVERIFY(compat->property("text").toString().contains(QStringLiteral("Legacy peerpolisd build (reports 0.10.0-dev)")));

        // Update compatibility to modern compatible daemon and verify reactive binding.
        bridge.daemonVersion = QStringLiteral("0.15.0+dev");
        QVariantMap okCompat;
        okCompat.insert(QStringLiteral("state"), QStringLiteral("ok"));
        okCompat.insert(QStringLiteral("daemon_version"), QStringLiteral("0.15.0+dev"));
        okCompat.insert(QStringLiteral("parsed_version"), QStringLiteral("0.15.0"));
        okCompat.insert(QStringLiteral("legacy"), false);
        okCompat.insert(QStringLiteral("message"), QStringLiteral("Compatible with peerpolisd 0.15.0+dev."));
        bridge.setDaemonCompatibility(okCompat);
        QCoreApplication::processEvents();

        QCOMPARE(daemonVer->property("text").toString(), QStringLiteral("0.15.0+dev"));
        QCOMPARE(compat->property("text").toString(), QStringLiteral("Compatible with peerpolisd 0.15.0+dev."));

        verifyNoWarnings(harness.warnings);
    }

    void settingsViewEmbedsAboutSectionWithoutWarnings() {
        Harness harness;
        StubCoreBridge bridge;
        StubAudioController audio;

        bridge.coreVersion = QStringLiteral(PEERPOLIS_APP_VERSION);
        bridge.abiVersion = 1;
        bridge.goVersion = QStringLiteral("go1.26.6");
        bridge.daemonVersion = QStringLiteral("0.15.0+dev");
        bridge.setDaemonConnected(true);

        harness.expose(&bridge, &audio);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("SettingsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QCoreApplication::processEvents();

        auto* about = findFirst(view.get(), QStringLiteral("aboutSection"));
        QVERIFY(about != nullptr);
        auto* clientVer = findFirst(about, QStringLiteral("aboutClientVersion"));
        QVERIFY(clientVer != nullptr);
        QCOMPARE(clientVer->property("text").toString(), QStringLiteral(PEERPOLIS_APP_VERSION));

        verifyNoWarnings(harness.warnings);
    }
};

QTEST_MAIN(TestM17UI)
#include "test_m17_ui.moc"
