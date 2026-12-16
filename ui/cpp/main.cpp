#include "audio_controller.h"
#include "cast_controller.h"
#include "core_bridge.h"
#include "crash_handler.h"
#include "desktop_integration.h"
#include "platform_accessibility.h"
#include "peerpolis_version.h"
#include "single_instance.h"
#ifdef PEERPOLIS_HAS_DBUS
#include "mpris_controller.h"
#endif
#ifdef PEERPOLIS_HAS_TRAY
#include "tray_presenter_qt.h"
#include <QApplication>
#endif

#include <QCommandLineOption>
#include <QCommandLineParser>
#include <QDateTime>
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

#include <atomic>
#include <clocale>
#include <cstdio>
#include <cstring>
#include <memory>

#ifdef Q_OS_ANDROID
#include <QJniObject>
#endif

namespace {

std::atomic<CoreBridge*> g_logBridge{nullptr};
std::atomic<bool> g_cliDebugEnabled{false};

void peerpolisQtMessageHandler(QtMsgType type, const QMessageLogContext& context, const QString& msg) {
    thread_local bool inHandler = false;
    if (inHandler) {
        return;
    }
    inHandler = true;
    struct ReentrancyReset {
        bool& flag;
        ~ReentrancyReset() { flag = false; }
    } reset{inHandler};

    QString level = QStringLiteral("INFO");
    bool isWarnOrErr = false;
    switch (type) {
    case QtDebugMsg:
        level = QStringLiteral("DEBUG");
        break;
    case QtInfoMsg:
        level = QStringLiteral("INFO");
        break;
    case QtWarningMsg:
        level = QStringLiteral("WARN");
        isWarnOrErr = true;
        break;
    case QtCriticalMsg:
    case QtFatalMsg:
        level = QStringLiteral("ERROR");
        isWarnOrErr = true;
        break;
    }

    const QString category = (context.category != nullptr && context.category[0] != '\0')
        ? QString::fromUtf8(context.category)
        : QStringLiteral("default");

    QString source = QStringLiteral("qt");
    QString component = QStringLiteral("QML/Qt");
    if (category.startsWith(QStringLiteral("peerpolis.audio"))) {
        source = QStringLiteral("audio");
        component = QStringLiteral("Audio");
    } else if (category.startsWith(QStringLiteral("peerpolis.cast"))) {
        source = QStringLiteral("cast");
        component = QStringLiteral("Cast");
    } else if (category.contains(QStringLiteral("qml"), Qt::CaseInsensitive) ||
               (context.file != nullptr && QString::fromUtf8(context.file).endsWith(QStringLiteral(".qml")))) {
        source = QStringLiteral("qml");
        component = QStringLiteral("QML/Qt");
    }

    QString fullMsg = msg;
    if (context.file != nullptr && context.line > 0 && isWarnOrErr) {
        fullMsg += QStringLiteral(" (%1:%2)").arg(QString::fromUtf8(context.file)).arg(context.line);
    }

    // UI M68: a bounded, redacted copy of the last log lines backs the opt-in
    // local crash report. It is collected in memory only and written solely
    // when the consent marker exists and a fatal signal is raised.
    const QString ts = QDateTime::currentDateTimeUtc().toString(Qt::ISODate);
    CrashHandler::appendLogLine(QStringLiteral("%1 [%2] [%3/%4] %5").arg(ts, level, source, component, fullMsg));

    CoreBridge* bridge = g_logBridge.load(std::memory_order_acquire);
    const bool debugActive = g_cliDebugEnabled.load(std::memory_order_acquire) ||
                             (bridge != nullptr && bridge->debugMode());

    if (debugActive || isWarnOrErr) {
        const QByteArray line = QStringLiteral("%1 [%2] [%3/%4] %5\n")
            .arg(ts, level, source, component, fullMsg)
            .toUtf8();
        std::fwrite(line.constData(), 1, static_cast<std::size_t>(line.size()), stderr);
        std::fflush(stderr);
    }

    if (bridge != nullptr && bridge->coreConnected() && (debugActive || type != QtDebugMsg)) {
        bridge->appendClientLog(level, source, component, fullMsg);
    }
}

bool envFlagEnabled(const char* name) {
    const QString v = qEnvironmentVariable(name).trimmed().toLower();
    return v == QStringLiteral("1") || v == QStringLiteral("true") || v == QStringLiteral("yes") || v == QStringLiteral("on");
}

} // namespace

int main(int argc, char* argv[]) {
    for (int i = 1; i < argc; ++i) {
        if (argv[i] != nullptr && std::strcmp(argv[i], "--version") == 0) {
            std::printf("peerpolis-music %s\n", PEERPOLIS_APP_VERSION);
            return 0;
        }
    }

#ifdef PEERPOLIS_HAS_TRAY
    // QSystemTrayIcon/QMenu are Qt Widgets; QApplication is a QGuiApplication
    // subclass, so QML is unaffected. This branch exists only in the desktop
    // executable, never in the test binaries.
    QApplication app(argc, argv);
#else
    QGuiApplication app(argc, argv);
#endif
    // Required by libmpv: QGuiApplication sets LC_ALL="", whereas mpv_create()
    // requires LC_NUMERIC="C" on POSIX systems (e.g. pt_BR.UTF-8).
    std::setlocale(LC_NUMERIC, "C");
    QGuiApplication::setApplicationName(QStringLiteral("PeerPolis Music"));
    QGuiApplication::setApplicationVersion(QStringLiteral(PEERPOLIS_APP_VERSION));
    QGuiApplication::setOrganizationName(QStringLiteral("PeerPolis"));
    QGuiApplication::setDesktopFileName(QStringLiteral("org.peerpolis.music"));
    QGuiApplication::setWindowIcon(QIcon(QStringLiteral(":/icons/org.peerpolis.music.svg")));
#ifndef Q_OS_ANDROID
    // UI M68: the main window may be hidden to the tray while playback keeps
    // running. QML owns every explicit quit; hiding a window must not quit.
    QGuiApplication::setQuitOnLastWindowClosed(false);
#endif

    // UI M68: one desktop instance. A second launch asks the first to raise
    // itself through MPRIS and exits without touching the settings or the core.
    SingleInstance singleInstance;
    if (!singleInstance.acquire()) {
        singleInstance.notifyExistingInstance();
        return 0;
    }

    QCommandLineParser parser;
    parser.setApplicationDescription(QStringLiteral("PeerPolis Music cross-platform client"));
    parser.addHelpOption();
    const QCommandLineOption versionOpt(
        QStringLiteral("version"),
        QStringLiteral("Print the client program version and exit.")
    );
    parser.addOption(versionOpt);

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
    const QCommandLineOption debugOpt(
        QStringLiteral("debug"),
        QStringLiteral("Enable verbose Debug Mode (stderr DEBUG output, rotated log file, and in-app Debug screen).")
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
    parser.addOption(debugOpt);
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
    const bool debugFlag = parser.isSet(debugOpt) ||
                           envFlagEnabled("PEERPOLIS_DEBUG") ||
                           (parser.isSet(logLevelOpt) && parser.value(logLevelOpt).trimmed().compare(QStringLiteral("debug"), Qt::CaseInsensitive) == 0);
    if (debugFlag) {
        g_cliDebugEnabled.store(true, std::memory_order_release);
        startupCfg.insert(QStringLiteral("debug_mode"), true);
        startupCfg.insert(QStringLiteral("log_level"), QStringLiteral("debug"));
    }
    if (parser.isSet(offlineOpt)) {
        startupCfg.insert(QStringLiteral("offline_mode"), true);
    }
    if (parser.isSet(embeddedOpt)) {
        startupCfg.insert(QStringLiteral("embedded_mode"), true);
    }

    QQuickStyle::setStyle(QStringLiteral("Basic"));

    CoreBridge coreBridge;
    g_logBridge.store(&coreBridge, std::memory_order_release);
    qInstallMessageHandler(&peerpolisQtMessageHandler);
    struct MessageHandlerCleanup {
        ~MessageHandlerCleanup() {
            g_logBridge.store(nullptr, std::memory_order_release);
            qInstallMessageHandler(nullptr);
        }
    } msgHandlerCleanup;

    AudioController audioController;
    audioController.attachCoreBridge(&coreBridge);
    // UI Milestone 66: casting orchestration (local pause/capture/resume + the
    // DLNA backend that delegates to the Go control point).
    CastController castController(&coreBridge, &audioController);

    // UI Milestone 68: tray, notifications, update check and local crash
    // reporting. The tray presenter is the only Widgets-touching object and is
    // injected here, so the QML-facing integration stays testable offscreen.
    DesktopIntegration desktopIntegration(&coreBridge, &audioController, &app);
    desktopIntegration.setCastController(&castController);
    // UI Milestone 81: OS reduce-motion/high-contrast hints for the karaoke surface.
    PlatformAccessibility platformAccessibility;
#ifdef PEERPOLIS_HAS_TRAY
    desktopIntegration.attachTrayPresenter(std::make_unique<QtTrayPresenter>());
#endif
    desktopIntegration.applyDesktopSettings(QVariantMap{
        {QStringLiteral("tray_enabled"), true},
        {QStringLiteral("close_to_tray"), true},
        {QStringLiteral("notifications_enabled"), true},
        {QStringLiteral("notify_downloads"), true},
        {QStringLiteral("notify_playback_errors"), true},
        {QStringLiteral("notify_update_available"), true},
        {QStringLiteral("notifications_include_titles"), false},
        {QStringLiteral("update_check_enabled"), false},
        {QStringLiteral("update_channel"), QStringLiteral("stable")},
        {QStringLiteral("crash_reports_enabled"), false},
    });
    desktopIntegration.refreshCrashState();

    const QString startupCfgJson = QString::fromUtf8(QJsonDocument(startupCfg).toJson(QJsonDocument::Compact));
    if (coreBridge.start(startupCfgJson)) {
        coreBridge.fetchVersion();
        coreBridge.ping(true);
        coreBridge.fetchDaemonStatus();
        coreBridge.fetchDebugStatus();
    }

    // UI Milestone 56: persist the playback session before the event loop dies. The queued
    // C-ABI path cannot finish at quit, so this is the one intentional blocking call.
    QObject::connect(&app, &QCoreApplication::aboutToQuit, &app, [&audioController, &castController]() {
        audioController.flushPlaybackSessionBlocking();
        // UI Milestone 71: a device that quits is no longer playing; clear the remote
        // "playing now" marker instead of leaving a ghost state for up to five minutes.
        audioController.flushContinuityPublishBlocking();
        // UI Milestone 66: never leave a renderer playing a session this process can
        // no longer control.
        castController.flushStopBlocking();
    });
    // Android may recycle the process without a clean quit; suspend is the last reliable hook.
    QObject::connect(&app, &QGuiApplication::applicationStateChanged, &app,
                     [&audioController, &castController](Qt::ApplicationState state) {
                         if (state == Qt::ApplicationSuspended) {
                             audioController.flushPlaybackSessionBlocking();
                             audioController.flushContinuityPublishBlocking();
                             castController.flushStopBlocking();
                         }
                     });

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
    engine.rootContext()->setContextProperty(QStringLiteral("castController"), &castController);
    engine.rootContext()->setContextProperty(QStringLiteral("desktopIntegration"), &desktopIntegration);
    engine.rootContext()->setContextProperty(QStringLiteral("platformAccessibility"), &platformAccessibility);

#ifdef PEERPOLIS_HAS_DBUS
    MprisController mprisController(&audioController, &app);
    mprisController.setCastController(&castController);
    QObject::connect(&mprisController, &MprisController::raiseRequested, &app, [&engine]() {
        if (!engine.rootObjects().isEmpty()) {
            if (auto* win = qobject_cast<QWindow*>(engine.rootObjects().first())) {
                win->show();
                win->raise();
                win->requestActivate();
            }
        }
    });
    // UI Milestone 68.1: every explicit quit (tray, MPRIS, shortcut) is owned
    // by the QML quit flow so busy confirmation and window surfacing apply.
    QObject::connect(&mprisController, &MprisController::quitRequested, &desktopIntegration,
                     &DesktopIntegration::requestQuit);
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
