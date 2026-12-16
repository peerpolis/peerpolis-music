// UI Milestone 96 offscreen tests: JsonListModel in-place patchItemById,
// progressive ArtistView streaming (discography covers + similar artist
// portraits) and AlbumsView header/cover/availability streaming.
#include "json_list_model.h"
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QAbstractItemModel>
#include <QImage>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QMetaObject>
#include <QQuickItem>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QUrl>
#include <QtTest/QtTest>

#include <memory>

namespace {

void collectItems(QQuickItem* item, const QString& name, QList<QQuickItem*>& out)
{
    if (item == nullptr) return;
    if (item->objectName() == name) out.append(item);
    for (QQuickItem* child : item->childItems()) {
        collectItems(child, name, out);
    }
}

QList<QQuickItem*> findItems(QQuickItem* root, const QString& name)
{
    QList<QQuickItem*> out;
    collectItems(root, name, out);
    return out;
}

QString writeTinyPng(const QTemporaryDir& dir, const QString& name)
{
    const QString path = dir.filePath(name);
    QImage img(8, 8, QImage::Format_RGBA8888);
    img.fill(QColor(30, 160, 230));
    img.save(path, "PNG");
    return path;
}

QQuickItem* findByName(QQuickItem* root, const QString& name)
{
    const QList<QQuickItem*> items = findItems(root, name);
    return items.isEmpty() ? nullptr : items.first();
}

class Host {
public:
    explicit Host(int width = 1180, int height = 760)
    {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

std::unique_ptr<QQuickItem> createView(m16::Harness& harness, Host& host, const QString& typeName)
{
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    if (view) {
        view->setParentItem(host.window.contentItem());
        view->setSize(QSizeF(1100, 740));
    }
    return view;
}

} // namespace

class TestM96Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void patchItemByIdUpdatesInPlaceWithoutModelReset();
    void artistViewStreamsDiscographyCoversAndSimilarPortraits();
    void albumViewStreamsHeaderCoverAndAvailabilityInPlace();
};

void TestM96Ui::patchItemByIdUpdatesInPlaceWithoutModelReset()
{
    JsonListModel model;
    QVariantList items;
    items.append(QVariantMap{
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-1")},
        {QStringLiteral("title"), QStringLiteral("Album One")},
        {QStringLiteral("artist_name"), QStringLiteral("Artist")},
    });
    items.append(QVariantMap{
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-2")},
        {QStringLiteral("title"), QStringLiteral("Album Two")},
        {QStringLiteral("artist_name"), QStringLiteral("Artist")},
        {QStringLiteral("accent_hex"), QStringLiteral("#111111")},
    });
    items.append(QVariantMap{
        {QStringLiteral("recording_mbid"), QStringLiteral("rec-1")},
        {QStringLiteral("track_key"), QStringLiteral("rec-1")},
        {QStringLiteral("title"), QStringLiteral("Track One")},
        {QStringLiteral("availability_tier"), QStringLiteral("unknown")},
    });
    items.append(QVariantMap{
        {QStringLiteral("recording_mbid"), QStringLiteral("rec-2")},
        {QStringLiteral("track_key"), QStringLiteral("key-2")},
        {QStringLiteral("title"), QStringLiteral("Track Two")},
        {QStringLiteral("availability_tier"), QStringLiteral("unknown")},
    });
    model.setItems(items);

    QSignalSpy resetSpy(&model, &QAbstractItemModel::modelReset);
    QSignalSpy dataSpy(&model, &QAbstractItemModel::dataChanged);
    QSignalSpy countSpy(&model, &JsonListModel::countChanged);

    QVERIFY(model.patchItemById(QStringLiteral("rg-2"), QVariantMap{
        {QStringLiteral("cover_thumb_path"), QStringLiteral("/tmp/cover2.png")},
        {QStringLiteral("accent_hex"), QStringLiteral("#123456")},
    }));
    QCOMPARE(resetSpy.count(), 0);
    QCOMPARE(dataSpy.count(), 1);
    QCOMPARE(countSpy.count(), 0);
    QCOMPARE(model.count(), 4);
    QCOMPARE(model.data(model.index(1, 0), JsonListModel::CoverUrlRole).toUrl(),
             QUrl::fromLocalFile(QStringLiteral("/tmp/cover2.png")));
    QCOMPARE(model.data(model.index(1, 0), JsonListModel::AccentHexRole).toString(), QStringLiteral("#123456"));
    QCOMPARE(model.get(1).value(QStringLiteral("cover_thumb_path")).toString(), QStringLiteral("/tmp/cover2.png"));
    QCOMPARE(model.get(0).value(QStringLiteral("cover_thumb_path")).toString(), QString());

    QVERIFY(model.patchItemById(QStringLiteral("rec-1"), QVariantMap{
        {QStringLiteral("availability_tier"), QStringLiteral("local")},
    }));
    QVERIFY(model.patchItemById(QStringLiteral("key-2"), QVariantMap{
        {QStringLiteral("availability_tier"), QStringLiteral("external")},
    }));
    QCOMPARE(resetSpy.count(), 0);
    QCOMPARE(dataSpy.count(), 3);
    QCOMPARE(model.data(model.index(2, 0), JsonListModel::AvailabilityTierRole).toString(), QStringLiteral("local"));
    QCOMPARE(model.data(model.index(3, 0), JsonListModel::AvailabilityTierRole).toString(), QStringLiteral("external"));

    QVERIFY(!model.patchItemById(QStringLiteral(""), QVariantMap{{QStringLiteral("title"), QStringLiteral("x")}}));
    QVERIFY(!model.patchItemById(QStringLiteral("rg-1"), QVariantMap()));
    QVERIFY(!model.patchItemById(QStringLiteral("missing-id"), QVariantMap{{QStringLiteral("title"), QStringLiteral("x")}}));
    QCOMPARE(resetSpy.count(), 0);
    QCOMPARE(dataSpy.count(), 3);
}

void TestM96Ui::artistViewStreamsDiscographyCoversAndSimilarPortraits()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    QTemporaryDir imageDir;
    QVERIFY(imageDir.isValid());
    const QString hintAvatar = writeTinyPng(imageDir, QStringLiteral("hint-avatar.png"));
    const QString rg1Cover = writeTinyPng(imageDir, QStringLiteral("rg1.png"));
    const QString wrongCover = writeTinyPng(imageDir, QStringLiteral("wrong.png"));
    const QString portrait = writeTinyPng(imageDir, QStringLiteral("portrait.png"));
    const QString artistAvatar = writeTinyPng(imageDir, QStringLiteral("artist-avatar.png"));
    const QString artistBanner = writeTinyPng(imageDir, QStringLiteral("artist-banner.png"));
    std::unique_ptr<QQuickItem> view = createView(harness, host, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);

    QVariantMap hint;
    hint.insert(QStringLiteral("title"), QStringLiteral("Artist M96"));
    hint.insert(QStringLiteral("cover_thumb_path"), hintAvatar);
    hint.insert(QStringLiteral("accent_hex"), QStringLiteral("#224466"));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "loadArtist",
                                      Q_ARG(QVariant, QVariant(QStringLiteral("art-m96"))),
                                      Q_ARG(QVariant, QVariant::fromValue(hint))));
    QTest::qWait(20);
    const StubCoreBridge::Call* artistCall = bridge.lastCallFor(QStringLiteral("catalog.artist"));
    QVERIFY2(artistCall != nullptr, "catalog.artist was not requested");
    QVERIFY(artistCall->params.value(QStringLiteral("progressive")).toBool());
    const QString token = artistCall->params.value(QStringLiteral("view_token")).toString();
    QVERIFY(!token.isEmpty());

    QVariantMap album;
    album.insert(QStringLiteral("release_group_mbid"), QStringLiteral("rg-1"));
    album.insert(QStringLiteral("title"), QStringLiteral("Discovery"));
    album.insert(QStringLiteral("release_type"), QStringLiteral("Album"));
    album.insert(QStringLiteral("release_date"), QStringLiteral("2001-03-12"));
    album.insert(QStringLiteral("accent_hex"), QStringLiteral("#1DB954"));
    QVariantMap single;
    single.insert(QStringLiteral("release_group_mbid"), QStringLiteral("rg-s1"));
    single.insert(QStringLiteral("title"), QStringLiteral("One More Time"));
    single.insert(QStringLiteral("release_type"), QStringLiteral("Single"));
    single.insert(QStringLiteral("release_date"), QStringLiteral("2000-11-13"));
    single.insert(QStringLiteral("accent_hex"), QStringLiteral("#1DB954"));

    QVariantMap stage1;
    stage1.insert(QStringLiteral("mbid"), QStringLiteral("art-m96"));
    stage1.insert(QStringLiteral("name"), QStringLiteral("Artist M96"));
    stage1.insert(QStringLiteral("accent_hex"), QStringLiteral("#224466"));
    stage1.insert(QStringLiteral("albums"), QVariantList{album});
    stage1.insert(QStringLiteral("singles_and_eps"), QVariantList{single});
    stage1.insert(QStringLiteral("popular_tracks"), QVariantList{});
    stage1.insert(QStringLiteral("enriching"), true);
    stage1.insert(QStringLiteral("view_token"), token);
    bridge.reply(artistCall->requestId, QStringLiteral("catalog.artist"), stage1);
    QTest::qWait(40);

    QVERIFY(view->property("loaded").toBool());
    QVERIFY(view->property("enriching").toBool());
    QVERIFY(view->property("popularLoading").toBool());
    QVERIFY(!view->property("popularEmpty").toBool());
    // Stage 1 must preserve the hint avatar rather than flashing blank.
    QCOMPARE(view->property("avatarLocalPath").toString(), hintAvatar);

    JsonListModel* albumsModel = view->findChild<JsonListModel*>(QStringLiteral("artistAlbumsModel"));
    JsonListModel* relatedModel = view->findChild<JsonListModel*>(QStringLiteral("artistRelatedArtistsModel"));
    JsonListModel* popularModel = view->findChild<JsonListModel*>(QStringLiteral("artistPopularModel"));
    QVERIFY2(albumsModel != nullptr, "artistAlbumsModel missing");
    QVERIFY2(relatedModel != nullptr, "artistRelatedArtistsModel missing");
    QVERIFY2(popularModel != nullptr, "artistPopularModel missing");

    QQuickItem* albumCard = findByName(view.get(), QStringLiteral("artistAlbumCard"));
    QVERIFY2(albumCard != nullptr, "discography card not rendered on Stage 1");

    // A mismatched view_token must be ignored completely.
    bridge.emitCoreEvent(QStringLiteral("catalog.artist.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("art-m96")},
        {QStringLiteral("view_token"), QStringLiteral("wrong-token")},
        {QStringLiteral("section"), QStringLiteral("album_cover")},
        {QStringLiteral("bucket"), QStringLiteral("albums")},
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-1")},
        {QStringLiteral("cover_thumb_path"), wrongCover},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(20);
    QCOMPARE(albumsModel->get(0).value(QStringLiteral("cover_thumb_path")).toString(), QString());

    // Valid album_cover patch updates the existing card in place.
    bridge.emitCoreEvent(QStringLiteral("catalog.artist.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("art-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("album_cover")},
        {QStringLiteral("bucket"), QStringLiteral("albums")},
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-1")},
        {QStringLiteral("cover_thumb_path"), rg1Cover},
        {QStringLiteral("accent_hex"), QStringLiteral("#AA5500")},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(30);
    QQuickItem* albumCardAfter = findByName(view.get(), QStringLiteral("artistAlbumCard"));
    QCOMPARE(albumCardAfter, albumCard);
    QCOMPARE(albumCard->property("coverPath").toString(), rg1Cover);
    QCOMPARE(albumCard->property("accentHex").toString(), QStringLiteral("#AA5500"));
    QCOMPARE(albumCard->property("imageSource").toUrl(), QUrl::fromLocalFile(rg1Cover));

    // similar_artists creates cards, then avatar patch updates circular portrait in place.
    bridge.emitCoreEvent(QStringLiteral("catalog.artist.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("art-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("similar_artists")},
        {QStringLiteral("similar_artists"), QJsonArray{QJsonObject{
            {QStringLiteral("mbid"), QStringLiteral("sim-1")},
            {QStringLiteral("name"), QStringLiteral("Similar One")},
            {QStringLiteral("accent_hex"), QStringLiteral("#1DB954")},
        }}},
        {QStringLiteral("similar_artist_mbids"), QJsonArray{QStringLiteral("sim-1")}},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(40);
    QVERIFY(!view->property("relatedLoading").toBool());
    QQuickItem* relatedCard = findByName(view.get(), QStringLiteral("artistRelatedCard"));
    QVERIFY2(relatedCard != nullptr, "related artist card not rendered");
    QVERIFY(relatedCard->property("circular").toBool());

    bridge.emitCoreEvent(QStringLiteral("catalog.artist.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("art-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("similar_artist_avatar")},
        {QStringLiteral("target_mbid"), QStringLiteral("sim-1")},
        {QStringLiteral("name"), QStringLiteral("Similar One")},
        {QStringLiteral("avatar_local_path"), portrait},
        {QStringLiteral("accent_hex"), QStringLiteral("#00AAFF")},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(30);
    QQuickItem* relatedCardAfter = findByName(view.get(), QStringLiteral("artistRelatedCard"));
    QCOMPARE(relatedCardAfter, relatedCard);
    QCOMPARE(relatedCard->property("coverPath").toString(), portrait);
    QCOMPARE(relatedCard->property("imageSource").toUrl(), QUrl::fromLocalFile(portrait));
    QCOMPARE(relatedCard->property("accentHex").toString(), QStringLiteral("#00AAFF"));

    // popular_tracks clears the inline popular skeleton.
    bridge.emitCoreEvent(QStringLiteral("catalog.artist.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("art-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("popular_tracks")},
        {QStringLiteral("popular_tracks"), QJsonArray{QJsonObject{
            {QStringLiteral("recording_mbid"), QStringLiteral("rec-1")},
            {QStringLiteral("title"), QStringLiteral("Popular rec-1")},
            {QStringLiteral("artist_name"), QStringLiteral("Artist M96")},
            {QStringLiteral("availability_tier"), QStringLiteral("unknown")},
        }}},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(30);
    QVERIFY(!view->property("popularLoading").toBool());
    QCOMPARE(popularModel->count(), 1);
    QCOMPARE(view->property("popularTracksAll").toList().size(), 1);

    // enrichment fills bio/avatar/banner/accent; done clears enriching.
    bridge.emitCoreEvent(QStringLiteral("catalog.artist.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("art-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("enrichment")},
        {QStringLiteral("bio"), QStringLiteral("Bio M96")},
        {QStringLiteral("avatar_local_path"), artistAvatar},
        {QStringLiteral("banner_local_path"), artistBanner},
        {QStringLiteral("accent_hex"), QStringLiteral("#445566")},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(20);
    QCOMPARE(view->property("bio").toString(), QStringLiteral("Bio M96"));
    QCOMPARE(view->property("avatarLocalPath").toString(), artistAvatar);
    QCOMPARE(view->property("accentHex").toString(), QStringLiteral("#445566"));
    QCOMPARE(view->property("bannerUrl").toUrl(), QUrl::fromLocalFile(artistBanner));

    bridge.emitCoreEvent(QStringLiteral("catalog.artist.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("art-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("done")},
        {QStringLiteral("enriching"), false},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(20);
    QVERIFY(!view->property("enriching").toBool());
    QVERIFY(!view->property("popularLoading").toBool());
    QVERIFY(!view->property("relatedLoading").toBool());

    QVERIFY(QMetaObject::invokeMethod(view.get(), "leaveView"));
    QTest::qWait(20);
    const StubCoreBridge::Call* cancelCall = bridge.lastCallFor(QStringLiteral("catalog.cancel"));
    QVERIFY2(cancelCall != nullptr, "catalog.cancel not sent on leaveView");
    QCOMPARE(cancelCall->params.value(QStringLiteral("kind")).toString(), QStringLiteral("artist"));
    QCOMPARE(cancelCall->params.value(QStringLiteral("view_token")).toString(), token);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM96Ui::albumViewStreamsHeaderCoverAndAvailabilityInPlace()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    QTemporaryDir imageDir;
    QVERIFY(imageDir.isValid());
    const QString hintCover = writeTinyPng(imageDir, QStringLiteral("hint-cover.png"));
    const QString fullCover = writeTinyPng(imageDir, QStringLiteral("full.png"));
    const QString wrongCover = writeTinyPng(imageDir, QStringLiteral("wrong.png"));
    std::unique_ptr<QQuickItem> view = createView(harness, host, QStringLiteral("AlbumView"));
    QVERIFY(view != nullptr);

    QVariantMap hint;
    hint.insert(QStringLiteral("title"), QStringLiteral("Hint Album"));
    hint.insert(QStringLiteral("cover_thumb_path"), hintCover);
    hint.insert(QStringLiteral("accent_hex"), QStringLiteral("#112233"));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "loadAlbum",
                                      Q_ARG(QVariant, QVariant(QStringLiteral("rg-m96"))),
                                      Q_ARG(QVariant, QVariant::fromValue(hint))));
    QTest::qWait(20);
    const StubCoreBridge::Call* albumCall = bridge.lastCallFor(QStringLiteral("catalog.album"));
    QVERIFY2(albumCall != nullptr, "catalog.album was not requested");
    QVERIFY(albumCall->params.value(QStringLiteral("progressive")).toBool());
    const QString token = albumCall->params.value(QStringLiteral("view_token")).toString();
    QVERIFY(!token.isEmpty());
    const QString requestId = albumCall->requestId;

    // Early header patch arrives while the tracklist request is still pending.
    bridge.emitCoreEvent(QStringLiteral("catalog.album.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("header")},
        {QStringLiteral("title"), QStringLiteral("Discovery Early")},
        {QStringLiteral("artist_mbid"), QStringLiteral("art-1")},
        {QStringLiteral("artist_name"), QStringLiteral("Daft Punk")},
        {QStringLiteral("release_type"), QStringLiteral("Album")},
        {QStringLiteral("release_date"), QStringLiteral("2001-03-12")},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(20);
    QVERIFY(!view->property("loaded").toBool());
    QCOMPARE(view->property("albumTitle").toString(), QStringLiteral("Discovery Early"));
    QCOMPARE(view->property("artistName").toString(), QStringLiteral("Daft Punk"));
    QCOMPARE(view->property("artistMbid").toString(), QStringLiteral("art-1"));
    QCOMPARE(view->property("releaseType").toString(), QStringLiteral("Album"));
    QCOMPARE(view->property("releaseDate").toString(), QStringLiteral("2001-03-12"));

    QVariantMap stage1;
    stage1.insert(QStringLiteral("release_group_mbid"), QStringLiteral("rg-m96"));
    stage1.insert(QStringLiteral("title"), QStringLiteral("Discovery Early"));
    stage1.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    stage1.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-1"));
    stage1.insert(QStringLiteral("release_type"), QStringLiteral("Album"));
    stage1.insert(QStringLiteral("release_date"), QStringLiteral("2001-03-12"));
    stage1.insert(QStringLiteral("accent_hex"), QStringLiteral("#112233"));
    stage1.insert(QStringLiteral("enriching"), true);
    stage1.insert(QStringLiteral("view_token"), token);
    QVariantList tracks;
    for (int i = 1; i <= 2; ++i) {
        QVariantMap tr;
        tr.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-%1").arg(i));
        tr.insert(QStringLiteral("track_key"), QStringLiteral("rec-%1").arg(i));
        tr.insert(QStringLiteral("title"), QStringLiteral("Track %1").arg(i));
        tr.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
        tr.insert(QStringLiteral("availability_tier"), QStringLiteral("unknown"));
        tracks.append(tr);
    }
    stage1.insert(QStringLiteral("tracks"), tracks);
    bridge.reply(requestId, QStringLiteral("catalog.album"), stage1);
    QTest::qWait(40);

    QVERIFY(view->property("loaded").toBool());
    QVERIFY(view->property("enriching").toBool());
    // Stage 1 keeps the hint cover when the response has no cover path yet.
    QCOMPARE(view->property("coverThumbPath").toString(), hintCover);

    JsonListModel* tracklist = view->findChild<JsonListModel*>(QStringLiteral("albumTracklistModel"));
    QVERIFY2(tracklist != nullptr, "albumTracklistModel missing");
    QCOMPARE(tracklist->count(), 2);
    QCOMPARE(tracklist->get(0).value(QStringLiteral("availability_tier")).toString(), QStringLiteral("unknown"));

    QSignalSpy resetSpy(tracklist, &QAbstractItemModel::modelReset);
    QSignalSpy dataSpy(tracklist, &QAbstractItemModel::dataChanged);

    // Wrong token patch must be ignored.
    bridge.emitCoreEvent(QStringLiteral("catalog.album.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("view_token"), QStringLiteral("wrong-token")},
        {QStringLiteral("section"), QStringLiteral("cover")},
        {QStringLiteral("cover_full_path"), wrongCover},
        {QStringLiteral("cover_thumb_path"), wrongCover},
        {QStringLiteral("accent_hex"), QStringLiteral("#FFFFFF")},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(20);
    QCOMPARE(view->property("coverThumbPath").toString(), hintCover);
    QCOMPARE(view->property("accentHex").toString(), QStringLiteral("#112233"));

    // Valid cover patch upgrades cover and patches tracklist cover_path in place.
    bridge.emitCoreEvent(QStringLiteral("catalog.album.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("cover")},
        {QStringLiteral("cover_full_path"), fullCover},
        {QStringLiteral("cover_thumb_path"), fullCover},
        {QStringLiteral("accent_hex"), QStringLiteral("#AA5500")},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(30);
    QCOMPARE(view->property("coverThumbPath").toString(), fullCover);
    QCOMPARE(view->property("coverUrl").toUrl(), QUrl::fromLocalFile(fullCover));
    QCOMPARE(view->property("accentHex").toString(), QStringLiteral("#AA5500"));
    QCOMPARE(tracklist->get(0).value(QStringLiteral("cover_path")).toString(), fullCover);
    QCOMPARE(resetSpy.count(), 0);

    // Availability patches update individual rows in place.
    bridge.emitCoreEvent(QStringLiteral("catalog.album.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("availability")},
        {QStringLiteral("tracks"), QJsonArray{
            QJsonObject{
                {QStringLiteral("recording_mbid"), QStringLiteral("rec-1")},
                {QStringLiteral("track_key"), QStringLiteral("rec-1")},
                {QStringLiteral("availability_tier"), QStringLiteral("local")},
            },
            QJsonObject{
                {QStringLiteral("recording_mbid"), QStringLiteral("rec-2")},
                {QStringLiteral("track_key"), QStringLiteral("rec-2")},
                {QStringLiteral("availability_tier"), QStringLiteral("external")},
            },
        }},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(30);
    QCOMPARE(resetSpy.count(), 0);
    QVERIFY(dataSpy.count() >= 2);
    QCOMPARE(tracklist->get(0).value(QStringLiteral("availability_tier")).toString(), QStringLiteral("local"));
    QCOMPARE(tracklist->get(1).value(QStringLiteral("availability_tier")).toString(), QStringLiteral("external"));
    QCOMPARE(tracklist->data(tracklist->index(0, 0), JsonListModel::AvailabilityTierRole).toString(),
             QStringLiteral("local"));

    bridge.emitCoreEvent(QStringLiteral("catalog.album.patch"), QString::fromUtf8(QJsonDocument(QJsonObject{
        {QStringLiteral("mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("release_group_mbid"), QStringLiteral("rg-m96")},
        {QStringLiteral("view_token"), token},
        {QStringLiteral("section"), QStringLiteral("done")},
        {QStringLiteral("enriching"), false},
    }).toJson(QJsonDocument::Compact)));
    QTest::qWait(20);
    QVERIFY(!view->property("enriching").toBool());

    QVERIFY(QMetaObject::invokeMethod(view.get(), "leaveView"));
    QTest::qWait(20);
    const StubCoreBridge::Call* cancelCall = bridge.lastCallFor(QStringLiteral("catalog.cancel"));
    QVERIFY2(cancelCall != nullptr, "catalog.cancel not sent on AlbumView leaveView");
    QCOMPARE(cancelCall->params.value(QStringLiteral("kind")).toString(), QStringLiteral("album"));
    QCOMPARE(cancelCall->params.value(QStringLiteral("view_token")).toString(), token);

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM96Ui)
#include "test_m96_ui.moc"
