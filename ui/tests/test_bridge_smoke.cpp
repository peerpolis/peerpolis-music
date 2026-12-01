#include "audio_controller.h"
#include "core_bridge.h"

#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickStyle>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QtTest/QtTest>

namespace {

QString makeOfflineConfigJson(const QTemporaryDir& tempDir) {
    QJsonObject obj;
    obj.insert(QStringLiteral("log_level"), QStringLiteral("warn"));
    obj.insert(QStringLiteral("config_dir"), tempDir.filePath(QStringLiteral("config")));
    obj.insert(QStringLiteral("cache_dir"), tempDir.filePath(QStringLiteral("cache")));
    obj.insert(QStringLiteral("data_dir"), tempDir.filePath(QStringLiteral("data")));
    obj.insert(QStringLiteral("plugins_dir"), tempDir.filePath(QStringLiteral("plugins")));
    obj.insert(QStringLiteral("offline_mode"), true);
    return QString::fromUtf8(QJsonDocument(obj).toJson(QJsonDocument::Compact));
}

} // namespace

class TestBridgeSmoke : public QObject {
    Q_OBJECT

private slots:
    void corePingAndVersion();
    void corePushEvent();
    void settingsAndCacheCommandsOffline();
    void mainQmlAndCatalogViewsLoadAndNavigateOffscreen();
};

void TestBridgeSmoke::corePingAndVersion() {
    QTemporaryDir tmp;
    QVERIFY(tmp.isValid());

    CoreBridge bridge;
    QVERIFY(bridge.start(makeOfflineConfigJson(tmp)));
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
    QTemporaryDir tmp;
    QVERIFY(tmp.isValid());

    CoreBridge bridge;
    QVERIFY(bridge.start(makeOfflineConfigJson(tmp)));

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

void TestBridgeSmoke::settingsAndCacheCommandsOffline() {
    QTemporaryDir tmp;
    QVERIFY(tmp.isValid());

    CoreBridge bridge;
    QVERIFY(bridge.start(makeOfflineConfigJson(tmp)));

    QSignalSpy completedSpy(&bridge, &CoreBridge::callCompleted);
    const QString homeReq = bridge.callAsyncParams(QStringLiteral("catalog.home"));
    const QString settingsReq = bridge.callAsyncParams(QStringLiteral("settings.get"));
    const QString statsReq = bridge.callAsyncParams(QStringLiteral("cache.stats"));
    const QString addonsReq = bridge.callAsyncParams(QStringLiteral("addons.list"));
    const QString syncStatusReq = bridge.callAsyncParams(QStringLiteral("library.sync.status"));
    const QString recentRelReq = bridge.callAsyncParams(QStringLiteral("channels.recentReleases"));

    QTRY_VERIFY_WITH_TIMEOUT(completedSpy.count() >= 6, 5000);

    bool sawHome = false;
    bool sawSettings = false;
    bool sawStats = false;
    bool sawAddons = false;
    bool sawSyncStatus = false;
    bool sawRecentRel = false;
    for (const QList<QVariant>& args : completedSpy) {
        const QString reqId = args.at(0).toString();
        const bool ok = args.at(2).toBool();
        const QVariantMap data = args.at(3).toMap();
        QVERIFY2(ok, qPrintable(args.at(4).toString()));
        if (reqId == homeReq) {
            QCOMPARE(data.value(QStringLiteral("offline")).toBool(), true);
            sawHome = true;
        } else if (reqId == settingsReq) {
            const QVariantMap meta = data.value(QStringLiteral("metadata")).toMap();
            const QVariantMap pb = data.value(QStringLiteral("playback")).toMap();
            QCOMPARE(meta.value(QStringLiteral("musicbrainz_enabled")).toBool(), true);
            QCOMPARE(pb.value(QStringLiteral("prefer_peerpolis_groups")).toBool(), true);
            QCOMPARE(pb.value(QStringLiteral("external_fallback_mode")).toString(), QStringLiteral("auto"));
            sawSettings = true;
        } else if (reqId == statsReq) {
            QVERIFY(data.contains(QStringLiteral("metadata_entries")));
            QVERIFY(data.contains(QStringLiteral("artwork_files")));
            sawStats = true;
        } else if (reqId == addonsReq) {
            QVERIFY(data.contains(QStringLiteral("http_addons")));
            QVERIFY(data.contains(QStringLiteral("torznab_indexers")));
            QVERIFY(data.contains(QStringLiteral("subprocess_plugins")));
            QCOMPARE(data.value(QStringLiteral("providers")).toList().size(), 0);
            sawAddons = true;
        } else if (reqId == syncStatusReq) {
            QCOMPARE(data.value(QStringLiteral("swarm_visibility")).toString(), QStringLiteral("ISOLATED"));
            QVERIFY(!data.value(QStringLiteral("sync_dir")).toString().isEmpty());
            sawSyncStatus = true;
        } else if (reqId == recentRelReq) {
            QCOMPARE(data.value(QStringLiteral("daemon_connected")).toBool(), false);
            QCOMPARE(data.value(QStringLiteral("releases")).toList().size(), 0);
            sawRecentRel = true;
        }
    }

    QVERIFY(sawHome);
    QVERIFY(sawSettings);
    QVERIFY(sawStats);
    QVERIFY(sawAddons);
    QVERIFY(sawSyncStatus);
    QVERIFY(sawRecentRel);

    QCOMPARE(bridge.toLocalPath(QUrl::fromLocalFile(QStringLiteral("/tmp/music"))), QStringLiteral("/tmp/music"));
    QCOMPARE(bridge.formatUnixTimestamp(0), QStringLiteral("Never"));
    QVERIFY(!bridge.formatUnixTimestamp(1700000000).isEmpty());

    bridge.stop();
}

void TestBridgeSmoke::mainQmlAndCatalogViewsLoadAndNavigateOffscreen() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));

    QTemporaryDir tmp;
    QVERIFY(tmp.isValid());

    CoreBridge bridge;
    AudioController audioController;
    audioController.attachCoreBridge(&bridge);
    QVERIFY(bridge.start(makeOfflineConfigJson(tmp)));
    bridge.fetchVersion();
    bridge.ping(true);
    bridge.fetchDaemonStatus();

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
    QObject::connect(&engine, &QQmlEngine::warnings, &engine, [&warnings](const QList<QQmlError>& errs) {
        warnings.append(errs);
    });

    engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), &bridge);
    engine.rootContext()->setContextProperty(QStringLiteral("audioController"), &audioController);
    engine.loadFromModule(QStringLiteral("PeerPolis.Music"), QStringLiteral("Main"));

    QCoreApplication::processEvents();
    QVERIFY(!engine.rootObjects().isEmpty());

    QObject* rootObj = engine.rootObjects().first();
    QVERIFY(rootObj != nullptr);

    // Exercise navigation across Home -> Search -> Artist -> Album -> Settings -> Back -> Forward
    const QVariantMap searchParams{{QStringLiteral("query"), QStringLiteral("Daft Punk")}};
    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Search")),
        Q_ARG(QVariant, QVariant::fromValue(searchParams))));
    QCoreApplication::processEvents();

    const QVariantMap artistParams{{QStringLiteral("id"), QStringLiteral("art-1")}};
    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Artist")),
        Q_ARG(QVariant, QVariant::fromValue(artistParams))));
    QCoreApplication::processEvents();

    const QVariantMap albumParams{{QStringLiteral("id"), QStringLiteral("rg-1")}};
    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Album")),
        Q_ARG(QVariant, QVariant::fromValue(albumParams))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Library")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Groups")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Channels")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Addons")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Settings")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "goBack"));
    QCOMPARE(rootObj->property("currentRoute").toMap().value(QStringLiteral("view")).toString(), QStringLiteral("Addons"));

    QVERIFY(QMetaObject::invokeMethod(rootObj, "goForward"));
    QCOMPARE(rootObj->property("currentRoute").toMap().value(QStringLiteral("view")).toString(), QStringLiteral("Settings"));

    // Exercise Sources right-drawer tab activation
    rootObj->setProperty("activeDrawerTab", QStringLiteral("Sources"));
    QCoreApplication::processEvents();

    // Verify standalone instantiation of all Milestone 1-4 QML views/components with zero warnings
    const QStringList views = {
        QStringLiteral("HomeView"),
        QStringLiteral("SearchView"),
        QStringLiteral("ArtistView"),
        QStringLiteral("AlbumView"),
        QStringLiteral("LibraryView"),
        QStringLiteral("GroupsView"),
        QStringLiteral("ChannelsView"),
        QStringLiteral("AddonsView"),
        QStringLiteral("SettingsView"),
        QStringLiteral("PlayerBar"),
        QStringLiteral("TrackRow"),
        QStringLiteral("QueuePanel"),
        QStringLiteral("LyricsPanel"),
        QStringLiteral("SourcesPanel"),
        QStringLiteral("VisibilityBadge"),
    };
    for (const QString& viewName : views) {
        QQmlComponent comp(&engine);
        comp.loadFromModule(QStringLiteral("PeerPolis.Music"), viewName);
        QVERIFY2(comp.status() == QQmlComponent::Ready, qPrintable(comp.errorString()));
        std::unique_ptr<QObject> instance(comp.create(engine.rootContext()));
        QVERIFY2(instance != nullptr, qPrintable(viewName + QStringLiteral(" failed to instantiate")));
    }

    QCoreApplication::processEvents();

    QStringList warningStrings;
    for (const QQmlError& err : warnings) {
        warningStrings.append(err.toString());
    }
    QVERIFY2(warnings.isEmpty(), qPrintable(warningStrings.join(QStringLiteral("\n"))));

    bridge.stop();
}

QTEST_MAIN(TestBridgeSmoke)
#include "test_bridge_smoke.moc"
