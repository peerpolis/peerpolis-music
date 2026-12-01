#include "audio_controller.h"

#include <QSignalSpy>
#include <QtTest/QtTest>

namespace {

QVariantMap makeTrack(const QString& id, const QString& title, const QString& artist, qint64 durMs = 200000) {
    QVariantMap m;
    m.insert(QStringLiteral("recording_mbid"), id);
    m.insert(QStringLiteral("title"), title);
    m.insert(QStringLiteral("artist_name"), artist);
    m.insert(QStringLiteral("duration_ms"), durMs);
    return m;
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
    void multiTierSourcesFallbackAndStreamTelemetry();
    void seekRelativeClampsAndEmitsSeeked();
};

void TestAudioController::queueEnqueuePlayNextRemoveReorderAndClear() {
    AudioController ctrl;

    QVariantList album;
    album.append(makeTrack(QStringLiteral("t1"), QStringLiteral("Track 1"), QStringLiteral("Artist A")));
    album.append(makeTrack(QStringLiteral("t2"), QStringLiteral("Track 2"), QStringLiteral("Artist A")));
    album.append(makeTrack(QStringLiteral("t3"), QStringLiteral("Track 3"), QStringLiteral("Artist A")));

    ctrl.playTrackList(album, 0, false);
    QVERIFY(ctrl.hasCurrentTrack());
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Track 1"));
    QCOMPARE(ctrl.upNextCount(), 2);
    QCOMPARE(ctrl.manualQueueCount(), 0);

    // Add to queue (back) and playNext (front).
    ctrl.addToQueue(makeTrack(QStringLiteral("q1"), QStringLiteral("Queued Back"), QStringLiteral("Artist B")));
    ctrl.playNext(makeTrack(QStringLiteral("q2"), QStringLiteral("Play Next"), QStringLiteral("Artist C")));
    ctrl.addToQueue(makeTrack(QStringLiteral("q3"), QStringLiteral("Queued Last"), QStringLiteral("Artist D")));

    QCOMPARE(ctrl.manualQueueCount(), 3);
    QCOMPARE(ctrl.manualQueueModel()->get(0).value(QStringLiteral("title")).toString(), QStringLiteral("Play Next"));
    QCOMPARE(ctrl.manualQueueModel()->get(1).value(QStringLiteral("title")).toString(), QStringLiteral("Queued Back"));
    QCOMPARE(ctrl.manualQueueModel()->get(2).value(QStringLiteral("title")).toString(), QStringLiteral("Queued Last"));

    // Reorder index 2 -> index 0.
    ctrl.moveQueueItem(2, 0);
    QCOMPARE(ctrl.manualQueueModel()->get(0).value(QStringLiteral("title")).toString(), QStringLiteral("Queued Last"));
    QCOMPARE(ctrl.manualQueueModel()->get(1).value(QStringLiteral("title")).toString(), QStringLiteral("Play Next"));

    // Remove index 1 ("Play Next").
    ctrl.removeFromQueue(1);
    QCOMPARE(ctrl.manualQueueCount(), 2);
    QCOMPARE(ctrl.manualQueueModel()->get(1).value(QStringLiteral("title")).toString(), QStringLiteral("Queued Back"));

    // Next consumes front of manual queue before context tracks.
    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Queued Last"));
    QCOMPARE(ctrl.manualQueueCount(), 1);

    ctrl.clearManualQueue();
    QCOMPARE(ctrl.manualQueueCount(), 0);

    // Next now advances context to Track 2.
    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Track 2"));
}

void TestAudioController::repeatModesAndPreviousThreshold() {
    AudioController ctrl;

    QVariantList tracks;
    tracks.append(makeTrack(QStringLiteral("t1"), QStringLiteral("First"), QStringLiteral("Band")));
    tracks.append(makeTrack(QStringLiteral("t2"), QStringLiteral("Second"), QStringLiteral("Band")));

    ctrl.playTrackList(tracks, 0, false);
    QCOMPARE(ctrl.repeatMode(), QStringLiteral("off"));

    ctrl.cycleRepeatMode();
    QCOMPARE(ctrl.repeatMode(), QStringLiteral("all"));

    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Second"));

    // Wrap around with repeat="all".
    ctrl.next();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("First"));

    // Previous when > 3s restarts current track at 0ms instead of stepping back.
    ctrl.setSimulatedPositionMs(12500);
    ctrl.previous();
    QCOMPARE(ctrl.positionMs(), 0LL);
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("First"));

    // Previous when <= 3s steps back through history to "Second".
    ctrl.previous();
    QCOMPARE(ctrl.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Second"));

    // Cycle to repeat="one" then back to "off".
    ctrl.cycleRepeatMode();
    QCOMPARE(ctrl.repeatMode(), QStringLiteral("one"));
    ctrl.cycleRepeatMode();
    QCOMPARE(ctrl.repeatMode(), QStringLiteral("off"));
}

void TestAudioController::shufflePreservesActiveTrackAndCoversAll() {
    AudioController ctrl;

    QVariantList tracks;
    for (int i = 0; i < 6; ++i) {
        tracks.append(makeTrack(QStringLiteral("t%1").arg(i), QStringLiteral("Song %1").arg(i), QStringLiteral("Artist")));
    }

    ctrl.playTrackList(tracks, 3, true);
    QVERIFY(ctrl.shuffle());
    // Active track must be the anchor track (Song 3) even when shuffled.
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
    AudioController ctrl;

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
    AudioController ctrl;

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

    // Click-to-seek updates position and activeLyricIndex immediately.
    ctrl.seekToLyric(1);
    QCOMPARE(ctrl.positionMs(), 6500LL);
    QCOMPARE(ctrl.activeLyricIndex(), 1);
    QVERIFY(idxSpy.count() >= 4);

    // Out-of-bounds seekToLyric is ignored safely.
    ctrl.seekToLyric(99);
    ctrl.seekToLyric(-1);
    QCOMPARE(ctrl.positionMs(), 6500LL);

    ctrl.clearLyrics();
    QVERIFY(!ctrl.hasLyrics());
    QCOMPARE(ctrl.activeLyricIndex(), -1);
}

void TestAudioController::multiTierSourcesFallbackAndStreamTelemetry() {
    AudioController ctrl;
    const QVariantMap tr = makeTrack(QStringLiteral("rec-dl"), QStringLiteral("Digital Love"), QStringLiteral("Daft Punk"), 301000);
    ctrl.playTrack(tr);

    // 1. Ask First mode emits externalFallbackRequested when Tiers 1-3 miss and external addons exist.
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

    // 2. Applying a resolved Tier 4 candidate populates telemetry & activeCandidateId.
    QVariantMap cand;
    cand.insert(QStringLiteral("candidate_id"), QStringLiteral("ext:addon-1:abc123:2"));
    cand.insert(QStringLiteral("tier"), 4);
    cand.insert(QStringLiteral("source_label"), QStringLiteral("External Addon"));
    cand.insert(QStringLiteral("provider_name"), QStringLiteral("Local Music Addon"));
    cand.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));
    cand.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    cand.insert(QStringLiteral("bitrate_kbps"), 980);
    cand.insert(QStringLiteral("seeders"), 44);
    cand.insert(QStringLiteral("leechers"), 6);
    cand.insert(QStringLiteral("active_peers"), 50);
    cand.insert(QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/external/abc123/2"));

    ctrl.applyResolvedStream(cand);
    QCOMPARE(ctrl.streamTier(), 4);
    QCOMPARE(ctrl.streamCodec(), QStringLiteral("FLAC"));
    QCOMPARE(ctrl.streamBitrateKbps(), 980);
    QCOMPARE(ctrl.streamSeeders(), 44);
    QCOMPARE(ctrl.streamLeechers(), 6);
    QCOMPARE(ctrl.streamActivePeers(), 50);
    QCOMPARE(ctrl.streamVisibility(), QStringLiteral("PUBLIC_OPEN"));
    QCOMPARE(ctrl.streamProviderName(), QStringLiteral("Local Music Addon"));
    QCOMPARE(ctrl.activeCandidateId(), QStringLiteral("ext:addon-1:abc123:2"));
}

void TestAudioController::seekRelativeClampsAndEmitsSeeked() {
    AudioController ctrl;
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

QTEST_MAIN(TestAudioController)
#include "test_audio_controller.moc"
