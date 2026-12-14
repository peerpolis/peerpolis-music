#include "audio_controller.h"
#include "cast_controller.h"
#include "fake_cast_backend.h"
#include "mpris_controller.h"

#include <QDBusConnection>
#include <QDBusObjectPath>
#include <QRegularExpression>
#include <QSignalSpy>
#include <QtTest/QtTest>

namespace {

QVariantMap makeFullTrack() {
    QVariantMap m;
    m.insert(QStringLiteral("recording_mbid"), QStringLiteral("123e4567-e89b-12d3-a456-426614174000"));
    m.insert(QStringLiteral("title"), QStringLiteral("Digital Love"));
    m.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    m.insert(QStringLiteral("album_title"), QStringLiteral("Discovery"));
    m.insert(QStringLiteral("track_number"), 3);
    m.insert(QStringLiteral("disc_number"), 1);
    m.insert(QStringLiteral("duration_ms"), 301000LL);
    m.insert(QStringLiteral("cover_path"), QStringLiteral("/tmp/peerpolis/discovery-500.jpg"));
    return m;
}

bool isValidDBusObjectPath(const QString& path) {
    static const QRegularExpression re(QStringLiteral("^/(?:[A-Za-z0-9_]+(?:/[A-Za-z0-9_]+)*)?$"));
    return re.match(path).hasMatch();
}

} // namespace

class TestMprisController : public QObject {
    Q_OBJECT

private slots:
    void metadataMappingCompliesWithMprisV22();
    void objectPathSanitizationHandlesEdgeCases();
    void playbackLoopShuffleVolumeAndSeekIntegration();
    void headlessDisconnectedBusNoOpsSafely();
    void TestM66_11MprisRoutesToCastWhenCasting();
};

void TestMprisController::metadataMappingCompliesWithMprisV22() {
    // Empty track produces empty metadata map and NoTrack object path.
    QVERIFY(MprisController::buildMetadata({}, 0).isEmpty());
    QCOMPARE(
        MprisController::trackObjectPathForTrack({}).path(),
        QStringLiteral("/org/mpris/MediaPlayer2/TrackList/NoTrack")
    );

    const QVariantMap track = makeFullTrack();
    const QVariantMap meta = MprisController::buildMetadata(track, 301000LL);

    // mpris:trackid must be a valid QDBusObjectPath.
    QVERIFY(meta.contains(QStringLiteral("mpris:trackid")));
    const QDBusObjectPath trackPath = meta.value(QStringLiteral("mpris:trackid")).value<QDBusObjectPath>();
    QVERIFY2(isValidDBusObjectPath(trackPath.path()), qPrintable(trackPath.path()));
    QCOMPARE(trackPath.path(), QStringLiteral("/org/peerpolis/music/track/123e4567_e89b_12d3_a456_426614174000"));

    // mpris:length must be 64-bit signed microseconds.
    QCOMPARE(meta.value(QStringLiteral("mpris:length")).typeId(), QMetaType::LongLong);
    QCOMPARE(meta.value(QStringLiteral("mpris:length")).toLongLong(), 301000000LL);

    // mpris:artUrl must be a file:// URI for local cache paths.
    QCOMPARE(meta.value(QStringLiteral("mpris:artUrl")).toString(), QStringLiteral("file:///tmp/peerpolis/discovery-500.jpg"));

    // xesam:artist must be QStringList (D-Bus 'as'), not a scalar string.
    QCOMPARE(meta.value(QStringLiteral("xesam:artist")).typeId(), QMetaType::QStringList);
    QCOMPARE(meta.value(QStringLiteral("xesam:artist")).toStringList(), QStringList{QStringLiteral("Daft Punk")});

    QCOMPARE(meta.value(QStringLiteral("xesam:title")).toString(), QStringLiteral("Digital Love"));
    QCOMPARE(meta.value(QStringLiteral("xesam:album")).toString(), QStringLiteral("Discovery"));
    QCOMPARE(meta.value(QStringLiteral("xesam:trackNumber")).toInt(), 3);
    QCOMPARE(meta.value(QStringLiteral("xesam:discNumber")).toInt(), 1);

    // Status & LoopStatus mappings
    QCOMPARE(MprisController::mapPlaybackStatus(QStringLiteral("playing")), QStringLiteral("Playing"));
    QCOMPARE(MprisController::mapPlaybackStatus(QStringLiteral("paused")), QStringLiteral("Paused"));
    QCOMPARE(MprisController::mapPlaybackStatus(QStringLiteral("stopped")), QStringLiteral("Stopped"));

    QCOMPARE(MprisController::mapRepeatToLoopStatus(QStringLiteral("off")), QStringLiteral("None"));
    QCOMPARE(MprisController::mapRepeatToLoopStatus(QStringLiteral("one")), QStringLiteral("Track"));
    QCOMPARE(MprisController::mapRepeatToLoopStatus(QStringLiteral("all")), QStringLiteral("Playlist"));

    QCOMPARE(MprisController::mapLoopStatusToRepeat(QStringLiteral("None")), QStringLiteral("off"));
    QCOMPARE(MprisController::mapLoopStatusToRepeat(QStringLiteral("Track")), QStringLiteral("one"));
    QCOMPARE(MprisController::mapLoopStatusToRepeat(QStringLiteral("Playlist")), QStringLiteral("all"));
}

void TestMprisController::objectPathSanitizationHandlesEdgeCases() {
    QVariantMap unicodeOnly;
    unicodeOnly.insert(QStringLiteral("recording_mbid"), QStringLiteral("///---###🎵"));
    const QDBusObjectPath p1 = MprisController::trackObjectPathForTrack(unicodeOnly);
    QVERIFY2(isValidDBusObjectPath(p1.path()), qPrintable(p1.path()));
    QVERIFY(p1.path().startsWith(QStringLiteral("/org/peerpolis/music/track/t_")));

    QVariantMap alreadyUrl = makeFullTrack();
    alreadyUrl.insert(QStringLiteral("cover_path"), QStringLiteral("file:///cache/art/1.png"));
    const QVariantMap meta = MprisController::buildMetadata(alreadyUrl, 0);
    QCOMPARE(meta.value(QStringLiteral("mpris:artUrl")).toString(), QStringLiteral("file:///cache/art/1.png"));
    // Falls back to track's duration_ms when player duration is 0.
    QCOMPARE(meta.value(QStringLiteral("mpris:length")).toLongLong(), 301000000LL);
}

void TestMprisController::playbackLoopShuffleVolumeAndSeekIntegration() {
    AudioController audio;
    MprisController mpris(&audio, nullptr, false);

    QSignalSpy propsSpy(&mpris, &MprisController::propertiesChangedEmitted);
    QSignalSpy seekSpy(&mpris, &MprisController::seeked);
    QSignalSpy raiseSpy(&mpris, &MprisController::raiseRequested);
    QSignalSpy quitSpy(&mpris, &MprisController::quitRequested);

    QCOMPARE(mpris.playbackStatus(), QStringLiteral("Stopped"));
    QVERIFY(!mpris.canPlay());
    QVERIFY(!mpris.canSeek());

    QVariantList tracks;
    tracks.append(makeFullTrack());
    QVariantMap second = makeFullTrack();
    second.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-second"));
    second.insert(QStringLiteral("title"), QStringLiteral("Harder, Better, Faster, Stronger"));
    tracks.append(second);

    audio.playTrackList(tracks, 0, false);

    QVERIFY(mpris.canPlay());
    QVERIFY(mpris.canPause());
    QVERIFY(mpris.canSeek());
    QVERIFY(mpris.canGoNext());
    QVERIFY(propsSpy.count() >= 1);

    // LoopStatus bidirectional control
    mpris.setLoopStatus(QStringLiteral("Track"));
    QCOMPARE(audio.repeatMode(), QStringLiteral("one"));
    QCOMPARE(mpris.loopStatus(), QStringLiteral("Track"));
    mpris.setLoopStatus(QStringLiteral("Playlist"));
    QCOMPARE(audio.repeatMode(), QStringLiteral("all"));
    QCOMPARE(mpris.loopStatus(), QStringLiteral("Playlist"));
    mpris.setLoopStatus(QStringLiteral("None"));
    QCOMPARE(audio.repeatMode(), QStringLiteral("off"));

    // Shuffle bidirectional control
    mpris.setShuffle(true);
    QVERIFY(audio.shuffle());
    QVERIFY(mpris.shuffle());

    // Volume & mute interaction
    audio.setMuted(true);
    QCOMPARE(mpris.volume(), 0.0);
    mpris.setVolume(0.55);
    QVERIFY(!audio.muted());
    QVERIFY(qFuzzyCompare(audio.volume(), 0.55));
    QVERIFY(qFuzzyCompare(mpris.volume(), 0.55));

    // SetPosition ignores mismatched trackId
    mpris.setPositionUs(QDBusObjectPath(QStringLiteral("/org/peerpolis/music/track/wrong")), 45000000LL);
    QCOMPARE(audio.positionMs(), 0LL);
    QCOMPARE(seekSpy.count(), 0);

    // SetPosition ignores out-of-range values
    const QDBusObjectPath activeId = mpris.currentTrackObjectPath();
    mpris.setPositionUs(activeId, -5000LL);
    mpris.setPositionUs(activeId, 999000000LL);
    QCOMPARE(audio.positionMs(), 0LL);

    // Valid SetPosition seeks and emits Seeked(positionUs)
    mpris.setPositionUs(activeId, 60000000LL);
    QCOMPARE(audio.positionMs(), 60000LL);
    QCOMPARE(mpris.positionUs(), 60000000LL);
    QCOMPARE(seekSpy.count(), 1);
    QCOMPARE(seekSpy.last().at(0).toLongLong(), 60000000LL);

    // Relative Seek(+10s) and Seek(-25s)
    mpris.seekOffsetUs(10000000LL);
    QCOMPARE(audio.positionMs(), 70000LL);
    mpris.seekOffsetUs(-25000000LL);
    QCOMPARE(audio.positionMs(), 45000LL);
    QCOMPARE(seekSpy.count(), 3);
    QCOMPARE(seekSpy.last().at(0).toLongLong(), 45000000LL);

    // Next advances track via MPRIS
    mpris.next();
    QCOMPARE(audio.currentTrack().value(QStringLiteral("recording_mbid")).toString(), QStringLiteral("rec-second"));

    // Raise & Quit root adaptor signals
    mpris.requestRaise();
    mpris.requestQuit();
    QCOMPARE(raiseSpy.count(), 1);
    QCOMPARE(quitSpy.count(), 1);
}

void TestMprisController::headlessDisconnectedBusNoOpsSafely() {
    AudioController audio;
    MprisController mpris(&audio, nullptr, false);

    // Pass an explicitly disconnected QDBusConnection (simulating headless CI with no D-Bus daemon).
    const QDBusConnection disconnected(QStringLiteral("peerpolis-nonexistent-test-bus"));
    QVERIFY(!disconnected.isConnected());
    QVERIFY(!mpris.registerOnBus(disconnected));
    QVERIFY(!mpris.isRegistered());

    // Property updates must not fail or crash when unregistered.
    audio.setVolume(0.4);
    audio.toggleMute();
    mpris.unregisterFromBus();
    QVERIFY(!mpris.isRegistered());
}

void TestMprisController::TestM66_11MprisRoutesToCastWhenCasting() {
    AudioController audio;
    QVariantList tracks;
    tracks.append(makeFullTrack());
    QVariantMap second = makeFullTrack();
    second.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-second-cast"));
    second.insert(QStringLiteral("title"), QStringLiteral("Harder Better"));
    tracks.append(second);
    audio.playTrackList(tracks, 0, false);

    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController cast(nullptr, nullptr);
    cast.setBackendForTest(&backend);
    cast.setPlayerForTest(&player);

    MprisController mpris(&audio, nullptr, false);
    mpris.setCastController(&cast);

    cast.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(cast.casting(), 3000);
    backend.calls.clear();

    QCOMPARE(mpris.playbackStatus(), QStringLiteral("Playing"));
    QCOMPARE(mpris.positionUs(), 87400LL * 1000LL);

    mpris.pause();
    QVERIFY(backend.calls.contains(QStringLiteral("transport:pause")));
    QCOMPARE(mpris.playbackStatus(), QStringLiteral("Paused"));

    mpris.play();
    QVERIFY(backend.calls.contains(QStringLiteral("transport:play")));
    QCOMPARE(mpris.playbackStatus(), QStringLiteral("Playing"));

    mpris.playPause();
    QCOMPARE(backend.calls.count(QStringLiteral("transport:pause")), 2);

    mpris.seekOffsetUs(5000000LL);
    QVERIFY(backend.calls.contains(QStringLiteral("transport:seek")));

    mpris.setPositionUs(mpris.currentTrackObjectPath(), 120000000LL);
    QCOMPARE(backend.lastTransportPosition, qint64(120000));

    mpris.next();
    QTRY_VERIFY_WITH_TIMEOUT(backend.calls.contains(QStringLiteral("prepare")), 3000);
    QVERIFY(!backend.calls.contains(QStringLiteral("stop")));

    mpris.stop();
    QTRY_VERIFY_WITH_TIMEOUT(!cast.casting(), 3000);
    QCOMPARE(backend.lastStopReason, QStringLiteral("user"));
}

QTEST_MAIN(TestMprisController)
#include "test_mpris_controller.moc"
