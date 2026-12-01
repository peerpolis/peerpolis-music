#include "audio_controller.h"
#include "core_bridge.h"

#include <QGuiApplication>
#include <QQmlApplicationEngine>
#include <QQmlContext>
#include <QQuickStyle>

int main(int argc, char* argv[]) {
    QGuiApplication app(argc, argv);
    QGuiApplication::setApplicationName(QStringLiteral("PeerPolis Music"));
    QGuiApplication::setOrganizationName(QStringLiteral("PeerPolis"));
    QGuiApplication::setDesktopFileName(QStringLiteral("org.peerpolis.music"));

    QQuickStyle::setStyle(QStringLiteral("Basic"));

    CoreBridge coreBridge;
    AudioController audioController;
    audioController.attachCoreBridge(&coreBridge);

    if (coreBridge.start()) {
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
