#include "audio_controller.h"
#include "core_bridge.h"
#ifdef PEERPOLIS_HAS_DBUS
#include "mpris_controller.h"
#endif

#include <QCommandLineOption>
#include <QCommandLineParser>
#include <QDir>
#include <QGuiApplication>
#include <QIcon>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlApplicationEngine>
#include <QQmlContext>
#include <QQuickStyle>
#include <QStandardPaths>
#include <QWindow>

#include <clocale>

#ifdef Q_OS_ANDROID
#include <QJniObject>
#endif

int main(int argc, char* argv[]) {
    QGuiApplication app(argc, argv);
    // Required by libmpv: QGuiApplication sets LC_ALL="", whereas mpv_create()
    // requires LC_NUMERIC="C" on POSIX systems (e.g. pt_BR.UTF-8).
    std::setlocale(LC_NUMERIC, "C");
    QGuiApplication::setApplicationName(QStringLiteral("PeerPolis Music"));
    QGuiApplication::setOrganizationName(QStringLiteral("PeerPolis"));
    QGuiApplication::setDesktopFileName(QStringLiteral("org.peerpolis.music"));
    QGuiApplication::setWindowIcon(QIcon(QStringLiteral(":/icons/org.peerpolis.music.svg")));

    QCommandLineParser parser;
    parser.setApplicationDescription(QStringLiteral("PeerPolis Music cross-platform client"));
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
    const QCommandLineOption embeddedOpt(
        QStringLiteral("embedded"),
        QStringLiteral("Start with an in-process embedded peerpolis/pkg/node (requires embedded_node or Android build).")
    );
    parser.addOption(grpcAddrOpt);
    parser.addOption(logLevelOpt);
    parser.addOption(offlineOpt);
    parser.addOption(embeddedOpt);
    parser.process(app);

    QJsonObject startupCfg;
#ifdef Q_OS_ANDROID
    const QString appDataRoot = QStandardPaths::writableLocation(QStandardPaths::AppDataLocation);
    const QString appCacheRoot = QStandardPaths::writableLocation(QStandardPaths::CacheLocation);
    if (!appDataRoot.isEmpty()) {
        QDir().mkpath(appDataRoot);
        startupCfg.insert(QStringLiteral("config_dir"), appDataRoot + QStringLiteral("/config"));
        startupCfg.insert(QStringLiteral("data_dir"), appDataRoot + QStringLiteral("/data"));
        startupCfg.insert(QStringLiteral("plugins_dir"), appDataRoot + QStringLiteral("/plugins"));
        startupCfg.insert(QStringLiteral("embedded_data_dir"), appDataRoot + QStringLiteral("/peerpolis-node"));
    }
    if (!appCacheRoot.isEmpty()) {
        QDir().mkpath(appCacheRoot);
        startupCfg.insert(QStringLiteral("cache_dir"), appCacheRoot);
    }
    startupCfg.insert(QStringLiteral("embedded_mode"), true);
#endif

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
    if (parser.isSet(embeddedOpt)) {
        startupCfg.insert(QStringLiteral("embedded_mode"), true);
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

#ifdef Q_OS_ANDROID
    const QJniObject androidCtx = QNativeInterface::QAndroidApplication::context();
    if (androidCtx.isValid()) {
        QJniObject::callStaticMethod<void>(
            "org/peerpolis/music/PeerPolisForegroundService",
            "startService",
            "(Landroid/content/Context;)V",
            androidCtx.object()
        );
        QObject::connect(&audioController, &AudioController::currentTrackChanged, &app, [&audioController]() {
            const QJniObject ctx = QNativeInterface::QAndroidApplication::context();
            if (!ctx.isValid()) {
                return;
            }
            const QVariantMap tr = audioController.currentTrack();
            const QJniObject title = QJniObject::fromString(tr.value(QStringLiteral("title")).toString());
            const QJniObject artist = QJniObject::fromString(tr.value(QStringLiteral("artist_name")).toString());
            QJniObject::callStaticMethod<void>(
                "org/peerpolis/music/PeerPolisForegroundService",
                "updateNowPlaying",
                "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;)V",
                ctx.object(),
                title.object<jstring>(),
                artist.object<jstring>()
            );
        });
        QObject::connect(&app, &QCoreApplication::aboutToQuit, &app, []() {
            const QJniObject ctx = QNativeInterface::QAndroidApplication::context();
            if (ctx.isValid()) {
                QJniObject::callStaticMethod<void>(
                    "org/peerpolis/music/PeerPolisForegroundService",
                    "stopService",
                    "(Landroid/content/Context;)V",
                    ctx.object()
                );
            }
        });
    }
#endif

    QQmlApplicationEngine engine;
    engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), &coreBridge);
    engine.rootContext()->setContextProperty(QStringLiteral("audioController"), &audioController);

#ifdef PEERPOLIS_HAS_DBUS
    MprisController mprisController(&audioController, &app);
    QObject::connect(&mprisController, &MprisController::raiseRequested, &app, [&engine]() {
        if (!engine.rootObjects().isEmpty()) {
            if (auto* win = qobject_cast<QWindow*>(engine.rootObjects().first())) {
                win->show();
                win->raise();
                win->requestActivate();
            }
        }
    });
    QObject::connect(&mprisController, &MprisController::quitRequested, &app, &QCoreApplication::quit);
#endif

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
