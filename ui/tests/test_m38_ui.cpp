// UI Milestone 38 offscreen tests: YouTube Music source priority (default last),
// weak-torrent threshold & "Play anyway" override, Addons YouTube Music card,
// SourcesPanel chips & telemetry copy, AlbumSourcesDialog post-Debrid merge,
// and DownloadsView youtube: row actions.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

bool containsLabelText(QQuickItem* root, const QString& needle)
{
    if (root == nullptr) return false;
    const QVariant txt = root->property("text");
    if (txt.isValid() && txt.toString().contains(needle)) return true;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (containsLabelText(child, needle)) return true;
    }
    return false;
}

} // namespace

class TestM38Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    void settingsYouTubeOrderAndWeakThreshold();
    void settingsViewYouTubePreferredFormat();
    void addonsViewYouTubeCardStates();
    void sourcesPanelWeakFallbackAndYouTubeCandidate();
    void albumSourcesYouTubeRowAndNoDebridCheck();
    void downloadsViewYouTubeRowAndActions();
};

void TestM38Ui::settingsYouTubeOrderAndWeakThreshold()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1024, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    const QString settingsReq = bridge.lastRequestIdFor(QStringLiteral("settings.get"));
    QVERIFY(!settingsReq.isEmpty());
    QVariantMap playback;
    playback.insert(QStringLiteral("quality_profile"), QStringLiteral("lossless"));
    playback.insert(QStringLiteral("source_order"),
                    QStringList{QStringLiteral("archive"), QStringLiteral("debrid_cached"),
                                QStringLiteral("peerpolis_groups"), QStringLiteral("public_swarm")});
    playback.insert(QStringLiteral("weak_torrent_min_seeders"), 3);
    QVariantMap settingsData;
    settingsData.insert(QStringLiteral("playback"), playback);
    bridge.reply(settingsReq, QStringLiteral("settings.get"), settingsData);
    QTest::qWait(40);

    QQuickItem* summary = findVisualByName(view.get(), QStringLiteral("settingsSourceOrderSummary"));
    QVERIFY(summary != nullptr);
    QVERIFY(summary->property("text").toString().endsWith(QStringLiteral("Public Swarm → YouTube Music")));

    QQuickItem* spin = findVisualByName(view.get(), QStringLiteral("settingsWeakTorrentMinSeedersSpin"));
    QVERIFY(spin != nullptr);
    QCOMPARE(spin->property("value").toInt(), 3);
    spin->setProperty("value", 5);
    QVERIFY(QMetaObject::invokeMethod(spin, "valueModified"));
    QTest::qWait(30);

    const auto thresholdCall = bridge.calls().last();
    QCOMPARE(thresholdCall.method, QStringLiteral("settings.update"));
    QCOMPARE(thresholdCall.params.value(QStringLiteral("playback")).toMap()
                 .value(QStringLiteral("weak_torrent_min_seeders")).toInt(),
             5);

    QQuickItem* moveUpYt = findVisualByName(view.get(), QStringLiteral("settingsSourceOrderUp_youtube_music"));
    QVERIFY(moveUpYt != nullptr);
    QVERIFY(moveUpYt->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(moveUpYt, "clicked"));
    QTest::qWait(30);

    const auto reorderCall = bridge.calls().last();
    QCOMPARE(reorderCall.method, QStringLiteral("settings.update"));
    const QVariantList reordered = reorderCall.params.value(QStringLiteral("playback")).toMap()
                                       .value(QStringLiteral("source_order")).toList();
    QCOMPARE(reordered.size(), 5);
    QCOMPARE(reordered.at(3).toString(), QStringLiteral("youtube_music"));
    QCOMPARE(reordered.at(4).toString(), QStringLiteral("public_swarm"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM38Ui::addonsViewYouTubeCardStates()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    bridge.setCapabilities(true, QVariantMap{{QStringLiteral("youtube"), true}}, QVariantMap{});
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1024, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("AddonsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    const QString probeReq = bridge.lastRequestIdFor(QStringLiteral("youtube.probe"));
    const QString cfgReq = bridge.lastRequestIdFor(QStringLiteral("youtube.config.get"));
    QVERIFY(!probeReq.isEmpty());
    QVERIFY(!cfgReq.isEmpty());

    QVariantMap missingProbe;
    missingProbe.insert(QStringLiteral("supported"), true);
    missingProbe.insert(QStringLiteral("enabled"), false);
    missingProbe.insert(QStringLiteral("state"), QStringLiteral("missing"));
    missingProbe.insert(QStringLiteral("message"), QStringLiteral("yt-dlp missing"));
    bridge.reply(probeReq, QStringLiteral("youtube.probe"), missingProbe);

    QVariantMap cfgPayload;
    cfgPayload.insert(QStringLiteral("enabled"), false);
    cfgPayload.insert(QStringLiteral("preferred_format"), QStringLiteral("opus"));
    bridge.reply(cfgReq, QStringLiteral("youtube.config.get"), cfgPayload);
    QTest::qWait(30);

    QQuickItem* statusBadge = findVisualByName(view.get(), QStringLiteral("addonsYouTubeStatusBadge"));
    QVERIFY(statusBadge != nullptr);
    QVERIFY(statusBadge->property("text").toString().contains(QStringLiteral("missing")));

    QQuickItem* installBtn = findVisualByName(view.get(), QStringLiteral("addonsYouTubeInstallButton"));
    QVERIFY(installBtn != nullptr);
    QVERIFY(installBtn->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(installBtn, "clicked"));
    QTest::qWait(20);

    const QString installReq = bridge.lastRequestIdFor(QStringLiteral("youtube.install"));
    QVERIFY(!installReq.isEmpty());
    const StubCoreBridge::Call* installCall = bridge.lastCallFor(QStringLiteral("youtube.install"));
    QVERIFY(installCall != nullptr);
    QVERIFY(installCall->params.value(QStringLiteral("upgrade")).toBool());
    QVariantMap installReply;
    installReply.insert(QStringLiteral("state"), QStringLiteral("ready"));
    installReply.insert(QStringLiteral("yt_dlp_version"), QStringLiteral("2026.01.01"));
    installReply.insert(QStringLiteral("yt_dlp_source"), QStringLiteral("managed"));
    bridge.reply(installReq, QStringLiteral("youtube.install"), installReply);
    QTest::qWait(20);

    QVERIFY(statusBadge->property("text").toString().contains(QStringLiteral("2026.01.01")));
    QVERIFY(!statusBadge->property("text").toString().contains(QStringLiteral("/usr")));

    QQuickItem* enableSwitch = findVisualByName(view.get(), QStringLiteral("addonsYouTubeEnabledSwitch"));
    QVERIFY(enableSwitch != nullptr);
    enableSwitch->setProperty("checked", true);
    QVERIFY(QMetaObject::invokeMethod(enableSwitch, "clicked"));
    QTest::qWait(20);
    const QString setReq = bridge.lastRequestIdFor(QStringLiteral("youtube.config.set"));
    QVERIFY(!setReq.isEmpty());
    const StubCoreBridge::Call* setCall = bridge.lastCallFor(QStringLiteral("youtube.config.set"));
    QVERIFY(setCall != nullptr);
    QCOMPARE(setCall->params.value(QStringLiteral("enabled")).toBool(), true);
    QVERIFY(!setCall->params.contains(QStringLiteral("config")));

    QVariantMap setReply;
    setReply.insert(QStringLiteral("enabled"), true);
    setReply.insert(QStringLiteral("preferred_format"), QStringLiteral("opus"));
    bridge.reply(setReq, QStringLiteral("youtube.config.set"), setReply);
    QTest::qWait(20);
    QVERIFY(enableSwitch->property("checked").toBool());

    QQuickItem* fmtCombo = findVisualByName(view.get(), QStringLiteral("addonsYouTubeFormatCombo"));
    QVERIFY(fmtCombo != nullptr);
    QCOMPARE(fmtCombo->property("currentIndex").toInt(), 0);
    QVERIFY(fmtCombo->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(fmtCombo, "activated", Q_ARG(int, 1)));
    QTest::qWait(20);
    const QString fmtSetReq = bridge.lastRequestIdFor(QStringLiteral("youtube.config.set"));
    QVERIFY(!fmtSetReq.isEmpty());
    const StubCoreBridge::Call* fmtCall = bridge.lastCallFor(QStringLiteral("youtube.config.set"));
    QVERIFY(fmtCall != nullptr);
    QCOMPARE(fmtCall->params.value(QStringLiteral("preferred_format")).toString(), QStringLiteral("m4a"));
    QCOMPARE(fmtCall->params.value(QStringLiteral("enabled")).toBool(), true);
    QVariantMap fmtSetReply;
    fmtSetReply.insert(QStringLiteral("enabled"), true);
    fmtSetReply.insert(QStringLiteral("preferred_format"), QStringLiteral("m4a"));
    bridge.reply(fmtSetReq, QStringLiteral("youtube.config.set"), fmtSetReply);
    QTest::qWait(20);
    QCOMPARE(fmtCombo->property("currentIndex").toInt(), 1);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM38Ui::sourcesPanelWeakFallbackAndYouTubeCandidate()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QVariantMap track;
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-m38"));
    track.insert(QStringLiteral("title"), QStringLiteral("M38 Track"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Artist"));
    controller.inspectedTrack = track;
    controller.currentTrack = track;
    controller.weakFallbackOnly = true;
    controller.youtubeCapabilityHint = QStringLiteral("yt-dlp is disabled — enable YouTube Music in Addons.");
    controller.streamDelivery = QStringLiteral("youtube_music");
    controller.streamTier = 4;
    controller.streamSourceLabel = QStringLiteral("YouTube Music");
    controller.currentStreamUrl = QUrl(QStringLiteral("http://127.0.0.1:8080/stream/youtube/tok-1"));

    QVariantMap weakCand;
    weakCand.insert(QStringLiteral("candidate_id"), QStringLiteral("weak-1"));
    weakCand.insert(QStringLiteral("tier"), 4);
    weakCand.insert(QStringLiteral("source_label"), QStringLiteral("Public Swarm"));
    weakCand.insert(QStringLiteral("provider_name"), QStringLiteral("Torznab"));
    weakCand.insert(QStringLiteral("delivery"), QStringLiteral("swarm"));
    weakCand.insert(QStringLiteral("seeders"), 1);
    weakCand.insert(QStringLiteral("usability_state"), QStringLiteral("weak"));
    weakCand.insert(QStringLiteral("codec"), QStringLiteral("flac"));
    weakCand.insert(QStringLiteral("bitrate_kbps"), 900);

    QVariantMap ytCand;
    ytCand.insert(QStringLiteral("candidate_id"), QStringLiteral("yt-1"));
    ytCand.insert(QStringLiteral("tier"), 4);
    ytCand.insert(QStringLiteral("source_label"), QStringLiteral("YouTube Music"));
    ytCand.insert(QStringLiteral("provider_name"), QStringLiteral("YouTube Music"));
    ytCand.insert(QStringLiteral("delivery"), QStringLiteral("youtube_music"));
    ytCand.insert(QStringLiteral("codec"), QStringLiteral("opus"));
    ytCand.insert(QStringLiteral("bitrate_kbps"), 128);
    ytCand.insert(QStringLiteral("usability_state"), QStringLiteral("usable"));
    controller.resolvedCandidates = QVariantList{weakCand, ytCand};

    QQuickWindow window;
    window.resize(480, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    QQuickItem* weakBanner = findVisualByName(view.get(), QStringLiteral("sourcesWeakFallbackBanner"));
    QVERIFY(weakBanner != nullptr);
    QVERIFY(weakBanner->isVisible());

    QQuickItem* playAnywayBtn = findVisualByName(view.get(), QStringLiteral("sourcesPlayWeakAnywayButton"));
    QVERIFY(playAnywayBtn != nullptr);
    QVERIFY(QMetaObject::invokeMethod(playAnywayBtn, "clicked"));
    QCOMPARE(controller.playWeakAnywayCalls, 1);

    QVERIFY(containsLabelText(view.get(), QStringLiteral("Streamed via peerpolisd loopback proxy.")));
    QVERIFY(containsLabelText(view.get(), QStringLiteral("Weak swarm")));
    QVERIFY(containsLabelText(view.get(), QStringLiteral("YouTube Music")));
    QVERIFY(containsLabelText(view.get(), QStringLiteral("enable YouTube Music in Addons")));

    // Verify explicit "Search YouTube Music" button appears when YouTube is supported
    // and no YouTube candidate is present yet, and calls searchYouTubeSource().
    bridge.setCapabilities(true, QVariantMap{{QStringLiteral("youtube"), true}}, QVariantMap{});
    controller.youtubeCapabilityState.clear();
    controller.youtubeCapabilityHint.clear();
    controller.resolvedCandidates = QVariantList{weakCand};
    emit controller.propertyChanged();
    QTest::qWait(20);
    QQuickItem* ytSearchBtn = findVisualByName(view.get(), QStringLiteral("sourcesSearchYouTubeButton"));
    QVERIFY(ytSearchBtn != nullptr);
    QVERIFY(ytSearchBtn->isVisible());
    QVERIFY(QMetaObject::invokeMethod(ytSearchBtn, "clicked"));
    QCOMPARE(controller.searchYouTubeCalls, 1);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM38Ui::albumSourcesYouTubeRowAndNoDebridCheck()
{
    m16::MainFixture f;
    QVERIFY(f.init());
    QVERIFY(f.loadAlbum(QStringLiteral("mb-m38"), QStringLiteral("M38 Album"), 2));
    f.waitSettled(40);

    QObject* albumView = f.findObject(QStringLiteral("albumView"));
    QVERIFY(albumView != nullptr);
    QVERIFY(QMetaObject::invokeMethod(albumView, "chooseSource"));
    f.waitSettled(40);

    QObject* dlg = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dlg != nullptr);
    QVERIFY(dlg->property("opened").toBool());
    const QString token = dlg->property("clientToken").toString();
    QVERIFY(!token.isEmpty());

    const QString resolveReq = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    QVERIFY(!resolveReq.isEmpty());

    QVariantMap finalReply;
    finalReply.insert(QStringLiteral("session_id"), QStringLiteral("sess-m38"));
    finalReply.insert(QStringLiteral("album_key"), QStringLiteral("mbid:mb-m38"));
    finalReply.insert(QStringLiteral("state"), QStringLiteral("ready"));
    finalReply.insert(QStringLiteral("complete"), true);
    finalReply.insert(QStringLiteral("total_tracks"), 2);
    finalReply.insert(QStringLiteral("expires_in_ms"), 1800000);
    finalReply.insert(QStringLiteral("daemon_connected"), true);
    finalReply.insert(QStringLiteral("sources"), QVariantList{});
    f.bridge.reply(resolveReq, QStringLiteral("album.sources.resolve"), finalReply);
    f.waitSettled(40);

    QJsonObject ytSrc;
    ytSrc.insert(QStringLiteral("source_id"), QStringLiteral("yt:ol-1"));
    ytSrc.insert(QStringLiteral("source_key"), QStringLiteral("yt:ol-1"));
    ytSrc.insert(QStringLiteral("rank"), 1);
    ytSrc.insert(QStringLiteral("tier"), 4);
    ytSrc.insert(QStringLiteral("delivery"), QStringLiteral("youtube_music"));
    ytSrc.insert(QStringLiteral("youtube_album_id"), QStringLiteral("ol-1"));
    ytSrc.insert(QStringLiteral("release_title"), QStringLiteral("M38 Album (YouTube Music)"));
    ytSrc.insert(QStringLiteral("downloadable"), true);

    QJsonObject payload;
    payload.insert(QStringLiteral("client_token"), token);
    payload.insert(QStringLiteral("seq"), 1);
    payload.insert(QStringLiteral("session_id"), QStringLiteral("sess-m38"));
    payload.insert(QStringLiteral("phase"), QStringLiteral("debrid"));
    payload.insert(QStringLiteral("debrid_providers_done"), 1);
    payload.insert(QStringLiteral("debrid_providers_total"), 1);
    payload.insert(QStringLiteral("debrid_done"), true);
    payload.insert(QStringLiteral("sources"), QJsonArray{ytSrc});
    payload.insert(QStringLiteral("ranked_keys"), QJsonArray{QStringLiteral("yt:ol-1")});
    f.bridge.emitCoreEvent(QStringLiteral("album.sources.progress"),
                           QString::fromUtf8(QJsonDocument(payload).toJson(QJsonDocument::Compact)));
    f.waitSettled(50);

    const QVariantList sourcesAfter = dlg->property("sources").toList();
    QCOMPARE(sourcesAfter.size(), 1);
    QCOMPARE(sourcesAfter.at(0).toMap().value(QStringLiteral("source_key")).toString(),
             QStringLiteral("yt:ol-1"));

    QVariant isDebridRet;
    QVERIFY(QMetaObject::invokeMethod(dlg, "isDebridCandidate",
                                      Q_RETURN_ARG(QVariant, isDebridRet),
                                      Q_ARG(QVariant, sourcesAfter.at(0))));
    QCOMPARE(isDebridRet.toBool(), false);

    m16::verifyNoWarnings(f.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dlg, "close"));
    f.waitSettled(20);
}

void TestM38Ui::downloadsViewYouTubeRowAndActions()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1024, 720);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("DownloadsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    const QString listReq = bridge.lastRequestIdFor(QStringLiteral("downloads.list"));
    QVERIFY(!listReq.isEmpty());

    QVariantMap actions;
    actions.insert(QStringLiteral("pause"), false);
    actions.insert(QStringLiteral("resume"), false);
    actions.insert(QStringLiteral("cancel"), true);
    actions.insert(QStringLiteral("retry"), false);
    actions.insert(QStringLiteral("verify"), false);
    actions.insert(QStringLiteral("cache_on_debrid"), false);
    actions.insert(QStringLiteral("remove"), true);

    QVariantMap row;
    row.insert(QStringLiteral("download_id"), QStringLiteral("youtube:yt-job-1"));
    row.insert(QStringLiteral("kind"), QStringLiteral("youtube_job"));
    row.insert(QStringLiteral("source_kind"), QStringLiteral("youtube_music"));
    row.insert(QStringLiteral("source_label"), QStringLiteral("YouTube Music"));
    row.insert(QStringLiteral("title"), QStringLiteral("M38 YouTube Album"));
    row.insert(QStringLiteral("state"), QStringLiteral("downloading"));
    row.insert(QStringLiteral("tab"), QStringLiteral("active"));
    row.insert(QStringLiteral("actions"), actions);
    QVariantMap counts;
    counts.insert(QStringLiteral("active"), 1);
    QVariantMap listReply;
    listReply.insert(QStringLiteral("rows"), QVariantList{row});
    listReply.insert(QStringLiteral("counts"), counts);
    bridge.reply(listReq, QStringLiteral("downloads.list"), listReply);
    QTest::qWait(40);

    QQuickItem* rowItem = findVisualByName(view.get(), QStringLiteral("downloadRow_youtube:yt-job-1"));
    QVERIFY(rowItem != nullptr);
    QVERIFY(containsLabelText(rowItem, QStringLiteral("YouTube Music")));

    QVERIFY(QMetaObject::invokeMethod(view.get(), "cancelRow", Q_ARG(QVariant, row)));
    QCOMPARE(bridge.calls().last().method, QStringLiteral("youtube.job.cancel"));
    QCOMPARE(bridge.calls().last().params.value(QStringLiteral("job_id")).toString(), QStringLiteral("yt-job-1"));

    QVERIFY(QMetaObject::invokeMethod(view.get(), "retryRow", Q_ARG(QVariant, row)));
    QCOMPARE(bridge.calls().last().method, QStringLiteral("youtube.job.retry"));
    QCOMPARE(bridge.calls().last().params.value(QStringLiteral("job_id")).toString(), QStringLiteral("yt-job-1"));

    view->setProperty("removeArmedId", QStringLiteral("youtube:yt-job-1"));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "confirmRemove"));
    QCOMPARE(bridge.calls().last().method, QStringLiteral("youtube.download.remove"));
    QCOMPARE(bridge.calls().last().params.value(QStringLiteral("job_id")).toString(), QStringLiteral("yt-job-1"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM38Ui::settingsViewYouTubePreferredFormat()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    bridge.setCapabilities(true, QVariantMap{{QStringLiteral("youtube"), true}}, QVariantMap{});
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1024, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    const QString cfgReq = bridge.lastRequestIdFor(QStringLiteral("youtube.config.get"));
    QVERIFY(!cfgReq.isEmpty());
    QVariantMap cfgReply;
    cfgReply.insert(QStringLiteral("enabled"), true);
    cfgReply.insert(QStringLiteral("preferred_format"), QStringLiteral("opus"));
    bridge.reply(cfgReq, QStringLiteral("youtube.config.get"), cfgReply);
    QTest::qWait(30);

    QQuickItem* fmtCombo = findVisualByName(view.get(), QStringLiteral("settingsYouTubeFormatCombo"));
    QVERIFY(fmtCombo != nullptr);
    QVERIFY(fmtCombo->property("enabled").toBool());
    QCOMPARE(fmtCombo->property("currentIndex").toInt(), 0);

    QVERIFY(QMetaObject::invokeMethod(fmtCombo, "activated", Q_ARG(int, 1)));
    QTest::qWait(30);
    const QString setReq = bridge.lastRequestIdFor(QStringLiteral("youtube.config.set"));
    QVERIFY(!setReq.isEmpty());
    const StubCoreBridge::Call* setCall = bridge.lastCallFor(QStringLiteral("youtube.config.set"));
    QVERIFY(setCall != nullptr);
    QCOMPARE(setCall->params.value(QStringLiteral("preferred_format")).toString(), QStringLiteral("m4a"));

    QVariantMap setReply;
    setReply.insert(QStringLiteral("enabled"), true);
    setReply.insert(QStringLiteral("preferred_format"), QStringLiteral("m4a"));
    bridge.reply(setReq, QStringLiteral("youtube.config.set"), setReply);
    QTest::qWait(20);
    QCOMPARE(fmtCombo->property("currentIndex").toInt(), 1);

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM38Ui)
#include "test_m38_ui.moc"
