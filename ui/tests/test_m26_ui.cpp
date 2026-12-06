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
        QQuickItem* concurrency = dialog->findChild<QQuickItem*>(QStringLiteral("debridSourceConfigConcurrency"));
        QVERIFY(concurrency != nullptr);
        concurrency->setProperty("text", QStringLiteral("3"));
        QQuickItem* save = dialog->findChild<QQuickItem*>(QStringLiteral("debridSourceConfigDialogSave"));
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
        QVariantMap status = sourceStatus(true, true);
        status.insert(QStringLiteral("discovery_editable"), true);
        status.insert(QStringLiteral("discovered_peers"), QVariantList {
            QVariantMap {
                { QStringLiteral("peer_id"), QStringLiteral("12D3KooWdisc") },
                { QStringLiteral("user_id"), QStringLiteral("u-disc") },
                { QStringLiteral("addresses"), QVariantList { QStringLiteral("/ip4/203.0.113.5/tcp/4001/p2p/12D3KooWdisc") } },
                { QStringLiteral("scope"), QStringLiteral("GLOBAL") },
            },
        });
        QVERIFY(QMetaObject::invokeMethod(view, "applyDebridSourceStatus", Q_ARG(QVariant, QVariant(status))));
        QTest::qWait(30);

        QQuickItem* discover = firstItem(view, QStringLiteral("debridSourceDiscoverGlobalSwitch"));
        QVERIFY(discover != nullptr);
        QVERIFY(QMetaObject::invokeMethod(view, "setSourceDiscovery", Q_ARG(QVariant, true), Q_ARG(QVariant, false)));
        QTest::qWait(20);
        const StubCoreBridge::Call* setCall = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(setCall != nullptr);
        QVERIFY(setCall->params.value(QStringLiteral("discover_global")).toBool());

        QQuickItem* groupsField = firstItem(view, QStringLiteral("debridSourceDiscoveryGroupsField"));
        QVERIFY(groupsField != nullptr);
        view->setProperty("sourceDiscoveryGroupsText", QStringLiteral("group-a, group-b"));
        view->setProperty("sourceAdvertiseGroupsText", QStringLiteral("group-b"));
        QVERIFY(QMetaObject::invokeMethod(view, "setSourceDiscoveryGroups"));
        QTest::qWait(20);
        const StubCoreBridge::Call* groupCall = bridge.lastCallFor(QStringLiteral("debrid.source.discovery.set"));
        QVERIFY(groupCall != nullptr);
        const QVariantList discoverGroups = groupCall->params.value(QStringLiteral("discovery_groups")).toList();
        QCOMPARE(discoverGroups.size(), 2);
        QCOMPARE(discoverGroups.at(0).toString(), QStringLiteral("group-a"));
        const QVariantList advertiseGroups = groupCall->params.value(QStringLiteral("advertise_groups")).toList();
        QCOMPARE(advertiseGroups.size(), 1);
        QCOMPARE(advertiseGroups.at(0).toString(), QStringLiteral("group-b"));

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
                 QStringLiteral("debridSourceGroupsSaveButton"),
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
