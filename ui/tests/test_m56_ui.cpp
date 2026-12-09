// UI Milestone 56 offscreen tests: restored playback session.
//
// The first group drives a REAL AudioController against a real offline Go core and a
// temporary SQLite database, so restore goes through the actual `playback.state.get`
// command. The second group uses the deterministic stubs to exercise the Settings
// switch and the degraded-session copy without a core.
//
// Hermetic: no daemon, no peer, no network; every database lives in QTemporaryDir.

#include "audio_controller.h"
#include "core_bridge.h"
#include "stub_core_bridge.h"
#include "test_audio_backend.h"
#include "test_keyboard_harness.h"

#include <QDir>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQmlExpression>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QTemporaryDir>
#include <QtTest/QtTest>

#include <memory>

namespace {

class Harness {
public:
    Harness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }

    void expose(QObject* bridge, QObject* controller) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), controller);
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
    void attach(QQuickItem* item, int width = 1180, int height = 760) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(width, height));
    }
    QQuickWindow window;
};

QQuickItem* createView(Harness& harness, Host& host, const QString& typeName,
                       int width = 1180, int height = 760) {
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        host.attach(item, width, height);
    }
    return item;
}

QQuickItem* findVisualByName(QQuickItem* root, const QString& name) {
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

bool hasVisibleText(QQuickItem* root, const QString& needle) {
    if (root == nullptr || !root->isVisible()) return false;
    const QVariant text = root->property("text");
    if (text.isValid() && text.toString().contains(needle)) return true;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (hasVisibleText(child, needle)) return true;
    }
    return false;
}

QString readAttachedString(QQuickItem* item, const QString& expression) {
    if (item == nullptr) return QString();
    QQmlExpression expr(qmlContext(item), item, expression);
    const QVariant value = expr.evaluate();
    return value.toString();
}

QString offlineCoreConfig(const QTemporaryDir& tempDir) {
    QJsonObject obj;
    obj.insert(QStringLiteral("log_level"), QStringLiteral("error"));
    obj.insert(QStringLiteral("config_dir"), tempDir.filePath(QStringLiteral("config")));
    obj.insert(QStringLiteral("cache_dir"), tempDir.filePath(QStringLiteral("cache")));
    obj.insert(QStringLiteral("data_dir"), tempDir.filePath(QStringLiteral("data")));
    obj.insert(QStringLiteral("plugins_dir"), tempDir.filePath(QStringLiteral("plugins")));
    obj.insert(QStringLiteral("offline_mode"), true);
    return QString::fromUtf8(QJsonDocument(obj).toJson(QJsonDocument::Compact));
}

const StubCoreBridge::Call* findLastCall(const StubCoreBridge& bridge, const QString& method) {
    const QList<StubCoreBridge::Call>& calls = bridge.calls();
    for (int i = calls.size() - 1; i >= 0; --i) {
        if (calls.at(i).method == method) return &calls.at(i);
    }
    return nullptr;
}

QVariantMap sessionTrack(const QString& key, const QString& title) {
    QVariantMap track;
    track.insert(QStringLiteral("track_key"), key);
    track.insert(QStringLiteral("recording_mbid"), key);
    track.insert(QStringLiteral("title"), title);
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Restored Artist"));
    track.insert(QStringLiteral("album_title"), QStringLiteral("Restored Album"));
    track.insert(QStringLiteral("duration_ms"), 210000);
    return track;
}

} // namespace

class TestM56Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void restoredQueueAndPlayerBar();
    void noAutoplayOnRestore();
    void restoredChipAccessibleAndHinted();
    void restoredUnavailableCopy();
    void corruptNotice();
    void settingsSwitchDisablesAndClears();
};

void TestM56Ui::restoredQueueAndPlayerBar() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY(bridge.start(offlineCoreConfig(tempDir)));

    QVariantList album;
    for (int i = 0; i < 5; ++i) {
        album.append(sessionTrack(QStringLiteral("s%1").arg(i), QStringLiteral("Restored %1").arg(i)));
    }
    {
        AudioController seed(std::make_unique<MockAudioBackend>());
        seed.attachCoreBridge(&bridge);
        seed.setSessionSaveDebounceMsForTest(600000);
        seed.playTrackList(album, 0, false);
        seed.jumpToUpNext(1);
        seed.addToQueue(sessionTrack(QStringLiteral("m1"), QStringLiteral("Queued Restored")));
        seed.setSimulatedPositionMs(151000);
        seed.flushPlaybackSessionBlocking();
    }

    auto mockOwner = std::make_unique<MockAudioBackend>();
    AudioController ctrl(std::move(mockOwner));
    ctrl.attachCoreBridge(&bridge);
    QTRY_VERIFY_WITH_TIMEOUT(ctrl.sessionRestored(), 5000);

    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* bar = createView(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(bar != nullptr);
    QQuickItem* panel = createView(harness, host, QStringLiteral("QueuePanel"));
    QVERIFY(panel != nullptr);
    QTest::qWait(120);

    // Current track is rendered from the restored state.
    QVERIFY(hasVisibleText(bar, QStringLiteral("Restored 2")));
    QVERIFY(hasVisibleText(bar, QStringLiteral("Restored Artist")));
    // The queue is not empty: the panel does not render its empty state.
    QVERIFY(!hasVisibleText(panel, QStringLiteral("Your queue is empty")));
    QCOMPARE(ctrl.upNextCount(), 2);
    QCOMPARE(ctrl.manualQueueCount(), 1);
    QVERIFY(harness.warnings.isEmpty());
}

void TestM56Ui::noAutoplayOnRestore() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY(bridge.start(offlineCoreConfig(tempDir)));

    QVariantList album{sessionTrack(QStringLiteral("n0"), QStringLiteral("Silent 0")),
                       sessionTrack(QStringLiteral("n1"), QStringLiteral("Silent 1"))};
    {
        AudioController seed(std::make_unique<MockAudioBackend>());
        seed.attachCoreBridge(&bridge);
        seed.setSessionSaveDebounceMsForTest(600000);
        seed.playTrackList(album, 0, false);
        seed.setSimulatedPositionMs(64000);
        seed.flushPlaybackSessionBlocking();
    }

    auto mockOwner = std::make_unique<MockAudioBackend>();
    auto* mock = mockOwner.get();
    AudioController ctrl(std::move(mockOwner));
    ctrl.attachCoreBridge(&bridge);
    QTRY_VERIFY_WITH_TIMEOUT(ctrl.sessionRestored(), 5000);
    QTest::qWait(150);

    QCOMPARE(mock->setSourceCalls, 0);
    QCOMPARE(mock->playCalls, 0);
    QCOMPARE(mock->seekCalls, 0);
    QVERIFY(ctrl.currentStreamUrl().isEmpty());
    QVERIFY(!ctrl.playing());
    QVERIFY(ctrl.paused());
    QCOMPARE(ctrl.positionMs(), qint64(64000));
    QVERIFY(!ctrl.nowPlayingActive());
}

void TestM56Ui::restoredChipAccessibleAndHinted() {
    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    CoreBridge bridge;
    QVERIFY(bridge.start(offlineCoreConfig(tempDir)));

    QVariantList album{sessionTrack(QStringLiteral("k0"), QStringLiteral("Chip 0")),
                       sessionTrack(QStringLiteral("k1"), QStringLiteral("Chip 1"))};
    {
        AudioController seed(std::make_unique<MockAudioBackend>());
        seed.attachCoreBridge(&bridge);
        seed.setSessionSaveDebounceMsForTest(600000);
        seed.playTrackList(album, 0, false);
        seed.setSimulatedPositionMs(90000);
        seed.flushPlaybackSessionBlocking();
    }

    auto mockOwner = std::make_unique<MockAudioBackend>();
    AudioController ctrl(std::move(mockOwner));
    ctrl.attachCoreBridge(&bridge);
    QTRY_VERIFY_WITH_TIMEOUT(ctrl.sessionRestored(), 5000);

    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* bar = createView(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(bar != nullptr);
    QTest::qWait(120);

    QQuickItem* chip = findVisualByName(bar, QStringLiteral("playerRestoredSessionChip"));
    QVERIFY2(chip != nullptr, "restored-session chip missing");
    QVERIFY(chip->isVisible());
    QVERIFY(hasVisibleText(chip, QStringLiteral("Restored queue")));
    QVERIFY(hasVisibleText(chip, QStringLiteral("1:30")));
    QVERIFY(!readAttachedString(chip, QStringLiteral("Accessible.name")).isEmpty());
    QVERIFY(!readAttachedString(chip, QStringLiteral("Accessible.description")).isEmpty());

    // Pressing Play (and the resolve handoff) dismisses the affordance.
    ctrl.play();
    ctrl.applyResolvedStream([] {
        QVariantMap candidate;
        candidate.insert(QStringLiteral("candidate_id"), QStringLiteral("chip-c1"));
        candidate.insert(QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/chip/1"));
        candidate.insert(QStringLiteral("tier"), 1);
        return candidate;
    }());
    QTRY_VERIFY_WITH_TIMEOUT(!ctrl.sessionRestored(), 3000);
    QTest::qWait(80);
    QVERIFY(findVisualByName(bar, QStringLiteral("playerRestoredSessionChip")) != nullptr);
    QVERIFY(!findVisualByName(bar, QStringLiteral("playerRestoredSessionChip"))->isVisible());
}

void TestM56Ui::restoredUnavailableCopy() {
    StubCoreBridge bridge;
    StubAudioController controller;
    controller.sessionRestored = true;
    controller.restoredPositionMs = 151000;
    controller.errorString = QStringLiteral("No peers or addons currently host this track.");
    controller.setNowPlayingTrack(sessionTrack(QStringLiteral("u0"), QStringLiteral("Gone Track")), false, true);

    Harness harness;
    harness.expose(&bridge, &controller);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* bar = createView(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(bar != nullptr);
    QTest::qWait(120);

    QQuickItem* chip = findVisualByName(bar, QStringLiteral("playerRestoredSessionChip"));
    QVERIFY(chip != nullptr);
    QVERIFY(chip->isVisible());
    QVERIFY(hasVisibleText(chip, QStringLiteral("no longer available")));
    QCOMPARE(readAttachedString(chip, QStringLiteral("Accessible.name")),
             QStringLiteral("Restored track unavailable"));
}

void TestM56Ui::corruptNotice() {
    StubCoreBridge bridge;
    StubAudioController controller;
    controller.sessionRestoreNotice = QStringLiteral("corrupt");

    Harness harness;
    harness.expose(&bridge, &controller);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* bar = createView(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(bar != nullptr);
    QTest::qWait(120);

    QQuickItem* chip = findVisualByName(bar, QStringLiteral("playerRestoredSessionChip"));
    QVERIFY(chip != nullptr);
    QVERIFY(chip->isVisible());
    QVERIFY(hasVisibleText(chip, QStringLiteral("could not be restored")));
}

void TestM56Ui::settingsSwitchDisablesAndClears() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1024, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowExposed(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(120);

    const StubCoreBridge::Call* settingsCall = findLastCall(bridge, QStringLiteral("settings.get"));
    QVERIFY(settingsCall != nullptr);
    bridge.reply(settingsCall->requestId, QStringLiteral("settings.get"), QVariantMap{
        {QStringLiteral("playback_session"), QVariantMap{{QStringLiteral("remember_session"), true}}},
    });
    QTest::qWait(60);

    QQuickItem* toggle = findVisualByName(view.get(), QStringLiteral("settingsRememberPlaybackSessionSwitch"));
    QVERIFY2(toggle != nullptr, "settings session switch missing");
    QCOMPARE(toggle->property("checked").toBool(), true);

    toggle->setProperty("checked", false);
    QVERIFY(QMetaObject::invokeMethod(toggle, "toggled"));
    QTest::qWait(60);

    const StubCoreBridge::Call* update = findLastCall(bridge, QStringLiteral("settings.update"));
    QVERIFY(update != nullptr);
    const QVariantMap payload = update->params.value(QStringLiteral("playback_session")).toMap();
    QCOMPARE(payload.value(QStringLiteral("remember_session")).toBool(), false);

    // Status line: last save failure must be visible without a modal.
    const StubCoreBridge::Call* statusCall = findLastCall(bridge, QStringLiteral("playback.state.get"));
    QVERIFY(statusCall != nullptr);
    bridge.reply(statusCall->requestId, QStringLiteral("playback.state.get"), QVariantMap{
        {QStringLiteral("present"), true},
        {QStringLiteral("enabled"), true},
        {QStringLiteral("last_error"), QStringLiteral("db_error")},
        {QStringLiteral("state"), QVariantMap{
             {QStringLiteral("context_tracks"), QVariantList{sessionTrack(QStringLiteral("a"), QStringLiteral("A")),
                                                              sessionTrack(QStringLiteral("b"), QStringLiteral("B"))}},
             {QStringLiteral("manual_queue"), QVariantList{}},
         }},
    });
    QTest::qWait(60);

    QQuickItem* status = findVisualByName(view.get(), QStringLiteral("settingsPlaybackSessionStatusLabel"));
    QVERIFY2(status != nullptr, "settings session status label missing");
    QVERIFY(status->property("text").toString().contains(QStringLiteral("Last save failed")));
}

QTEST_MAIN(TestM56Ui)
#include "test_m56_ui.moc"
