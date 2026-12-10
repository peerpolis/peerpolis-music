// UI Milestone 61.1 offscreen tests: an identified upload row shows album/artist
// and can open the album; an unidentified row shows "Unknown album" plus the short
// hash and offers no album navigation. The detail sheet mirrors both states.
#include "test_keyboard_harness.h"

#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QtTest/QtTest>

namespace {

const QString kGroupID = QStringLiteral("grp-m61-1");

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

QString hashFor(int n)
{
    return QStringLiteral("%1").arg(n, 64, 16, QLatin1Char('0'));
}

QVariantMap uploadRow(const QString& hash, const QString& title, const QString& subtitle,
                      const QString& albumMBID, const QString& artist, const QString& source,
                      const QString& label, bool canOpen)
{
    QVariantMap row;
    row.insert(QStringLiteral("download_id"), QStringLiteral("swarm:") + hash);
    row.insert(QStringLiteral("scope_key"), QStringLiteral("swarm:") + hash);
    row.insert(QStringLiteral("kind"), QStringLiteral("seeding"));
    row.insert(QStringLiteral("direction"), QStringLiteral("up"));
    row.insert(QStringLiteral("info_hash_v2_hex"), hash);
    row.insert(QStringLiteral("group_id"), kGroupID);
    row.insert(QStringLiteral("title"), title);
    row.insert(QStringLiteral("subtitle"), subtitle);
    row.insert(QStringLiteral("album_title"), title);
    row.insert(QStringLiteral("album_mbid"), albumMBID);
    row.insert(QStringLiteral("artist_name"), artist);
    row.insert(QStringLiteral("identity_source"), source);
    row.insert(QStringLiteral("identity_confidence"),
               source == QStringLiteral("none") ? QStringLiteral("none") : QStringLiteral("high"));
    row.insert(QStringLiteral("identity_label"), label);
    row.insert(QStringLiteral("can_open_album"), canOpen);
    row.insert(QStringLiteral("client_plane"), QStringLiteral("private"));
    row.insert(QStringLiteral("state"), QStringLiteral("seeding"));
    row.insert(QStringLiteral("peer_state"), QStringLiteral("active"));
    row.insert(QStringLiteral("upload_bps"), 2048);
    row.insert(QStringLiteral("download_bps"), 0);
    row.insert(QStringLiteral("rate_bps"), 2048);
    row.insert(QStringLiteral("peers"), 2);
    row.insert(QStringLiteral("seeders"), 1);
    row.insert(QStringLiteral("progress_percent"), 100);
    row.insert(QStringLiteral("source_labels"), QVariantList{QStringLiteral("Group swarm"), QStringLiteral("Seeding")});
    row.insert(QStringLiteral("availability_label"), QStringLiteral("Seeding"));
    row.insert(QStringLiteral("has_peer_detail"), true);
    row.insert(QStringLiteral("actions"), QVariantMap{});
    row.insert(QStringLiteral("items"), QVariantList{});
    return row;
}

QVariantMap listPayload(const QVariantList& rows)
{
    QVariantMap counts;
    counts.insert(QStringLiteral("active_tab"), rows.size());
    counts.insert(QStringLiteral("completed_tab"), 0);
    counts.insert(QStringLiteral("failed_tab"), 0);
    counts.insert(QStringLiteral("seeding"), rows.size());
    QVariantMap bandwidth;
    bandwidth.insert(QStringLiteral("download_bps"), 0);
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
    data.insert(QStringLiteral("uploads_count"), rows.size());
    data.insert(QStringLiteral("has_uploads"), true);
    data.insert(QStringLiteral("tab"), QStringLiteral("active"));
    return data;
}

QVariantMap statsPayload(int active)
{
    QVariantMap data = listPayload(QVariantList{});
    QVariantMap counts;
    counts.insert(QStringLiteral("active_tab"), 0);
    counts.insert(QStringLiteral("completed_tab"), 0);
    counts.insert(QStringLiteral("failed_tab"), 0);
    counts.insert(QStringLiteral("seeding"), active);
    data.insert(QStringLiteral("counts"), counts);
    return data;
}

bool clickItem(QQuickItem* item)
{
    if (item == nullptr || !item->isVisible()) return false;
    return QMetaObject::invokeMethod(item, "clicked");
}

} // namespace

class TestM61_1Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void identifiedUploadRowShowsAlbumAndOpens();
    void unidentifiedUploadRowShowsHonestFallback();
    void detailSheetMirrorsIdentityAndGate();
};

void TestM61_1Ui::identifiedUploadRowShowsAlbumAndOpens()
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

    const QString hash = hashFor(11);
    QSignalSpy albumSpy(view.get(), SIGNAL(openAlbumRequested(QString)));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.list")),
                 QStringLiteral("transfers.list"),
                 listPayload(QVariantList{uploadRow(hash, QStringLiteral("Discovery"),
                                                     QStringLiteral("Daft Punk"),
                                                     QStringLiteral("rg-discovery"),
                                                     QStringLiteral("Daft Punk"),
                                                     QStringLiteral("cloud_job"),
                                                     QStringLiteral("From a Debrid cache job"), true)}));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.stats")),
                 QStringLiteral("transfers.stats"), statsPayload(1));
    QTest::qWait(40);

    auto* title = findByName(view.get(), QStringLiteral("transferRowTitle_swarm:") + hash);
    QVERIFY2(title != nullptr, "the upload row must expose its title");
    QVERIFY2(title->property("text").toString().contains(QStringLiteral("Discovery")),
             qPrintable(title->property("text").toString()));
    QVERIFY2(title->property("text").toString().contains(QStringLiteral("Daft Punk")),
             "the artist must be part of the row label");

    auto* openButton = findByName(view.get(), QStringLiteral("uploadOpenAlbum_swarm:") + hash);
    QVERIFY2(openButton != nullptr, "an identified upload row must offer Open Album");
    QVERIFY(openButton->isVisible());
    QVERIFY(clickItem(openButton));
    QTRY_COMPARE(albumSpy.count(), 1);
    QCOMPARE(albumSpy.first().at(0).toString(), QStringLiteral("rg-discovery"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM61_1Ui::unidentifiedUploadRowShowsHonestFallback()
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

    const QString hash = hashFor(12);
    const QString shortHash = hash.left(12);
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.list")),
                 QStringLiteral("transfers.list"),
                 listPayload(QVariantList{uploadRow(hash, QStringLiteral("Unknown album"), shortHash,
                                                     QString(), QString(), QStringLiteral("none"),
                                                     QStringLiteral("Not identified"), false)}));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.stats")),
                 QStringLiteral("transfers.stats"), statsPayload(1));
    QTest::qWait(40);

    auto* title = findByName(view.get(), QStringLiteral("transferRowTitle_swarm:") + hash);
    QVERIFY(title != nullptr);
    QVERIFY2(title->property("text").toString().contains(QStringLiteral("Unknown album")),
             qPrintable(title->property("text").toString()));
    QVERIFY2(title->property("text").toString().contains(shortHash),
             "the honest fallback must keep the short hash visible");
    auto* openButton = findByName(view.get(), QStringLiteral("uploadOpenAlbum_swarm:") + hash);
    QVERIFY(openButton != nullptr);
    QVERIFY2(!openButton->isVisible(), "an unidentified row must not offer Open Album");
    m16::verifyNoWarnings(harness.warnings);
}

void TestM61_1Ui::detailSheetMirrorsIdentityAndGate()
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

    const QString identifiedHash = hashFor(21);
    const QString fallbackHash = hashFor(22);
    const QVariantMap identified = uploadRow(identifiedHash, QStringLiteral("Discovery"),
                                             QStringLiteral("Daft Punk"), QStringLiteral("rg-discovery"),
                                             QStringLiteral("Daft Punk"), QStringLiteral("album_cache"),
                                             QStringLiteral("From the album cache"), true);
    const QVariantMap fallback = uploadRow(fallbackHash, QStringLiteral("Unknown album"),
                                           fallbackHash.left(12), QString(), QString(),
                                           QStringLiteral("none"), QStringLiteral("Not identified"), false);

    QSignalSpy albumSpy(view.get(), SIGNAL(openAlbumRequested(QString)));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail", Q_ARG(QVariant, identified)));
    QTest::qWait(30);

    auto* album = findByName(host.window.contentItem(), QStringLiteral("transferDetailAlbum"));
    QVERIFY2(album != nullptr, "the detail sheet must show the album row");
    QVERIFY(album->isVisible());
    QVERIFY(album->property("text").toString().contains(QStringLiteral("Discovery")));
    auto* artist = findByName(host.window.contentItem(), QStringLiteral("transferDetailArtist"));
    QVERIFY(artist != nullptr && artist->isVisible());
    QVERIFY(artist->property("text").toString().contains(QStringLiteral("Daft Punk")));
    auto* identity = findByName(host.window.contentItem(), QStringLiteral("transferDetailIdentity"));
    QVERIFY(identity != nullptr && identity->isVisible());
    QVERIFY(identity->property("text").toString().contains(QStringLiteral("Identified from: From the album cache")));
    auto* sheetOpen = findByName(host.window.contentItem(), QStringLiteral("transferDetailOpenAlbum"));
    QVERIFY2(sheetOpen != nullptr, "the sheet must offer Open Album for an identified row");
    QVERIFY(sheetOpen->isVisible());
    QVERIFY(clickItem(sheetOpen));
    QTRY_COMPARE(albumSpy.count(), 1);
    QCOMPARE(albumSpy.first().at(0).toString(), QStringLiteral("rg-discovery"));

    // Close and reopen on the unidentified row.
    auto* sheet = view->findChild<QObject*>(QStringLiteral("transferDetailSheet"));
    QVERIFY(sheet != nullptr);
    QVERIFY(QMetaObject::invokeMethod(sheet, "close"));
    QTest::qWait(20);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail", Q_ARG(QVariant, fallback)));
    QTest::qWait(30);

    auto* fallbackIdentity = findByName(host.window.contentItem(), QStringLiteral("transferDetailIdentity"));
    QVERIFY(fallbackIdentity != nullptr && fallbackIdentity->isVisible());
    QVERIFY2(fallbackIdentity->property("text").toString().contains(QStringLiteral("Not identified")),
             qPrintable(fallbackIdentity->property("text").toString()));
    auto* unavailable = findByName(host.window.contentItem(), QStringLiteral("transferDetailAlbumUnavailable"));
    QVERIFY2(unavailable != nullptr && unavailable->isVisible(),
             "the sheet must explain why no album page is offered");
    QVERIFY(unavailable->property("text").toString().contains(QStringLiteral("unidentified seed")));
    auto* fallbackOpen = findByName(host.window.contentItem(), QStringLiteral("transferDetailOpenAlbum"));
    QVERIFY(fallbackOpen != nullptr);
    QVERIFY2(!fallbackOpen->isVisible(), "no Open Album for an unidentified row");
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM61_1Ui)
#include "test_m61_1_ui.moc"
