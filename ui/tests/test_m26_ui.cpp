// UI Milestone 26 offscreen tests: Debrid source-peer owner consent/activity and
// requester request surfaces. All state is fed through the stub bridge; no daemon,
// no provider and no network is involved.
#include "stub_core_bridge.h"

#include <QGuiApplication>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlEngine>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QFile>
#include <QSignalSpy>
#include <QtTest/QtTest>

#include <memory>

namespace {

void collectItems(QQuickItem* root, QList<QQuickItem*>& out)
{
    if (root == nullptr) {
        return;
    }
    out.append(root);
    for (QQuickItem* child : root->childItems()) {
        collectItems(child, out);
    }
}

QList<QQuickItem*> allItems(QQuickItem* root)
{
    QList<QQuickItem*> out;
    collectItems(root, out);
    return out;
}

QList<QQuickItem*> findItems(QQuickItem* root, const QString& objectName)
{
    QList<QQuickItem*> out;
    for (QQuickItem* item : allItems(root)) {
        if (item->objectName() == objectName) {
            out.append(item);
        }
    }
    return out;
}

QQuickItem* firstItem(QQuickItem* root, const QString& objectName)
{
    const auto items = findItems(root, objectName);
    return items.isEmpty() ? nullptr : items.first();
}

bool clickItem(QQuickItem* item)
{
    return item != nullptr && QMetaObject::invokeMethod(item, "clicked");
}

void verifyNoWarnings(const QList<QQmlError>& warnings)
{
    QStringList strings;
    for (const QQmlError& error : warnings) {
        strings.append(error.toString());
    }
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

QStringList labelTexts(QQuickItem* root)
{
    QStringList out;
    for (QQuickItem* item : allItems(root)) {
        const QVariant text = item->property("text");
        if (text.isValid() && !text.toString().isEmpty()) {
            out.append(text.toString());
        }
    }
    return out;
}

class Harness {
public:
    Harness()
    {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }

    void expose(QObject* bridge) { engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge); }
    void exposeAudio(QObject* controller) { engine.rootContext()->setContextProperty(QStringLiteral("audioController"), controller); }

    std::unique_ptr<QQmlComponent> comp(const QString& name)
    {
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), name);
        return component;
    }

    QObject* singleton(const QString& typeName)
    {
        return engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"), typeName);
    }

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    explicit Host(int width = 1100, int height = 800)
    {
        window.resize(width, height);
        window.show();
    }

    bool ready() { return QTest::qWaitForWindowExposed(&window); }

    void attach(QQuickItem* item)
    {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(window.width(), window.height()));
    }

    QQuickWindow window;
};

QQuickItem* createView(Harness& harness, Host& host, const QString& typeName, bool& ok)
{
    auto component = harness.comp(typeName);
    ok = component->status() == QQmlComponent::Ready;
    if (!ok) {
        qWarning() << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item == nullptr) {
        ok = false;
        return nullptr;
    }
    item->setSize(QSizeF(1000, 760));
    host.attach(item);
    QTest::qWait(30);
    return item;
}

QVariantMap sourceStatus(bool roleEnabled, bool consent, bool local = true)
{
    QVariantMap status;
    status.insert(QStringLiteral("probed"), true);
    status.insert(QStringLiteral("supported"), true);
    status.insert(QStringLiteral("daemon_connected"), true);
    status.insert(QStringLiteral("local_daemon"), local);
    status.insert(QStringLiteral("role_enabled"), roleEnabled);
    status.insert(QStringLiteral("policy"), QStringLiteral("allowlist"));
    status.insert(QStringLiteral("config_path"), QStringLiteral("/etc/peerpolis/config.toml"));
    status.insert(QStringLiteral("owner_client_enabled"), consent);
    status.insert(QStringLiteral("owner_max_concurrent_fills"), 2);
    status.insert(QStringLiteral("active_fills"), 0);
    status.insert(QStringLiteral("queued_requests"), 0);
    status.insert(QStringLiteral("bytes_fetched_today"), 0);
    status.insert(QStringLiteral("budget_bytes_today"), 100);
    status.insert(QStringLiteral("fills_today"), 0);
    status.insert(QStringLiteral("max_fills_today"), 10);
    status.insert(QStringLiteral("cache_bytes"), 0);
    status.insert(QStringLiteral("cache_max_bytes"), 100);
    status.insert(QStringLiteral("budget_warning"), false);
    status.insert(QStringLiteral("indexer_lookup_enabled"), true);
    status.insert(QStringLiteral("indexer_lookup_available"), true);
    status.insert(QStringLiteral("discovery_loaded"), true);
    status.insert(QStringLiteral("group_discovery_supported"), true);
    status.insert(QStringLiteral("discovery_groups"), QVariantList {});
    status.insert(QStringLiteral("advertise_groups"), QVariantList {});
    QVariantList providers;
    QVariantMap provider;
    provider.insert(QStringLiteral("id"), QStringLiteral("rd_main"));
    provider.insert(QStringLiteral("kind"), QStringLiteral("realdebrid"));
    provider.insert(QStringLiteral("name"), QStringLiteral("Real-Debrid"));
    provider.insert(QStringLiteral("enabled"), true);
    provider.insert(QStringLiteral("token_set"), true);
    provider.insert(QStringLiteral("source_serve"), false);
    providers.append(provider);
    status.insert(QStringLiteral("providers"), providers);
    status.insert(QStringLiteral("peers"), QVariantList {});
    status.insert(QStringLiteral("activity"), QVariantList {});
    status.insert(QStringLiteral("requests"), QVariantList {});
    return status;
}

QObject* accessibleAttached(QQuickItem* item)
{
    if (item == nullptr) {
        return nullptr;
    }
    for (QObject* child : item->children()) {
        if (QString::fromLatin1(child->metaObject()->className())
                .contains(QStringLiteral("AccessibleAttached"))) {
            return child;
        }
    }
    return nullptr;
}

QString accessibleName(QQuickItem* item)
{
    QObject* attached = accessibleAttached(item);
    return attached == nullptr ? QString() : attached->property("name").toString();
}

QStringList variantStrings(const QVariant& value)
{
    QStringList out;
    for (const QVariant& entry : value.toList()) {
        out.append(entry.toString());
    }
    return out;
}

QVariantMap groupRow(const QString& id, const QString& name, const QString& tier,
                     const QString& tierLabel, bool eligible, const QString& reasonCode,
                     int memberCount = 3, int activePeers = 1)
{
    QVariantMap row;
    row.insert(QStringLiteral("group_id"), id);
    row.insert(QStringLiteral("name"), name);
    row.insert(QStringLiteral("tier"), tier);
    row.insert(QStringLiteral("tier_label"), tierLabel);
    row.insert(QStringLiteral("member_count"), memberCount);
    row.insert(QStringLiteral("active_peer_count"), activePeers);
    row.insert(QStringLiteral("eligible"), eligible);
    row.insert(QStringLiteral("reason_code"), reasonCode);
    row.insert(QStringLiteral("discover_selected"), false);
    row.insert(QStringLiteral("advertise_selected"), false);
    return row;
}

QVariantMap staleGroupRow(const QString& id)
{
    QVariantMap row;
    row.insert(QStringLiteral("group_id"), id);
    row.insert(QStringLiteral("discover_selected"), true);
    row.insert(QStringLiteral("advertise_selected"), false);
    return row;
}

QVariantMap discoveryOptions(const QVariantList& groups, const QVariantList& stale,
                             const QVariantList& discoverIds, const QVariantList& advertiseIds,
                             const QStringList& warnings = QStringList())
{
    QVariantMap options;
    options.insert(QStringLiteral("supported"), true);
    options.insert(QStringLiteral("editable"), true);
    options.insert(QStringLiteral("daemon_connected"), true);
    options.insert(QStringLiteral("max_groups"), 32);
    options.insert(QStringLiteral("groups"), groups);
    options.insert(QStringLiteral("stale_groups"), stale);
    options.insert(QStringLiteral("discover_ids"), discoverIds);
    options.insert(QStringLiteral("advertise_ids"), advertiseIds);
    options.insert(QStringLiteral("warnings"), warnings);
    return options;
}

QVariantMap discoveryStatus(bool roleEnabled, bool consent)
{
    QVariantMap status = sourceStatus(roleEnabled, consent);
    status.insert(QStringLiteral("discovery_editable"), true);
    status.insert(QStringLiteral("discovery_loaded"), true);
    status.insert(QStringLiteral("group_discovery_supported"), true);
    status.insert(QStringLiteral("discovery_groups"), QVariantList {});
    status.insert(QStringLiteral("advertise_groups"), QVariantList {});
    return status;
}

QVariantMap savedDiscoveryStatus(const QVariantMap& base, const QVariantList& discover,
                                 const QVariantList& advertise, bool discoverGlobal = false,
                                 bool advertiseGlobal = false)
{
    QVariantMap saved = base;
    saved.insert(QStringLiteral("discovery_loaded"), true);
    saved.insert(QStringLiteral("discover_global"), discoverGlobal);
    saved.insert(QStringLiteral("advertise_global"), advertiseGlobal);
    saved.insert(QStringLiteral("discovery_groups"), discover);
    saved.insert(QStringLiteral("advertise_groups"), advertise);
    return saved;
}

int invokeVisibleRows(QObject* dialog)
{
    if (dialog == nullptr) {
        return -1;
    }
    QVariant result;
    if (!QMetaObject::invokeMethod(dialog, "visibleRowCount", Q_RETURN_ARG(QVariant, result))) {
        return -1;
    }
    return result.toInt();
}

QQuickItem* dialogItem(QObject* dialog, const QString& objectName)
{
    if (dialog == nullptr) {
        return nullptr;
    }
    QQuickItem* content = dialog->property("contentItem").value<QQuickItem*>();
    if (content == nullptr) {
        return nullptr;
    }
    return firstItem(content, objectName);
}

QObject* openGroupDiscoveryDialog(StubCoreBridge& bridge, QQuickItem* view,
                                  const QVariantMap& status, const QVariantMap& options)
{
    if (view == nullptr) {
        return nullptr;
    }
    if (!QMetaObject::invokeMethod(view, "applyDebridSourceStatus", Q_ARG(QVariant, QVariant(status)))) {
        return nullptr;
    }
    QTest::qWait(30);
    QString lastReplied = bridge.lastRequestIdFor(QStringLiteral("debrid.source.discovery.groups"));
    if (!lastReplied.isEmpty()) {
        bridge.reply(lastReplied, QStringLiteral("debrid.source.discovery.groups"), options);
        QTest::qWait(30);
    }
    if (!QMetaObject::invokeMethod(view, "openGroupDiscovery")) {
        return nullptr;
    }
    QTest::qWait(30);
    const QString request = bridge.lastRequestIdFor(QStringLiteral("debrid.source.discovery.groups"));
    if (!request.isEmpty() && request != lastReplied) {
        bridge.reply(request, QStringLiteral("debrid.source.discovery.groups"), options);
        QTest::qWait(30);
    }
    return view->findChild<QObject*>(QStringLiteral("groupDiscoveryDialog"));
}

QString readSourceFile(const QString& relativePath)
{
    QFile file(QStringLiteral(M26_SOURCE_DIR) + QLatin1Char('/') + relativePath);
    if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) {
        return QString();
    }
    return QString::fromUtf8(file.readAll());
}

QVariantMap verifiedRequest()
{
    QVariantMap candidate;
    candidate.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('a')));
    candidate.insert(QStringLiteral("file_index"), 2);
    candidate.insert(QStringLiteral("size_bytes"), 2222);
    candidate.insert(QStringLiteral("tier"), 4);
    candidate.insert(QStringLiteral("magnet_uri"), QStringLiteral("magnet:?xt=urn:btih:%1&x.pe=203.0.113.9%3A51413").arg(QString(40, QLatin1Char('a'))));
    QVariantMap request;
    request.insert(QStringLiteral("request_id"), QStringLiteral("sr-1"));
    request.insert(QStringLiteral("peer_id"), QStringLiteral("12D3KooWpeer"));
    request.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('a')));
    request.insert(QStringLiteral("file_index"), 2);
    request.insert(QStringLiteral("state"), QStringLiteral("VERIFIED"));
    request.insert(QStringLiteral("play_candidate"), candidate);
    request.insert(QStringLiteral("track"), QVariantMap { { QStringLiteral("title"), QStringLiteral("Song") } });
    return request;
}

} // namespace

class TestM26Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void ownerCardRoleStates()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        view->setProperty("sourceStatus", sourceStatus(false, false));
        QTest::qWait(30);
        QQuickItem* roleOff = firstItem(view, QStringLiteral("debridSourceRoleOffNotice"));
        QVERIFY(roleOff != nullptr);
        QVERIFY(roleOff->isVisible());
        QQuickItem* consentSwitch = firstItem(view, QStringLiteral("debridSourceConsentSwitch"));
        QVERIFY(consentSwitch != nullptr);
        QVERIFY(!consentSwitch->property("enabled").toBool());

        view->setProperty("sourceStatus", sourceStatus(true, false));
        QTest::qWait(30);
        QVERIFY(!firstItem(view, QStringLiteral("debridSourceRoleOffNotice"))->isVisible());
        QVERIFY(consentSwitch->property("enabled").toBool());
        QVERIFY(!consentSwitch->property("checked").toBool());

        view->setProperty("sourceStatus", sourceStatus(true, true));
        QTest::qWait(30);
        QVERIFY(consentSwitch->property("checked").toBool());

        view->setProperty("sourceStatus", sourceStatus(true, false, false));
        QTest::qWait(30);
        QVERIFY(firstItem(view, QStringLiteral("debridSourceRemoteNotice"))->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void ownerConsequenceCopy()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY(ok && view != nullptr);
        view->setProperty("sourceStatus", sourceStatus(true, false));
        QTest::qWait(30);
        const auto texts = labelTexts(view);
        bool quota = false;
        bool swarm = false;
        bool running = false;
        for (const QString& text : texts) {
            if (text.contains(QStringLiteral("spends real quota"))) quota = true;
            if (text.contains(QStringLiteral("public BitTorrent swarm"))) swarm = true;
            if (text.contains(QStringLiteral("must stay running"))) running = true;
        }
        QVERIFY2(quota, "consent copy must mention provider quota");
        QVERIFY2(swarm, "consent copy must mention public swarm exposure");
        QVERIFY2(running, "consent copy must mention the client staying running");
        verifyNoWarnings(harness.warnings);
    }

    void sourcePeerListRemove()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY(ok && view != nullptr);
        view->setProperty("sourcePeers", QVariantList {
            QVariantMap {
                { QStringLiteral("id"), QStringLiteral("sp_1") },
                { QStringLiteral("label"), QStringLiteral("Living room") },
                { QStringLiteral("peer_id"), QStringLiteral("12D3KooWpeer") },
            },
        });
        QTest::qWait(30);
        QQuickItem* remove = firstItem(view, QStringLiteral("sourcePeerRemove_sp_1"));
        QVERIFY(remove != nullptr);
        QVERIFY(clickItem(remove));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.peers.remove"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("id")).toString(), QStringLiteral("sp_1"));
        verifyNoWarnings(harness.warnings);
    }

    void requestRowsAndPlayGating()
    {
        StubCoreBridge bridge;
        StubAudioController audio;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        harness.exposeAudio(&audio);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"), ok);
        QVERIFY(ok && view != nullptr);

        view->setProperty("sourceRequests", QVariantList { verifiedRequest() });
        QTest::qWait(30);
        QQuickItem* play = firstItem(view, QStringLiteral("sourceRequestPlay_0"));
        QVERIFY(play != nullptr);
        QVERIFY(play->isVisible());
        QQuickItem* stop = firstItem(view, QStringLiteral("sourceRequestStopWaiting_0"));
        QVERIFY(stop == nullptr || !stop->isVisible());

        QVERIFY(clickItem(play));
        QTest::qWait(20);
        QCOMPARE(audio.selectCandidateCalls, 1);
        QCOMPARE(audio.selectedCandidate.value(QStringLiteral("info_hash")).toString(), QString(40, QLatin1Char('a')));

        QVariantMap failed = verifiedRequest();
        failed.insert(QStringLiteral("state"), QStringLiteral("FAILED"));
        failed.insert(QStringLiteral("error_copy"), QStringLiteral("The source peer's provider does not have this file."));
        failed.remove(QStringLiteral("play_candidate"));
        view->setProperty("sourceRequests", QVariantList { failed });
        QTest::qWait(30);
        QVERIFY(!firstItem(view, QStringLiteral("sourceRequestPlay_0"))->isVisible());

        QVariantMap queued = verifiedRequest();
        queued.insert(QStringLiteral("state"), QStringLiteral("QUEUED"));
        queued.remove(QStringLiteral("play_candidate"));
        view->setProperty("sourceRequests", QVariantList { queued });
        QTest::qWait(30);
        QQuickItem* stopWaiting = firstItem(view, QStringLiteral("sourceRequestStopWaiting_0"));
        QVERIFY(stopWaiting != nullptr && stopWaiting->isVisible());
        QVERIFY(clickItem(stopWaiting));
        QTest::qWait(20);
        QVERIFY(bridge.lastCallFor(QStringLiteral("debrid.source.request.dismiss")) != nullptr);
        verifyNoWarnings(harness.warnings);
    }

    void askDialogSubmitsHashOnlyRequest()
    {
        StubCoreBridge bridge;
        StubAudioController audio;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        harness.exposeAudio(&audio);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"), ok);
        QVERIFY(ok && view != nullptr);

        QVariantMap candidate;
        candidate.insert(QStringLiteral("candidate_id"), QStringLiteral("cand-1"));
        candidate.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('b')));
        candidate.insert(QStringLiteral("file_index"), 3);
        candidate.insert(QStringLiteral("size_bytes"), 4096);
        const bool invoked = QMetaObject::invokeMethod(view, "askSourcePeer", Q_ARG(QVariant, QVariant(candidate)));
        QVERIFY(invoked);
        QTest::qWait(30);

        QObject* dialog = view->findChild<QObject*>(QStringLiteral("sourcePeerDialog"));
        QVERIFY(dialog != nullptr);
        QVERIFY(dialog->property("opened").toBool());
        QObject* fallbackCopy = dialog->findChild<QObject*>(QStringLiteral("sourcePeerDialogMetainfoFallback"));
        QVERIFY(fallbackCopy != nullptr);
        const QString fallbackText = fallbackCopy->property("text").toString();
        QVERIFY(fallbackText.contains(QStringLiteral("metadata folder")));
        QVERIFY(fallbackText.contains(QStringLiteral("Torznab")));
        QVERIFY(fallbackText.contains(QStringLiteral("METAINFO_UNAVAILABLE")));
        dialog->setProperty("oneShotPeerId", QStringLiteral("12D3KooWpeer"));
        const bool submitted = QMetaObject::invokeMethod(dialog, "submit");
        QVERIFY(submitted);
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.request"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("peer_id")).toString(), QStringLiteral("12D3KooWpeer"));
        QCOMPARE(call->params.value(QStringLiteral("info_hash")).toString(), QString(40, QLatin1Char('b')));
        QCOMPARE(call->params.value(QStringLiteral("file_index")).toInt(), 3);
        QCOMPARE(call->params.value(QStringLiteral("expected_size")).toInt(), 4096);
        QVERIFY(!dialog->property("opened").toBool());
        verifyNoWarnings(harness.warnings);
    }

    void eventTriggersRequesterRefresh()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"), ok);
        QVERIFY(ok && view != nullptr);
        const QString pending = bridge.lastRequestIdFor(QStringLiteral("debrid.source.requests.list"));
        QVERIFY(!pending.isEmpty());
        bridge.reply(pending, QStringLiteral("debrid.source.requests.list"), QVariantMap {
            { QStringLiteral("requests"), QVariantList {} },
        });
        QTest::qWait(20);
        const int before = bridge.requestCount(QStringLiteral("debrid.source.requests.list"));
        bridge.emitCoreEvent(QStringLiteral("debrid.source.updated"), QStringLiteral("{\"kind\":\"requester_status\"}"));
        QTest::qWait(30);
        QVERIFY(bridge.requestCount(QStringLiteral("debrid.source.requests.list")) > before);
        verifyNoWarnings(harness.warnings);
    }

    void requestCancelUsesDaemonCancellation()
    {
        StubCoreBridge bridge;
        StubAudioController audio;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        harness.exposeAudio(&audio);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"), ok);
        QVERIFY(ok && view != nullptr);

        // The panel probes debrid.source.status for M18.1 cancelability.
        const QString statusRequest = bridge.lastRequestIdFor(QStringLiteral("debrid.source.status"));
        QVERIFY(!statusRequest.isEmpty());
        bridge.reply(statusRequest, QStringLiteral("debrid.source.status"), QVariantMap {
            { QStringLiteral("requests_cancelable"), true },
        });
        QTest::qWait(20);
        QVERIFY(view->property("sourceRequestsCancelable").toBool());

        QVariantMap queued = verifiedRequest();
        queued.insert(QStringLiteral("state"), QStringLiteral("QUEUED"));
        queued.remove(QStringLiteral("play_candidate"));
        view->setProperty("sourceRequests", QVariantList { queued });
        QTest::qWait(30);
        QQuickItem* cancel = firstItem(view, QStringLiteral("sourceRequestCancel_0"));
        QVERIFY(cancel != nullptr && cancel->isVisible());
        QCOMPARE(cancel->property("text").toString(), QStringLiteral("Cancel request"));
        QVERIFY(clickItem(cancel));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.request.cancel"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("request_id")).toString(), QStringLiteral("sr-1"));

        QVariantMap cancelled = queued;
        cancelled.insert(QStringLiteral("state"), QStringLiteral("CANCELLED"));
        cancelled.insert(QStringLiteral("cancel_confirmed"), true);
        cancelled.insert(QStringLiteral("retention_continues"), true);
        cancelled.insert(QStringLiteral("owner_fill_may_continue"), true);
        bridge.reply(call->requestId, QStringLiteral("debrid.source.request.cancel"), QVariantMap {
            { QStringLiteral("requests"), QVariantList { cancelled } },
            { QStringLiteral("request"), cancelled },
        });
        QTest::qWait(30);
        const QString banner = view->property("sourceRequestBanner").toString();
        QVERIFY2(banner.contains(QStringLiteral("retained")), qPrintable(banner));
        verifyNoWarnings(harness.warnings);
    }

    void legacyDaemonKeepsStopWaiting()
    {
        StubCoreBridge bridge;
        StubAudioController audio;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        harness.exposeAudio(&audio);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"), ok);
        QVERIFY(ok && view != nullptr);
        const QString statusRequest = bridge.lastRequestIdFor(QStringLiteral("debrid.source.status"));
        bridge.reply(statusRequest, QStringLiteral("debrid.source.status"), QVariantMap {
            { QStringLiteral("requests_cancelable"), false },
        });
        QTest::qWait(20);
        QVERIFY(!view->property("sourceRequestsCancelable").toBool());

        QVariantMap queued = verifiedRequest();
        queued.insert(QStringLiteral("state"), QStringLiteral("QUEUED"));
        queued.remove(QStringLiteral("play_candidate"));
        view->setProperty("sourceRequests", QVariantList { queued });
        QTest::qWait(30);
        QQuickItem* stop = firstItem(view, QStringLiteral("sourceRequestStopWaiting_0"));
        QVERIFY(stop != nullptr && stop->isVisible());
        QVERIFY(firstItem(view, QStringLiteral("sourceRequestCancel_0")) == nullptr);
        verifyNoWarnings(harness.warnings);
    }

    void revokedVerifiedRequestShowsRevocationCopy()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"), ok);
        QVERIFY(ok && view != nullptr);
        QVariantMap revoked = verifiedRequest();
        revoked.insert(QStringLiteral("state"), QStringLiteral("CANCELLED"));
        revoked.insert(QStringLiteral("revoked_after_verified"), true);
        revoked.insert(QStringLiteral("error_copy"), QStringLiteral("The source peer revoked the retained copy."));
        view->setProperty("sourceRequests", QVariantList { revoked });
        QTest::qWait(30);
        QVERIFY2(labelTexts(view).contains(QStringLiteral("Revoked by the source peer")),
                 "revocation state copy missing");
        verifyNoWarnings(harness.warnings);
    }

    void requestDialogForwardsTorrentMetadataPath()
    {
        StubCoreBridge bridge;
        StubAudioController audio;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        harness.exposeAudio(&audio);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"), ok);
        QVERIFY(ok && view != nullptr);

        QVariantMap candidate;
        candidate.insert(QStringLiteral("candidate_id"), QStringLiteral("cand-1"));
        candidate.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('b')));
        candidate.insert(QStringLiteral("file_index"), 3);
        candidate.insert(QStringLiteral("size_bytes"), 4096);
        QVERIFY(QMetaObject::invokeMethod(view, "askSourcePeer", Q_ARG(QVariant, QVariant(candidate))));
        QTest::qWait(30);
        QObject* dialog = view->findChild<QObject*>(QStringLiteral("sourcePeerDialog"));
        QVERIFY(dialog != nullptr);
        dialog->setProperty("oneShotPeerId", QStringLiteral("12D3KooWpeer"));
        dialog->setProperty("metainfoPath", QStringLiteral("/tmp/dead.torrent"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "submit"));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.request"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("metainfo_path")).toString(), QStringLiteral("/tmp/dead.torrent"));
        verifyNoWarnings(harness.warnings);
    }

    void ownerMetainfoDirSavesThroughCommand()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");
        view->setProperty("sourceStatus", sourceStatus(true, true));
        QTest::qWait(30);
        QVERIFY(QMetaObject::invokeMethod(view, "saveSourceMetainfoDir", Q_ARG(QVariant, QVariant(QStringLiteral("/home/user/metainfo")))));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.metainfo_dir.set"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("path")).toString(), QStringLiteral("/home/user/metainfo"));

        QVariantMap withDir = sourceStatus(true, true);
        withDir.insert(QStringLiteral("metainfo_dir"), QStringLiteral("/srv/torrents"));
        QVERIFY(QMetaObject::invokeMethod(view, "applyDebridSourceStatus", Q_ARG(QVariant, QVariant(withDir))));
        QTest::qWait(20);
        QQuickItem* field = firstItem(view, QStringLiteral("debridSourceMetainfoDirField"));
        QVERIFY(field != nullptr);
        QCOMPARE(field->property("text").toString(), QStringLiteral("/srv/torrents"));
        verifyNoWarnings(harness.warnings);
    }

    void seedingStateKeepsPlayAndShowsCopy()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"), ok);
        QVERIFY(ok && view != nullptr);
        QVariantMap seeding = verifiedRequest();
        seeding.insert(QStringLiteral("state"), QStringLiteral("SEEDING"));
        view->setProperty("sourceRequests", QVariantList { seeding });
        QTest::qWait(30);
        QVERIFY2(labelTexts(view).contains(QStringLiteral("Seeding the public swarm")), "seeding copy missing");
        QQuickItem* play = firstItem(view, QStringLiteral("sourceRequestPlay_0"));
        QVERIFY(play != nullptr && play->isVisible());
        QVERIFY(firstItem(view, QStringLiteral("sourceRequestCancel_0")) == nullptr ||
                !firstItem(view, QStringLiteral("sourceRequestCancel_0"))->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void sourceConfigDialogSavesThroughCommand()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");
        QVariantMap status = sourceStatus(true, true);
        status.insert(QStringLiteral("config_editable"), true);
        status.insert(QStringLiteral("source_config"), QVariantMap {
            { QStringLiteral("enabled"), true },
            { QStringLiteral("policy"), QStringLiteral("open") },
            { QStringLiteral("allowlist"), QVariantList {} },
            { QStringLiteral("max_file_bytes"), qint64(1) << 30 },
            { QStringLiteral("max_concurrent_fills"), 2 },
            { QStringLiteral("queue_size"), 8 },
            { QStringLiteral("requests_per_minute"), 3 },
            { QStringLiteral("max_requests_per_day"), 40 },
            { QStringLiteral("daily_budget_bytes"), qint64(1) << 31 },
            { QStringLiteral("daily_max_fills"), 10 },
            { QStringLiteral("retention_seconds"), 3600 },
            { QStringLiteral("max_cache_bytes"), qint64(1) << 30 },
            { QStringLiteral("fill_timeout_seconds"), 600 },
            { QStringLiteral("verification_grace_seconds"), 300 },
            { QStringLiteral("history_retention_seconds"), 604800 },
            { QStringLiteral("history_max_entries"), 2000 },
        });
        QVERIFY(QMetaObject::invokeMethod(view, "applyDebridSourceStatus", Q_ARG(QVariant, QVariant(status))));
        QTest::qWait(30);
        QQuickItem* edit = firstItem(view, QStringLiteral("debridSourceConfigEditButton"));
        QVERIFY(edit != nullptr && edit->isVisible());
        QVERIFY(clickItem(edit));
        QTest::qWait(30);
        QObject* dialog = view->findChild<QObject*>(QStringLiteral("debridSourceConfigDialog"));
        QVERIFY(dialog != nullptr);
        QVERIFY(dialog->property("opened").toBool());
        QQuickItem* concurrency = dialogItem(dialog, QStringLiteral("debridSourceConfigConcurrency"));
        QVERIFY(concurrency != nullptr);
        concurrency->setProperty("text", QStringLiteral("3"));
        QQuickItem* save = dialogItem(dialog, QStringLiteral("debridSourceConfigDialogSave"));
        QVERIFY(save != nullptr);
        QVERIFY(clickItem(save));
        QTest::qWait(30);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.config.set"));
        QVERIFY(call != nullptr);
        const QVariantMap sent = call->params.value(QStringLiteral("config")).toMap();
        QCOMPARE(sent.value(QStringLiteral("max_concurrent_fills")).toInt(), 3);
        QCOMPARE(sent.value(QStringLiteral("policy")).toString(), QStringLiteral("open"));

        bridge.reply(call->requestId, QStringLiteral("debrid.source.config.set"), QVariantMap {
            { QStringLiteral("status"), status },
            { QStringLiteral("restart_required"), true },
            { QStringLiteral("warnings"), QStringList { QStringLiteral("restart peerpolisd to apply") } },
        });
        QTest::qWait(30);
        QQuickItem* notice = firstItem(view, QStringLiteral("debridSourceConfigRestartNotice"));
        QVERIFY(notice != nullptr && notice->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void discoveryAndGrantControlsUseCommands()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");
        QVariantMap status = discoveryStatus(true, true);
        status.insert(QStringLiteral("discovered_peers"), QVariantList {
            QVariantMap {
                { QStringLiteral("peer_id"), QStringLiteral("12D3KooWdisc") },
                { QStringLiteral("user_id"), QStringLiteral("u-disc") },
                { QStringLiteral("addresses"), QVariantList { QStringLiteral("/ip4/203.0.113.5/tcp/4001/p2p/12D3KooWdisc") } },
                { QStringLiteral("scope"), QStringLiteral("GLOBAL") },
            },
        });
        QVariantList groups {
            groupRow(QStringLiteral("group-a"), QStringLiteral("Band Practice"),
                     QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"), true, QString()),
            groupRow(QStringLiteral("group-b"), QStringLiteral("Studio"),
                     QStringLiteral("GROUP_TIER_DYADIC"), QStringLiteral("Dyadic / Tier 1"), true, QString()),
        };
        QVariantMap options = discoveryOptions(groups, QVariantList {}, QVariantList {}, QVariantList {});
        QObject* dialog = openGroupDiscoveryDialog(bridge, view, status, options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");
        QVERIFY(dialog->property("opened").toBool());

        // Global switches must always carry the confirmed group arrays.
        QVERIFY(QMetaObject::invokeMethod(view, "setSourceDiscovery", Q_ARG(QVariant, true), Q_ARG(QVariant, false)));
        QTest::qWait(20);
        const StubCoreBridge::Call* setCall = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(setCall != nullptr);
        QVERIFY(setCall->params.value(QStringLiteral("discover_global")).toBool());
        QVERIFY(setCall->params.contains(QStringLiteral("discovery_groups")));
        QVERIFY(setCall->params.contains(QStringLiteral("advertise_groups")));
        bridge.reply(setCall->requestId, QStringLiteral("debrid.source.discovery.set"), QVariantMap {
            { QStringLiteral("status"), discoveryStatus(true, true) },
        });
        QTest::qWait(20);

        // Staged group save emits both lists through the dialog and closes it.
        QVERIFY(QMetaObject::invokeMethod(dialog, "setDiscoverSelected",
                                          Q_ARG(QVariant, QVariant(QStringLiteral("group-b"))),
                                          Q_ARG(QVariant, QVariant(true))));
        QQuickItem* saveGroups = dialogItem(dialog, QStringLiteral("groupDiscoverySaveButton"));
        QVERIFY(saveGroups != nullptr);
        QVERIFY(clickItem(saveGroups));
        QTest::qWait(20);
        const StubCoreBridge::Call* groupCall = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(groupCall != nullptr);
        QCOMPARE(variantStrings(groupCall->params.value(QStringLiteral("discovery_groups"))),
                 QStringList { QStringLiteral("group-b") });
        bridge.reply(groupCall->requestId, QStringLiteral("debrid.source.discovery.set"), QVariantMap {
            { QStringLiteral("status"), savedDiscoveryStatus(status, QVariantList { QStringLiteral("group-b") }, QVariantList {}) },
        });
        QTest::qWait(30);

        QQuickItem* create = firstItem(view, QStringLiteral("debridSourceGrantCreateButton"));
        QVERIFY(create != nullptr);
        QVERIFY(clickItem(create));
        QTest::qWait(20);
        const StubCoreBridge::Call* createCall = bridge.lastCallFor(QStringLiteral("debrid.source.grant.create"));
        QVERIFY(createCall != nullptr);
        bridge.reply(createCall->requestId, QStringLiteral("debrid.source.grant.create"), QVariantMap {
            { QStringLiteral("grant"), QStringLiteral("signed-grant") },
            { QStringLiteral("expires_at_ms"), 1 },
        });
        QTest::qWait(20);
        QQuickItem* grantField = firstItem(view, QStringLiteral("debridSourceGrantField"));
        QVERIFY(grantField != nullptr);
        QCOMPARE(grantField->property("text").toString(), QStringLiteral("signed-grant"));

        QQuickItem* importField = firstItem(view, QStringLiteral("debridSourceGrantImportField"));
        QVERIFY(importField != nullptr);
        view->setProperty("sourceGrantImportText", QStringLiteral("signed-grant"));
        QMetaObject::invokeMethod(view, "importSourceGrant");
        QTest::qWait(20);
        const StubCoreBridge::Call* importCall = bridge.lastCallFor(QStringLiteral("debrid.source.grant.import"));
        QVERIFY(importCall != nullptr);
        QCOMPARE(importCall->params.value(QStringLiteral("grant")).toString(), QStringLiteral("signed-grant"));

        QQuickItem* trust = firstItem(view, QStringLiteral("debridSourceDiscoveredAdd_0"));
        QVERIFY(trust != nullptr);
        QVERIFY(clickItem(trust));
        QTest::qWait(20);
        const StubCoreBridge::Call* saveCall = bridge.lastCallFor(QStringLiteral("debrid.source.peers.save"));
        QVERIFY(saveCall != nullptr);
        QCOMPARE(saveCall->params.value(QStringLiteral("peer_id")).toString(), QStringLiteral("12D3KooWdisc"));
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoverySelectorPopulatedSavesFullState()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantMap status = discoveryStatus(true, true);
        status.insert(QStringLiteral("discover_global"), true);
        status.insert(QStringLiteral("advertise_global"), false);
        status.insert(QStringLiteral("discovery_groups"), QVariantList { QStringLiteral("group-a"), QStringLiteral("legacy-id") });
        status.insert(QStringLiteral("advertise_groups"), QVariantList { QStringLiteral("group-b") });

        QVariantList groups {
            groupRow(QStringLiteral("group-a"), QStringLiteral("Band Practice"),
                     QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"), true, QString()),
            groupRow(QStringLiteral("group-b"), QStringLiteral("Studio"),
                     QStringLiteral("GROUP_TIER_DYADIC"), QStringLiteral("Dyadic / Tier 1"), true, QString()),
            groupRow(QStringLiteral("self-1"), QStringLiteral("My devices"),
                     QStringLiteral("GROUP_TIER_SELF"), QStringLiteral("Self / Tier 0"), false, QStringLiteral("SELF_TIER")),
            groupRow(QStringLiteral("public-1"), QStringLiteral("Open swarm"),
                     QStringLiteral("GROUP_TIER_PUBLIC"), QStringLiteral("Public"), false, QStringLiteral("PUBLIC_TIER")),
        };
        QVariantList stale { staleGroupRow(QStringLiteral("legacy-id")) };
        QVariantMap options = discoveryOptions(groups, stale,
            QVariantList { QStringLiteral("group-a"), QStringLiteral("legacy-id") },
            QVariantList { QStringLiteral("group-b") });

        QObject* dialog = openGroupDiscoveryDialog(bridge, view, status, options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");
        QVERIFY(dialog->property("opened").toBool());
        QCOMPARE(dialog->property("discoverCount").toInt(), 2);
        QCOMPARE(dialog->property("advertiseCount").toInt(), 1);
        QCOMPARE(invokeVisibleRows(dialog), 5);

        QVERIFY(QMetaObject::invokeMethod(dialog, "setDiscoverSelected",
                                          Q_ARG(QVariant, QVariant(QStringLiteral("group-b"))),
                                          Q_ARG(QVariant, QVariant(true))));
        QCOMPARE(dialog->property("discoverCount").toInt(), 3);
        QQuickItem* save = dialogItem(dialog, QStringLiteral("groupDiscoverySaveButton"));
        QVERIFY(save != nullptr);
        QVERIFY(save->property("enabled").toBool());
        QVERIFY(clickItem(save));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(call != nullptr);
        QVERIFY(call->params.value(QStringLiteral("discover_global")).toBool());
        QCOMPARE(call->params.value(QStringLiteral("advertise_global")).toBool(), false);
        const QStringList discover = variantStrings(call->params.value(QStringLiteral("discovery_groups")));
        QCOMPARE(discover.size(), 3);
        QVERIFY(discover.contains(QStringLiteral("group-a")));
        QVERIFY(discover.contains(QStringLiteral("group-b")));
        QVERIFY(discover.contains(QStringLiteral("legacy-id")));
        QCOMPARE(variantStrings(call->params.value(QStringLiteral("advertise_groups"))),
                 QStringList { QStringLiteral("group-b") });

        QVariantList savedDiscover { QStringLiteral("group-a"), QStringLiteral("legacy-id"), QStringLiteral("group-b") };
        bridge.reply(call->requestId, QStringLiteral("debrid.source.discovery.set"), QVariantMap {
            { QStringLiteral("status"), savedDiscoveryStatus(status, savedDiscover, QVariantList { QStringLiteral("group-b") }, true, false) },
        });
        QTest::qWait(30);
        QVERIFY(!dialog->property("opened").toBool());
        QVERIFY2(labelTexts(view).join(QStringLiteral(" ")).contains(QStringLiteral("Discovering in 3 group(s)")),
                 "card summary did not update after save");
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoverySelectorEmptyStateOpensGroups()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantList groups {
            groupRow(QStringLiteral("self-1"), QStringLiteral("My devices"),
                     QStringLiteral("GROUP_TIER_SELF"), QStringLiteral("Self / Tier 0"), false, QStringLiteral("SELF_TIER")),
            groupRow(QStringLiteral("public-1"), QStringLiteral("Open swarm"),
                     QStringLiteral("GROUP_TIER_PUBLIC"), QStringLiteral("Public"), false, QStringLiteral("PUBLIC_TIER")),
        };
        QVariantMap options = discoveryOptions(groups, QVariantList {}, QVariantList {}, QVariantList {});
        QObject* dialog = openGroupDiscoveryDialog(bridge, view, discoveryStatus(true, true), options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");

        QQuickItem* empty = dialogItem(dialog, QStringLiteral("groupDiscoveryEmptyNotice"));
        QVERIFY(empty != nullptr && empty->isVisible());
        QQuickItem* openGroups = dialogItem(dialog, QStringLiteral("groupDiscoveryOpenGroupsButton"));
        QVERIFY(openGroups != nullptr && openGroups->isVisible());
        QSignalSpy spy(view, SIGNAL(openGroupsRequested()));
        QVERIFY(clickItem(openGroups));
        QTest::qWait(20);
        QCOMPARE(spy.count(), 1);
        QVERIFY(!dialog->property("opened").toBool());
        QVERIFY(bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set")) == nullptr);
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoverySearchKeepsSelection()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantList groups {
            groupRow(QStringLiteral("group-a"), QStringLiteral("Alpha"),
                     QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"), true, QString()),
            groupRow(QStringLiteral("group-b"), QStringLiteral("Band Practice"),
                     QStringLiteral("GROUP_TIER_DYADIC"), QStringLiteral("Dyadic / Tier 1"), true, QString()),
            groupRow(QStringLiteral("group-c"), QStringLiteral("Chamber"),
                     QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"), true, QString()),
        };
        QVariantMap options = discoveryOptions(groups, QVariantList {}, QVariantList { QStringLiteral("group-a") }, QVariantList {});
        QObject* dialog = openGroupDiscoveryDialog(bridge, view, discoveryStatus(true, true), options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");
        QCOMPARE(invokeVisibleRows(dialog), 3);

        dialog->setProperty("filterText", QStringLiteral("band"));
        QTest::qWait(20);
        QCOMPARE(invokeVisibleRows(dialog), 1);
        QCOMPARE(dialog->property("discoverCount").toInt(), 1);

        QVERIFY(QMetaObject::invokeMethod(dialog, "setDiscoverSelected",
                                          Q_ARG(QVariant, QVariant(QStringLiteral("group-b"))),
                                          Q_ARG(QVariant, QVariant(true))));
        QCOMPARE(dialog->property("discoverCount").toInt(), 2);
        dialog->setProperty("filterText", QString());
        QTest::qWait(20);
        QCOMPARE(invokeVisibleRows(dialog), 3);
        QCOMPARE(dialog->property("discoverCount").toInt(), 2);
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoveryStaleRequiresExplicitRemoval()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantList groups {
            groupRow(QStringLiteral("group-a"), QStringLiteral("Band Practice"),
                     QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"), true, QString()),
        };
        QVariantMap options = discoveryOptions(groups,
            QVariantList { staleGroupRow(QStringLiteral("legacy-1")) },
            QVariantList { QStringLiteral("group-a"), QStringLiteral("legacy-1") },
            QVariantList {});
        QObject* dialog = openGroupDiscoveryDialog(bridge, view, discoveryStatus(true, true), options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");

        QVERIFY(QMetaObject::invokeMethod(dialog, "setAdvertiseSelected",
                                          Q_ARG(QVariant, QVariant(QStringLiteral("group-a"))),
                                          Q_ARG(QVariant, QVariant(true))));
        QQuickItem* save = dialogItem(dialog, QStringLiteral("groupDiscoverySaveButton"));
        QVERIFY(save != nullptr);
        QVERIFY(clickItem(save));
        QTest::qWait(20);
        const StubCoreBridge::Call* first = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(first != nullptr);
        QVERIFY(variantStrings(first->params.value(QStringLiteral("discovery_groups")))
                    .contains(QStringLiteral("legacy-1")));
        bridge.reply(first->requestId, QStringLiteral("debrid.source.discovery.set"), QVariantMap {
            { QStringLiteral("status"), savedDiscoveryStatus(discoveryStatus(true, true),
                  QVariantList { QStringLiteral("group-a"), QStringLiteral("legacy-1") }, QVariantList {}) },
        });
        QTest::qWait(30);

        QVariantMap options2 = discoveryOptions(groups,
            QVariantList { staleGroupRow(QStringLiteral("legacy-1")), staleGroupRow(QStringLiteral("legacy-2")) },
            QVariantList { QStringLiteral("group-a"), QStringLiteral("legacy-1"), QStringLiteral("legacy-2") },
            QVariantList {});
        QVERIFY(QMetaObject::invokeMethod(view, "openGroupDiscovery"));
        QTest::qWait(20);
        const QString request = bridge.lastRequestIdFor(QStringLiteral("debrid.source.discovery.groups"));
        QVERIFY(!request.isEmpty());
        bridge.reply(request, QStringLiteral("debrid.source.discovery.groups"), options2);
        QTest::qWait(30);
        dialog = view->findChild<QObject*>(QStringLiteral("groupDiscoveryDialog"));
        QVERIFY(dialog != nullptr && dialog->property("opened").toBool());
        QVERIFY(QMetaObject::invokeMethod(dialog, "removeAllStale"));
        save = dialogItem(dialog, QStringLiteral("groupDiscoverySaveButton"));
        QVERIFY(save != nullptr);
        QVERIFY(clickItem(save));
        QTest::qWait(20);
        const StubCoreBridge::Call* second = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(second != nullptr);
        QCOMPARE(variantStrings(second->params.value(QStringLiteral("discovery_groups"))),
                 QStringList { QStringLiteral("group-a") });
        verifyNoWarnings(harness.warnings);
    }

    void globalToggleSendsFullGroupState()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantMap status = discoveryStatus(true, true);
        status.insert(QStringLiteral("discovery_groups"), QVariantList { QStringLiteral("group-a") });
        status.insert(QStringLiteral("advertise_groups"), QVariantList { QStringLiteral("group-b") });
        QVERIFY(QMetaObject::invokeMethod(view, "applyDebridSourceStatus", Q_ARG(QVariant, QVariant(status))));
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view, "setSourceDiscovery", Q_ARG(QVariant, true), Q_ARG(QVariant, false)));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(call != nullptr);
        QVERIFY(call->params.value(QStringLiteral("discover_global")).toBool());
        QCOMPARE(call->params.value(QStringLiteral("advertise_global")).toBool(), false);
        QCOMPARE(variantStrings(call->params.value(QStringLiteral("discovery_groups"))),
                 QStringList { QStringLiteral("group-a") });
        QCOMPARE(variantStrings(call->params.value(QStringLiteral("advertise_groups"))),
                 QStringList { QStringLiteral("group-b") });
        QCOMPARE(view->property("sourceDiscoverySaveSource").toString(), QStringLiteral("global"));
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoveryUnsupportedDaemonShowsUpgradeNotice()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantMap status = sourceStatus(true, true);
        status.insert(QStringLiteral("discovery_editable"), true);
        status.insert(QStringLiteral("discovery_loaded"), true);
        status.insert(QStringLiteral("group_discovery_supported"), false);
        status.insert(QStringLiteral("group_discovery_reason"), QStringLiteral("DAEMON_TOO_OLD"));
        QVERIFY(QMetaObject::invokeMethod(view, "applyDebridSourceStatus", Q_ARG(QVariant, QVariant(status))));
        QTest::qWait(30);

        QQuickItem* notice = firstItem(view, QStringLiteral("debridSourceGroupSupportNotice"));
        QVERIFY(notice != nullptr && notice->isVisible());
        QVERIFY2(notice->property("text").toString().contains(QStringLiteral("0.23.0")),
                 qPrintable(notice->property("text").toString()));
        QQuickItem* manage = firstItem(view, QStringLiteral("debridSourceGroupManageButton"));
        QVERIFY(manage != nullptr);
        QVERIFY(!manage->property("enabled").toBool());

        const int before = bridge.requestCount(QStringLiteral("debrid.source.discovery.groups"));
        QVERIFY(QMetaObject::invokeMethod(view, "openGroupDiscovery"));
        QTest::qWait(20);
        QCOMPARE(bridge.requestCount(QStringLiteral("debrid.source.discovery.groups")), before);
        QObject* dialog = view->findChild<QObject*>(QStringLiteral("groupDiscoveryDialog"));
        QVERIFY(dialog != nullptr);
        QVERIFY(!dialog->property("opened").toBool());

        QVERIFY(QMetaObject::invokeMethod(view, "setSourceDiscovery", Q_ARG(QVariant, true), Q_ARG(QVariant, false)));
        QTest::qWait(20);
        QVERIFY(bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set")) != nullptr);
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoveryOfflineShowsCachedReadOnly()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantMap status = sourceStatus(true, true);
        status.insert(QStringLiteral("daemon_connected"), false);
        status.insert(QStringLiteral("discovery_editable"), false);
        status.insert(QStringLiteral("discovery_loaded"), true);
        status.insert(QStringLiteral("group_discovery_supported"), false);
        status.insert(QStringLiteral("group_discovery_reason"), QStringLiteral("DAEMON_OFFLINE"));
        status.insert(QStringLiteral("discovery_groups"), QVariantList { QStringLiteral("group-a") });
        status.insert(QStringLiteral("advertise_groups"), QVariantList {});
        QVERIFY(QMetaObject::invokeMethod(view, "applyDebridSourceStatus", Q_ARG(QVariant, QVariant(status))));
        QTest::qWait(30);

        QQuickItem* summary = firstItem(view, QStringLiteral("debridSourceGroupSummary"));
        QVERIFY(summary != nullptr);
        QVERIFY2(summary->property("text").toString().contains(QStringLiteral("Discovering in 1 group(s)")),
                 qPrintable(summary->property("text").toString()));
        QQuickItem* notice = firstItem(view, QStringLiteral("debridSourceGroupSupportNotice"));
        QVERIFY(notice != nullptr && notice->isVisible());
        QVERIFY2(notice->property("text").toString().contains(QStringLiteral("offline")),
                 qPrintable(notice->property("text").toString()));
        QQuickItem* manage = firstItem(view, QStringLiteral("debridSourceGroupManageButton"));
        QVERIFY(manage != nullptr);
        QVERIFY(!manage->property("enabled").toBool());

        const int before = bridge.requestCount(QStringLiteral("debrid.source.discovery.groups"));
        QVERIFY(QMetaObject::invokeMethod(view, "openGroupDiscovery"));
        QTest::qWait(20);
        QCOMPARE(bridge.requestCount(QStringLiteral("debrid.source.discovery.groups")), before);
        QVERIFY(bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set")) == nullptr);
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoverySaveFailureKeepsStagedState()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantList groups {
            groupRow(QStringLiteral("group-a"), QStringLiteral("Band Practice"),
                     QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"), true, QString()),
            groupRow(QStringLiteral("group-b"), QStringLiteral("Studio"),
                     QStringLiteral("GROUP_TIER_DYADIC"), QStringLiteral("Dyadic / Tier 1"), true, QString()),
        };
        QVariantMap options = discoveryOptions(groups, QVariantList {}, QVariantList {}, QVariantList {});
        QObject* dialog = openGroupDiscoveryDialog(bridge, view, discoveryStatus(true, true), options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");

        QVERIFY(QMetaObject::invokeMethod(dialog, "setDiscoverSelected",
                                          Q_ARG(QVariant, QVariant(QStringLiteral("group-b"))),
                                          Q_ARG(QVariant, QVariant(true))));
        QQuickItem* save = dialogItem(dialog, QStringLiteral("groupDiscoverySaveButton"));
        QVERIFY(save != nullptr);
        QVERIFY(clickItem(save));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(call != nullptr);
        bridge.fail(call->requestId, QStringLiteral("debrid.source.discovery.set"),
                    QStringLiteral("Could not save discovery preferences."));
        QTest::qWait(30);

        QVERIFY(dialog->property("opened").toBool());
        QQuickItem* error = dialogItem(dialog, QStringLiteral("groupDiscoveryErrorNotice"));
        QVERIFY(error != nullptr && error->isVisible());
        QVERIFY2(error->property("text").toString().contains(QStringLiteral("Could not save")),
                 qPrintable(error->property("text").toString()));
        QVERIFY(dialog->property("dirty").toBool());
        QQuickItem* toggle = dialogItem(dialog, QStringLiteral("groupDiscoveryDiscoverToggle_1"));
        QVERIFY(toggle != nullptr);
        QVERIFY(toggle->property("checked").toBool());
        save = dialogItem(dialog, QStringLiteral("groupDiscoverySaveButton"));
        QVERIFY(save != nullptr && save->property("enabled").toBool());

        QVERIFY(clickItem(save));
        QTest::qWait(20);
        QCOMPARE(bridge.requestCount(QStringLiteral("debrid.source.discovery.set")), 2);
        const StubCoreBridge::Call* retry = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(retry != nullptr);
        QVERIFY(variantStrings(retry->params.value(QStringLiteral("discovery_groups")))
                    .contains(QStringLiteral("group-b")));
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoveryLimitBlocksSave()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantList groups;
        QVariantList ids;
        for (int i = 0; i < 33; ++i) {
            const QString id = QStringLiteral("g%1").arg(i);
            groups.append(groupRow(id, QStringLiteral("Group %1").arg(i),
                                   QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"),
                                   true, QString()));
            ids.append(id);
        }
        QVariantMap options = discoveryOptions(groups, QVariantList {}, ids, QVariantList {});
        QObject* dialog = openGroupDiscoveryDialog(bridge, view, discoveryStatus(true, true), options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");
        QCOMPARE(dialog->property("discoverCount").toInt(), 33);

        QQuickItem* limit = dialogItem(dialog, QStringLiteral("groupDiscoveryLimitNotice"));
        QVERIFY(limit != nullptr && limit->isVisible());
        QVERIFY2(limit->property("text").toString().contains(QStringLiteral("32")),
                 qPrintable(limit->property("text").toString()));
        QQuickItem* save = dialogItem(dialog, QStringLiteral("groupDiscoverySaveButton"));
        QVERIFY(save != nullptr);
        QVERIFY(!save->property("enabled").toBool());

        QVERIFY(QMetaObject::invokeMethod(dialog, "setDiscoverSelected",
                                          Q_ARG(QVariant, QVariant(QStringLiteral("g0"))),
                                          Q_ARG(QVariant, QVariant(false))));
        QCOMPARE(dialog->property("discoverCount").toInt(), 32);
        QVERIFY(save->property("enabled").toBool());
        QVERIFY(clickItem(save));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(call != nullptr);
        QCOMPARE(variantStrings(call->params.value(QStringLiteral("discovery_groups"))).size(), 32);
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoveryAccessibleNamesAndNoIdFields()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantList groups {
            groupRow(QStringLiteral("group-a"), QStringLiteral("Band Practice"),
                     QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"), true, QString()),
        };
        QVariantMap options = discoveryOptions(groups, QVariantList {}, QVariantList {}, QVariantList {});
        QObject* dialog = openGroupDiscoveryDialog(bridge, view, discoveryStatus(true, true), options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");

        QQuickItem* toggle = dialogItem(dialog, QStringLiteral("groupDiscoveryDiscoverToggle_0"));
        QVERIFY(toggle != nullptr);
        const QString name = accessibleName(toggle);
        QVERIFY2(name.contains(QStringLiteral("Band Practice")), qPrintable(name));
        QVERIFY2(name.contains(QStringLiteral("Discover")), qPrintable(name));

        QVERIFY(findItems(view, QStringLiteral("debridSourceDiscoveryGroupsField")).isEmpty());
        QVERIFY(findItems(view, QStringLiteral("debridSourceAdvertiseGroupsField")).isEmpty());
        QVERIFY(findItems(view, QStringLiteral("debridSourceGroupsSaveButton")).isEmpty());

        const QString addonsSource = readSourceFile(QStringLiteral("views/AddonsView.qml"));
        QVERIFY(!addonsSource.isEmpty());
        for (const QString& token : { QStringLiteral("parseGroupList"),
                                      QStringLiteral("comma-separated IDs"),
                                      QStringLiteral("debridSourceDiscoveryGroupsField"),
                                      QStringLiteral("debridSourceAdvertiseGroupsField"),
                                      QStringLiteral("debridSourceGroupsSaveButton") }) {
            QVERIFY2(!addonsSource.contains(token), qPrintable(QStringLiteral("AddonsView still contains %1").arg(token)));
        }
        const QString dialogSource = readSourceFile(QStringLiteral("components/GroupDiscoveryDialog.qml"));
        QVERIFY(!dialogSource.isEmpty());
        QVERIFY(dialogSource.contains(QStringLiteral("groupDiscoveryDiscoverToggle_")));
        QVERIFY2(!dialogSource.contains(QStringLiteral("parseGroupList")), "dialog parses group IDs");
        verifyNoWarnings(harness.warnings);
    }

    void globalToggleFailureRestoresSwitch()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");
        QVERIFY(QMetaObject::invokeMethod(view, "applyDebridSourceStatus",
                                          Q_ARG(QVariant, QVariant(discoveryStatus(true, true)))));
        QTest::qWait(30);
        QVERIFY(!view->property("sourceDiscoverGlobal").toBool());

        QVERIFY(QMetaObject::invokeMethod(view, "setSourceDiscovery", Q_ARG(QVariant, true), Q_ARG(QVariant, false)));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(call != nullptr);
        QVERIFY(view->property("sourceDiscoverGlobal").toBool());
        bridge.fail(call->requestId, QStringLiteral("debrid.source.discovery.set"),
                    QStringLiteral("Could not save the discovery switch."));
        QTest::qWait(30);
        QVERIFY(!view->property("sourceDiscoverGlobal").toBool());
        QVERIFY2(view->property("sourceMessage").toString().contains(QStringLiteral("Could not save")),
                 qPrintable(view->property("sourceMessage").toString()));
        verifyNoWarnings(harness.warnings);
    }

    void groupDiscoverySaveBusyDisablesControls()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");

        QVariantList groups {
            groupRow(QStringLiteral("group-a"), QStringLiteral("Band Practice"),
                     QStringLiteral("GROUP_TIER_PRIVATE"), QStringLiteral("Private / Tier N"), true, QString()),
            groupRow(QStringLiteral("group-b"), QStringLiteral("Studio"),
                     QStringLiteral("GROUP_TIER_DYADIC"), QStringLiteral("Dyadic / Tier 1"), true, QString()),
        };
        QVariantMap options = discoveryOptions(groups, QVariantList {}, QVariantList {}, QVariantList {});
        QObject* dialog = openGroupDiscoveryDialog(bridge, view, discoveryStatus(true, true), options);
        QVERIFY2(dialog != nullptr, "group discovery dialog did not open");

        QVERIFY(QMetaObject::invokeMethod(dialog, "setDiscoverSelected",
                                          Q_ARG(QVariant, QVariant(QStringLiteral("group-b"))),
                                          Q_ARG(QVariant, QVariant(true))));
        QQuickItem* save = dialogItem(dialog, QStringLiteral("groupDiscoverySaveButton"));
        QVERIFY(save != nullptr);
        QVERIFY(clickItem(save));
        QTest::qWait(20);
        QVERIFY(dialog->property("busy").toBool());
        QVERIFY(!save->property("enabled").toBool());
        QQuickItem* toggle = dialogItem(dialog, QStringLiteral("groupDiscoveryDiscoverToggle_0"));
        QVERIFY(toggle != nullptr);
        QVERIFY(!toggle->property("enabled").toBool());

        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(call != nullptr);
        bridge.reply(call->requestId, QStringLiteral("debrid.source.discovery.set"), QVariantMap {
            { QStringLiteral("status"), savedDiscoveryStatus(discoveryStatus(true, true),
                  QVariantList { QStringLiteral("group-b") }, QVariantList {}) },
        });
        QTest::qWait(30);
        QVERIFY(!dialog->property("opened").toBool());
        QVERIFY2(labelTexts(view).join(QStringLiteral(" ")).contains(QStringLiteral("Discovering in 1 group(s)")),
                 "card summary did not update after save");
        verifyNoWarnings(harness.warnings);
    }

    void hintRegistryHasM26Entries()
    {
        Harness harness;
        QObject* registry = harness.singleton(QStringLiteral("HintRegistry"));
        QVERIFY(registry != nullptr);
        QVariant keys;
        QMetaObject::invokeMethod(registry, "keys", Q_RETURN_ARG(QVariant, keys));
        const QStringList keyList = keys.toStringList();
        for (const QString& expected : {
                 QStringLiteral("debridSourceConsentSwitch"),
                 QStringLiteral("debridSourceServeToggle_"),
                 QStringLiteral("sourcePeerAddButton"),
                 QStringLiteral("sourceRequestPlay_"),
                 QStringLiteral("sourceRequestStopWaiting_"),
                 QStringLiteral("sourceRequestCancel_"),
                 QStringLiteral("debridSourceConfigEditButton"),
                 QStringLiteral("debridSourceConfigDialogSave"),
                 QStringLiteral("debridSourceDiscoverGlobalSwitch"),
                 QStringLiteral("debridSourceGrantImportButton"),
                 QStringLiteral("debridSourceGroupSummary"),
                 QStringLiteral("debridSourceGroupManageButton"),
                 QStringLiteral("debridSourceGroupSupportNotice"),
                 QStringLiteral("groupDiscoverySearchField"),
                 QStringLiteral("groupDiscoveryDiscoverToggle_"),
                 QStringLiteral("groupDiscoveryAdvertiseToggle_"),
                 QStringLiteral("groupDiscoveryStaleRemove_"),
                 QStringLiteral("groupDiscoverySaveButton"),
                 QStringLiteral("groupDiscoveryCancelButton"),
                 QStringLiteral("groupDiscoveryOpenGroupsButton"),
                 QStringLiteral("debridSourceCopyUserId_"),
                 QStringLiteral("debridSourceIndexerLookupSwitch"),
             }) {
            QVERIFY2(keyList.contains(expected), qPrintable(QStringLiteral("missing %1").arg(expected)));
        }
    }

    void metainfoLookupToggleAndCopy()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY2(ok && view != nullptr, "AddonsView failed to instantiate");
        view->setProperty("sourceStatus", sourceStatus(true, true));
        view->setProperty("sourceIndexerLookupAvailable", true);
        view->setProperty("sourceIndexerLookup", true);
        QTest::qWait(30);

        QQuickItem* toggle = firstItem(view, QStringLiteral("debridSourceIndexerLookupSwitch"));
        QVERIFY(toggle != nullptr);
        QVERIFY(toggle->property("checked").toBool());
        QVERIFY(toggle->property("enabled").toBool());
        QVERIFY2(labelTexts(view).join(QStringLiteral(" ")).contains(QStringLiteral("Torznab indexers")),
                 "privacy copy must name the configured indexers");

        QVERIFY(QMetaObject::invokeMethod(view, "setSourceIndexerLookup", Q_ARG(QVariant, false)));
        QTest::qWait(20);
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("debrid.source.indexer_lookup.set"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("enabled")).toBool(), false);

        bridge.reply(call->requestId, QStringLiteral("debrid.source.indexer_lookup.set"), QVariantMap {
            { QStringLiteral("indexer_lookup_enabled"), false },
            { QStringLiteral("indexer_lookup_available"), true },
        });
        QTest::qWait(20);
        QVERIFY(!view->property("sourceIndexerLookup").toBool());

        view->setProperty("sourceIndexerLookupAvailable", false);
        QTest::qWait(20);
        QVERIFY(!toggle->property("enabled").toBool());
        QQuickItem* unavailable = firstItem(view, QStringLiteral("debridSourceIndexerLookupUnavailable"));
        QVERIFY(unavailable != nullptr);
        QVERIFY(unavailable->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void renderedTextHasNoSecret()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("debrid_source"), true } }, QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"), ok);
        QVERIFY(ok && view != nullptr);
        view->setProperty("sourceStatus", sourceStatus(true, true));
        view->setProperty("sourcePeers", QVariantList {
            QVariantMap {
                { QStringLiteral("id"), QStringLiteral("sp_1") },
                { QStringLiteral("label"), QStringLiteral("Box") },
                { QStringLiteral("peer_id"), QStringLiteral("12D3KooWpeer") },
            },
        });
        QTest::qWait(30);
        QQuickItem* sourceCard = firstItem(view, QStringLiteral("debridSourceCard"));
        QQuickItem* peersCard = firstItem(view, QStringLiteral("sourcePeersCard"));
        QVERIFY(sourceCard != nullptr && peersCard != nullptr);
        QStringList texts = labelTexts(sourceCard);
        texts.append(labelTexts(peersCard));
        for (const QString& text : texts) {
            const QString lower = text.toLower();
            QVERIFY2(!lower.contains(QStringLiteral("https://")), qPrintable(text));
            QVERIFY2(!lower.contains(QStringLiteral("http://")), qPrintable(text));
            QVERIFY2(!lower.contains(QStringLiteral("authorization")), qPrintable(text));
            QVERIFY2(!lower.contains(QStringLiteral("bearer ")), qPrintable(text));
        }
        verifyNoWarnings(harness.warnings);
    }
};

QTEST_MAIN(TestM26Ui)
#include "test_m26_ui.moc"
