// UI Milestone 18 offscreen integration tests (plan section 8: T4-T23).
//
// Covers the two M18 regressions end-to-end against the real AudioController +
// MockAudioBackend and the QML search state machine:
//   * reactive "Now Playing" row highlighting across playback transitions, and
//   * dedicated responsive Artists/Albums grids with counts, skeletons, empty and
//     degraded states, keyboard navigation and the All-snapshot projection that
//     guarantees zero extra `catalog.search` calls on a same-query tab switch.
//
// Hermetic: no live provider is contacted; `coreBridge` is the StubCoreBridge double and
// the real controller's stream handoff is driven through the same public entry point that
// the `stream.resolve` reply uses (`applyResolvedStream`).
#include "audio_controller.h"
#include "stub_core_bridge.h"
#include "test_audio_backend.h"
#include "test_keyboard_harness.h"

#include <QDebug>
#include <QGuiApplication>
#include <QPointer>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <algorithm>
#include <cmath>
#include <memory>

namespace {

// ---------------------------------------------------------------------------
// QML harness helpers (standalone views, mirroring the M15 test pattern)
// ---------------------------------------------------------------------------

class EngineHarness {
public:
    EngineHarness() {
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

class UiHost {
public:
    explicit UiHost(int width = 960, int height = 720) {
        window.resize(width, height);
        window.show();
    }

    bool ready() { return QTest::qWaitForWindowExposed(&window); }

    void attach(QQuickItem* item, int width = 960, int height = 720) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(width, height));
    }

    QQuickWindow window;
};

QQuickItem* createView(EngineHarness& harness, UiHost& host, const QString& typeName,
                       int width = 960, int height = 720) {
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        host.attach(item, width, height);
    }
    return item;
}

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

QQuickItem* delegateAt(QQuickItem* owner, int index) {
    if (owner == nullptr) return nullptr;
    QVariant returned;
    if (!QMetaObject::invokeMethod(owner, "delegateItem", Q_RETURN_ARG(QVariant, returned),
                                   Q_ARG(QVariant, index))) {
        return nullptr;
    }
    return returned.value<QQuickItem*>();
}

QQuickItem* flickableOf(QQuickItem* scrollView) {
    if (scrollView == nullptr) return nullptr;
    return scrollView->property("contentItem").value<QQuickItem*>();
}

QVariantMap localStreamCandidate(const QString& path) {
    QVariantMap candidate;
    candidate.insert(QStringLiteral("candidate_id"), QStringLiteral("cand-local"));
    candidate.insert(QStringLiteral("tier"), 1);
    candidate.insert(QStringLiteral("source_label"), QStringLiteral("Local"));
    candidate.insert(QStringLiteral("visibility"), QStringLiteral("ISOLATED"));
    candidate.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    candidate.insert(QStringLiteral("stream_url"), QUrl::fromLocalFile(path).toString());
    return candidate;
}

// ---------------------------------------------------------------------------
// Canned catalog payloads
// ---------------------------------------------------------------------------

QVariantMap artistResult(const QString& mbid, const QString& name,
                         const QString& disambiguation = QStringLiteral("Band")) {
    QVariantMap artist;
    artist.insert(QStringLiteral("mbid"), mbid);
    artist.insert(QStringLiteral("name"), name);
    artist.insert(QStringLiteral("disambiguation"), disambiguation);
    artist.insert(QStringLiteral("country"), QStringLiteral("US"));
    artist.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    return artist;
}

QVariantMap albumResult(const QString& mbid, const QString& title, const QString& artistName,
                        const QString& releaseDate = QStringLiteral("2001-03-12"),
                        const QString& releaseType = QStringLiteral("Album")) {
    QVariantMap album;
    album.insert(QStringLiteral("release_group_mbid"), mbid);
    album.insert(QStringLiteral("title"), title);
    album.insert(QStringLiteral("artist_name"), artistName);
    album.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-1"));
    album.insert(QStringLiteral("release_date"), releaseDate);
    album.insert(QStringLiteral("release_type"), releaseType);
    album.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    return album;
}

QVariantList tracksFromPayload(const QVariantMap& albumPayload) {
    return albumPayload.value(QStringLiteral("tracks")).toList();
}

// ---------------------------------------------------------------------------
// AlbumView + real AudioController fixture
// ---------------------------------------------------------------------------

class AlbumPlaybackFixture {
public:
    AlbumPlaybackFixture()
        : mockOwner(std::make_unique<MockAudioBackend>())
        , mock(mockOwner.get())
        , ctrl(std::move(mockOwner)) {}

    bool init() {
        harness.expose(&bridge, &ctrl);
        if (!host.ready()) return false;
        view = createView(harness, host, QStringLiteral("AlbumView"));
        QTest::qWait(20);
        return view != nullptr;
    }

    bool loadAlbum(const QString& mbid, const QString& title, int trackCount) {
        const QVariantMap album = m16::makeAlbumPayload(mbid, title, trackCount);
        tracks = tracksFromPayload(album);
        QVariantMap hint;
        hint.insert(QStringLiteral("title"), title);
        if (!QMetaObject::invokeMethod(view, "loadAlbum", Q_ARG(QVariant, mbid),
                                       Q_ARG(QVariant, hint))) {
            return false;
        }
        const QString requestId = bridge.lastRequestIdFor(QStringLiteral("catalog.album"));
        if (requestId.isEmpty()) return false;
        bridge.reply(requestId, QStringLiteral("catalog.album"), album);
        QTest::qWait(30);
        return view->property("loaded").toBool();
    }

    QQuickItem* trackList() { return findItem(view, QStringLiteral("keyboardList_albumTracks")); }

    QQuickItem* row(int index) { return delegateAt(trackList(), index); }

    // The production resolve path is `stream.resolve` -> applyResolvedStream(); a real
    // CoreBridge is intentionally not attached to this controller, so the test hands the
    // resolved candidate to the very same public entry point.
    void playIndex(int index) {
        ctrl.playTrackList(tracks, index, false);
        QTest::qWait(5);
        ctrl.applyResolvedStream(localStreamCandidate(
            QStringLiteral("/tmp/m18-ui/track-%1.flac").arg(index + 1)));
        QTest::qWait(20);
    }

    bool anyRowCurrent() {
        for (int i = 0; i < tracks.size(); ++i) {
            QQuickItem* item = row(i);
            if (item != nullptr && item->property("isCurrent").toBool()) return true;
        }
        return false;
    }

    StubCoreBridge bridge;
    std::unique_ptr<MockAudioBackend> mockOwner;
    MockAudioBackend* mock = nullptr;
    AudioController ctrl;
    EngineHarness harness;
    UiHost host;
    QQuickItem* view = nullptr;
    QVariantList tracks;
};

// ---------------------------------------------------------------------------
// SearchView fixture (stub bridge/controller: no playback under test here)
// ---------------------------------------------------------------------------

class SearchQmlFixture {
public:
    bool init(int width = 960, int height = 720) {
        harness.expose(&bridge, &ctrl);
        if (!host.ready()) return false;
        view = createView(harness, host, QStringLiteral("SearchView"), width, height);
        QTest::qWait(20);
        return view != nullptr;
    }

    int searchCalls() const { return bridge.requestCount(QStringLiteral("catalog.search")); }

    QString pendingSearchId() const { return bridge.lastRequestIdFor(QStringLiteral("catalog.search")); }

    void replyLastSearch(const QVariantMap& data, int settleMs = 30) {
        const QString requestId = pendingSearchId();
        if (requestId.isEmpty()) return;
        bridge.reply(requestId, QStringLiteral("catalog.search"), data);
        QTest::qWait(settleMs);
    }

    StubCoreBridge bridge;
    StubAudioController ctrl;
    EngineHarness harness;
    UiHost host;
    QQuickItem* view = nullptr;
};

void runForced(QQuickItem* view, const QString& query, const QString& filter) {
    QVERIFY(view != nullptr);
    QVERIFY(QMetaObject::invokeMethod(view, "runSearchForced", Q_ARG(QVariant, query),
                                      Q_ARG(QVariant, filter)));
}

void clickItem(QQuickItem* view, const QString& objectName) {
    QQuickItem* item = findItem(view, objectName);
    QVERIFY2(item != nullptr, qPrintable(objectName));
    QVERIFY(QMetaObject::invokeMethod(item, "click"));
}

} // namespace

class TestM18Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void m18AlbumViewHighlightReactive();
    void m18PlaybackNaturalEofAndStop();
    void m18ArtistsGridAndCounts();
    void m18ArtistsColdSkeletonAndEmpty();
    void m18AlbumsGridAndResponsiveColumns();
    void m18DegradedNotice();
    void m18GridKeyboardNavigation();
};

void TestM18Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

// Plan section 8 T4: the primary G1 regression. A track change must move the highlight
// without recreating delegates; pause keeps the row selected and flips the indicator; stop
// clears the highlight; zero QML warnings throughout.
void TestM18Ui::m18AlbumViewHighlightReactive() {
    AlbumPlaybackFixture f;
    QVERIFY(f.init());
    QVERIFY(f.loadAlbum(QStringLiteral("alb-1"), QStringLiteral("Discovery"), 3));

    QQuickItem* list = f.trackList();
    QVERIFY(list != nullptr);
    QCOMPARE(list->property("count").toInt(), 3);

    QQuickItem* row0 = f.row(0);
    QQuickItem* row1 = f.row(1);
    QVERIFY(row0 != nullptr);
    QVERIFY(row1 != nullptr);
    QCOMPARE(row0->property("isCurrent").toBool(), false);
    QCOMPARE(row1->property("isCurrent").toBool(), false);

    QPointer<QQuickItem> delegate0(row0);
    QPointer<QQuickItem> delegate1(row1);

    // Track 0: highlight appears on the first row and its indicator animates.
    f.playIndex(0);
    QVERIFY(f.ctrl.playing());
    QCOMPARE(row0->property("isCurrent").toBool(), true);
    QCOMPARE(row1->property("isCurrent").toBool(), false);
    QQuickItem* indicator0 = findItem(row0, QStringLiteral("nowPlayingIndicator"));
    QVERIFY(indicator0 != nullptr);
    QCOMPARE(indicator0->property("visible").toBool(), true);
    QCOMPARE(indicator0->property("active").toBool(), true);

    // Track 1: the highlight moves, both delegates are the exact same objects.
    f.playIndex(1);
    QCOMPARE(row0->property("isCurrent").toBool(), false);
    QCOMPARE(row1->property("isCurrent").toBool(), true);
    QVERIFY(!delegate0.isNull());
    QVERIFY(!delegate1.isNull());
    QVERIFY(f.row(0) == delegate0.data());
    QVERIFY(f.row(1) == delegate1.data());
    QQuickItem* indicator1 = findItem(row1, QStringLiteral("nowPlayingIndicator"));
    QVERIFY(indicator1 != nullptr);
    QCOMPARE(indicator1->property("visible").toBool(), true);
    QCOMPARE(indicator1->property("active").toBool(), true);

    // Pause: the row stays highlighted and the indicator switches to its paused form.
    f.ctrl.pause();
    QTest::qWait(20);
    QVERIFY(f.ctrl.paused());
    QCOMPARE(row1->property("isCurrent").toBool(), true);
    QCOMPARE(row1->property("isCurrentPaused").toBool(), true);
    QCOMPARE(indicator1->property("paused").toBool(), true);

    // Stop: every row highlight is cleared (the loaded track is retained for Play).
    f.ctrl.stop();
    QTest::qWait(20);
    QVERIFY(!f.ctrl.nowPlayingActive());
    QVERIFY(f.ctrl.hasCurrentTrack());
    QCOMPARE(row0->property("isCurrent").toBool(), false);
    QCOMPARE(row1->property("isCurrent").toBool(), false);
    QCOMPARE(indicator1->property("visible").toBool(), false);

    // Delegates survived every transition (no model reset / delegate churn).
    QVERIFY(f.row(0) == delegate0.data());
    QVERIFY(f.row(1) == delegate1.data());

    m16::verifyNoWarnings(f.harness.warnings);
}

// Plan section 8 T5/T6/T8/T9: Next/Previous, natural EOF auto-advance, Stop/Play restore and
// repeat-one keep the reactive row highlight in lockstep with the controller.
void TestM18Ui::m18PlaybackNaturalEofAndStop() {
    AlbumPlaybackFixture f;
    QVERIFY(f.init());
    QVERIFY(f.loadAlbum(QStringLiteral("alb-1"), QStringLiteral("Discovery"), 3));

    QQuickItem* row0 = f.row(0);
    QQuickItem* row1 = f.row(1);
    QQuickItem* row2 = f.row(2);
    QVERIFY(row0 != nullptr);
    QVERIFY(row1 != nullptr);
    QVERIFY(row2 != nullptr);
    QPointer<QQuickItem> delegate0(row0);

    f.playIndex(0);
    QCOMPARE(row0->property("isCurrent").toBool(), true);
    const quint64 revisionStart = f.ctrl.currentTrackRevision();

    // next(): the controller advances and the highlight follows on the first event turn.
    f.ctrl.next();
    QTest::qWait(20);
    QVERIFY(f.ctrl.currentTrackRevision() > revisionStart);
    QCOMPARE(f.ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(),
             QStringLiteral("rec-2"));
    QCOMPARE(row0->property("isCurrent").toBool(), false);
    QCOMPARE(row1->property("isCurrent").toBool(), true);
    f.ctrl.applyResolvedStream(localStreamCandidate(QStringLiteral("/tmp/m18-ui/track-2.flac")));
    QTest::qWait(20);
    QVERIFY(f.ctrl.playing());

    // previous(): history returns to track 0, the highlight moves back.
    f.ctrl.previous();
    QTest::qWait(20);
    QCOMPARE(f.ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(),
             QStringLiteral("rec-1"));
    QCOMPARE(row0->property("isCurrent").toBool(), true);
    QCOMPARE(row1->property("isCurrent").toBool(), false);
    f.ctrl.applyResolvedStream(localStreamCandidate(QStringLiteral("/tmp/m18-ui/track-1.flac")));
    QTest::qWait(20);

    // Natural EOF auto-advance: endOfMedia -> advanceNext -> new revision + moved highlight.
    const quint64 revisionBeforeEof = f.ctrl.currentTrackRevision();
    f.mock->triggerEndOfMedia();
    QTest::qWait(20);
    QVERIFY(f.ctrl.currentTrackRevision() > revisionBeforeEof);
    QCOMPARE(f.ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(),
             QStringLiteral("rec-2"));
    QCOMPARE(row0->property("isCurrent").toBool(), false);
    QCOMPARE(row1->property("isCurrent").toBool(), true);
    QVERIFY(f.ctrl.nowPlayingActive());

    // Stop clears every highlight but keeps the loaded track; Play restores it.
    f.ctrl.stop();
    QTest::qWait(20);
    QVERIFY(!f.ctrl.nowPlayingActive());
    QVERIFY(!f.anyRowCurrent());
    QCOMPARE(f.ctrl.currentTrack().value(QStringLiteral("recording_mbid")).toString(),
             QStringLiteral("rec-2"));
    f.ctrl.play();
    QTest::qWait(20);
    QVERIFY(f.ctrl.nowPlayingActive());
    QCOMPARE(row1->property("isCurrent").toBool(), true);
    QCOMPARE(row0->property("isCurrent").toBool(), false);

    // Repeat-one EOF replays the same track: revision stable, same row stays highlighted.
    f.ctrl.setRepeatMode(QStringLiteral("one"));
    const quint64 revisionRepeatOne = f.ctrl.currentTrackRevision();
    const int seeksBefore = f.mock->seekCalls;
    f.mock->triggerEndOfMedia();
    QTest::qWait(20);
    QCOMPARE(f.ctrl.currentTrackRevision(), revisionRepeatOne);
    QCOMPARE(f.mock->seekCalls, seeksBefore + 1);
    QCOMPARE(row1->property("isCurrent").toBool(), true);
    QCOMPARE(row0->property("isCurrent").toBool(), false);
    QCOMPARE(row2->property("isCurrent").toBool(), false);
    QVERIFY(f.ctrl.nowPlayingActive());

    // No delegate was ever recreated along the whole sequence.
    QVERIFY(f.row(0) == delegate0.data());

    m16::verifyNoWarnings(f.harness.warnings);
}

// Plan section 8 T13/T16/T0: an All reply populates the M16 carousels, and the Artists chip
// projection renders a dedicated responsive grid with the same ids in order and zero extra
// catalog.search calls.
void TestM18Ui::m18ArtistsGridAndCounts() {
    SearchQmlFixture f;
    QVERIFY(f.init());

    runForced(f.view, QStringLiteral("daft punk"), QStringLiteral("all"));
    const QString requestId = f.pendingSearchId();
    QVERIFY(!requestId.isEmpty());
    const StubCoreBridge::Call* call = f.bridge.lastCallFor(QStringLiteral("catalog.search"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("query")).toString(), QStringLiteral("daft punk"));
    QCOMPARE(call->params.value(QStringLiteral("filter")).toString(), QStringLiteral("all"));
    QCOMPARE(call->params.value(QStringLiteral("limit")).toInt(), 12);

    const QVariantMap albumPayload = m16::makeAlbumPayload(
        QStringLiteral("alb-1"), QStringLiteral("Discovery"), 3);
    const QVariantList tracks = tracksFromPayload(albumPayload);
    QVariantMap allReply;
    allReply.insert(QStringLiteral("filter"), QStringLiteral("all"));
    allReply.insert(QStringLiteral("tracks"), tracks);
    allReply.insert(QStringLiteral("artists"),
                    QVariantList{artistResult(QStringLiteral("art-1"), QStringLiteral("Daft Punk"),
                                              QStringLiteral("French electronic duo")),
                                 artistResult(QStringLiteral("art-2"), QStringLiteral("Daft Punk Tribute"),
                                              QStringLiteral("Cover band"))});
    allReply.insert(QStringLiteral("albums"),
                    QVariantList{albumResult(QStringLiteral("alb-1"), QStringLiteral("Discovery"),
                                             QStringLiteral("Daft Punk")),
                                 albumResult(QStringLiteral("alb-2"), QStringLiteral("Homework"),
                                             QStringLiteral("Daft Punk"), QStringLiteral("1997-01-20"))});
    allReply.insert(QStringLiteral("degraded"), false);
    f.replyLastSearch(allReply);

    // The All branch keeps the frozen M16 object names: carousels + songs list alias.
    QQuickItem* artistsCarousel = findItem(f.view, QStringLiteral("searchArtistsCarousel"));
    QVERIFY(artistsCarousel != nullptr);
    QCOMPARE(artistsCarousel->property("count").toInt(), 2);
    QQuickItem* albumsCarousel = findItem(f.view, QStringLiteral("searchAlbumsCarousel"));
    QVERIFY(albumsCarousel != nullptr);
    QCOMPARE(albumsCarousel->property("count").toInt(), 2);
    QQuickItem* songsList = findItem(f.view, QStringLiteral("searchTracksList"));
    QVERIFY(songsList != nullptr);
    QCOMPARE(songsList->property("count").toInt(), 3);
    QVERIFY(findItem(f.view, QStringLiteral("keyboardList_searchTracks")) != nullptr);

    // All -> Artists within the same query: instant snapshot projection, zero provider calls.
    const int callsBefore = f.searchCalls();
    clickItem(f.view, QStringLiteral("searchFilterChip_artists"));
    QTest::qWait(20);
    QCOMPARE(f.searchCalls(), callsBefore);
    QCOMPARE(f.view->property("activeFilter").toString(), QStringLiteral("artists"));
    QCOMPARE(f.view->property("loading").toBool(), false);

    QQuickItem* grid = findItem(f.view, QStringLiteral("searchArtistsGrid"));
    QVERIFY(grid != nullptr);
    QCOMPARE(grid->property("visible").toBool(), true);
    QCOMPARE(grid->property("count").toInt(), 2);
    QQuickItem* card0 = delegateAt(grid, 0);
    QQuickItem* card1 = delegateAt(grid, 1);
    QVERIFY(card0 != nullptr);
    QVERIFY(card1 != nullptr);
    QCOMPARE(card0->property("itemId").toString(), QStringLiteral("art-1"));
    QCOMPARE(card1->property("itemId").toString(), QStringLiteral("art-2"));

    QQuickItem* artistBadge = findItem(f.view, QStringLiteral("searchCount_artists"));
    QVERIFY(artistBadge != nullptr);
    QCOMPARE(artistBadge->property("visible").toBool(), true);
    QCOMPARE(artistBadge->property("text").toString(), QStringLiteral("2"));
    QQuickItem* allBadge = findItem(f.view, QStringLiteral("searchCount_all"));
    QVERIFY(allBadge != nullptr);
    QCOMPARE(allBadge->property("text").toString(), QStringLiteral("7"));
    QCOMPARE(f.view->property("trackResultCount").toInt(), 3);
    QCOMPARE(f.view->property("artistResultCount").toInt(), 2);
    QCOMPARE(f.view->property("albumResultCount").toInt(), 2);

    // T0 diagnostic: discriminated payload vs presentation for the Artists filter.
    qInfo() << "M18 diagnostic: artists grid count =" << grid->property("count").toInt()
            << "carousel count =" << artistsCarousel->property("count").toInt()
            << "badge =" << artistBadge->property("text").toString();

    m16::verifyNoWarnings(f.harness.warnings);
}

// Plan section 8 T14/T15: a cold Artists filter paints skeletons, and an empty artists slice
// produces the explicit per-branch empty state (never a silently blank tab).
void TestM18Ui::m18ArtistsColdSkeletonAndEmpty() {
    SearchQmlFixture f;
    QVERIFY(f.init());

    runForced(f.view, QStringLiteral("nobody"), QStringLiteral("artists"));
    QTest::qWait(10);
    QCOMPARE(f.view->property("loading").toBool(), true);

    QQuickItem* skeleton = findItem(f.view, QStringLiteral("searchSkeletonGrid"));
    QVERIFY(skeleton != nullptr);
    QCOMPARE(skeleton->property("visible").toBool(), true);
    QQuickItem* emptyState = findItem(f.view, QStringLiteral("searchEmptyState"));
    QVERIFY(emptyState != nullptr);
    QCOMPARE(emptyState->property("visible").toBool(), false);
    QQuickItem* grid = findItem(f.view, QStringLiteral("searchArtistsGrid"));
    QVERIFY(grid != nullptr);
    QCOMPARE(grid->property("count").toInt(), 0);
    QCOMPARE(grid->property("visible").toBool(), false);

    QVariantMap emptyReply;
    emptyReply.insert(QStringLiteral("filter"), QStringLiteral("artists"));
    emptyReply.insert(QStringLiteral("artists"), QVariantList{});
    emptyReply.insert(QStringLiteral("degraded"), false);
    f.replyLastSearch(emptyReply);

    QCOMPARE(f.view->property("loading").toBool(), false);
    QCOMPARE(skeleton->property("visible").toBool(), false);
    QCOMPARE(emptyState->property("visible").toBool(), true);
    QVERIFY(emptyState->property("text").toString().contains(QStringLiteral("No artists matched")));
    QCOMPARE(f.view->property("artistResultCount").toInt(), 0);
    QCOMPARE(grid->property("visible").toBool(), false);

    m16::verifyNoWarnings(f.harness.warnings);
}

// Plan section 8 T18/T19: the Albums filter renders a responsive grid whose columns and cell
// width follow the documented formula at the 360/480/800/1200 breakpoints.
void TestM18Ui::m18AlbumsGridAndResponsiveColumns() {
    SearchQmlFixture f;
    QVERIFY(f.init());

    runForced(f.view, QStringLiteral("discovery"), QStringLiteral("albums"));
    const QString requestId = f.pendingSearchId();
    QVERIFY(!requestId.isEmpty());
    const StubCoreBridge::Call* call = f.bridge.lastCallFor(QStringLiteral("catalog.search"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("filter")).toString(), QStringLiteral("albums"));

    QVariantList albums;
    for (int i = 1; i <= 4; ++i) {
        albums.append(albumResult(QStringLiteral("alb-%1").arg(i),
                                  QStringLiteral("Album %1").arg(i),
                                  QStringLiteral("Daft Punk"),
                                  QStringLiteral("200%1-01-01").arg(i)));
    }
    QVariantMap reply;
    reply.insert(QStringLiteral("filter"), QStringLiteral("albums"));
    reply.insert(QStringLiteral("albums"), albums);
    reply.insert(QStringLiteral("degraded"), false);
    f.replyLastSearch(reply);

    QQuickItem* grid = findItem(f.view, QStringLiteral("searchAlbumsGrid"));
    QVERIFY(grid != nullptr);
    QCOMPARE(grid->property("visible").toBool(), true);
    QCOMPARE(grid->property("count").toInt(), 4);
    QQuickItem* card0 = delegateAt(grid, 0);
    QVERIFY(card0 != nullptr);
    QCOMPARE(card0->property("itemId").toString(), QStringLiteral("alb-1"));
    QQuickItem* badge = findItem(f.view, QStringLiteral("searchCount_albums"));
    QVERIFY(badge != nullptr);
    QCOMPARE(badge->property("text").toString(), QStringLiteral("4"));

    const int widths[] = {360, 480, 800, 1200};
    for (int width : widths) {
        f.view->setSize(QSizeF(width, 720));
        QTest::qWait(50);
        const int gridWidth = qRound(grid->property("width").toDouble());
        QVERIFY2(gridWidth > 0, qPrintable(QStringLiteral("width %1").arg(width)));
        const int expectedColumns = std::min(
            6, std::max(1, static_cast<int>(std::floor((gridWidth + 16) / 166.0))));
        const int columns = grid->property("columns").toInt();
        QCOMPARE(columns, expectedColumns);
        const int expectedCellWidth = std::min(
            220, static_cast<int>(std::floor((gridWidth - (columns - 1) * 16) / static_cast<double>(columns))));
        QCOMPARE(qRound(grid->property("cellWidth").toDouble()), expectedCellWidth);
        QQuickItem* card = delegateAt(grid, 0);
        QVERIFY(card != nullptr);
        QVERIFY(qAbs(card->width() - expectedCellWidth) < 1.0);
        QVERIFY2(card->width() * columns + (columns - 1) * 16 <= gridWidth + 1,
                 qPrintable(QStringLiteral("cards overflow at width %1").arg(width)));
        // The materialized 2D layout must match the reported column count (guards a
        // single-column regression where the formula says N but the GridView wraps at 1).
        QQuickItem* card1 = delegateAt(grid, 1);
        if (columns > 1 && card1 != nullptr) {
            const double y0 = card->mapToItem(grid, QPointF(0, 0)).y();
            const double y1 = card1->mapToItem(grid, QPointF(0, 0)).y();
            QCOMPARE(qRound(y1), qRound(y0));
            QQuickItem* nextRowCard = delegateAt(grid, columns);
            if (nextRowCard != nullptr) {
                const double yNext = nextRowCard->mapToItem(grid, QPointF(0, 0)).y();
                QVERIFY2(yNext > y0 + 1.0,
                         qPrintable(QStringLiteral("columns not wrapping at width %1").arg(width)));
            }
        }
    }

    m16::verifyNoWarnings(f.harness.warnings);
}

// Plan section 8 T17: a degraded artists response keeps the local cards/count visible and adds
// the explicit degraded notice (and the partial badge), without the offline wording.
void TestM18Ui::m18DegradedNotice() {
    SearchQmlFixture f;
    QVERIFY(f.init());

    runForced(f.view, QStringLiteral("local only"), QStringLiteral("artists"));
    QVERIFY(!f.pendingSearchId().isEmpty());

    QVariantMap reply;
    reply.insert(QStringLiteral("filter"), QStringLiteral("artists"));
    reply.insert(QStringLiteral("artists"),
                 QVariantList{artistResult(QStringLiteral("art-local"), QStringLiteral("Local Artist"),
                                           QStringLiteral("PeerPolis local"))});
    reply.insert(QStringLiteral("degraded"), true);
    reply.insert(QStringLiteral("degraded_categories"), QVariantList{QStringLiteral("artists")});
    reply.insert(QStringLiteral("warnings"),
                 QVariantList{QStringLiteral("MusicBrainz artists request failed: 503")});
    f.replyLastSearch(reply);

    QQuickItem* notice = findItem(f.view, QStringLiteral("searchDegradedNotice"));
    QVERIFY(notice != nullptr);
    QCOMPARE(notice->property("visible").toBool(), true);
    QQuickItem* offline = findItem(f.view, QStringLiteral("searchOfflineNotice"));
    QVERIFY(offline != nullptr);
    QCOMPARE(offline->property("visible").toBool(), false);

    QQuickItem* grid = findItem(f.view, QStringLiteral("searchArtistsGrid"));
    QVERIFY(grid != nullptr);
    QCOMPARE(grid->property("visible").toBool(), true);
    QCOMPARE(grid->property("count").toInt(), 1);
    QCOMPARE(delegateAt(grid, 0)->property("itemId").toString(), QStringLiteral("art-local"));
    QQuickItem* badge = findItem(f.view, QStringLiteral("searchCount_artists"));
    QVERIFY(badge != nullptr);
    QCOMPARE(badge->property("text").toString(), QStringLiteral("1"));
    QQuickItem* partial = findItem(f.view, QStringLiteral("searchCountPartial_artists"));
    QVERIFY(partial != nullptr);
    QCOMPARE(partial->property("visible").toBool(), true);

    m16::verifyNoWarnings(f.harness.warnings);
}

// Plan section 8 T20/T21/T22: 2D keyboard navigation math, Enter/Shift+Enter routing, Escape
// releasing FocusContext and scroll-into-view through the outer ScrollView.
void TestM18Ui::m18GridKeyboardNavigation() {
    m16::MainFixture f;
    QVERIFY(f.init());

    // A short viewport makes PageUp/PageDown and scroll-into-view observable.
    f.window->resize(800, 600);
    f.waitSettled(60);
    QVERIFY(f.navigateTo(QStringLiteral("Search"),
                         {{QStringLiteral("query"), QStringLiteral("daft punk")}}));

    const QString searchRequest = f.bridge.lastRequestIdFor(QStringLiteral("catalog.search"));
    QVERIFY(!searchRequest.isEmpty());

    QVariantList artists;
    for (int i = 1; i <= 12; ++i) {
        artists.append(artistResult(QStringLiteral("art-%1").arg(i),
                                    QStringLiteral("Artist %1").arg(i)));
    }
    QVariantMap allReply;
    allReply.insert(QStringLiteral("filter"), QStringLiteral("all"));
    allReply.insert(QStringLiteral("tracks"), QVariantList{});
    allReply.insert(QStringLiteral("artists"), artists);
    allReply.insert(QStringLiteral("albums"),
                    QVariantList{albumResult(QStringLiteral("alb-1"), QStringLiteral("Album One"),
                                             QStringLiteral("Daft Punk")),
                                 albumResult(QStringLiteral("alb-2"), QStringLiteral("Album Two"),
                                             QStringLiteral("Daft Punk"))});
    allReply.insert(QStringLiteral("degraded"), false);
    f.bridge.reply(searchRequest, QStringLiteral("catalog.search"), allReply);
    f.waitSettled(40);

    // Artists chip: the All snapshot is projected instantly into the dedicated grid.
    QQuickItem* artistsChip = f.findItem(QStringLiteral("searchFilterChip_artists"));
    QVERIFY(artistsChip != nullptr);
    QVERIFY(QMetaObject::invokeMethod(artistsChip, "click"));
    f.waitSettled(30);

    QQuickItem* grid = f.findItem(QStringLiteral("searchArtistsGrid"));
    QVERIFY(grid != nullptr);
    QCOMPARE(grid->property("count").toInt(), 12);
    QCOMPARE(grid->property("visible").toBool(), true);

    // Geometry follows the documented breakpoint formula.
    const int gridWidth = qRound(grid->property("width").toDouble());
    QVERIFY(gridWidth > 0);
    const int columns = grid->property("columns").toInt();
    const int expectedColumns =
        std::min(6, std::max(1, static_cast<int>(std::floor((gridWidth + 16) / 166.0))));
    QCOMPARE(columns, expectedColumns);
    QVERIFY2(columns >= 2, "the 800px window must wrap the grid into multiple columns");
    QVERIFY(columns < 12);

    // Focus enters the grid, selects the first card and publishes FocusContext.
    grid->forceActiveFocus();
    f.waitSettled(25);
    QCOMPARE(grid->property("currentIndex").toInt(), 0);
    QObject* focusContext = f.harness.singleton(QStringLiteral("FocusContext"));
    QVERIFY(focusContext != nullptr);
    QCOMPARE(focusContext->property("listId").toString(), QStringLiteral("searchArtists"));

    // Left/Right/Up/Down/Home/End math (2D, clamped, no wrap).
    f.press(Qt::Key_Right);
    QCOMPARE(grid->property("currentIndex").toInt(), 1);
    f.press(Qt::Key_Left);
    QCOMPARE(grid->property("currentIndex").toInt(), 0);
    f.press(Qt::Key_Down);
    QCOMPARE(grid->property("currentIndex").toInt(), std::min(11, columns));
    f.press(Qt::Key_Up);
    QCOMPARE(grid->property("currentIndex").toInt(), 0);
    f.press(Qt::Key_End);
    QCOMPARE(grid->property("currentIndex").toInt(), 11);
    f.press(Qt::Key_Home);
    QCOMPARE(grid->property("currentIndex").toInt(), 0);

    // Scroll-into-view through the outer ScrollView (plan section 6.4): End reveals the last
    // card and Home scrolls back to the first one.
    QQuickItem* searchView = f.findItem(QStringLiteral("searchView"));
    QVERIFY(searchView != nullptr);
    QQuickItem* flickable = flickableOf(searchView);
    QVERIFY(flickable != nullptr);
    QQuickItem* contentItem = flickable->property("contentItem").value<QQuickItem*>();
    QVERIFY(contentItem != nullptr);
    f.press(Qt::Key_Home);
    f.waitSettled(20);
    const double gridTop = grid->mapToItem(contentItem, QPointF(0, 0)).y();
    const double contentYBeforeEnd = flickable->property("contentY").toDouble();
    QVERIFY2(contentYBeforeEnd <= gridTop + 1.0,
             "Home must leave the outer ScrollView at the grid's first row");
    f.press(Qt::Key_End);
    f.waitSettled(25);
    QCOMPARE(grid->property("currentIndex").toInt(), 11);
    const double contentYAfterEnd = flickable->property("contentY").toDouble();
    QVERIFY2(contentYAfterEnd > contentYBeforeEnd,
             "End did not scroll the outer SearchView to reveal the last grid card");
    QQuickItem* lastCard = delegateAt(grid, 11);
    QVERIFY(lastCard != nullptr);
    const QPointF lastCardPos = lastCard->mapToItem(contentItem, QPointF(0, 0));
    QVERIFY2(lastCardPos.y() >= contentYAfterEnd - 1.0, "last card is above the viewport");
    QVERIFY2(lastCardPos.y() + lastCard->height()
                 <= contentYAfterEnd + flickable->property("height").toDouble() + 1.0,
             "last card is below the viewport");

    f.press(Qt::Key_Home);
    f.waitSettled(25);
    QCOMPARE(grid->property("currentIndex").toInt(), 0);
    const double contentYAfterHome = flickable->property("contentY").toDouble();
    QVERIFY2(contentYAfterHome < contentYAfterEnd,
             "Home did not scroll the outer SearchView back to the first grid card");
    QQuickItem* firstCard = delegateAt(grid, 0);
    QVERIFY(firstCard != nullptr);
    const QPointF firstCardPos = firstCard->mapToItem(contentItem, QPointF(0, 0));
    QVERIFY2(firstCardPos.y() >= contentYAfterHome - 1.0, "first card is above the viewport");
    QVERIFY2(firstCardPos.y() + firstCard->height()
                 <= contentYAfterHome + flickable->property("height").toDouble() + 1.0,
             "first card is below the viewport");

    // PageUp/PageDown use columns * viewport rows; the last card is clamped.
    QVariant stepValue;
    QVERIFY(QMetaObject::invokeMethod(grid, "pageStep", Q_RETURN_ARG(QVariant, stepValue)));
    const int pageStep = stepValue.toInt();
    const int gap = grid->property("gap").toInt();
    const int cellHeight = qRound(grid->property("cellHeight").toDouble());
    const int viewportHeight = qRound(flickable->property("height").toDouble());
    const int expectedPageStep =
        columns * std::max(1, viewportHeight / (cellHeight + gap));
    QCOMPARE(pageStep, expectedPageStep);
    f.press(Qt::Key_Home);
    f.press(Qt::Key_PageDown);
    QCOMPARE(grid->property("currentIndex").toInt(), std::min(11, pageStep));
    f.press(Qt::Key_PageDown);
    QCOMPARE(grid->property("currentIndex").toInt(), std::min(11, pageStep * 2));
    f.press(Qt::Key_PageUp);
    QCOMPARE(grid->property("currentIndex").toInt(),
             std::max(0, std::min(11, pageStep * 2) - pageStep));
    for (int i = 0; i < 12; ++i) {
        f.press(Qt::Key_PageDown);
    }
    QCOMPARE(grid->property("currentIndex").toInt(), 11);

    // Enter activates the current card: artist route with the right mbid.
    f.press(Qt::Key_Home);
    f.press(Qt::Key_Right);
    f.press(Qt::Key_Return);
    f.waitSettled(40);
    QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
             QStringLiteral("Artist"));
    QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("id")).toString(),
             QStringLiteral("art-2"));

    // Returning to the same query reuses the cached All snapshot (no extra provider call).
    const int callsBeforeReturn = f.bridge.requestCount(QStringLiteral("catalog.search"));
    QVERIFY(f.navigateTo(QStringLiteral("Search"),
                         {{QStringLiteral("query"), QStringLiteral("daft punk")}}));
    f.waitSettled(30);
    QCOMPARE(f.bridge.requestCount(QStringLiteral("catalog.search")), callsBeforeReturn);

    // Shift+Enter opens the card context menu; Escape closes it and then releases the list.
    grid = f.findItem(QStringLiteral("searchArtistsGrid"));
    QVERIFY(grid != nullptr);
    // A route round-trip resets the grid's currentIndex to -1, so re-enter through the
    // documented focus helper (Main.focusPrimaryList uses the same entry point).
    QVariant focused;
    QVERIFY(QMetaObject::invokeMethod(grid, "focusFirst", Q_RETURN_ARG(QVariant, focused)));
    QVERIFY(focused.toBool());
    f.waitSettled(25);
    QCOMPARE(grid->property("currentIndex").toInt(), 0);
    f.press(Qt::Key_Return, Qt::ShiftModifier);
    f.waitSettled(25);
    QObject* menu = f.findObject(QStringLiteral("contextMenuSearch"));
    QVERIFY(menu != nullptr);
    QCOMPARE(menu->property("opened").toBool(), true);
    f.press(Qt::Key_Escape);
    QCOMPARE(menu->property("opened").toBool(), false);
    f.press(Qt::Key_Escape);
    QCOMPARE(focusContext->property("listId").toString(), QString());

    // Albums grid: Enter routes to the album at the current index.
    QVERIFY(f.navigateTo(QStringLiteral("Search"),
                         {{QStringLiteral("query"), QStringLiteral("daft punk")}}));
    f.waitSettled(30);
    QQuickItem* albumsChip = f.findItem(QStringLiteral("searchFilterChip_albums"));
    QVERIFY(albumsChip != nullptr);
    QVERIFY(QMetaObject::invokeMethod(albumsChip, "click"));
    f.waitSettled(30);
    QQuickItem* albumsGrid = f.findItem(QStringLiteral("searchAlbumsGrid"));
    QVERIFY(albumsGrid != nullptr);
    QCOMPARE(albumsGrid->property("count").toInt(), 2);
    albumsGrid->forceActiveFocus();
    f.waitSettled(25);
    QCOMPARE(albumsGrid->property("currentIndex").toInt(), 0);
    f.press(Qt::Key_Right);
    QCOMPARE(albumsGrid->property("currentIndex").toInt(), 1);
    f.press(Qt::Key_Return);
    f.waitSettled(40);
    QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
             QStringLiteral("Album"));
    QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("id")).toString(),
             QStringLiteral("alb-2"));

    m16::verifyNoWarnings(f.harness.warnings);
}

QTEST_MAIN(TestM18Ui)
#include "test_m18_ui.moc"
