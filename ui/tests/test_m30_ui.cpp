// UI Milestone 30 offscreen tests: client-local recent searches.
//
// Hermetic: the Go core is replaced by StubCoreBridge; no daemon, provider or
// network is contacted. The tests assert the empty-query state machine, the
// replay/remove/clear/toggle commands, the commit point (Enter vs the 320 ms
// debounce) and that the history commands never fan out to other command families.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QGuiApplication>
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
    void expose(QObject* bridge, QObject* ctrl) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), ctrl);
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
    Host(int width = 960, int height = 720) {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

void collectItems(QQuickItem* root, const QString& name, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collectItems(child, name, out);
}

QQuickItem* findItem(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collectItems(root, name, out);
    return out.isEmpty() ? nullptr : out.first();
}

QList<QQuickItem*> itemsNamed(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collectItems(root, name, out);
    return out;
}

QQuickItem* createSearchView(Harness& harness, Host& host, StubCoreBridge& bridge,
                             StubAudioController& ctrl, const QString& name = QStringLiteral("SearchView")) {
    harness.expose(&bridge, &ctrl);
    auto component = harness.comp(name);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << name << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(960, 720));
    }
    return item;
}

void clickItem(QQuickWindow& window, QQuickItem* item) {
    if (item == nullptr || !item->isVisible()) return;
    const QPointF center = item->mapToScene(QPointF(item->width() / 2, item->height() / 2));
    QTest::mouseClick(&window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(20);
}

void verifyNoWarnings(const QList<QQmlError>& warnings) {
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

QString waitForCall(StubCoreBridge& bridge, const QString& method, int timeoutMs = 800) {
    for (int elapsed = 0; elapsed < timeoutMs; elapsed += 10) {
        const QString id = bridge.lastRequestIdFor(method);
        if (!id.isEmpty()) return id;
        QTest::qWait(10);
    }
    return QString();
}

QVariantMap historyData(const QStringList& queries, bool enabled = true, qint64 generation = 1) {
    QVariantList entries;
    for (const QString& query : queries) {
        entries.append(QVariantMap{{QStringLiteral("query"), query}});
    }
    return QVariantMap{
        {QStringLiteral("entries"), entries},
        {QStringLiteral("count"), entries.size()},
        {QStringLiteral("cap"), 20},
        {QStringLiteral("enabled"), enabled},
        {QStringLiteral("generation"), generation},
    };
}

void replyHistory(StubCoreBridge& bridge, const QStringList& queries, bool enabled = true,
                  qint64 generation = 1, const QString& requestId = QString()) {
    QString id = requestId;
    if (id.isEmpty()) id = bridge.lastRequestIdFor(QStringLiteral("search.history.list"));
    if (id.isEmpty()) return;
    bridge.reply(id, QStringLiteral("search.history.list"), historyData(queries, enabled, generation));
    QTest::qWait(20);
}

int countCalls(const StubCoreBridge& bridge, const QString& method) {
    int count = 0;
    for (const StubCoreBridge::Call& call : bridge.calls()) {
        if (call.method == method) ++count;
    }
    return count;
}

QVariantList rowQueries(QQuickItem* view) {
    QVariantList out;
    for (QQuickItem* row : itemsNamed(view, QStringLiteral("searchHistoryRow"))) {
        out.append(row->property("entryQuery").toString());
    }
    return out;
}

QQuickItem* findRow(QQuickItem* view, const QString& query) {
    for (QQuickItem* row : itemsNamed(view, QStringLiteral("searchHistoryRow"))) {
        if (row->property("entryQuery").toString() == query) return row;
    }
    return nullptr;
}

QQuickItem* removeButtonFor(QQuickItem* view, const QString& query) {
    QQuickItem* row = findRow(view, query);
    return row ? findItem(row, QStringLiteral("searchHistoryRemoveButton")) : nullptr;
}

} // namespace

class TestM30Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void emptyQueryShowsRecentSearches()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {QStringLiteral("Miles Davis"), QStringLiteral("@"), QStringLiteral("Daft Punk")});

        QCOMPARE(rowQueries(view),
                 QVariantList({QStringLiteral("Miles Davis"), QStringLiteral("@"), QStringLiteral("Daft Punk")}));
        QQuickItem* clearAll = findItem(view, QStringLiteral("searchHistoryClearAllButton"));
        QVERIFY(clearAll != nullptr);
        QVERIFY(clearAll->isVisible());
        QCOMPARE(countCalls(bridge, QStringLiteral("catalog.search")), 0);
        verifyNoWarnings(harness.warnings);
    }

    void emptyHistoryShowsOnboardingPrompt()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {});

        QCOMPARE(rowQueries(view).size(), 0);
        QVERIFY(!findItem(view, QStringLiteral("searchHistoryClearAllButton"))->isVisible());
        QVERIFY(!findItem(view, QStringLiteral("searchHistoryList"))->isVisible());
        QVERIFY(findItem(view, QStringLiteral("searchHistoryRememberToggle"))->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void disabledShowsOptOutCopy()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {}, false);

        QCOMPARE(rowQueries(view).size(), 0);
        auto* toggle = findItem(view, QStringLiteral("searchHistoryRememberToggle"));
        QVERIFY(toggle != nullptr);
        QCOMPARE(toggle->property("checked").toBool(), false);
        QVERIFY(!findItem(view, QStringLiteral("searchHistoryList"))->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void listFailureShowsRetryAndRecovers()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        const QString listId = waitForCall(bridge, QStringLiteral("search.history.list"));
        QVERIFY(!listId.isEmpty());
        bridge.fail(listId, QStringLiteral("search.history.list"), QStringLiteral("db unavailable"));
        QTest::qWait(20);

        auto* retry = findItem(view, QStringLiteral("searchHistoryRetryButton"));
        QVERIFY(retry != nullptr);
        QVERIFY(retry->isVisible());
        clickItem(host.window, retry);
        replyHistory(bridge, {QStringLiteral("recovered")});
        QCOMPARE(rowQueries(view), QVariantList({QStringLiteral("recovered")}));
        QVERIFY(!retry->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void historyRowsReplayWithAllFilter()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {QStringLiteral("Miles Davis"), QStringLiteral("@")});

        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.record")), 0);
        QVariant ok;
        QVERIFY(QMetaObject::invokeMethod(view, "replaySearch", Q_RETURN_ARG(QVariant, ok),
                                          Q_ARG(QVariant, QStringLiteral("@"))));
        QTest::qWait(30);

        QCOMPARE(view->property("query").toString(), QStringLiteral("@"));
        QCOMPARE(view->property("activeFilter").toString(), QStringLiteral("all"));
        const StubCoreBridge::Call* record = bridge.lastCallFor(QStringLiteral("search.history.record"));
        QVERIFY(record != nullptr);
        QCOMPARE(record->params.value(QStringLiteral("query")).toString(), QStringLiteral("@"));
        const StubCoreBridge::Call* search = bridge.lastCallFor(QStringLiteral("catalog.search"));
        QVERIFY(search != nullptr);
        QCOMPARE(search->params.value(QStringLiteral("query")).toString(), QStringLiteral("@"));
        QCOMPARE(search->params.value(QStringLiteral("filter")).toString(), QStringLiteral("all"));
        verifyNoWarnings(harness.warnings);
    }

    void removeRowSendsCommandAndUpdates()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {QStringLiteral("alpha"), QStringLiteral("beta")});

        QQuickItem* remove = removeButtonFor(view, QStringLiteral("alpha"));
        QVERIFY(remove != nullptr);
        clickItem(host.window, remove);
        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.remove")), 1);
        QCOMPARE(bridge.lastCallFor(QStringLiteral("search.history.remove"))->params.value(QStringLiteral("query")).toString(),
                 QStringLiteral("alpha"));
        QCOMPARE(rowQueries(view), QVariantList({QStringLiteral("beta")}));

        const QString removeId = bridge.lastRequestIdFor(QStringLiteral("search.history.remove"));
        bridge.reply(removeId, QStringLiteral("search.history.remove"),
                     QVariantMap{{QStringLiteral("removed"), true}, {QStringLiteral("generation"), 2}});
        QTest::qWait(20);
        QCOMPARE(rowQueries(view), QVariantList({QStringLiteral("beta")}));
        verifyNoWarnings(harness.warnings);
    }

    void removeFailureReloads()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {QStringLiteral("alpha"), QStringLiteral("beta")});

        QQuickItem* remove = removeButtonFor(view, QStringLiteral("alpha"));
        QVERIFY(remove != nullptr);
        clickItem(host.window, remove);
        const QString removeId = bridge.lastRequestIdFor(QStringLiteral("search.history.remove"));
        bridge.fail(removeId, QStringLiteral("search.history.remove"), QStringLiteral("db error"));
        QTest::qWait(20);
        const int listCalls = countCalls(bridge, QStringLiteral("search.history.list"));
        QVERIFY(listCalls >= 2);
        replyHistory(bridge, {QStringLiteral("alpha"), QStringLiteral("beta")});
        QCOMPARE(rowQueries(view), QVariantList({QStringLiteral("alpha"), QStringLiteral("beta")}));
        verifyNoWarnings(harness.warnings);
    }

    void clearAllRequiresConfirmation()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {QStringLiteral("alpha"), QStringLiteral("beta")});

        clickItem(host.window, findItem(view, QStringLiteral("searchHistoryClearAllButton")));
        auto* popup = view->findChild<QObject*>(QStringLiteral("searchHistoryClearConfirm"));
        QVERIFY(popup != nullptr);
        QVERIFY(popup->property("opened").toBool());
        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.clear")), 0);

        QQuickItem* cancel = nullptr;
        for (int elapsed = 0; elapsed < 300 && cancel == nullptr; elapsed += 10) {
            cancel = findItem(host.window.contentItem(), QStringLiteral("searchHistoryClearConfirmCancel"));
            if (cancel == nullptr) QTest::qWait(10);
        }
        QVERIFY(cancel != nullptr);
        clickItem(host.window, cancel);
        QVERIFY(!popup->property("opened").toBool());
        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.clear")), 0);

        clickItem(host.window, findItem(view, QStringLiteral("searchHistoryClearAllButton")));
        QQuickItem* confirm = nullptr;
        for (int elapsed = 0; elapsed < 300 && confirm == nullptr; elapsed += 10) {
            confirm = findItem(host.window.contentItem(), QStringLiteral("searchHistoryClearConfirmButton"));
            if (confirm == nullptr) QTest::qWait(10);
        }
        QVERIFY(confirm != nullptr);
        clickItem(host.window, confirm);
        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.clear")), 1);
        const QString clearId = bridge.lastRequestIdFor(QStringLiteral("search.history.clear"));
        bridge.reply(clearId, QStringLiteral("search.history.clear"),
                     QVariantMap{{QStringLiteral("cleared"), 2}, {QStringLiteral("generation"), 3}});
        QTest::qWait(20);
        QCOMPARE(rowQueries(view).size(), 0);
        QVERIFY(!findItem(view, QStringLiteral("searchHistoryList"))->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void toggleOffSendsSetEnabledAndClears()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {QStringLiteral("alpha")}, true);

        auto* toggle = findItem(view, QStringLiteral("searchHistoryRememberToggle"));
        QVERIFY(toggle != nullptr);
        clickItem(host.window, toggle);
        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.setEnabled")), 1);
        QCOMPARE(bridge.lastCallFor(QStringLiteral("search.history.setEnabled"))->params.value(QStringLiteral("enabled")).toBool(),
                 false);
        const QString disableId = bridge.lastRequestIdFor(QStringLiteral("search.history.setEnabled"));
        bridge.reply(disableId, QStringLiteral("search.history.setEnabled"),
                     QVariantMap{{QStringLiteral("enabled"), false}, {QStringLiteral("cleared"), 1},
                                 {QStringLiteral("generation"), 2}});
        QTest::qWait(20);
        QCOMPARE(rowQueries(view).size(), 0);
        QVERIFY(!findItem(view, QStringLiteral("searchHistoryList"))->isVisible());

        clickItem(host.window, toggle);
        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.setEnabled")), 2);
        QCOMPARE(bridge.lastCallFor(QStringLiteral("search.history.setEnabled"))->params.value(QStringLiteral("enabled")).toBool(),
                 true);
        const QString enableId = bridge.lastRequestIdFor(QStringLiteral("search.history.setEnabled"));
        bridge.reply(enableId, QStringLiteral("search.history.setEnabled"),
                     QVariantMap{{QStringLiteral("enabled"), true}, {QStringLiteral("cleared"), 0},
                                 {QStringLiteral("generation"), 3}});
        QTest::qWait(20);
        replyHistory(bridge, {});
        QVERIFY(findItem(view, QStringLiteral("searchHistoryRememberToggle"))->property("checked").toBool());
        verifyNoWarnings(harness.warnings);
    }

    void coreDisconnectedShowsUnavailableThenLoads()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(false);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        QTest::qWait(30);
        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.list")), 0);
        auto* retry = findItem(view, QStringLiteral("searchHistoryRetryButton"));
        QVERIFY(retry != nullptr);
        QVERIFY(retry->isVisible());

        bridge.setCoreConnected(true);
        QTest::qWait(30);
        QCOMPARE(countCalls(bridge, QStringLiteral("search.history.list")), 1);
        replyHistory(bridge, {QStringLiteral("after reconnect")});
        QCOMPARE(rowQueries(view), QVariantList({QStringLiteral("after reconnect")}));
        verifyNoWarnings(harness.warnings);
    }

    void noHistoryNetworkCalls()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        replyHistory(bridge, {QStringLiteral("alpha")});

        // Baseline: surface-creation commands (e.g. the archive strip's
        // archive.status) are pre-existing and unrelated to the history panel.
        QTest::qWait(50);
        const int baseline = bridge.calls().size();

        clickItem(host.window, removeButtonFor(view, QStringLiteral("alpha")));
        QTest::qWait(20);
        const QString removeId = bridge.lastRequestIdFor(QStringLiteral("search.history.remove"));
        bridge.reply(removeId, QStringLiteral("search.history.remove"),
                     QVariantMap{{QStringLiteral("removed"), true}, {QStringLiteral("generation"), 2}});
        QTest::qWait(20);
        QVariant ok;
        QVERIFY(QMetaObject::invokeMethod(view, "replaySearch", Q_RETURN_ARG(QVariant, ok),
                                          Q_ARG(QVariant, QStringLiteral("beta"))));
        QTest::qWait(20);

        static const QStringList allowedPrefixes = {
            QStringLiteral("search.history."),
        };
        const QList<StubCoreBridge::Call> calls = bridge.calls();
        QVERIFY(calls.size() > baseline);
        for (int i = baseline; i < calls.size(); ++i) {
            const QString method = calls.at(i).method;
            bool allowed = (method == QStringLiteral("catalog.search"));
            for (const QString& prefix : allowedPrefixes) {
                if (method.startsWith(prefix)) allowed = true;
            }
            QVERIFY2(allowed, qPrintable(QStringLiteral("unexpected command: ") + method));
        }
        verifyNoWarnings(harness.warnings);
    }

    void historyListRendersTwentyRows()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        bridge.setCoreConnected(true);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createSearchView(harness, host, bridge, ctrl);
        QVERIFY(view != nullptr);
        QStringList queries;
        for (int i = 0; i < 20; ++i) queries.append(QStringLiteral("query %1").arg(i));
        replyHistory(bridge, queries);
        QCOMPARE(rowQueries(view).size(), 20);
        QCOMPARE(rowQueries(view).first().toString(), QStringLiteral("query 0"));
        verifyNoWarnings(harness.warnings);
    }

    void enterRecordsOnceButDebounceDoesNot()
    {
        m16::MainFixture f;
        f.bridge.setCoreConnected(true);
        QVERIFY(f.init());
        QQuickItem* field = f.findItem(QStringLiteral("topBarSearchField"));
        QVERIFY(field != nullptr);
        field->forceActiveFocus();
        QTest::qWait(10);

        f.type(QStringLiteral("miles"));
        QTest::qWait(600);
        QCOMPARE(countCalls(f.bridge, QStringLiteral("search.history.record")), 0);

        f.press(Qt::Key_Return);
        QTest::qWait(30);
        QCOMPARE(countCalls(f.bridge, QStringLiteral("search.history.record")), 1);
        const StubCoreBridge::Call* record = f.bridge.lastCallFor(QStringLiteral("search.history.record"));
        QVERIFY(record != nullptr);
        QCOMPARE(record->params.value(QStringLiteral("query")).toString(), QStringLiteral("miles"));
        m16::verifyNoWarnings(f.harness.warnings);
    }

    void resultActivationRecordsCurrentQuery()
    {
        m16::MainFixture f;
        f.bridge.setCoreConnected(true);
        QVERIFY(f.init());
        QVERIFY(f.navigateTo(QStringLiteral("Search"), {{QStringLiteral("query"), QStringLiteral("daft")}}));
        const QString reqId = f.bridge.lastRequestIdFor(QStringLiteral("catalog.search"));
        QVERIFY(!reqId.isEmpty());
        QVariantMap data;
        data.insert(QStringLiteral("tracks"), QVariantList{m16::makeTrack(1), m16::makeTrack(2)});
        data.insert(QStringLiteral("artists"), QVariantList{});
        data.insert(QStringLiteral("albums"), QVariantList{});
        f.bridge.reply(reqId, QStringLiteral("catalog.search"), data);
        f.waitSettled(30);

        QCOMPARE(countCalls(f.bridge, QStringLiteral("search.history.record")), 0);
        QQuickItem* list = f.focusList(QStringLiteral("searchTracks"));
        QVERIFY(list != nullptr);
        f.press(Qt::Key_Down);
        f.press(Qt::Key_Return);
        f.waitSettled(30);
        QCOMPARE(countCalls(f.bridge, QStringLiteral("search.history.record")), 1);
        QCOMPARE(f.bridge.lastCallFor(QStringLiteral("search.history.record"))->params.value(QStringLiteral("query")).toString(),
                 QStringLiteral("daft"));
        m16::verifyNoWarnings(f.harness.warnings);
    }

    void keyboardFocusReachesHistoryList()
    {
        m16::MainFixture f;
        f.bridge.setCoreConnected(true);
        QVERIFY(f.init());
        QVERIFY(f.navigateTo(QStringLiteral("Search"), {}));
        replyHistory(f.bridge, {QStringLiteral("first"), QStringLiteral("second")});

        QVariant ok;
        QVERIFY(QMetaObject::invokeMethod(f.window, "focusPrimaryList", Q_RETURN_ARG(QVariant, ok)));
        f.waitSettled(20);
        QCOMPARE(f.activeFocusName(), QStringLiteral("keyboardList_recentSearches"));
        f.press(Qt::Key_Down);
        f.press(Qt::Key_Return);
        f.waitSettled(30);
        QCOMPARE(countCalls(f.bridge, QStringLiteral("search.history.record")), 1);
        m16::verifyNoWarnings(f.harness.warnings);
    }
};

QTEST_MAIN(TestM30Ui)
#include "test_m30_ui.moc"
