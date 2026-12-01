#include "core_bridge.h"

#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlApplicationEngine>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickStyle>
#include <QSignalSpy>
#include <QtTest/QtTest>

class TestBridgeSmoke : public QObject {
    Q_OBJECT

private slots:
    void corePingAndVersion();
    void corePushEvent();
    void mainQmlLoadsOffscreen();
};

void TestBridgeSmoke::corePingAndVersion() {
    CoreBridge bridge;
    QVERIFY(bridge.start());
    QVERIFY(bridge.coreConnected());

    QSignalSpy callSpy(&bridge, &CoreBridge::callFinished);

    const QString pingReqId = bridge.callAsync(
        QStringLiteral("core.ping"),
        QStringLiteral(R"({"message":"qt-smoke","emit_event":false})")
    );
    const QString versionReqId = bridge.callAsync(
        QStringLiteral("core.version"),
        QStringLiteral("{}")
    );

    QTRY_VERIFY_WITH_TIMEOUT(callSpy.count() >= 2, 5000);

    bool sawPing = false;
    bool sawVersion = false;

    for (const QList<QVariant>& args : callSpy) {
        const QString reqId = args.at(0).toString();
        const QString method = args.at(1).toString();
        const QString responseJson = args.at(2).toString();

        const QJsonDocument doc = QJsonDocument::fromJson(responseJson.toUtf8());
        QVERIFY2(!doc.isNull(), qPrintable(responseJson));
        const QJsonObject env = doc.object();
        QVERIFY2(env.value(QStringLiteral("ok")).toBool(false), qPrintable(responseJson));

        const QJsonObject data = env.value(QStringLiteral("data")).toObject();
        if (reqId == pingReqId && method == QStringLiteral("core.ping")) {
            QCOMPARE(data.value(QStringLiteral("pong")).toBool(false), true);
            QCOMPARE(data.value(QStringLiteral("message")).toString(), QStringLiteral("qt-smoke"));
            sawPing = true;
        } else if (reqId == versionReqId && method == QStringLiteral("core.version")) {
            QCOMPARE(data.value(QStringLiteral("app")).toString(), QStringLiteral("PeerPolis Music"));
            QVERIFY(!data.value(QStringLiteral("version")).toString().isEmpty());
            QVERIFY(!data.value(QStringLiteral("go_version")).toString().isEmpty());
            sawVersion = true;
        }
    }

    QVERIFY(sawPing);
    QVERIFY(sawVersion);

    bridge.stop();
    QVERIFY(!bridge.coreConnected());
}

void TestBridgeSmoke::corePushEvent() {
    CoreBridge bridge;
    QVERIFY(bridge.start());

    QSignalSpy eventSpy(&bridge, &CoreBridge::coreEvent);
    bridge.ping(true);

    QTRY_VERIFY_WITH_TIMEOUT(eventSpy.count() >= 1, 5000);

    const QList<QVariant> args = eventSpy.first();
    const QString eventType = args.at(0).toString();
    const QString payloadJson = args.at(1).toString();

    QCOMPARE(eventType, QStringLiteral("core.pong"));
    const QJsonDocument doc = QJsonDocument::fromJson(payloadJson.toUtf8());
    QVERIFY2(!doc.isNull(), qPrintable(payloadJson));
    QCOMPARE(doc.object().value(QStringLiteral("pong")).toBool(false), true);

    bridge.stop();
}

void TestBridgeSmoke::mainQmlLoadsOffscreen() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));

    CoreBridge bridge;
    QVERIFY(bridge.start());
    bridge.fetchVersion();
    bridge.ping(true);

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
    QObject::connect(&engine, &QQmlEngine::warnings, &engine, [&warnings](const QList<QQmlError>& errs) {
        warnings.append(errs);
    });

    engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), &bridge);
    engine.loadFromModule(QStringLiteral("PeerPolis.Music"), QStringLiteral("Main"));

    QCoreApplication::processEvents();

    QStringList warningStrings;
    for (const QQmlError& err : warnings) {
        warningStrings.append(err.toString());
    }
    QVERIFY2(warnings.isEmpty(), qPrintable(warningStrings.join(QStringLiteral("\n"))));
    QVERIFY(!engine.rootObjects().isEmpty());

    bridge.stop();
}

QTEST_MAIN(TestBridgeSmoke)
#include "test_bridge_smoke.moc"
