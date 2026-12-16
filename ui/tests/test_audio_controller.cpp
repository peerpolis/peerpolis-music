#include "audio_backend.h"
#include "audio_controller.h"
#include "buffer_math.h"
#include "core_bridge.h"
#include "test_audio_backend.h"
#ifdef PEERPOLIS_HAS_MPV
#include "mpv_backend.h"
#endif

#include <QJsonDocument>
#include <QJsonObject>
#include <QLocale>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QtTest/QtTest>

#include <array>
#include <cmath>
#include <memory>

namespace {

QVariantMap makeTrack(const QString& id, const QString& title, const QString& artist, qint64 durMs = 200000) {
    QVariantMap m;
    m.insert(QStringLiteral("recording_mbid"), id);
    m.insert(QStringLiteral("title"), title);
    m.insert(QStringLiteral("artist_name"), artist);
    m.insert(QStringLiteral("duration_ms"), durMs);
    return m;
}

QVariantMap makeCandidate(const QString& id, const QString& url, const QVariantMap& rg = QVariantMap()) {
    QVariantMap c;
    c.insert(QStringLiteral("candidate_id"), id);
    c.insert(QStringLiteral("tier"), 1);
    c.insert(QStringLiteral("source_label"), QStringLiteral("Local"));
    c.insert(QStringLiteral("visibility"), QStringLiteral("ISOLATED"));
    c.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    c.insert(QStringLiteral("stream_url"), url);
    if (!rg.isEmpty()) {
        c.insert(QStringLiteral("replaygain"), rg);
    }
    return c;
}

QVariantMap makePrefetchUpdate(quint64 token, const QString& warmState, bool ready, const QVariantMap& candidate = QVariantMap()) {
    QVariantMap m;
    m.insert(QStringLiteral("request_token"), QVariant::fromValue<qulonglong>(token));
    m.insert(QStringLiteral("track_key"), QStringLiteral("mbid:test"));
    m.insert(QStringLiteral("warm_state"), warmState);
    m.insert(QStringLiteral("ready"), ready);
    m.insert(QStringLiteral("transfer_id"), QStringLiteral("daemon-transfer-1"));
    if (!candidate.isEmpty()) {
        m.insert(QStringLiteral("candidate"), candidate);
    }
    return m;
}

QString prefetchEventJson(const QVariantMap& update) {
    return QString::fromUtf8(QJsonDocument(QJsonObject::fromVariantMap(update)).toJson(QJsonDocument::Compact));
}

QString makeOfflineCoreConfig(const QTemporaryDir& tempDir) {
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

class TestAudioController : public QObject {
    Q_OBJECT

private slots:
    void queueEnqueuePlayNextRemoveReorderAndClear();
    void repeatModesAndPreviousThreshold();
    void shufflePreservesActiveTrackAndCoversAll();
    void volumeClampAndMuteToggle();
    void syncedLyricsTrackingAndSeekToLyric();
    // UI Milestone 81: karaoke line timing + truthful lyrics state.
    void m81KaraokeLineMapping();
    void m81LyricsStatusContract();
    void multiTierSourcesFallbackAndStreamTelemetry();
    void m43LiveAudioParamsAndHintOverride();
    void seekRelativeClampsAndEmitsSeeked();
    void prefetchTriggerAndStaleTokenInvalidation();
    void prefetchShortTrackHalfTriggerAndSeamlessCommit();
    void prefetchTriggersTwentySecondsBeforeEofWithoutGaplessOrCrossfade();
    void prefetchPartyModeDoesNotTrigger();
    void prefetchQueueKindsForContextRadioAndManual();
    void prefetchUpdatedEventAppliesCandidateOnlyForGaplessHandoff();
    void prefetchReadyEventWithoutGaplessHandoffStaysDataOnly();
    void prefetchTimeoutReturnsToIdleAndIgnoresLateEvent();
    void prefetchCancellationSemantics();
    void m85YoutubeAffinityWarmsNextImmediately();
    void coreBridgeCapabilityMapsInitializedForEveryFeature();
    void crossfadeClampingStateTransitionsAndCancellation();
    void eqClampingReplayGainScalingAndLocaleSafeLavfi();
    void scrobbleThresholdSingleFireAndScrubProtection();
    void radioModeQueueRefillThreshold();
    void m94RadioMetadataModeAndEarlySkipFeedback();
    void partyDriftToleranceAndFeedbackLoopGuard();
    void m12TelemetryPropertiesAndMatching();
    void m12NowPlayingIdentityAndQueueListOps();
    void m18ReactiveRevision();
    void m18StrictIdentityPrecedence();
    void m18StopPauseActivity();
    void m18PartyRepeatTransitions();
    // UI Milestone 21: truthful buffered-range telemetry and source-history payload.
    void m21BufferRangeMath();
    void m21BufferRangeTracker();
    void m21ControllerBufferStateMachineAndReset();
    void m21TransferTelemetryNeverOverstates();
    void m21HistoryPayloadIdentityAndPrivacy();
#ifdef PEERPOLIS_HAS_MPV
    void m21MpvCacheNodeParsing();
    // UI Milestone 29: truthful local-availability reporting and auto external fallback.
    void m29ReportsWholeTrackBufferedOncePerActivation();
    void m29SecondPhaseAutoExternalOnPlaybackFailure();
    void m29SecondPhaseIsOneShotAndCanceledOnStop();
    void m29AskModeNeverSecondPhases();
#endif
    // UI Milestone 35: progressive sources, stale tokens, cancellation and memo.
    void m35PartialProgressMergesWithoutAutoPlay();
    void m63PlayReplyPublishesCandidates();
    void m88TemporaryPreviewAttachAndFallback();
    void m89TemporaryPreviewAffinityGuardAndSeedingProps();
    void m35StaleTokenAndLateEventsIgnored();
    void m35CancelKeepsRowsAndClearsLoading();
    void m35MemoInstantRenderAndInvalidation();

    // UI Milestone 56: playback session persistence & restore.
    void m56SessionSnapshotAndRestoreNoAutoplay();
    void m56SaveTriggerCadence();
    void m56PendingResumeAbortPaths();
    // UI Milestone 64: playback comforts reach the backend and fade cleanly.
    void m64ComfortsReachBackendAndFadeOut();
    // UI Milestone 93: end-of-album sleep boundary + preset settings surface.
    void TestM93EndOfAlbumStopsAtAlbumBoundary();
    void TestM93EndOfAlbumContinuesWithinSameAlbum();
    void TestM93PresetSettingsApplyAndShortcuts();
    void m71PublishOnPauseStopAndTrackChange();
    void m71ContinueIsPausedUntilPlay();
    void m71ApplyContinuitySessionReplacesPlayingSession();
};

void TestAudioController::queueEnqueuePlayNextRemoveReorderAndClear() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());

    QVariantList album;
    album.append(makeTrack(QStringLiteral("t1"), QStringLiteral("Track 1"), QStringLiteral("Artist A")));
    album.append(makeTrack(QStringLiteral("t2"), QStringLiteral("Track 2"), QStringLiteral("Artist A")));
    album.append(makeTrack(QStringLiteral("t3"), QStringLiteral("Track 3"), QStringLiteral("Artist A")));

    ctrl.playTrackList(album, 0, false);
    QVERIFY(ctrl.hasCurrentTrack());
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Track 1"));
    QCOMPARE(ctrl.upNextCount(), 2);
    QCOMPARE(ctrl.manualQueueCount(), 0);

    ctrl.addToQueue(makeTrack(QStringLiteral("q1"), QStringLiteral("Queued Back"), QStringLiteral("Artist B")));
    ctrl.playNext(makeTrack(QStringLiteral("q2"), QStringLiteral("Play Next"), QStringLiteral("Artist C")));
    ctrl.addToQueue(makeTrack(QStringLiteral("q3"), QStringLiteral("Queued Last"), QStringLiteral("Artist D")));

    QCOMPARE(ctrl.manualQueueCount(), 3);
    QCOMPARE(ctrl.manualQueueModel()->get(0).value(QStringLiteral("title")).toString(), QStringLiteral("Play Next"));
    QCOMPARE(ctrl.manualQueueModel()->get(1).value(QStringLiteral("title")).toString(), QStringLiteral("Queued Back"));
    QCOMPARE(ctrl.manualQueueModel()->get(2).value(QStringLiteral("title")).toString(), QStringLiteral("Queued Last"));

    ctrl.moveQueueItem(2, 0);
    QCOMPARE(ctrl.manualQueueModel()->get(0).value(QStringLiteral("title")).toString(), QStringLiteral("Queued Last"));
    QCOMPARE(ctrl.manualQueueModel()->get(1).value(QStringLiteral("title")).toString(), QStringLiteral("Play Next"));

    ctrl.removeFromQueue(1);
    QCOMPARE(ctrl.manualQueueCount(), 2);
    QCOMPARE(ctrl.manualQueueModel()->get(1).value(QStringLiteral("title")).toString(), QStringLiteral("Queued Back"));

    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Queued Last"));
    QCOMPARE(ctrl.manualQueueCount(), 1);

    ctrl.clearManualQueue();
    QCOMPARE(ctrl.manualQueueCount(), 0);

    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Track 2"));
}

void TestAudioController::repeatModesAndPreviousThreshold() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("t1"), QStringLiteral("First"), QStringLiteral("Band")));
    tracks.append(makeTrack(QStringLiteral("t2"), QStringLiteral("Second"), QStringLiteral("Band")));

    ctrl.playTrackList(tracks, 0, false);
    QCOMPARE(ctrl.repeatMode(), QStringLiteral("off"));

    ctrl.cycleRepeatMode();
    QCOMPARE(ctrl.repeatMode(), QStringLiteral("all"));

    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Second"));

    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("First"));

    ctrl.setSimulatedPositionMs(12500);
    ctrl.previous();
    QCOMPARE(ctrl.positionMs(), 0LL);
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("First"));

    ctrl.previous();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Second"));

    ctrl.cycleRepeatMode();
    QCOMPARE(ctrl.repeatMode(), QStringLiteral("one"));
    ctrl.cycleRepeatMode();
    QCOMPARE(ctrl.repeatMode(), QStringLiteral("off"));
}

void TestAudioController::shufflePreservesActiveTrackAndCoversAll() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());

    QVariantList tracks;
    for (int i = 0; i < 6; ++i) {
        tracks.append(makeTrack(QStringLiteral("t%1").arg(i), QStringLiteral("Song %1").arg(i), QStringLiteral("Artist")));
    }

    ctrl.playTrackList(tracks, 3, true);
    QVERIFY(ctrl.shuffle());
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Song 3"));
    QCOMPARE(ctrl.upNextCount(), 5);

    QSet<QString> seen;
    seen.insert(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString());
    for (int i = 0; i < 5; ++i) {
        ctrl.next();
        seen.insert(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString());
    }
    QCOMPARE(seen.size(), 6);
}

void TestAudioController::volumeClampAndMuteToggle() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());

    ctrl.setVolume(1.5);
    QCOMPARE(ctrl.volume(), 1.0);
    ctrl.setVolume(-0.2);
    QCOMPARE(ctrl.volume(), 0.0);
    ctrl.setVolume(0.65);
    QVERIFY(qFuzzyCompare(ctrl.volume(), 0.65));

    QVERIFY(!ctrl.muted());
    ctrl.toggleMute();
    QVERIFY(ctrl.muted());
    ctrl.toggleMute();
    QVERIFY(!ctrl.muted());
}

void TestAudioController::syncedLyricsTrackingAndSeekToLyric() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());

    QVariantList lines;
    auto addLine = [&lines](qint64 ts, const QString& text) {
        QVariantMap l;
        l.insert(QStringLiteral("timestamp_ms"), ts);
        l.insert(QStringLiteral("text"), text);
        lines.append(l);
    };
    addLine(2000, QStringLiteral("Line one"));
    addLine(6500, QStringLiteral("Line two"));
    addLine(12000, QStringLiteral("Line three"));

    QVariantMap lyrics;
    lyrics.insert(QStringLiteral("synced_lines"), lines);
    lyrics.insert(QStringLiteral("plain_text"), QStringLiteral("Line one\nLine two\nLine three"));
    lyrics.insert(QStringLiteral("is_instrumental"), false);

    QSignalSpy idxSpy(&ctrl, &AudioController::activeLyricIndexChanged);
    ctrl.setLyricsData(lyrics);

    QVERIFY(ctrl.hasSyncedLyrics());
    QVERIFY(ctrl.hasLyrics());
    QCOMPARE(ctrl.activeLyricIndex(), -1);

    ctrl.setSimulatedPositionMs(1999);
    QCOMPARE(ctrl.activeLyricIndex(), -1);

    ctrl.setSimulatedPositionMs(2000);
    QCOMPARE(ctrl.activeLyricIndex(), 0);

    ctrl.setSimulatedPositionMs(9000);
    QCOMPARE(ctrl.activeLyricIndex(), 1);

    ctrl.setSimulatedPositionMs(15000);
    QCOMPARE(ctrl.activeLyricIndex(), 2);

    ctrl.seekToLyric(1);
    QCOMPARE(ctrl.positionMs(), 6500LL);
    QCOMPARE(ctrl.activeLyricIndex(), 1);
    QVERIFY(idxSpy.count() >= 4);

    ctrl.seekToLyric(99);
    ctrl.seekToLyric(-1);
    QCOMPARE(ctrl.positionMs(), 6500LL);

    ctrl.clearLyrics();
    QVERIFY(!ctrl.hasLyrics());
    QCOMPARE(ctrl.activeLyricIndex(), -1);
}

void TestAudioController::m81KaraokeLineMapping() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());

    QVariantList lines;
    auto addLine = [&lines](qint64 ts, const QString& text) {
        QVariantMap l;
        l.insert(QStringLiteral("timestamp_ms"), ts);
        l.insert(QStringLiteral("text"), text);
        lines.append(l);
    };
    // UI M81: the empty-text entry is an LRC gap marker; it is rendered as
    // spacing but must never become the highlighted line.
    addLine(2000, QStringLiteral("Line A"));
    addLine(3000, QString());
    addLine(4000, QStringLiteral("Line B"));
    addLine(20000, QStringLiteral("Line C"));

    QVariantMap lyrics;
    lyrics.insert(QStringLiteral("synced_lines"), lines);
    lyrics.insert(QStringLiteral("plain_text"), QString());
    lyrics.insert(QStringLiteral("is_instrumental"), false);
    ctrl.setLyricsData(lyrics);
    QCOMPARE(ctrl.lyricsStatus(), QStringLiteral("synced"));
    QCOMPARE(ctrl.hasSyncedLyrics(), true);

    ctrl.setSimulatedPositionMs(1999);
    QCOMPARE(ctrl.activeLyricIndex(), -1);
    ctrl.setSimulatedPositionMs(2000);
    QCOMPARE(ctrl.activeLyricIndex(), 0);
    // Inside the gap marker the previous sung line stays highlighted.
    ctrl.setSimulatedPositionMs(3500);
    QCOMPARE(ctrl.activeLyricIndex(), 0);
    QCOMPARE(ctrl.lyricLineIndexAt(3500), 0);
    ctrl.setSimulatedPositionMs(4000);
    QCOMPARE(ctrl.activeLyricIndex(), 2);
    QCOMPARE(ctrl.lyricLineIndexAt(4000), 2);
    ctrl.setSimulatedPositionMs(20000);
    QCOMPARE(ctrl.activeLyricIndex(), 3);
    ctrl.setSimulatedPositionMs(999999);
    QCOMPARE(ctrl.activeLyricIndex(), 3);

    // Seek by raw index stays valid for gap markers (it jumps to their time).
    ctrl.seekToLyric(1);
    QCOMPARE(ctrl.positionMs(), 3000LL);
    QCOMPARE(ctrl.activeLyricIndex(), 0);
    ctrl.seekToLyric(2);
    QCOMPARE(ctrl.positionMs(), 4000LL);
    QCOMPARE(ctrl.activeLyricIndex(), 2);
    ctrl.seekToLyric(99);
    QCOMPARE(ctrl.positionMs(), 4000LL);

    // A backward seek re-evaluates the line immediately.
    ctrl.setSimulatedPositionMs(1000);
    QCOMPARE(ctrl.activeLyricIndex(), -1);

    // Pause does not move the line.
    ctrl.setSimulatedPositionMs(5000);
    QCOMPARE(ctrl.activeLyricIndex(), 2);
    QSignalSpy indexSpy(&ctrl, &AudioController::activeLyricIndexChanged);
    ctrl.pause();
    QTest::qWait(5);
    QCOMPARE(ctrl.activeLyricIndex(), 2);
    QCOMPARE(indexSpy.count(), 0);

    // Repeat/loop start clears the highlight until the first line arrives.
    ctrl.setSimulatedPositionMs(0);
    QCOMPARE(ctrl.activeLyricIndex(), -1);

    // A track change clears the previous track's lyrics and marks the request.
    ctrl.playTrack(makeTrack(QStringLiteral("t2"), QStringLiteral("Other"), QStringLiteral("Band")));
    QCOMPARE(ctrl.hasSyncedLyrics(), false);
    QCOMPARE(ctrl.activeLyricIndex(), -1);
    QCOMPARE(ctrl.lyricsStatus(), QStringLiteral("unavailable"));
    QCOMPARE(ctrl.lyricsErrorCode(), QStringLiteral("core_offline"));
}

void TestAudioController::m81LyricsStatusContract() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    QCOMPARE(ctrl.lyricsStatus(), QStringLiteral("idle"));

    QVariantMap plainOnly;
    plainOnly.insert(QStringLiteral("synced_lines"), QVariantList{});
    plainOnly.insert(QStringLiteral("plain_text"), QStringLiteral("Line one\nLine two"));
    plainOnly.insert(QStringLiteral("is_instrumental"), false);
    ctrl.setLyricsData(plainOnly);
    QCOMPARE(ctrl.lyricsStatus(), QStringLiteral("plain"));

    QVariantMap instrumental;
    instrumental.insert(QStringLiteral("synced_lines"), QVariantList{});
    instrumental.insert(QStringLiteral("plain_text"), QString());
    instrumental.insert(QStringLiteral("is_instrumental"), true);
    ctrl.setLyricsData(instrumental);
    QCOMPARE(ctrl.lyricsStatus(), QStringLiteral("instrumental"));

    QVariantMap empty;
    empty.insert(QStringLiteral("synced_lines"), QVariantList{});
    empty.insert(QStringLiteral("plain_text"), QString());
    empty.insert(QStringLiteral("is_instrumental"), false);
    ctrl.setLyricsData(empty);
    QCOMPARE(ctrl.lyricsStatus(), QStringLiteral("not_found"));

    ctrl.clearLyrics();
    QCOMPARE(ctrl.lyricsStatus(), QStringLiteral("idle"));
    QVERIFY(ctrl.lyricsErrorCode().isEmpty());
    QVERIFY(ctrl.lyricsErrorMessage().isEmpty());

    // Explicit retry is a no-op without a current track (never a stray request).
    ctrl.reloadLyrics();
    QCOMPARE(ctrl.lyricsStatus(), QStringLiteral("idle"));
}

void TestAudioController::multiTierSourcesFallbackAndStreamTelemetry() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    const QVariantMap tr = makeTrack(QStringLiteral("rec-dl"), QStringLiteral("Digital Love"), QStringLiteral("Daft Punk"), 301000);
    ctrl.playTrack(tr);

    QSignalSpy fallbackSpy(&ctrl, &AudioController::externalFallbackRequested);
    QVariantMap askRes;
    askRes.insert(QStringLiteral("candidates"), QVariantList{});
    askRes.insert(QStringLiteral("external_available"), true);
    askRes.insert(QStringLiteral("external_queried"), false);
    askRes.insert(QStringLiteral("external_fallback_needed"), true);
    ctrl.applyResolveResult(askRes, true);

    QCOMPARE(fallbackSpy.count(), 1);
    QVERIFY(ctrl.externalAvailable());
    QVERIFY(ctrl.externalFallbackNeeded());
    QVERIFY(!ctrl.resolving());
    QVERIFY(ctrl.errorString().contains(QStringLiteral("Sources")));

    // Provider error fallback surfaces actionable error instead of generic message.
    QVariantMap errItem;
    errItem.insert(QStringLiteral("provider_name"), QStringLiteral("Local Jackett"));
    errItem.insert(QStringLiteral("error"), QStringLiteral("HTTP 401"));
    QVariantMap errRes;
    errRes.insert(QStringLiteral("candidates"), QVariantList{});
    errRes.insert(QStringLiteral("external_available"), true);
    errRes.insert(QStringLiteral("external_queried"), true);
    errRes.insert(QStringLiteral("external_fallback_needed"), false);
    errRes.insert(QStringLiteral("provider_errors"), QVariantList{errItem});
    ctrl.applyResolveResult(errRes, true);
    QVERIFY(ctrl.errorString().contains(QStringLiteral("Local Jackett")));
    QVERIFY(ctrl.errorString().contains(QStringLiteral("HTTP 401")));

    QVariantMap cand;
    cand.insert(QStringLiteral("candidate_id"), QStringLiteral("ext:addon-1:abc123:2"));
    cand.insert(QStringLiteral("tier"), 4);
    cand.insert(QStringLiteral("source_label"), QStringLiteral("External Addon"));
    cand.insert(QStringLiteral("provider_name"), QStringLiteral("Local Music Addon"));
    cand.insert(QStringLiteral("provider_kind"), QStringLiteral("http_addon"));
    cand.insert(QStringLiteral("delivery"), QStringLiteral("debrid"));
    cand.insert(QStringLiteral("debrid_provider_name"), QStringLiteral("Real-Debrid"));
    cand.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));
    cand.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    cand.insert(QStringLiteral("bitrate_kbps"), 980);
    cand.insert(QStringLiteral("sample_rate_hz"), 44100);
    cand.insert(QStringLiteral("bit_depth"), 16);
    cand.insert(QStringLiteral("channels"), 2);
    cand.insert(QStringLiteral("quality_probed"), true);
    cand.insert(QStringLiteral("seeders"), 44);
    cand.insert(QStringLiteral("leechers"), 6);
    cand.insert(QStringLiteral("active_peers"), 50);
    cand.insert(QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/external/abc123/2"));

    ctrl.applyResolvedStream(cand);
    QCOMPARE(ctrl.streamTier(), 4);
    QCOMPARE(ctrl.streamCodec(), QStringLiteral("FLAC"));
    QCOMPARE(ctrl.streamBitrateKbps(), 980);
    QCOMPARE(ctrl.streamSampleRateHz(), 44100);
    QCOMPARE(ctrl.streamBitDepth(), 16);
    QCOMPARE(ctrl.streamChannels(), 2);
    QCOMPARE(ctrl.streamQualityProbed(), true);
    QCOMPARE(ctrl.streamSeeders(), 44);
    QCOMPARE(ctrl.streamLeechers(), 6);
    QCOMPARE(ctrl.streamActivePeers(), 50);
    QCOMPARE(ctrl.streamVisibility(), QStringLiteral("PUBLIC_OPEN"));
    QCOMPARE(ctrl.streamProviderName(), QStringLiteral("Local Music Addon"));
    QCOMPARE(ctrl.streamProviderKind(), QStringLiteral("http_addon"));
    QCOMPARE(ctrl.streamDelivery(), QStringLiteral("debrid"));
    QCOMPARE(ctrl.streamDebridProviderName(), QStringLiteral("Real-Debrid"));
    QCOMPARE(ctrl.activeCandidateId(), QStringLiteral("ext:addon-1:abc123:2"));
}

void TestAudioController::seekRelativeClampsAndEmitsSeeked() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    ctrl.playTrack(makeTrack(QStringLiteral("t-seek"), QStringLiteral("Seek Track"), QStringLiteral("Artist"), 120000));

    QSignalSpy seekSpy(&ctrl, &AudioController::seeked);

    ctrl.seekToMs(30000);
    QCOMPARE(ctrl.positionMs(), 30000LL);
    QCOMPARE(seekSpy.count(), 1);
    QCOMPARE(seekSpy.last().at(0).toLongLong(), 30000LL);

    ctrl.seekRelativeMs(10000);
    QCOMPARE(ctrl.positionMs(), 40000LL);
    QCOMPARE(seekSpy.count(), 2);

    ctrl.seekRelativeMs(-50000);
    QCOMPARE(ctrl.positionMs(), 0LL);

    ctrl.seekRelativeMs(200000);
    QCOMPARE(ctrl.positionMs(), 120000LL);
}

void TestAudioController::prefetchTriggerAndStaleTokenInvalidation() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.setEarlyPrefetchEnabledForTest(false);

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("g1"), QStringLiteral("Track One"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("g2"), QStringLiteral("Track Two"), QStringLiteral("Artist"), 210000));
    tracks.append(makeTrack(QStringLiteral("g3"), QStringLiteral("Track Three"), QStringLiteral("Artist"), 180000));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);

    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c1"), QStringLiteral("http://127.0.0.1:17420/stream/g/1")));

    // Prefetch lead is now 20s: 179999ms (dur - 20001) must NOT trigger yet.
    ctrl.setSimulatedPositionMs(179999);
    QCOMPARE(preloadSpy.count(), 0);

    // 20s before EOF (180000ms) MUST trigger prefetch for Track Two.
    ctrl.setSimulatedPositionMs(180000);
    QCOMPARE(preloadSpy.count(), 1);
    QCOMPARE(preloadSpy.last().at(0).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Track Two"));
    const quint64 firstToken = preloadSpy.last().at(1).toULongLong();
    QVERIFY(firstToken > 0);

    // Mutating the queue (playNext) invalidates firstToken and clears backend nextSource.
    const int clearsBefore = mock->clearNextSourceCalls;
    ctrl.playNext(makeTrack(QStringLiteral("q-urgent"), QStringLiteral("Urgent Track"), QStringLiteral("DJ"), 150000));
    QVERIFY(mock->clearNextSourceCalls > clearsBefore);

    // Late async response carrying stale firstToken MUST be ignored!
    ctrl.applyPreloadedStream(firstToken, makeCandidate(QStringLiteral("c2-stale"), QStringLiteral("http://127.0.0.1:17420/stream/g/stale")));
    QVERIFY(mock->nextSource.isEmpty());
    QCOMPARE(mock->setNextSourceCalls, 0);

    // Next position tick past threshold re-triggers for Urgent Track with a fresh token.
    ctrl.setSimulatedPositionMs(186000);
    QCOMPARE(preloadSpy.count(), 2);
    QCOMPARE(preloadSpy.last().at(0).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Urgent Track"));
    const quint64 secondToken = preloadSpy.last().at(1).toULongLong();
    QVERIFY(secondToken > firstToken);

    ctrl.applyPreloadedStream(secondToken, makeCandidate(QStringLiteral("c-urgent"), QStringLiteral("http://127.0.0.1:17420/stream/g/urgent")));
    QCOMPARE(mock->nextSource, QUrl(QStringLiteral("http://127.0.0.1:17420/stream/g/urgent")));
    QCOMPARE(mock->setNextSourceCalls, 1);

    // Toggling shuffle, repeat, or manual next must invalidate and clear nextSource.
    ctrl.setShuffle(true);
    QVERIFY(mock->nextSource.isEmpty());
}

void TestAudioController::m85YoutubeAffinityWarmsNextImmediately() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    AudioController ctrl(std::move(mockOwner));

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("yt1"), QStringLiteral("To -."), QStringLiteral("Glass Prism"), 120000));
    tracks.append(makeTrack(QStringLiteral("yt2"), QStringLiteral("Hymn"), QStringLiteral("Glass Prism"), 110000));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);
    ctrl.playTrackList(tracks, 0, false);
    QVariantMap yt = makeCandidate(QStringLiteral("yt-c1"), QStringLiteral("http://127.0.0.1:17420/stream/youtube/1"));
    yt.insert(QStringLiteral("provider_kind"), QStringLiteral("youtube_music"));
    yt.insert(QStringLiteral("provider_name"), QStringLiteral("YouTube Music"));
    yt.insert(QStringLiteral("delivery"), QStringLiteral("youtube_music"));
    yt.insert(QStringLiteral("youtube_album_id"), QStringLiteral("MPREb_album"));
    ctrl.applyResolvedStream(yt);

    // The next track is warmed as soon as the current stream is ready, without
    // waiting for the 20 s EOF window.
    QCOMPARE(preloadSpy.count(), 1);
    QCOMPARE(preloadSpy.last().at(0).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Hymn"));
    const QVariantMap req = ctrl.lastPrefetchRequest();
    const QVariantMap affinity = req.value(QStringLiteral("source_affinity")).toMap();
    QCOMPARE(affinity.value(QStringLiteral("kind")).toString(), QStringLiteral("youtube_music"));
    QCOMPARE(affinity.value(QStringLiteral("youtube_album_id")).toString(), QStringLiteral("MPREb_album"));

    // Position ticks before EOF must not duplicate or re-source the warm entry.
    ctrl.setSimulatedPositionMs(1000);
    QCOMPARE(preloadSpy.count(), 1);
}

void TestAudioController::prefetchShortTrackHalfTriggerAndSeamlessCommit() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.setEarlyPrefetchEnabledForTest(false);

    QVariantList tracks;
    // Short 10s interlude (<= 40s) -> must trigger at 50% of duration (5000ms).
    tracks.append(makeTrack(QStringLiteral("s1"), QStringLiteral("Intro Interlude"), QStringLiteral("Band"), 10000));
    tracks.append(makeTrack(QStringLiteral("s2"), QStringLiteral("Main Song"), QStringLiteral("Band"), 240000));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);

    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("cs1"), QStringLiteral("http://127.0.0.1:17420/stream/s/1")));

    ctrl.setSimulatedPositionMs(4999);
    QCOMPARE(preloadSpy.count(), 0);

    ctrl.setSimulatedPositionMs(5000);
    QCOMPARE(preloadSpy.count(), 1);
    const quint64 token = preloadSpy.last().at(1).toULongLong();

    QVariantMap rg2;
    rg2.insert(QStringLiteral("track_gain_db"), -5.5);
    rg2.insert(QStringLiteral("track_peak"), 0.92);
    const QString url2 = QStringLiteral("http://127.0.0.1:17420/stream/s/2");
    ctrl.applyPreloadedStream(token, makeCandidate(QStringLiteral("cs2"), url2, rg2));
    QCOMPARE(mock->nextSource, QUrl(url2));

    // Simulate backend gapless transition -> commits track without calling stop() or setSource().
    const int stopsBefore = mock->stopCalls;
    const int setSourcesBefore = mock->setSourceCalls;
    mock->triggerGaplessTransition(QUrl(url2));

    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Main Song"));
    QCOMPARE(ctrl.currentStreamUrl(), QUrl(url2));
    QCOMPARE(mock->stopCalls, stopsBefore);
    QCOMPARE(mock->setSourceCalls, setSourcesBefore);
    QVERIFY(ctrl.replayGainApplied());
    QVERIFY(std::abs(ctrl.activeReplayGainDb() - (-5.5)) < 1e-3);
    QVERIFY(std::abs(mock->lastReplayGainDb - (-5.5)) < 1e-3);
}

void TestAudioController::prefetchTriggersTwentySecondsBeforeEofWithoutGaplessOrCrossfade() {
    // Emulates the Qt Multimedia backend shape: no gapless handoff, no crossfade support.
    auto mockOwner = std::make_unique<MockAudioBackend>(false, false, false);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.setEarlyPrefetchEnabledForTest(false);

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("p1"), QStringLiteral("Prefetch One"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("p2"), QStringLiteral("Prefetch Two"), QStringLiteral("Artist"), 200000));
    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("pc1"), QStringLiteral("http://127.0.0.1:17420/stream/p/1")));
    QVERIFY(!ctrl.supportsGapless());
    QCOMPARE(ctrl.gaplessEnabled(), true);
    QCOMPARE(ctrl.crossfadeSec(), 0.0);

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);
    QSignalSpy prefetchSpy(&ctrl, &AudioController::prefetchChanged);

    ctrl.setSimulatedPositionMs(179999);
    QCOMPARE(preloadSpy.count(), 0);
    QVERIFY(!ctrl.prefetchActive());

    ctrl.setSimulatedPositionMs(180000);
    QCOMPARE(preloadSpy.count(), 1);
    QVERIFY(ctrl.prefetchActive());
    QCOMPARE(ctrl.prefetchTrackTitle(), QStringLiteral("Prefetch Two"));
    QVERIFY(prefetchSpy.count() >= 1);

    const quint64 token = preloadSpy.last().at(1).toULongLong();
    QVERIFY(token > 0);
    QCOMPARE(preloadSpy.last().at(0).toMap().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("p2"));

    const QVariantMap req = ctrl.lastPrefetchRequest();
    QCOMPARE(req.value(QStringLiteral("request_token")).toULongLong(), token);
    QCOMPARE(req.value(QStringLiteral("track")).toMap().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("p1"));
    QCOMPARE(req.value(QStringLiteral("next_track")).toMap().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("p2"));
    QCOMPARE(req.value(QStringLiteral("queue_kind")).toString(), QStringLiteral("context"));
    QCOMPARE(req.value(QStringLiteral("position_ms")).toLongLong(), 180000LL);
    QCOMPARE(req.value(QStringLiteral("duration_ms")).toLongLong(), 200000LL);
    QCOMPARE(req.value(QStringLiteral("gapless_handoff")).toBool(), false);
    QCOMPARE(mock->setNextSourceCalls, 0);

    // One in-flight prefetch only; further position ticks must not re-trigger.
    ctrl.setSimulatedPositionMs(181000);
    QCOMPARE(preloadSpy.count(), 1);
}

void TestAudioController::prefetchPartyModeDoesNotTrigger() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    AudioController ctrl(std::move(mockOwner));
    ctrl.setEarlyPrefetchEnabledForTest(false);

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("party-p1"), QStringLiteral("Party One"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("party-p2"), QStringLiteral("Party Two"), QStringLiteral("Artist"), 200000));
    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("party-c1"), QStringLiteral("http://127.0.0.1:17420/stream/party/1")));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);
    ctrl.setPartyMode(true, false);
    ctrl.setSimulatedPositionMs(180000);
    ctrl.setSimulatedPositionMs(190000);

    QCOMPARE(preloadSpy.count(), 0);
    QVERIFY(!ctrl.prefetchActive());
    QVERIFY(ctrl.lastPrefetchRequest().isEmpty());
}

void TestAudioController::prefetchQueueKindsForContextRadioAndManual() {
    const auto makeAlbum = []() {
        QVariantList tracks;
        tracks.append(makeTrack(QStringLiteral("k1"), QStringLiteral("Kind One"), QStringLiteral("Artist"), 200000));
        tracks.append(makeTrack(QStringLiteral("k2"), QStringLiteral("Kind Two"), QStringLiteral("Artist"), 200000));
        tracks.append(makeTrack(QStringLiteral("k3"), QStringLiteral("Kind Three"), QStringLiteral("Artist"), 200000));
        return tracks;
    };
    const QVariantMap candidate = makeCandidate(QStringLiteral("kind-c1"), QStringLiteral("http://127.0.0.1:17420/stream/kind/1"));

    // Context queue (playTrackList) -> "context".
    {
        AudioController ctrl(std::make_unique<MockAudioBackend>());
    ctrl.setEarlyPrefetchEnabledForTest(false);
        ctrl.playTrackList(makeAlbum(), 0, false);
        ctrl.applyResolvedStream(candidate);
        ctrl.setSimulatedPositionMs(180000);
        QCOMPARE(ctrl.lastPrefetchRequest().value(QStringLiteral("queue_kind")).toString(), QStringLiteral("context"));
        QCOMPARE(ctrl.lastPrefetchRequest().value(QStringLiteral("next_track")).toMap().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("k2"));
    }

    // Auto-Radio queue (startRadioQueue) -> "radio".
    {
        AudioController ctrl(std::make_unique<MockAudioBackend>());
        QVariantMap seed;
        seed.insert(QStringLiteral("seed_type"), QStringLiteral("artist"));
        seed.insert(QStringLiteral("artist_mbid"), QStringLiteral("kind-seed"));
        ctrl.startRadioQueue(seed, QStringLiteral("Kind Radio"), makeAlbum(), QStringLiteral("kind-session"));
        ctrl.applyResolvedStream(candidate);
        ctrl.setSimulatedPositionMs(180000);
        QCOMPARE(ctrl.lastPrefetchRequest().value(QStringLiteral("queue_kind")).toString(), QStringLiteral("radio"));
    }

    // Manual queue entry wins over the context kind -> "manual".
    {
        AudioController ctrl(std::make_unique<MockAudioBackend>());
        ctrl.playTrackList(makeAlbum(), 0, false);
        ctrl.applyResolvedStream(candidate);
        ctrl.addToQueue(makeTrack(QStringLiteral("manual-q"), QStringLiteral("Manual Queued"), QStringLiteral("Artist"), 150000));
        ctrl.setSimulatedPositionMs(180000);
        QCOMPARE(ctrl.lastPrefetchRequest().value(QStringLiteral("queue_kind")).toString(), QStringLiteral("manual"));
        QCOMPARE(ctrl.lastPrefetchRequest().value(QStringLiteral("next_track")).toMap().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("manual-q"));
    }
}

void TestAudioController::prefetchUpdatedEventAppliesCandidateOnlyForGaplessHandoff() {
    CoreBridge bridge;
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.setEarlyPrefetchEnabledForTest(false);
    ctrl.attachCoreBridge(&bridge);

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("h1"), QStringLiteral("Handoff One"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("h2"), QStringLiteral("Handoff Two"), QStringLiteral("Artist"), 200000));
    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("handoff-c1"), QStringLiteral("http://127.0.0.1:17420/stream/h/1")));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);
    ctrl.setSimulatedPositionMs(180000);
    QCOMPARE(preloadSpy.count(), 1);
    const quint64 token = preloadSpy.last().at(1).toULongLong();
    QCOMPARE(ctrl.lastPrefetchRequest().value(QStringLiteral("gapless_handoff")).toBool(), true);

    const QVariantMap candidate = makeCandidate(QStringLiteral("handoff-c2"), QStringLiteral("http://127.0.0.1:17420/stream/h/2"));

    // A stale-token event must never touch setNextSource.
    bridge.prefetchUpdated(prefetchEventJson(makePrefetchUpdate(token + 7, QStringLiteral("ready"), true, candidate)));
    QVERIFY(mock->nextSource.isEmpty());
    QCOMPARE(mock->setNextSourceCalls, 0);
    QVERIFY(!ctrl.prefetchReady());

    // The matching token + ready + candidate commits through the gapless handoff.
    bridge.prefetchUpdated(prefetchEventJson(makePrefetchUpdate(token, QStringLiteral("ready"), true, candidate)));
    QCOMPARE(mock->nextSource, QUrl(QStringLiteral("http://127.0.0.1:17420/stream/h/2")));
    QCOMPARE(mock->setNextSourceCalls, 1);
    QVERIFY(ctrl.prefetchReady());

    // A duplicate (already-committed) ready event is ignored by the state check.
    bridge.prefetchUpdated(prefetchEventJson(makePrefetchUpdate(token, QStringLiteral("ready"), true, candidate)));
    QCOMPARE(mock->setNextSourceCalls, 1);
}

void TestAudioController::prefetchReadyEventWithoutGaplessHandoffStaysDataOnly() {
    CoreBridge bridge;
    auto mockOwner = std::make_unique<MockAudioBackend>(false, false, false);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.setEarlyPrefetchEnabledForTest(false);
    ctrl.attachCoreBridge(&bridge);

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("d1"), QStringLiteral("Data One"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("d2"), QStringLiteral("Data Two"), QStringLiteral("Artist"), 200000));
    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("data-c1"), QStringLiteral("http://127.0.0.1:17420/stream/d/1")));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);
    ctrl.setSimulatedPositionMs(180000);
    const quint64 token = preloadSpy.last().at(1).toULongLong();
    QCOMPARE(ctrl.lastPrefetchRequest().value(QStringLiteral("gapless_handoff")).toBool(), false);

    const QVariantMap candidate = makeCandidate(QStringLiteral("data-c2"), QStringLiteral("http://127.0.0.1:17420/stream/d/2"));
    bridge.prefetchUpdated(prefetchEventJson(makePrefetchUpdate(token, QStringLiteral("ready"), true, candidate)));

    // No gapless handoff: readiness is data-only, playback still resolves normally later.
    QVERIFY(mock->nextSource.isEmpty());
    QCOMPARE(mock->setNextSourceCalls, 0);
    QVERIFY(ctrl.prefetchActive());
    QVERIFY(ctrl.prefetchReady());
    QCOMPARE(ctrl.prefetchTrackTitle(), QStringLiteral("Data Two"));
}

void TestAudioController::prefetchTimeoutReturnsToIdleAndIgnoresLateEvent() {
    CoreBridge bridge;
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.setEarlyPrefetchEnabledForTest(false);
    ctrl.attachCoreBridge(&bridge);
    ctrl.setPrefetchTimeoutIntervalMsForTest(40);

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("to1"), QStringLiteral("Timeout One"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("to2"), QStringLiteral("Timeout Two"), QStringLiteral("Artist"), 200000));
    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("timeout-c1"), QStringLiteral("http://127.0.0.1:17420/stream/t/1")));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);
    ctrl.setSimulatedPositionMs(180000);
    QCOMPARE(preloadSpy.count(), 1);
    const quint64 token = preloadSpy.last().at(1).toULongLong();
    QVERIFY(ctrl.prefetchActive());

    // No prefetch.updated within the (shortened) watchdog window -> Idle.
    QTRY_VERIFY_WITH_TIMEOUT(!ctrl.prefetchActive(), 2000);
    QVERIFY(ctrl.currentPreloadToken() != token);
    QVERIFY(!ctrl.prefetchReady());

    // A late event carrying the expired token must be ignored.
    const QVariantMap candidate = makeCandidate(QStringLiteral("timeout-c2"), QStringLiteral("http://127.0.0.1:17420/stream/t/2"));
    bridge.prefetchUpdated(prefetchEventJson(makePrefetchUpdate(token, QStringLiteral("ready"), true, candidate)));
    QVERIFY(mock->nextSource.isEmpty());
    QCOMPARE(mock->setNextSourceCalls, 0);
    QVERIFY(!ctrl.prefetchReady());
    QVERIFY(!ctrl.prefetchActive());
}

void TestAudioController::prefetchCancellationSemantics() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY(bridge.start(makeOfflineCoreConfig(tempDir)));

    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.setEarlyPrefetchEnabledForTest(false);
    ctrl.attachCoreBridge(&bridge);

    QSignalSpy callSpy(&bridge, &CoreBridge::callFinished);
    const auto callCount = [&callSpy](const QString& method) {
        int count = 0;
        for (const QList<QVariant>& args : callSpy) {
            if (args.at(1).toString() == method) {
                ++count;
            }
        }
        return count;
    };

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("c1"), QStringLiteral("Cancel One"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("c2"), QStringLiteral("Cancel Two"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("c3"), QStringLiteral("Cancel Three"), QStringLiteral("Artist"), 200000));
    tracks.append(makeTrack(QStringLiteral("c4"), QStringLiteral("Cancel Four"), QStringLiteral("Artist"), 200000));
    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("cancel-c1"), QStringLiteral("http://127.0.0.1:17420/stream/c/1")));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);
    ctrl.setSimulatedPositionMs(180000);
    QCOMPARE(preloadSpy.count(), 1);
    QVERIFY(ctrl.prefetchActive());

    // 1. The prefetched track itself becomes current -> its warm entry must survive (no cancel).
    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("c2"));
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("cancel-c2"), QStringLiteral("http://127.0.0.1:17420/stream/c/2")));
    QTRY_VERIFY_WITH_TIMEOUT(callCount(QStringLiteral("stream.prefetch")) == 1, 3000);
    QCOMPARE(callCount(QStringLiteral("stream.prefetch.cancel")), 0);

    // 2. Skipping away from the prefetched track cancels exactly once.
    ctrl.setRepeatMode(QStringLiteral("one"));
    ctrl.setSimulatedPositionMs(180000);
    QCOMPARE(preloadSpy.count(), 2);
    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("c3"));
    QTRY_VERIFY_WITH_TIMEOUT(callCount(QStringLiteral("stream.prefetch.cancel")) == 1, 3000);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("cancel-c3"), QStringLiteral("http://127.0.0.1:17420/stream/c/3")));

    // 3. Seeking cancels the in-flight prefetch exactly once.
    ctrl.setRepeatMode(QStringLiteral("off"));
    ctrl.setSimulatedPositionMs(180000);
    QCOMPARE(preloadSpy.count(), 3);
    ctrl.seekRelativeMs(-1000);
    QTRY_VERIFY_WITH_TIMEOUT(callCount(QStringLiteral("stream.prefetch.cancel")) == 2, 3000);

    // 4. Clearing the manual queue cancels the in-flight manual prefetch exactly once.
    ctrl.addToQueue(makeTrack(QStringLiteral("manual-poison"), QStringLiteral("Manual Poison"), QStringLiteral("Artist"), 200000));
    ctrl.setSimulatedPositionMs(180001);
    QCOMPARE(preloadSpy.count(), 4);
    QCOMPARE(ctrl.lastPrefetchRequest().value(QStringLiteral("queue_kind")).toString(), QStringLiteral("manual"));
    ctrl.clearManualQueue();
    QTRY_VERIFY_WITH_TIMEOUT(callCount(QStringLiteral("stream.prefetch.cancel")) == 3, 3000);
    QTRY_VERIFY_WITH_TIMEOUT(callCount(QStringLiteral("stream.prefetch")) == 4, 3000);

    bridge.stop();
    Q_UNUSED(mock);
}

void TestAudioController::coreBridgeCapabilityMapsInitializedForEveryFeature() {
    // QML binds these maps before the first daemon.status arrives: every feature must exist so a
    // capability notice never reads an undefined property.
    CoreBridge bridge;
    const QVariantMap caps = bridge.daemonCapabilities();
    QCOMPARE(caps.value(QStringLiteral("probed")).toBool(), false);
    QCOMPARE(caps.value(QStringLiteral("daemon_version")).toString(), QString());
    const QStringList features{
        QStringLiteral("external_streams"),
        QStringLiteral("transfers"),
        QStringLiteral("debrid"),
        QStringLiteral("global_shares"),
        QStringLiteral("storage_config"),
    };
    for (const QString& feature : features) {
        const QVariantMap entry = caps.value(feature).toMap();
        QVERIFY2(!entry.isEmpty(), qPrintable(feature));
        QCOMPARE(entry.value(QStringLiteral("supported")).toBool(), false);
        QCOMPARE(entry.value(QStringLiteral("message")).toString(), QString());
        QCOMPARE(bridge.daemonCapabilityMessages().value(feature).toString(), QString());
    }
}

void TestAudioController::crossfadeClampingStateTransitionsAndCancellation() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    // Clamping to [0, 12] seconds.
    ctrl.setCrossfadeSec(-3.0);
    QCOMPARE(ctrl.crossfadeSec(), 0.0);
    ctrl.setCrossfadeSec(25.0);
    QCOMPARE(ctrl.crossfadeSec(), 12.0);
    QCOMPARE(mock->lastCrossfadeSec, 12.0);
    ctrl.setCrossfadeSec(4.0);
    QCOMPARE(ctrl.crossfadeSec(), 4.0);

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("cf1"), QStringLiteral("Song A"), QStringLiteral("Artist"), 60000));
    tracks.append(makeTrack(QStringLiteral("cf2"), QStringLiteral("Song B"), QStringLiteral("Artist"), 60000));

    QSignalSpy preloadSpy(&ctrl, &AudioController::nextTrackPreloadRequested);

    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("cf-c1"), QStringLiteral("http://127.0.0.1:17420/stream/cf/1")));
    QCOMPARE(ctrl.crossfadeState(), QStringLiteral("idle"));

    // Pre-resolve triggers ahead of crossfade window, without gapless append because crossfade > 0.
    ctrl.setSimulatedPositionMs(46000);
    QCOMPARE(preloadSpy.count(), 1);
    const quint64 token = preloadSpy.last().at(1).toULongLong();
    ctrl.applyPreloadedStream(token, makeCandidate(QStringLiteral("cf-c2"), QStringLiteral("http://127.0.0.1:17420/stream/cf/2")));
    QVERIFY(mock->nextSource.isEmpty());

    // Entering final 4000ms transitions to fading_out and lowers crossfade gain.
    ctrl.setSimulatedPositionMs(58000);
    QCOMPARE(ctrl.crossfadeState(), QStringLiteral("fading_out"));
    QVERIFY(std::abs(mock->lastCrossfadeGain - 0.5) < 0.05);

    // Reaching EOF transitions immediately to Song B in fading_in state starting at gain 0.0.
    ctrl.setSimulatedPositionMs(60000);
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Song B"));
    QCOMPARE(ctrl.crossfadeState(), QStringLiteral("fading_in"));
    QVERIFY(mock->lastCrossfadeGain <= 0.1);

    // Manual stop cancels fade cleanly and restores gain to 1.0.
    ctrl.stop();
    QCOMPARE(ctrl.crossfadeState(), QStringLiteral("idle"));
    QCOMPARE(mock->lastCrossfadeGain, 1.0);
}

void TestAudioController::eqClampingReplayGainScalingAndLocaleSafeLavfi() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    // 1. 10-band EQ clamping [-12, +12] and preamp clamping [-6, +6].
    ctrl.setEqEnabled(true);
    ctrl.setEqBand(0, 20.0);
    ctrl.setEqBand(9, -19.5);
    QCOMPARE(mock->lastEqEnabled, true);
    QCOMPARE(mock->lastEqBands[0], 12.0);
    QCOMPARE(mock->lastEqBands[9], -12.0);

    QVariantList bands;
    for (int i = 0; i < 10; ++i) {
        bands.append(i % 2 == 0 ? 3.25 : -2.75);
    }
    ctrl.setEqBands(bands, 11.0);
    QCOMPARE(mock->lastEqPreampDb, 6.0);
    QCOMPARE(mock->lastEqBands[0], 3.25);
    QCOMPARE(mock->lastEqBands[1], -2.75);

    // 2. ReplayGain peak-safe scaling.
    const double safeLinear = peerpolis::audio::computePeakSafeLinearScale(6.0, 0.8, true);
    QVERIFY(safeLinear * 0.8 <= 1.0 + 1e-6);
    QVERIFY(std::abs(safeLinear - 1.25) < 1e-4);

    // 3. Locale-safe lavfi filter graph formatting under comma-decimal pt_BR locale!
    const QLocale prevLocale = QLocale();
    QLocale::setDefault(QLocale(QLocale::Portuguese, QLocale::Brazil));

    const std::array<double, 10> testBands = {4.5, 3.25, 1.5, -1.25, -2.5, 0.0, 1.75, 2.5, 3.5, 4.25};
    const QString graph = peerpolis::audio::buildLavfiAudioFilterGraph(
        true,
        testBands,
        -2.5,
        -4.25,
        0.95,
        true
    );

    QLocale::setDefault(prevLocale);

    QVERIFY2(graph.startsWith(QStringLiteral("lavfi=[")) && graph.endsWith(QLatin1Char(']')), qPrintable(graph));
    QVERIFY2(graph.contains(QStringLiteral("volume=-6.75dB")), qPrintable(graph));
    QVERIFY2(graph.contains(QStringLiteral("equalizer=f=31:t=o:w=1:g=4.50")), qPrintable(graph));
    QVERIFY2(graph.contains(QStringLiteral("equalizer=f=62:t=o:w=1:g=3.25")), qPrintable(graph));
    QVERIFY2(graph.contains(QStringLiteral("equalizer=f=16000:t=o:w=1:g=4.25")), qPrintable(graph));
    QVERIFY2(graph.contains(QStringLiteral("alimiter=limit=0.99:attack=5:release=50:level=disabled")), qPrintable(graph));
    // Verify no Brazilian-Portuguese comma decimals leaked into any numeric value.
    QVERIFY2(!graph.contains(QStringLiteral("4,50")), qPrintable(graph));
    QVERIFY2(!graph.contains(QStringLiteral("-6,75")), qPrintable(graph));

    // Bit-perfect passthrough when EQ disabled and ReplayGain is 0 dB.
    const std::array<double, 10> flat{};
    const QString bypass = peerpolis::audio::buildLavfiAudioFilterGraph(false, flat, 0.0, 0.0, 1.0, true);
    QVERIFY(bypass.isEmpty());
}

void TestAudioController::scrobbleThresholdSingleFireAndScrubProtection() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    AudioController ctrl(std::move(mockOwner));

    QSignalSpy scrobbleSpy(&ctrl, &AudioController::scrobbleThresholdReached);

    // 1. Short track (< 30s) MUST NEVER emit scrobbleThresholdReached.
    ctrl.playTrack(makeTrack(QStringLiteral("short-1"), QStringLiteral("Interlude"), QStringLiteral("Artist"), 20000));
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c-short"), QStringLiteral("file:///tmp/short.flac")));
    ctrl.setSimulatedDurationMs(20000);
    ctrl.advanceSimulatedPlaybackMs(19000);
    QCOMPARE(scrobbleSpy.count(), 0);

    // 2. Standard 200s track -> scrubbing past 50% (100s) MUST add 0ms and NOT emit!
    ctrl.playTrack(makeTrack(QStringLiteral("std-1"), QStringLiteral("One More Time"), QStringLiteral("Daft Punk"), 200000));
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c-std"), QStringLiteral("file:///tmp/std.flac")));
    ctrl.setSimulatedDurationMs(200000);
    ctrl.seekToMs(150000);
    QCOMPARE(scrobbleSpy.count(), 0);

    // Continuous playback < 100s still does not emit.
    ctrl.advanceSimulatedPlaybackMs(40000);
    QCOMPARE(scrobbleSpy.count(), 0);

    // Crossing 100s accumulated continuous playback emits EXACTLY ONCE.
    ctrl.advanceSimulatedPlaybackMs(60000);
    QCOMPARE(scrobbleSpy.count(), 1);
    const QList<QVariant> firstArgs = scrobbleSpy.at(0);
    QCOMPARE(firstArgs.at(0).toMap().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("std-1"));
    QVERIFY(firstArgs.at(1).toLongLong() >= 100000);

    // Further playback, pause/resume, and seeks MUST NOT double-fire for the same track.
    ctrl.pause();
    ctrl.play();
    ctrl.seekToMs(50000);
    ctrl.advanceSimulatedPlaybackMs(80000);
    QCOMPARE(scrobbleSpy.count(), 1);

    // 3. Long 600s track resets latch and fires at 240s (< 50% of 600s).
    ctrl.playTrack(makeTrack(QStringLiteral("long-1"), QStringLiteral("Echoes"), QStringLiteral("Pink Floyd"), 600000));
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c-long"), QStringLiteral("file:///tmp/long.flac")));
    ctrl.setSimulatedDurationMs(600000);
    ctrl.advanceSimulatedPlaybackMs(230000);
    QCOMPARE(scrobbleSpy.count(), 1);
    ctrl.advanceSimulatedPlaybackMs(15000);
    QCOMPARE(scrobbleSpy.count(), 2);
    QCOMPARE(scrobbleSpy.at(1).at(0).toMap().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("long-1"));
}

void TestAudioController::radioModeQueueRefillThreshold() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    AudioController ctrl(std::move(mockOwner));

    QSignalSpy radioStateSpy(&ctrl, &AudioController::radioStateChanged);
    QSignalSpy refillSpy(&ctrl, &AudioController::radioRefillNeeded);

    QVariantMap seed;
    seed.insert(QStringLiteral("seed_type"), QStringLiteral("artist"));
    seed.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-seed"));
    seed.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));

    QVariantList initial;
    initial.append(makeTrack(QStringLiteral("r1"), QStringLiteral("Radio 1"), QStringLiteral("Daft Punk")));
    initial.append(makeTrack(QStringLiteral("r2"), QStringLiteral("Radio 2"), QStringLiteral("Justice")));
    initial.append(makeTrack(QStringLiteral("r3"), QStringLiteral("Radio 3"), QStringLiteral("Air")));
    initial.append(makeTrack(QStringLiteral("r4"), QStringLiteral("Radio 4"), QStringLiteral("Kavinsky")));

    // Starting with 4 tracks -> current=r1, upNextCount=3 -> refill NOT triggered yet.
    ctrl.startRadioQueue(seed, QStringLiteral("Daft Punk Radio"), initial, QStringLiteral("sess-1"));
    QCOMPARE(ctrl.radioActive(), true);
    QCOMPARE(ctrl.radioSeedLabel(), QStringLiteral("Daft Punk Radio"));
    QVERIFY(radioStateSpy.count() >= 1);
    QCOMPARE(ctrl.upNextCount(), 3);
    QCOMPARE(refillSpy.count(), 0);

    // Advance once -> upNextCount drops to 2 (< 3) -> emits radioRefillNeeded ONCE!
    ctrl.next();
    QCOMPARE(ctrl.upNextCount(), 2);
    QCOMPARE(refillSpy.count(), 1);
    const QStringList recentKeys = refillSpy.at(0).at(1).toStringList();
    QVERIFY(recentKeys.contains(QStringLiteral("r1")));
    QVERIFY(recentKeys.contains(QStringLiteral("r2")));

    // Advancing again while refill is already in flight MUST NOT double-emit.
    ctrl.next();
    QCOMPARE(ctrl.upNextCount(), 1);
    QCOMPARE(refillSpy.count(), 1);

    // Appending a new radio batch grows Up Next and clears the in-flight latch.
    QVariantList more;
    more.append(makeTrack(QStringLiteral("r5"), QStringLiteral("Radio 5"), QStringLiteral("Phoenix")));
    more.append(makeTrack(QStringLiteral("r6"), QStringLiteral("Radio 6"), QStringLiteral("SebastiAn")));
    more.append(makeTrack(QStringLiteral("r7"), QStringLiteral("Radio 7"), QStringLiteral("Breakbot")));
    ctrl.appendRadioTracks(more);
    QCOMPARE(ctrl.upNextCount(), 4);

    // Stopping radio clears active state & label cleanly.
    ctrl.stopRadio();
    QCOMPARE(ctrl.radioActive(), false);
    QVERIFY(ctrl.radioSeedLabel().isEmpty());
}

void TestAudioController::m94RadioMetadataModeAndEarlySkipFeedback() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY2(bridge.start(makeOfflineCoreConfig(tempDir)), "offline core failed to start");
    QSignalSpy callSpy(&bridge, &CoreBridge::callFinished);
    const auto callCount = [&callSpy](const QString& method) {
        int count = 0;
        for (const QList<QVariant>& args : callSpy) {
            if (args.at(1).toString() == method) {
                ++count;
            }
        }
        return count;
    };

    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.attachCoreBridge(&bridge);
    ctrl.setSessionSaveDebounceMsForTest(600000);
    ctrl.setEarlyPrefetchEnabledForTest(false);

    QVariantList tracks;
    QVariantMap t1 = makeTrack(QStringLiteral("rd1"), QStringLiteral("Radio One"), QStringLiteral("Artist A"), 200000);
    t1.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-a"));
    QVariantMap t2 = makeTrack(QStringLiteral("rd2"), QStringLiteral("Radio Two"), QStringLiteral("Artist B"), 200000);
    t2.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-b"));
    QVariantMap t3 = makeTrack(QStringLiteral("rd3"), QStringLiteral("Radio Three"), QStringLiteral("Artist C"), 200000);
    tracks.append(t1);
    tracks.append(t2);
    tracks.append(t3);

    QSignalSpy stateSpy(&ctrl, &AudioController::radioStateChanged);
    ctrl.startRadioQueue(
        QVariantMap{{QStringLiteral("seed_type"), QStringLiteral("artist")}, {QStringLiteral("artist_name"), QStringLiteral("Seed")}},
        QStringLiteral("Seed Radio"),
        tracks,
        QStringLiteral("radio-session-94"),
        QStringLiteral("focused"),
        QVariantList{QStringLiteral("listenbrainz"), QStringLiteral("deezer")},
        true,
        QStringLiteral("Using local tags")
    );
    QVERIFY(ctrl.radioActive());
    QCOMPARE(ctrl.radioMode(), QStringLiteral("focused"));
    QCOMPARE(ctrl.radioProvidersSummary(), QStringLiteral("ListenBrainz, Deezer"));
    QVERIFY(ctrl.radioDegraded());
    QCOMPARE(ctrl.radioWarning(), QStringLiteral("Using local tags"));
    QVERIFY(stateSpy.count() >= 1);

    // setRadioMode updates the property and calls radio.setMode on the core.
    const int beforeSetMode = callCount(QStringLiteral("radio.setMode"));
    ctrl.setRadioMode(QStringLiteral("discovery"));
    QCOMPARE(ctrl.radioMode(), QStringLiteral("discovery"));
    QTRY_VERIFY_WITH_TIMEOUT(callCount(QStringLiteral("radio.setMode")) > beforeSetMode, 3000);
    ctrl.setRadioMode(QStringLiteral("bogus"));
    QCOMPARE(ctrl.radioMode(), QStringLiteral("discovery"));

    // Early manual next (< min(20 s, 25% duration)) fires skip_early feedback.
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("rd-c1"), QStringLiteral("http://127.0.0.1:17420/stream/rd/1")));
    ctrl.setSimulatedPositionMs(1000);
    ctrl.next();
    QTRY_VERIFY_WITH_TIMEOUT(callCount(QStringLiteral("radio.feedback")) == 1, 3000);

    // Natural finish at >=75% fires completed feedback for the next track.
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("rd-c2"), QStringLiteral("http://127.0.0.1:17420/stream/rd/2")));
    ctrl.setSimulatedPositionMs(150000);
    mock->triggerEndOfMedia();
    QTRY_VERIFY_WITH_TIMEOUT(callCount(QStringLiteral("radio.feedback")) == 2, 3000);

    ctrl.stopRadio();
    QVERIFY(!ctrl.radioActive());
    QCOMPARE(ctrl.radioMode(), QStringLiteral("balanced"));
    QVERIFY(ctrl.radioProvidersSummary().isEmpty());
    QVERIFY(!ctrl.radioDegraded());
    QVERIFY(ctrl.radioWarning().isEmpty());
}

void TestAudioController::partyDriftToleranceAndFeedbackLoopGuard() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    QSignalSpy partyStateSpy(&ctrl, &AudioController::partyStateChanged);
    QSignalSpy driftSpy(&ctrl, &AudioController::partyDriftMsChanged);
    QSignalSpy syncAdjSpy(&ctrl, &AudioController::partySyncAdjusted);
    QSignalSpy transportSpy(&ctrl, &AudioController::partyTransportRequested);
    QSignalSpy trackEndedSpy(&ctrl, &AudioController::partyTrackEnded);

    // Prepare a private queue first to confirm party mode isolates endOfMedia from local queue.
    ctrl.addToQueue(makeTrack(QStringLiteral("local-q1"), QStringLiteral("Private Queued"), QStringLiteral("Local Artist")));

    // 1. Enter follower party mode and apply a resolved party track at 10,000 ms playing.
    ctrl.setPartyMode(true, false);
    QCOMPARE(ctrl.partyModeActive(), true);
    QCOMPARE(ctrl.partyIsHost(), false);
    QVERIFY(partyStateSpy.count() >= 1);

    const QVariantMap pTrack = makeTrack(QStringLiteral("party-t1"), QStringLiteral("Harder Better"), QStringLiteral("Daft Punk"), 224000);
    const QVariantMap pCand = makeCandidate(QStringLiteral("pp:grp:abc"), QStringLiteral("http://127.0.0.1:17420/stream/grp/abc"));
    ctrl.applyPartyTrack(pTrack, pCand, true, 10000, 400);

    QCOMPARE(ctrl.playing(), true);
    QCOMPARE(ctrl.positionMs(), 10000LL);
    QCOMPARE(mock->lastSeekMs, 10000LL);
    QCOMPARE(transportSpy.count(), 0); // Sync guard prevented any bounce-back command

    const int seeksAfterLoad = mock->seekCalls;

    // 2. Minor jitter < 400 ms (drift = 250 ms) -> MUST NOT seek (zero stutter).
    ctrl.setSimulatedPositionMs(10250);
    const bool didSeekMinor = ctrl.syncToPartyState(true, 10000, 400);
    QCOMPARE(didSeekMinor, false);
    QCOMPARE(mock->seekCalls, seeksAfterLoad);
    QCOMPARE(ctrl.partyDriftMs(), 250LL);
    QCOMPARE(transportSpy.count(), 0);

    // 3. Larger drift >= 400 ms (drift = 450 ms) -> MUST hard-seek to targetPosMs.
    ctrl.setSimulatedPositionMs(10450);
    const bool didSeekLarge = ctrl.syncToPartyState(true, 10000, 400);
    QCOMPARE(didSeekLarge, true);
    QCOMPARE(mock->seekCalls, seeksAfterLoad + 1);
    QCOMPARE(mock->lastSeekMs, 10000LL);
    QCOMPARE(ctrl.positionMs(), 10000LL);
    QCOMPARE(ctrl.partyDriftMs(), 450LL);
    QVERIFY(syncAdjSpy.count() >= 1);
    QCOMPARE(transportSpy.count(), 0);

    // 4. Remote pause aligns playback state cleanly without feedback loop.
    const int pausesBefore = mock->pauseCalls;
    ctrl.syncToPartyState(false, 10000, 400);
    QCOMPARE(mock->pauseCalls, pausesBefore + 1);
    QCOMPARE(ctrl.playing(), false);
    QCOMPARE(transportSpy.count(), 0);

    // 5. Follower cannot locally diverge or emit transport commands.
    ctrl.play();
    ctrl.seekToMs(50000);
    QCOMPARE(ctrl.playing(), false);
    QCOMPARE(transportSpy.count(), 0);

    // Follower endOfMedia must NOT advance private queue or emit partyTrackEnded.
    mock->triggerEndOfMedia();
    QCOMPARE(trackEndedSpy.count(), 0);
    QCOMPARE(ctrl.manualQueueCount(), 1);

    // 6. Promote to host -> user transport actions emit partyTransportRequested; endOfMedia emits partyTrackEnded.
    ctrl.setPartyMode(true, true);
    QCOMPARE(ctrl.partyIsHost(), true);
    ctrl.play();
    ctrl.seekToMs(25000);
    ctrl.next();
    QCOMPARE(transportSpy.count(), 3);
    QCOMPARE(transportSpy.at(0).at(0).toString(), QStringLiteral("play"));
    QCOMPARE(transportSpy.at(1).at(0).toString(), QStringLiteral("seek"));
    QCOMPARE(transportSpy.at(1).at(1).toLongLong(), 25000LL);
    QCOMPARE(transportSpy.at(2).at(0).toString(), QStringLiteral("next"));

    mock->triggerEndOfMedia();
    QCOMPARE(trackEndedSpy.count(), 1);
    QCOMPARE(ctrl.manualQueueCount(), 1); // Private queue remains untouched

    // 7. Leaving party mode restores normal local playback state.
    ctrl.clearPartyMode();
    QCOMPARE(ctrl.partyModeActive(), false);
    QCOMPARE(ctrl.partyIsHost(), false);
    QCOMPARE(ctrl.partyDriftMs(), 0LL);
    QVERIFY(driftSpy.count() >= 1);
}

void TestAudioController::m12TelemetryPropertiesAndMatching()
{
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    ctrl.playTrackList(QVariantList{makeTrack(QStringLiteral("t1"), QStringLiteral("Track 1"), QStringLiteral("Artist A"))}, 0, false);
    QVERIFY(ctrl.hasCurrentTrack());
    QCOMPARE(ctrl.isBuffering(), false);
    QCOMPARE(ctrl.bufferPercent(), 100);

    mock->emitBufferingForTest(true);
    mock->emitBufferProgressForTest(0.42);
    QVERIFY(ctrl.isBuffering());
    QCOMPARE(ctrl.bufferPercent(), 42);
    QCOMPARE(ctrl.bufferStatusText(), QStringLiteral("Buffering…"));

    QVariantMap row;
    row.insert(QStringLiteral("kind"), QStringLiteral("stream"));
    row.insert(QStringLiteral("origin"), QStringLiteral("stream"));
    row.insert(QStringLiteral("transfer_id"), QStringLiteral("tr-1"));
    row.insert(QStringLiteral("pieces_root"), QString());
    row.insert(QStringLiteral("info_hash"), QString());
    row.insert(QStringLiteral("file_index"), -1);
    row.insert(QStringLiteral("progress_percent"), 64);
    row.insert(QStringLiteral("buffer_detail_text"), QStringLiteral("Buffering 64% • 2.4 MiB/s"));
    row.insert(QStringLiteral("speed_text"), QStringLiteral("2.4 MiB/s"));
    QVariantMap snap;
    snap.insert(QStringLiteral("active_downloads_count"), 2);
    snap.insert(QStringLiteral("rows"), QVariantList{row});
    ctrl.applyTransferTelemetry(snap);
    QCOMPARE(ctrl.activeDownloadsCount(), 2);
    QCOMPARE(ctrl.bufferPercent(), 42); // row does not match empty stream identity

    ctrl.clearPartyMode();
}

void TestAudioController::m12NowPlayingIdentityAndQueueListOps()
{
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    QVariantMap current = makeTrack(QStringLiteral("mbid-1"), QStringLiteral("One More Time"), QStringLiteral("Daft Punk"));
    ctrl.playTrack(current);
    QCOMPARE(ctrl.currentTrackKey(), QStringLiteral("mbid-1"));
    QVERIFY(ctrl.isCurrentTrack(QStringLiteral("mbid-1"), QStringLiteral("mbid-1"), QString(), QString()));
    QVERIFY(ctrl.isCurrentTrack(QString(), QStringLiteral("mbid-1"), QString(), QString()));
    QVERIFY(ctrl.isCurrentTrack(QString(), QString(), QStringLiteral("daft punk"), QStringLiteral("one more time")));
    QVERIFY(!ctrl.isCurrentTrack(QStringLiteral("other"), QStringLiteral("other"), QString(), QString()));

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("q1"), QStringLiteral("Q1"), QStringLiteral("A")));
    tracks.append(makeTrack(QStringLiteral("q2"), QStringLiteral("Q2"), QStringLiteral("A")));
    ctrl.playNextList(tracks);
    QCOMPARE(ctrl.manualQueueCount(), 2);
    QCOMPARE(ctrl.manualQueueModel()->get(0).value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("q1"));
    QCOMPARE(ctrl.manualQueueModel()->get(1).value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("q2"));
    ctrl.addToQueueList(QVariantList{makeTrack(QStringLiteral("q3"), QStringLiteral("Q3"), QStringLiteral("A"))});
    QCOMPARE(ctrl.manualQueueCount(), 3);
    ctrl.moveQueueItemToTop(2);
    QCOMPARE(ctrl.manualQueueModel()->get(0).value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("q3"));
    ctrl.playQueueItem(0);
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("q3"));
    QCOMPARE(ctrl.manualQueueCount(), 2);
}

// UI Milestone 18, T1 (plan §8): currentTrackRevision is monotonic across every real track
// change, nowPlayingActive tracks stop/play, and paused mirrors the backend playback state.
void TestAudioController::m18ReactiveRevision()
{
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    QSignalSpy trackSpy(&ctrl, &AudioController::currentTrackChanged);
    QSignalSpy activeSpy(&ctrl, &AudioController::nowPlayingActiveChanged);

    QCOMPARE(ctrl.currentTrackRevision(), quint64(0));
    QCOMPARE(ctrl.nowPlayingActive(), false);
    QCOMPARE(ctrl.paused(), false);

    // First selection: track published, revision bumped, activity flips exactly once.
    ctrl.playTrack(makeTrack(QStringLiteral("rev-a"), QStringLiteral("Track A"), QStringLiteral("Artist A")));
    QCOMPARE(ctrl.currentTrackRevision(), quint64(1));
    QCOMPARE(trackSpy.count(), 1);
    QCOMPARE(activeSpy.count(), 1);
    QCOMPARE(ctrl.nowPlayingActive(), true);
    QCOMPARE(ctrl.paused(), false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("rev-c-a"), QStringLiteral("http://127.0.0.1:17420/stream/rev/a")));
    QVERIFY(ctrl.playing());

    // Advancing to a different track bumps the revision again; activity stays true (no duplicate signal).
    ctrl.playTrack(makeTrack(QStringLiteral("rev-b"), QStringLiteral("Track B"), QStringLiteral("Artist A")));
    QCOMPARE(ctrl.currentTrackRevision(), quint64(2));
    QCOMPARE(trackSpy.count(), 2);
    QCOMPARE(activeSpy.count(), 1);
    QCOMPARE(ctrl.nowPlayingActive(), true);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("rev-c-b"), QStringLiteral("http://127.0.0.1:17420/stream/rev/b")));

    // Pause flips `paused` only: the row stays highlighted and no track revision is produced.
    ctrl.pause();
    QCOMPARE(ctrl.paused(), true);
    QCOMPARE(ctrl.playing(), false);
    QCOMPARE(ctrl.nowPlayingActive(), true);
    QCOMPARE(ctrl.currentTrackRevision(), quint64(2));
    QCOMPARE(trackSpy.count(), 2);

    // Resume flips `paused` back without touching the revision.
    ctrl.play();
    QCOMPARE(ctrl.paused(), false);
    QCOMPARE(ctrl.nowPlayingActive(), true);
    QCOMPARE(ctrl.currentTrackRevision(), quint64(2));

    // Stop clears activity but retains the loaded track and the revision.
    ctrl.stop();
    QCOMPARE(ctrl.nowPlayingActive(), false);
    QCOMPARE(ctrl.paused(), false);
    QVERIFY(ctrl.hasCurrentTrack());
    QCOMPARE(ctrl.currentTrackRevision(), quint64(2));
    QCOMPARE(activeSpy.count(), 2);

    // Play restores activity for the retained track; it is not a track change.
    ctrl.play();
    QCOMPARE(ctrl.nowPlayingActive(), true);
    QCOMPARE(ctrl.currentTrackRevision(), quint64(2));
    QCOMPARE(activeSpy.count(), 3);
}

// UI Milestone 18, T2 (plan §8): presence of a track_key/recording_mbid is decisive and never
// falls through to the (artist, title) fallback; the fallback is NFC + case/whitespace folded.
void TestAudioController::m18StrictIdentityPrecedence()
{
    AudioController ctrl(std::make_unique<MockAudioBackend>());

    // Tier 2: both sides carry a non-empty recording_mbid -> presence is decisive.
    ctrl.playTrack(makeTrack(QStringLiteral("mbid-a"), QStringLiteral("One More Time"), QStringLiteral("Daft Punk")));
    QVERIFY(ctrl.isCurrentTrack(QString(), QStringLiteral("MBID-A"), QString(), QString())); // case-insensitive MBID
    QVERIFY(!ctrl.isCurrentTrack(QString(), QStringLiteral("mbid-b"), QStringLiteral("Daft Punk"), QStringLiteral("One More Time")));

    // Tier 1: both sides carry a non-empty track_key -> exact equality wins over MBID/artist/title.
    QVariantMap keyedCurrent = makeTrack(QStringLiteral("mbid-a"), QStringLiteral("One More Time"), QStringLiteral("Daft Punk"));
    keyedCurrent.insert(QStringLiteral("track_key"), QStringLiteral("key:one"));
    ctrl.playTrack(keyedCurrent);
    QVERIFY(ctrl.isCurrentTrack(QStringLiteral("key:one"), QStringLiteral("mbid-z"), QString(), QString()));
    QVERIFY(ctrl.isCurrentTrack(QStringLiteral("key:one"), QStringLiteral("mbid-a"), QStringLiteral("Other"), QStringLiteral("Other")));
    // A different non-empty key must not fall through to a matching MBID or matching artist/title.
    QVERIFY(!ctrl.isCurrentTrack(QStringLiteral("key:two"), QStringLiteral("mbid-a"),
                                 QStringLiteral("Daft Punk"), QStringLiteral("One More Time")));

    // Tier 3: fully keyless pairs use normalized (artist, title); diacritics stay significant.
    QVariantMap localTrack;
    localTrack.insert(QStringLiteral("artist_name"), QStringLiteral("Sigur Rós"));
    localTrack.insert(QStringLiteral("title"), QStringLiteral("Hoppípolla"));
    ctrl.playTrack(localTrack);
    QVERIFY(ctrl.currentTrackKey().startsWith(QStringLiteral("track:")));
    QCOMPARE(ctrl.currentTrackKey(), QStringLiteral("track:sigur rós|hoppípolla"));
    QVERIFY(ctrl.isCurrentTrack(QString(), QString(), QStringLiteral("  sigur rós  "), QStringLiteral("hoppípolla")));
    // Internal whitespace is collapsed by simplified().
    QVERIFY(ctrl.isCurrentTrack(QString(), QString(), QStringLiteral("Sigur   Rós"), QStringLiteral("Hoppípolla")));
    // A decomposed NFD title normalizes to the same NFC form.
    const QString decomposedTitle = QStringLiteral("Hoppi") + QChar(0x0301) + QStringLiteral("polla");
    QVERIFY(ctrl.isCurrentTrack(QString(), QString(), QStringLiteral("Sigur Rós"), decomposedTitle));
    // Diacritics are NOT stripped: these are different identities.
    QVERIFY(!ctrl.isCurrentTrack(QString(), QString(), QStringLiteral("Sigur Ros"), QStringLiteral("Hoppipolla")));
    QVERIFY(!ctrl.isCurrentTrack(QString(), QString(), QStringLiteral("Sigur Rós"), QStringLiteral("Hoppipolla")));
}

// UI Milestone 18, T3 (plan §8): pause keeps activity, stop clears only the highlight, play
// restores it, an explicit clear flips activity off, and repeat-one EOF keeps the row active.
void TestAudioController::m18StopPauseActivity()
{
    auto mockOwner = std::make_unique<MockAudioBackend>();
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("stop-1"), QStringLiteral("Stop One"), QStringLiteral("Artist S")));
    tracks.append(makeTrack(QStringLiteral("stop-2"), QStringLiteral("Stop Two"), QStringLiteral("Artist S")));
    ctrl.playTrackList(tracks, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("stop-c1"), QStringLiteral("http://127.0.0.1:17420/stream/stop/1")));
    QVERIFY(ctrl.playing());
    QVERIFY(ctrl.nowPlayingActive());
    QVERIFY(!ctrl.paused());

    ctrl.pause();
    QVERIFY(ctrl.paused());
    QVERIFY(ctrl.nowPlayingActive());
    const quint64 revBefore = ctrl.currentTrackRevision();

    ctrl.play();
    QVERIFY(!ctrl.paused());
    QVERIFY(ctrl.nowPlayingActive());
    QCOMPARE(ctrl.currentTrackRevision(), revBefore);

    ctrl.stop();
    QVERIFY(!ctrl.nowPlayingActive());
    QVERIFY(!ctrl.paused());
    QVERIFY(ctrl.hasCurrentTrack());
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Stop One"));
    QCOMPARE(ctrl.currentTrackRevision(), revBefore);

    ctrl.play();
    QVERIFY(ctrl.nowPlayingActive());

    // Explicitly clearing the current track (empty party apply) also clears activity.
    ctrl.applyPartyTrack(QVariantMap(), QVariantMap(), false, 0);
    QVERIFY(!ctrl.hasCurrentTrack());
    QVERIFY(!ctrl.nowPlayingActive());
    QVERIFY(!ctrl.paused());
    ctrl.clearPartyMode();

    // Repeat-one natural EOF replays the same track and keeps the same row active.
    auto repeatMockOwner = std::make_unique<MockAudioBackend>();
    MockAudioBackend* repeatMock = repeatMockOwner.get();
    AudioController repeat(std::move(repeatMockOwner));
    QVariantList repeatTracks;
    repeatTracks.append(makeTrack(QStringLiteral("repeat-1"), QStringLiteral("Repeat One"), QStringLiteral("Artist R"), 60000));
    repeatTracks.append(makeTrack(QStringLiteral("repeat-2"), QStringLiteral("Repeat Two"), QStringLiteral("Artist R"), 60000));
    repeat.playTrackList(repeatTracks, 0, false);
    repeat.applyResolvedStream(makeCandidate(QStringLiteral("repeat-c1"), QStringLiteral("http://127.0.0.1:17420/stream/repeat/1")));
    repeat.setRepeatMode(QStringLiteral("one"));
    const quint64 revRepeat = repeat.currentTrackRevision();
    const int seeksBefore = repeatMock->seekCalls;

    repeatMock->triggerEndOfMedia();
    QVERIFY(repeat.nowPlayingActive());
    QVERIFY(repeat.isCurrentTrack(QString(), QStringLiteral("repeat-1"), QStringLiteral("Artist R"), QStringLiteral("Repeat One")));
    QCOMPARE(repeat.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Repeat One"));
    QCOMPARE(repeat.currentTrackRevision(), revRepeat);
    QCOMPARE(repeatMock->seekCalls, seeksBefore + 1);
    QCOMPARE(mock->stopCalls > 0, true);
}

// UI Milestone 18, plan §8 (party/repeat transitions): remote party switches are track changes
// with activity on; remote pause keeps the highlight; an empty host track clears both; repeat-one
// EOF and a same-track refresh never drop activity.
void TestAudioController::m18PartyRepeatTransitions()
{
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    QSignalSpy activeSpy(&ctrl, &AudioController::nowPlayingActiveChanged);

    ctrl.setPartyMode(true, false);
    QCOMPARE(ctrl.partyModeActive(), true);

    ctrl.applyPartyTrack(makeTrack(QStringLiteral("party-a"), QStringLiteral("Party A"), QStringLiteral("Host Artist")),
                         makeCandidate(QStringLiteral("party-c-a"), QStringLiteral("http://127.0.0.1:17420/stream/party/a")),
                         true, 0);
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("party-a"));
    QVERIFY(ctrl.nowPlayingActive());
    QVERIFY(ctrl.playing());
    QVERIFY(ctrl.isCurrentTrack(QString(), QStringLiteral("party-a"), QStringLiteral("Host Artist"), QStringLiteral("Party A")));
    const quint64 revA = ctrl.currentTrackRevision();
    const int activeEmissions = activeSpy.count();

    // Remote switch moves the highlight, bumps the revision, and keeps activity on.
    ctrl.applyPartyTrack(makeTrack(QStringLiteral("party-b"), QStringLiteral("Party B"), QStringLiteral("Host Artist")),
                         makeCandidate(QStringLiteral("party-c-b"), QStringLiteral("http://127.0.0.1:17420/stream/party/b")),
                         true, 0);
    QVERIFY(ctrl.currentTrackRevision() > revA);
    QVERIFY(ctrl.nowPlayingActive());
    QVERIFY(ctrl.isCurrentTrack(QString(), QStringLiteral("party-b"), QStringLiteral("Host Artist"), QStringLiteral("Party B")));
    QVERIFY(!ctrl.isCurrentTrack(QString(), QStringLiteral("party-a"), QStringLiteral("Host Artist"), QStringLiteral("Party A")));
    QCOMPARE(activeSpy.count(), activeEmissions);

    // Remote pause keeps activity but flips paused.
    ctrl.syncToPartyState(false, 0, 400);
    QVERIFY(ctrl.nowPlayingActive());
    QVERIFY(ctrl.paused());
    const quint64 revPaused = ctrl.currentTrackRevision();

    // Same-track host refresh (metadata only) keeps activity and does not reset it.
    QVariantMap partyBUpdated = makeTrack(QStringLiteral("party-b"), QStringLiteral("Party B"), QStringLiteral("Host Artist"));
    partyBUpdated.insert(QStringLiteral("duration_ms"), 999000);
    ctrl.applyPartyTrack(partyBUpdated,
                         makeCandidate(QStringLiteral("party-c-b"), QStringLiteral("http://127.0.0.1:17420/stream/party/b")),
                         true, 0);
    QVERIFY(ctrl.nowPlayingActive());
    QVERIFY(ctrl.currentTrackRevision() >= revPaused);

    // Host leaves / stops sharing: the empty track clears both the track and the highlight.
    ctrl.applyPartyTrack(QVariantMap(), QVariantMap(), false, 0);
    QVERIFY(!ctrl.hasCurrentTrack());
    QVERIFY(!ctrl.nowPlayingActive());
    QVERIFY(!ctrl.paused());
    ctrl.clearPartyMode();

    // Local repeat-one EOF is not a track change: same row stays active, revision is stable.
    auto mockOwner = std::make_unique<MockAudioBackend>();
    MockAudioBackend* mock = mockOwner.get();
    AudioController repeat(std::move(mockOwner));
    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("rep-1"), QStringLiteral("Rep One"), QStringLiteral("Artist R"), 60000));
    tracks.append(makeTrack(QStringLiteral("rep-2"), QStringLiteral("Rep Two"), QStringLiteral("Artist R"), 60000));
    repeat.playTrackList(tracks, 0, false);
    repeat.applyResolvedStream(makeCandidate(QStringLiteral("rep-c1"), QStringLiteral("http://127.0.0.1:17420/stream/rep/1")));
    repeat.setRepeatMode(QStringLiteral("one"));
    const quint64 revRepeat = repeat.currentTrackRevision();
    mock->triggerEndOfMedia();
    QVERIFY(repeat.nowPlayingActive());
    QCOMPARE(repeat.currentTrackRevision(), revRepeat);
    QVERIFY(repeat.isCurrentTrack(QString(), QStringLiteral("rep-1"), QStringLiteral("Artist R"), QStringLiteral("Rep One")));
    QVERIFY(!repeat.isCurrentTrack(QString(), QStringLiteral("rep-2"), QStringLiteral("Artist R"), QStringLiteral("Rep Two")));
}

// UI Milestone 21, T1 (plan §6.1): buffer math is unsorted/overlap aware, tolerant at range
// boundaries and clamped to the known duration. No range containing the playhead => -1.
void TestAudioController::m21BufferRangeMath()
{
    using peerpolis::audio::BufferedRange;
    using peerpolis::audio::bufferedEndForPositionMs;

    // Deliberately unsorted and overlapping: [0,60s], [40s,90s], [150s,200s].
    const QVector<BufferedRange> ranges{
        {40000, 90000},
        {0, 60000},
        {150000, 200000},
    };

    QCOMPARE(bufferedEndForPositionMs(30000, 120000, ranges), 60000LL);
    QCOMPARE(bufferedEndForPositionMs(50000, 120000, ranges), 90000LL); // overlap => max end
    QCOMPARE(bufferedEndForPositionMs(100000, 120000, ranges), -1LL);  // gap between ranges
    QCOMPARE(bufferedEndForPositionMs(300000, 120000, ranges), -1LL);  // past all ranges

    // ±50 ms boundary tolerance (avoids fill flicker at a range edge).
    QCOMPARE(bufferedEndForPositionMs(90040, 120000, ranges), 90000LL);
    QCOMPARE(bufferedEndForPositionMs(149980, 300000, ranges), 200000LL);
    QCOMPARE(bufferedEndForPositionMs(149940, 300000, ranges), -1LL);

    // Clamp to the known duration; no duration => raw range end.
    QCOMPARE(bufferedEndForPositionMs(160000, 180000, ranges), 180000LL);
    QCOMPARE(bufferedEndForPositionMs(160000, 0, ranges), 200000LL);

    // No range at all => unknown.
    QCOMPARE(bufferedEndForPositionMs(0, 120000, {}), -1LL);
}

// UI Milestone 21, T5 (plan §6.1): pure tracker emission rules, seek dirty re-acquisition and
// explicit stop clearing are testable without libmpv.
void TestAudioController::m21BufferRangeTracker()
{
    using peerpolis::audio::BufferedRange;
    using peerpolis::audio::BufferRangeTracker;

    BufferRangeTracker tracker;
    const QVector<BufferedRange> ranges{{0, 60000}};

    const auto first = tracker.onCacheState(ranges, false, 10000, 120000);
    QVERIFY(first.has_value());
    QCOMPARE(*first, 60000LL);

    // Sub-threshold growth is throttled; >= 500 ms is material.
    QVERIFY(!tracker.onCacheState(QVector<BufferedRange>{{0, 60499}}, false, 10000, 120000).has_value());
    const auto grown = tracker.onCacheState(QVector<BufferedRange>{{0, 60500}}, false, 10000, 120000);
    QVERIFY(grown.has_value());
    QCOMPARE(*grown, 60500LL);
    QVERIFY(!tracker.onCacheState(QVector<BufferedRange>{{0, 60500}}, false, 10000, 120000).has_value());

    // A material shrink is emitted too.
    const auto shrunk = tracker.onCacheState(QVector<BufferedRange>{{0, 55000}}, false, 10000, 120000);
    QVERIFY(shrunk.has_value());
    QCOMPARE(*shrunk, 55000LL);

    // Known -> unknown transition; repeated unknown stays quiet.
    const auto unknown = tracker.onCacheState({}, false, 10000, 120000);
    QVERIFY(unknown.has_value());
    QCOMPARE(*unknown, -1LL);
    QVERIFY(!tracker.onCacheState({}, false, 10000, 120000).has_value());

    // Seek inside cached data: the same end must be re-emitted because the UI reset the fill.
    BufferRangeTracker seekTracker;
    QVERIFY(seekTracker.onCacheState(ranges, false, 10000, 120000).has_value());
    QVERIFY(!seekTracker.onCacheState(ranges, false, 12000, 120000).has_value());
    seekTracker.setMedia(20000, 120000);
    seekTracker.onSeek(20000);
    QVERIFY(seekTracker.isDirty());
    const auto reacquired = seekTracker.onCacheState(ranges, false, 20000, 120000);
    QVERIFY(reacquired.has_value());
    QCOMPARE(*reacquired, 60000LL);
    QVERIFY(!seekTracker.isDirty());
    QVERIFY(!seekTracker.onCacheState(ranges, false, 20000, 120000).has_value());

    // Stop returns the explicit unknown; a stale post-stop read must not resurrect a fill.
    const auto stopped = seekTracker.onStop();
    QVERIFY(stopped.has_value());
    QCOMPARE(*stopped, -1LL);
    QVERIFY(!seekTracker.onCacheState(ranges, false, 20000, 120000).has_value());
    // New media: unknown -> known transition re-emits.
    seekTracker.setMedia(0, 120000);
    const auto resumed = seekTracker.onCacheState(ranges, false, 5000, 120000);
    QVERIFY(resumed.has_value());
    QCOMPARE(*resumed, 60000LL);
}

// UI Milestone 21, T2 (plan §6.1): derived state machine (local/unknown/partial/full), resets on
// track change and seek, re-acquisition after a seek inside cached data, and the shared
// party-sync seek helper.
void TestAudioController::m21ControllerBufferStateMachineAndReset()
{
    auto mockOwner = std::make_unique<MockAudioBackend>();
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    QSignalSpy bufferSpy(&ctrl, &AudioController::bufferChanged);

    ctrl.playTrack(makeTrack(QStringLiteral("buf-t1"), QStringLiteral("Buffered One"), QStringLiteral("Artist B"), 120000));
    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));

    // Local files are always fully available => "local", never a fill.
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("buf-local"), QStringLiteral("file:///tmp/m21/track.flac")));
    QCOMPARE(ctrl.bufferState(), QStringLiteral("local"));
    mock->emitBufferEndForTest(60000);
    QCOMPARE(ctrl.bufferedEndMs(), 60000LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("local"));

    // Remote (loopback) stream: unknown until the backend reports a range.
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("buf-remote"), QStringLiteral("http://127.0.0.1:17420/stream/grp/abc")));
    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));

    ctrl.seekToMs(30000);
    mock->emitBufferEndForTest(60000);
    QCOMPARE(ctrl.bufferedEndMs(), 60000LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("partial"));

    // E >= D - 500 => full (hidden by the UI, never a complete bar).
    mock->emitBufferEndForTest(119500);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("full"));

    // E <= P => unknown, no fill behind the playhead.
    mock->emitBufferEndForTest(30000);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));

    // End beyond the duration is clamped to the duration.
    mock->emitBufferEndForTest(999000);
    QCOMPARE(ctrl.bufferedEndMs(), 120000LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("full"));

    // A seek resets the range; a backend re-emit after the seek restores partial.
    ctrl.seekToMs(45000);
    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));
    mock->emitBufferEndForTest(60000);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("partial"));

    // Backward position jump > 1 s resets until the backend reports again.
    ctrl.setSimulatedPositionMs(60000);
    mock->emitBufferEndForTest(90000);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("partial"));
    ctrl.setSimulatedPositionMs(30000);
    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));
    mock->emitBufferEndForTest(90000);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("partial"));

    // Party-sync seeks share the same reset helper (seekToMsInternal path).
    ctrl.setPartyMode(true, false);
    ctrl.setSimulatedPositionMs(30000);
    QVERIFY(ctrl.syncToPartyState(true, 50000, 400));
    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));
    ctrl.clearPartyMode();

    // A track change resets the range too.
    mock->emitBufferEndForTest(60000);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("partial"));
    ctrl.playTrack(makeTrack(QStringLiteral("buf-t2"), QStringLiteral("Buffered Two"), QStringLiteral("Artist B"), 120000));
    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));

    QVERIFY(bufferSpy.count() > 0);
    QVERIFY2(ctrl.bufferState() != QStringLiteral("partial"), "no stale buffered range after a track change");
}

// UI Milestone 21, T3 (plan §6.1): matched transfer `progress_percent` 90/100 is health text only
// and must never create a partial/full timeline state.
void TestAudioController::m21TransferTelemetryNeverOverstates()
{
    auto mockOwner = std::make_unique<MockAudioBackend>();
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    ctrl.playTrack(makeTrack(QStringLiteral("xfer-t1"), QStringLiteral("Transfer One"), QStringLiteral("Artist T"), 120000));
    QVariantMap candidate = makeCandidate(QStringLiteral("xfer-c1"), QStringLiteral("http://127.0.0.1:17420/stream/grp/xfer"));
    const QString infoHash = QString(40, QLatin1Char('a'));
    const QString piecesRoot = QString(64, QLatin1Char('b'));
    candidate.insert(QStringLiteral("info_hash"), infoHash);
    candidate.insert(QStringLiteral("pieces_root"), piecesRoot);
    candidate.insert(QStringLiteral("file_index"), 0);
    ctrl.applyResolvedStream(candidate);

    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));

    QVariantMap row;
    row.insert(QStringLiteral("kind"), QStringLiteral("stream"));
    row.insert(QStringLiteral("origin"), QStringLiteral("stream"));
    row.insert(QStringLiteral("transfer_id"), QStringLiteral("xfer-1"));
    row.insert(QStringLiteral("pieces_root"), piecesRoot);
    row.insert(QStringLiteral("info_hash"), infoHash);
    row.insert(QStringLiteral("file_index"), 0);
    row.insert(QStringLiteral("progress_percent"), 90);
    row.insert(QStringLiteral("buffer_detail_text"), QStringLiteral("Buffering 90%"));
    row.insert(QStringLiteral("speed_text"), QStringLiteral("2.4 MiB/s"));

    QVariantMap snapshot;
    snapshot.insert(QStringLiteral("active_downloads_count"), 1);
    snapshot.insert(QStringLiteral("rows"), QVariantList{row});
    ctrl.applyTransferTelemetry(snapshot);
    QCOMPARE(ctrl.bufferPercent(), 90);
    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QCOMPARE(ctrl.bufferState(), QStringLiteral("unknown"));

    row.insert(QStringLiteral("progress_percent"), 100);
    row.insert(QStringLiteral("buffer_detail_text"), QStringLiteral("Buffering 100%"));
    snapshot.insert(QStringLiteral("rows"), QVariantList{row});
    ctrl.applyTransferTelemetry(snapshot);
    QCOMPARE(ctrl.bufferPercent(), 100);
    QCOMPARE(ctrl.bufferedEndMs(), -1LL);
    QVERIFY(ctrl.bufferState() != QStringLiteral("partial"));
    QVERIFY(ctrl.bufferState() != QStringLiteral("full"));
    Q_UNUSED(mock);
}

// UI Milestone 21, T4 (plan §6.1): the history payload carries the privacy-safe source identity
// (v1/v2 hash, pieces root, group, tier, visibility, release) and never URLs/magnets/trackers.
void TestAudioController::m21HistoryPayloadIdentityAndPrivacy()
{
    auto mockOwner = std::make_unique<MockAudioBackend>();
    AudioController ctrl(std::move(mockOwner));

    ctrl.playTrack(makeTrack(QStringLiteral("hist-t1"), QStringLiteral("History One"), QStringLiteral("Artist H"), 120000));
    QVariantMap candidate = makeCandidate(QStringLiteral("hist-c1"), QStringLiteral("http://127.0.0.1:17420/stream/ext/hist"));
    const QString infoHash = QString(40, QLatin1Char('a'));
    const QString infoHashV2 = QString(64, QLatin1Char('b'));
    const QString piecesRoot = QString(64, QLatin1Char('c'));
    candidate.insert(QStringLiteral("info_hash"), infoHash);
    candidate.insert(QStringLiteral("info_hash_v2_hex"), infoHashV2);
    candidate.insert(QStringLiteral("pieces_root"), piecesRoot);
    candidate.insert(QStringLiteral("group_id"), QStringLiteral("grp-42"));
    candidate.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC"));
    candidate.insert(QStringLiteral("tier"), 4);
    candidate.insert(QStringLiteral("release_title"), QStringLiteral("Album (2024)"));
    ctrl.applyResolvedStream(candidate);

    const QVariantMap payload = ctrl.buildHistoryRecordPayload();
    QCOMPARE(payload.value(QStringLiteral("source_group_id")).toString(), QStringLiteral("grp-42"));
    QCOMPARE(payload.value(QStringLiteral("swarm_visibility")).toString(), QStringLiteral("PUBLIC"));
    const QVariantMap source = payload.value(QStringLiteral("source")).toMap();
    QCOMPARE(source.value(QStringLiteral("info_hash")).toString(), infoHash);
    QCOMPARE(source.value(QStringLiteral("info_hash_v2")).toString(), infoHashV2);
    QCOMPARE(source.value(QStringLiteral("pieces_root")).toString(), piecesRoot);
    QCOMPARE(source.value(QStringLiteral("group_id")).toString(), QStringLiteral("grp-42"));
    QCOMPARE(source.value(QStringLiteral("visibility")).toString(), QStringLiteral("PUBLIC"));
    QCOMPARE(source.value(QStringLiteral("tier")).toInt(), 4);
    QCOMPARE(source.value(QStringLiteral("release_title")).toString(), QStringLiteral("Album (2024)"));

    const QString payloadJson =
        QString::fromUtf8(QJsonDocument(QJsonObject::fromVariantMap(payload)).toJson(QJsonDocument::Compact));
    QVERIFY(!payloadJson.contains(QStringLiteral("stream_url")));
    QVERIFY(!payloadJson.contains(QStringLiteral("magnet_uri")));
    QVERIFY(!payloadJson.contains(QStringLiteral("download_url")));
    QVERIFY(!payloadJson.contains(QStringLiteral("trackers")));
    QVERIFY(!payloadJson.contains(QStringLiteral("tokens")));
    QVERIFY(!payloadJson.contains(QStringLiteral("127.0.0.1")));

    // The release title never leaks into the next track's history payload.
    ctrl.playTrack(makeTrack(QStringLiteral("hist-t2"), QStringLiteral("History Two"), QStringLiteral("Artist H"), 120000));
    const QVariantMap nextPayload = ctrl.buildHistoryRecordPayload();
    QVERIFY(nextPayload.value(QStringLiteral("source")).toMap().value(QStringLiteral("release_title")).toString().isEmpty());

    // Defensive privacy: even if a track row smuggled URL/magnet/tracker fields, they are stripped.
    QVariantMap leakyTrack = makeTrack(QStringLiteral("hist-t3"), QStringLiteral("History Three"), QStringLiteral("Artist H"), 120000);
    leakyTrack.insert(QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/leak"));
    leakyTrack.insert(QStringLiteral("magnet_uri"), QStringLiteral("magnet:?xt=urn:btih:deadbeef"));
    leakyTrack.insert(QStringLiteral("trackers"), QStringList{QStringLiteral("udp://tracker.example:80")});
    leakyTrack.insert(QStringLiteral("tokens"), QVariantMap{{QStringLiteral("access"), QStringLiteral("secret")}});
    ctrl.playTrack(leakyTrack);
    const QString leakyJson = QString::fromUtf8(
        QJsonDocument(QJsonObject::fromVariantMap(ctrl.buildHistoryRecordPayload())).toJson(QJsonDocument::Compact));
    QVERIFY(!leakyJson.contains(QStringLiteral("stream_url")));
    QVERIFY(!leakyJson.contains(QStringLiteral("magnet_uri")));
    QVERIFY(!leakyJson.contains(QStringLiteral("trackers")));
    QVERIFY(!leakyJson.contains(QStringLiteral("tokens")));
    QVERIFY(!leakyJson.contains(QStringLiteral("127.0.0.1")));
    QVERIFY(!leakyJson.contains(QStringLiteral("tracker.example")));
    QVERIFY(!leakyJson.contains(QStringLiteral("secret")));
}

#ifdef PEERPOLIS_HAS_MPV
// UI Milestone 21, T6 (plan §6.1): fabricate a `demuxer-cache-state` mpv_node and verify the
// conversion (unsorted/overlapping ranges, eof-cached) and the resulting emission, without libmpv
// playback.
void TestAudioController::m21MpvCacheNodeParsing()
{
    using peerpolis::audio::BufferedRange;
    using peerpolis::audio::BufferRangeTracker;

    const auto makeDouble = [](double value) {
        mpv_node node{};
        node.format = MPV_FORMAT_DOUBLE;
        node.u.double_ = value;
        return node;
    };
    const auto makeFlag = [](int value) {
        mpv_node node{};
        node.format = MPV_FORMAT_FLAG;
        node.u.flag = value;
        return node;
    };

    char keyStart[] = "start";
    char keyEnd[] = "end";
    char* rangeKeys[] = {keyStart, keyEnd};

    mpv_node firstRangeValues[2] = {makeDouble(0.0), makeDouble(60.0)};
    mpv_node_list firstRangeList{2, firstRangeValues, rangeKeys};
    mpv_node firstRange{};
    firstRange.format = MPV_FORMAT_NODE_MAP;
    firstRange.u.list = &firstRangeList;

    mpv_node secondRangeValues[2] = {makeDouble(40.0), makeDouble(90.0)};
    mpv_node_list secondRangeList{2, secondRangeValues, rangeKeys};
    mpv_node secondRange{};
    secondRange.format = MPV_FORMAT_NODE_MAP;
    secondRange.u.list = &secondRangeList;

    // Deliberately unsorted node order.
    mpv_node rangeEntries[2] = {secondRange, firstRange};
    mpv_node_list rangesList{2, rangeEntries, nullptr};
    mpv_node rangesNode{};
    rangesNode.format = MPV_FORMAT_NODE_ARRAY;
    rangesNode.u.list = &rangesList;

    char keyEof[] = "eof-cached";
    char keyRanges[] = "seekable-ranges";
    char* cacheKeys[] = {keyEof, keyRanges};
    mpv_node cacheValues[2] = {makeFlag(0), rangesNode};
    mpv_node_list cacheList{2, cacheValues, cacheKeys};
    mpv_node cacheNode{};
    cacheNode.format = MPV_FORMAT_NODE_MAP;
    cacheNode.u.list = &cacheList;

    qint64 eofCached = -1;
    const QVector<BufferedRange> ranges = bufferRangesFromCacheNode(cacheNode, &eofCached);
    QCOMPARE(ranges.size(), 2);
    QCOMPARE(eofCached, 0LL);
    QCOMPARE(ranges.at(0).startMs, 40000LL);
    QCOMPARE(ranges.at(0).endMs, 90000LL);
    QCOMPARE(ranges.at(1).startMs, 0LL);
    QCOMPARE(ranges.at(1).endMs, 60000LL);
    QCOMPARE(peerpolis::audio::bufferedEndForPositionMs(50000, 120000, ranges), 90000LL);
    QCOMPARE(peerpolis::audio::bufferedEndForPositionMs(100000, 120000, ranges), -1LL);

    // eof-cached => the tracker reports the whole duration.
    cacheValues[0] = makeFlag(1);
    qint64 eofCachedFull = 0;
    const QVector<BufferedRange> fullRanges = bufferRangesFromCacheNode(cacheNode, &eofCachedFull);
    QCOMPARE(eofCachedFull, 1LL);
    BufferRangeTracker tracker;
    const auto fullEnd = tracker.onCacheState(fullRanges, eofCachedFull != 0, 150000, 120000);
    QVERIFY(fullEnd.has_value());
    QCOMPARE(*fullEnd, 120000LL);

    // Missing/invalid node => no ranges, unknown, no crash.
    const mpv_node emptyNode{};
    qint64 emptyEof = 5;
    QVERIFY(bufferRangesFromCacheNode(emptyNode, &emptyEof).isEmpty());
    QCOMPARE(emptyEof, 0LL);
    QVERIFY(bufferRangesFromCacheNode(emptyNode, nullptr).isEmpty());

    // A malformed range (end before start) is ignored instead of overstating data.
    mpv_node malformedValues[2] = {makeDouble(90.0), makeDouble(10.0)};
    mpv_node_list malformedList{2, malformedValues, rangeKeys};
    mpv_node malformedRange{};
    malformedRange.format = MPV_FORMAT_NODE_MAP;
    malformedRange.u.list = &malformedList;
    mpv_node malformedEntries[1] = {malformedRange};
    mpv_node_list malformedRangesList{1, malformedEntries, nullptr};
    mpv_node malformedRangesNode{};
    malformedRangesNode.format = MPV_FORMAT_NODE_ARRAY;
    malformedRangesNode.u.list = &malformedRangesList;
    mpv_node malformedCacheValues[2] = {makeFlag(0), malformedRangesNode};
    mpv_node_list malformedCacheList{2, malformedCacheValues, cacheKeys};
    mpv_node malformedCache{};
    malformedCache.format = MPV_FORMAT_NODE_MAP;
    malformedCache.u.list = &malformedCacheList;
    qint64 malformedEof = 0;
    QVERIFY(bufferRangesFromCacheNode(malformedCache, &malformedEof).isEmpty());
}
#endif

void TestAudioController::m29ReportsWholeTrackBufferedOncePerActivation() {
    auto mockOwner = std::make_unique<MockAudioBackend>();
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    QVariantList reports;
    ctrl.setLocalAvailabilityReporterForTesting([&reports](const QVariantMap& report) {
        reports.append(report);
    });

    ctrl.playTrack(makeTrack(QStringLiteral("m29-t1"), QStringLiteral("Buffered One"), QStringLiteral("Artist"), 120000));
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("m29-c1"), QStringLiteral("http://127.0.0.1:17420/stream/g/1")));
    mock->emitBufferEndForTest(60000);
    QCOMPARE(reports.size(), 0);
    mock->emitBufferEndForTest(119500);
    QCOMPARE(reports.size(), 1);
    const QVariantMap first = reports.at(0).toMap();
    QCOMPARE(first.value(QStringLiteral("reason")).toString(), QStringLiteral("media_buffer_full"));
    QCOMPARE(first.value(QStringLiteral("track")).toMap().value(QStringLiteral("recording_mbid")).toString(),
             QStringLiteral("m29-t1"));
    // Once per track activation, even if the backend keeps reporting the end.
    mock->emitBufferEndForTest(120000);
    QCOMPARE(reports.size(), 1);

    // A new activation resets the guard.
    ctrl.playTrack(makeTrack(QStringLiteral("m29-t2"), QStringLiteral("Buffered Two"), QStringLiteral("Artist"), 120000));
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("m29-c2"), QStringLiteral("http://127.0.0.1:17420/stream/g/2")));
    mock->emitBufferEndForTest(119600);
    QCOMPARE(reports.size(), 2);

    // A direct file:// local track is covered by the library/pin truth, not reported.
    ctrl.playTrack(makeTrack(QStringLiteral("m29-t3"), QStringLiteral("Local Three"), QStringLiteral("Artist"), 120000));
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("m29-c3"), QStringLiteral("file:///tmp/m29/t3.flac")));
    mock->emitBufferEndForTest(119600);
    QCOMPARE(reports.size(), 2);

    // Transfer telemetry at 100% is the second truthful trigger (external/debrid
    // file transfers), matched by pieces root.
    ctrl.playTrack(makeTrack(QStringLiteral("m29-t4"), QStringLiteral("Transfer Four"), QStringLiteral("Artist"), 120000));
    QVariantMap candidate = makeCandidate(QStringLiteral("m29-c4"), QStringLiteral("http://127.0.0.1:17420/stream/external/abc/1"));
    candidate.insert(QStringLiteral("pieces_root"), QStringLiteral("aabbccdd"));
    candidate.insert(QStringLiteral("info_hash"), QStringLiteral("abc123"));
    candidate.insert(QStringLiteral("file_index"), 1);
    ctrl.applyResolvedStream(candidate);
    QVariantMap row;
    row.insert(QStringLiteral("kind"), QStringLiteral("stream"));
    row.insert(QStringLiteral("pieces_root"), QStringLiteral("aabbccdd"));
    row.insert(QStringLiteral("info_hash"), QStringLiteral("abc123"));
    row.insert(QStringLiteral("file_index"), 1);
    row.insert(QStringLiteral("transfer_id"), QStringLiteral("external:abc123:1"));
    row.insert(QStringLiteral("progress_percent"), 100);
    QVariantMap snapshot;
    snapshot.insert(QStringLiteral("active_downloads_count"), 1);
    snapshot.insert(QStringLiteral("rows"), QVariantList{row});
    ctrl.applyTransferTelemetry(snapshot);
    QCOMPARE(reports.size(), 3);
    QCOMPARE(reports.at(2).toMap().value(QStringLiteral("reason")).toString(),
             QStringLiteral("transfer_complete"));
}

namespace {

QVariantMap m29ResolveResult(const QVariantMap& best, const QString& mode, bool queried, bool playable) {
    QVariantMap result;
    result.insert(QStringLiteral("candidates"), best.isEmpty() ? QVariantList{} : QVariantList{best});
    result.insert(QStringLiteral("best"), best);
    result.insert(QStringLiteral("external_available"), true);
    result.insert(QStringLiteral("external_queried"), queried);
    result.insert(QStringLiteral("external_fallback_needed"), false);
    result.insert(QStringLiteral("external_mode"), mode);
    result.insert(QStringLiteral("local_playable"), playable);
    return result;
}

} // namespace

void TestAudioController::m29SecondPhaseAutoExternalOnPlaybackFailure() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    QVariantList requested;
    ctrl.setExternalFallbackRequesterForTesting([&requested](const QVariantMap& track) {
        requested.append(track);
    });

    const QVariantMap track = makeTrack(QStringLiteral("m29-phase"), QStringLiteral("Phase Track"),
                                        QStringLiteral("Artist"), 120000);
    ctrl.playTrack(track);
    const QVariantMap local = makeCandidate(QStringLiteral("m29-local"),
                                            QStringLiteral("http://127.0.0.1:17420/stream/g/1"));
    ctrl.applyResolveResult(m29ResolveResult(local, QStringLiteral("auto"), false, true), true);
    QCOMPARE(ctrl.externalMode(), QStringLiteral("auto"));
    QCOMPARE(ctrl.localPlayable(), true);
    QCOMPARE(requested.size(), 0);

    // A backend failure on the local candidate triggers exactly one external phase.
    mock->emitErrorForTest(QStringLiteral("network error"));
    QCOMPARE(requested.size(), 1);
    QCOMPARE(requested.at(0).toMap().value(QStringLiteral("recording_mbid")).toString(),
             QStringLiteral("m29-phase"));

    // A second failure in the same activation must not spam providers.
    mock->emitErrorForTest(QStringLiteral("network error again"));
    QCOMPARE(requested.size(), 1);

    // Auto mode that already queried external has nothing left to fall back to.
    ctrl.playTrack(makeTrack(QStringLiteral("m29-phase2"), QStringLiteral("Phase Two"),
                             QStringLiteral("Artist"), 120000));
    const QVariantMap local2 = makeCandidate(QStringLiteral("m29-local2"),
                                             QStringLiteral("http://127.0.0.1:17420/stream/g/2"));
    ctrl.applyResolveResult(m29ResolveResult(local2, QStringLiteral("auto"), true, false), true);
    mock->emitErrorForTest(QStringLiteral("network error"));
    QCOMPARE(requested.size(), 1);
}

void TestAudioController::m29SecondPhaseIsOneShotAndCanceledOnStop() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    QVariantList requested;
    ctrl.setExternalFallbackRequesterForTesting([&requested](const QVariantMap& track) {
        requested.append(track);
    });

    ctrl.playTrack(makeTrack(QStringLiteral("m29-a"), QStringLiteral("A"), QStringLiteral("Artist"), 120000));
    ctrl.applyResolveResult(m29ResolveResult(
        makeCandidate(QStringLiteral("m29-a1"), QStringLiteral("http://127.0.0.1:17420/stream/a/1")),
        QStringLiteral("auto"), false, true), true);
    mock->emitErrorForTest(QStringLiteral("boom"));
    QCOMPARE(requested.size(), 1);

    // Stopping sets the activation guard: a late backend error must not start a
    // new external phase for a user who pressed stop.
    ctrl.stop();
    mock->emitErrorForTest(QStringLiteral("late error"));
    QCOMPARE(requested.size(), 1);

    // A new track activation re-arms exactly one attempt.
    ctrl.playTrack(makeTrack(QStringLiteral("m29-b"), QStringLiteral("B"), QStringLiteral("Artist"), 120000));
    ctrl.applyResolveResult(m29ResolveResult(
        makeCandidate(QStringLiteral("m29-b1"), QStringLiteral("http://127.0.0.1:17420/stream/b/1")),
        QStringLiteral("auto"), false, true), true);
    mock->emitErrorForTest(QStringLiteral("boom"));
    QCOMPARE(requested.size(), 2);
}

void TestAudioController::m29AskModeNeverSecondPhases() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    QVariantList requested;
    ctrl.setExternalFallbackRequesterForTesting([&requested](const QVariantMap& track) {
        requested.append(track);
    });
    QSignalSpy fallbackSpy(&ctrl, &AudioController::externalFallbackRequested);

    ctrl.playTrack(makeTrack(QStringLiteral("m29-ask"), QStringLiteral("Ask"), QStringLiteral("Artist"), 120000));
    ctrl.applyResolveResult(m29ResolveResult(
        makeCandidate(QStringLiteral("m29-ask1"), QStringLiteral("http://127.0.0.1:17420/stream/ask/1")),
        QStringLiteral("ask"), false, true), true);
    mock->emitErrorForTest(QStringLiteral("boom"));

    QCOMPARE(requested.size(), 0);
    QCOMPARE(fallbackSpy.count(), 1);
    QVERIFY(ctrl.externalFallbackNeeded());
}

void TestAudioController::m63PlayReplyPublishesCandidates() {
    // UI Milestone 63 (D5): the automatic play resolve publishes its candidates
    // and the fallback/deadline metadata, so the sources panel attaches to the
    // same pass instead of issuing a second search.
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    const QVariantMap track = makeTrack(QStringLiteral("rec-m63"), QStringLiteral("Nightcall"),
                                        QStringLiteral("Kavinsky"), 258000);
    ctrl.resolveSourcesForTrack(track, true);
    const QString token = ctrl.sourcesToken();
    QVERIFY(!token.isEmpty());

    const QVariantMap local = makeCandidate(QStringLiteral("m63-local"),
                                            QStringLiteral("http://127.0.0.1:17420/stream/local/m63"));
    QVariantMap fallback;
    fallback.insert(QStringLiteral("candidate_id"), QStringLiteral("m63-yt"));
    fallback.insert(QStringLiteral("tier"), 4);
    fallback.insert(QStringLiteral("delivery"), QStringLiteral("youtube_music"));
    fallback.insert(QStringLiteral("youtube_video_id"), QStringLiteral("yt63"));
    fallback.insert(QStringLiteral("provider_kind"), QStringLiteral("youtube_music"));

    QVariantMap reply;
    reply.insert(QStringLiteral("resolve_token"), token);
    reply.insert(QStringLiteral("complete"), true);
    reply.insert(QStringLiteral("timed_out"), false);
    reply.insert(QStringLiteral("stop_reason"), QStringLiteral("complete"));
    reply.insert(QStringLiteral("max_silence_ms"), 15000);
    reply.insert(QStringLiteral("candidates"), QVariantList{local, fallback});
    reply.insert(QStringLiteral("best"), local);
    reply.insert(QStringLiteral("fallback"), fallback);
    reply.insert(QStringLiteral("timings_ms"), QVariantMap{{QStringLiteral("total"), 250}});
    ctrl.applyResolveResult(reply, true);

    QCOMPARE(ctrl.resolvedCandidates().size(), 2);
    QCOMPARE(ctrl.maxSilenceMs(), 15000);
    QVERIFY(!ctrl.sourcesLoading());
    QCOMPARE(ctrl.sourcesPhase(), QStringLiteral("done"));
}

void TestAudioController::m35PartialProgressMergesWithoutAutoPlay() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    const QVariantMap track = makeTrack(QStringLiteral("rec-m35"), QStringLiteral("M35 Track"),
                                        QStringLiteral("Artist"), 200000);
    ctrl.resolveSourcesForTrack(track, false);
    const QString token = ctrl.sourcesToken();
    QVERIFY(!token.isEmpty());

    const QVariantMap local = makeCandidate(QStringLiteral("local-1"),
                                            QStringLiteral("http://127.0.0.1:17420/stream/local/1"));
    QVariantMap progress;
    progress.insert(QStringLiteral("resolve_token"), token);
    progress.insert(QStringLiteral("phase"), QStringLiteral("local"));
    progress.insert(QStringLiteral("candidates"), QVariantList{local});
    ctrl.applyResolveProgress(progress);

    QCOMPARE(ctrl.resolvedCandidates().size(), 1);
    QVERIFY(ctrl.sourcesLoading());
    QCOMPARE(ctrl.sourcesPhase(), QStringLiteral("local"));
    QVERIFY(ctrl.currentStreamUrl().isEmpty());

    // The same delta twice must not duplicate the row.
    ctrl.applyResolveProgress(progress);
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);

    QVariantMap finalRes;
    finalRes.insert(QStringLiteral("resolve_token"), token);
    finalRes.insert(QStringLiteral("complete"), true);
    finalRes.insert(QStringLiteral("candidates"), QVariantList{local});
    finalRes.insert(QStringLiteral("external_available"), false);
    finalRes.insert(QStringLiteral("external_queried"), false);
    finalRes.insert(QStringLiteral("external_fallback_needed"), false);
    finalRes.insert(QStringLiteral("external_mode"), QStringLiteral("auto"));
    finalRes.insert(QStringLiteral("local_playable"), true);
    ctrl.applyResolveResult(finalRes, false);

    QVERIFY(!ctrl.sourcesLoading());
    QCOMPARE(ctrl.sourcesPhase(), QStringLiteral("done"));
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);
    QVERIFY(ctrl.currentStreamUrl().isEmpty());
}

void TestAudioController::m35StaleTokenAndLateEventsIgnored() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    const QVariantMap track = makeTrack(QStringLiteral("rec-m35-stale"), QStringLiteral("M35 Stale"),
                                        QStringLiteral("Artist"), 200000);
    ctrl.resolveSourcesForTrack(track, false);
    const QString token = ctrl.sourcesToken();

    QVariantMap local;
    local.insert(QStringLiteral("candidate_id"), QStringLiteral("local-1"));
    local.insert(QStringLiteral("tier"), 1);
    local.insert(QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/local/1"));
    QVariantMap progress;
    progress.insert(QStringLiteral("resolve_token"), token);
    progress.insert(QStringLiteral("phase"), QStringLiteral("local"));
    progress.insert(QStringLiteral("candidates"), QVariantList{local});
    ctrl.applyResolveProgress(progress);
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);

    QVariantMap stale = progress;
    stale.insert(QStringLiteral("resolve_token"), QStringLiteral("999"));
    QVariantMap other;
    other.insert(QStringLiteral("candidate_id"), QStringLiteral("stale-1"));
    other.insert(QStringLiteral("tier"), 1);
    stale.insert(QStringLiteral("candidates"), QVariantList{other});
    ctrl.applyResolveProgress(stale);
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);

    QVariantMap finalRes;
    finalRes.insert(QStringLiteral("resolve_token"), token);
    finalRes.insert(QStringLiteral("complete"), true);
    finalRes.insert(QStringLiteral("candidates"), QVariantList{local});
    ctrl.applyResolveResult(finalRes, false);
    QCOMPARE(ctrl.sourcesPhase(), QStringLiteral("done"));

    // A late provider event after the final must not mutate the completed list.
    QVariantMap late = progress;
    late.insert(QStringLiteral("phase"), QStringLiteral("provider"));
    late.insert(QStringLiteral("candidates"), QVariantList{other});
    ctrl.applyResolveProgress(late);
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);
}

void TestAudioController::m35CancelKeepsRowsAndClearsLoading() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    const QVariantMap track = makeTrack(QStringLiteral("rec-m35-cancel"), QStringLiteral("M35 Cancel"),
                                        QStringLiteral("Artist"), 200000);
    ctrl.resolveSourcesForTrack(track, false);
    const QString token = ctrl.sourcesToken();

    const QVariantMap local = makeCandidate(QStringLiteral("local-1"),
                                            QStringLiteral("http://127.0.0.1:17420/stream/local/1"));
    QVariantMap progress;
    progress.insert(QStringLiteral("resolve_token"), token);
    progress.insert(QStringLiteral("phase"), QStringLiteral("local"));
    progress.insert(QStringLiteral("candidates"), QVariantList{local});
    ctrl.applyResolveProgress(progress);
    QVERIFY(ctrl.sourcesLoading());

    ctrl.cancelSourceResolve();
    QVERIFY(!ctrl.sourcesLoading());
    QCOMPARE(ctrl.sourcesPhase(), QStringLiteral("canceled"));
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);
    QVERIFY(ctrl.sourcesToken() != token);

    QVariantMap staleFinal;
    staleFinal.insert(QStringLiteral("resolve_token"), token);
    staleFinal.insert(QStringLiteral("complete"), true);
    staleFinal.insert(QStringLiteral("candidates"), QVariantList{});
    ctrl.applyResolveResult(staleFinal, false);
    QCOMPARE(ctrl.sourcesPhase(), QStringLiteral("canceled"));
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);
}

void TestAudioController::m35MemoInstantRenderAndInvalidation() {
    AudioController ctrl(std::make_unique<MockAudioBackend>());
    const QVariantMap track = makeTrack(QStringLiteral("rec-m35-memo"), QStringLiteral("M35 Memo"),
                                        QStringLiteral("Artist"), 200000);
    ctrl.resolveSourcesForTrack(track, false);
    const QString token = ctrl.sourcesToken();
    const QVariantMap local = makeCandidate(QStringLiteral("local-1"),
                                            QStringLiteral("http://127.0.0.1:17420/stream/local/1"));
    QVariantMap finalRes;
    finalRes.insert(QStringLiteral("resolve_token"), token);
    finalRes.insert(QStringLiteral("complete"), true);
    finalRes.insert(QStringLiteral("candidates"), QVariantList{local});
    ctrl.applyResolveResult(finalRes, false);
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);

    ctrl.resolveSourcesForTrack(track, false);
    QVERIFY(ctrl.sourcesCached());
    QCOMPARE(ctrl.resolvedCandidates().size(), 1);
    QVERIFY(ctrl.sourcesCachedAgeMs() >= 0);

    ctrl.resolveSourcesForTrack(makeTrack(QStringLiteral("rec-m35-other"), QStringLiteral("Other"),
                                          QStringLiteral("Artist"), 200000), false);
    QVERIFY(!ctrl.sourcesCached());
    QCOMPARE(ctrl.resolvedCandidates().size(), 0);
}

void TestAudioController::m43LiveAudioParamsAndHintOverride() {
    auto mockOwner = std::make_unique<MockAudioBackend>();
    MockAudioBackend* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.playTrack(makeTrack(QStringLiteral("t-m43"), QStringLiteral("M43 Track"), QStringLiteral("Artist"), 180000));

    // Hint-only candidate (e.g., parsed from release title before playback decoder runs).
    QVariantMap hintCand = makeCandidate(QStringLiteral("hint-1"),
                                         QStringLiteral("http://127.0.0.1:17420/stream/external/hint-1/0"));
    hintCand.insert(QStringLiteral("tier"), 4);
    hintCand.insert(QStringLiteral("sample_rate_hz"), 96000);
    hintCand.insert(QStringLiteral("bit_depth"), 24);
    hintCand.insert(QStringLiteral("quality_probed"), false);

    ctrl.applyResolvedStream(hintCand);
    QCOMPARE(ctrl.streamCodec(), QStringLiteral("FLAC"));
    QCOMPARE(ctrl.streamSampleRateHz(), 96000);
    QCOMPARE(ctrl.streamBitDepth(), 24);
    QCOMPARE(ctrl.streamQualityProbed(), false);

    // Live decoder telemetry confirms real params and upgrades unprobed hints.
    QSignalSpy streamSpy(&ctrl, &AudioController::currentStreamChanged);
    emit mock->audioParamsChanged(1411, 44100, 16, 2);
    QVERIFY(streamSpy.count() >= 1);
    QCOMPARE(ctrl.streamBitrateKbps(), 1411);
    QCOMPARE(ctrl.streamSampleRateHz(), 44100);
    QCOMPARE(ctrl.streamBitDepth(), 16);
    QCOMPARE(ctrl.streamChannels(), 2);
    QCOMPARE(ctrl.streamQualityProbed(), true);

    // Once probed, existing non-zero telemetry must not be overwritten by later updates.
    emit mock->audioParamsChanged(999, 48000, 24, 2);
    QCOMPARE(ctrl.streamBitrateKbps(), 1411);
    QCOMPARE(ctrl.streamSampleRateHz(), 44100);
    QCOMPARE(ctrl.streamBitDepth(), 16);
}


namespace {

// UI Milestone 56 helpers ---------------------------------------------------

int m56CountCalls(const QSignalSpy& spy, const QString& method) {
    int count = 0;
    for (const QList<QVariant>& args : spy) {
        if (args.at(1).toString() == method) {
            ++count;
        }
    }
    return count;
}

QVariantMap m56FindResponse(const QSignalSpy& spy, const QString& method) {
    for (const QList<QVariant>& args : spy) {
        if (args.at(1).toString() != method) {
            continue;
        }
        const QJsonDocument doc = QJsonDocument::fromJson(args.at(2).toString().toUtf8());
        return doc.isObject() ? doc.object().value(QStringLiteral("data")).toObject().toVariantMap()
                              : QVariantMap{};
    }
    return {};
}

QStringList m56ModelTitles(JsonListModel* model) {
    QStringList titles;
    for (int i = 0; i < model->count(); ++i) {
        titles.append(model->get(i).value(QStringLiteral("title")).toString());
    }
    return titles;
}

} // namespace

void TestAudioController::m56SessionSnapshotAndRestoreNoAutoplay() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY2(bridge.start(makeOfflineCoreConfig(tempDir)), "offline core failed to start");
    QSignalSpy spy(&bridge, &CoreBridge::callFinished);

    QVariantList album;
    QStringList titles;
    for (int i = 0; i < 6; ++i) {
        titles.append(QStringLiteral("Session %1").arg(i));
        album.append(makeTrack(QStringLiteral("s%1").arg(i), titles.last(), QStringLiteral("Artist"), 200000));
    }

    QStringList expectedUpNext;
    {
        AudioController ctrl(std::make_unique<MockAudioBackend>());
        ctrl.attachCoreBridge(&bridge);
        ctrl.setSessionSaveDebounceMsForTest(600000); // single deterministic write below
        ctrl.playTrackList(album, 0, false);
        ctrl.setShuffle(true);
        ctrl.jumpToUpNext(2);
        ctrl.setRepeatMode(QStringLiteral("all"));
        ctrl.addToQueue(makeTrack(QStringLiteral("m1"), QStringLiteral("Manual 1"), QStringLiteral("Artist")));
        ctrl.addToQueue(makeTrack(QStringLiteral("m2"), QStringLiteral("Manual 2"), QStringLiteral("Artist")));
        ctrl.setSimulatedPositionMs(151000);
        expectedUpNext = m56ModelTitles(ctrl.upNextModel());
        QCOMPARE(expectedUpNext.size(), 2);
        ctrl.flushPlaybackSessionBlocking();
        QVERIFY(ctrl.shuffle());
        QCOMPARE(ctrl.repeatMode(), QStringLiteral("all"));
    }

    // Drain the first controller's in-flight resolves so the next spy only sees
    // calls dispatched by the restore path.
    QTRY_VERIFY_WITH_TIMEOUT(m56CountCalls(spy, QStringLiteral("stream.resolve")) >= 2, 5000);
    QTest::qWait(150);

    // A brand new controller on the same core must restore the exact session.
    QSignalSpy restoreSpy(&bridge, &CoreBridge::callFinished);
    auto restoreMock = std::make_unique<MockAudioBackend>();
    auto* restoredMock = restoreMock.get();
    AudioController restored(std::move(restoreMock));
    restored.attachCoreBridge(&bridge);
    QTRY_VERIFY_WITH_TIMEOUT(restored.sessionRestored(), 5000);

    QCOMPARE(m56ModelTitles(restored.upNextModel()), expectedUpNext);
    QCOMPARE(restored.manualQueueCount(), 2);
    QVERIFY(restored.shuffle());
    QCOMPARE(restored.repeatMode(), QStringLiteral("all"));
    QCOMPARE(restored.positionMs(), qint64(151000));
    QCOMPARE(restored.restoredPositionMs(), qint64(151000));
    QVERIFY(restored.paused());
    QVERIFY(!restored.playing());
    QVERIFY(restored.hasCurrentTrack());

    // Restore is silent: no resolve, no open, no history, no scrobble, no prefetch,
    // and the backend was never touched.
    QCOMPARE(m56CountCalls(restoreSpy, QStringLiteral("stream.resolve")), 0);
    QCOMPARE(m56CountCalls(restoreSpy, QStringLiteral("stream.openCandidate")), 0);
    QCOMPARE(m56CountCalls(restoreSpy, QStringLiteral("library.history.record")), 0);
    QCOMPARE(m56CountCalls(restoreSpy, QStringLiteral("stream.prefetch")), 0);
    for (const QList<QVariant>& args : restoreSpy) {
        QVERIFY(!args.at(1).toString().startsWith(QStringLiteral("scrobble.")));
    }
    QCOMPARE(restoredMock->setSourceCalls, 0);
    QCOMPARE(restoredMock->playCalls, 0);
    QVERIFY(restored.currentStreamUrl().isEmpty());

    // Reconnect twice: the one-shot guard must not re-read or clobber the session.
    QSignalSpy reconnectSpy(&bridge, &CoreBridge::callFinished);
    bridge.stop();
    QVERIFY(bridge.start(makeOfflineCoreConfig(tempDir)));
    QTest::qWait(100);
    bridge.stop();
    QVERIFY(bridge.start(makeOfflineCoreConfig(tempDir)));
    QTest::qWait(150);
    QCOMPARE(m56CountCalls(reconnectSpy, QStringLiteral("playback.state.get")), 0);
    QCOMPARE(m56ModelTitles(restored.upNextModel()), expectedUpNext);

    // Pristine guard: a reply that lands after the user already played is discarded.
    {
        QSignalSpy guardSpy(&bridge, &CoreBridge::callFinished);
        AudioController late(std::make_unique<MockAudioBackend>());
        late.attachCoreBridge(&bridge);
        late.setSessionSaveDebounceMsForTest(600000);
        late.playTrackList({makeTrack(QStringLiteral("local"), QStringLiteral("Local Track"), QStringLiteral("Artist"))}, 0, false);
        QTest::qWait(300);
        QVERIFY(!late.sessionRestored());
        QCOMPARE(late.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Local Track"));
        QCOMPARE(m56CountCalls(guardSpy, QStringLiteral("stream.resolve")), 1);
    }

    // Radio restores as a plain queue: no refill for a session id we do not have.
    {
        AudioController radio(std::make_unique<MockAudioBackend>());
        radio.attachCoreBridge(&bridge);
        radio.setSessionSaveDebounceMsForTest(600000);
        radio.startRadioQueue(QVariantMap{{QStringLiteral("type"), QStringLiteral("track")}},
                              QStringLiteral("Seed"), album, QStringLiteral("session-1"));
        radio.flushPlaybackSessionBlocking();
    }
    {
        QSignalSpy radioSpy(&bridge, &CoreBridge::callFinished);
        AudioController restoredRadio(std::make_unique<MockAudioBackend>());
        restoredRadio.attachCoreBridge(&bridge);
        QTRY_VERIFY_WITH_TIMEOUT(restoredRadio.sessionRestored(), 5000);
        QVERIFY(!restoredRadio.radioActive());
        QSignalSpy refillSpy(&restoredRadio, &AudioController::radioRefillNeeded);
        restoredRadio.setSimulatedPositionMs(150000);
        QTest::qWait(100);
        QCOMPARE(refillSpy.count(), 0);
    }

    // Party mode: never persisted, and entering it clears what was stored.
    {
        QSignalSpy partySpy(&bridge, &CoreBridge::callFinished);
        AudioController party(std::make_unique<MockAudioBackend>());
        party.attachCoreBridge(&bridge);
        party.setSessionSaveDebounceMsForTest(600000);
        party.playTrackList(album, 0, false);
        const int before = m56CountCalls(partySpy, QStringLiteral("playback.state.save"));
        party.setPartyMode(true, true);
        party.addToQueue(makeTrack(QStringLiteral("x"), QStringLiteral("Party Track"), QStringLiteral("Artist")));
        QTest::qWait(100);
        QCOMPARE(m56CountCalls(partySpy, QStringLiteral("playback.state.clear")), 1);
        QCOMPARE(m56CountCalls(partySpy, QStringLiteral("playback.state.save")), before);
    }
}

void TestAudioController::m56SaveTriggerCadence() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY(bridge.start(makeOfflineCoreConfig(tempDir)));
    QSignalSpy spy(&bridge, &CoreBridge::callFinished);

    AudioController ctrl(std::make_unique<MockAudioBackend>());
    ctrl.attachCoreBridge(&bridge);
    ctrl.setSessionSaveDebounceMsForTest(0);
    QVariantList album;
    for (int i = 0; i < 4; ++i) {
        album.append(makeTrack(QStringLiteral("c%1").arg(i), QStringLiteral("Cadence %1").arg(i), QStringLiteral("Artist")));
    }
    ctrl.playTrackList(album, 0, false);
    QTRY_VERIFY_WITH_TIMEOUT(m56CountCalls(spy, QStringLiteral("playback.state.save")) >= 1, 5000);
    const int baseline = m56CountCalls(spy, QStringLiteral("playback.state.save"));
    QVERIFY(m56FindResponse(spy, QStringLiteral("playback.state.save"))
                .value(QStringLiteral("tracks_included"))
                .toBool());

    for (int positionMs = 1000; positionMs <= 60000; positionMs += 1000) {
        ctrl.setSimulatedPositionMs(positionMs);
    }
    // 60 s at a 5 000 ms delta -> twelve writes, no matter how fast the loop runs.
    QTRY_COMPARE_WITH_TIMEOUT(m56CountCalls(spy, QStringLiteral("playback.state.save")), baseline + 12, 5000);
    int includedTracks = 0;
    for (const QList<QVariant>& args : spy) {
        if (args.at(1).toString() != QStringLiteral("playback.state.save")) {
            continue;
        }
        const QJsonDocument doc = QJsonDocument::fromJson(args.at(2).toString().toUtf8());
        if (doc.object().value(QStringLiteral("data")).toObject().value(QStringLiteral("tracks_included")).toBool()) {
            ++includedTracks;
        }
    }
    QCOMPARE(includedTracks, 1);
    QCOMPARE(m56CountCalls(spy, QStringLiteral("playback.state.save")), baseline + 12);
}

void TestAudioController::m56PendingResumeAbortPaths() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY(bridge.start(makeOfflineCoreConfig(tempDir)));

    const QVariantList context{
        makeTrack(QStringLiteral("p0"), QStringLiteral("Pending 0"), QStringLiteral("Artist"), 200000),
        makeTrack(QStringLiteral("p1"), QStringLiteral("Pending 1"), QStringLiteral("Artist"), 200000),
    };

    // Seed the stored session once: second track, 151 s.
    {
        AudioController seed(std::make_unique<MockAudioBackend>());
        seed.attachCoreBridge(&bridge);
        seed.setSessionSaveDebounceMsForTest(600000);
        seed.playTrackList(context, 0, false);
        seed.jumpToUpNext(0);
        seed.setSimulatedPositionMs(151000);
        seed.flushPlaybackSessionBlocking();
    }

    // Happy path: the seek lands after setSource and before play().
    {
        auto mockOwner = std::make_unique<MockAudioBackend>();
        auto* mock = mockOwner.get();
        AudioController ctrl(std::move(mockOwner));
        ctrl.attachCoreBridge(&bridge);
        QTRY_VERIFY_WITH_TIMEOUT(ctrl.sessionRestored(), 5000);
        QCOMPARE(ctrl.positionMs(), qint64(151000));
        ctrl.play();
        ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c1"), QStringLiteral("http://127.0.0.1:17420/stream/p/1")));
        QCOMPARE(mock->events,
                 (QStringList{QStringLiteral("source"), QStringLiteral("seek:151000"), QStringLiteral("play")}));
        QCOMPARE(mock->lastSeekMs, qint64(151000));
        QVERIFY(!ctrl.sessionRestored());
        QVERIFY(ctrl.playing());
    }

    // Choosing another track before Play abandons the pending position.
    {
        auto mockOwner = std::make_unique<MockAudioBackend>();
        auto* mock = mockOwner.get();
        AudioController ctrl(std::move(mockOwner));
        ctrl.attachCoreBridge(&bridge);
        QTRY_VERIFY_WITH_TIMEOUT(ctrl.sessionRestored(), 5000);
        ctrl.playTrackList({makeTrack(QStringLiteral("other"), QStringLiteral("Other"), QStringLiteral("Artist"))}, 0, false);
        ctrl.play();
        ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c2"), QStringLiteral("http://127.0.0.1:17420/stream/o/1")));
        QCOMPARE(mock->seekCalls, 0);
        QVERIFY(mock->events.contains(QStringLiteral("play")));
    }

    // An explicit seek before Play becomes the resume point.
    {
        auto mockOwner = std::make_unique<MockAudioBackend>();
        auto* mock = mockOwner.get();
        AudioController ctrl(std::move(mockOwner));
        ctrl.attachCoreBridge(&bridge);
        QTRY_VERIFY_WITH_TIMEOUT(ctrl.sessionRestored(), 5000);
        ctrl.seekToMs(30000);
        ctrl.play();
        ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c3"), QStringLiteral("http://127.0.0.1:17420/stream/p/2")));
        QCOMPARE(mock->lastSeekMs, qint64(30000));
    }

    // Stop clears the pending position; Play afterwards starts from zero.
    {
        auto mockOwner = std::make_unique<MockAudioBackend>();
        auto* mock = mockOwner.get();
        AudioController ctrl(std::move(mockOwner));
        ctrl.attachCoreBridge(&bridge);
        QTRY_VERIFY_WITH_TIMEOUT(ctrl.sessionRestored(), 5000);
        ctrl.stop();
        ctrl.play();
        ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c4"), QStringLiteral("http://127.0.0.1:17420/stream/p/3")));
        QCOMPARE(mock->seekCalls, 0);
        QVERIFY(!ctrl.sessionRestored());
    }

    // A failed resolve keeps the pending position so a retry still resumes.
    {
        auto mockOwner = std::make_unique<MockAudioBackend>();
        auto* mock = mockOwner.get();
        AudioController ctrl(std::move(mockOwner));
        ctrl.attachCoreBridge(&bridge);
        QTRY_VERIFY_WITH_TIMEOUT(ctrl.sessionRestored(), 5000);
        ctrl.play();
        QTRY_VERIFY_WITH_TIMEOUT(!ctrl.errorString().isEmpty(), 8000);
        QVERIFY(!ctrl.playing());
        ctrl.play();
        ctrl.applyResolvedStream(makeCandidate(QStringLiteral("c5"), QStringLiteral("http://127.0.0.1:17420/stream/p/4")));
        QCOMPARE(mock->lastSeekMs, qint64(151000));
    }
}

void TestAudioController::m64ComfortsReachBackendAndFadeOut() {
    auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true, true);
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    QVERIFY(ctrl.supportsSilenceSkip());
    ctrl.setPlaybackSpeed(1.5);
    QCOMPARE(mock->lastPlaybackSpeed, 1.5);
    ctrl.setPlaybackSpeed(9.0);
    QCOMPARE(mock->lastPlaybackSpeed, 2.0);
    ctrl.setPlaybackSpeed(0.1);
    QCOMPARE(mock->lastPlaybackSpeed, 0.5);

    ctrl.setSilenceSkipEnabled(true);
    QVERIFY(mock->lastSilenceSkip);
    QVERIFY(ctrl.silenceSkipActive());
    ctrl.setSilenceSkipEnabled(false);
    QVERIFY(!mock->lastSilenceSkip);
    QVERIFY(!ctrl.silenceSkipActive());

    // The fade ramps the backend volume down, pauses, and restores the user volume.
    ctrl.setVolume(0.8);
    ctrl.fadeOutAndPause(200);
    QTRY_VERIFY_WITH_TIMEOUT(mock->pauseCalls > 0, 3000);
    QCOMPARE(mock->pauseCalls, 1);
    QVERIFY(qAbs(static_cast<double>(mock->lastVolume) - 0.8) < 0.01);

    // Backends without a filter graph report the limitation honestly.
    auto noSilenceOwner = std::make_unique<MockAudioBackend>(true, true, true, false);
    auto* noSilenceMock = noSilenceOwner.get();
    AudioController noSilence(std::move(noSilenceOwner));
    QVERIFY(!noSilence.supportsSilenceSkip());
    noSilence.setSilenceSkipEnabled(true);
    QVERIFY(noSilence.silenceSkipEnabled());
    QVERIFY(!noSilence.silenceSkipActive());
    QVERIFY(!noSilenceMock->lastSilenceSkip);
}

// UI Milestone 93: end-of-album boundary and comfort presets ------------------

namespace {

QVariantMap m93Track(const QString& id, const QString& title, const QString& artist,
                     const QString& albumTitle, const QString& albumMbid = QString()) {
    QVariantMap m = makeTrack(id, title, artist);
    m.insert(QStringLiteral("album_title"), albumTitle);
    if (!albumMbid.isEmpty()) {
        m.insert(QStringLiteral("album_mbid"), albumMbid);
    }
    return m;
}

} // namespace

void TestAudioController::TestM93EndOfAlbumStopsAtAlbumBoundary() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY2(bridge.start(makeOfflineCoreConfig(tempDir)), "offline core failed to start");
    QSignalSpy callSpy(&bridge, &CoreBridge::callFinished);

    auto mockOwner = std::make_unique<MockAudioBackend>();
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.attachCoreBridge(&bridge);
    QTRY_VERIFY_WITH_TIMEOUT(bridge.coreConnected(), 5000);
    QSignalSpy reachedSpy(&ctrl, &AudioController::sleepTimerEndOfAlbumReached);
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("off"));

    // (a) Different album identities stop at the boundary.
    QVariantList albums;
    albums.append(m93Track(QStringLiteral("a1"), QStringLiteral("One"), QStringLiteral("Artist"),
                           QStringLiteral("Album A"), QStringLiteral("album-a")));
    albums.append(m93Track(QStringLiteral("a2"), QStringLiteral("Two"), QStringLiteral("Artist"),
                           QStringLiteral("Album B"), QStringLiteral("album-b")));
    ctrl.playTrackList(albums, 0, false);
    ctrl.setSleepTimerStateForTest(QStringLiteral("end_of_album"), 0, 0, 0);
    QVERIFY(ctrl.sleepTimerEndOfAlbum());
    QVERIFY(mock->clearNextSourceCalls >= 1);
    const int pauseBefore = mock->pauseCalls;
    mock->triggerEndOfMedia();
    QTRY_COMPARE(reachedSpy.count(), 1);
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("off"));
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("a1"));
    QCOMPARE(mock->pauseCalls, pauseBefore + 1);
    QTRY_VERIFY_WITH_TIMEOUT(m56CountCalls(callSpy, QStringLiteral("playback.comforts.track_ended")) >= 1, 3000);

    // (b) Missing album identity is a conservative boundary.
    reachedSpy.clear();
    QVariantList unknown;
    unknown.append(makeTrack(QStringLiteral("u1"), QStringLiteral("Mystery"), QStringLiteral("Artist")));
    unknown.append(m93Track(QStringLiteral("u2"), QStringLiteral("Mystery 2"), QStringLiteral("Artist"),
                            QStringLiteral("Unknown"), QStringLiteral("album-u")));
    ctrl.playTrackList(unknown, 0, false);
    ctrl.setSleepTimerStateForTest(QStringLiteral("end_of_album"), 0, 0, 0);
    mock->triggerEndOfMedia();
    QTRY_COMPARE(reachedSpy.count(), 1);
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("off"));
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("u1"));

    // (c) Queue end stops even with repeat-all armed (wraparound is not a continuation).
    reachedSpy.clear();
    QVariantList single;
    single.append(m93Track(QStringLiteral("s1"), QStringLiteral("Solo"), QStringLiteral("Artist"),
                           QStringLiteral("Solo Album"), QStringLiteral("album-solo")));
    ctrl.setRepeatMode(QStringLiteral("all"));
    ctrl.playTrackList(single, 0, false);
    ctrl.setSleepTimerStateForTest(QStringLiteral("end_of_album"), 0, 0, 0);
    mock->triggerEndOfMedia();
    QTRY_COMPARE(reachedSpy.count(), 1);
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("off"));
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("s1"));

    // (d) Repeat-one never loops forever: the boundary stop fires.
    reachedSpy.clear();
    ctrl.setRepeatMode(QStringLiteral("one"));
    ctrl.playTrackList(single, 0, false);
    ctrl.setSleepTimerStateForTest(QStringLiteral("end_of_album"), 0, 0, 0);
    mock->triggerEndOfMedia();
    QTRY_COMPARE(reachedSpy.count(), 1);
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("off"));
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("s1"));
    QTRY_VERIFY_WITH_TIMEOUT(
        m56CountCalls(callSpy, QStringLiteral("playback.comforts.track_ended")) >= 4, 3000);
}

void TestAudioController::TestM93EndOfAlbumContinuesWithinSameAlbum() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY2(bridge.start(makeOfflineCoreConfig(tempDir)), "offline core failed to start");
    QSignalSpy callSpy(&bridge, &CoreBridge::callFinished);

    auto mockOwner = std::make_unique<MockAudioBackend>();
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.attachCoreBridge(&bridge);
    QTRY_VERIFY_WITH_TIMEOUT(bridge.coreConnected(), 5000);
    QSignalSpy reachedSpy(&ctrl, &AudioController::sleepTimerEndOfAlbumReached);

    // Same album MBID continues and leaves the timer armed.
    QVariantList byMbid;
    byMbid.append(m93Track(QStringLiteral("m1"), QStringLiteral("One"), QStringLiteral("Artist"),
                           QStringLiteral("Different Title"), QStringLiteral("album-1")));
    byMbid.append(m93Track(QStringLiteral("m2"), QStringLiteral("Two"), QStringLiteral("Other Artist"),
                           QStringLiteral("Another Title"), QStringLiteral(" ALBUM-1 ")));
    ctrl.playTrackList(byMbid, 0, false);
    ctrl.setSleepTimerStateForTest(QStringLiteral("end_of_album"), 0, 0, 0);
    mock->triggerEndOfMedia();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("m2"));
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("end_of_album"));
    QVERIFY(ctrl.sleepTimerEndOfAlbum());
    QCOMPARE(reachedSpy.count(), 0);
    QCOMPARE(mock->pauseCalls, 0);
    QCOMPARE(m56CountCalls(callSpy, QStringLiteral("playback.comforts.track_ended")), 0);

    // Fallback identity: normalized album title + artist name.
    QVariantList byTitle;
    byTitle.append(m93Track(QStringLiteral("t1"), QStringLiteral("One"), QStringLiteral("  Aurora  Fields "),
                            QStringLiteral(" Slow  Light ")));
    byTitle.append(m93Track(QStringLiteral("t2"), QStringLiteral("Two"), QStringLiteral("aurora fields"),
                            QStringLiteral("slow light")));
    ctrl.setSleepTimerStateForTest(QStringLiteral("off"), 0, 0, 0);
    ctrl.playTrackList(byTitle, 0, false);
    ctrl.setSleepTimerStateForTest(QStringLiteral("end_of_album"), 0, 0, 0);
    mock->triggerEndOfMedia();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("t2"));
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("end_of_album"));
    QCOMPARE(reachedSpy.count(), 0);
    QCOMPARE(mock->pauseCalls, 0);
    QCOMPARE(m56CountCalls(callSpy, QStringLiteral("playback.comforts.track_ended")), 0);

    // A manual queue entry is the linear next candidate.
    ctrl.setSleepTimerStateForTest(QStringLiteral("off"), 0, 0, 0);
    QVariantList context;
    context.append(m93Track(QStringLiteral("c1"), QStringLiteral("One"), QStringLiteral("Artist"),
                            QStringLiteral("Album"), QStringLiteral("album-c")));
    context.append(m93Track(QStringLiteral("c2"), QStringLiteral("Two"), QStringLiteral("Artist"),
                            QStringLiteral("Album"), QStringLiteral("album-c")));
    ctrl.playTrackList(context, 0, false);
    ctrl.addToQueue(m93Track(QStringLiteral("q1"), QStringLiteral("Queued"), QStringLiteral("Artist"),
                             QStringLiteral("Album"), QStringLiteral("album-c")));
    ctrl.setSleepTimerStateForTest(QStringLiteral("end_of_album"), 0, 0, 0);
    mock->triggerEndOfMedia();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("q1"));
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("end_of_album"));
    QCOMPARE(reachedSpy.count(), 0);
    QCOMPARE(m56CountCalls(callSpy, QStringLiteral("playback.comforts.track_ended")), 0);
}

void TestAudioController::TestM93PresetSettingsApplyAndShortcuts() {
    auto mockOwner = std::make_unique<MockAudioBackend>();
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    QCOMPARE(ctrl.sleepPresetMinutes().size(), 4);
    QCOMPARE(ctrl.sleepPresetMinutes().at(0).toInt(), 15);
    QCOMPARE(ctrl.speedPresetValues().size(), 8);
    QVERIFY(qAbs(ctrl.speedPresetValues().at(2).toDouble() - 0.9) < 1e-9);

    QSignalSpy presetsSpy(&ctrl, &AudioController::comfortPresetsChanged);
    QVariantMap pb;
    pb.insert(QStringLiteral("sleep_preset_minutes"), QVariantList{20, 35, 60, 90});
    pb.insert(QStringLiteral("speed_preset_values"),
              QVariantList{0.5, 0.75, 0.95, 1.5, 1.25, 1.5, 1.75, 2.0});
    ctrl.applyPlaybackSettingsMapForTest(pb);
    QCOMPARE(presetsSpy.count(), 1);
    QCOMPARE(ctrl.sleepPresetMinutes().at(0).toInt(), 20);
    QCOMPARE(ctrl.sleepPresetMinutes().at(1).toInt(), 35);
    QVERIFY(qAbs(ctrl.speedPresetValues().at(2).toDouble() - 0.95) < 1e-9);
    // Slot 3 is forced to 1.0 even if a malformed payload tries to change it.
    QVERIFY(qAbs(ctrl.speedPresetValues().at(3).toDouble() - 1.0) < 1e-9);
    // Re-applying identical values emits nothing; malformed/wrong-length data is ignored.
    ctrl.applyPlaybackSettingsMapForTest(pb);
    QCOMPARE(presetsSpy.count(), 1);
    QVariantMap bad;
    bad.insert(QStringLiteral("sleep_preset_minutes"), QVariantList{20, 35});
    bad.insert(QStringLiteral("speed_preset_values"), QVariantList{1.0});
    ctrl.applyPlaybackSettingsMapForTest(bad);
    QCOMPARE(presetsSpy.count(), 1);
    QCOMPARE(ctrl.sleepPresetMinutes().at(0).toInt(), 20);
    QVariantMap malformed;
    malformed.insert(QStringLiteral("sleep_preset_minutes"),
                     QVariantList{QStringLiteral("5"), 35, 60, 90});
    malformed.insert(QStringLiteral("speed_preset_values"),
                     QVariantList{0.5, 0.75, 0.9, 1.0, 1.25, 1.5, 1.75, QStringLiteral("2.0")});
    ctrl.applyPlaybackSettingsMapForTest(malformed);
    QCOMPARE(presetsSpy.count(), 1);
    QCOMPARE(ctrl.sleepPresetMinutes().at(0).toInt(), 20);
    QVERIFY(qAbs(ctrl.speedPresetValues().at(7).toDouble() - 2.0) < 1e-9);

    // Shortcuts relay through userSetPlaybackSpeed and clamp to [0.5, 2.0].
    ctrl.setPlaybackSpeed(1.5);
    ctrl.nudgePlaybackSpeed(0.10);
    QVERIFY(qAbs(ctrl.playbackSpeed() - 1.6) < 1e-9);
    ctrl.nudgePlaybackSpeed(1.0);
    QVERIFY(qAbs(ctrl.playbackSpeed() - 2.0) < 1e-9);
    ctrl.nudgePlaybackSpeed(-9.0);
    QVERIFY(qAbs(ctrl.playbackSpeed() - 0.5) < 1e-9);
    ctrl.resetPlaybackSpeedToDefault();
    QVERIFY(qAbs(ctrl.playbackSpeed() - 1.0) < 1e-9);
    QVERIFY(qAbs(mock->lastPlaybackSpeed - 1.0) < 1e-9);

    // Invokables without a connected bridge are safe no-ops.
    ctrl.adjustSleepPreset(0, 5);
    ctrl.adjustSpeedPreset(1, 0.05);
    ctrl.resetSleepPreset(0);
    ctrl.resetSpeedPreset(1);
    ctrl.startSleepTimerEndOfAlbum();
    QCOMPARE(ctrl.sleepTimerMode(), QStringLiteral("off"));
    QCOMPARE(ctrl.sleepPresetMinutes().at(0).toInt(), 20);
}

// UI Milestone 71: publish pipeline and continuation apply ---------------------

namespace {

QVariantMap m71Session(const QString& deviceId = QStringLiteral("dev-laptop")) {
    QVariantList tracks;
    for (int i = 0; i < 3; ++i) {
        QVariantMap track;
        track.insert(QStringLiteral("track_key"), QStringLiteral("mbid-m71-%1").arg(i));
        track.insert(QStringLiteral("recording_mbid"), QStringLiteral("mbid-m71-%1").arg(i));
        track.insert(QStringLiteral("title"), QStringLiteral("Continued %1").arg(i));
        track.insert(QStringLiteral("artist_name"), QStringLiteral("Aurora Fields"));
        track.insert(QStringLiteral("album_title"), QStringLiteral("Slow Light"));
        track.insert(QStringLiteral("duration_ms"), 214000);
        tracks.append(track);
    }
    QVariantMap session;
    session.insert(QStringLiteral("context_tracks"), tracks);
    session.insert(QStringLiteral("current_index"), 1);
    session.insert(QStringLiteral("position_ms"), 91000);
    session.insert(QStringLiteral("queue_kind"), QStringLiteral("context"));
    session.insert(QStringLiteral("skipped_count"), 2);
    session.insert(QStringLiteral("deduped_count"), 0);
    session.insert(QStringLiteral("total_count"), 3);
    Q_UNUSED(deviceId);
    return session;
}

int m71PublishCount(const QSignalSpy& spy) {
    return m56CountCalls(spy, QStringLiteral("continuity.publish"));
}

QVariantMap m71FindLastResponse(const QSignalSpy& spy, const QString& method) {
    for (int i = spy.size() - 1; i >= 0; --i) {
        const QList<QVariant>& args = spy.at(i);
        if (args.at(1).toString() != method) {
            continue;
        }
        const QJsonDocument doc = QJsonDocument::fromJson(args.at(2).toString().toUtf8());
        return doc.isObject() ? doc.object().value(QStringLiteral("data")).toObject().toVariantMap()
                              : QVariantMap{};
    }
    return {};
}

} // namespace

void TestAudioController::m71PublishOnPauseStopAndTrackChange() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY2(bridge.start(makeOfflineCoreConfig(tempDir)), "offline core failed to start");
    QSignalSpy spy(&bridge, &CoreBridge::callFinished);

    auto mockOwner = std::make_unique<MockAudioBackend>();
    AudioController ctrl(std::move(mockOwner));
    ctrl.attachCoreBridge(&bridge);
    ctrl.setContinuityPublishDebounceMsForTest(0);
    ctrl.setSessionSaveDebounceMsForTest(0);
    QTRY_VERIFY_WITH_TIMEOUT(bridge.coreConnected(), 5000);

    QVariantList album;
    for (int i = 0; i < 5; ++i) {
        QVariantMap track;
        track.insert(QStringLiteral("track_key"), QStringLiteral("mbid-pub-%1").arg(i));
        track.insert(QStringLiteral("recording_mbid"), QStringLiteral("mbid-pub-%1").arg(i));
        track.insert(QStringLiteral("title"), QStringLiteral("Published %1").arg(i));
        track.insert(QStringLiteral("artist_name"), QStringLiteral("Artist"));
        track.insert(QStringLiteral("duration_ms"), 200000);
        album.append(track);
    }
    ctrl.playTrackList(album, 0, false);
    QTRY_VERIFY_WITH_TIMEOUT(m71PublishCount(spy) >= 1, 3000);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("local-1"),
                                           QStringLiteral("http://127.0.0.1:17420/stream/local/1")));
    QTRY_VERIFY_WITH_TIMEOUT(ctrl.playing(), 3000);
    QTest::qWait(120);
    const int baseline = m71PublishCount(spy);
    QVERIFY(baseline >= 1);

    // The offline core still builds and validates the state before reporting that no
    // daemon is connected, so the response proves the bounded snapshot arrived.
    const QVariantMap first = m71FindLastResponse(spy, QStringLiteral("continuity.publish"));
    QCOMPARE(first.value(QStringLiteral("queue_count")).toInt(), 5);
    QCOMPARE(first.value(QStringLiteral("context_index")).toInt(), 0);
    QCOMPARE(first.value(QStringLiteral("published")).toBool(), false);
    QCOMPARE(first.value(QStringLiteral("reason")).toString(), QStringLiteral("not_connected"));

    // A seek settles into exactly one publish.
    ctrl.seekToMs(30000);
    QTRY_COMPARE_WITH_TIMEOUT(m71PublishCount(spy), baseline + 1, 3000);
    QTest::qWait(100);
    QCOMPARE(m71PublishCount(spy), baseline + 1);

    // Pause and stop are each published once (the explicit trigger and the backend
    // transition coalesce); stop moves to position 0 so its signature differs.
    ctrl.pause();
    QTRY_COMPARE_WITH_TIMEOUT(m71PublishCount(spy), baseline + 2, 3000);
    QTest::qWait(100);
    QCOMPARE(m71PublishCount(spy), baseline + 2);
    ctrl.stop();
    QTRY_COMPARE_WITH_TIMEOUT(m71PublishCount(spy), baseline + 3, 3000);
    QTest::qWait(100);
    QCOMPARE(m71PublishCount(spy), baseline + 3);

    // Simulated position ticks never publish.
    ctrl.setSimulatedPositionMs(31000);
    ctrl.advanceSimulatedPlaybackMs(5000);
    QTest::qWait(120);
    QCOMPARE(m71PublishCount(spy), baseline + 3);

    // Applying a continuity session is not a playback transition: stop and track-change
    // publishes are suppressed while the guard is up.
    ctrl.applyContinuitySession(m71Session(), QStringLiteral("Laptop"));
    QTest::qWait(150);
    QCOMPARE(m71PublishCount(spy), baseline + 3);
}

void TestAudioController::m71ContinueIsPausedUntilPlay() {
    QVariantMap session = m71Session();
    auto mockOwner = std::make_unique<MockAudioBackend>();
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    QSignalSpy resolveSpy(&ctrl, &AudioController::resolveRequested);
    ctrl.applyContinuitySession(session, QStringLiteral("Laptop"));
    QTest::qWait(150);

    // Nothing opened, nothing played, nothing seeked: the continuation is silent.
    QCOMPARE(mock->setSourceCalls, 0);
    QCOMPARE(mock->playCalls, 0);
    QCOMPARE(mock->seekCalls, 0);
    QCOMPARE(resolveSpy.count(), 0);
    QVERIFY(!ctrl.playing());
    QVERIFY(ctrl.paused());
    QVERIFY(ctrl.continuityRestored());
    QVERIFY(!ctrl.sessionRestored());
    QCOMPARE(ctrl.continuitySourceLabel(), QStringLiteral("Laptop"));
    QCOMPARE(ctrl.continuityPositionMs(), qint64(91000));
    QCOMPARE(ctrl.continuitySkippedCount(), 2);
    QCOMPARE(ctrl.positionMs(), qint64(91000));
    QCOMPARE(ctrl.manualQueueCount(), 0);
    QCOMPARE(ctrl.upNextCount(), 1);
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Continued 1"));
    QVERIFY(ctrl.currentStreamUrl().isEmpty());

    // Play is the only path to audio: it resolves a source, but the first audible frame
    // still waits for the resolved stream (no source exists in this offline test).
    ctrl.play();
    QTest::qWait(150);
    QCOMPARE(mock->playCalls, 0);
    QCOMPARE(mock->seekCalls, 0);

    // A user action that is not the continuation's own Play abandons the affordance.
    ctrl.playTrackList(QVariantList{session.value(QStringLiteral("context_tracks")).toList().at(2).toMap()}, 0, false);
    QVERIFY(!ctrl.continuityRestored());
}

void TestAudioController::m71ApplyContinuitySessionReplacesPlayingSession() {
    QVariantMap session = m71Session();
    auto mockOwner = std::make_unique<MockAudioBackend>();
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));

    QVariantMap playing;
    playing.insert(QStringLiteral("track_key"), QStringLiteral("mbid-playing"));
    playing.insert(QStringLiteral("recording_mbid"), QStringLiteral("mbid-playing"));
    playing.insert(QStringLiteral("title"), QStringLiteral("Local Track"));
    playing.insert(QStringLiteral("artist_name"), QStringLiteral("Local Artist"));
    playing.insert(QStringLiteral("duration_ms"), 200000);
    ctrl.playTrackList(QVariantList{playing}, 0, false);
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("local-1"), QStringLiteral("http://127.0.0.1:17420/stream/local/1")));
    QVERIFY(ctrl.playing());
    const int sourcesBefore = mock->setSourceCalls;
    const int stopsBefore = mock->stopCalls;

    ctrl.applyContinuitySession(session, QStringLiteral("Laptop"));
    QTest::qWait(120);

    QCOMPARE(mock->stopCalls, stopsBefore + 1);
    QCOMPARE(mock->setSourceCalls, sourcesBefore);
    QVERIFY(!ctrl.playing());
    QVERIFY(ctrl.paused());
    QVERIFY(ctrl.continuityRestored());
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Continued 1"));
    QCOMPARE(ctrl.manualQueueCount(), 0);
    QCOMPARE(ctrl.upNextCount(), 1);
    QCOMPARE(ctrl.positionMs(), qint64(91000));
}


void TestAudioController::m88TemporaryPreviewAttachAndFallback() {
    auto mockOwner = std::make_unique<MockAudioBackend>();
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.playTrackList(QVariantList{makeTrack(QStringLiteral("m88-t1"), QStringLiteral("One"),
                                              QStringLiteral("M88 Artist"), 180000)},
                       0, false);
    ctrl.setStartupStallTimeoutMsForTesting(25);

    QList<QVariantMap> previewRequests;
    ctrl.setTemporaryPreviewRequesterForTesting([&previewRequests](const QVariantMap& params) {
        previewRequests.append(params);
        return QStringLiteral("m88-preview-req-1");
    });

    QVariantMap active = makeCandidate(QStringLiteral("m88-active"),
                                       QStringLiteral("http://127.0.0.1:17420/stream/external/active/0"));
    active.insert(QStringLiteral("tier"), 4);
    active.insert(QStringLiteral("active_album_download"), true);
    active.insert(QStringLiteral("same_source_as_download"), true);
    active.insert(QStringLiteral("transfer_id"), QStringLiteral("external:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa:0"));
    ctrl.applyResolvedStream(active);
    QVERIFY(ctrl.playing());
    const int stopCallsBeforeFallback = mock->stopCalls;
    QVERIFY(!ctrl.temporaryPreview());
    QCOMPARE(ctrl.buildHistoryRecordPayload().value(QStringLiteral("temporary_preview")).toBool(), false);
    QCOMPARE(mock->lastSource, QUrl(QStringLiteral("http://127.0.0.1:17420/stream/external/active/0")));

    // Startup stall without audio frames triggers exactly one ephemeral preview resolve
    // while the active album download candidate stays attached and untouched.
    QTRY_COMPARE_WITH_TIMEOUT(previewRequests.size(), 1, 1000);
    QCOMPARE(previewRequests.first().value(QStringLiteral("temporary_preview_fallback")).toBool(), true);
    QCOMPARE(previewRequests.first().value(QStringLiteral("track")).toMap()
                     .value(QStringLiteral("recording_mbid")).toString(),
             QStringLiteral("m88-t1"));
    QCOMPARE(mock->lastSource, QUrl(QStringLiteral("http://127.0.0.1:17420/stream/external/active/0")));
    QCOMPARE(mock->stopCalls, stopCallsBeforeFallback);
    QVERIFY(ctrl.playing());
    QVERIFY(!ctrl.temporaryPreview());

    QVariantMap preview = makeCandidate(QStringLiteral("yt:yt88"),
                                        QStringLiteral("http://127.0.0.1:17420/stream/youtube/yt88"));
    preview.insert(QStringLiteral("tier"), 4);
    preview.insert(QStringLiteral("delivery"), QStringLiteral("youtube_music"));
    preview.insert(QStringLiteral("provider_kind"), QStringLiteral("youtube_music"));
    preview.insert(QStringLiteral("provider_name"), QStringLiteral("YouTube Music"));
    preview.insert(QStringLiteral("youtube_video_id"), QStringLiteral("yt88"));
    preview.insert(QStringLiteral("temporary_preview"), true);
    preview.insert(QStringLiteral("temporary_preview_reason"), QStringLiteral("slow_album_download"));
    QVariantMap reply;
    reply.insert(QStringLiteral("best"), preview);
    reply.insert(QStringLiteral("candidates"), QVariantList{preview});
    reply.insert(QStringLiteral("complete"), true);
    ctrl.simulateCoreCallCompletedForTesting(QStringLiteral("m88-preview-req-1"),
                                             QStringLiteral("stream.resolve"), true, reply, QString());
    QVERIFY(ctrl.temporaryPreview());
    QCOMPARE(ctrl.temporaryPreviewReason(), QStringLiteral("slow_album_download"));
    QCOMPARE(mock->lastSource, QUrl(QStringLiteral("http://127.0.0.1:17420/stream/youtube/yt88")));
    QCOMPARE(mock->stopCalls, stopCallsBeforeFallback);
    QVERIFY(ctrl.playing());
    QCOMPARE(ctrl.buildHistoryRecordPayload().value(QStringLiteral("temporary_preview")).toBool(), true);

    // One-shot: waiting longer never issues a second fallback request.
    QTest::qWait(80);
    QCOMPARE(previewRequests.size(), 1);

    // A regular candidate clears the temporary preview state and history flag.
    ctrl.applyResolvedStream(makeCandidate(QStringLiteral("m88-normal"),
                                           QStringLiteral("http://127.0.0.1:17420/stream/local/normal")));
    QVERIFY(!ctrl.temporaryPreview());
    QVERIFY(ctrl.temporaryPreviewReason().isEmpty());
    QCOMPARE(ctrl.buildHistoryRecordPayload().value(QStringLiteral("temporary_preview")).toBool(), false);

    // Audio frames arriving before the stall deadline cancel the fallback watch.
    auto mock2Owner = std::make_unique<MockAudioBackend>();
    AudioController ctrl2(std::move(mock2Owner));
    QList<QVariantMap> secondRequests;
    ctrl2.setTemporaryPreviewRequesterForTesting([&secondRequests](const QVariantMap& params) {
        secondRequests.append(params);
        return QStringLiteral("m88-preview-req-2");
    });
    ctrl2.setStartupStallTimeoutMsForTesting(40);
    ctrl2.playTrackList(QVariantList{makeTrack(QStringLiteral("m88-t2"), QStringLiteral("Two"),
                                               QStringLiteral("M88 Artist"), 180000)},
                        0, false);
    ctrl2.applyResolvedStream(active);
    ctrl2.advanceSimulatedPlaybackMs(500);
    QTest::qWait(100);
    QVERIFY(secondRequests.isEmpty());
    QVERIFY(!ctrl2.temporaryPreview());
}

void TestAudioController::m89TemporaryPreviewAffinityGuardAndSeedingProps()
{
    {
        auto mockOwner = std::make_unique<MockAudioBackend>();
        AudioController ctrl(std::move(mockOwner));
        ctrl.playTrackList(QVariantList{makeTrack(QStringLiteral("m89-local-1"), QStringLiteral("Local One"),
                                                  QStringLiteral("Artist"), 200000)},
                           0, false);
        QVariantMap local = makeCandidate(QStringLiteral("offline:pin-m89"),
                                          QStringLiteral("file:///tmp/m89-track.flac"));
        local.insert(QStringLiteral("tier"), 1);
        local.insert(QStringLiteral("is_local"), true);
        local.insert(QStringLiteral("seeding_active"), true);
        local.insert(QStringLiteral("uploaded_bytes"), QVariant::fromValue<qulonglong>(42300000ULL));
        local.insert(QStringLiteral("provider_kind"), QStringLiteral("torznab"));
        local.insert(QStringLiteral("provider_name"), QStringLiteral("RuTracker"));
        local.insert(QStringLiteral("delivery"), QStringLiteral("swarm"));
        local.insert(QStringLiteral("sample_rate_hz"), 44100);
        local.insert(QStringLiteral("bit_depth"), 16);
        ctrl.applyResolvedStream(local);
        QVERIFY(ctrl.streamIsLocal());
        QVERIFY(ctrl.streamSeedingActive());
        QCOMPARE(ctrl.streamUploadedBytes(), qulonglong(42300000ULL));
        QCOMPARE(ctrl.streamProviderKind(), QStringLiteral("torznab"));
        QCOMPARE(ctrl.streamProviderName(), QStringLiteral("RuTracker"));
        QCOMPARE(ctrl.streamDelivery(), QStringLiteral("swarm"));
    }
    {
        auto mockOwner = std::make_unique<MockAudioBackend>(true, true, true);
        AudioController ctrl(std::move(mockOwner));
        ctrl.playTrackList(QVariantList{
            makeTrack(QStringLiteral("m89-preview-1"), QStringLiteral("Preview One"), QStringLiteral("Artist"), 180000),
            makeTrack(QStringLiteral("m89-preview-2"), QStringLiteral("Next Two"), QStringLiteral("Artist"), 180000)
        }, 0, false);
        QVariantMap preview = makeCandidate(QStringLiteral("yt:m89"),
                                            QStringLiteral("http://127.0.0.1:17420/stream/youtube/m89"));
        preview.insert(QStringLiteral("tier"), 4);
        preview.insert(QStringLiteral("delivery"), QStringLiteral("youtube_music"));
        preview.insert(QStringLiteral("provider_kind"), QStringLiteral("youtube_music"));
        preview.insert(QStringLiteral("provider_name"), QStringLiteral("YouTube Music"));
        preview.insert(QStringLiteral("youtube_album_id"), QStringLiteral("MPREb_preview"));
        preview.insert(QStringLiteral("temporary_preview"), true);
        preview.insert(QStringLiteral("temporary_preview_reason"), QStringLiteral("slow_album_download"));
        ctrl.applyResolvedStream(preview);
        QVERIFY(ctrl.temporaryPreview());
        const QVariantMap req = ctrl.lastPrefetchRequest();
        QVERIFY2(!req.contains(QStringLiteral("source_affinity")),
                 "ephemeral YouTube preview must never leak affinity into next-track prefetch");
    }
}

QTEST_MAIN(TestAudioController)
#include "test_audio_controller.moc"
