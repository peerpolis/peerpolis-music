// UI Milestone 61 offscreen tests: the Transfers surface (downloads + uploads),
// direction badges, honest zero-peer seeding, the per-transfer detail sheet and
// the Core M32 peer table with its capability gate. The view must never start,
// stop or limit a transfer on its own.
#include "test_keyboard_harness.h"

#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

namespace {

const QString kGroupID = QStringLiteral("grp-transfers");
const QString kInfoHash = QStringLiteral("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef");

QQuickItem* findByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findByName(child, name)) return hit;
    }
    return nullptr;
}

class Host {
public:
    Host()
    {
        window.resize(960, 720);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QVariantMap seedRow(const QString& hash, int peers, int uploadBps, bool hasPeerDetail = true)
{
    QVariantMap row;
    row.insert(QStringLiteral("download_id"), QStringLiteral("swarm:") + hash);
    row.insert(QStringLiteral("scope_key"), QStringLiteral("swarm:") + hash);
    row.insert(QStringLiteral("kind"), QStringLiteral("seeding"));
    row.insert(QStringLiteral("direction"), QStringLiteral("up"));
    row.insert(QStringLiteral("direction_label"), QStringLiteral("Upload"));
    row.insert(QStringLiteral("title"), hash.left(12));
    row.insert(QStringLiteral("subtitle"), QStringLiteral("Group swarm"));
    row.insert(QStringLiteral("state"), QStringLiteral("seeding"));
    row.insert(QStringLiteral("peer_state"), peers > 0 ? QStringLiteral("active") : QStringLiteral("waiting"));
    row.insert(QStringLiteral("client_plane"), QStringLiteral("private"));
    row.insert(QStringLiteral("group_id"), kGroupID);
    row.insert(QStringLiteral("info_hash_v2_hex"), hasPeerDetail ? kInfoHash : QString());
    row.insert(QStringLiteral("has_peer_detail"), hasPeerDetail);
    row.insert(QStringLiteral("upload_bps"), uploadBps);
    row.insert(QStringLiteral("download_bps"), 0);
    row.insert(QStringLiteral("rate_bps"), uploadBps);
    row.insert(QStringLiteral("peers"), peers);
    row.insert(QStringLiteral("seeders"), peers > 0 ? 1 : 0);
    row.insert(QStringLiteral("bytes_done"), 50);
    row.insert(QStringLiteral("bytes_total"), 100);
    row.insert(QStringLiteral("progress_percent"), 50);
    row.insert(QStringLiteral("source_labels"), QVariantList{QStringLiteral("Group swarm"), QStringLiteral("Seeding")});
    row.insert(QStringLiteral("availability_label"), QStringLiteral("Seeding"));
    row.insert(QStringLiteral("actions"), QVariantMap{});
    row.insert(QStringLiteral("items"), QVariantList{});
    return row;
}

QVariantMap downloadRow(const QString& id, bool hasPeerDetail = false)
{
    QVariantMap row;
    row.insert(QStringLiteral("download_id"), id);
    row.insert(QStringLiteral("kind"), QStringLiteral("download"));
    row.insert(QStringLiteral("direction"), QStringLiteral("down"));
    row.insert(QStringLiteral("direction_label"), QStringLiteral("Download"));
    row.insert(QStringLiteral("title"), QStringLiteral("Discovery"));
    row.insert(QStringLiteral("subtitle"), QStringLiteral("Daft Punk"));
    row.insert(QStringLiteral("state"), QStringLiteral("active"));
    row.insert(QStringLiteral("rate_bps"), 4096);
    row.insert(QStringLiteral("download_bps"), 4096);
    row.insert(QStringLiteral("upload_bps"), 512);
    row.insert(QStringLiteral("peers"), 3);
    row.insert(QStringLiteral("seeders"), 2);
    row.insert(QStringLiteral("total_tracks"), 14);
    row.insert(QStringLiteral("completed_tracks"), 5);
    row.insert(QStringLiteral("source_labels"), QVariantList{QStringLiteral("Group swarm")});
    row.insert(QStringLiteral("availability_label"), QStringLiteral("Group sources"));
    row.insert(QStringLiteral("has_peer_detail"), hasPeerDetail);
    row.insert(QStringLiteral("group_id"), hasPeerDetail ? kGroupID : QString());
    row.insert(QStringLiteral("info_hash_v2_hex"), hasPeerDetail ? kInfoHash : QString());
    QVariantMap actions;
    actions.insert(QStringLiteral("cancel"), true);
    actions.insert(QStringLiteral("pause"), true);
    row.insert(QStringLiteral("actions"), actions);
    row.insert(QStringLiteral("items"), QVariantList{});
    return row;
}

QVariantMap transfersPayload(const QVariantList& rows, int uploads)
{
    QVariantMap counts;
    counts.insert(QStringLiteral("active_tab"), rows.size());
    counts.insert(QStringLiteral("completed_tab"), 1);
    counts.insert(QStringLiteral("failed_tab"), 0);
    QVariantMap bandwidth;
    bandwidth.insert(QStringLiteral("download_bps"), 4096);
    bandwidth.insert(QStringLiteral("upload_bps"), 2048);
    QVariantMap data;
    data.insert(QStringLiteral("rows"), rows);
    data.insert(QStringLiteral("counts"), counts);
    data.insert(QStringLiteral("storage"), QVariantMap{
        {QStringLiteral("offline_dir"), QStringLiteral("/tmp/offline")},
        {QStringLiteral("used_bytes"), 100},
        {QStringLiteral("free_bytes"), 1000},
    });
    data.insert(QStringLiteral("bandwidth"), bandwidth);
    data.insert(QStringLiteral("uploads_count"), uploads);
    data.insert(QStringLiteral("has_uploads"), uploads > 0);
    return data;
}

QVariantMap peerPayload(const QVariantList& peers, bool truncated = false)
{
    QVariantMap data;
    data.insert(QStringLiteral("group_id"), kGroupID);
    data.insert(QStringLiteral("info_hash_v2_hex"), kInfoHash);
    data.insert(QStringLiteral("client_plane"), QStringLiteral("private"));
    data.insert(QStringLiteral("connected_peers"), peers.size());
    data.insert(QStringLiteral("peers"), peers);
    data.insert(QStringLiteral("peers_total"), peers.size());
    data.insert(QStringLiteral("truncated"), truncated);
    return data;
}

QVariantMap statsPayload(int active)
{
    QVariantMap data = transfersPayload(QVariantList{}, 0);
    QVariantMap counts;
    counts.insert(QStringLiteral("active_tab"), active);
    counts.insert(QStringLiteral("completed_tab"), 1);
    counts.insert(QStringLiteral("failed_tab"), 0);
    data.insert(QStringLiteral("counts"), counts);
    return data;
}

QVariantMap peer(int index, bool seeder)
{
    QVariantMap map;
    map.insert(QStringLiteral("peer_id_short"), QStringLiteral("peer-%1").arg(index));
    map.insert(QStringLiteral("addr"), QStringLiteral("203.0.113.%1:6881").arg(index));
    map.insert(QStringLiteral("client"), QStringLiteral("qBittorrent/5"));
    map.insert(QStringLiteral("progress_permille"), 500 + index);
    map.insert(QStringLiteral("download_bps"), 1024);
    map.insert(QStringLiteral("upload_bps"), 256);
    map.insert(QStringLiteral("seeder"), seeder);
    map.insert(QStringLiteral("relayed"), false);
    map.insert(QStringLiteral("encrypted"), true);
    return map;
}

} // namespace

class TestM61Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void titleTabsAndListCommandAreTransfers();
    void uploadRowsRenderDirectionRateAndZeroPeerCopy();
    void detailSheetShowsAggregatesAndPeers();
    void detailSheetGatesOnCoreCapability();
    void detailSheetExplainsMissingPeerIdentity();
    void aliasLoadsAndNeverMutatesTransfers();
};

void TestM61Ui::titleTabsAndListCommandAreTransfers()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QVERIFY2(bridge.lastCallFor(QStringLiteral("transfers.list")) != nullptr,
             "the Transfers view must request transfers.list");
    QVERIFY2(bridge.lastCallFor(QStringLiteral("downloads.list")) == nullptr,
             "the view must not keep requesting the legacy downloads.list command");

    auto* title = findByName(view.get(), QStringLiteral("transfersTitle"));
    QVERIFY(title != nullptr);
    QCOMPARE(title->property("text").toString(), QStringLiteral("Transfers"));

    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.list")),
                 QStringLiteral("transfers.list"),
                 transfersPayload(QVariantList{seedRow(QStringLiteral("aaaabbbbcccc"), 0, 0)}, 1));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.stats")),
                 QStringLiteral("downloads.stats"), statsPayload(1));
    QTest::qWait(40);

    QVariant activeCount;
    QMetaObject::invokeMethod(view.get(), "countFor", Q_RETURN_ARG(QVariant, activeCount),
                              Q_ARG(QVariant, QStringLiteral("active")));
    QCOMPARE(activeCount.toInt(), 1);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "switchTab", Q_ARG(QVariant, QStringLiteral("completed"))));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("transfers.list"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("tab")).toString(), QStringLiteral("completed"));
    QCOMPARE(view->property("activeTab").toString(), QStringLiteral("completed"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM61Ui::uploadRowsRenderDirectionRateAndZeroPeerCopy()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    const QString hash = QStringLiteral("aaaabbbbccccddddeeeeffff00001111");
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.list")),
                 QStringLiteral("transfers.list"),
                 transfersPayload(QVariantList{
                     seedRow(hash, 0, 0),
                     downloadRow(QStringLiteral("dl-1")),
                 }, 1));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.stats")),
                 QStringLiteral("downloads.stats"), transfersPayload(QVariantList{}, 0));
    QTest::qWait(40);

    auto* direction = findByName(view.get(), QStringLiteral("transferDirection_swarm:") + hash);
    QVERIFY(direction != nullptr);
    QVERIFY2(direction->property("stateName").toString() == QStringLiteral("Upload"),
             "the upload row must carry an Upload direction badge");
    QVERIFY2(direction->property("stateHint").toString().contains(QStringLiteral("uploading")),
             "the upload badge must describe uploading");

    auto* wait = findByName(view.get(), QStringLiteral("transferSeedingWait_swarm:") + hash);
    QVERIFY(wait != nullptr);
    QVERIFY(wait->isVisible());
    QCOMPARE(wait->property("text").toString(), QStringLiteral("Seeding — waiting for peers"));

    auto* peersLabel = findByName(view.get(), QStringLiteral("transferPeers_swarm:") + hash);
    QVERIFY(peersLabel != nullptr);
    QVERIFY(peersLabel->isVisible());
    QVERIFY2(peersLabel->property("text").toString().contains(QStringLiteral("0 peers")),
             "zero-peer seeding must state its peer count, not hide it");

    auto* detailButton = findByName(view.get(), QStringLiteral("transferDetailButton_swarm:") + hash);
    QVERIFY(detailButton != nullptr);
    QVERIFY(detailButton->isVisible());

    auto* downloadDirection = findByName(view.get(), QStringLiteral("transferDirection_dl-1"));
    QVERIFY(downloadDirection != nullptr);
    QCOMPARE(downloadDirection->property("stateName").toString(), QStringLiteral("Download"));

    auto* downloadRate = findByName(view.get(), QStringLiteral("transferRate_dl-1"));
    QVERIFY(downloadRate != nullptr);
    QVERIFY(downloadRate->isVisible());
    QVERIFY(downloadRate->property("text").toString().contains(QStringLiteral("/s")));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM61Ui::detailSheetShowsAggregatesAndPeers()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    const QVariantMap row = seedRow(QStringLiteral("aaaabbbbcccc"), 2, 2048);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail", Q_ARG(QVariant, row)));
    QTest::qWait(20);

    const StubCoreBridge::Call* peersCall = bridge.lastCallFor(QStringLiteral("transfers.peers"));
    QVERIFY2(peersCall != nullptr, "the detail sheet must ask for Core M32 peers");
    QCOMPARE(peersCall->params.value(QStringLiteral("group_id")).toString(), kGroupID);
    QCOMPARE(peersCall->params.value(QStringLiteral("info_hash_v2_hex")).toString(), kInfoHash);
    QCOMPARE(peersCall->params.value(QStringLiteral("limit")).toInt(), 200);

    auto* sheet = view->findChild<QObject*>(QStringLiteral("transferDetailSheet"));
    QVERIFY(sheet != nullptr);
    QCOMPARE(sheet->property("rowData").toMap().value(QStringLiteral("direction")).toString(), QStringLiteral("up"));

    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.peers")),
                 QStringLiteral("transfers.peers"),
                 peerPayload(QVariantList{peer(1, true), peer(2, false)}));
    QTest::qWait(40);
    QCOMPARE(sheet->property("peers").toList().size(), 2);
    QVERIFY(sheet->property("peersError").toString().isEmpty());

    auto* firstPeer = findByName(host.window.contentItem(), QStringLiteral("transferPeerRow_0"));
    QVERIFY2(firstPeer != nullptr, "the peer table must render the returned rows");
    auto* firstAddr = findByName(host.window.contentItem(), QStringLiteral("transferPeerClient_0"));
    QVERIFY(firstAddr != nullptr);
    QCOMPARE(firstAddr->property("text").toString(), QStringLiteral("qBittorrent/5"));
    auto* flags = findByName(host.window.contentItem(), QStringLiteral("transferPeerFlags_0"));
    QVERIFY(flags != nullptr);
    QVERIFY(flags->property("text").toString().contains(QStringLiteral("Seeder")));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM61Ui::detailSheetGatesOnCoreCapability()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail",
                                      Q_ARG(QVariant, seedRow(QStringLiteral("aaaabbbbcccc"), 1, 1024))));
    QTest::qWait(20);
    bridge.failWithCode(bridge.lastRequestIdFor(QStringLiteral("transfers.peers")),
                        QStringLiteral("transfers.peers"),
                        QStringLiteral("Update PeerPolis Core to see connected peers."),
                        QStringLiteral("unsupported"));
    QTest::qWait(40);

    auto* sheet = view->findChild<QObject*>(QStringLiteral("transferDetailSheet"));
    QVERIFY(sheet != nullptr);
    QVERIFY2(sheet->property("peers").toList().isEmpty(), "an unsupported daemon must not invent peers");
    QVERIFY2(sheet->property("peersNotice").toString().contains(QStringLiteral("Update PeerPolis Core")),
             qPrintable(sheet->property("peersNotice").toString()));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM61Ui::detailSheetExplainsMissingPeerIdentity()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    const int before = bridge.requestCount(QStringLiteral("transfers.peers"));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail", Q_ARG(QVariant, downloadRow(QStringLiteral("dl-2")))));
    QTest::qWait(30);
    QCOMPARE(bridge.requestCount(QStringLiteral("transfers.peers")), before);
    auto* sheet = view->findChild<QObject*>(QStringLiteral("transferDetailSheet"));
    QVERIFY(sheet != nullptr);
    QVERIFY2(sheet->property("peersNotice").toString().contains(QStringLiteral("does not report a group and info hash")),
             qPrintable(sheet->property("peersNotice").toString()));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM61Ui::aliasLoadsAndNeverMutatesTransfers()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("DownloadsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    auto* title = findByName(view.get(), QStringLiteral("transfersTitle"));
    QVERIFY2(title != nullptr, "the DownloadsView alias must still render the Transfers surface");
    QCOMPARE(title->property("text").toString(), QStringLiteral("Transfers"));

    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.list")),
                 QStringLiteral("transfers.list"),
                 transfersPayload(QVariantList{seedRow(QStringLiteral("aaaabbbbcccc"), 0, 0),
                                               downloadRow(QStringLiteral("dl-3"))}, 1));
    QTest::qWait(40);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail",
                                      Q_ARG(QVariant, seedRow(QStringLiteral("aaaabbbbcccc"), 0, 0))));
    QTest::qWait(20);

    const QStringList mutatingCommands = {
        QStringLiteral("offline.cancel"), QStringLiteral("offline.pause"),
        QStringLiteral("offline.resume"), QStringLiteral("offline.pin"),
        QStringLiteral("downloads.bulk"), QStringLiteral("transfers.close"),
        QStringLiteral("debrid.cloud.cancel")
    };
    for (const QString& command : mutatingCommands) {
        QVERIFY2(bridge.requestCount(command) == 0,
                 qPrintable(QStringLiteral("the Transfers view must not call %1 implicitly").arg(command)));
    }
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM61Ui)
#include "test_m61_ui.moc"
