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
    QCOMPARE(backend.lastStopReason, QStringLiteral("queue"));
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

QTEST_MAIN(TestM66_1Ui)
#include "test_m66_1_ui.moc"
