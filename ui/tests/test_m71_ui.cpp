// UI Milestone 71 offscreen tests: devices sheet, continuation prompt, confirmation
// dialog and the player-bar continuation chip.
//
// Deterministic stubs only: no core, no daemon, no network, no SQLite. The Go command
// contract and the C++ apply/publish pipeline are covered by the Go and C++ suites; this
// suite locks the user-visible copy, states, accessibility and the "nothing starts by
// itself" promise at the component level.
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
    QQuickWindow window;
};

QQuickItem* createItem(Harness& harness, Host& host, const QString& typeName,
                       int width = 1180, int height = 760) {
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(width, height));
    }
    return item;
}

// OverlayPanel and Dialog are Popups (QObjects), not items: host them on the window and
// open them so their contentItem is visible for inspection.
QObject* createPopup(Harness& harness, Host& host, const QString& typeName) {
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    QObject* object = component->create(harness.engine.rootContext());
    if (object == nullptr) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    object->setProperty("parent", QVariant::fromValue(host.window.contentItem()));
    QMetaObject::invokeMethod(object, "open");
    QTest::qWait(50);
    return object;
}

QObject* accessibleAttached(QQuickItem* item) {
    if (item == nullptr) return nullptr;
    for (QObject* child : item->children()) {
        if (QString::fromLatin1(child->metaObject()->className())
                .contains(QStringLiteral("AccessibleAttached"))) {
            return child;
        }
    }
    return nullptr;
}

QString accessibleName(QQuickItem* item) {
    QObject* attached = accessibleAttached(item);
    if (attached != nullptr) {
        const QString name = attached->property("name").toString();
        if (!name.isEmpty()) return name;
    }
    return item->property("accessibleName").toString();
}

QQuickItem* popupContent(QObject* popup) {
    return popup != nullptr ? popup->property("contentItem").value<QQuickItem*>() : nullptr;
}

void collectItems(QQuickItem* root, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    out.append(root);
    for (QQuickItem* child : root->childItems()) collectItems(child, out);
}

QList<QQuickItem*> allItems(QQuickItem* root) {
    QList<QQuickItem*> out;
    collectItems(root, out);
    return out;
}

QQuickItem* findVisualByName(QQuickItem* root, const QString& name) {
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

QStringList visibleTexts(QQuickItem* root) {
    QStringList texts;
    for (QQuickItem* item : allItems(root)) {
        if (!item->isVisible()) continue;
        const QVariant text = item->property("text");
        if (text.isValid()) {
            const QString value = text.toString().trimmed();
            if (!value.isEmpty()) texts.append(value);
        }
    }
    return texts;
}

QString allVisibleText(QQuickItem* root) {
    return visibleTexts(root).join(QStringLiteral("\n"));
}

bool clickItem(QQuickItem* item) {
    if (item == nullptr || !item->isVisible() || !item->isEnabled()) return false;
    return QMetaObject::invokeMethod(item, "click");
}

QVariantMap deviceRow(const QString& id, const QString& name, const QString& state,
                      bool self, const QString& title, int positionMs, int ageMs,
                      bool resumable = true, bool searchable = false,
                      const QString& blockReason = QString()) {
    QVariantMap track;
    track.insert(QStringLiteral("title"), title);
    track.insert(QStringLiteral("artist"), QStringLiteral("Aurora Fields"));
    track.insert(QStringLiteral("duration_ms"), 214000);
    QVariantMap queue;
    queue.insert(QStringLiteral("kind"), QStringLiteral("context"));
    queue.insert(QStringLiteral("count"), 12);
    queue.insert(QStringLiteral("index"), 7);
    QVariantMap device;
    device.insert(QStringLiteral("device_id"), id);
    device.insert(QStringLiteral("device_name"), name);
    device.insert(QStringLiteral("is_self"), self);
    device.insert(QStringLiteral("playing"), state.startsWith(QStringLiteral("playing")));
    device.insert(QStringLiteral("state"), state);
    device.insert(QStringLiteral("age_ms"), ageMs);
    device.insert(QStringLiteral("updated_at_ms"), 1765432109000LL);
    device.insert(QStringLiteral("revision"), 7);
    device.insert(QStringLiteral("track"), track);
    device.insert(QStringLiteral("position_ms"), positionMs);
    device.insert(QStringLiteral("queue"), queue);
    device.insert(QStringLiteral("resolution"), QStringLiteral("recording_mbid"));
    device.insert(QStringLiteral("resumable"), resumable);
    device.insert(QStringLiteral("searchable"), searchable);
    device.insert(QStringLiteral("resume_block_reason"), blockReason);
    return device;
}

QVariantMap listReply(const QVariantList& devices, bool supported = true, bool enabled = true,
                      const QString& message = QString(), const QVariantList& neverAsk = {}) {
    QVariantMap prompt;
    prompt.insert(QStringLiteral("allowed"), false);
    prompt.insert(QStringLiteral("reason"), QStringLiteral("no_candidate"));
    QVariantMap reply;
    reply.insert(QStringLiteral("supported"), supported);
    reply.insert(QStringLiteral("probed"), true);
    reply.insert(QStringLiteral("connected"), true);
    reply.insert(QStringLiteral("enabled"), enabled);
    reply.insert(QStringLiteral("prompt_enabled"), true);
    reply.insert(QStringLiteral("self_device_name"), QStringLiteral("Desktop"));
    reply.insert(QStringLiteral("self_ambiguous"), false);
    reply.insert(QStringLiteral("message"), message);
    reply.insert(QStringLiteral("devices"), devices);
    reply.insert(QStringLiteral("prompt"), prompt);
    reply.insert(QStringLiteral("never_ask_device_ids"), neverAsk);
    return reply;
}

void enableContinuity(StubCoreBridge& bridge) {
    bridge.setCoreConnected(true);
    bridge.setDaemonConnected(true);
    QVariantMap supported;
    supported.insert(QStringLiteral("continuity"), true);
    QVariantMap messages;
    messages.insert(QStringLiteral("continuity"), QString());
    bridge.setCapabilities(true, supported, messages);
}

QObject* openSheetWithReply(StubCoreBridge& bridge, StubAudioController& ctrl,
                            Harness& harness, Host& host, const QVariantMap& reply) {
    QObject* sheet = createPopup(harness, host, QStringLiteral("ContinuitySheet"));
    if (sheet == nullptr) return nullptr;
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("continuity.list"));
    if (call == nullptr) return nullptr;
    bridge.reply(call->requestId, QStringLiteral("continuity.list"), reply);
    QTest::qWait(50);
    Q_UNUSED(ctrl);
    return sheet;
}

} // namespace

class TestM71Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void sheetListsDevicesWithFreshnessAndSelf();
    void sheetShowsLoadingEmptyAndDisabledStates();
    void sheetShowsUnsupportedNotice();
    void sheetShowsDisconnectedState();
    void listErrorShowsRetry();
    void continueAndNeverAskEmitTheirCommands();
    void confirmDialogExplainsReplacement();
    void promptOffersAndDismisses();
    void continuityChipExplainsSkippedTracks();
    void sheetRendersNoInternalIdentity();
};

void TestM71Ui::sheetListsDevicesWithFreshnessAndSelf() {
    StubCoreBridge bridge;
    enableContinuity(bridge);
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QVariantList devices;
    devices.append(deviceRow(QStringLiteral("dev-laptop"), QStringLiteral("Laptop"),
                             QStringLiteral("playing_now"), false, QStringLiteral("Nightfall"), 91000, 42000));
    devices.append(deviceRow(QStringLiteral("dev-tablet"), QStringLiteral("Tablet"),
                             QStringLiteral("playing_stale"), false, QStringLiteral("Slow Light"), 12000,
                             7 * 60 * 1000));
    devices.append(deviceRow(QStringLiteral("dev-desktop"), QStringLiteral("Desktop"),
                             QStringLiteral("paused"), true, QStringLiteral("Intro"), 0, 2 * 60 * 60 * 1000));
    QObject* sheet = openSheetWithReply(bridge, ctrl, harness, host, listReply(devices));
    QVERIFY(sheet != nullptr);
    QQuickItem* content = popupContent(sheet);
    QVERIFY(content != nullptr);

    const QString text = allVisibleText(content);
    QVERIFY2(text.contains(QStringLiteral("Nothing starts playing on another device")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("Laptop")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("Playing now")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("Last reported playing")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("This device")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("Nightfall")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("Track 8 of 12")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("last seen just now")), qPrintable(text));

    // The local row never offers Continue; its own note explains why.
    QQuickItem* selfContinue = findVisualByName(content, QStringLiteral("continuityContinueButton_dev-desktop"));
    QVERIFY(selfContinue != nullptr);
    QVERIFY(!selfContinue->isVisible());
    QVERIFY(text.contains(QStringLiteral("This is the device you're using.")));

    QQuickItem* laptopContinue = findVisualByName(content, QStringLiteral("continuityContinueButton_dev-laptop"));
    QVERIFY(laptopContinue != nullptr);
    QVERIFY(laptopContinue->isVisible());
    QQuickItem* tabletContinue = findVisualByName(content, QStringLiteral("continuityContinueButton_dev-tablet"));
    QVERIFY(tabletContinue != nullptr);
    QVERIFY(tabletContinue->isVisible());

    // Accessibility: the row carries a composed name, and the button names the device.
    QQuickItem* row = findVisualByName(content, QStringLiteral("continuityDeviceRow_dev-laptop"));
    QVERIFY(row != nullptr);
    QVERIFY(!accessibleName(row).isEmpty());
    QVERIFY(accessibleName(laptopContinue).contains(QStringLiteral("Laptop")));

    QVERIFY2(harness.warnings.isEmpty(), qPrintable(QStringLiteral("QML warnings")));
}

void TestM71Ui::sheetShowsLoadingEmptyAndDisabledStates() {
    // Loading and empty: the sheet must never claim "no devices" while the reply is in
    // flight, and it must explain the 30-day window once it is empty.
    {
        StubCoreBridge bridge;
        enableContinuity(bridge);
        StubAudioController ctrl;
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());
        QObject* sheet = createPopup(harness, host, QStringLiteral("ContinuitySheet"));
        QVERIFY(sheet != nullptr);
        QQuickItem* content = popupContent(sheet);
        QVERIFY(content != nullptr);
        QVERIFY(allVisibleText(content).contains(QStringLiteral("Loading your devices")));

        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("continuity.list"));
        QVERIFY(call != nullptr);
        bridge.reply(call->requestId, QStringLiteral("continuity.list"), listReply(QVariantList{}));
        QTest::qWait(50);
        const QString text = allVisibleText(content);
        QVERIFY2(text.contains(QStringLiteral("No other devices yet")), qPrintable(text));
        QVERIFY2(text.contains(QStringLiteral("30 days")), qPrintable(text));
        QVERIFY(!text.contains(QStringLiteral("Loading your devices")));
    }

    // Disabled: the off state explains and offers Settings, without listing devices.
    {
        StubCoreBridge bridge;
        enableContinuity(bridge);
        StubAudioController ctrl;
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());
        QObject* sheet = openSheetWithReply(bridge, ctrl, harness, host,
                                            listReply(QVariantList{}, true, false));
        QVERIFY(sheet != nullptr);
        QQuickItem* content = popupContent(sheet);
        QVERIFY(content != nullptr);
        const QString text = allVisibleText(content);
        QVERIFY2(text.contains(QStringLiteral("Cross-device continuity is off")), qPrintable(text));
        QQuickItem* settingsButton = findVisualByName(content, QStringLiteral("continuityOpenSettingsButton"));
        QVERIFY(settingsButton != nullptr && settingsButton->isVisible());

        // Self-only is explained explicitly.
    }
    {
        StubCoreBridge bridge;
        enableContinuity(bridge);
        StubAudioController ctrl;
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());
        QVariantList devices;
        devices.append(deviceRow(QStringLiteral("dev-desktop"), QStringLiteral("Desktop"),
                                 QStringLiteral("paused"), true, QStringLiteral("Intro"), 0, 60000));
        QObject* sheet = openSheetWithReply(bridge, ctrl, harness, host, listReply(devices));
        QVERIFY(sheet != nullptr);
        const QString text = allVisibleText(popupContent(sheet));
        QVERIFY2(text.contains(QStringLiteral("This is the only device")), qPrintable(text));
    }
}

void TestM71Ui::sheetShowsUnsupportedNotice() {
    StubCoreBridge bridge;
    enableContinuity(bridge);
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QObject* sheet = openSheetWithReply(
        bridge, ctrl, harness, host,
        listReply(QVariantList{}, false, true,
                  QStringLiteral("Cross-device continuity requires peerpolisd 0.55.0 or newer. Update PeerPolis Core to see and continue playback from your other devices.")));
    QVERIFY(sheet != nullptr);
    QQuickItem* content = popupContent(sheet);
    QVERIFY(content != nullptr);
    const QString text = allVisibleText(content);
    QVERIFY2(text.contains(QStringLiteral("0.55.0")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("Update PeerPolis Core")), qPrintable(text));
    QVERIFY(!text.contains(QStringLiteral("No other devices yet")));
}

void TestM71Ui::sheetShowsDisconnectedState() {
    StubCoreBridge bridge;
    bridge.setCoreConnected(true);
    bridge.setDaemonConnected(false);
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QObject* sheet = createPopup(harness, host, QStringLiteral("ContinuitySheet"));
    QVERIFY(sheet != nullptr);
    QQuickItem* content = popupContent(sheet);
    QVERIFY(content != nullptr);
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("continuity.list"));
    QVERIFY(call != nullptr);
    QVariantMap disconnected;
    disconnected.insert(QStringLiteral("supported"), false);
    disconnected.insert(QStringLiteral("probed"), false);
    disconnected.insert(QStringLiteral("connected"), false);
    disconnected.insert(QStringLiteral("enabled"), true);
    disconnected.insert(QStringLiteral("prompt_enabled"), true);
    disconnected.insert(QStringLiteral("self_device_name"), QString());
    disconnected.insert(QStringLiteral("self_ambiguous"), false);
    disconnected.insert(QStringLiteral("message"), QString());
    disconnected.insert(QStringLiteral("devices"), QVariantList{});
    disconnected.insert(QStringLiteral("never_ask_device_ids"), QVariantList{});
    QVariantMap prompt;
    prompt.insert(QStringLiteral("allowed"), false);
    prompt.insert(QStringLiteral("reason"), QStringLiteral("disconnected"));
    disconnected.insert(QStringLiteral("prompt"), prompt);
    bridge.reply(call->requestId, QStringLiteral("continuity.list"), disconnected);
    QTest::qWait(50);
    const QString text = allVisibleText(content);
    QVERIFY2(text.contains(QStringLiteral("Connect to PeerPolis Core")), qPrintable(text));
    QVERIFY2(!text.contains(QStringLiteral("Checking peerpolisd")), qPrintable(text));
}

void TestM71Ui::listErrorShowsRetry() {
    StubCoreBridge bridge;
    enableContinuity(bridge);
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QObject* sheet = createPopup(harness, host, QStringLiteral("ContinuitySheet"));
    QVERIFY(sheet != nullptr);
    QQuickItem* content = popupContent(sheet);
    const StubCoreBridge::Call* first = bridge.lastCallFor(QStringLiteral("continuity.list"));
    QVERIFY(first != nullptr);
    bridge.fail(first->requestId, QStringLiteral("continuity.list"), QStringLiteral("The daemon did not answer in time."));
    QTest::qWait(50);
    QString text = allVisibleText(content);
    QVERIFY2(text.contains(QStringLiteral("Couldn't load your devices")), qPrintable(text));

    QQuickItem* retry = findVisualByName(content, QStringLiteral("continuityRefreshButton"));
    QVERIFY(retry != nullptr);
    QVERIFY(clickItem(retry));
    QTest::qWait(50);
    QCOMPARE(bridge.requestCount(QStringLiteral("continuity.list")), 2);
}

void TestM71Ui::continueAndNeverAskEmitTheirCommands() {
    StubCoreBridge bridge;
    enableContinuity(bridge);
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QVariantList devices;
    devices.append(deviceRow(QStringLiteral("dev-laptop"), QStringLiteral("Laptop"),
                             QStringLiteral("paused"), false, QStringLiteral("Nightfall"), 91000, 60000));
    QObject* sheet = openSheetWithReply(bridge, ctrl, harness, host, listReply(devices));
    QVERIFY(sheet != nullptr);
    QQuickItem* content = popupContent(sheet);
    QVERIFY(content != nullptr);
    QSignalSpy continueSpy(sheet, SIGNAL(continueRequested(QVariant)));

    QQuickItem* continueButton = findVisualByName(content, QStringLiteral("continuityContinueButton_dev-laptop"));
    QVERIFY(continueButton != nullptr);
    QVERIFY(clickItem(continueButton));
    QCOMPARE(continueSpy.count(), 1);
    const QVariant emitted = continueSpy.at(0).at(0).toMap().value(QStringLiteral("device_id"));
    QCOMPARE(emitted.toString(), QStringLiteral("dev-laptop"));

    QQuickItem* neverButton = findVisualByName(content, QStringLiteral("continuityNeverAskButton_dev-laptop"));
    QVERIFY(neverButton != nullptr);
    QVERIFY(clickItem(neverButton));
    QTest::qWait(30);
    const StubCoreBridge::Call* neverCall = bridge.lastCallFor(QStringLiteral("continuity.setNeverAsk"));
    QVERIFY(neverCall != nullptr);
    QCOMPARE(neverCall->params.value(QStringLiteral("device_id")).toString(), QStringLiteral("dev-laptop"));
    QCOMPARE(neverCall->params.value(QStringLiteral("never")).toBool(), true);

    bridge.reply(neverCall->requestId, QStringLiteral("continuity.setNeverAsk"),
                 QVariantMap{{QStringLiteral("never_ask_device_ids"), QVariantList{QStringLiteral("dev-laptop")}}});
    QTest::qWait(30);
    QVERIFY(allVisibleText(content).contains(QStringLiteral("Ask about this device")));
}

void TestM71Ui::confirmDialogExplainsReplacement() {
    StubCoreBridge bridge;
    enableContinuity(bridge);
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QObject* dialog = createPopup(harness, host, QStringLiteral("ContinuityConfirmDialog"));
    QVERIFY(dialog != nullptr);
    QQuickItem* content = popupContent(dialog);
    QVERIFY(content != nullptr);

    QVariantMap device = deviceRow(QStringLiteral("dev-laptop"), QStringLiteral("Laptop"),
                                   QStringLiteral("paused"), false, QStringLiteral("Nightfall"), 91000, 60000);
    QVERIFY(QMetaObject::invokeMethod(dialog, "openFor",
                                      Q_ARG(QVariant, device), Q_ARG(QVariant, true), Q_ARG(QVariant, 3)));
    QTest::qWait(50);
    const QString text = allVisibleText(content);
    QVERIFY2(text.contains(QStringLiteral("Replaces playback and the play-next queue")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("Laptop keeps playing and is not affected")), qPrintable(text));
    QVERIFY(text.contains(QStringLiteral("Cancel")));

    QSignalSpy cancelledSpy(dialog, SIGNAL(cancelled()));
    QQuickItem* cancel = findVisualByName(content, QStringLiteral("continuityConfirmCancel"));
    QVERIFY(clickItem(cancel));
    QCOMPARE(cancelledSpy.count(), 1);

    // A manual-queue-only replacement explains the cleared tracks.
    QVERIFY(QMetaObject::invokeMethod(dialog, "openFor",
                                      Q_ARG(QVariant, device), Q_ARG(QVariant, false), Q_ARG(QVariant, 2)));
    QTest::qWait(50);
    const QString queueText = allVisibleText(content);
    QVERIFY2(queueText.contains(QStringLiteral("Replaces the play-next queue")), qPrintable(queueText));
    QVERIFY2(queueText.contains(QStringLiteral("clears the 2 tracks")), qPrintable(queueText));

    QSignalSpy confirmedSpy(dialog, SIGNAL(confirmed()));
    QQuickItem* confirm = findVisualByName(content, QStringLiteral("continuityConfirmContinue"));
    QVERIFY(clickItem(confirm));
    QCOMPARE(confirmedSpy.count(), 1);
}

void TestM71Ui::promptOffersAndDismisses() {
    StubCoreBridge bridge;
    enableContinuity(bridge);
    StubAudioController ctrl;
    ctrl.sessionRestoreSettled = true;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* prompt = createItem(harness, host, QStringLiteral("ContinuityPrompt"), 900, 120);
    QVERIFY(prompt != nullptr);
    QVERIFY(!prompt->isVisible());

    QVariantMap candidate;
    candidate.insert(QStringLiteral("allowed"), true);
    candidate.insert(QStringLiteral("device_id"), QStringLiteral("dev-laptop"));
    candidate.insert(QStringLiteral("device_name"), QStringLiteral("Laptop"));
    candidate.insert(QStringLiteral("position_ms"), 91000);
    candidate.insert(QStringLiteral("age_ms"), 180000);
    QVariantMap track;
    track.insert(QStringLiteral("title"), QStringLiteral("Nightfall"));
    track.insert(QStringLiteral("artist"), QStringLiteral("Aurora Fields"));
    candidate.insert(QStringLiteral("track"), track);
    QVERIFY(prompt->setProperty("candidate", candidate));
    QTest::qWait(30);

    QVERIFY(prompt->isVisible());
    const QString text = allVisibleText(prompt);
    QVERIFY2(text.contains(QStringLiteral("Continue where you left off on Laptop?")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("paused at 1:31")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("last seen 3 minutes ago")), qPrintable(text));

    QSignalSpy continueSpy(prompt, SIGNAL(continueRequested()));
    QSignalSpy notNowSpy(prompt, SIGNAL(notNowRequested()));
    QSignalSpy neverSpy(prompt, SIGNAL(neverAskRequested()));

    QQuickItem* continueButton = findVisualByName(prompt, QStringLiteral("continuityPromptContinue"));
    QVERIFY(continueButton != nullptr);
    QVERIFY(clickItem(continueButton));
    QCOMPARE(continueSpy.count(), 1);

    QQuickItem* notNow = findVisualByName(prompt, QStringLiteral("continuityPromptNotNow"));
    QVERIFY(clickItem(notNow));
    QCOMPARE(notNowSpy.count(), 1);

    QQuickItem* never = findVisualByName(prompt, QStringLiteral("continuityPromptNever"));
    QVERIFY(clickItem(never));
    QCOMPARE(neverSpy.count(), 1);

    QVERIFY2(harness.warnings.isEmpty(), qPrintable(QStringLiteral("QML warnings")));
}

void TestM71Ui::continuityChipExplainsSkippedTracks() {
    StubCoreBridge bridge;
    enableContinuity(bridge);
    StubAudioController ctrl;
    ctrl.continuityRestored = true;
    ctrl.continuitySourceLabel = QStringLiteral("Laptop");
    ctrl.continuityPositionMs = 91000;
    ctrl.continuitySkippedCount = 2;
    ctrl.hasCurrentTrack = true;
    QVariantMap track;
    track.insert(QStringLiteral("title"), QStringLiteral("Nightfall"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Aurora Fields"));
    track.insert(QStringLiteral("track_key"), QStringLiteral("mbid-nightfall"));
    track.insert(QStringLiteral("duration_ms"), 214000);
    ctrl.currentTrack = track;
    ctrl.currentTrackKey = QStringLiteral("mbid-nightfall");
    ctrl.paused = true;
    ctrl.positionMs = 91000;
    ctrl.durationMs = 214000;

    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* bar = createItem(harness, host, QStringLiteral("PlayerBar"), 1180, 120);
    QVERIFY(bar != nullptr);
    QTest::qWait(60);
    const QString text = allVisibleText(bar);
    QVERIFY2(text.contains(QStringLiteral("Continued from Laptop · paused at 1:31 · 2 tracks skipped")), qPrintable(text));

    QQuickItem* chip = findVisualByName(bar, QStringLiteral("playerContinuityChip"));
    QVERIFY(chip != nullptr);
    QVERIFY(chip->isVisible());
    QVERIFY(!accessibleName(chip).isEmpty());
}

void TestM71Ui::sheetRendersNoInternalIdentity() {
    StubCoreBridge bridge;
    enableContinuity(bridge);
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QVariantList devices;
    devices.append(deviceRow(QStringLiteral("dev-laptop"), QStringLiteral("Laptop"),
                             QStringLiteral("paused"), false, QStringLiteral("Nightfall"), 91000, 60000));
    QObject* sheet = openSheetWithReply(bridge, ctrl, harness, host, listReply(devices));
    QVERIFY(sheet != nullptr);
    QQuickItem* content = popupContent(sheet);
    QVERIFY(content != nullptr);
    const QString text = allVisibleText(content);
    for (const QString& secret : {QStringLiteral("dev-laptop"), QStringLiteral("sha256:"),
                                  QStringLiteral("group_"), QStringLiteral("/home/"),
                                  QStringLiteral("://")}) {
        QVERIFY2(!text.contains(secret), qPrintable(QStringLiteral("leaked %1: %2").arg(secret, text)));
    }
    // Accessibility names are user copy too: they must not embed the device id.
    for (QQuickItem* item : allItems(content)) {
        const QString name = accessibleName(item);
        QVERIFY2(!name.contains(QStringLiteral("dev-laptop")), qPrintable(name));
    }
}

QTEST_MAIN(TestM71Ui)
#include "test_m71_ui.moc"
