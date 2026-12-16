// UI Milestone 95 offscreen tests: responsive desktop layout, wrapping view
// toolbars, TrackRow adaptation and non-overflowing two-row PlayerBar.
#include "test_keyboard_harness.h"

#include <QPointF>
#include <QQmlComponent>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSet>
#include <QSignalSpy>
#include <QtTest/QtTest>

#include <cmath>
#include <functional>
#include <memory>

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

void collectItems(QQuickItem* root, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    out.append(root);
    for (QQuickItem* child : root->childItems()) collectItems(child, out);
}

void collectByName(QQuickItem* root, const QString& name, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collectByName(child, name, out);
}

QQuickItem* ancestorWithProperty(QQuickItem* item, const char* property)
{
    if (item == nullptr) return nullptr;
    for (QQuickItem* p = item->parentItem(); p != nullptr; p = p->parentItem()) {
        if (p->metaObject()->indexOfProperty(property) >= 0) return p;
    }
    return nullptr;
}

bool isInteractiveItem(QQuickItem* item)
{
    if (item == nullptr) return false;
    return item->inherits("QQuickAbstractButton")
        || item->inherits("QQuickComboBox")
        || item->inherits("QQuickTextField");
}

bool isButtonOrChip(QQuickItem* item)
{
    if (item == nullptr) return false;
    if (item->inherits("QQuickAbstractButton")) return true;
    static const QSet<QString> chips = {
        QStringLiteral("playerPartyPill"),
        QStringLiteral("playerRadioBadge"),
        QStringLiteral("playerOfflinePill"),
        QStringLiteral("playerSourceChip"),
        QStringLiteral("playerRemoteChip"),
        QStringLiteral("playerCastChip"),
        QStringLiteral("playerRestoredSessionChip"),
        QStringLiteral("playerContinuityChip"),
        QStringLiteral("playerSeedingStatus"),
        QStringLiteral("visibilityBadge"),
    };
    return chips.contains(item->objectName());
}

bool containsDescendant(QQuickItem* ancestor, QQuickItem* target)
{
    if (ancestor == nullptr || target == nullptr) return false;
    for (QQuickItem* p = target; p != nullptr; p = p->parentItem()) {
        if (p == ancestor) return true;
    }
    return false;
}

qreal leftIn(QQuickItem* item, QQuickItem* root)
{
    return item->mapToItem(root, QPointF(0, 0)).x();
}

qreal rightIn(QQuickItem* item, QQuickItem* root)
{
    return leftIn(item, root) + item->width();
}

QVariantMap makeLongLikedTrack(int index)
{
    const QString key = QStringLiteral("liked-%1").arg(index);
    QVariantMap m;
    m.insert(QStringLiteral("track_key"), key);
    m.insert(QStringLiteral("recording_mbid"), key);
    m.insert(QStringLiteral("title"),
             QStringLiteral("One More Time (The Extraordinarily Long Live Extended Remix %1)").arg(index));
    m.insert(QStringLiteral("artist_name"),
             QStringLiteral("Daft Punk and the Magnificent Long Ensemble Orchestra"));
    m.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-1"));
    m.insert(QStringLiteral("album_title"),
             QStringLiteral("Discovery (25th Anniversary Remastered Deluxe Edition)"));
    m.insert(QStringLiteral("album_mbid"), QStringLiteral("alb-1"));
    m.insert(QStringLiteral("duration_ms"), 245000 + index * 1000);
    m.insert(QStringLiteral("availability_tier"), QStringLiteral("local"));
    return m;
}

void serviceLibraryCalls(StubCoreBridge& bridge,
                         QSet<QString>& seen,
                         const QVariantList& tracks,
                         const QVariantList& playlists,
                         const QVariantList& playlistTracks)
{
    for (int pass = 0; pass < 4; ++pass) {
        QList<StubCoreBridge::Call> pending;
        for (const StubCoreBridge::Call& call : bridge.calls()) {
            if (!seen.contains(call.requestId)) pending.append(call);
        }
        if (pending.isEmpty()) break;
        for (const StubCoreBridge::Call& call : pending) {
            seen.insert(call.requestId);
            if (call.method == QStringLiteral("library.liked.list")) {
                QVariantList keys;
                for (const QVariant& t : tracks) {
                    keys.append(t.toMap().value(QStringLiteral("recording_mbid")).toString());
                }
                bridge.reply(call.requestId, call.method, QVariantMap{
                    {QStringLiteral("tracks"), tracks},
                    {QStringLiteral("liked_keys"), keys},
                });
            } else if (call.method == QStringLiteral("offline.list")) {
                QVariantList pins;
                for (const QVariant& t : tracks) {
                    const QVariantMap m = t.toMap();
                    pins.append(QVariantMap{
                        {QStringLiteral("track_key"), m.value(QStringLiteral("track_key")).toString()},
                        {QStringLiteral("recording_mbid"), m.value(QStringLiteral("recording_mbid")).toString()},
                        {QStringLiteral("status"), QStringLiteral("pinned")},
                        {QStringLiteral("pin_kind"), QStringLiteral("deliberate")},
                        {QStringLiteral("storage_provenance"), QStringLiteral("mirror")},
                    });
                }
                bridge.reply(call.requestId, call.method, QVariantMap{{QStringLiteral("pins"), pins}});
            } else if (call.method == QStringLiteral("library.playlists.list")) {
                bridge.reply(call.requestId, call.method,
                             QVariantMap{{QStringLiteral("playlists"), playlists}});
            } else if (call.method == QStringLiteral("library.playlists.tracks")) {
                QVariantMap playlist;
                if (!playlists.isEmpty()) playlist = playlists.first().toMap();
                bridge.reply(call.requestId, call.method, QVariantMap{
                    {QStringLiteral("playlist"), playlist},
                    {QStringLiteral("tracks"), playlistTracks},
                });
            } else if (call.method == QStringLiteral("library.folders.list")) {
                bridge.reply(call.requestId, call.method,
                             QVariantMap{{QStringLiteral("folders"), QVariantList{}}});
            } else if (call.method == QStringLiteral("library.savedAlbums.list")) {
                bridge.reply(call.requestId, call.method,
                             QVariantMap{{QStringLiteral("albums"), QVariantList{}}});
            } else if (call.method == QStringLiteral("library.followedArtists.list")) {
                bridge.reply(call.requestId, call.method,
                             QVariantMap{{QStringLiteral("artists"), QVariantList{}}});
            } else if (call.method == QStringLiteral("library.sync.status")) {
                bridge.reply(call.requestId, call.method, QVariantMap{
                    {QStringLiteral("last_sync_at_unix"), 1760000000},
                    {QStringLiteral("self_group_name"), QStringLiteral("Tier 0 Self-Group")},
                });
            } else if (call.method == QStringLiteral("library.mirror.status")) {
                bridge.reply(call.requestId, call.method, QVariantMap{});
            } else if (call.method == QStringLiteral("library.offline.summary")) {
                bridge.reply(call.requestId, call.method, QVariantMap{
                    {QStringLiteral("summary"), QVariantMap{
                        {QStringLiteral("pinned_count"), tracks.size()},
                        {QStringLiteral("total_bytes"), 12582912},
                    }},
                });
            } else if (call.method == QStringLiteral("youtube.playlist.capability")) {
                bridge.reply(call.requestId, call.method, QVariantMap{
                    {QStringLiteral("supported"), false},
                    {QStringLiteral("message"), QStringLiteral("Update PeerPolis Core to import YouTube Music playlists.")},
                });
            }
        }
    }
}

QVariantMap tagPagePayload()
{
    QVariantMap tag;
    tag.insert(QStringLiteral("key"), QStringLiteral("jazzfusion"));
    tag.insert(QStringLiteral("label"), QStringLiteral("Jazz Fusion"));
    tag.insert(QStringLiteral("known"), true);
    tag.insert(QStringLiteral("artist_count"), 0);
    tag.insert(QStringLiteral("album_count"), 0);
    tag.insert(QStringLiteral("track_count"), 0);
    tag.insert(QStringLiteral("total_count"), 0);
    QVariantMap truncated;
    truncated.insert(QStringLiteral("artists"), false);
    truncated.insert(QStringLiteral("albums"), false);
    truncated.insert(QStringLiteral("tracks"), false);
    QVariantMap page;
    page.insert(QStringLiteral("tag"), tag);
    page.insert(QStringLiteral("artists"), QVariantList{});
    page.insert(QStringLiteral("albums"), QVariantList{});
    page.insert(QStringLiteral("tracks"), QVariantList{});
    page.insert(QStringLiteral("truncated"), truncated);
    page.insert(QStringLiteral("indexing"), false);
    page.insert(QStringLiteral("limit"), 50);
    page.insert(QStringLiteral("offset"), 0);
    return page;
}

QVariantMap artistPayload()
{
    QVariantMap data;
    data.insert(QStringLiteral("mbid"), QStringLiteral("art-1"));
    data.insert(QStringLiteral("name"),
                QStringLiteral("Daft Punk and the Magnificent Long Ensemble Orchestra"));
    data.insert(QStringLiteral("genres"), QVariantList{QStringLiteral("Electronic"), QStringLiteral("French House")});
    data.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    data.insert(QStringLiteral("albums"), QVariantList{});
    data.insert(QStringLiteral("singles_and_eps"), QVariantList{});
    data.insert(QStringLiteral("compilations"), QVariantList{});
    data.insert(QStringLiteral("live_albums"), QVariantList{});
    data.insert(QStringLiteral("popular_tracks"), QVariantList{});
    data.insert(QStringLiteral("similar_artists"), QVariantList{});
    data.insert(QStringLiteral("is_followed"), false);
    return data;
}

void configurePlayingFlac(StubAudioController& ctrl)
{
    QVariantMap track;
    track.insert(QStringLiteral("track_key"), QStringLiteral("rec-flac"));
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-flac"));
    track.insert(QStringLiteral("title"),
                 QStringLiteral("One More Time (The Extraordinarily Long Live Extended Remix Deluxe Edition)"));
    track.insert(QStringLiteral("artist_name"),
                 QStringLiteral("Daft Punk and the Magnificent Long Ensemble Orchestra"));
    track.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-1"));
    track.insert(QStringLiteral("album_mbid"), QStringLiteral("alb-1"));
    track.insert(QStringLiteral("album_title"),
                 QStringLiteral("Discovery (25th Anniversary Remastered Deluxe Edition)"));
    track.insert(QStringLiteral("duration_ms"), 360000);
    ctrl.currentTrack = track;
    ctrl.hasCurrentTrack = true;
    ctrl.playing = true;
    ctrl.currentStreamUrl = QUrl(QStringLiteral("file:///music/Discovery/01.flac"));
    ctrl.streamTier = 1;
    ctrl.streamIsLocal = true;
    ctrl.streamSeedingActive = true;
    ctrl.streamUploadedBytes = 12582912ULL;
    ctrl.streamCodec = QStringLiteral("flac");
    ctrl.streamBitDepth = 16;
    ctrl.streamSampleRateHz = 44100;
    ctrl.streamProviderKind = QStringLiteral("torznab");
    ctrl.streamProviderName = QStringLiteral("RuTracker");
    ctrl.streamDelivery = QStringLiteral("swarm");
    ctrl.streamSourceLabel = QStringLiteral("RuTracker");
    ctrl.streamVisibility = QStringLiteral("HYBRID_RECIPROCAL");
    ctrl.streamSeeders = 12;
    ctrl.durationMs = 360000;
    ctrl.positionMs = 30000;
    ctrl.canGoNext = true;
    ctrl.canGoPrevious = true;
}

class Host {
public:
    Host(int width = 1280, int height = 760)
    {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

void clickButton(QObject* button)
{
    QVERIFY(button != nullptr);
    QVERIFY(QMetaObject::invokeMethod(button, "click"));
}

QQuickItem* menuItemByName(QObject* menu, const QString& name)
{
    if (menu == nullptr) return nullptr;
    QQuickItem* item = menu->findChild<QQuickItem*>(name);
    if (item != nullptr) return item;
    QQuickItem* content = qvariant_cast<QQuickItem*>(menu->property("contentItem"));
    return findByName(content, name);
}

} // namespace

class TestM95Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void libraryLikedSongsNeverClippedBehindRightDrawer();
    void viewsDoNotOverflowHorizontallyWhenNarrow();
    void playerBarNeverOverflowsAcrossDesktopWidths();
    void playerBarOverflowMenuWorksAtMediumWidth();
    void shellAutoCollapsesLeftSidebarWhenCenterSqueezed();
};

void TestM95Ui::libraryLikedSongsNeverClippedBehindRightDrawer()
{
    const QList<QSize> sizes = {QSize(1024, 768), QSize(1280, 720)};
    for (const QSize& size : sizes) {
        m16::Harness harness;
        StubCoreBridge bridge;
        StubAudioController ctrl;
        harness.expose(&bridge, &ctrl);

        auto component = harness.comp(QStringLiteral("Main"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QObject> rootObj(component->create(harness.engine.rootContext()));
        QVERIFY(rootObj != nullptr);
        auto* window = qobject_cast<QQuickWindow*>(rootObj.get());
        QVERIFY(window != nullptr);
        window->resize(size);
        window->show();
        QVERIFY(QTest::qWaitForWindowExposed(window));
        QTest::qWait(60);

        QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
                                          Q_ARG(QVariant, QStringLiteral("Library")),
                                          Q_ARG(QVariant, QVariantMap{})));
        QTest::qWait(40);

        QQuickItem* libraryView = window->findChild<QQuickItem*>(QStringLiteral("libraryView"));
        QVERIFY(libraryView != nullptr);
        libraryView->setProperty("activeTab", QStringLiteral("liked"));
        QTest::qWait(20);

        QVariantList tracks;
        for (int i = 1; i <= 3; ++i) tracks.append(makeLongLikedTrack(i));
        QVariantList playlists{QVariantMap{
            {QStringLiteral("id"), QStringLiteral("pl-1")},
            {QStringLiteral("name"), QStringLiteral("Road Trip")},
            {QStringLiteral("description"), QStringLiteral("A long playlist description for narrow layouts")},
            {QStringLiteral("track_count"), tracks.size()},
            {QStringLiteral("kind"), QStringLiteral("static")},
        }};
        QSet<QString> seen;
        serviceLibraryCalls(bridge, seen, tracks, playlists, tracks);
        QTest::qWait(80);
        serviceLibraryCalls(bridge, seen, tracks, playlists, tracks);
        QTest::qWait(60);

        QQuickItem* contentItem = qvariant_cast<QQuickItem*>(libraryView->property("contentItem"));
        QVERIFY(contentItem != nullptr);
        const qreal contentWidth = contentItem->property("contentWidth").toReal();
        QVERIFY2(contentWidth <= libraryView->width() + 1.0,
                 qPrintable(QStringLiteral("liked songs contentWidth %1 exceeds view width %2 at %3x%4")
                                .arg(contentWidth).arg(libraryView->width()).arg(size.width()).arg(size.height())));

        QList<QQuickItem*> rows;
        collectByName(libraryView, QStringLiteral("libraryLikedTrackRow"), rows);
        QVERIFY2(!rows.isEmpty(), "liked song rows were not populated");

        QQuickItem* rightDrawer = window->findChild<QQuickItem*>(QStringLiteral("rightDrawer"));
        QQuickItem* contentFocusScope = window->findChild<QQuickItem*>(QStringLiteral("contentFocusScope"));
        QVERIFY(rightDrawer != nullptr);
        QVERIFY(contentFocusScope != nullptr);
        QQuickItem* centerPane = contentFocusScope->parentItem() ? contentFocusScope->parentItem()->parentItem() : nullptr;
        QVERIFY(centerPane != nullptr);

        const qreal centerRight = centerPane->mapToScene(QPointF(centerPane->width(), 0)).x();
        const qreal drawerLeft = rightDrawer->mapToScene(QPointF(0, 0)).x();

        for (QQuickItem* row : rows) {
            if (!row->isVisible()) continue;
            const qreal rowRight = row->mapToScene(QPointF(row->width(), 0)).x();
            QVERIFY2(rowRight <= centerRight + 1.0,
                     qPrintable(QStringLiteral("liked row right edge %1 clipped past center %2")
                                    .arg(rowRight).arg(centerRight)));
        }

        QQuickItem* firstRow = rows.first();
        QQuickItem* like = findByName(firstRow, QStringLiteral("trackLikeButton"));
        QQuickItem* duration = findByName(firstRow, QStringLiteral("trackDurationLabel"));
        QQuickItem* more = findByName(firstRow, QStringLiteral("trackMoreButton"));
        QVERIFY(like != nullptr);
        QVERIFY(duration != nullptr);
        QVERIFY(more != nullptr);
        for (QQuickItem* control : {like, duration, more}) {
            QVERIFY(control->isVisible());
            const qreal rightEdge = control->mapToScene(QPointF(control->width(), 0)).x();
            QVERIFY2(rightEdge <= centerRight + 1.0,
                     qPrintable(QStringLiteral("%1 right edge %2 exceeds center %3")
                                    .arg(control->objectName()).arg(rightEdge).arg(centerRight)));
            QVERIFY2(rightEdge < drawerLeft,
                     qPrintable(QStringLiteral("%1 right edge %2 clips behind rightDrawer at %3")
                                    .arg(control->objectName()).arg(rightEdge).arg(drawerLeft)));
        }
        m16::verifyNoWarnings(harness.warnings);
    }
}

void TestM95Ui::viewsDoNotOverflowHorizontallyWhenNarrow()
{
    for (int width : {500, 680}) {
        QQuickWindow window;
        window.resize(width, 720);
        window.show();
        QVERIFY(QTest::qWaitForWindowExposed(&window));

        auto verifyBounds = [&](QQuickItem* view, const QString& label) {
            QVERIFY(view != nullptr);
            QList<QQuickItem*> items;
            collectItems(view, items);
            for (QQuickItem* item : items) {
                if (item->metaObject()->indexOfProperty("availableWidth") >= 0
                    && item->metaObject()->indexOfProperty("contentWidth") >= 0) {
                    const qreal available = item->property("availableWidth").toReal();
                    const qreal content = item->property("contentWidth").toReal();
                    QVERIFY2(content <= available + 1.0,
                             qPrintable(QStringLiteral("%1 scroll contentWidth %2 exceeds availableWidth %3 at width %4")
                                            .arg(label).arg(content).arg(available).arg(width)));
                }
            }
            for (QQuickItem* item : items) {
                if (!item->isVisible() || !isInteractiveItem(item)) continue;
                const qreal left = leftIn(item, view);
                const qreal right = rightIn(item, view);
                QVERIFY2(left >= -1.0 && right <= view->width() + 1.0,
                         qPrintable(QStringLiteral("%1 %2 %3 out of bounds [%4, %5] at width %6")
                                        .arg(label, item->metaObject()->className(),
                                             item->objectName())
                                        .arg(left).arg(right).arg(width)));
            }
        };

        auto checkView = [&](const QString& typeName,
                             const std::function<void(QQuickItem*, StubCoreBridge&)>& prepare) {
            m16::Harness harness;
            StubCoreBridge bridge;
            StubAudioController ctrl;
            harness.expose(&bridge, &ctrl);
            auto component = harness.comp(typeName);
            QVERIFY2(component->status() == QQmlComponent::Ready,
                     qPrintable(typeName + QStringLiteral(": ") + component->errorString()));
            std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
            QVERIFY(view != nullptr);
            view->setParentItem(window.contentItem());
            view->setSize(QSizeF(width, 720));
            QTest::qWait(40);
            if (prepare) prepare(view.get(), bridge);
            QTest::qWait(60);
            verifyBounds(view.get(), typeName + QStringLiteral(" @%1").arg(width));
            m16::verifyNoWarnings(harness.warnings);
        };

        const QVariantList tracks{makeLongLikedTrack(1), makeLongLikedTrack(2)};
        const QVariantList playlists{QVariantMap{
            {QStringLiteral("id"), QStringLiteral("pl-1")},
            {QStringLiteral("name"), QStringLiteral("Road Trip")},
            {QStringLiteral("description"), QStringLiteral("A long playlist description for narrow layouts")},
            {QStringLiteral("track_count"), tracks.size()},
            {QStringLiteral("kind"), QStringLiteral("static")},
        }};

        checkView(QStringLiteral("LibraryView"), [&](QQuickItem* view, StubCoreBridge& bridge) {
            QSet<QString> seen;
            serviceLibraryCalls(bridge, seen, tracks, playlists, tracks);
            QTest::qWait(40);
            serviceLibraryCalls(bridge, seen, tracks, playlists, tracks);
            QTest::qWait(40);
            verifyBounds(view, QStringLiteral("LibraryView(all) @%1").arg(width));
            view->setProperty("activeTab", QStringLiteral("liked"));
            QTest::qWait(40);
        });

        checkView(QStringLiteral("TransfersView"), nullptr);

        checkView(QStringLiteral("AlbumView"), [&](QQuickItem* view, StubCoreBridge& bridge) {
            QVariantMap hint;
            hint.insert(QStringLiteral("title"),
                        QStringLiteral("Discovery (25th Anniversary Remastered Deluxe Edition)"));
            QVERIFY(QMetaObject::invokeMethod(view, "loadAlbum",
                                              Q_ARG(QVariant, QStringLiteral("alb-1")),
                                              Q_ARG(QVariant, QVariant::fromValue(hint))));
            QTest::qWait(20);
            const QString req = bridge.lastRequestIdFor(QStringLiteral("catalog.album"));
            QVERIFY(!req.isEmpty());
            bridge.reply(req, QStringLiteral("catalog.album"),
                         m16::makeAlbumPayload(QStringLiteral("alb-1"),
                                               QStringLiteral("Discovery (25th Anniversary Remastered Deluxe Edition)"),
                                               3));
            QTest::qWait(40);
        });

        checkView(QStringLiteral("ArtistView"), [&](QQuickItem* view, StubCoreBridge& bridge) {
            QVariantMap hint;
            hint.insert(QStringLiteral("title"),
                        QStringLiteral("Daft Punk and the Magnificent Long Ensemble Orchestra"));
            QVERIFY(QMetaObject::invokeMethod(view, "loadArtist",
                                              Q_ARG(QVariant, QStringLiteral("art-1")),
                                              Q_ARG(QVariant, QVariant::fromValue(hint))));
            QTest::qWait(20);
            const QString statusReq = bridge.lastRequestIdFor(QStringLiteral("library.followedArtists.status"));
            if (!statusReq.isEmpty()) {
                bridge.reply(statusReq, QStringLiteral("library.followedArtists.status"), QVariantMap{
                    {QStringLiteral("followed"), false},
                    {QStringLiteral("artist_key"), QStringLiteral("art-1")},
                    {QStringLiteral("name"), QStringLiteral("Daft Punk and the Magnificent Long Ensemble Orchestra")},
                });
            }
            const QString req = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
            QVERIFY(!req.isEmpty());
            bridge.reply(req, QStringLiteral("catalog.artist"), artistPayload());
            QTest::qWait(40);
        });

        checkView(QStringLiteral("TagView"), [&](QQuickItem* view, StubCoreBridge& bridge) {
            QVERIFY(QMetaObject::invokeMethod(view, "loadTag",
                                              Q_ARG(QVariant, QStringLiteral("jazzfusion"))));
            QTest::qWait(20);
            const QString req = bridge.lastRequestIdFor(QStringLiteral("library.hashtags.page"));
            QVERIFY(!req.isEmpty());
            bridge.reply(req, QStringLiteral("library.hashtags.page"), tagPagePayload());
            QTest::qWait(40);
        });

        checkView(QStringLiteral("TopBar"), [&](QQuickItem* view, StubCoreBridge&) {
            view->setProperty("daemonConnected", true);
            view->setProperty("coreConnected", true);
            view->setProperty("daemonState", QStringLiteral("connected"));
            view->setProperty("rightDrawerOpen", true);
            QTest::qWait(20);
        });
    }
}

void TestM95Ui::playerBarNeverOverflowsAcrossDesktopWidths()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    configurePlayingFlac(ctrl);

    Host host(1400, 300);
    QVERIFY(host.ready());

    const QList<int> widths = {760, 960, 1024, 1280, 1366};
    for (int width : widths) {
        auto component = harness.comp(QStringLiteral("PlayerBar"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> bar(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(bar != nullptr);
        bar->setParentItem(host.window.contentItem());
        bar->setSize(QSizeF(width, 84));
        bar->setY(0);
        QTest::qWait(40);

        const QStringList anchors = {
            QStringLiteral("centerControls"),
            QStringLiteral("playerPlayPauseButton"),
            QStringLiteral("seekSlider"),
            QStringLiteral("playerQueueButton"),
            QStringLiteral("playerMuteButton"),
            QStringLiteral("playerSourceChip"),
        };
        for (const QString& name : anchors) {
            QQuickItem* item = findByName(bar.get(), name);
            QVERIFY2(item != nullptr, qPrintable(QStringLiteral("%1 missing at %2").arg(name).arg(width)));
            QVERIFY2(item->isVisible(), qPrintable(QStringLiteral("%1 hidden at %2").arg(name).arg(width)));
            QVERIFY2(item->width() > 0, qPrintable(QStringLiteral("%1 has zero width at %2").arg(name).arg(width)));
            const qreal left = leftIn(item, bar.get());
            const qreal right = rightIn(item, bar.get());
            QVERIFY2(left >= -0.5 && right <= bar->width() + 1.0,
                     qPrintable(QStringLiteral("%1 bounds [%2, %3] overflow %4 at width %5")
                                    .arg(name).arg(left).arg(right).arg(bar->width()).arg(width)));
        }

        QList<QQuickItem*> items;
        collectItems(bar.get(), items);
        for (QQuickItem* item : items) {
            if (item == bar.get() || !item->isVisible() || !isButtonOrChip(item)) continue;
            const qreal left = leftIn(item, bar.get());
            const qreal right = rightIn(item, bar.get());
            QVERIFY2(left >= -1.0 && right <= bar->width() + 1.0,
                     qPrintable(QStringLiteral("%1 (%2) bounds [%3, %4] overflow %5 at width %6")
                                    .arg(item->objectName(), item->metaObject()->className())
                                    .arg(left).arg(right).arg(bar->width()).arg(width)));
        }

        QQuickItem* center = findByName(bar.get(), QStringLiteral("centerControls"));
        QQuickItem* artwork = findByName(bar.get(), QStringLiteral("playerBarArtworkWide"));
        QQuickItem* queue = findByName(bar.get(), QStringLiteral("playerQueueButton"));
        QVERIFY(center != nullptr);
        QVERIFY(artwork != nullptr);
        QVERIFY(queue != nullptr);
        QQuickItem* mainRow = center->parentItem();
        QVERIFY(mainRow != nullptr);
        QQuickItem* leftZone = nullptr;
        QQuickItem* rightZone = nullptr;
        for (QQuickItem* sibling : mainRow->childItems()) {
            if (containsDescendant(sibling, artwork)) leftZone = sibling;
            if (containsDescendant(sibling, queue)) rightZone = sibling;
        }
        QVERIFY2(leftZone != nullptr, qPrintable(QStringLiteral("left zone missing at %1").arg(width)));
        QVERIFY2(rightZone != nullptr, qPrintable(QStringLiteral("right zone missing at %1").arg(width)));
        const qreal leftRight = rightIn(leftZone, bar.get());
        const qreal centerLeft = leftIn(center, bar.get());
        const qreal centerRight = rightIn(center, bar.get());
        const qreal rightLeft = leftIn(rightZone, bar.get());
        QVERIFY2(leftRight <= centerLeft + 1.0,
                 qPrintable(QStringLiteral("left zone overlaps center at %1: %2 > %3")
                                .arg(width).arg(leftRight).arg(centerLeft)));
        QVERIFY2(centerRight <= rightLeft + 1.0,
                 qPrintable(QStringLiteral("center overlaps right zone at %1: %2 > %3")
                                .arg(width).arg(centerRight).arg(rightLeft)));

        if (width == 1280) {
            const QStringList visibleWide = {
                QStringLiteral("playerSpeedButton"),
                QStringLiteral("playerSleepTimerButton"),
                QStringLiteral("playerEqButton"),
                QStringLiteral("playerOfflinePill"),
                QStringLiteral("playerSourceChip"),
                QStringLiteral("playerSeedingStatus"),
                QStringLiteral("volumeSlider"),
            };
            for (const QString& name : visibleWide) {
                QQuickItem* item = findByName(bar.get(), name);
                QVERIFY2(item != nullptr, qPrintable(QStringLiteral("%1 missing at 1280").arg(name)));
                QVERIFY2(item->isVisible(), qPrintable(QStringLiteral("%1 hidden at 1280").arg(name)));
                QVERIFY2(item->width() > 0, qPrintable(QStringLiteral("%1 zero width at 1280").arg(name)));
                const qreal left = leftIn(item, bar.get());
                const qreal right = rightIn(item, bar.get());
                QVERIFY2(left >= -1.0 && right <= bar->width() + 1.0,
                         qPrintable(QStringLiteral("%1 clipped at 1280: [%2, %3] vs %4")
                                        .arg(name).arg(left).arg(right).arg(bar->width())));
            }
        }
    }
    m16::verifyNoWarnings(harness.warnings);
}

void TestM95Ui::playerBarOverflowMenuWorksAtMediumWidth()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    ctrl.hasCurrentTrack = true;
    ctrl.currentTrack = m16::makeTrack(1);

    Host host(960, 400);
    QVERIFY(host.ready());

    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> bar(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(bar != nullptr);
    bar->setParentItem(host.window.contentItem());
    bar->setSize(QSizeF(960, 84));
    bar->setY(316);
    QTest::qWait(40);

    QQuickItem* moreButton = findByName(bar.get(), QStringLiteral("playerMoreControlsButton"));
    QVERIFY2(moreButton != nullptr, "playerMoreControlsButton missing");
    QVERIFY2(moreButton->isVisible(), "playerMoreControlsButton hidden at 960 px");
    QQuickItem* eqButton = findByName(bar.get(), QStringLiteral("playerEqButton"));
    QVERIFY2(eqButton != nullptr, "playerEqButton missing");
    QVERIFY2(!eqButton->isVisible(), "playerEqButton should fold into overflow at 960 px");

    QObject* menu = bar->findChild<QObject*>(QStringLiteral("playerMoreControlsMenu"));
    QVERIFY2(menu != nullptr, "playerMoreControlsMenu missing");

    clickButton(moreButton);
    QTRY_VERIFY(menu->property("opened").toBool());
    QTest::qWait(30);

    QQuickItem* menuParent = qvariant_cast<QQuickItem*>(menu->property("parent"));
    QVERIFY(menuParent != nullptr);
    const qreal menuY = menu->property("y").toReal();
    const qreal menuH = menu->property("height").toReal();
    QVERIFY2(menuH > 0, "more controls menu has zero height");
    const QPointF buttonOrigin = moreButton->mapToItem(menuParent, QPointF(0, 0));
    const qreal buttonTop = buttonOrigin.y();
    QVERIFY2(menuY + menuH <= buttonTop + 2.0,
             qPrintable(QStringLiteral("menu bottom %1 is below button top %2")
                            .arg(menuY + menuH).arg(buttonTop)));

    QQuickItem* eqItem = menuItemByName(menu, QStringLiteral("playerMoreEqItem"));
    QVERIFY2(eqItem != nullptr, "playerMoreEqItem missing");
    QSignalSpy equalizerSpy(bar.get(), SIGNAL(openEqualizer()));
    QVERIFY(equalizerSpy.isValid());
    clickButton(eqItem);
    QTRY_COMPARE(equalizerSpy.count(), 1);

    // Reopen the overflow menu, then cross the wide breakpoint: the popup must
    // close instead of staying orphaned while moreButton hides.
    clickButton(moreButton);
    QTRY_VERIFY(menu->property("opened").toBool());
    host.window.resize(1280, 400);
    bar->setSize(QSizeF(1280, 84));
    QTRY_VERIFY(!moreButton->isVisible());
    QTRY_VERIFY(eqButton->isVisible());
    QTRY_VERIFY(!menu->property("opened").toBool());

    m16::verifyNoWarnings(harness.warnings);
}

void TestM95Ui::shellAutoCollapsesLeftSidebarWhenCenterSqueezed()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);

    auto component = harness.comp(QStringLiteral("Main"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> rootObj(component->create(harness.engine.rootContext()));
    QVERIFY(rootObj != nullptr);
    auto* window = qobject_cast<QQuickWindow*>(rootObj.get());
    QVERIFY(window != nullptr);
    window->resize(1024, 768);
    window->show();
    QVERIFY(QTest::qWaitForWindowExposed(window));
    QTest::qWait(60);
    window->setProperty("rightDrawerOpen", true);
    QTest::qWait(100);

    QQuickItem* collapseButton = window->findChild<QQuickItem*>(QStringLiteral("sidebarCollapseButton"));
    QVERIFY(collapseButton != nullptr);
    QQuickItem* sidebar = ancestorWithProperty(collapseButton, "collapsed");
    QVERIFY(sidebar != nullptr);
    QQuickItem* rightDrawer = window->findChild<QQuickItem*>(QStringLiteral("rightDrawer"));
    QVERIFY(rightDrawer != nullptr);
    QQuickItem* contentFocusScope = window->findChild<QQuickItem*>(QStringLiteral("contentFocusScope"));
    QVERIFY(contentFocusScope != nullptr);
    QQuickItem* centerPane = contentFocusScope->parentItem() ? contentFocusScope->parentItem()->parentItem() : nullptr;
    QVERIFY(centerPane != nullptr);

    QCOMPARE(qRound(sidebar->width()), 72);
    QCOMPARE(qRound(rightDrawer->width()), 256);
    QVERIFY2(centerPane->width() >= 580.0 - 1.0,
             qPrintable(QStringLiteral("center pane width %1 is below 580 at 1024x768")
                            .arg(centerPane->width())));

    const qreal sidebarRight = sidebar->mapToScene(QPointF(sidebar->width(), 0)).x();
    const qreal centerLeft = centerPane->mapToScene(QPointF(0, 0)).x();
    const qreal centerRight = centerPane->mapToScene(QPointF(centerPane->width(), 0)).x();
    const qreal drawerLeft = rightDrawer->mapToScene(QPointF(0, 0)).x();
    QVERIFY2(sidebarRight <= centerLeft + 1.0, "sidebar overlaps center pane");
    QVERIFY2(centerRight <= drawerLeft + 1.0, "center pane overlaps right drawer");

    window->resize(1440, 900);
    QTest::qWait(120);
    QCOMPARE(qRound(sidebar->width()), 232);
    QCOMPARE(qRound(rightDrawer->width()), 300);

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM95Ui)
#include "test_m95_ui.moc"
