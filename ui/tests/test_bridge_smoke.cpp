#include "audio_controller.h"
#include "core_bridge.h"

#include <QBuffer>
#include <QImage>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QtTest/QtTest>

#include <cmath>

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
    void mobileCompactLayoutAndKeyboardShortcutsOffscreen();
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
    const QString eqPresetsReq = bridge.callAsyncParams(QStringLiteral("audio.eq.presets.list"));
    const QString rgComputeReq = bridge.callAsyncParams(QStringLiteral("audio.replaygain.computeEffective"), QVariantMap{
        {QStringLiteral("tags"), QVariantMap{
            {QStringLiteral("replaygain_track_gain"), QStringLiteral("-5.0 dB")},
            {QStringLiteral("replaygain_track_peak"), QStringLiteral("0.92")}
        }}
    });
    const QString offlineStatsReq = bridge.callAsyncParams(QStringLiteral("offline.stats"));
    const QString netStateReq = bridge.callAsyncParams(QStringLiteral("network.state.get"));
    const QString acoustidStatusReq = bridge.callAsyncParams(QStringLiteral("acoustid.status"));
    const QString scrobbleStatusReq = bridge.callAsyncParams(QStringLiteral("scrobble.status"));
    const QString localStatsReq = bridge.callAsyncParams(QStringLiteral("stats.summary"), QVariantMap{
        {QStringLiteral("period"), QStringLiteral("30d")}
    });
    const QString partyStatusReq = bridge.callAsyncParams(QStringLiteral("party.status"));

    QTRY_VERIFY_WITH_TIMEOUT(completedSpy.count() >= 14, 5000);

    bool sawHome = false;
    bool sawSettings = false;
    bool sawStats = false;
    bool sawAddons = false;
    bool sawSyncStatus = false;
    bool sawRecentRel = false;
    bool sawEqPresets = false;
    bool sawRgCompute = false;
    bool sawOfflineStats = false;
    bool sawNetState = false;
    bool sawAcoustidStatus = false;
    bool sawScrobbleStatus = false;
    bool sawLocalStats = false;
    bool sawPartyStatus = false;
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
            QCOMPARE(pb.value(QStringLiteral("audio_backend")).toString(), QStringLiteral("auto"));
            QCOMPARE(pb.value(QStringLiteral("gapless_enabled")).toBool(), true);
            QCOMPARE(pb.value(QStringLiteral("replaygain_mode")).toString(), QStringLiteral("track"));
            QCOMPARE(pb.value(QStringLiteral("replaygain_prevent_clipping")).toBool(), true);
            QCOMPARE(pb.value(QStringLiteral("eq_active_preset_id")).toString(), QStringLiteral("flat"));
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
        } else if (reqId == eqPresetsReq) {
            QCOMPARE(data.value(QStringLiteral("presets")).toList().size(), 7);
            sawEqPresets = true;
        } else if (reqId == rgComputeReq) {
            QCOMPARE(data.value(QStringLiteral("applied")).toBool(), true);
            QVERIFY(std::abs(data.value(QStringLiteral("effective_gain_db")).toDouble() - (-5.0)) < 1e-3);
            sawRgCompute = true;
        } else if (reqId == offlineStatsReq) {
            QVERIFY(data.contains(QStringLiteral("pinned_count")));
            QVERIFY(!data.value(QStringLiteral("offline_dir")).toString().isEmpty());
            sawOfflineStats = true;
        } else if (reqId == netStateReq) {
            QVERIFY(data.contains(QStringLiteral("state")));
            QVERIFY(data.contains(QStringLiteral("policy")));
            sawNetState = true;
        } else if (reqId == acoustidStatusReq) {
            QVERIFY(data.contains(QStringLiteral("available")));
            sawAcoustidStatus = true;
        } else if (reqId == scrobbleStatusReq) {
            QVERIFY(data.contains(QStringLiteral("queue")));
            sawScrobbleStatus = true;
        } else if (reqId == localStatsReq) {
            QCOMPARE(data.value(QStringLiteral("period")).toString(), QStringLiteral("30d"));
            QCOMPARE(data.value(QStringLiteral("peak_hours")).toList().size(), 24);
            sawLocalStats = true;
        } else if (reqId == partyStatusReq) {
            QCOMPARE(data.value(QStringLiteral("active")).toBool(), false);
            sawPartyStatus = true;
        }
    }

    QVERIFY(sawHome);
    QVERIFY(sawSettings);
    QVERIFY(sawStats);
    QVERIFY(sawAddons);
    QVERIFY(sawSyncStatus);
    QVERIFY(sawRecentRel);
    QVERIFY(sawEqPresets);
    QVERIFY(sawRgCompute);
    QVERIFY(sawOfflineStats);
    QVERIFY(sawNetState);
    QVERIFY(sawAcoustidStatus);
    QVERIFY(sawScrobbleStatus);
    QVERIFY(sawLocalStats);
    QVERIFY(sawPartyStatus);

    QCOMPARE(bridge.toLocalPath(QUrl::fromLocalFile(QStringLiteral("/tmp/music"))), QStringLiteral("/tmp/music"));
    QCOMPARE(bridge.formatUnixTimestamp(0), QStringLiteral("Never"));
    QVERIFY(!bridge.formatUnixTimestamp(1700000000).isEmpty());
    bridge.clearClipboard();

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
        Q_ARG(QVariant, QStringLiteral("Stats")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Groups")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Party")),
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
        Q_ARG(QVariant, QStringLiteral("Diagnostics")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Settings")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(rootObj, "goBack"));
    QCOMPARE(rootObj->property("currentRoute").toMap().value(QStringLiteral("view")).toString(), QStringLiteral("Diagnostics"));

    QVERIFY(QMetaObject::invokeMethod(rootObj, "goForward"));
    QCOMPARE(rootObj->property("currentRoute").toMap().value(QStringLiteral("view")).toString(), QStringLiteral("Settings"));

    // Exercise Sources right-drawer tab activation
    rootObj->setProperty("activeDrawerTab", QStringLiteral("Sources"));
    QCoreApplication::processEvents();

    // Verify standalone instantiation of all Milestone 1-8 QML views/components with zero warnings
    const QStringList views = {
        QStringLiteral("HomeView"),
        QStringLiteral("SearchView"),
        QStringLiteral("ArtistView"),
        QStringLiteral("AlbumView"),
        QStringLiteral("LibraryView"),
        QStringLiteral("GroupsView"),
        QStringLiteral("PartyView"),
        QStringLiteral("PartyBanner"),
        QStringLiteral("ChannelsView"),
        QStringLiteral("AddonsView"),
        QStringLiteral("StatsView"),
        QStringLiteral("DiagnosticsView"),
        QStringLiteral("PairingWizard"),
        QStringLiteral("RecoveryDialog"),
        QStringLiteral("SettingsView"),
        QStringLiteral("PlayerBar"),
        QStringLiteral("NowPlayingSheet"),
        QStringLiteral("KeyboardShortcutsDialog"),
        QStringLiteral("EqualizerDialog"),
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

    // Verify QML Image decodes a data:image/png;base64,... QR PNG URI cleanly offscreen without Qt6::Svg
    QImage sampleQr(24, 24, QImage::Format_RGB32);
    sampleQr.fill(Qt::white);
    sampleQr.setPixelColor(6, 6, Qt::black);
    QByteArray pngBytes;
    QBuffer pngBuf(&pngBytes);
    QVERIFY(pngBuf.open(QIODevice::WriteOnly));
    QVERIFY(sampleQr.save(&pngBuf, "PNG"));
    const QString dataUri = QStringLiteral("data:image/png;base64,") + QString::fromLatin1(pngBytes.toBase64());

    QQmlComponent imgComp(&engine);
    imgComp.setData(
        "import QtQuick\nImage { asynchronous: false; smooth: false }\n",
        QUrl(QStringLiteral("qrc:/test_qr_png.qml"))
    );
    QVERIFY2(imgComp.status() == QQmlComponent::Ready, qPrintable(imgComp.errorString()));
    std::unique_ptr<QObject> imgObj(imgComp.create(engine.rootContext()));
    QVERIFY(imgObj != nullptr);
    imgObj->setProperty("source", dataUri);
    QTRY_COMPARE_WITH_TIMEOUT(imgObj->property("status").toInt(), 1, 3000); // Image.Ready == 1
    QCOMPARE(imgObj->property("implicitWidth").toInt(), 24);
    QCOMPARE(imgObj->property("implicitHeight").toInt(), 24);

    QCoreApplication::processEvents();

    QStringList warningStrings;
    for (const QQmlError& err : warnings) {
        warningStrings.append(err.toString());
    }
    QVERIFY2(warnings.isEmpty(), qPrintable(warningStrings.join(QStringLiteral("\n"))));

    bridge.stop();
}

void TestBridgeSmoke::mobileCompactLayoutAndKeyboardShortcutsOffscreen() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));

    QTemporaryDir tmp;
    QVERIFY(tmp.isValid());

    CoreBridge bridge;
    AudioController audioController;
    audioController.attachCoreBridge(&bridge);
    QVERIFY(bridge.start(makeOfflineConfigJson(tmp)));

    QVariantMap sampleTrack;
    sampleTrack.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-m5"));
    sampleTrack.insert(QStringLiteral("title"), QStringLiteral("Around the World"));
    sampleTrack.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    sampleTrack.insert(QStringLiteral("album_title"), QStringLiteral("Homework"));
    sampleTrack.insert(QStringLiteral("duration_ms"), 429000LL);
    audioController.playTrack(sampleTrack);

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

    auto* window = qobject_cast<QQuickWindow*>(engine.rootObjects().first());
    QVERIFY(window != nullptr);

    // 1. Desktop viewport (1280x800) -> non-compact 3-pane layout
    window->resize(1280, 800);
    QCoreApplication::processEvents();
    QCOMPARE(window->property("compactLayout").toBool(), false);

    // Desktop drawer toggle & Escape handling
    QVERIFY(QMetaObject::invokeMethod(window, "toggleDrawerTab", Q_ARG(QVariant, QStringLiteral("Lyrics"))));
    QCOMPARE(window->property("rightDrawerOpen").toBool(), true);
    QCOMPARE(window->property("activeDrawerTab").toString(), QStringLiteral("Lyrics"));

    QVERIFY(QMetaObject::invokeMethod(window, "toggleDrawerTab", Q_ARG(QVariant, QStringLiteral("Queue"))));
    QCOMPARE(window->property("activeDrawerTab").toString(), QStringLiteral("Queue"));

    // Keyboard Shortcuts reference modal open & Escape close
    QVERIFY(QMetaObject::invokeMethod(window, "openShortcutsDialog"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("shortcutsDialogOpen").toBool(), true);
    QVERIFY(QMetaObject::invokeMethod(window, "handleEscape"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("shortcutsDialogOpen").toBool(), false);

    // 10-Band Equalizer dialog open & Escape close
    QVERIFY(QMetaObject::invokeMethod(window, "openEqualizerDialog"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("equalizerDialogOpen").toBool(), true);
    QVERIFY(QMetaObject::invokeMethod(window, "handleEscape"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("equalizerDialogOpen").toBool(), false);

    // Multi-Device Pairing Wizard modal open & Escape close (UI Milestone 8)
    QVERIFY(QMetaObject::invokeMethod(window, "openPairingWizard"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("pairingWizardOpen").toBool(), true);
    QVERIFY(QMetaObject::invokeMethod(window, "handleEscape"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("pairingWizardOpen").toBool(), false);

    // Identity Backup & Recovery modal open & Escape close (UI Milestone 8)
    QVERIFY(QMetaObject::invokeMethod(window, "openRecoveryDialog"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("recoveryDialogOpen").toBool(), true);
    QVERIFY(QMetaObject::invokeMethod(window, "handleEscape"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("recoveryDialogOpen").toBool(), false);

    // Focus-safety guard when focusing TopBar search field
    QVERIFY(QMetaObject::invokeMethod(window, "focusSearchBar"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("textInputFocused").toBool(), true);
    QVERIFY(QMetaObject::invokeMethod(window, "handleEscape"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("textInputFocused").toBool(), false);

    // Volume adjustment helper (+5% / -5%)
    audioController.setVolume(0.5);
    QVERIFY(QMetaObject::invokeMethod(window, "adjustVolume", Q_ARG(QVariant, 0.05)));
    QVERIFY(qFuzzyCompare(audioController.volume(), 0.55));
    QVERIFY(QMetaObject::invokeMethod(window, "adjustVolume", Q_ARG(QVariant, -0.05)));
    QVERIFY(qFuzzyCompare(audioController.volume(), 0.50));

    // 2. Narrow phone viewport (390x844) -> compact bottom nav + mini-player + full-screen NowPlayingSheet
    window->resize(390, 844);
    QCoreApplication::processEvents();
    QCOMPARE(window->width(), 390);
    QCOMPARE(window->height(), 844);
    QCOMPARE(window->property("compactLayout").toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(window, "openNowPlaying", Q_ARG(QVariant, QStringLiteral("Player"))));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("nowPlayingOpen").toBool(), true);

    // Toggle Lyrics & Queue tabs inside compact NowPlayingSheet
    QVERIFY(QMetaObject::invokeMethod(window, "toggleDrawerTab", Q_ARG(QVariant, QStringLiteral("Lyrics"))));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("nowPlayingOpen").toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(window, "toggleDrawerTab", Q_ARG(QVariant, QStringLiteral("Sources"))));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("nowPlayingOpen").toBool(), true);

    // Escape closes NowPlayingSheet cleanly
    QVERIFY(QMetaObject::invokeMethod(window, "handleEscape"));
    QCoreApplication::processEvents();
    QCOMPARE(window->property("nowPlayingOpen").toBool(), false);

    // Exercise PartyView, SettingsView, and DiagnosticsView at narrow phone width to ensure zero layout warnings
    QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Party")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Diagnostics")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
    QCoreApplication::processEvents();

    QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
        Q_ARG(QVariant, QStringLiteral("Settings")),
        Q_ARG(QVariant, QVariant::fromValue(QVariantMap{}))));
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
