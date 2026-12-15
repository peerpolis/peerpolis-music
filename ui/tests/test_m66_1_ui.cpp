// UI Milestone 66.1 offscreen tests: the picker lists both transports and a
// Chromecast selection runs the same prepare -> pause -> start order as M66.
#include "audio_controller.h"
#include "cast_backend.h"
#include "cast_controller.h"
#include "fake_cast_backend.h"
#include "stub_core_bridge.h"
#include "test_audio_backend.h"

#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

class Harness {
public:
    Harness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }

    void expose(QObject* bridge, QObject* audio, QObject* cast) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), audio);
        engine.rootContext()->setContextProperty(QStringLiteral("castController"), cast);
    }

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

struct PopupFixture {
    QQuickWindow* window = nullptr;
    QObject* popup = nullptr;
};

PopupFixture createPickerWindow(Harness& harness) {
    QQmlComponent component(&harness.engine);
    component.setData(QStringLiteral(
                          "import QtQuick\nimport QtQuick.Controls\nimport PeerPolis.Music\n"
                          "Window { id: w; width: 1180; height: 760; visible: true\n"
                          "    property alias popupItem: inner\n"
                          "    CastPicker { id: inner }\n"
                          "}\n").toUtf8(),
                      QUrl(QStringLiteral("qrc:/m66_1_popup_host.qml")));
    if (component.status() != QQmlComponent::Ready) {
        qWarning() << component.errorString();
        return {};
    }
    QObject* root = component.create(harness.engine.rootContext());
    auto* window = qobject_cast<QQuickWindow*>(root);
    if (window == nullptr) {
        return {};
    }
    QTest::qWaitForWindowExposed(window);
    QObject* popup = window->property("popupItem").value<QObject*>();
    if (popup != nullptr) {
        QMetaObject::invokeMethod(popup, "open");
    }
    return {window, popup};
}

QQuickItem* findVisualItem(QQuickItem* root, const QString& objectName) {
    if (root == nullptr) {
        return nullptr;
    }
    if (root->objectName() == objectName) {
        return root;
    }
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findVisualItem(child, objectName)) {
            return hit;
        }
    }
    return nullptr;
}

QQuickItem* findItem(QObject* root, const QString& objectName) {
    if (root == nullptr) {
        return nullptr;
    }
    if (auto* item = qobject_cast<QQuickItem*>(root)) {
        return findVisualItem(item, objectName);
    }
    if (auto* content = root->property("contentItem").value<QQuickItem*>()) {
        return findVisualItem(content, objectName);
    }
    return nullptr;
}

void collectLabelTexts(QQuickItem* root, QStringList& out) {
    if (root == nullptr) {
        return;
    }
    const QVariant text = root->property("text");
    if (text.isValid() && !text.toString().isEmpty()) {
        out.append(text.toString());
    }
    for (QQuickItem* child : root->childItems()) {
        collectLabelTexts(child, out);
    }
}

QVariantMap dlnaDevice() {
    return QVariantMap{
        {QStringLiteral("kind"), QStringLiteral("dlna")},
        {QStringLiteral("kind_label"), QStringLiteral("DLNA")},
        {QStringLiteral("udn"), QStringLiteral("uuid:dlna")},
        {QStringLiteral("name"), QStringLiteral("Bravia")},
        {QStringLiteral("model"), QStringLiteral("Sony")},
        {QStringLiteral("ip"), QStringLiteral("192.168.1.42")},
    };
}

QVariantMap chromecastDevice() {
    return QVariantMap{
        {QStringLiteral("kind"), QStringLiteral("chromecast")},
        {QStringLiteral("kind_label"), QStringLiteral("Chromecast")},
        {QStringLiteral("udn"), QStringLiteral("abcdef0123456789abcdef0123456789")},
        {QStringLiteral("name"), QStringLiteral("Living Room TV")},
        {QStringLiteral("model"), QStringLiteral("Chromecast")},
        {QStringLiteral("ip"), QStringLiteral("192.168.1.60")},
    };
}

} // namespace

class TestM66_1Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void pickerListsBothKinds();
    void selectingChromecastPreservesOrder();
    void maybePlayingDoesNotResumeLocal();
    void nonLibraryTrackCarriesStreamUrl();
    void connectFirstThenPlayStarts();
    void idleConnectedStatusKeepsOwnership();
    void queueContinuesOnTrackEnd();
    void nextStaysRemote();
    void repeatOneReplaysCurrent();
    void qmlSelectionUsesChromecastUdn();
    void TestM66_10StaleDeviceRemainsSelectable();
    void TestM66_10_1PausedRestoredTrackAutoResolvesAndCasts();
    void TestM66_11RealAudioCastPlayerForwardsStreamReady();
    void TestM66_11NextAndPreviousKeepChromecastSessionAlive();
    void TestM66_11StaleStatusAndPickerCloseNeverForgetActiveCast();
    void TestM66_11LostNeverTriggersSimultaneousLocalPlayback();
    void TestM66_11ChromecastPausedStateReflectedInPickerAndChip();
    void TestM66_11AllControlSurfacesRouteToCast();
    void TestM66_12PrepareForwardsRichMetadataCoverAndCodec();
    void TestM66_13BufferingAndIdleTogglePlayPauseAndTransportResync();
    void TestM66_13SeekSliderEnabledDuringCastAutoAdvance();
    void TestM66_13CastNoticeAlwaysLogsToPeerPolisCastCategory();
    void TestM66_13SwitchingDevicesStopsPreviousAndStartsNew();
};

void TestM66_1Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM66_1Ui::pickerListsBothKinds() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio, &controller);
    PopupFixture fixture = createPickerWindow(harness);
    QVERIFY(fixture.popup != nullptr);
    QTRY_VERIFY(fixture.popup->property("opened").toBool());

    backend.setDevices(QVariantList{dlnaDevice(), chromecastDevice()});
    controller.refresh();
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("list"));

    QQuickItem* first = findItem(fixture.popup, QStringLiteral("castPickerDevice_0"));
    QQuickItem* second = findItem(fixture.popup, QStringLiteral("castPickerDevice_1"));
    QVERIFY(first != nullptr);
    QVERIFY(second != nullptr);

    QStringList firstTexts;
    QStringList secondTexts;
    collectLabelTexts(first, firstTexts);
    collectLabelTexts(second, secondTexts);
    QVERIFY2(firstTexts.join(QStringLiteral("|")).contains(QStringLiteral("DLNA")),
             qPrintable(firstTexts.join(QStringLiteral("|"))));
    QVERIFY2(secondTexts.join(QStringLiteral("|")).contains(QStringLiteral("Chromecast")),
             qPrintable(secondTexts.join(QStringLiteral("|"))));
    QVERIFY(harness.warnings.isEmpty());
}

void TestM66_1Ui::selectingChromecastPreservesOrder() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    backend.setDevices(QVariantList{dlnaDevice(), chromecastDevice()});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);

    QCOMPARE(backend.lastTrack.value(QStringLiteral("device_udn")).toString(),
             QStringLiteral("abcdef0123456789abcdef0123456789"));
    QCOMPARE(backend.calls, (QStringList{QStringLiteral("prepare"), QStringLiteral("start")}));
    const int pauseAt = static_cast<int>(player.calls.indexOf(QStringLiteral("pause")));
    QVERIFY2(pauseAt >= 0, "local playback was not paused");
    QVERIFY2(!player.calls.contains(QStringLiteral("play")), "local playback restarted");
    QVERIFY(player.castActive);
}

void TestM66_1Ui::maybePlayingDoesNotResumeLocal() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    backend.setDevices(QVariantList{chromecastDevice()});
    backend.setStartFail(true);
    backend.setStartFallback(87'400);
    backend.setFailCode(QStringLiteral("renderer_maybe_playing"),
                        QStringLiteral("The TV may still be playing. Stop it on the device."));

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(!controller.busy(), 3000);

    QVERIFY(!controller.casting());
    QVERIFY(!player.castActive);
    QVERIFY2(!player.calls.contains(QStringLiteral("play")),
             "local playback resumed while the TV may still be playing");
    QVERIFY2(!player.calls.contains(QStringLiteral("seek:87400")),
             "local playhead moved after an unconfirmed remote stop");
    QVERIFY(controller.notice().contains(QStringLiteral("may still be playing")));
}

void TestM66_1Ui::connectFirstThenPlayStarts() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});
    player.hasTrack = false;

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QVERIFY(player.castActive);
    QCOMPARE(backend.calls.count(QStringLiteral("connect")), 1);
    QVERIFY(controller.notice().contains(QStringLiteral("Connected to")));

    // The first track the user plays is handed to the already connected device.
    player.hasTrack = true;
    QVariantMap track{{QStringLiteral("title"), QStringLiteral("Song B")},
                      {QStringLiteral("artist_name"), QStringLiteral("Artist A")},
                      {QStringLiteral("album_title"), QStringLiteral("Test Album")},
                      {QStringLiteral("duration_ms"), 180000}};
    player.emitStreamReady(track, QStringLiteral("http://127.0.0.1:17420/stream/youtube/token"),
                           QStringLiteral("audio/ogg"), 180000);
    QTRY_VERIFY_WITH_TIMEOUT(backend.calls.contains(QStringLiteral("start")), 4000);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("stream_url")).toString(),
             QStringLiteral("http://127.0.0.1:17420/stream/youtube/token"));
    QVERIFY2(!player.calls.contains(QStringLiteral("play")),
             "local playback started while connecting");
}

void TestM66_1Ui::idleConnectedStatusKeepsOwnership() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    player.calls.clear();

    // The receiver being idle but connected must not release local ownership.
    backend.emitStatus(QVariantMap{
        {QStringLiteral("capability"), QVariantMap{{QStringLiteral("supported"), true}}},
        {QStringLiteral("session"),
         QVariantMap{{QStringLiteral("state"), QStringLiteral("idle")},
                     {QStringLiteral("device_name"), QStringLiteral("Living Room TV")},
                     {QStringLiteral("device_udn"),
                      QStringLiteral("abcdef0123456789abcdef0123456789")}}}});
    QVERIFY(controller.casting());
    QVERIFY(player.castActive);
    QVERIFY2(!player.calls.contains(QStringLiteral("castActive:0")),
             "idle connected status released local ownership");

    // Without a device there is no session: release.
    backend.emitStatus(QVariantMap{
        {QStringLiteral("capability"), QVariantMap{{QStringLiteral("supported"), true}}},
        {QStringLiteral("session"), QVariantMap{{QStringLiteral("state"), QStringLiteral("idle")}}}});
    QVERIFY(!controller.casting());
    QVERIFY(!player.castActive);
}

void TestM66_1Ui::queueContinuesOnTrackEnd() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    const int startsBefore = backend.calls.count(QStringLiteral("start"));

    backend.emitCastState(QVariantMap{{QStringLiteral("state"), QStringLiteral("ended")},
                                      {QStringLiteral("ended_reason"), QStringLiteral("track_end")}});
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), startsBefore + 1, 4000);
    QVERIFY(controller.casting());
    QVERIFY2(!player.calls.contains(QStringLiteral("play")),
             "local playback resumed during the queue transition");
    QCOMPARE(backend.lastTrack.value(QStringLiteral("stream_url")).toString(),
             QStringLiteral("http://127.0.0.1:17420/stream/youtube/token"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("content_type")).toString(),
             QStringLiteral("audio/ogg"));
}

void TestM66_1Ui::nextStaysRemote() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    const int startsBefore = backend.calls.count(QStringLiteral("start"));

    controller.next();
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), startsBefore + 1, 4000);
    // UI M66.11: next() replaces media in-session without tearing down the receiver via stop("queue").
    QVERIFY2(!backend.calls.contains(QStringLiteral("stop")),
             "next() must not call cast.stop(\"queue\") while casting");
    QVERIFY(player.calls.contains(QStringLiteral("advanceNextForCast")));
    QVERIFY2(!player.calls.contains(QStringLiteral("play")),
             "next started local playback while casting");
    QVERIFY(!player.calls.contains(QStringLiteral("next")));
}

void TestM66_1Ui::repeatOneReplaysCurrent() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});
    player.repeatOneFlag = true;

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    const int startsBefore = backend.calls.count(QStringLiteral("start"));

    backend.emitCastState(QVariantMap{{QStringLiteral("state"), QStringLiteral("ended")},
                                      {QStringLiteral("ended_reason"), QStringLiteral("track_end")}});
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), startsBefore + 1, 4000);
    QVERIFY(!player.calls.contains(QStringLiteral("advanceNextForCast")));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("title")).toString(), QStringLiteral("Song A"));
}

void TestM66_1Ui::nonLibraryTrackCarriesStreamUrl() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("stream_url")).toString(),
             player.streamUrl);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("content_type")).toString(),
             player.streamContentType);
}

void TestM66_1Ui::qmlSelectionUsesChromecastUdn() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio, &controller);
    PopupFixture fixture = createPickerWindow(harness);
    QVERIFY(fixture.popup != nullptr);
    QTRY_VERIFY(fixture.popup->property("opened").toBool());

    backend.setDevices(QVariantList{chromecastDevice()});
    controller.refresh();
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("list"));

    QVariantMap device = chromecastDevice();
    QVERIFY(QMetaObject::invokeMethod(fixture.popup, "selectDevice",
                                      Q_ARG(QVariant, QVariant(device))));
    QTRY_VERIFY_WITH_TIMEOUT(backend.calls.contains(QStringLiteral("start")), 3000);
    QCOMPARE(backend.lastDeviceUdn, QStringLiteral("abcdef0123456789abcdef0123456789"));
}

void TestM66_1Ui::TestM66_10StaleDeviceRemainsSelectable() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio, &controller);
    PopupFixture fixture = createPickerWindow(harness);
    QVERIFY(fixture.popup != nullptr);
    QTRY_VERIFY(fixture.popup->property("opened").toBool());

    QVariantMap staleDevice = chromecastDevice();
    staleDevice.insert(QStringLiteral("name"), QStringLiteral("Cinema"));
    staleDevice.insert(QStringLiteral("stale"), true);
    backend.setDevices(QVariantList{staleDevice});
    controller.refresh();
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("list"));

    QQuickItem* row = findItem(fixture.popup, QStringLiteral("castPickerDevice_0"));
    QVERIFY(row != nullptr);
    QVERIFY2(row->isEnabled(), "recently-seen (stale) cast device row must remain clickable");

    QStringList texts;
    collectLabelTexts(row, texts);
    QVERIFY2(texts.join(QStringLiteral("|")).contains(QStringLiteral("Recently seen")),
             qPrintable(texts.join(QStringLiteral("|"))));

    QVERIFY(QMetaObject::invokeMethod(row, "click"));
    QTRY_VERIFY_WITH_TIMEOUT(backend.calls.contains(QStringLiteral("start")), 3000);
    QCOMPARE(backend.lastDeviceUdn, QStringLiteral("abcdef0123456789abcdef0123456789"));
    QVERIFY(harness.warnings.isEmpty());
}

void TestM66_1Ui::TestM66_10_1PausedRestoredTrackAutoResolvesAndCasts() {
    // Real AudioController + production AudioCastPlayer + CastController (NO FakeCastPlayer!).
    auto mockBackend = std::make_unique<MockAudioBackend>();
    MockAudioBackend* rawBackend = mockBackend.get();
    AudioController audio(std::move(mockBackend));

    // Load a paused/restored track that has no open stream URL yet.
    const QVariantMap restoredTrack{
        {QStringLiteral("title"), QStringLiteral("Restored Song")},
        {QStringLiteral("artist_name"), QStringLiteral("Artist R")},
        {QStringLiteral("album_title"), QStringLiteral("Album R")},
        {QStringLiteral("recording_mbid"), QStringLiteral("mbid-restored-1")},
        {QStringLiteral("track_key"), QStringLiteral("mbid:mbid-restored-1")},
        {QStringLiteral("duration_ms"), 215000},
    };
    audio.playTrack(restoredTrack);
    audio.stop(); // Simulate restored/stopped track with no active stream URL and resolving == false.
    QVERIFY(audio.hasCurrentTrack());
    QVERIFY(audio.currentStreamUrl().isEmpty());
    QVERIFY(!audio.resolving());

    FakeCastBackend backend;
    backend.setDevices(QVariantList{chromecastDevice()});
    CastController controller(nullptr, &audio);
    controller.setBackendForTest(&backend);
    // Do NOT call setPlayerForTest: this exercises production AudioCastPlayer!

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));

    // (a) Connect-first fired AND resolveCurrentTrackForCast() started resolving silently.
    QCOMPARE(backend.calls.count(QStringLiteral("connect")), 1);
    QCOMPARE(backend.lastConnectUdn, QStringLiteral("abcdef0123456789abcdef0123456789"));
    QVERIFY(audio.resolving());

    // Simulate stream.resolve completing with a daemon library file:// candidate carrying content_id.
    const QString wantContentId = QStringLiteral("sha256:") + QString(64, QLatin1Char('d'));
    const QString wantPiecesRoot = QString(64, QLatin1Char('e'));
    const QVariantMap candidate{
        {QStringLiteral("candidate_id"), QStringLiteral("daemonlib:pin-42")},
        {QStringLiteral("tier"), 1},
        {QStringLiteral("source_label"), QStringLiteral("Local Library")},
        {QStringLiteral("visibility"), QStringLiteral("ISOLATED")},
        {QStringLiteral("content_id"), wantContentId},
        {QStringLiteral("pieces_root"), wantPiecesRoot},
        {QStringLiteral("stream_url"), QStringLiteral("file:///tmp/peerpolis/library/restored.flac")},
        {QStringLiteral("mime_type"), QStringLiteral("audio/flac")},
    };
    audio.applyResolvedStream(candidate);

    // (b)-(e) AudioCastPlayer forwarded castStreamReady, local play() was NEVER called,
    // prepare received full track/candidate identity, and cast.start succeeded.
    QTRY_VERIFY_WITH_TIMEOUT(backend.calls.contains(QStringLiteral("start")), 3000);
    QVERIFY(controller.casting());
    QCOMPARE(rawBackend->playCalls, 0);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("content_id")).toString(), wantContentId);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("pieces_root")).toString(), wantPiecesRoot);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("candidate_id")).toString(),
             QStringLiteral("daemonlib:pin-42"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("stream_url")).toString(),
             QStringLiteral("file:///tmp/peerpolis/library/restored.flac"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("content_type")).toString(),
             QStringLiteral("audio/flac"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("recording_mbid")).toString(),
             QStringLiteral("mbid-restored-1"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("track_key")).toString(),
             QStringLiteral("mbid:mbid-restored-1"));
}

void TestM66_1Ui::TestM66_11RealAudioCastPlayerForwardsStreamReady() {
    // Real AudioController + production AudioCastPlayer + CastController (NO FakeCastPlayer!).
    auto mockBackend = std::make_unique<MockAudioBackend>();
    MockAudioBackend* rawBackend = mockBackend.get();
    AudioController audio(std::move(mockBackend));

    FakeCastBackend backend;
    backend.setDevices(QVariantList{chromecastDevice()});
    CastController controller(nullptr, &audio);
    controller.setBackendForTest(&backend);

    // 1. Connect-first while no track is loaded (connected-idle).
    QVERIFY(!audio.hasCurrentTrack());
    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QVERIFY(audio.castActive());
    QCOMPARE(rawBackend->playCalls, 0);

    // Click a track in the library while connected-idle -> MUST NOT drop the click,
    // MUST resolve silently, emit castStreamReady, and NEVER call MockAudioBackend::play().
    const QVariantMap trackA{
        {QStringLiteral("title"), QStringLiteral("Track A")},
        {QStringLiteral("artist_name"), QStringLiteral("Artist A")},
        {QStringLiteral("album_title"), QStringLiteral("Album A")},
        {QStringLiteral("recording_mbid"), QStringLiteral("mbid-track-a")},
        {QStringLiteral("duration_ms"), 200000},
    };
    audio.playTrack(trackA);
    QVERIFY(audio.resolving());
    audio.applyResolvedStream(QVariantMap{
        {QStringLiteral("candidate_id"), QStringLiteral("cand-a")},
        {QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/a")},
        {QStringLiteral("mime_type"), QStringLiteral("audio/flac")},
    });
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), 1, 3000);
    QCOMPARE(rawBackend->playCalls, 0);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("title")).toString(), QStringLiteral("Track A"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("stream_url")).toString(),
             QStringLiteral("http://127.0.0.1:17420/stream/a"));

    // 2. While ACTIVELY playing on TV, click an album/track list -> MUST replace in-session
    // with ZERO local playCalls and ZERO stop calls.
    const QVariantMap trackB{
        {QStringLiteral("title"), QStringLiteral("Track B")},
        {QStringLiteral("artist_name"), QStringLiteral("Artist B")},
        {QStringLiteral("album_title"), QStringLiteral("Album B")},
        {QStringLiteral("recording_mbid"), QStringLiteral("mbid-track-b")},
        {QStringLiteral("duration_ms"), 210000},
    };
    const QVariantMap trackC{
        {QStringLiteral("title"), QStringLiteral("Track C")},
        {QStringLiteral("artist_name"), QStringLiteral("Artist B")},
        {QStringLiteral("album_title"), QStringLiteral("Album B")},
        {QStringLiteral("recording_mbid"), QStringLiteral("mbid-track-c")},
        {QStringLiteral("duration_ms"), 190000},
    };
    audio.playTrackList(QVariantList{trackB, trackC}, 0, false);
    QVERIFY(audio.resolving());
    audio.applyResolvedStream(QVariantMap{
        {QStringLiteral("candidate_id"), QStringLiteral("cand-b")},
        {QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/b")},
        {QStringLiteral("mime_type"), QStringLiteral("audio/ogg")},
    });
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), 2, 3000);
    QCOMPARE(rawBackend->playCalls, 0);
    QVERIFY(!backend.calls.contains(QStringLiteral("stop")));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("title")).toString(), QStringLiteral("Track B"));

    // 3. Even a late async applyResolvedStream (with m_castQueueAdvance == false) while
    // m_castActive == true MUST NEVER call m_backend->play().
    audio.setCastQueueAdvance(false);
    audio.applyResolvedStream(QVariantMap{
        {QStringLiteral("candidate_id"), QStringLiteral("cand-late")},
        {QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/late")},
        {QStringLiteral("mime_type"), QStringLiteral("audio/mpeg")},
    });
    QCOMPARE(rawBackend->playCalls, 0);
}

void TestM66_1Ui::TestM66_11NextAndPreviousKeepChromecastSessionAlive() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    const int startsAfterFirst = backend.calls.count(QStringLiteral("start"));

    // Press Next: must NOT call backend->stop(...) and must prepare + start on same UDN.
    controller.next();
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), startsAfterFirst + 1, 3000);
    QVERIFY2(!backend.calls.contains(QStringLiteral("stop")),
             "next() tore down Chromecast via stop()");
    QCOMPARE(backend.lastDeviceUdn, QStringLiteral("abcdef0123456789abcdef0123456789"));
    QVERIFY(controller.casting());
    QVERIFY(player.castActive);

    // Press Previous (at position <= 3 s): must NOT call backend->stop(...) and must prepare + start.
    backend.emitCastState(QVariantMap{{QStringLiteral("state"), QStringLiteral("active")},
                                      {QStringLiteral("position_ms"), qint64(1000)},
                                      {QStringLiteral("transport"), QStringLiteral("PLAYING")}});
    controller.previous();
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), startsAfterFirst + 2, 3000);
    QVERIFY2(!backend.calls.contains(QStringLiteral("stop")),
             "previous() tore down Chromecast via stop()");
    QCOMPARE(backend.lastDeviceUdn, QStringLiteral("abcdef0123456789abcdef0123456789"));
    QVERIFY(controller.casting());
    QVERIFY(player.castActive);
    QVERIFY(!player.calls.contains(QStringLiteral("play")));
}

void TestM66_1Ui::TestM66_11StaleStatusAndPickerCloseNeverForgetActiveCast() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});
    backend.setDeferStatus(true);

    // Issue a refresh() before starting; its cast.status reply is delayed.
    controller.refresh();
    // Start casting: enters Pausing (250 ms timer before confirmPausedAndStart()).
    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QCOMPARE(controller.state(), QStringLiteral("pausing"));

    // Calling refresh() mid-Pausing MUST NOT clobber Phase::Pausing or abort confirmPausedAndStart()!
    controller.refresh();
    QCOMPARE(controller.state(), QStringLiteral("pausing"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QCOMPARE(backend.calls.count(QStringLiteral("start")), 1);
    QVERIFY(player.castActive);

    // Now the stale idle cast.status replies arrive after onStarted():
    // generation tagging must drop them so m_casting and setCastActive(true) stay intact!
    const QVariantMap staleIdleStatus{
        {QStringLiteral("capability"), QVariantMap{{QStringLiteral("supported"), true}}},
        {QStringLiteral("session"), QVariantMap{{QStringLiteral("state"), QStringLiteral("idle")},
                                                {QStringLiteral("connected"), false}}},
    };
    player.calls.clear();
    backend.emitStatus(staleIdleStatus);
    backend.emitStatus(staleIdleStatus);

    QVERIFY2(controller.casting(), "stale cast.status cleared active cast");
    QVERIFY2(player.castActive, "stale cast.status unlocked local playback");
    QVERIFY(!player.calls.contains(QStringLiteral("castActive:0")));

    // Verify adopting a connected-idle status populates m_selectedUdn so next() works.
    CastController adopted(nullptr, nullptr);
    FakeCastBackend adoptedBackend;
    FakeCastPlayer adoptedPlayer;
    adopted.setBackendForTest(&adoptedBackend);
    adopted.setPlayerForTest(&adoptedPlayer);
    adoptedBackend.emitStatus(QVariantMap{
        {QStringLiteral("capability"), QVariantMap{{QStringLiteral("supported"), true}}},
        {QStringLiteral("session"),
         QVariantMap{{QStringLiteral("state"), QStringLiteral("idle")},
                     {QStringLiteral("connected"), true},
                     {QStringLiteral("device_name"), QStringLiteral("Cinema")},
                     {QStringLiteral("device_udn"),
                      QStringLiteral("abcdef0123456789abcdef0123456789")}}}});
    QVERIFY(adopted.casting());
    QVERIFY(adoptedPlayer.castActive);
    adopted.next();
    QTRY_VERIFY_WITH_TIMEOUT(adoptedBackend.calls.contains(QStringLiteral("start")), 3000);
    QCOMPARE(adoptedBackend.lastDeviceUdn, QStringLiteral("abcdef0123456789abcdef0123456789"));
}

void TestM66_1Ui::TestM66_11LostNeverTriggersSimultaneousLocalPlayback() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    player.calls.clear();

    backend.emitCastState(QVariantMap{
        {QStringLiteral("state"), QStringLiteral("lost")},
        {QStringLiteral("device_name"), QStringLiteral("Cinema")},
        {QStringLiteral("position_ms"), qint64(42000)},
        {QStringLiteral("fallback_position_ms"), qint64(43500)},
        {QStringLiteral("error_code"), QStringLiteral("renderer_lost")},
    });

    QVERIFY(!controller.casting());
    QVERIFY(!player.castActive);
    QVERIFY(player.calls.contains(QStringLiteral("seek:43500")));
    QCOMPARE(player.calls.count(QStringLiteral("play")), 0);
    QVERIFY2(controller.notice().contains(QStringLiteral("Lost connection to Cinema")),
             qPrintable(controller.notice()));
    QVERIFY2(controller.notice().contains(QStringLiteral("paused")),
             qPrintable(controller.notice()));
}

void TestM66_1Ui::TestM66_11ChromecastPausedStateReflectedInPickerAndChip() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);

    // Emit canonical Chromecast "PAUSED" state.
    backend.emitCastState(QVariantMap{
        {QStringLiteral("state"), QStringLiteral("paused")},
        {QStringLiteral("device_name"), QStringLiteral("Living Room TV")},
        {QStringLiteral("position_ms"), qint64(30000)},
        {QStringLiteral("duration_ms"), qint64(240000)},
        {QStringLiteral("transport"), QStringLiteral("PAUSED")},
    });
    QCOMPARE(controller.transport(), QStringLiteral("PAUSED"));

    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio, &controller);

    // 1. CastPicker: Resume visible, Pause hidden.
    PopupFixture fixture = createPickerWindow(harness);
    QVERIFY(fixture.popup != nullptr);
    QTRY_VERIFY(fixture.popup->property("opened").toBool());
    QQuickItem* pauseBtn = findItem(fixture.popup, QStringLiteral("castPickerPauseButton"));
    QQuickItem* resumeBtn = findItem(fixture.popup, QStringLiteral("castPickerResumeButton"));
    QVERIFY(pauseBtn != nullptr);
    QVERIFY(resumeBtn != nullptr);
    QTRY_VERIFY(!pauseBtn->isVisible());
    QTRY_VERIFY(resumeBtn->isVisible());

    // 2. CastStatusChip: displays "Paused on Living Room TV".
    QQmlComponent chipComp(&harness.engine);
    chipComp.setData(QStringLiteral(
                         "import QtQuick\nimport PeerPolis.Music\n"
                         "Window { width: 400; height: 80; visible: true\n"
                         "    property alias chipItem: chip\n"
                         "    CastStatusChip { id: chip }\n"
                         "}\n")
                         .toUtf8(),
                     QUrl(QStringLiteral("qrc:/m66_11_chip_host.qml")));
    QCOMPARE(chipComp.status(), QQmlComponent::Ready);
    std::unique_ptr<QObject> chipRoot(chipComp.create(harness.engine.rootContext()));
    auto* chipWin = qobject_cast<QQuickWindow*>(chipRoot.get());
    QVERIFY(chipWin != nullptr);
    QVERIFY(QTest::qWaitForWindowExposed(chipWin));
    auto* chipItem = chipWin->property("chipItem").value<QQuickItem*>();
    QVERIFY(chipItem != nullptr);
    QCOMPARE(chipItem->property("stateText").toString(), QStringLiteral("Paused on Living Room TV"));
    QVERIFY(harness.warnings.isEmpty());
}

void TestM66_1Ui::TestM66_11AllControlSurfacesRouteToCast() {
    auto mockBackend = std::make_unique<MockAudioBackend>();
    MockAudioBackend* rawBackend = mockBackend.get();
    AudioController audio(std::move(mockBackend));

    const QVariantMap t1{
        {QStringLiteral("title"), QStringLiteral("Track One")},
        {QStringLiteral("artist_name"), QStringLiteral("Artist One")},
        {QStringLiteral("album_title"), QStringLiteral("Album One")},
        {QStringLiteral("recording_mbid"), QStringLiteral("mbid-ctrl-1")},
        {QStringLiteral("duration_ms"), 240000},
    };
    const QVariantMap t2{
        {QStringLiteral("title"), QStringLiteral("Track Two")},
        {QStringLiteral("artist_name"), QStringLiteral("Artist One")},
        {QStringLiteral("album_title"), QStringLiteral("Album One")},
        {QStringLiteral("recording_mbid"), QStringLiteral("mbid-ctrl-2")},
        {QStringLiteral("duration_ms"), 210000},
    };
    audio.playTrackList(QVariantList{t1, t2}, 0, false);
    audio.applyResolvedStream(QVariantMap{
        {QStringLiteral("candidate_id"), QStringLiteral("cand-1")},
        {QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/1")},
        {QStringLiteral("mime_type"), QStringLiteral("audio/flac")},
    });
    const int localPlaysBeforeCast = rawBackend->playCalls;

    FakeCastBackend backend;
    backend.setDevices(QVariantList{chromecastDevice()});
    CastController controller(nullptr, &audio);
    controller.setBackendForTest(&backend);
    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    backend.calls.clear();

    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge, &audio, &controller);

    // 1. MiniPlayer routes Play/Pause to CastController when casting.
    {
        QQmlComponent comp(&harness.engine);
        comp.setData(QStringLiteral(
                         "import QtQuick\nimport PeerPolis.Music\n"
                         "Window { width: 420; height: 100; visible: true\n"
                         "    MiniPlayer { id: mp; anchors.fill: parent }\n"
                         "}\n")
                         .toUtf8(),
                     QUrl(QStringLiteral("qrc:/m66_11_mini_host.qml")));
        QCOMPARE(comp.status(), QQmlComponent::Ready);
        std::unique_ptr<QObject> root(comp.create(harness.engine.rootContext()));
        auto* win = qobject_cast<QQuickWindow*>(root.get());
        QVERIFY(win != nullptr);
        QVERIFY(QTest::qWaitForWindowExposed(win));
        QQuickItem* btn = findVisualItem(win->contentItem(), QStringLiteral("miniPlayerPlayPause"));
        QVERIFY(btn != nullptr);
        QVERIFY(QMetaObject::invokeMethod(btn, "click"));
        QVERIFY(backend.calls.contains(QStringLiteral("transport:pause")));
        QCOMPARE(rawBackend->playCalls, localPlaysBeforeCast);
    }

    // 2. NowPlayingSheet routes Play/Pause to CastController when casting.
    {
        backend.calls.clear();
        QQmlComponent comp(&harness.engine);
        comp.setData(QStringLiteral(
                         "import QtQuick\nimport QtQuick.Controls\nimport PeerPolis.Music\n"
                         "Window { width: 420; height: 840; visible: true\n"
                         "    property alias sheetItem: nps\n"
                         "    NowPlayingSheet { id: nps }\n"
                         "}\n")
                         .toUtf8(),
                     QUrl(QStringLiteral("qrc:/m66_11_nps_host.qml")));
        QCOMPARE(comp.status(), QQmlComponent::Ready);
        std::unique_ptr<QObject> root(comp.create(harness.engine.rootContext()));
        auto* win = qobject_cast<QQuickWindow*>(root.get());
        QVERIFY(win != nullptr);
        QVERIFY(QTest::qWaitForWindowExposed(win));
        QObject* sheetObj = win->property("sheetItem").value<QObject*>();
        QVERIFY(sheetObj != nullptr);
        QMetaObject::invokeMethod(sheetObj, "open");
        QTRY_VERIFY(sheetObj->property("opened").toBool());
        QQuickItem* playBtn = findItem(sheetObj, QStringLiteral("sheetPlayButton"));
        QVERIFY(playBtn != nullptr);
        QVERIFY(QMetaObject::invokeMethod(playBtn, "click"));
        // Transport was PAUSED from MiniPlayer click -> NowPlayingSheet sends play.
        QVERIFY(backend.calls.contains(QStringLiteral("transport:play")));
        QCOMPARE(rawBackend->playCalls, localPlaysBeforeCast);
    }

    // 3. FullscreenLyrics routes Play/Pause to CastController when casting.
    {
        backend.calls.clear();
        QQmlComponent comp(&harness.engine);
        comp.setData(QStringLiteral(
                         "import QtQuick\nimport PeerPolis.Music\n"
                         "FullscreenLyrics { id: fl; width: 800; height: 600 }\n")
                         .toUtf8(),
                     QUrl(QStringLiteral("qrc:/m66_11_fl_host.qml")));
        QCOMPARE(comp.status(), QQmlComponent::Ready);
        std::unique_ptr<QObject> root(comp.create(harness.engine.rootContext()));
        auto* win = qobject_cast<QQuickWindow*>(root.get());
        QVERIFY(win != nullptr);
        win->show();
        QVERIFY(QTest::qWaitForWindowExposed(win));
        QQuickItem* playBtn = findVisualItem(win->contentItem(), QStringLiteral("fullscreenLyricsPlayPauseButton"));
        QVERIFY(playBtn != nullptr);
        QVERIFY(QMetaObject::invokeMethod(playBtn, "click"));
        QVERIFY(backend.calls.contains(QStringLiteral("transport:pause")));
        QCOMPARE(rawBackend->playCalls, localPlaysBeforeCast);
    }

    // 4. Stop casting and verify MiniPlayer routes back to AudioController locally.
    controller.stopCast();
    QTRY_VERIFY_WITH_TIMEOUT(!controller.casting(), 3000);
    backend.calls.clear();
    {
        QQmlComponent comp(&harness.engine);
        comp.setData(QStringLiteral(
                         "import QtQuick\nimport PeerPolis.Music\n"
                         "Window { width: 420; height: 100; visible: true\n"
                         "    MiniPlayer { id: mp; anchors.fill: parent }\n"
                         "}\n")
                         .toUtf8(),
                     QUrl(QStringLiteral("qrc:/m66_11_mini_local_host.qml")));
        QCOMPARE(comp.status(), QQmlComponent::Ready);
        std::unique_ptr<QObject> root(comp.create(harness.engine.rootContext()));
        auto* win = qobject_cast<QQuickWindow*>(root.get());
        QVERIFY(win != nullptr);
        QVERIFY(QTest::qWaitForWindowExposed(win));
        QQuickItem* btn = findVisualItem(win->contentItem(), QStringLiteral("miniPlayerPlayPause"));
        QVERIFY(btn != nullptr);
        QVERIFY(QMetaObject::invokeMethod(btn, "click"));
        QVERIFY(!backend.calls.contains(QStringLiteral("transport:play")));
        QVERIFY(rawBackend->playCalls > localPlaysBeforeCast);
    }

    QVERIFY(harness.warnings.isEmpty());
}

void TestM66_1Ui::TestM66_12PrepareForwardsRichMetadataCoverAndCodec() {
    auto audioBackend = std::make_unique<MockAudioBackend>();
    auto* rawBackend = audioBackend.get();
    AudioController audio(std::move(audioBackend));
    FakeCastBackend backend;
    CastController controller(nullptr, &audio);
    controller.setBackendForTest(&backend);
    backend.setDevices(QVariantList{chromecastDevice()});

    // Connect first so the next played track goes straight through
    // AudioController::applyResolvedStream -> AudioCastPlayer -> CastController::enrichTrackIdentity.
    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);

    const QVariantMap track{
        {QStringLiteral("title"), QStringLiteral("Time")},
        {QStringLiteral("artist_name"), QStringLiteral("Pink Floyd")},
        {QStringLiteral("album_title"), QStringLiteral("The Dark Side of the Moon")},
        {QStringLiteral("album_artist"), QStringLiteral("Pink Floyd")},
        {QStringLiteral("track_number"), 4},
        {QStringLiteral("cover_path"), QStringLiteral("file:///tmp/peerpolis-artwork/dsotm.jpg")},
        {QStringLiteral("recording_mbid"), QStringLiteral("mbid-time")},
        {QStringLiteral("duration_ms"), 413000},
    };
    audio.playTrack(track);
    QVERIFY(audio.resolving());
    // Intentionally omit mime_type and provide codec="flac" so C++ infers audio/flac
    // instead of sending empty or silently falling back to audio/mpeg.
    audio.applyResolvedStream(QVariantMap{
        {QStringLiteral("candidate_id"), QStringLiteral("cand-time")},
        {QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/time")},
        {QStringLiteral("codec"), QStringLiteral("flac")},
    });
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), 1, 3000);
    QCOMPARE(rawBackend->playCalls, 0);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("album_artist")).toString(),
             QStringLiteral("Pink Floyd"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("track_number")).toInt(), 4);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("cover_path")).toString(),
             QStringLiteral("/tmp/peerpolis-artwork/dsotm.jpg"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("codec")).toString(), QStringLiteral("flac"));
    QCOMPARE(backend.lastTrack.value(QStringLiteral("content_type")).toString(),
             QStringLiteral("audio/flac"));
}

void TestM66_1Ui::TestM66_13BufferingAndIdleTogglePlayPauseAndTransportResync() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});
    backend.setStartTransport(QStringLiteral("BUFFERING"));

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QCOMPARE(controller.transport(), QStringLiteral("BUFFERING"));

    // 1. Toggle during BUFFERING must send "pause", NOT "play".
    backend.calls.clear();
    controller.togglePlayPause();
    QVERIFY(backend.calls.contains(QStringLiteral("transport:pause")));
    QVERIFY(!backend.calls.contains(QStringLiteral("transport:play")));

    // 2. When cast.transport fails, CastController must trigger refreshStatus() resync.
    backend.calls.clear();
    backend.setTransportFail(true);
    controller.togglePlayPause();
    QVERIFY(backend.calls.contains(QStringLiteral("transport:play")));
    QVERIFY2(backend.calls.contains(QStringLiteral("refreshStatus")),
             "transport failure did not trigger cast.status resync");
    backend.setTransportFail(false);

    // 3. When connected-IDLE with a loaded track, togglePlayPause must load the
    // current track on the connected TV instead of sending a doomed transport("play").
    backend.emitCastState(QVariantMap{
        {QStringLiteral("state"), QStringLiteral("idle")},
        {QStringLiteral("connected"), true},
        {QStringLiteral("device_name"), QStringLiteral("Living Room TV")},
        {QStringLiteral("transport"), QStringLiteral("IDLE")},
    });
    QCOMPARE(controller.transport(), QStringLiteral("IDLE"));
    QVERIFY(controller.casting());
    backend.calls.clear();
    backend.setStartTransport(QStringLiteral("PLAYING"));
    controller.togglePlayPause();
    QTRY_VERIFY_WITH_TIMEOUT(backend.calls.contains(QStringLiteral("start")), 3000);
    QVERIFY(backend.calls.contains(QStringLiteral("prepare")));
    QVERIFY(!backend.calls.contains(QStringLiteral("transport:play")));
}

void TestM66_1Ui::TestM66_13SeekSliderEnabledDuringCastAutoAdvance() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});
    backend.setStartTransport(QStringLiteral("BUFFERING"));

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QCOMPARE(controller.durationMs(), qint64(240000));

    // StubAudioController has durationMs == 0 (simulating local mpv never opening
    // Track 2 during cast auto-advance), while hasCurrentTrack == true.
    StubCoreBridge bridge;
    StubAudioController audio;
    audio.setProperty("hasCurrentTrack", true);
    audio.setProperty("durationMs", qint64(0));
    audio.setProperty("currentTrack", QVariantMap{{QStringLiteral("title"), QStringLiteral("Track 2")},
                                                  {QStringLiteral("artist_name"), QStringLiteral("Artist")}});

    Harness harness;
    harness.expose(&bridge, &audio, &controller);

    QQmlComponent comp(&harness.engine);
    comp.setData(QStringLiteral(
                     "import QtQuick\nimport QtQuick.Controls\nimport PeerPolis.Music\n"
                     "Window { width: 1100; height: 120; visible: true\n"
                     "    PlayerBar { id: bar; objectName: 'testPlayerBar'; anchors.fill: parent }\n"
                     "}\n")
                     .toUtf8(),
                 QUrl(QStringLiteral("qrc:/m66_13_playerbar_host.qml")));
    QCOMPARE(comp.status(), QQmlComponent::Ready);
    std::unique_ptr<QObject> root(comp.create(harness.engine.rootContext()));
    auto* win = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(win != nullptr);
    QVERIFY(QTest::qWaitForWindowExposed(win));

    QQuickItem* bar = findVisualItem(win->contentItem(), QStringLiteral("testPlayerBar"));
    QVERIFY(bar != nullptr);
    QCOMPARE(bar->property("playActive").toBool(), true);
    QCOMPARE(bar->property("playDurationMs").toLongLong(), qint64(240000));

    QQuickItem* seekSlider = findVisualItem(win->contentItem(), QStringLiteral("seekSlider"));
    QVERIFY(seekSlider != nullptr);
    QVERIFY2(seekSlider->isEnabled(),
             "seekSlider stayed disabled when castController.durationMs > 0 and audioController.durationMs == 0");
    QVERIFY(harness.warnings.isEmpty());
}

namespace {
QStringList* g_m6613CapturedCastLogs = nullptr;
QtMessageHandler g_m6613PrevHandler = nullptr;

void m6613LogCaptureHandler(QtMsgType type, const QMessageLogContext& ctx, const QString& msg) {
    if (g_m6613CapturedCastLogs != nullptr && ctx.category != nullptr &&
        QString::fromUtf8(ctx.category).startsWith(QStringLiteral("peerpolis.cast"))) {
        g_m6613CapturedCastLogs->append(msg);
    }
    if (g_m6613PrevHandler != nullptr) {
        g_m6613PrevHandler(type, ctx, msg);
    }
}
} // namespace

void TestM66_1Ui::TestM66_13CastNoticeAlwaysLogsToPeerPolisCastCategory() {
    QStringList captured;
    g_m6613CapturedCastLogs = &captured;
    g_m6613PrevHandler = qInstallMessageHandler(m6613LogCaptureHandler);
    struct RestoreHandler {
        ~RestoreHandler() {
            qInstallMessageHandler(g_m6613PrevHandler);
            g_m6613CapturedCastLogs = nullptr;
            g_m6613PrevHandler = nullptr;
        }
    } restore;

    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);
    backend.setDevices(QVariantList{chromecastDevice()});
    backend.setStartFail(true);
    backend.setFailCode(QStringLiteral("renderer_unreachable"),
                        QStringLiteral("Could not reach this device."));

    // Fire the exact same failure twice: both occurrences must be logged to peerpolis.cast.
    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(!controller.busy(), 3000);
    const int afterFirst = captured.size();
    QVERIFY2(afterFirst > 0, "first cast failure notice was not logged to peerpolis.cast");

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(!controller.busy(), 3000);
    QVERIFY2(captured.size() > afterFirst,
             "repeated identical cast notice was swallowed instead of logged");

    const QString joined = captured.join(QStringLiteral("\n"));
    QVERIFY2(joined.contains(QStringLiteral("Could not reach this device")), qPrintable(joined));
    QVERIFY2(!joined.contains(QStringLiteral("http://")), qPrintable(joined));
    QVERIFY2(!joined.contains(QStringLiteral("file://")), qPrintable(joined));
}

void TestM66_1Ui::TestM66_13SwitchingDevicesStopsPreviousAndStartsNew() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    QVariantMap tvB = chromecastDevice();
    tvB.insert(QStringLiteral("udn"), QStringLiteral("fedcba9876543210fedcba9876543210"));
    tvB.insert(QStringLiteral("name"), QStringLiteral("Bedroom TV"));
    backend.setDevices(QVariantList{chromecastDevice(), tvB});

    controller.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QCOMPARE(backend.lastDeviceUdn, QStringLiteral("abcdef0123456789abcdef0123456789"));

    // Click Bedroom TV while casting to Living Room TV -> stops previous cleanly
    // with reason="switch" and automatically prepares + starts on Bedroom TV.
    backend.calls.clear();
    backend.setDeviceName(QStringLiteral("Bedroom TV"));
    controller.startCast(QStringLiteral("fedcba9876543210fedcba9876543210"));
    QTRY_COMPARE_WITH_TIMEOUT(backend.lastDeviceUdn,
                              QStringLiteral("fedcba9876543210fedcba9876543210"), 3000);
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting() && !controller.busy(), 3000);
    QCOMPARE(backend.lastStopReason, QStringLiteral("switch"));
    QCOMPARE(controller.deviceName(), QStringLiteral("Bedroom TV"));
    QVERIFY(controller.errorCode().isEmpty());
}

QTEST_MAIN(TestM66_1Ui)
#include "test_m66_1_ui.moc"
