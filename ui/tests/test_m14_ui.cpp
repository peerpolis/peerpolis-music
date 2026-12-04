// UI Milestone 14 offscreen tests: trackers settings card, row component, help
// catalog, Sources usage chip and Settings placement.
//
// The tests use the deterministic stub bridge, drive callCompleted replies and
// coreEvent pushes, and assert zero QML warnings.
#include "stub_core_bridge.h"

#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QGuiApplication>
#include <QPointF>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

class Harness;

void collect(QQuickItem* root, const QString& name, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collect(child, name, out);
}

QList<QQuickItem*> findItems(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collect(root, name, out);
    return out;
}

QQuickItem* findFirst(QQuickItem* root, const QString& name) {
    const QList<QQuickItem*> items = findItems(root, name);
    return items.isEmpty() ? nullptr : items.first();
}

QStringList renderedTexts(QQuickItem* root) {
    QStringList out;
    if (root == nullptr) return out;
    if (root->metaObject()->indexOfProperty("text") >= 0) {
        const QString text = root->property("text").toString();
        if (!text.isEmpty()) out.append(text);
    }
    for (QQuickItem* child : root->childItems()) out.append(renderedTexts(child));
    return out;
}

QQuickItem* itemWithText(QQuickItem* root, const QString& wanted) {
    if (root == nullptr) return nullptr;
    if (root->metaObject()->indexOfProperty("text") >= 0
        && root->property("text").toString() == wanted) {
        return root;
    }
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* found = itemWithText(child, wanted)) return found;
    }
    return nullptr;
}

void verifyNoWarnings(const QList<QQmlError>& warnings) {
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

QVariantMap makeRecord(const QString& id, const QString& origin, bool isPrivate, bool isLocal,
                       bool discovered, bool enabled, int seen = 0, qint64 lastSeen = 0,
                       const QString& boundHash = QString()) {
    QVariantMap record;
    record.insert(QStringLiteral("id"), id);
    record.insert(QStringLiteral("display_url"),
                  isPrivate ? QStringLiteral("[private tracker]")
                            : (isLocal ? QStringLiteral("udp://192.168.1.10:6969/announce")
                                       : QStringLiteral("https://tracker.example/announce")));
    if (!isPrivate && !isLocal) {
        record.insert(QStringLiteral("url"), QStringLiteral("https://tracker.example/announce"));
    }
    record.insert(QStringLiteral("scheme"), isLocal ? QStringLiteral("udp") : QStringLiteral("https"));
    record.insert(QStringLiteral("host"),
                  isPrivate ? QStringLiteral("[private tracker]")
                            : (isLocal ? QStringLiteral("192.168.1.10") : QStringLiteral("tracker.example")));
    record.insert(QStringLiteral("host_scope"), isLocal ? QStringLiteral("private") : QStringLiteral("public"));
    record.insert(QStringLiteral("local"), isLocal);
    record.insert(QStringLiteral("origin"), origin);
    record.insert(QStringLiteral("private"), isPrivate);
    record.insert(QStringLiteral("discovered"), discovered);
    record.insert(QStringLiteral("enabled"), enabled);
    if (!boundHash.isEmpty()) record.insert(QStringLiteral("bound_infohash"), boundHash);
    record.insert(QStringLiteral("seen_count"), seen);
    record.insert(QStringLiteral("first_seen_at_unix"), lastSeen + 10);
    record.insert(QStringLiteral("last_seen_at_unix"), lastSeen);
    return record;
}

QVariantMap makeCounts(int total, int enabled, int privateCount, int localCount,
                       int discovered, int discoveredOpenDisabled = 0) {
    QVariantMap counts;
    counts.insert(QStringLiteral("total"), total);
    counts.insert(QStringLiteral("enabled"), enabled);
    counts.insert(QStringLiteral("private"), privateCount);
    counts.insert(QStringLiteral("local"), localCount);
    counts.insert(QStringLiteral("discovered"), discovered);
    counts.insert(QStringLiteral("discovered_open"), discovered);
    counts.insert(QStringLiteral("discovered_open_enabled"), 0);
    counts.insert(QStringLiteral("discovered_open_disabled"), discoveredOpenDisabled);
    counts.insert(QStringLiteral("max_records"), 256);
    counts.insert(QStringLiteral("max_enabled"), 32);
    return counts;
}

QVariantMap makeList(const QVariantList& rows, const QVariantMap& counts,
                     bool managed = true, bool autoEnable = false) {
    QVariantMap settings;
    settings.insert(QStringLiteral("use_managed_trackers"), managed);
    settings.insert(QStringLiteral("auto_enable_discovered"), autoEnable);
    QVariantMap payload;
    payload.insert(QStringLiteral("trackers"), rows);
    payload.insert(QStringLiteral("counts"), counts);
    payload.insert(QStringLiteral("settings"), settings);
    return payload;
}

QVariantMap makeUsage(bool managed = true, const QString& mode = QStringLiteral("active"),
                      const QString& inspect = QStringLiteral("supported"),
                      int enabledOpen = 0, int total = 0, int privateCount = 0,
                      int localCount = 0) {
    QVariantMap payload;
    payload.insert(QStringLiteral("enabled_open"), enabledOpen);
    payload.insert(QStringLiteral("total"), total);
    payload.insert(QStringLiteral("private"), privateCount);
    payload.insert(QStringLiteral("local"), localCount);
    payload.insert(QStringLiteral("discovered"), 0);
    payload.insert(QStringLiteral("use_managed_trackers"), managed);
    payload.insert(QStringLiteral("auto_enable_discovered"), false);
    payload.insert(QStringLiteral("enabled_limit"), 32);
    payload.insert(QStringLiteral("inspect_learning"), inspect);
    payload.insert(QStringLiteral("injection_mode"), mode);
    payload.insert(QStringLiteral("injection_reason"),
                   mode == QStringLiteral("gated") ? QStringLiteral("group_isolation") : QString());
    return payload;
}

class Harness {
public:
    Harness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }
    void expose(QObject* bridge, QObject* ctrl) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), ctrl);
    }
    std::unique_ptr<QQmlComponent> comp(const QString& name) {
        auto c = std::make_unique<QQmlComponent>(&engine);
        c->loadFromModule(QStringLiteral("PeerPolis.Music"), name);
        return c;
    }
    QObject* singleton(const QString& typeName) {
        return engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"), typeName);
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host() {
        window.resize(1000, 1600);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    void attach(QQuickItem* item) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(1000, 1600));
    }
    QQuickWindow window;
};

QQuickItem* createView(Harness& harness, Host& host, const QString& name) {
    auto component = harness.comp(name);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << name << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item) host.attach(item);
    return item;
}

QStringList toastMessages(Harness& harness) {
    QStringList out;
    QObject* service = harness.singleton(QStringLiteral("ToastService"));
    if (!service) return out;
    const QVariantList list = service->property("toasts").toList();
    for (const QVariant& item : list) {
        out.append(item.toMap().value(QStringLiteral("message")).toString());
    }
    return out;
}

bool hasToast(Harness& harness, const QString& needle) {
    for (const QString& message : toastMessages(harness)) {
        if (message.contains(needle)) return true;
    }
    return false;
}

bool replyLast(StubCoreBridge& bridge, const QString& method, const QVariantMap& data) {
    const StubCoreBridge::Call* call = bridge.lastCallFor(method);
    if (call == nullptr) return false;
    const QString requestId = call->requestId;
    bridge.reply(requestId, method, data);
    QTest::qWait(20);
    return true;
}

bool failLast(StubCoreBridge& bridge, const QString& method, const QString& error) {
    const StubCoreBridge::Call* call = bridge.lastCallFor(method);
    if (call == nullptr) return false;
    const QString requestId = call->requestId;
    bridge.fail(requestId, method, error);
    QTest::qWait(20);
    return true;
}

// Replies to the currently pending trackers.list / trackers.usage pair.
bool settleSection(StubCoreBridge& bridge, const QVariantMap& list, const QVariantMap& usage) {
    const StubCoreBridge::Call* listCall = bridge.lastCallFor(QStringLiteral("trackers.list"));
    const StubCoreBridge::Call* usageCall = bridge.lastCallFor(QStringLiteral("trackers.usage"));
    if (listCall == nullptr || usageCall == nullptr) return false;
    const QString listId = listCall->requestId;
    const QString usageId = usageCall->requestId;
    bridge.reply(listId, QStringLiteral("trackers.list"), list);
    bridge.reply(usageId, QStringLiteral("trackers.usage"), usage);
    QTest::qWait(20);
    return true;
}

// Replies to the newest trackers.usage request (SourcesPanel keeps only one).
bool settleUsage(StubCoreBridge& bridge, const QVariantMap& usage) {
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("trackers.usage"));
    if (call == nullptr) return false;
    const QString requestId = call->requestId;
    bridge.reply(requestId, QStringLiteral("trackers.usage"), usage);
    QTest::qWait(20);
    return true;
}

} // namespace

class TestM14Ui : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void allComponentsLoad();
    void listRowsRenderStates();
    void addTrackerFlow();
    void addTrackerError();
    void toggleAndRemoveFlow();
    void copyTrackerFlow();
    void scanAndEnableAllFlow();
    void importPasteFlow();
    void privateFilterFlow();
    void trackersUpdatedEventReloads();
    void injectionGatedState();
    void oldDaemonCompatibilityState();
    void disconnectedAndEmptyStates();
    void offlineModeNote();
    void sourcesChipStates();
    void settingsPlacement();
};

void TestM14Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM14Ui::allComponentsLoad() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    const QStringList components = {
        QStringLiteral("TrackerRow"), QStringLiteral("TrackerSettingsSection"),
        QStringLiteral("SourcesPanel"), QStringLiteral("SettingsView"),
        QStringLiteral("HelpText"), QStringLiteral("CapabilityNotice"),
        QStringLiteral("HoverToolTip"),
    };
    for (const QString& name : components) {
        auto component = harness.comp(name);
        QVERIFY2(component->status() == QQmlComponent::Ready,
                 qPrintable(QStringLiteral("%1: %2").arg(name, component->errorString())));
        QObject* object = component->create(harness.engine.rootContext());
        QVERIFY2(object != nullptr, qPrintable(name));
        if (auto* item = qobject_cast<QQuickItem*>(object)) host.attach(item);
        QScopedPointer<QObject> guard(object);
        QTest::qWait(5);
    }
    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::listRowsRenderStates() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);

    const QVariantList rows = {
        makeRecord(QStringLiteral("id-manual"), QStringLiteral("manual"), false, false, false, true, 0, 0),
        makeRecord(QStringLiteral("id-learned"), QStringLiteral("magnet"), false, false, true, false, 3, 1700000000),
        makeRecord(QStringLiteral("id-private"), QStringLiteral("inspect"), true, false, false, false, 1,
                   1700000100, QStringLiteral("abcdef1234567890")),
        makeRecord(QStringLiteral("id-local"), QStringLiteral("magnet"), false, true, true, false, 2, 1700000200),
    };
    QVERIFY(settleSection(bridge, makeList(rows, makeCounts(4, 1, 1, 1, 2, 1)),
                          makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 1, 4, 1, 1)));
    QTest::qWait(20);

    // Initial load was coalesced: exactly one list/usage pair was issued.
    QCOMPARE(bridge.requestCount(QStringLiteral("trackers.list")), 1);
    QCOMPARE(bridge.requestCount(QStringLiteral("trackers.usage")), 1);

    const QList<QQuickItem*> trackerRows = findItems(view, QStringLiteral("trackerRow"));
    QCOMPARE(trackerRows.size(), 4);

    QQuickItem* manualRow = trackerRows.at(0);
    QVERIFY(renderedTexts(manualRow).contains(QStringLiteral("MANUAL")));
    QQuickItem* manualSwitch = findFirst(manualRow, QStringLiteral("trackerRowSwitch"));
    QVERIFY(manualSwitch != nullptr);
    QCOMPARE(manualSwitch->property("visible").toBool(), true);
    QCOMPARE(manualSwitch->property("checked").toBool(), true);
    QQuickItem* manualCopy = findFirst(manualRow, QStringLiteral("trackerRowCopy"));
    QVERIFY(manualCopy != nullptr);
    QCOMPARE(manualCopy->property("visible").toBool(), true);

    QQuickItem* learnedRow = trackerRows.at(1);
    QVERIFY(renderedTexts(learnedRow).contains(QStringLiteral("MAGNET")));
    QVERIFY(renderedTexts(learnedRow).contains(QStringLiteral("LEARNED")));
    QQuickItem* learnedSwitch = findFirst(learnedRow, QStringLiteral("trackerRowSwitch"));
    QVERIFY(learnedSwitch != nullptr);
    QCOMPARE(learnedSwitch->property("checked").toBool(), false);
    QQuickItem* learnedSubline = findFirst(learnedRow, QStringLiteral("trackerRowSubline"));
    QVERIFY(learnedSubline != nullptr);
    QVERIFY(learnedSubline->property("text").toString().contains(QStringLiteral("seen 3×")));

    QQuickItem* privateRow = trackerRows.at(2);
    QVERIFY(renderedTexts(privateRow).contains(QStringLiteral("PRIVATE")));
    QVERIFY(findFirst(privateRow, QStringLiteral("trackerRowSwitch"))->property("visible").toBool() == false);
    QVERIFY(findFirst(privateRow, QStringLiteral("trackerRowCopy"))->property("visible").toBool() == false);
    QCOMPARE(findFirst(privateRow, QStringLiteral("trackerRowLockedLabel"))->property("visible").toBool(), true);
    QQuickItem* privateTooltip = findFirst(privateRow, QStringLiteral("trackerRowLockedTooltip"));
    QVERIFY(privateTooltip != nullptr);
    QVERIFY(privateTooltip->property("text").toString().contains(QStringLiteral("Private trackers are never injected")));
    QQuickItem* privateSubline = findFirst(privateRow, QStringLiteral("trackerRowSubline"));
    QVERIFY(privateSubline != nullptr);
    QVERIFY(privateSubline->property("text").toString().contains(QStringLiteral("bound to abcdef12")));
    QCOMPARE(findFirst(privateRow, QStringLiteral("trackerRowPrivateNote"))->property("visible").toBool(), true);

    QQuickItem* localRow = trackerRows.at(3);
    QVERIFY(renderedTexts(localRow).contains(QStringLiteral("LOCAL")));
    QVERIFY(findFirst(localRow, QStringLiteral("trackerRowSwitch"))->property("visible").toBool() == false);
    QVERIFY(findFirst(localRow, QStringLiteral("trackerRowCopy"))->property("visible").toBool() == false);
    QCOMPARE(findFirst(localRow, QStringLiteral("trackerRowLockedLabel"))->property("visible").toBool(), true);
    QQuickItem* localTooltip = findFirst(localRow, QStringLiteral("trackerRowLockedTooltip"));
    QVERIFY(localTooltip != nullptr);
    QVERIFY(localTooltip->property("text").toString().contains(QStringLiteral("Local-network")));

    QQuickItem* countsLabel = findFirst(view, QStringLiteral("trackerCountsLabel"));
    QVERIFY(countsLabel != nullptr);
    const QString countsText = countsLabel->property("text").toString();
    QVERIFY(countsText.contains(QStringLiteral("1 enabled")));
    QVERIFY(countsText.contains(QStringLiteral("2 learned")));
    QVERIFY(countsText.contains(QStringLiteral("1 private")));
    QVERIFY(countsText.contains(QStringLiteral("1 local")));
    QVERIFY(countsText.contains(QStringLiteral("limit 32")));

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::addTrackerFlow() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)), makeUsage()));

    view->setProperty("addText", QStringLiteral("https://tracker.example/announce"));
    QVERIFY(QMetaObject::invokeMethod(view, "addTracker"));
    const StubCoreBridge::Call* addCall = bridge.lastCallFor(QStringLiteral("trackers.add"));
    QVERIFY(addCall != nullptr);
    QCOMPARE(addCall->params.value(QStringLiteral("url")).toString(),
             QStringLiteral("https://tracker.example/announce"));
    QCOMPARE(addCall->params.value(QStringLiteral("enabled")).toBool(), true);

    const QVariantList addedRows = { makeRecord(QStringLiteral("id-new"), QStringLiteral("manual"),
                                                false, false, false, true, 0, 0) };
    QVariantMap addReply;
    addReply.insert(QStringLiteral("created"), true);
    addReply.insert(QStringLiteral("enabled"), true);
    addReply.insert(QStringLiteral("cap_reached"), false);
    addReply.insert(QStringLiteral("counts"), makeCounts(1, 1, 0, 0, 0));
    QVERIFY(replyLast(bridge, QStringLiteral("trackers.add"), addReply));
    QVERIFY(settleSection(bridge, makeList(addedRows, makeCounts(1, 1, 0, 0, 0)), makeUsage(true, QStringLiteral("active"),
                                                                                             QStringLiteral("supported"), 1, 1)));

    QCOMPARE(view->property("addText").toString(), QString());
    QCOMPARE(view->property("addError").toString(), QString());
    QCOMPARE(findItems(view, QStringLiteral("trackerRow")).size(), 1);
    QVERIFY(hasToast(harness, QStringLiteral("Tracker added.")));

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::addTrackerError() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)), makeUsage()));

    view->setProperty("addText", QStringLiteral("https://tracker.example/SUPERSECRET"));
    QVERIFY(QMetaObject::invokeMethod(view, "addTracker"));
    QVERIFY(failLast(bridge, QStringLiteral("trackers.add"), QStringLiteral("That tracker URL is not valid.")));
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)), makeUsage()));

    QQuickItem* errorLabel = findFirst(view, QStringLiteral("trackerAddError"));
    QVERIFY(errorLabel != nullptr);
    QCOMPARE(errorLabel->property("visible").toBool(), true);
    QCOMPARE(errorLabel->property("text").toString(), QStringLiteral("That tracker URL is not valid."));
    QVERIFY(!errorLabel->property("text").toString().contains(QStringLiteral("SUPERSECRET")));

    // Empty input is rejected inline and never reaches the core.
    const int addCalls = bridge.requestCount(QStringLiteral("trackers.add"));
    view->setProperty("addText", QString());
    QVERIFY(QMetaObject::invokeMethod(view, "addTracker"));
    QCOMPARE(bridge.requestCount(QStringLiteral("trackers.add")), addCalls);
    QVERIFY(findFirst(view, QStringLiteral("trackerAddError"))->property("text").toString()
                .contains(QStringLiteral("Enter a tracker URL")));

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::toggleAndRemoveFlow() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);

    const QVariantList rows = {
        makeRecord(QStringLiteral("id-manual"), QStringLiteral("manual"), false, false, false, true, 1, 1700000000),
        makeRecord(QStringLiteral("id-learned"), QStringLiteral("magnet"), false, false, true, false, 2, 1700000050),
    };
    QVERIFY(settleSection(bridge, makeList(rows, makeCounts(2, 1, 0, 0, 2, 1)),
                          makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 1, 2)));

    QList<QQuickItem*> trackerRows = findItems(view, QStringLiteral("trackerRow"));
    QCOMPARE(trackerRows.size(), 2);
    QVERIFY(QMetaObject::invokeMethod(trackerRows.at(0), "toggleRequested",
                                      Q_ARG(QString, QStringLiteral("id-manual")), Q_ARG(bool, false)));
    QTest::qWait(10);
    const StubCoreBridge::Call* toggleCall = bridge.lastCallFor(QStringLiteral("trackers.toggle"));
    QVERIFY(toggleCall != nullptr);
    QCOMPARE(toggleCall->params.value(QStringLiteral("id")).toString(), QStringLiteral("id-manual"));
    QCOMPARE(toggleCall->params.value(QStringLiteral("enabled")).toBool(), false);

    QVariantMap toggleReply;
    toggleReply.insert(QStringLiteral("tracker"), makeRecord(QStringLiteral("id-manual"), QStringLiteral("manual"),
                                                             false, false, false, false, 1, 1700000000));
    toggleReply.insert(QStringLiteral("counts"), makeCounts(2, 0, 0, 0, 2, 1));
    QVERIFY(replyLast(bridge, QStringLiteral("trackers.toggle"), toggleReply));
    const QVariantList updatedRows = {
        makeRecord(QStringLiteral("id-manual"), QStringLiteral("manual"), false, false, false, false, 1, 1700000000),
        makeRecord(QStringLiteral("id-learned"), QStringLiteral("magnet"), false, false, true, false, 2, 1700000050),
    };
    QVERIFY(settleSection(bridge, makeList(updatedRows, makeCounts(2, 0, 0, 0, 2, 1)), makeUsage()));
    trackerRows = findItems(view, QStringLiteral("trackerRow"));
    QCOMPARE(trackerRows.size(), 2);
    QCOMPARE(findFirst(trackerRows.at(0), QStringLiteral("trackerRowSwitch"))->property("checked").toBool(), false);
    QVERIFY(findFirst(view, QStringLiteral("trackerCountsLabel"))->property("text").toString()
                .contains(QStringLiteral("0 enabled")));

    // Toggle failure shows the fixed toast and keeps no local state.
    QVERIFY(QMetaObject::invokeMethod(trackerRows.at(1), "toggleRequested",
                                      Q_ARG(QString, QStringLiteral("id-learned")), Q_ARG(bool, true)));
    QTest::qWait(10);
    QVERIFY(failLast(bridge, QStringLiteral("trackers.toggle"),
                     QStringLiteral("This tracker is private and cannot be enabled or copied.")));
    QVERIFY(hasToast(harness, QStringLiteral("The tracker could not be updated.")));
    QVERIFY(settleSection(bridge, makeList(updatedRows, makeCounts(2, 0, 0, 0, 2, 1)), makeUsage()));

    // Remove through the row signal.
    trackerRows = findItems(view, QStringLiteral("trackerRow"));
    QVERIFY(QMetaObject::invokeMethod(trackerRows.at(0), "removeRequested",
                                      Q_ARG(QString, QStringLiteral("id-manual"))));
    QTest::qWait(10);
    const StubCoreBridge::Call* removeCall = bridge.lastCallFor(QStringLiteral("trackers.remove"));
    QVERIFY(removeCall != nullptr);
    QCOMPARE(removeCall->params.value(QStringLiteral("id")).toString(), QStringLiteral("id-manual"));
    QVariantMap removeReply;
    removeReply.insert(QStringLiteral("removed"), true);
    removeReply.insert(QStringLiteral("id"), QStringLiteral("id-manual"));
    removeReply.insert(QStringLiteral("counts"), makeCounts(1, 0, 0, 0, 2, 1));
    QVERIFY(replyLast(bridge, QStringLiteral("trackers.remove"), removeReply));
    QVERIFY(settleSection(bridge, makeList({ makeRecord(QStringLiteral("id-learned"), QStringLiteral("magnet"),
                                                        false, false, true, false, 2, 1700000050) },
                                           makeCounts(1, 0, 0, 0, 2, 1)),
                          makeUsage()));
    QCOMPARE(findItems(view, QStringLiteral("trackerRow")).size(), 1);
    QVERIFY(hasToast(harness, QStringLiteral("Tracker removed.")));

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::copyTrackerFlow() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    const QVariantList rows = { makeRecord(QStringLiteral("id-public"), QStringLiteral("manual"),
                                           false, false, false, true, 0, 0) };
    QVERIFY(settleSection(bridge, makeList(rows, makeCounts(1, 1, 0, 0, 0)), makeUsage()));

    QList<QQuickItem*> trackerRows = findItems(view, QStringLiteral("trackerRow"));
    QCOMPARE(trackerRows.size(), 1);
    QVERIFY(QMetaObject::invokeMethod(trackerRows.at(0), "copyRequested",
                                      Q_ARG(QString, QStringLiteral("id-public"))));
    QTest::qWait(10);
    const StubCoreBridge::Call* copyCall = bridge.lastCallFor(QStringLiteral("clipboard.tracker"));
    QVERIFY(copyCall != nullptr);
    QCOMPARE(copyCall->params.value(QStringLiteral("id")).toString(), QStringLiteral("id-public"));

    QVariantMap copyReply;
    copyReply.insert(QStringLiteral("text"), QStringLiteral("https://tracker.example/announce"));
    copyReply.insert(QStringLiteral("label"), QStringLiteral("tracker URL"));
    QVERIFY(replyLast(bridge, QStringLiteral("clipboard.tracker"), copyReply));
    QCOMPARE(bridge.clipboardWrites.size(), 1);
    QCOMPARE(bridge.clipboardWrites.first(), QStringLiteral("https://tracker.example/announce"));
    QVERIFY(hasToast(harness, QStringLiteral("Copied tracker URL.")));

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::scanAndEnableAllFlow() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(2, 0, 1, 1, 2, 2)),
                          makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 0, 2, 1, 1)));

    // Before scanning, learned-but-disabled rows lead with the review hint.
    QQuickItem* summary = findFirst(view, QStringLiteral("trackerScanSummary"));
    QVERIFY(summary != nullptr);
    QCOMPARE(summary->property("visible").toBool(), true);
    QVERIFY(summary->property("text").toString().contains(QStringLiteral("Review 2 learned trackers.")));
    QCOMPARE(findFirst(view, QStringLiteral("trackerEnableAllButton"))->property("visible").toBool(), false);

    QVERIFY(QMetaObject::invokeMethod(view, "scan"));
    const StubCoreBridge::Call* scanCall = bridge.lastCallFor(QStringLiteral("trackers.scan"));
    QVERIFY(scanCall != nullptr);
    QVariantMap scanReply;
    scanReply.insert(QStringLiteral("found"), 2);
    scanReply.insert(QStringLiteral("new"), 2);
    scanReply.insert(QStringLiteral("already_enabled"), 0);
    scanReply.insert(QStringLiteral("private"), 1);
    scanReply.insert(QStringLiteral("local"), 1);
    scanReply.insert(QStringLiteral("total"), 3);
    scanReply.insert(QStringLiteral("last_scan_at_unix"), 1700000000);
    scanReply.insert(QStringLiteral("scanned_at_unix"), 1700000100);
    QVERIFY(replyLast(bridge, QStringLiteral("trackers.scan"), scanReply));

    QCOMPARE(findFirst(view, QStringLiteral("trackerScanSummary"))->property("text").toString(),
             QStringLiteral("Found 2 public open trackers (2 new). 0 already enabled • 1 private • 1 local."));
    QCOMPARE(findFirst(view, QStringLiteral("trackerEnableAllButton"))->property("visible").toBool(), true);
    QCOMPARE(findFirst(view, QStringLiteral("trackerEnableAllNote"))->property("visible").toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(view, "enableAll"));
    const StubCoreBridge::Call* enableAllCall = bridge.lastCallFor(QStringLiteral("trackers.enableAll"));
    QVERIFY(enableAllCall != nullptr);
    QCOMPARE(enableAllCall->params.value(QStringLiteral("scope")).toString(), QStringLiteral("discovered_open"));
    QVariantMap enableAllReply;
    enableAllReply.insert(QStringLiteral("enabled"), 2);
    enableAllReply.insert(QStringLiteral("already_enabled"), 0);
    enableAllReply.insert(QStringLiteral("local_skipped"), 1);
    enableAllReply.insert(QStringLiteral("cap_reached"), true);
    enableAllReply.insert(QStringLiteral("counts"), makeCounts(3, 2, 1, 1, 2));
    QVERIFY(replyLast(bridge, QStringLiteral("trackers.enableAll"), enableAllReply));
    QVERIFY(hasToast(harness, QStringLiteral("The 32-tracker limit was reached.")));
    const QVariantList openRows = {
        makeRecord(QStringLiteral("id-open-1"), QStringLiteral("magnet"), false, false, false, true, 1, 1700000000),
        makeRecord(QStringLiteral("id-open-2"), QStringLiteral("magnet"), false, false, false, true, 1, 1700000001),
    };
    QVERIFY(settleSection(bridge, makeList(openRows, makeCounts(3, 2, 1, 1, 2)),
                          makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 2, 3, 1, 1)));

    // A second scan with nothing unreviewed hides "Enable All".
    QVERIFY(QMetaObject::invokeMethod(view, "scan"));
    QVariantMap emptyScan;
    emptyScan.insert(QStringLiteral("found"), 0);
    emptyScan.insert(QStringLiteral("new"), 0);
    emptyScan.insert(QStringLiteral("already_enabled"), 2);
    emptyScan.insert(QStringLiteral("private"), 1);
    emptyScan.insert(QStringLiteral("local"), 1);
    emptyScan.insert(QStringLiteral("total"), 3);
    QVERIFY(replyLast(bridge, QStringLiteral("trackers.scan"), emptyScan));
    QCOMPARE(findFirst(view, QStringLiteral("trackerScanSummary"))->property("text").toString(),
             QStringLiteral("No unreviewed open trackers found. 2 already enabled."));
    QCOMPARE(findFirst(view, QStringLiteral("trackerEnableAllButton"))->property("visible").toBool(), false);
    QVERIFY(hasToast(harness, QStringLiteral("No new trackers found.")));

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::importPasteFlow() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)), makeUsage()));

    view->setProperty("importOpen", true);
    QTest::qWait(10);
    QQuickItem* panel = findFirst(view, QStringLiteral("trackerImportPanel"));
    QVERIFY(panel != nullptr);
    QCOMPARE(panel->property("visible").toBool(), true);

    const QString pasted = QStringLiteral("https://tracker.example/announce\nmagnet:?xt=urn:btih:abc");
    view->setProperty("importDraft", pasted);
    QVERIFY(QMetaObject::invokeMethod(view, "importText"));
    const StubCoreBridge::Call* importCall = bridge.lastCallFor(QStringLiteral("trackers.import"));
    QVERIFY(importCall != nullptr);
    QCOMPARE(importCall->params.value(QStringLiteral("text")).toString(), pasted);
    QCOMPARE(importCall->params.value(QStringLiteral("enabled")).toBool(), true);

    QVariantMap importReply;
    importReply.insert(QStringLiteral("imported"), 1);
    importReply.insert(QStringLiteral("duplicates"), 1);
    importReply.insert(QStringLiteral("private_skipped"), 1);
    importReply.insert(QStringLiteral("local_skipped"), 0);
    importReply.insert(QStringLiteral("invalid_skipped"), 0);
    importReply.insert(QStringLiteral("disabled_by_cap"), 0);
    importReply.insert(QStringLiteral("record_cap_reached"), 0);
    importReply.insert(QStringLiteral("counts"), makeCounts(1, 1, 0, 0, 0));
    QVERIFY(replyLast(bridge, QStringLiteral("trackers.import"), importReply));
    QCOMPARE(findFirst(view, QStringLiteral("trackerImportSummary"))->property("text").toString(),
             QStringLiteral("Imported 1 trackers. 1 duplicates skipped, 1 private skipped, 0 local skipped, 0 invalid."));
    QVERIFY(hasToast(harness, QStringLiteral("Imported 1 trackers.")));
    QVERIFY(settleSection(bridge, makeList({ makeRecord(QStringLiteral("id-imported"), QStringLiteral("import"),
                                                        false, false, false, true, 0, 0) },
                                           makeCounts(1, 1, 0, 0, 0)),
                          makeUsage()));

    // Empty import is rejected in the UI without calling the core.
    const int importCalls = bridge.requestCount(QStringLiteral("trackers.import"));
    view->setProperty("importDraft", QString());
    QVERIFY(QMetaObject::invokeMethod(view, "importText"));
    QCOMPARE(bridge.requestCount(QStringLiteral("trackers.import")), importCalls);
    QVERIFY(findFirst(view, QStringLiteral("trackerImportSummary"))->property("text").toString()
                .contains(QStringLiteral("Paste at least one tracker URL")));

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::privateFilterFlow() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    const QVariantList openRows = { makeRecord(QStringLiteral("id-open"), QStringLiteral("manual"),
                                               false, false, false, true, 0, 0) };
    QVERIFY(settleSection(bridge, makeList(openRows, makeCounts(3, 1, 2, 0, 0)),
                          makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 1, 3, 2)));

    QQuickItem* filter = findFirst(view, QStringLiteral("trackerPrivateFilter"));
    QVERIFY(filter != nullptr);
    QCOMPARE(filter->property("visible").toBool(), true);
    QVERIFY(filter->property("text").toString().contains(QStringLiteral("(2)")));

    QVERIFY(QMetaObject::invokeMethod(view, "setPrivateFilter", Q_ARG(QVariant, true)));
    const StubCoreBridge::Call* listCall = bridge.lastCallFor(QStringLiteral("trackers.list"));
    QVERIFY(listCall != nullptr);
    QCOMPARE(listCall->params.value(QStringLiteral("include_private")).toBool(), true);

    const QVariantList withPrivate = {
        openRows.first(),
        makeRecord(QStringLiteral("id-private-a"), QStringLiteral("inspect"), true, false, false, false, 1,
                   1700000000, QStringLiteral("deadbeef00112233")),
        makeRecord(QStringLiteral("id-private-b"), QStringLiteral("inspect"), true, false, false, false, 1,
                   1700000001, QStringLiteral("cafebabe44556677")),
    };
    QVERIFY(settleSection(bridge, makeList(withPrivate, makeCounts(3, 1, 2, 0, 0)),
                          makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 1, 3, 2)));
    QCOMPARE(findItems(view, QStringLiteral("trackerRow")).size(), 3);
    QCOMPARE(findFirst(view, QStringLiteral("trackerPrivateFilter"))->property("checked").toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(view, "setPrivateFilter", Q_ARG(QVariant, false)));
    QCOMPARE(bridge.lastCallFor(QStringLiteral("trackers.list"))->params.value(QStringLiteral("include_private")).toBool(),
             false);
    QVERIFY(settleSection(bridge, makeList(openRows, makeCounts(3, 1, 2, 0, 0)),
                          makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 1, 3, 2)));
    QCOMPARE(findItems(view, QStringLiteral("trackerRow")).size(), 1);

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::trackersUpdatedEventReloads() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)), makeUsage()));

    const int before = bridge.requestCount(QStringLiteral("trackers.list"));
    bridge.emitCoreEvent(QStringLiteral("trackers.updated"),
                         QStringLiteral("{\"action\":\"add\",\"added\":1}"));
    QTest::qWait(20);
    QCOMPARE(bridge.requestCount(QStringLiteral("trackers.list")), before + 1);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)), makeUsage()));

    // Hidden while not visible: the reload is deferred to the next load().
    view->setVisible(false);
    const int hiddenBefore = bridge.requestCount(QStringLiteral("trackers.list"));
    bridge.emitCoreEvent(QStringLiteral("trackers.updated"), QStringLiteral("{}"));
    QTest::qWait(20);
    QCOMPARE(bridge.requestCount(QStringLiteral("trackers.list")), hiddenBefore);
    view->setVisible(true);
    QVERIFY(QMetaObject::invokeMethod(view, "load"));
    QCOMPARE(bridge.requestCount(QStringLiteral("trackers.list")), hiddenBefore + 1);

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::injectionGatedState() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)),
                          makeUsage(true, QStringLiteral("gated"), QStringLiteral("supported"), 0, 0)));

    QQuickItem* masterToggle = findFirst(view, QStringLiteral("trackerUseManagedToggle"));
    QVERIFY(masterToggle != nullptr);
    QCOMPARE(masterToggle->property("enabled").toBool(), false);
    QCOMPARE(masterToggle->property("checked").toBool(), true);

    QQuickItem* gatedNote = findFirst(view, QStringLiteral("trackerInjectionGatedNote"));
    QVERIFY(gatedNote != nullptr);
    QCOMPARE(gatedNote->property("visible").toBool(), true);
    QVERIFY(gatedNote->property("text").toString().contains(QStringLiteral("paused until peerpolisd can guarantee group isolation")));
    QVERIFY(!renderedTexts(view).join(QStringLiteral("\n")).contains(QStringLiteral("group isolation is active")));

    // When the Go side reports active injection the toggle becomes usable again.
    bridge.emitCoreEvent(QStringLiteral("trackers.updated"), QStringLiteral("{}"));
    QTest::qWait(20);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)),
                          makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 0, 0)));
    QCOMPARE(findFirst(view, QStringLiteral("trackerUseManagedToggle"))->property("enabled").toBool(), true);
    QCOMPARE(findFirst(view, QStringLiteral("trackerInjectionGatedNote"))->property("visible").toBool(), false);

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::oldDaemonCompatibilityState() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    QVariantMap supported;
    supported.insert(QStringLiteral("external_streams"), false);
    QVariantMap messages;
    messages.insert(QStringLiteral("external_streams"), QStringLiteral("This peerpolisd build cannot stream external torrents."));
    bridge.setCapabilities(true, supported, messages);

    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)),
                          makeUsage(true, QStringLiteral("gated"), QStringLiteral("unsupported"), 0, 0)));

    QQuickItem* capabilityNotice = findFirst(view, QStringLiteral("trackerCapabilityNotice"));
    QVERIFY(capabilityNotice != nullptr);
    QCOMPARE(capabilityNotice->property("visible").toBool(), true);

    QQuickItem* compatNote = findFirst(view, QStringLiteral("trackerInspectCompatNote"));
    QVERIFY(compatNote != nullptr);
    QCOMPARE(compatNote->property("visible").toBool(), true);
    QVERIFY(compatNote->property("text").toString().contains(QStringLiteral("does not report trackers from torrent inspection")));

    // The list stays editable against an older daemon.
    QCOMPARE(findFirst(view, QStringLiteral("trackerAddButton"))->property("enabled").toBool(), true);
    QCOMPARE(findFirst(view, QStringLiteral("trackerScanButton"))->property("enabled").toBool(), true);

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::disconnectedAndEmptyStates() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    bridge.setCoreConnected(false);

    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QTest::qWait(20);

    QQuickItem* disconnected = findFirst(view, QStringLiteral("trackerDisconnectedNote"));
    QVERIFY(disconnected != nullptr);
    QCOMPARE(disconnected->property("visible").toBool(), true);
    QVERIFY(disconnected->property("text").toString().contains(QStringLiteral("Start the music core")));
    QCOMPARE(findFirst(view, QStringLiteral("trackerAddButton"))->property("enabled").toBool(), false);
    QCOMPARE(findFirst(view, QStringLiteral("trackerScanButton"))->property("enabled").toBool(), false);
    QCOMPARE(bridge.requestCount(QStringLiteral("trackers.list")), 0);

    bridge.setCoreConnected(true);
    QTest::qWait(20);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)), makeUsage()));
    QCOMPARE(findFirst(view, QStringLiteral("trackerDisconnectedNote"))->property("visible").toBool(), false);
    QQuickItem* empty = findFirst(view, QStringLiteral("trackerEmptyLabel"));
    QVERIFY(empty != nullptr);
    QCOMPARE(empty->property("visible").toBool(), true);
    QVERIFY(empty->property("text").toString().contains(QStringLiteral("No trackers yet.")));

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::offlineModeNote() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("TrackerSettingsSection"));
    QVERIFY(view != nullptr);
    QVERIFY(settleSection(bridge, makeList({}, makeCounts(0, 0, 0, 0, 0)), makeUsage()));

    view->setProperty("offlineMode", true);
    QTest::qWait(10);
    QQuickItem* offlineNote = findFirst(view, QStringLiteral("trackerOfflineNote"));
    QVERIFY(offlineNote != nullptr);
    QCOMPARE(offlineNote->property("visible").toBool(), true);
    QVERIFY(offlineNote->property("text").toString().contains(QStringLiteral("not applied while offline mode is active")));
    // Preferences remain editable while offline.
    QCOMPARE(findFirst(view, QStringLiteral("trackerAutoEnableToggle"))->property("enabled").toBool(), true);

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::sourcesChipStates() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"));
    QVERIFY(view != nullptr);
    QVERIFY(settleUsage(bridge, makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 2, 3, 1)));

    QQuickItem* chip = findFirst(view, QStringLiteral("trackerUsageChip"));
    QVERIFY(chip != nullptr);
    QCOMPARE(chip->property("visible").toBool(), true);
    QCOMPARE(findFirst(view, QStringLiteral("trackerUsageChipText"))->property("text").toString(),
             QStringLiteral("Managed trackers: 2"));
    QQuickItem* tooltip = findFirst(view, QStringLiteral("trackerUsageChipTooltip"));
    QVERIFY(tooltip != nullptr);
    QVERIFY(tooltip->property("text").toString().contains(QStringLiteral("appended to external public stream requests")));
    QVERIFY(!tooltip->property("text").toString().contains(QStringLiteral("http")));
    QVERIFY(!findFirst(view, QStringLiteral("trackerUsageChipText"))->property("text").toString()
                 .contains(QStringLiteral("http")));

    bridge.emitCoreEvent(QStringLiteral("trackers.updated"), QStringLiteral("{}"));
    QTest::qWait(20);
    QVERIFY(settleUsage(bridge, makeUsage(true, QStringLiteral("gated"), QStringLiteral("supported"), 2, 3, 1)));
    QCOMPARE(findFirst(view, QStringLiteral("trackerUsageChipText"))->property("text").toString(),
             QStringLiteral("Managed trackers: paused"));
    QVERIFY(findFirst(view, QStringLiteral("trackerUsageChipTooltip"))->property("text").toString()
                .contains(QStringLiteral("paused until peerpolisd can guarantee group isolation")));

    bridge.emitCoreEvent(QStringLiteral("settings.updated"), QStringLiteral("{}"));
    QTest::qWait(20);
    QVERIFY(settleUsage(bridge, makeUsage(false, QStringLiteral("active"), QStringLiteral("supported"), 1, 2)));
    QCOMPARE(findFirst(view, QStringLiteral("trackerUsageChipText"))->property("text").toString(),
             QStringLiteral("Managed trackers: off"));

    bridge.emitCoreEvent(QStringLiteral("trackers.updated"), QStringLiteral("{}"));
    QTest::qWait(20);
    QVERIFY(settleUsage(bridge, makeUsage(true, QStringLiteral("active"), QStringLiteral("supported"), 0, 0)));
    QCOMPARE(findFirst(view, QStringLiteral("trackerUsageChip"))->property("visible").toBool(), false);

    verifyNoWarnings(harness.warnings);
}

void TestM14Ui::settingsPlacement() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(view != nullptr);
    QTest::qWait(60);

    QQuickItem* trackerCard = findFirst(view, QStringLiteral("trackerSettingsSection"));
    QVERIFY(trackerCard != nullptr);
    QCOMPARE(findItems(view, QStringLiteral("trackerSettingsSection")).size(), 1);

    QQuickItem* prefetchToggle = findFirst(view, QStringLiteral("prefetchToggle"));
    QVERIFY(prefetchToggle != nullptr);
    QQuickItem* audiophileTitle = itemWithText(view, QStringLiteral("Audiophile Playback"));
    QVERIFY(audiophileTitle != nullptr);

    const QPointF prefetchPos = prefetchToggle->mapToItem(host.window.contentItem(), QPointF(0, 0));
    const QPointF trackerPos = trackerCard->mapToItem(host.window.contentItem(), QPointF(0, 0));
    const QPointF audiophilePos = audiophileTitle->mapToItem(host.window.contentItem(), QPointF(0, 0));
    QVERIFY2(trackerPos.y() > prefetchPos.y(),
             qPrintable(QStringLiteral("tracker card y=%1 must follow prefetch y=%2")
                            .arg(trackerPos.y()).arg(prefetchPos.y())));
    QVERIFY2(trackerPos.y() < audiophilePos.y(),
             qPrintable(QStringLiteral("tracker card y=%1 must precede audiophile y=%2")
                            .arg(trackerPos.y()).arg(audiophilePos.y())));

    // The tracker help catalog entries render through the shared HelpText.
    QStringList keys;
    for (QQuickItem* caption : findItems(view, QStringLiteral("settingsHelpText"))) {
        const QString key = caption->property("helpKey").toString();
        if (!key.isEmpty()) keys.append(key);
    }
    const QStringList required = {
        QStringLiteral("trackers.use_managed_trackers"),
        QStringLiteral("trackers.auto_enable_discovered"),
        QStringLiteral("trackers.add_url"),
        QStringLiteral("action.find_trackers"),
        QStringLiteral("action.enable_all_trackers"),
        QStringLiteral("action.import_trackers"),
        QStringLiteral("trackers.private"),
        QStringLiteral("trackers.local"),
        QStringLiteral("action.injection_gated"),
    };
    for (const QString& key : required) {
        QVERIFY2(keys.contains(key), qPrintable(QStringLiteral("missing help for %1").arg(key)));
    }

    verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM14Ui)
#include "test_m14_ui.moc"
