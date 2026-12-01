#include "json_list_model.h"

#include <QSignalSpy>
#include <QUrl>
#include <QtTest/QtTest>

class TestJsonListModel : public QObject {
    Q_OBJECT

private slots:
    void loadsTracksAndExposesRoles();
    void updatesViaVariantListAndClears();
    void rejectsMalformedJsonAndFormatsDurations();
};

void TestJsonListModel::loadsTracksAndExposesRoles() {
    JsonListModel model;
    QSignalSpy countSpy(&model, &JsonListModel::countChanged);

    const QString json = QStringLiteral(R"([
        {
            "recording_mbid": "rec-1",
            "title": "One More Time",
            "artist_mbid": "art-1",
            "artist_name": "Daft Punk",
            "album_mbid": "rg-1",
            "album_title": "Discovery",
            "track_number": 1,
            "disc_number": 1,
            "duration_ms": 320000,
            "cover_path": "/tmp/discovery.png",
            "accent_hex": "#2070E0",
            "availability_tier": "local",
            "explicit": false
        },
        {
            "release_group_mbid": "rg-2",
            "title": "Random Access Memories",
            "artist_name": "Daft Punk",
            "release_type": "Album",
            "release_date": "2013-05-17"
        }
    ])");

    QVERIFY(model.loadJson(json));
    QCOMPARE(model.count(), 2);
    QCOMPARE(model.rowCount(), 2);
    QCOMPARE(countSpy.count(), 1);

    const QModelIndex idx0 = model.index(0, 0);
    QCOMPARE(model.data(idx0, JsonListModel::ItemIdRole).toString(), QStringLiteral("rec-1"));
    QCOMPARE(model.data(idx0, JsonListModel::EntityTypeRole).toString(), QStringLiteral("track"));
    QCOMPARE(model.data(idx0, JsonListModel::TitleRole).toString(), QStringLiteral("One More Time"));
    QCOMPARE(model.data(idx0, JsonListModel::ArtistNameRole).toString(), QStringLiteral("Daft Punk"));
    QCOMPARE(model.data(idx0, JsonListModel::ArtistMbidRole).toString(), QStringLiteral("art-1"));
    QCOMPARE(model.data(idx0, JsonListModel::AlbumTitleRole).toString(), QStringLiteral("Discovery"));
    QCOMPARE(model.data(idx0, JsonListModel::AlbumMbidRole).toString(), QStringLiteral("rg-1"));
    QCOMPARE(model.data(idx0, JsonListModel::TrackNumberRole).toInt(), 1);
    QCOMPARE(model.data(idx0, JsonListModel::DiscNumberRole).toInt(), 1);
    QCOMPARE(model.data(idx0, JsonListModel::DurationMsRole).toLongLong(), 320000LL);
    QCOMPARE(model.data(idx0, JsonListModel::DurationTextRole).toString(), QStringLiteral("5:20"));
    QCOMPARE(model.data(idx0, JsonListModel::CoverUrlRole).toUrl(), QUrl::fromLocalFile(QStringLiteral("/tmp/discovery.png")));
    QCOMPARE(model.data(idx0, JsonListModel::AccentHexRole).toString(), QStringLiteral("#2070E0"));
    QCOMPARE(model.data(idx0, JsonListModel::AvailabilityTierRole).toString(), QStringLiteral("local"));

    const QModelIndex idx1 = model.index(1, 0);
    QCOMPARE(model.data(idx1, JsonListModel::ItemIdRole).toString(), QStringLiteral("rg-2"));
    QCOMPARE(model.data(idx1, JsonListModel::EntityTypeRole).toString(), QStringLiteral("album"));
    QCOMPARE(model.data(idx1, JsonListModel::ReleaseTypeRole).toString(), QStringLiteral("Album"));
    QCOMPARE(model.data(idx1, JsonListModel::ReleaseDateRole).toString(), QStringLiteral("2013-05-17"));
    QCOMPARE(model.data(idx1, JsonListModel::AccentHexRole).toString(), QStringLiteral("#1DB954"));
    QCOMPARE(model.data(idx1, JsonListModel::AvailabilityTierRole).toString(), QStringLiteral("unknown"));

    const QVariantMap raw = model.get(0);
    QCOMPARE(raw.value(QStringLiteral("title")).toString(), QStringLiteral("One More Time"));
    QVERIFY(model.get(-1).isEmpty());
    QVERIFY(model.get(99).isEmpty());
}

void TestJsonListModel::updatesViaVariantListAndClears() {
    JsonListModel model;
    QVariantList items;
    QVariantMap artist;
    artist.insert(QStringLiteral("mbid"), QStringLiteral("art-42"));
    artist.insert(QStringLiteral("name"), QStringLiteral("Justice"));
    artist.insert(QStringLiteral("disambiguation"), QStringLiteral("French duo"));
    items.append(artist);

    model.setItems(items);
    QCOMPARE(model.count(), 1);

    const QModelIndex idx = model.index(0, 0);
    QCOMPARE(model.data(idx, JsonListModel::ItemIdRole).toString(), QStringLiteral("art-42"));
    QCOMPARE(model.data(idx, JsonListModel::EntityTypeRole).toString(), QStringLiteral("artist"));
    QCOMPARE(model.data(idx, JsonListModel::TitleRole).toString(), QStringLiteral("Justice"));
    QCOMPARE(model.data(idx, JsonListModel::SubtitleRole).toString(), QStringLiteral("French duo"));

    model.clear();
    QCOMPARE(model.count(), 0);
    QCOMPARE(model.rowCount(), 0);
}

void TestJsonListModel::rejectsMalformedJsonAndFormatsDurations() {
    JsonListModel model;
    QVERIFY(model.loadJson(QStringLiteral(R"([{"title":"Seed"}])")));
    QCOMPARE(model.count(), 1);

    QVERIFY(!model.loadJson(QStringLiteral("{not-an-array")));
    QCOMPARE(model.count(), 0);

    QVERIFY(!model.loadJson(QStringLiteral(R"({"object":true})")));
    QCOMPARE(model.count(), 0);

    QCOMPARE(JsonListModel::formatDurationMs(0), QStringLiteral("--:--"));
    QCOMPARE(JsonListModel::formatDurationMs(-5), QStringLiteral("--:--"));
    QCOMPARE(JsonListModel::formatDurationMs(65000), QStringLiteral("1:05"));
    QCOMPARE(JsonListModel::formatDurationMs(3661000), QStringLiteral("1:01:01"));
}

QTEST_MAIN(TestJsonListModel)
#include "test_json_list_model.moc"
