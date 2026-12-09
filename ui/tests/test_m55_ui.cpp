// UI Milestone 55 offscreen tests: Discographies tab in DownloadsView and
// Unified Track Source Cache stats + selective clear in SettingsView.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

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

} // namespace

class TestM55Ui : public QObject {
    Q_OBJECT

private slots:
    void downloadsDiscographiesTabAndBatchExpandRetry();
    void settingsTrackSourceCacheStatsAndSelectiveClear();
};

void TestM55Ui::downloadsDiscographiesTabAndBatchExpandRetry()
{
    m16::MainFixture f;
    QVERIFY(f.init());
    QVERIFY(f.navigateTo(QStringLiteral("Downloads")));
    f.waitSettled(50);

    const QString discogReq = f.bridge.lastRequestIdFor(QStringLiteral("discography.list"));
    QVERIFY(!discogReq.isEmpty());

    QVariantMap batch1;
    batch1.insert(QStringLiteral("batch_id"), QStringLiteral("batch-m55-1"));
    batch1.insert(QStringLiteral("release_title"), QStringLiteral("Aurora Complete Discography"));
    batch1.insert(QStringLiteral("artist_name"), QStringLiteral("Aurora Band"));
    batch1.insert(QStringLiteral("mapped_albums"), 2);
    batch1.insert(QStringLiteral("mapped_tracks"), 18);
    batch1.insert(QStringLiteral("total_clusters"), 3);
    batch1.insert(QStringLiteral("status"), QStringLiteral("partial"));

    QVariantMap listData;
    listData.insert(QStringLiteral("batches"), QVariantList{batch1});
    listData.insert(QStringLiteral("counts"), QVariantMap{
        {QStringLiteral("total"), 1},
        {QStringLiteral("partial"), 1},
    });
    f.bridge.reply(discogReq, QStringLiteral("discography.list"), listData);
    f.waitSettled(40);

    QQuickItem* discogTab = findVisualByName(f.window->contentItem(), QStringLiteral("downloadsTab_discographies"));
    QVERIFY(discogTab != nullptr);
    QVERIFY(discogTab->property("text").toString().contains(QStringLiteral("Discographies")));
    QVERIFY(QMetaObject::invokeMethod(discogTab, "clicked"));
    f.waitSettled(40);

    QQuickItem* batchCard = findVisualByName(f.window->contentItem(), QStringLiteral("discogBatch_batch-m55-1"));
    QVERIFY(batchCard != nullptr);
    QVERIFY(batchCard->isVisible());

    QQuickItem* expandBtn = findVisualByName(f.window->contentItem(), QStringLiteral("discogExpand_batch-m55-1"));
    QVERIFY(expandBtn != nullptr);
    QVERIFY(QMetaObject::invokeMethod(expandBtn, "clicked"));
    f.waitSettled(30);

    const QString statusReq = f.bridge.lastRequestIdFor(QStringLiteral("discography.status"));
    QVERIFY(!statusReq.isEmpty());

    QVariantMap link0;
    link0.insert(QStringLiteral("album_mbid"), QStringLiteral("alb-link-1"));
    link0.insert(QStringLiteral("album_title"), QStringLiteral("Second Dawn"));
    link0.insert(QStringLiteral("matched_folder"), QStringLiteral("2004 - Second Dawn"));
    link0.insert(QStringLiteral("matched_tracks"), 8);
    link0.insert(QStringLiteral("total_tracks"), 10);
    link0.insert(QStringLiteral("download_id"), QStringLiteral("dl-sib-2"));
    link0.insert(QStringLiteral("state"), QStringLiteral("partial"));

    f.bridge.reply(statusReq, QStringLiteral("discography.status"), QVariantMap{
        {QStringLiteral("batch"), batch1},
        {QStringLiteral("links"), QVariantList{link0}},
    });
    f.waitSettled(40);

    QQuickItem* retryBtn = findVisualByName(f.window->contentItem(), QStringLiteral("discogRetryAlbum_0"));
    QVERIFY(retryBtn != nullptr);
    QVERIFY(retryBtn->isVisible());
    QVERIFY(QMetaObject::invokeMethod(retryBtn, "clicked"));
    f.waitSettled(20);

    QString retryReqId;
    QVariantMap retryParams;
    for (const auto& c : f.bridge.calls()) {
        if (c.method == QStringLiteral("downloads.retry")) {
            retryReqId = c.requestId;
            retryParams = c.params;
        }
    }
    QVERIFY2(!retryReqId.isEmpty(), "expected downloads.retry from expanded discography link");
    QCOMPARE(retryParams.value(QStringLiteral("download_id")).toString(), QStringLiteral("dl-sib-2"));

    QQuickItem* clearBtn = findVisualByName(f.window->contentItem(), QStringLiteral("downloadsDiscogClearFinished"));
    QVERIFY(clearBtn != nullptr && clearBtn->isVisible());
    QVERIFY(QMetaObject::invokeMethod(clearBtn, "clicked"));
    f.waitSettled(20);
    QVERIFY(!f.bridge.lastRequestIdFor(QStringLiteral("discography.clearFinished")).isEmpty());

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM55Ui::settingsTrackSourceCacheStatsAndSelectiveClear()
{
    m16::MainFixture f;
    QVERIFY(f.init());
    QVERIFY(f.navigateTo(QStringLiteral("Settings")));
    f.waitSettled(50);

    const QString statsReq = f.bridge.lastRequestIdFor(QStringLiteral("cache.trackSources.stats"));
    QVERIFY(!statsReq.isEmpty());

    QVariantMap initialStats;
    initialStats.insert(QStringLiteral("total_entries"), 12);
    initialStats.insert(QStringLiteral("by_source_kind"), QVariantMap{
        {QStringLiteral("youtube_music"), 8},
        {QStringLiteral("archive"), 4},
    });
    f.bridge.reply(statsReq, QStringLiteral("cache.trackSources.stats"), QVariantMap{
        {QStringLiteral("stats"), initialStats},
    });
    f.waitSettled(40);

    QQuickItem* totalLbl = findVisualByName(f.window->contentItem(), QStringLiteral("settingsTrackSourceTotalLabel"));
    QQuickItem* clearYtBtn = findVisualByName(f.window->contentItem(), QStringLiteral("settingsTrackSourceClearYouTubeButton"));
    QQuickItem* clearAllBtn = findVisualByName(f.window->contentItem(), QStringLiteral("settingsTrackSourceClearAllButton"));
    QVERIFY(totalLbl != nullptr && clearYtBtn != nullptr && clearAllBtn != nullptr);
    QCOMPARE(totalLbl->property("text").toString(), QStringLiteral("12"));
    QVERIFY(clearYtBtn->isVisible());
    QVERIFY(clearAllBtn->property("enabled").toBool());

    QVERIFY(QMetaObject::invokeMethod(clearYtBtn, "clicked"));
    f.waitSettled(20);
    const QString clrYtReq = f.bridge.lastRequestIdFor(QStringLiteral("cache.trackSources.clear"));
    QVERIFY(!clrYtReq.isEmpty());
    bool foundYtFilter = false;
    for (const auto& c : f.bridge.calls()) {
        if (c.requestId == clrYtReq && c.params.value(QStringLiteral("source_kind")).toString() == QStringLiteral("youtube_music")) {
            foundYtFilter = true;
        }
    }
    QVERIFY(foundYtFilter);

    f.bridge.reply(clrYtReq, QStringLiteral("cache.trackSources.clear"), QVariantMap{
        {QStringLiteral("deleted"), 8},
        {QStringLiteral("stats"), QVariantMap{
            {QStringLiteral("total_entries"), 4},
            {QStringLiteral("by_source_kind"), QVariantMap{{QStringLiteral("archive"), 4}}},
        }},
    });
    f.waitSettled(40);
    QCOMPARE(totalLbl->property("text").toString(), QStringLiteral("4"));
    QVERIFY(!clearYtBtn->isVisible());

    QVERIFY(QMetaObject::invokeMethod(clearAllBtn, "clicked"));
    f.waitSettled(20);
    const QString clrAllReq = f.bridge.lastRequestIdFor(QStringLiteral("cache.trackSources.clear"));
    QVERIFY(clrAllReq != clrYtReq);

    m16::verifyNoWarnings(f.harness.warnings);
}

QTEST_MAIN(TestM55Ui)
#include "test_m55_ui.moc"
