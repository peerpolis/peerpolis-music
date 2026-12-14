// UI Milestone 86 offscreen tests: Core M40 display metadata is display-only.
// A core-filled upload row names the release but never offers album navigation;
// the local identity and the honest fallback keep their existing copy.
#include "test_keyboard_harness.h"

#include <QSignalSpy>
#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

namespace {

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
                      const QString& albumTitle, const QString& albumMBID,
                      const QString& artist, const QString& source,
                      const QString& confidence, const QString& label, bool canOpen)
{
    QVariantMap row;
    row.insert(QStringLiteral("download_id"), QStringLiteral("swarm:") + hash);
    row.insert(QStringLiteral("scope_key"), QStringLiteral("swarm:") + hash);
    row.insert(QStringLiteral("kind"), QStringLiteral("seeding"));
    row.insert(QStringLiteral("direction"), QStringLiteral("up"));
    row.insert(QStringLiteral("info_hash_v2_hex"), hash);
    row.insert(QStringLiteral("group_id"), QStringLiteral("grp-m86"));
    row.insert(QStringLiteral("title"), title);
    row.insert(QStringLiteral("subtitle"), subtitle);
    row.insert(QStringLiteral("album_title"), albumTitle);
    row.insert(QStringLiteral("album_mbid"), albumMBID);
    row.insert(QStringLiteral("artist_name"), artist);
    row.insert(QStringLiteral("identity_source"), source);
    row.insert(QStringLiteral("identity_confidence"), confidence);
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
    row.insert(QStringLiteral("has_peer_detail"), false);
    row.insert(QStringLiteral("actions"), QVariantMap{});
    row.insert(QStringLiteral("items"), QVariantList{});
    return row;
}

} // namespace

class TestM86Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void coreManifestRowNamesTheReleaseWithoutAlbumAction();
    void fallbackRowKeepsHonestCopy();
    void localIdentityStillWins();
};

void TestM86Ui::coreManifestRowNamesTheReleaseWithoutAlbumAction()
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

    const QString hash = hashFor(86);
    const QVariantMap row = uploadRow(hash, QStringLiteral("Kind of Blue"), QStringLiteral("Miles Davis"),
                                      QStringLiteral("Kind of Blue"), QString(), QStringLiteral("Miles Davis"),
                                      QStringLiteral("core_manifest"), QStringLiteral("low"),
                                      QStringLiteral("From the daemon manifest"), false);
    QSignalSpy albumSpy(view.get(), SIGNAL(openAlbumRequested(QString)));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail", Q_ARG(QVariant, row)));
    QTest::qWait(30);

    auto* identity = findByName(host.window.contentItem(), QStringLiteral("transferDetailIdentity"));
    QVERIFY(identity != nullptr && identity->isVisible());
    QVERIFY2(identity->property("text").toString().contains(QStringLiteral("daemon's published metadata")),
             qPrintable(identity->property("text").toString()));
    QVERIFY2(identity->property("stateHint").toString().contains(QStringLiteral("publisher")),
             qPrintable(identity->property("stateHint").toString()));

    auto* album = findByName(host.window.contentItem(), QStringLiteral("transferDetailAlbum"));
    QVERIFY(album != nullptr && album->isVisible());
    QVERIFY(album->property("text").toString().contains(QStringLiteral("Kind of Blue")));
    auto* artist = findByName(host.window.contentItem(), QStringLiteral("transferDetailArtist"));
    QVERIFY(artist != nullptr && artist->isVisible());
    QVERIFY(artist->property("text").toString().contains(QStringLiteral("Miles Davis")));

    auto* open = findByName(host.window.contentItem(), QStringLiteral("transferDetailOpenAlbum"));
    QVERIFY(open != nullptr);
    QVERIFY2(!open->isVisible(), "core display metadata must never enable Open Album");
    auto* unavailable = findByName(host.window.contentItem(), QStringLiteral("transferDetailAlbumUnavailable"));
    QVERIFY(unavailable != nullptr && unavailable->isVisible());
    QVERIFY2(unavailable->property("text").toString().contains(QStringLiteral("no local album page")),
             qPrintable(unavailable->property("text").toString()));
    QCOMPARE(albumSpy.count(), 0);
    m16::verifyNoWarnings(harness.warnings);
}

void TestM86Ui::fallbackRowKeepsHonestCopy()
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

    const QString hash = hashFor(87);
    const QVariantMap row = uploadRow(hash, QStringLiteral("Unknown album"), hash.left(12),
                                      QString(), QString(), QString(),
                                      QStringLiteral("none"), QStringLiteral("none"),
                                      QStringLiteral("Not identified"), false);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail", Q_ARG(QVariant, row)));
    QTest::qWait(30);

    auto* identity = findByName(host.window.contentItem(), QStringLiteral("transferDetailIdentity"));
    QVERIFY(identity != nullptr && identity->isVisible());
    QVERIFY(identity->property("text").toString().contains(QStringLiteral("Not identified")));
    QVERIFY(identity->property("stateHint").toString().contains(QStringLiteral("local client data")));

    auto* unavailable = findByName(host.window.contentItem(), QStringLiteral("transferDetailAlbumUnavailable"));
    QVERIFY(unavailable != nullptr && unavailable->isVisible());
    QVERIFY(unavailable->property("text").toString().contains(QStringLiteral("unidentified seed")));
    auto* open = findByName(host.window.contentItem(), QStringLiteral("transferDetailOpenAlbum"));
    QVERIFY(open != nullptr);
    QVERIFY(!open->isVisible());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM86Ui::localIdentityStillWins()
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

    const QString hash = hashFor(88);
    const QVariantMap row = uploadRow(hash, QStringLiteral("Discovery"), QStringLiteral("Daft Punk"),
                                      QStringLiteral("Discovery"), QStringLiteral("rg-discovery"),
                                      QStringLiteral("Daft Punk"), QStringLiteral("cloud_job"),
                                      QStringLiteral("high"), QStringLiteral("From a Debrid cache job"), true);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "openDetail", Q_ARG(QVariant, row)));
    QTest::qWait(30);

    auto* identity = findByName(host.window.contentItem(), QStringLiteral("transferDetailIdentity"));
    QVERIFY(identity != nullptr && identity->isVisible());
    QVERIFY2(identity->property("text").toString().contains(QStringLiteral("From a Debrid cache job")),
             qPrintable(identity->property("text").toString()));
    auto* open = findByName(host.window.contentItem(), QStringLiteral("transferDetailOpenAlbum"));
    QVERIFY(open != nullptr);
    QVERIFY(open->isVisible());
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM86Ui)
#include "test_m86_ui.moc"
