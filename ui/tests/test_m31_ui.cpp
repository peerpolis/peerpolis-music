// UI Milestone 31 offscreen tests: Library default "All" tab with four
// simultaneous section containers, collapse/expand & tab navigation,
// populated Liked Songs TrackRow metadata bindings, and daemon-offline rendering.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

QVariantMap makeLikedSong(const QString& key, const QString& title, const QString& artist,
                          const QString& artistMbid, const QString& album, const QString& albumMbid,
                          int durationMs, const QString& availabilityTier)
{
    QVariantMap m;
    m.insert(QStringLiteral("track_key"), key);
    m.insert(QStringLiteral("recording_mbid"), key);
    m.insert(QStringLiteral("title"), title);
    m.insert(QStringLiteral("artist_name"), artist);
    m.insert(QStringLiteral("artist_mbid"), artistMbid);
    m.insert(QStringLiteral("album_title"), album);
    m.insert(QStringLiteral("album_mbid"), albumMbid);
    m.insert(QStringLiteral("duration_ms"), durationMs);
    m.insert(QStringLiteral("availability_tier"), availabilityTier);
    return m;
}

} // namespace

class TestM31Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    void defaultAllTabShowsAllFourSectionsAndEmptyStates();
    void sectionCollapseTabSwitchingAndShowAll();
    void likedSongsRowsRenderCompleteMetadataOfflineSafe();
};

void TestM31Ui::defaultAllTabShowsAllFourSectionsAndEmptyStates()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1100, 820);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("LibraryView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    QCOMPARE(view->property("activeTab").toString(), QStringLiteral("all"));

    QQuickItem* allTab = findVisualByName(view.get(), QStringLiteral("libraryTab_all"));
    QVERIFY(allTab != nullptr);
    QVERIFY(allTab->isVisible());
    QVERIFY(allTab->property("selected").toBool());

    const QStringList sections = {
        QStringLiteral("liked"),
        QStringLiteral("playlists"),
        QStringLiteral("albums"),
        QStringLiteral("artists")
    };
    for (const QString& key : sections) {
        QQuickItem* sec = findVisualByName(view.get(), QStringLiteral("libraryAllSection_") + key);
        QVERIFY2(sec != nullptr, qPrintable(QStringLiteral("Missing section ") + key));
        QVERIFY2(sec->isVisible(), qPrintable(QStringLiteral("Section not visible in All tab: ") + key));

        QQuickItem* emptyLbl = findVisualByName(view.get(), QStringLiteral("librarySectionEmpty_") + key);
        QVERIFY2(emptyLbl != nullptr, qPrintable(QStringLiteral("Missing empty label ") + key));
        QVERIFY2(emptyLbl->isVisible(), qPrintable(QStringLiteral("Empty label not visible for ") + key));
        QVERIFY(!emptyLbl->property("text").toString().trimmed().isEmpty());
    }

    m16::verifyNoWarnings(harness.warnings);
}

void TestM31Ui::sectionCollapseTabSwitchingAndShowAll()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1100, 820);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("LibraryView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    // Collapse Liked Songs section in All mode.
    QQuickItem* collapseBtn = findVisualByName(view.get(), QStringLiteral("librarySectionCollapse_liked"));
    QQuickItem* likedEmpty = findVisualByName(view.get(), QStringLiteral("librarySectionEmpty_liked"));
    QVERIFY(collapseBtn != nullptr);
    QVERIFY(likedEmpty != nullptr);
    QVERIFY(likedEmpty->isVisible());

    QMetaObject::invokeMethod(collapseBtn, "click");
    QTest::qWait(20);
    QVERIFY(!likedEmpty->isVisible());

    // Expand back.
    QMetaObject::invokeMethod(collapseBtn, "click");
    QTest::qWait(20);
    QVERIFY(likedEmpty->isVisible());

    // Click "Show all" on Saved Albums -> switches to "albums" tab and isolates section.
    QQuickItem* viewAllAlbums = findVisualByName(view.get(), QStringLiteral("librarySectionViewAll_albums"));
    QVERIFY(viewAllAlbums != nullptr);
    QVERIFY(viewAllAlbums->isVisible());
    QMetaObject::invokeMethod(viewAllAlbums, "click");
    QTest::qWait(20);
    QCOMPARE(view->property("activeTab").toString(), QStringLiteral("albums"));
    QVERIFY(findVisualByName(view.get(), QStringLiteral("libraryAllSection_albums"))->isVisible());
    QVERIFY(!findVisualByName(view.get(), QStringLiteral("libraryAllSection_liked"))->isVisible());
    QVERIFY(!findVisualByName(view.get(), QStringLiteral("libraryAllSection_playlists"))->isVisible());
    QVERIFY(!findVisualByName(view.get(), QStringLiteral("libraryAllSection_artists"))->isVisible());

    // Click Followed Artists tab pill.
    QQuickItem* artistsTab = findVisualByName(view.get(), QStringLiteral("libraryTab_artists"));
    QVERIFY(artistsTab != nullptr);
    QMetaObject::invokeMethod(artistsTab, "click");
    QTest::qWait(20);
    QCOMPARE(view->property("activeTab").toString(), QStringLiteral("artists"));
    QVERIFY(findVisualByName(view.get(), QStringLiteral("libraryAllSection_artists"))->isVisible());
    QVERIFY(!findVisualByName(view.get(), QStringLiteral("libraryAllSection_albums"))->isVisible());

    // Return to All tab pill -> all four sections visible again.
    QQuickItem* allTab = findVisualByName(view.get(), QStringLiteral("libraryTab_all"));
    QVERIFY(allTab != nullptr);
    QMetaObject::invokeMethod(allTab, "click");
    QTest::qWait(20);
    QCOMPARE(view->property("activeTab").toString(), QStringLiteral("all"));
    QVERIFY(findVisualByName(view.get(), QStringLiteral("libraryAllSection_liked"))->isVisible());
    QVERIFY(findVisualByName(view.get(), QStringLiteral("libraryAllSection_playlists"))->isVisible());
    QVERIFY(findVisualByName(view.get(), QStringLiteral("libraryAllSection_albums"))->isVisible());
    QVERIFY(findVisualByName(view.get(), QStringLiteral("libraryAllSection_artists"))->isVisible());

    m16::verifyNoWarnings(harness.warnings);
}

void TestM31Ui::likedSongsRowsRenderCompleteMetadataOfflineSafe()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    bridge.setDaemonConnected(false);
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1100, 820);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("LibraryView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    const QString likedReq = bridge.lastRequestIdFor(QStringLiteral("library.liked.list"));
    const QString plReq = bridge.lastRequestIdFor(QStringLiteral("library.playlists.list"));
    const QString albReq = bridge.lastRequestIdFor(QStringLiteral("library.savedAlbums.list"));
    const QString artReq = bridge.lastRequestIdFor(QStringLiteral("library.followedArtists.list"));
    QVERIFY(!likedReq.isEmpty());
    QVERIFY(!plReq.isEmpty());
    QVERIFY(!albReq.isEmpty());
    QVERIFY(!artReq.isEmpty());

    bridge.reply(likedReq, QStringLiteral("library.liked.list"), {
        {QStringLiteral("tracks"), QVariantList{
            makeLikedSong(QStringLiteral("rec-1"), QStringLiteral("One More Time"),
                          QStringLiteral("Daft Punk"), QStringLiteral("art-1"),
                          QStringLiteral("Discovery"), QStringLiteral("alb-1"),
                          320000, QStringLiteral("cached"))
        }}
    });
    bridge.reply(plReq, QStringLiteral("library.playlists.list"), {
        {QStringLiteral("playlists"), QVariantList{
            QVariantMap{{QStringLiteral("id"), QStringLiteral("pl-1")},
                        {QStringLiteral("name"), QStringLiteral("Favorites")},
                        {QStringLiteral("track_count"), 1}}
        }}
    });
    bridge.reply(albReq, QStringLiteral("library.savedAlbums.list"), {
        {QStringLiteral("albums"), QVariantList{
            QVariantMap{{QStringLiteral("album_key"), QStringLiteral("alb-1")},
                        {QStringLiteral("release_group_mbid"), QStringLiteral("alb-1")},
                        {QStringLiteral("title"), QStringLiteral("Discovery")},
                        {QStringLiteral("artist_name"), QStringLiteral("Daft Punk")},
                        {QStringLiteral("release_type"), QStringLiteral("Album")},
                        {QStringLiteral("release_date"), QStringLiteral("2001-03-12")},
                        {QStringLiteral("accent_hex"), QStringLiteral("#1DB954")}}
        }}
    });
    bridge.reply(artReq, QStringLiteral("library.followedArtists.list"), {
        {QStringLiteral("artists"), QVariantList{
            QVariantMap{{QStringLiteral("artist_key"), QStringLiteral("art-1")},
                        {QStringLiteral("mbid"), QStringLiteral("art-1")},
                        {QStringLiteral("name"), QStringLiteral("Daft Punk")},
                        {QStringLiteral("accent_hex"), QStringLiteral("#1DB954")}}
        }}
    });
    QTest::qWait(40);

    // Verify all 4 sections render even when daemonConnected == false, while daemon-only Share stays disabled.
    QQuickItem* shareBtn = findVisualByName(view.get(), QStringLiteral("libraryPlaylistShareButton"));
    QVERIFY(shareBtn != nullptr);
    QVERIFY(!shareBtn->isEnabled());

    auto assertPopulatedLikedRow = [&]() {
        QQuickItem* row = findVisualByName(view.get(), QStringLiteral("libraryLikedTrackRow"));
        QVERIFY(row != nullptr);
        QVERIFY(row->isVisible());
        QCOMPARE(row->property("title").toString(), QStringLiteral("One More Time"));
        QCOMPARE(row->property("artistName").toString(), QStringLiteral("Daft Punk"));
        QCOMPARE(row->property("artistMbid").toString(), QStringLiteral("art-1"));
        QCOMPARE(row->property("albumTitle").toString(), QStringLiteral("Discovery"));
        QCOMPARE(row->property("albumMbid").toString(), QStringLiteral("alb-1"));
        QCOMPARE(row->property("durationMs").toDouble(), 320000.0);
        QCOMPARE(row->property("effectiveDurationText").toString(), QStringLiteral("5:20"));
        QCOMPARE(row->property("availabilityTier").toString(), QStringLiteral("cached"));
        const QString a11y = row->property("accessibleName").toString();
        QVERIFY(a11y.contains(QStringLiteral("One More Time")));
        QVERIFY(a11y.contains(QStringLiteral("Daft Punk")));
        QVERIFY(a11y.contains(QStringLiteral("5:20")));
    };

    // Check in default "all" tab.
    assertPopulatedLikedRow();

    // UI M39: LibrarySectionCard uses neutral dark tint (not green #1DB954 fallback).
    QQuickItem* likedCard = findVisualByName(view.get(), QStringLiteral("libraryAllSection_liked"));
    QVERIFY(likedCard != nullptr);
    const QColor likedCardBg = likedCard->property("color").value<QColor>();
    QCOMPARE(likedCardBg.red(), likedCardBg.green());
    QCOMPARE(likedCardBg.green(), likedCardBg.blue());
    QVERIFY(likedCardBg.alphaF() > 0.4);

    // Switch to dedicated "liked" tab and verify again.
    view->setProperty("activeTab", QStringLiteral("liked"));
    QTest::qWait(25);
    assertPopulatedLikedRow();

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM31Ui)
#include "test_m31_ui.moc"
