// UI Milestone 66 offscreen tests: output-device picker and cast orchestration.
//
// Hermetic: the daemon is never contacted (a fake backend stands in for Go), the
// local player is a recording double, and the QML engine runs offscreen. The
// tests assert the ordering that prevents double playback, the position that is
// preserved across a handoff, and every return path (stop, lost, ended).
#include "audio_controller.h"
#include "cast_backend.h"
#include "cast_controller.h"
#include "fake_cast_backend.h"
#include "stub_core_bridge.h"

#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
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

    std::unique_ptr<QQmlComponent> comp(const QString& typeName) {
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return component;
    }

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host(int width = 1180, int height = 760) {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QQuickItem* createItem(Harness& harness, Host& host, const QString& typeName) {
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(host.window.width(), host.window.height()));
    }
    return item;
}

struct PopupFixture {
    QQuickWindow* window = nullptr;
    QObject* popup = nullptr;
};

// A real Window with the sheet declared inside it: this is what gives the
// Popup a proper Overlay.overlay, so its ListView actually incubates delegates.
PopupFixture createPopupFixture(Harness& harness, const QString& typeName) {
    QQmlComponent component(&harness.engine);
    const QString qml = QStringLiteral(
        "import QtQuick\nimport QtQuick.Controls\nimport PeerPolis.Music\n"
        "Window { id: w; width: 1180; height: 760; visible: true\n"
        "    property alias popupItem: inner\n"
        "    %1 { id: inner }\n"
        "}\n").arg(typeName);
    component.setData(qml.toUtf8(), QUrl(QStringLiteral("qrc:/m66_popup_host.qml")));
    if (component.status() != QQmlComponent::Ready) {
        qWarning() << typeName << component.errorString();
        return {};
    }
    QObject* root = component.create(harness.engine.rootContext());
    auto* window = qobject_cast<QQuickWindow*>(root);
    if (window == nullptr) {
        qWarning() << typeName << "did not create a Window";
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

// Delegates created by a ListView have no QObject parent, so the lookup must
// walk the visual item tree (findChild would miss them).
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

int indexOfCall(const QStringList& calls, const QString& call) {
    return static_cast<int>(calls.indexOf(call));
}

} // namespace

class TestM66Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void pickerStatesRender();
    void handoffOrderPreservesPosition();
    void startFailureResumesLocally();
    void stopPausesLocally();
    void lostAndEndedReturnLocally();
    void engineGuardBlocksLocalTransport();
    void keyboardNavigationSelectsDevice();
    void playerChipAppearsWhileCasting();
};

void TestM66Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM66Ui::pickerStatesRender() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio, &controller);
    PopupFixture fixture = createPopupFixture(harness, QStringLiteral("CastPicker"));
    QVERIFY(fixture.popup != nullptr);
    QObject* popup = fixture.popup;
    QTRY_VERIFY(popup->property("opened").toBool());

    // 1. Discovering: deferred device emission keeps the spinner state visible.
    backend.setDeferDiscovery(true);
    backend.setDevices(QVariantList{});
    controller.refresh();
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("discovering"));
    QQuickItem* discovering = findItem(popup, QStringLiteral("castDiscoveringState"));
    QVERIFY(discovering != nullptr);
    QTRY_VERIFY(discovering->isVisible());

    // 2. Empty.
    backend.setDeferDiscovery(false);
    controller.refresh();
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("empty"));
    QQuickItem* empty = findItem(popup, QStringLiteral("castEmptyState"));
    QVERIFY(empty != nullptr);
    QTRY_VERIFY(empty->isVisible());

    // 3. List with one device; the delegate is projected with its hint metadata.
    QVariantMap device;
    device.insert(QStringLiteral("udn"), QStringLiteral("uuid:test"));
    device.insert(QStringLiteral("name"), QStringLiteral("Living Room TV"));
    device.insert(QStringLiteral("model"), QStringLiteral("Bravia"));
    device.insert(QStringLiteral("ip"), QStringLiteral("192.168.1.42"));
    device.insert(QStringLiteral("stale"), false);
    device.insert(QStringLiteral("last_used"), true);
    backend.setDevices(QVariantList{device});
    controller.refresh();
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("list"));
    QTRY_VERIFY(findItem(popup, QStringLiteral("castPickerDevice_0")) != nullptr);
    QQuickItem* row = findItem(popup, QStringLiteral("castPickerDevice_0"));
    QVERIFY(row->isVisible());
    QVERIFY(row->isEnabled());

    // 4. Error.
    backend.setDevices(QVariantList{});
    controller.refresh();
    backend.failDiscovery(QStringLiteral("discovery_failed"),
                          QStringLiteral("Couldn't search for cast devices."));
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("error"));
    QQuickItem* error = findItem(popup, QStringLiteral("castErrorState"));
    QVERIFY(error != nullptr);
    QTRY_VERIFY(error->isVisible());

    // 5. Unsupported (media server gate).
    backend.setAvailable(false);
    backend.setStatus(QVariantMap{
        {QStringLiteral("capability"),
         QVariantMap{{QStringLiteral("supported"), false},
                     {QStringLiteral("reason"), QStringLiteral("media_server_disabled")},
                     {QStringLiteral("message"),
                      QStringLiteral("Casting needs the LAN media server.")}}}});
    controller.refresh();
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("unsupported"));
    QQuickItem* notice = findItem(popup, QStringLiteral("castCapabilityNotice"));
    QVERIFY(notice != nullptr);
    QTRY_VERIFY(notice->isVisible());

    QVERIFY2(harness.warnings.isEmpty(), "QML warnings while rendering picker states");
}

void TestM66Ui::handoffOrderPreservesPosition() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    QSignalSpy toasts(&controller, &CastController::toastRequested);
    controller.startCast(QStringLiteral("uuid:test"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);

    QCOMPARE(backend.lastPrepareId, QStringLiteral("prep-1"));
    QCOMPARE(backend.lastDeviceUdn, QStringLiteral("uuid:test"));
    QCOMPARE(backend.lastStartPosition, qint64(87400));
    QVERIFY(backend.lastLocalPaused);
    QCOMPARE(backend.calls, (QStringList{QStringLiteral("prepare"), QStringLiteral("start")}));

    const int pauseAt = indexOfCall(player.calls, QStringLiteral("pause"));
    QVERIFY2(pauseAt >= 0, "local playback was not paused before the handoff");
    QVERIFY2(!player.calls.contains(QStringLiteral("play")),
             "local playback restarted during a successful handoff");
    QVERIFY(player.castActive);
    QCOMPARE(controller.positionMs(), qint64(87400));
    QVERIFY(toasts.count() >= 1);
    QVERIFY(!controller.busy());
}

void TestM66Ui::startFailureResumesLocally() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    backend.setStartFail(true);
    backend.setStartFallback(87400);
    backend.setFailCode(QStringLiteral("renderer_rejected_seek"),
                        QStringLiteral("This device did not accept the playback position."));
    QSignalSpy toasts(&controller, &CastController::toastRequested);

    controller.startCast(QStringLiteral("uuid:test"));
    QTRY_VERIFY_WITH_TIMEOUT(!controller.busy(), 3000);
    QVERIFY(!controller.casting());
    QVERIFY(!player.castActive);

    const int pauseAt = indexOfCall(player.calls, QStringLiteral("pause"));
    const int seekAt = indexOfCall(player.calls, QStringLiteral("seek:87400"));
    const int playAt = indexOfCall(player.calls, QStringLiteral("play"));
    QVERIFY2(pauseAt >= 0, "local playback was not paused");
    QVERIFY2(seekAt > pauseAt, "fallback did not seek back to the captured position");
    QVERIFY2(playAt > seekAt, "fallback did not resume local playback after seeking");
    QVERIFY(toasts.count() >= 1);
}

void TestM66Ui::stopPausesLocally() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    controller.startCast(QStringLiteral("uuid:test"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    player.calls.clear();
    backend.setLastPosition(90500);

    controller.stopCast();
    QTRY_VERIFY_WITH_TIMEOUT(!controller.casting(), 3000);

    QCOMPARE(backend.lastStopReason, QStringLiteral("user"));
    QVERIFY(!player.castActive);
    QVERIFY2(player.calls.contains(QStringLiteral("seek:90500")),
             "stop did not restore the renderer position");
    QVERIFY2(!player.calls.contains(QStringLiteral("play")),
             "an explicit stop must leave local playback paused");
}

void TestM66Ui::lostAndEndedReturnLocally() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    controller.startCast(QStringLiteral("uuid:test"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    player.calls.clear();

    backend.emitCastState(QVariantMap{
        {QStringLiteral("state"), QStringLiteral("lost")},
        {QStringLiteral("device_name"), QStringLiteral("Living Room TV")},
        {QStringLiteral("position_ms"), qint64(91000)},
        {QStringLiteral("fallback_position_ms"), qint64(91000)},
        {QStringLiteral("error_code"), QStringLiteral("renderer_lost")}});
    QTRY_VERIFY(!controller.casting());
    QVERIFY(!player.castActive);
    QVERIFY2(player.calls.contains(QStringLiteral("seek:91000")), "lost did not restore position");
    // UI M66.11: lost must leave local playback paused so simultaneous local + TV
    // playback is structurally impossible when only the control channel dropped.
    QVERIFY2(!player.calls.contains(QStringLiteral("play")),
             "lost must leave local playback paused");

    // A second session that ends at end-of-track keeps the cast alive and hands
    // the next queue track to the same device (UI M66.4), never local playback.
    const int startsBefore = backend.calls.count(QStringLiteral("start"));
    player.calls.clear();
    controller.startCast(QStringLiteral("uuid:test"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QCOMPARE(backend.calls.count(QStringLiteral("start")), startsBefore + 1);
    player.calls.clear();
    backend.emitCastState(QVariantMap{
        {QStringLiteral("state"), QStringLiteral("ended")},
        {QStringLiteral("ended_reason"), QStringLiteral("track_end")},
        {QStringLiteral("position_ms"), qint64(240000)}});
    QTRY_COMPARE_WITH_TIMEOUT(backend.calls.count(QStringLiteral("start")), startsBefore + 2, 4000);
    QVERIFY(controller.casting());
    QVERIFY2(!player.calls.contains(QStringLiteral("next")),
             "end-of-track fell back to local playback");
    QVERIFY2(!player.calls.contains(QStringLiteral("play")),
             "end-of-track resumed local playback while the cast continued");
}

void TestM66Ui::engineGuardBlocksLocalTransport() {
    AudioController audio;

    audio.seekToMs(5000);
    QCOMPARE(audio.positionMs(), qint64(5000));
    QVERIFY(!audio.castActive());

    audio.setCastActive(true);
    QVERIFY(audio.castActive());
    audio.seekToMs(9000);
    QCOMPARE(audio.positionMs(), qint64(5000));
    audio.play();
    QVERIFY(!audio.playing());

    audio.setCastActive(false);
    QVERIFY(!audio.castActive());
    audio.seekToMs(9000);
    QCOMPARE(audio.positionMs(), qint64(9000));
}

void TestM66Ui::keyboardNavigationSelectsDevice() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    QVariantMap first;
    first.insert(QStringLiteral("udn"), QStringLiteral("uuid:one"));
    first.insert(QStringLiteral("name"), QStringLiteral("Living Room TV"));
    QVariantMap second;
    second.insert(QStringLiteral("udn"), QStringLiteral("uuid:two"));
    second.insert(QStringLiteral("name"), QStringLiteral("Kitchen speaker"));
    backend.setDevices(QVariantList{first, second});

    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio, &controller);
    PopupFixture fixture = createPopupFixture(harness, QStringLiteral("CastPicker"));
    QVERIFY(fixture.popup != nullptr);
    QTRY_VERIFY(fixture.popup->property("opened").toBool());
    controller.refresh();
    QTRY_COMPARE(controller.pickerState(), QStringLiteral("list"));

    QQuickItem* list = findItem(fixture.popup, QStringLiteral("castPickerDeviceList"));
    QVERIFY(list != nullptr);
    QTRY_VERIFY(list->height() > 0);

    // Deliver the key events to the list itself: this exercises its Keys
    // handlers deterministically, without depending on window focus timing.
    auto sendKey = [](QQuickItem* target, int key) {
        QKeyEvent press(QEvent::KeyPress, key, Qt::NoModifier);
        QCoreApplication::sendEvent(target, &press);
        QKeyEvent release(QEvent::KeyRelease, key, Qt::NoModifier);
        QCoreApplication::sendEvent(target, &release);
    };
    sendKey(list, Qt::Key_Down);
    QTRY_COMPARE(list->property("currentIndex").toInt(), 1);
    sendKey(list, Qt::Key_Up);
    QTRY_COMPARE(list->property("currentIndex").toInt(), 0);

    sendKey(list, Qt::Key_Return);
    QTRY_VERIFY_WITH_TIMEOUT(backend.calls.contains(QStringLiteral("prepare")), 2000);
    QCOMPARE(backend.lastTrack.value(QStringLiteral("device_udn")).toString(),
             QStringLiteral("uuid:one"));
}

void TestM66Ui::playerChipAppearsWhileCasting() {
    FakeCastBackend backend;
    FakeCastPlayer player;
    CastController controller(nullptr, nullptr);
    controller.setBackendForTest(&backend);
    controller.setPlayerForTest(&player);

    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio, &controller);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* bar = createItem(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(bar != nullptr);
    QTest::qWait(30);

    QQuickItem* chip = findItem(bar, QStringLiteral("playerCastChip"));
    QVERIFY(chip != nullptr);
    QVERIFY(!chip->isVisible());

    controller.startCast(QStringLiteral("uuid:test"));
    QTRY_VERIFY_WITH_TIMEOUT(controller.casting(), 3000);
    QTRY_VERIFY(chip->isVisible());
}

QTEST_MAIN(TestM66Ui)
#include "test_m66_ui.moc"
