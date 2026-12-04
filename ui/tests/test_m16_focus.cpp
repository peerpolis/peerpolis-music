// UI Milestone 16 offscreen focus & navigation suite: KeyboardList navigation
// and activation across all surfaces, carousels/cards, Shift+Enter menus,
// Escape hierarchy, Tab traversal, model/filter clamping, accessibility,
// focus ring contrast, and inline escape blockers.

#include "test_keyboard_harness.h"

#include <QColor>
#include <QSet>
#include <cmath>

using namespace m16;

namespace {

double linearChannel(double c) {
    return (c <= 0.03928) ? (c / 12.92) : std::pow((c + 0.055) / 1.055, 2.4);
}

double relativeLuminance(const QColor& color) {
    return 0.2126 * linearChannel(color.redF())
         + 0.7152 * linearChannel(color.greenF())
         + 0.0722 * linearChannel(color.blueF());
}

double contrastRatio(const QColor& a, const QColor& b) {
    const double l1 = relativeLuminance(a);
    const double l2 = relativeLuminance(b);
    return (std::max(l1, l2) + 0.05) / (std::min(l1, l2) + 0.05);
}

QColor blendOver(const QColor& fg, const QColor& bg) {
    const double a = fg.alphaF();
    return QColor::fromRgbF(
        fg.redF() * a + bg.redF() * (1.0 - a),
        fg.greenF() * a + bg.greenF() * (1.0 - a),
        fg.blueF() * a + bg.blueF() * (1.0 - a));
}

QQuickItem* delegateAt(QQuickItem* list, int idx) {
    QVariant ret;
    QMetaObject::invokeMethod(list, "delegateItem", Q_RETURN_ARG(QVariant, ret), Q_ARG(QVariant, idx));
    return ret.value<QQuickItem*>();
}

QQuickItem* findVisualMediaCard(QQuickItem* root) {
    if (!root) return nullptr;
    if (root->property("isMediaCard").toBool() && root->isVisible() && root->property("tabFocusable").toBool()) {
        return root;
    }
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* found = findVisualMediaCard(child)) return found;
    }
    return nullptr;
}

} // namespace

class TestM16Focus : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    // #23 Album navigation
    void albumNavigationAndActivation() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-nav"), QStringLiteral("Discovery"), 8));
        QQuickItem* list = f.findItem(QStringLiteral("keyboardList_albumTracks"));
        QVERIFY(list != nullptr);

        // Search -> F6 -> album tracklist
        f.press(Qt::Key_K, Qt::ControlModifier);
        QCOMPARE(f.activeFocusName(), QStringLiteral("topBarSearchField"));
        f.press(Qt::Key_F6);
        QCOMPARE(f.activeFocusName(), QStringLiteral("keyboardList_albumTracks"));
        QCOMPARE(list->property("currentIndex").toInt(), 0);

        // Down / Up / End / Home / PageDown / PageUp
        f.press(Qt::Key_Down);
        QCOMPARE(list->property("currentIndex").toInt(), 1);
        f.press(Qt::Key_Down);
        QCOMPARE(list->property("currentIndex").toInt(), 2);
        f.press(Qt::Key_Up);
        QCOMPARE(list->property("currentIndex").toInt(), 1);
        f.press(Qt::Key_End);
        QCOMPARE(list->property("currentIndex").toInt(), 7);
        f.press(Qt::Key_Home);
        QCOMPARE(list->property("currentIndex").toInt(), 0);
        f.press(Qt::Key_PageDown);
        QVERIFY(list->property("currentIndex").toInt() > 0);
        f.press(Qt::Key_PageUp);
        QCOMPARE(list->property("currentIndex").toInt(), 0);

        // Row keyboardFocused follows currentIndex, payload matches.
        f.press(Qt::Key_Down);
        QCOMPARE(list->property("currentIndex").toInt(), 1);
        QQuickItem* row1 = delegateAt(list, 1);
        QVERIFY(row1 != nullptr);
        QCOMPARE(row1->property("keyboardFocused").toBool(), true);
        QCOMPARE(list->property("payload").toMap().value(QStringLiteral("trackKey")).toString(),
                 QStringLiteral("rec-2"));

        // Enter plays from currentIndex.
        f.press(Qt::Key_Return);
        QCOMPARE(f.ctrl.playTrackListCalls, 1);
        QCOMPARE(f.ctrl.lastListStart, 1);

        verifyNoWarnings(f.harness.warnings);
    }

    // #24 Queue activation (manual + up-next)
    void queueActivation() {
        MainFixture f;
        QVERIFY(f.init());

        f.ctrl.setManualQueue({makeTrack(1), makeTrack(2)});
        f.ctrl.setUpNext({makeTrack(3), makeTrack(4)});
        f.window->setProperty("rightDrawerOpen", true);
        f.window->setProperty("activeDrawerTab", QStringLiteral("Queue"));
        f.waitSettled(25);

        QQuickItem* manual = f.focusList(QStringLiteral("queueManual"));
        QVERIFY(manual != nullptr);
        f.press(Qt::Key_Down);
        QCOMPARE(manual->property("currentIndex").toInt(), 1);
        f.press(Qt::Key_Return);
        QCOMPARE(f.ctrl.playQueueItemCalls, 1);
        QCOMPARE(f.ctrl.lastQueueIndex, 1);

        QQuickItem* upNext = f.focusList(QStringLiteral("queueUpNext"));
        QVERIFY(upNext != nullptr);
        f.press(Qt::Key_Down);
        QCOMPARE(upNext->property("currentIndex").toInt(), 1);
        f.press(Qt::Key_Return);
        QCOMPARE(f.ctrl.jumpToUpNextCalls, 1);
        QCOMPARE(f.ctrl.lastQueueIndex, 1);

        verifyNoWarnings(f.harness.warnings);
    }

    // #25 Sources activation
    void sourcesActivation() {
        MainFixture f;
        QVERIFY(f.init());

        QVariantMap c0{{QStringLiteral("candidate_id"), QStringLiteral("cand-0")},
                       {QStringLiteral("tier"), 1},
                       {QStringLiteral("source_label"), QStringLiteral("Local")},
                       {QStringLiteral("codec"), QStringLiteral("FLAC")}};
        QVariantMap c1{{QStringLiteral("candidate_id"), QStringLiteral("cand-1")},
                       {QStringLiteral("tier"), 3},
                       {QStringLiteral("source_label"), QStringLiteral("Public Group")},
                       {QStringLiteral("codec"), QStringLiteral("OPUS")}};
        f.ctrl.currentTrack = makeTrack(1);
        f.ctrl.hasCurrentTrack = true;
        f.ctrl.resolvedCandidates = QVariantList{c0, c1};
        emit f.ctrl.propertyChanged();
        f.window->setProperty("rightDrawerOpen", true);
        f.window->setProperty("activeDrawerTab", QStringLiteral("Sources"));
        f.waitSettled(25);

        QQuickItem* sources = f.focusList(QStringLiteral("sourcesCandidates"));
        QVERIFY(sources != nullptr);
        f.press(Qt::Key_Down);
        QCOMPARE(sources->property("currentIndex").toInt(), 1);
        f.press(Qt::Key_Return);
        QCOMPARE(f.ctrl.selectCandidateCalls, 1);
        QCOMPARE(f.ctrl.selectedCandidate.value(QStringLiteral("candidate_id")).toString(),
                 QStringLiteral("cand-1"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #26 Search tracks and carousels
    void searchTracksAndCarousel() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.navigateTo(QStringLiteral("Search"), {{QStringLiteral("query"), QStringLiteral("daft")}}));
        const QString reqId = f.bridge.lastRequestIdFor(QStringLiteral("catalog.search"));
        QVERIFY(!reqId.isEmpty());

        QVariantMap alb0{{QStringLiteral("release_group_mbid"), QStringLiteral("alb-s0")},
                         {QStringLiteral("title"), QStringLiteral("Homework")},
                         {QStringLiteral("artist_name"), QStringLiteral("Daft Punk")},
                         {QStringLiteral("release_date"), QStringLiteral("1997")},
                         {QStringLiteral("release_type"), QStringLiteral("Album")}};
        QVariantMap alb1{{QStringLiteral("release_group_mbid"), QStringLiteral("alb-s1")},
                         {QStringLiteral("title"), QStringLiteral("Discovery")},
                         {QStringLiteral("artist_name"), QStringLiteral("Daft Punk")},
                         {QStringLiteral("release_date"), QStringLiteral("2001")},
                         {QStringLiteral("release_type"), QStringLiteral("Album")}};
        f.bridge.reply(reqId, QStringLiteral("catalog.search"), {
            {QStringLiteral("tracks"), QVariantList{makeTrack(1), makeTrack(2)}},
            {QStringLiteral("artists"), QVariantList{}},
            {QStringLiteral("albums"), QVariantList{alb0, alb1}},
        });
        f.waitSettled(30);

        QQuickItem* searchTracks = f.focusList(QStringLiteral("searchTracks"));
        QVERIFY(searchTracks != nullptr);
        f.press(Qt::Key_Down);
        f.press(Qt::Key_Return);
        QCOMPARE(f.ctrl.playTrackCalls, 1);
        QCOMPARE(f.ctrl.lastTrack.value(QStringLiteral("recording_mbid")).toString(),
                 QStringLiteral("rec-2"));

        // Album carousel Right/Left/End/Home/Enter opens album route with right id.
        QQuickItem* carousel = f.findItem(QStringLiteral("searchAlbumsCarousel"));
        QVERIFY(carousel != nullptr);
        carousel->forceActiveFocus();
        f.waitSettled();
        QCOMPARE(carousel->property("currentIndex").toInt(), 0);
        f.press(Qt::Key_Right);
        QCOMPARE(carousel->property("currentIndex").toInt(), 1);
        f.press(Qt::Key_Left);
        QCOMPARE(carousel->property("currentIndex").toInt(), 0);
        f.press(Qt::Key_End);
        QCOMPARE(carousel->property("currentIndex").toInt(), 1);
        f.press(Qt::Key_Return);
        f.waitSettled(25);
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
                 QStringLiteral("Album"));
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("id")).toString(),
                 QStringLiteral("alb-s1"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #27 Library liked, playlist tracks, and artist popular tracks
    void libraryAndArtistActivation() {
        MainFixture f;
        QVERIFY(f.init());

        // Library liked songs
        QVERIFY(f.navigateTo(QStringLiteral("Library")));
        const QString likedReq = f.bridge.lastRequestIdFor(QStringLiteral("library.liked.list"));
        QVERIFY(!likedReq.isEmpty());
        f.bridge.reply(likedReq, QStringLiteral("library.liked.list"), {
            {QStringLiteral("tracks"), QVariantList{makeTrack(1), makeTrack(2)}}
        });
        f.waitSettled(25);
        QVERIFY(f.focusList(QStringLiteral("libraryLiked")) != nullptr);
        f.press(Qt::Key_Down);
        f.press(Qt::Key_Return);
        QCOMPARE(f.ctrl.playTrackListCalls, 1);
        QCOMPARE(f.ctrl.lastListStart, 1);

        // Library playlist tracks
        QQuickItem* libView = f.findItem(QStringLiteral("libraryView"));
        QVERIFY(libView != nullptr);
        libView->setProperty("activeTab", QStringLiteral("playlists"));
        QVERIFY(QMetaObject::invokeMethod(libView, "loadPlaylistTracks", Q_ARG(QVariant, QStringLiteral("pl-1"))));
        f.waitSettled();
        const QString plReq = f.bridge.lastRequestIdFor(QStringLiteral("library.playlists.tracks"));
        QVERIFY(!plReq.isEmpty());
        f.bridge.reply(plReq, QStringLiteral("library.playlists.tracks"), {
            {QStringLiteral("playlist"), QVariantMap{{QStringLiteral("id"), QStringLiteral("pl-1")},
                                                     {QStringLiteral("name"), QStringLiteral("Favorites")}}},
            {QStringLiteral("tracks"), QVariantList{makeTrack(5), makeTrack(6)}}
        });
        f.waitSettled(25);
        QVERIFY(f.focusList(QStringLiteral("libraryPlaylist")) != nullptr);
        f.press(Qt::Key_Return);
        QCOMPARE(f.ctrl.playTrackListCalls, 2);
        QCOMPARE(f.ctrl.lastListStart, 0);

        // Artist popular tracks
        QVERIFY(f.navigateTo(QStringLiteral("Artist"), {{QStringLiteral("id"), QStringLiteral("art-1")}}));
        const QString artReq = f.bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
        QVERIFY(!artReq.isEmpty());
        f.bridge.reply(artReq, QStringLiteral("catalog.artist"), {
            {QStringLiteral("mbid"), QStringLiteral("art-1")},
            {QStringLiteral("name"), QStringLiteral("Daft Punk")},
            {QStringLiteral("popular_tracks"), QVariantList{makeTrack(10), makeTrack(11)}},
            {QStringLiteral("albums"), QVariantList{}},
        });
        f.waitSettled(25);
        QVERIFY(f.focusList(QStringLiteral("artistPopular")) != nullptr);
        f.press(Qt::Key_Down);
        f.press(Qt::Key_Return);
        QCOMPARE(f.ctrl.playTrackListCalls, 3);
        QCOMPARE(f.ctrl.lastListStart, 1);

        verifyNoWarnings(f.harness.warnings);
    }

    // #28 MediaCard focus, Enter, and Shift+Enter
    void mediaCardKeyboardActions() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.navigateTo(QStringLiteral("Artist"), {{QStringLiteral("id"), QStringLiteral("art-cards")}}));
        const QString artReq = f.bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
        QVERIFY(!artReq.isEmpty());
        QVariantMap alb{{QStringLiteral("release_group_mbid"), QStringLiteral("alb-card-1")},
                        {QStringLiteral("title"), QStringLiteral("Random Access Memories")},
                        {QStringLiteral("release_date"), QStringLiteral("2013")},
                        {QStringLiteral("release_type"), QStringLiteral("Album")}};
        f.bridge.reply(artReq, QStringLiteral("catalog.artist"), {
            {QStringLiteral("mbid"), QStringLiteral("art-cards")},
            {QStringLiteral("name"), QStringLiteral("Daft Punk")},
            {QStringLiteral("popular_tracks"), QVariantList{}},
            {QStringLiteral("albums"), QVariantList{alb}},
        });
        f.waitSettled(25);

        QQuickItem* artistView = f.findItem(QStringLiteral("artistView"));
        QVERIFY(artistView != nullptr);
        QQuickItem* card = findVisualMediaCard(artistView);
        QVERIFY2(card != nullptr, "no Tab-focusable MediaCard found in ArtistView discography");
        card->forceActiveFocus();
        f.waitSettled();
        QCOMPARE(card->property("effectiveFocused").toBool(), true);

        // Shift+Enter opens artist context menu
        f.press(Qt::Key_Return, Qt::ShiftModifier);
        QObject* menu = artistView->findChild<QObject*>(QStringLiteral("contextMenuArtist"));
        QVERIFY(menu != nullptr);
        QCOMPARE(menu->property("opened").toBool(), true);
        f.press(Qt::Key_Escape);
        QCOMPARE(menu->property("opened").toBool(), false);

        // Enter opens the album route
        card->forceActiveFocus();
        f.waitSettled();
        f.press(Qt::Key_Return);
        f.waitSettled(25);
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
                 QStringLiteral("Album"));
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("id")).toString(),
                 QStringLiteral("alb-card-1"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #29 Shift+Enter on album track row opens menu; Escape closes only menu & restores list focus
    void shiftEnterRowMenuAndEscape() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-menu"), QStringLiteral("Menu Album"), 3));
        QQuickItem* list = f.focusList(QStringLiteral("albumTracks"));
        QVERIFY(list != nullptr);
        QQuickItem* row0 = delegateAt(list, 0);
        QVERIFY(row0 != nullptr);

        f.press(Qt::Key_Return, Qt::ShiftModifier);
        QObject* menu = row0->findChild<QObject*>(QStringLiteral("contextMenuHelper"));
        QVERIFY(menu != nullptr);
        QCOMPARE(menu->property("opened").toBool(), true);

        // Escape closes ONLY the menu and restores focus to the album list.
        f.press(Qt::Key_Escape);
        QCOMPARE(menu->property("opened").toBool(), false);
        QCOMPARE(f.activeFocusName(), QStringLiteral("keyboardList_albumTracks"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #30 Escape: drawer list -> drawer (route unchanged)
    void escapeDrawerListOrder() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-esc1"), QStringLiteral("Esc Album"), 2));
        f.ctrl.setManualQueue({makeTrack(1), makeTrack(2)});
        f.window->setProperty("rightDrawerOpen", true);
        f.window->setProperty("activeDrawerTab", QStringLiteral("Queue"));
        f.waitSettled(25);

        QVERIFY(f.focusList(QStringLiteral("queueManual")) != nullptr);
        QObject* fc = f.harness.singleton(QStringLiteral("FocusContext"));
        QCOMPARE(fc->property("listId").toString(), QStringLiteral("queueManual"));

        // Escape #1: exit list focus, drawer stays open.
        f.press(Qt::Key_Escape);
        QCOMPARE(fc->property("listId").toString(), QString());
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);

        // Escape #2: close drawer, route unchanged.
        f.press(Qt::Key_Escape);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), false);
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
                 QStringLiteral("Album"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #31 Escape: compact NowPlayingSheet queue list -> sheet
    void escapeSheetListOrder() {
        MainFixture f;
        QVERIFY(f.init());

        f.window->resize(480, 760);
        f.waitSettled(25);
        QVERIFY(f.window->property("compactLayout").toBool());

        f.ctrl.setManualQueue({makeTrack(1), makeTrack(2)});
        QVERIFY(QMetaObject::invokeMethod(f.window, "openNowPlaying", Q_ARG(QVariant, QStringLiteral("Queue"))));
        f.waitSettled(30);
        QVERIFY(f.window->property("nowPlayingOpen").toBool());

        QQuickItem* sheetList = f.focusList(QStringLiteral("sheet_queueManual"));
        QVERIFY(sheetList != nullptr);
        QObject* fc = f.harness.singleton(QStringLiteral("FocusContext"));
        QCOMPARE(fc->property("region").toString(), QStringLiteral("sheet"));

        // Escape #1: exit sheet list focus, sheet stays open.
        f.press(Qt::Key_Escape);
        QCOMPARE(fc->property("listId").toString(), QString());
        QCOMPARE(f.window->property("nowPlayingOpen").toBool(), true);

        // Escape #2: close sheet.
        f.press(Qt::Key_Escape);
        QCOMPARE(f.window->property("nowPlayingOpen").toBool(), false);

        verifyNoWarnings(f.harness.warnings);
    }

    // #32 Escape: popups (EQ, transfer popover, context menu)
    void escapePopupsOrder() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-esc2"), QStringLiteral("Popup Album"), 2));
        f.window->setProperty("rightDrawerOpen", true);
        QVERIFY(f.focusList(QStringLiteral("albumTracks")) != nullptr);

        // Open EQ on top of focused list + open drawer.
        QVERIFY(QMetaObject::invokeMethod(f.window, "openEqualizerDialog"));
        f.waitSettled(25);
        QCOMPARE(f.window->property("equalizerDialogOpen").toBool(), true);

        // Escape #1: closes EQ only.
        f.press(Qt::Key_Escape);
        QCOMPARE(f.window->property("equalizerDialogOpen").toBool(), false);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);

        // Re-focus content list -> Escape #2 exits list -> Escape #3 closes drawer.
        QVERIFY(f.focusList(QStringLiteral("albumTracks")) != nullptr);
        QObject* fc = f.harness.singleton(QStringLiteral("FocusContext"));
        f.press(Qt::Key_Escape);
        QCOMPARE(fc->property("listId").toString(), QString());
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);
        f.press(Qt::Key_Escape);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), false);

        // TransferStatusPopover closes in one Escape leaving drawer untouched.
        f.window->setProperty("rightDrawerOpen", true);
        QObject* popover = f.findObject(QStringLiteral("transferStatusPopover"));
        QVERIFY(popover != nullptr);
        QVERIFY(QMetaObject::invokeMethod(popover, "open"));
        f.waitSettled(20);
        QCOMPARE(popover->property("opened").toBool(), true);
        f.press(Qt::Key_Escape);
        QCOMPARE(popover->property("opened").toBool(), false);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);

        verifyNoWarnings(f.harness.warnings);
    }

    // #33 Escape: text input blur preserving query, then drawer close
    void escapeTextBlurThenDrawer() {
        MainFixture f;
        QVERIFY(f.init());

        f.window->setProperty("rightDrawerOpen", true);
        QQuickItem* search = f.findItem(QStringLiteral("topBarSearchField"));
        QVERIFY(search != nullptr);
        search->forceActiveFocus();
        f.type(QStringLiteral("boards"));
        QCOMPARE(search->property("text").toString(), QStringLiteral("boards"));

        // Escape #1: blur search, preserve text, keep drawer open.
        f.press(Qt::Key_Escape);
        QVERIFY(!f.window->property("textInputFocused").toBool());
        QCOMPARE(search->property("text").toString(), QStringLiteral("boards"));
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);

        // Escape #2: close drawer.
        f.press(Qt::Key_Escape);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), false);

        verifyNoWarnings(f.harness.warnings);
    }

    // #34 Tab traversal: bounded cycle with no focus trap, Shift+Tab reverses, Tab leaves list
    void tabTraversalNoTrap() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-tab"), QStringLiteral("Tab Album"), 2));
        f.ctrl.hasCurrentTrack = true;
        emit f.ctrl.propertyChanged();
        f.window->setProperty("rightDrawerOpen", true);
        f.waitSettled(25);

        QQuickItem* search = f.findItem(QStringLiteral("topBarSearchField"));
        QVERIFY(search != nullptr);
        search->forceActiveFocus();
        f.waitSettled();

        bool sawAlbumList = false;
        bool sawDrawer = false;
        bool sawPlayer = false;
        bool returnedToStart = false;
        QQuickItem* firstAfterSearch = nullptr;

        for (int step = 0; step < 120; ++step) {
            f.press(Qt::Key_Tab, Qt::NoModifier, 5);
            QQuickItem* cur = f.activeFocusItem();
            QVERIFY(cur != nullptr);
            if (step == 0) firstAfterSearch = cur;
            if (cur->objectName() == QStringLiteral("keyboardList_albumTracks")) sawAlbumList = true;
            QVariant reg;
            QMetaObject::invokeMethod(f.window, "regionOf", Q_RETURN_ARG(QVariant, reg),
                                      Q_ARG(QVariant, QVariant::fromValue(cur)));
            if (reg.toString() == QStringLiteral("drawer")) sawDrawer = true;
            if (reg.toString() == QStringLiteral("player")) sawPlayer = true;
            if (cur == search) {
                returnedToStart = true;
                break;
            }
        }
        QVERIFY2(sawAlbumList, "Tab cycle did not reach album tracklist");
        QVERIFY2(sawDrawer, "Tab cycle did not reach right drawer");
        QVERIFY2(sawPlayer, "Tab cycle did not reach player bar");
        QVERIFY2(returnedToStart, "Tab cycle did not return to search field within 120 steps");

        // Shift+Tab reverses cleanly from firstAfterSearch back to search.
        QVERIFY(firstAfterSearch != nullptr);
        firstAfterSearch->forceActiveFocus();
        f.waitSettled();
        f.press(Qt::Key_Backtab, Qt::ShiftModifier);
        QCOMPARE(f.activeFocusItem(), search);

        // Tab from a focused KeyboardList leaves the list's keyboardActive mode.
        QQuickItem* list = f.focusList(QStringLiteral("albumTracks"));
        QVERIFY(list != nullptr);
        QCOMPARE(list->property("keyboardActive").toBool(), true);
        f.press(Qt::Key_Tab);
        QCOMPARE(list->property("keyboardActive").toBool(), false);
        QVERIFY(f.activeFocusItem() != list);

        verifyNoWarnings(f.harness.warnings);
    }

    // #35 Model and filter changes clamp/reset index and clear payload on blur
    void modelAndFilterClamping() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-c1"), QStringLiteral("Long Album"), 5));
        QQuickItem* list = f.focusList(QStringLiteral("albumTracks"));
        QVERIFY(list != nullptr);
        f.press(Qt::Key_End);
        QCOMPARE(list->property("currentIndex").toInt(), 4);

        // Replace album with fewer tracks (resets via loadAlbum, and test in-place clamp via queue).
        QVERIFY(f.loadAlbum(QStringLiteral("alb-c2"), QStringLiteral("Short Album"), 2));
        QCOMPARE(list->property("currentIndex").toInt(), -1);

        // In-place count shrink clamps currentIndex cleanly, and empty resets to -1.
        f.ctrl.setManualQueue({makeTrack(1), makeTrack(2), makeTrack(3)});
        f.window->setProperty("rightDrawerOpen", true);
        f.window->setProperty("activeDrawerTab", QStringLiteral("Queue"));
        f.waitSettled(20);
        QQuickItem* qList = f.focusList(QStringLiteral("queueManual"));
        QVERIFY(qList != nullptr);
        f.press(Qt::Key_End);
        QCOMPARE(qList->property("currentIndex").toInt(), 2);

        f.ctrl.setManualQueue({makeTrack(1)});
        f.waitSettled(20);
        QCOMPARE(qList->property("currentIndex").toInt(), 0);

        f.ctrl.clearManualQueue();
        f.waitSettled(20);
        QCOMPARE(qList->property("currentIndex").toInt(), -1);

        // Library offlineOnlyFilter toggle resets liked list.
        QVERIFY(f.navigateTo(QStringLiteral("Library")));
        const QString likedReq = f.bridge.lastRequestIdFor(QStringLiteral("library.liked.list"));
        f.bridge.reply(likedReq, QStringLiteral("library.liked.list"), {
            {QStringLiteral("tracks"), QVariantList{makeTrack(1), makeTrack(2)}}
        });
        f.waitSettled(20);
        QQuickItem* liked = f.focusList(QStringLiteral("libraryLiked"));
        QVERIFY(liked != nullptr);
        f.press(Qt::Key_Down);
        QCOMPARE(liked->property("currentIndex").toInt(), 1);
        QQuickItem* libView = f.findItem(QStringLiteral("libraryView"));
        libView->setProperty("offlineOnlyFilter", true);
        f.waitSettled(20);
        QCOMPARE(liked->property("currentIndex").toInt(), -1);

        // Payload cleared from FocusContext when blurred.
        QVERIFY(f.loadAlbum(QStringLiteral("alb-blur"), QStringLiteral("Blur Album"), 2));
        QVERIFY(f.focusList(QStringLiteral("albumTracks")) != nullptr);
        QObject* fc = f.harness.singleton(QStringLiteral("FocusContext"));
        QVERIFY(fc->property("hasFocusedTrack").toBool());
        f.press(Qt::Key_Escape);
        QVERIFY(!fc->property("hasFocusedTrack").toBool());
        QVERIFY(fc->property("focusedPayload").isNull());

        verifyNoWarnings(f.harness.warnings);
    }

    // #36 Accessibility properties & debounced announcement
    void accessibilityPropertiesAndAnnounce() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-a11y"), QStringLiteral("Alive 2007"), 3));
        QQuickItem* list = f.focusList(QStringLiteral("albumTracks"));
        QVERIFY(list != nullptr);

        // Static surface name on Qt >= 6.8 (Accessible.announce exists)
        QCOMPARE(list->property("accessibleName").toString(), QStringLiteral("Alive 2007 tracklist"));
        QVERIFY(list->property("accessibleSummary").toString().contains(QStringLiteral("Track 1")));

        // Debounced announcement settles within 250ms
        QTRY_VERIFY_WITH_TIMEOUT(
            list->property("lastAnnouncement").toString().contains(QStringLiteral("Track 1")), 500);

        QQuickItem* row0 = delegateAt(list, 0);
        QVERIFY(row0 != nullptr);
        const QString rowName = row0->property("accessibleName").toString();
        QVERIFY(rowName.contains(QStringLiteral("Track 1")));
        QVERIFY(rowName.contains(QStringLiteral("Daft Punk")));
        QCOMPARE(row0->property("selected").toBool(), true);

        // Transport buttons expose action names (not glyphs)
        QQuickItem* playBtn = f.findItem(QStringLiteral("playerPlayPauseButton"));
        QQuickItem* sourcesBtn = f.findItem(QStringLiteral("playerSourcesButton"));
        QQuickItem* eqBtn = f.findItem(QStringLiteral("playerEqButton"));
        QVERIFY(playBtn && sourcesBtn && eqBtn);
        QCOMPARE(playBtn->property("accessibleName").toString(), QStringLiteral("Play"));
        QCOMPARE(sourcesBtn->property("accessibleName").toString(), QStringLiteral("Toggle Sources"));
        QCOMPARE(eqBtn->property("accessibleName").toString(), QStringLiteral("Open Equalizer"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #37 Focus ring & FocusIndicator & dual-ring WCAG contrast
    void focusRingIndicatorAndContrast() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-ring"), QStringLiteral("Ring Album"), 2));
        QQuickItem* list = f.focusList(QStringLiteral("albumTracks"));
        QVERIFY(list != nullptr);
        QQuickItem* row0 = delegateAt(list, 0);
        QVERIFY(row0 != nullptr);
        QCOMPARE(row0->property("keyboardFocused").toBool(), true);
        QCOMPARE(row0->property("selected").toBool(), true);

        QQuickItem* indicator = f.findItem(QStringLiteral("focusIndicator"));
        QVERIFY(indicator != nullptr);
        // Non-empty list draws its own row rings -> FocusIndicator.target is null.
        QVERIFY(indicator->property("target").value<QObject*>() == nullptr);

        // Tab away from list -> row loses keyboardFocused but keeps selected.
        f.press(Qt::Key_Tab);
        QCOMPARE(row0->property("keyboardFocused").toBool(), false);
        QCOMPARE(row0->property("selected").toBool(), true);

        // Search field -> FocusIndicator.target is null.
        f.press(Qt::Key_K, Qt::ControlModifier);
        QVERIFY(indicator->property("target").value<QObject*>() == nullptr);

        // Generic control (settingsDebugModeSwitch) -> FocusIndicator.target is the switch
        // and the transient FocusRing is parented to the switch.
        QVERIFY(f.navigateTo(QStringLiteral("Settings")));
        QQuickItem* dbgSwitch = f.findItem(QStringLiteral("settingsDebugModeSwitch"));
        QVERIFY(dbgSwitch != nullptr);
        dbgSwitch->forceActiveFocus();
        f.waitSettled();
        QCOMPARE(indicator->property("target").value<QObject*>(), static_cast<QObject*>(dbgSwitch));
        QQuickItem* ring = dbgSwitch->findChild<QQuickItem*>(QStringLiteral("focusIndicatorRing"));
        QVERIFY(ring != nullptr);
        QCOMPARE(ring->parentItem(), dbgSwitch);

        // Dual-ring contrast >= 14:1 against bgSurface, bgHover, playing tint, and textPrimary.
        QObject* theme = f.harness.singleton(QStringLiteral("Theme"));
        QVERIFY(theme != nullptr);
        const QColor ringLight = theme->property("focusRingLight").value<QColor>();
        const QColor ringDark = theme->property("focusRingDark").value<QColor>();
        const QColor bgSurface = theme->property("bgSurface").value<QColor>();
        const QColor bgHover = theme->property("bgHover").value<QColor>();
        const QColor accent = theme->property("accent").value<QColor>();
        const QColor textPrimary = theme->property("textPrimary").value<QColor>();
        QColor playingOverlay = accent;
        playingOverlay.setAlphaF(0.08);
        const QColor playingSurface = blendOver(playingOverlay, bgSurface);

        QVERIFY2(contrastRatio(ringLight, bgSurface) >= 14.0, "light ring vs bgSurface < 14:1");
        QVERIFY2(contrastRatio(ringLight, bgHover) >= 14.0, "light ring vs bgHover < 14:1");
        QVERIFY2(contrastRatio(ringLight, playingSurface) >= 14.0, "light ring vs playing tint < 14:1");
        QVERIFY2(contrastRatio(ringDark, textPrimary) >= 14.0, "dark ring vs textPrimary < 14:1");

        verifyNoWarnings(f.harness.warnings);
    }

    // #38 Inline escape blocker
    void inlineEscapeBlocker() {
        MainFixture f;
        QVERIFY(f.init());

        f.window->setProperty("rightDrawerOpen", true);
        QObject* fc = f.harness.singleton(QStringLiteral("FocusContext"));
        QVERIFY(fc != nullptr);

        QVERIFY(QMetaObject::invokeMethod(fc, "pushEscapeBlocker"));
        f.waitSettled();
        QCOMPARE(f.findObject(QStringLiteral("shortcut_escape"))->property("enabled").toBool(), false);
        f.press(Qt::Key_Escape);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);

        QVERIFY(QMetaObject::invokeMethod(fc, "popEscapeBlocker"));
        f.waitSettled();
        QCOMPARE(f.findObject(QStringLiteral("shortcut_escape"))->property("enabled").toBool(), true);
        f.press(Qt::Key_Escape);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), false);

        verifyNoWarnings(f.harness.warnings);
    }
};

QTEST_MAIN(TestM16Focus)
#include "test_m16_focus.moc"
