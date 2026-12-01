#include "audio_controller.h"
#include "core_bridge.h"

#include <QCommandLineOption>
#include <QCommandLineParser>
#include <QGuiApplication>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlApplicationEngine>
#include <QQmlContext>
#include <QQuickStyle>

int main(int argc, char* argv[]) {
    QGuiApplication app(argc, argv);
    QGuiApplication::setApplicationName(QStringLiteral("PeerPolis Music"));
    QGuiApplication::setOrganizationName(QStringLiteral("PeerPolis"));
    QGuiApplication::setDesktopFileName(QStringLiteral("org.peerpolis.music"));

    QCommandLineParser parser;
    parser.setApplicationDescription(QStringLiteral("PeerPolis Music desktop client"));
    parser.addHelpOption();

    const QCommandLineOption grpcAddrOpt(
        QStringList{QStringLiteral("grpc-addr"), QStringLiteral("daemon-addr")},
        QStringLiteral("Override peerpolisd gRPC address (e.g. unix:///path/to/peerpolis.sock or 127.0.0.1:17421)."),
        QStringLiteral("addr")
    );
    const QCommandLineOption logLevelOpt(
        QStringLiteral("log-level"),
        QStringLiteral("Go core log level (debug, info, warn, error)."),
        QStringLiteral("level")
    );
    const QCommandLineOption offlineOpt(
        QStringLiteral("offline"),
        QStringLiteral("Start in offline metadata mode.")
    );
    parser.addOption(grpcAddrOpt);
    parser.addOption(logLevelOpt);
    parser.addOption(offlineOpt);
    parser.process(app);

    QJsonObject startupCfg;
    if (parser.isSet(grpcAddrOpt)) {
        const QString addr = parser.value(grpcAddrOpt).trimmed();
        if (!addr.isEmpty()) {
            startupCfg.insert(QStringLiteral("daemon_addr"), addr);
        }
    }
    if (parser.isSet(logLevelOpt)) {
        const QString level = parser.value(logLevelOpt).trimmed();
        if (!level.isEmpty()) {
            startupCfg.insert(QStringLiteral("log_level"), level);
        }
    }
    if (parser.isSet(offlineOpt)) {
        startupCfg.insert(QStringLiteral("offline_mode"), true);
    }

    QQuickStyle::setStyle(QStringLiteral("Basic"));

    CoreBridge coreBridge;
    AudioController audioController;
    audioController.attachCoreBridge(&coreBridge);

    const QString startupCfgJson = QString::fromUtf8(QJsonDocument(startupCfg).toJson(QJsonDocument::Compact));
    if (coreBridge.start(startupCfgJson)) {
        coreBridge.fetchVersion();
        coreBridge.ping(true);
        coreBridge.fetchDaemonStatus();
    }

    QQmlApplicationEngine engine;
    engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), &coreBridge);
    engine.rootContext()->setContextProperty(QStringLiteral("audioController"), &audioController);

    QObject::connect(
        &engine,
        &QQmlApplicationEngine::objectCreationFailed,
        &app,
        []() { QCoreApplication::exit(EXIT_FAILURE); },
        Qt::QueuedConnection
    );

    engine.loadFromModule(QStringLiteral("PeerPolis.Music"), QStringLiteral("Main"));
    if (engine.rootObjects().isEmpty()) {
        return EXIT_FAILURE;
    }

    return app.exec();
}
