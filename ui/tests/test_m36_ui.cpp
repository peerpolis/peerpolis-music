// UI Milestone 36 offscreen tests: Downloads tab/counter truthfulness, Debrid
// cache row actions, Tracks expansion + unavailable copy, and non-destructive
// Debrid cache removal confirmation.
#include "test_keyboard_harness.h"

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

void collectTexts(QQuickItem* root, QStringList& out)
{
    if (root == nullptr || !root->isVisible()) return;
    const QVariant textProp = root->property("text");
    if (textProp.isValid()) {
        const QString t = textProp.toString().trimmed();
        if (!t.isEmpty()) out.append(t);
    }
    for (QQuickItem* child : root->childItems()) {
        collectTexts(child, out);
    }
}

void collectProgressBars(QQuickItem* root, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    if (root->inherits("QQuickProgressBar")) out.append(root);
    for (QQuickItem* child : root->childItems()) {
        collectProgressBars(child, out);
    }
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

QVariantMap cloudRow(const QString& jobID, const QString& state, int percent, int totalTracks, const QString& albumMBID, const QVariantList& items = QVariantList())
{
    const bool isActive = (state == QStringLiteral("queued") || state == QStringLiteral("downloading"));
    QVariantMap row;
    row.insert(QStringLiteral("download_id"), QStringLiteral("cloud:") + jobID);
    row.insert(QStringLiteral("scope_key"), QStringLiteral("cloud:") + jobID);
    row.insert(QStringLiteral("kind"), QStringLiteral("cloud_cache"));
    row.insert(QStringLiteral("title"), QStringLiteral("Discovery"));
    row.insert(QStringLiteral("subtitle"), QStringLiteral("Daft Punk"));
    row.insert(QStringLiteral("album_mbid"), albumMBID);
    row.insert(QStringLiteral("state"), state);
    row.insert(QStringLiteral("progress_percent"), percent);
    row.insert(QStringLiteral("total_tracks"), totalTracks);
    row.insert(QStringLiteral("completed_tracks"), state == QStringLiteral("ready") ? totalTracks : 0);
    row.insert(QStringLiteral("bytes_total"), totalTracks > 0 ? 73000000 : 0);
    row.insert(QStringLiteral("cloud_job_id"), jobID);
    row.insert(QStringLiteral("items"), items);
    QVariantMap actions;
    actions.insert(QStringLiteral("cancel"), isActive);
    actions.insert(QStringLiteral("pause"), false);
    actions.insert(QStringLiteral("resume"), false);
    actions.insert(QStringLiteral("retry"), false);
    actions.insert(QStringLiteral("verify"), false);
    actions.insert(QStringLiteral("remove"), !isActive);
    actions.insert(QStringLiteral("open_album"), !albumMBID.isEmpty());
    row.insert(QStringLiteral("actions"), actions);
    return row;
}

QVariantMap m36Payload(const QVariantList& rows, int activeCount, int completedCount, int failedCount)
{
    QVariantMap counts;
    counts.insert(QStringLiteral("active_tab"), activeCount);
    counts.insert(QStringLiteral("completed_tab"), completedCount);
    counts.insert(QStringLiteral("failed_tab"), failedCount);
    counts.insert(QStringLiteral("cloud_cache"), activeCount);
    counts.insert(QStringLiteral("auto_cache"), 0);
    counts.insert(QStringLiteral("transfers"), 0);

    QVariantMap data;
    data.insert(QStringLiteral("rows"), rows);
    data.insert(QStringLiteral("counts"), counts);
    data.insert(QStringLiteral("storage"), QVariantMap{
        {QStringLiteral("offline_dir"), QStringLiteral("/tmp/offline")},
        {QStringLiteral("used_bytes"), 100},
        {QStringLiteral("free_bytes"), 1000},
    });
    data.insert(QStringLiteral("bandwidth"), QVariantMap{{QStringLiteral("download_bps"), 0}});
    return data;
}

} // namespace

class TestM36Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void tabsAndActiveBadgeConsistency();
    void tracksExpansionPopulatesAndHandlesUnavailable();
    void cloudRemoveConfirmationCopyIsNonDestructive();
    void failedTracksHideDownloadedBadgeAndOfferPerTrackRetry();
};

void TestM36Ui::tabsAndActiveBadgeConsistency()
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

    const QVariantList activeRows{cloudRow(QStringLiteral("dcj_q"), QStringLiteral("downloading"), 45, 2, QStringLiteral("alb-1"))};
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.list")),
                 QStringLiteral("downloads.list"),
                 m36Payload(activeRows, 1, 1, 1));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.stats")),
                 QStringLiteral("downloads.stats"),
                 m36Payload(QVariantList(), 1, 1, 1));
    QTest::qWait(40);

    // Must not double-count active_tab + cloud_cache.
    QVariant activeCount;
    QMetaObject::invokeMethod(view.get(), "countFor", Q_RETURN_ARG(QVariant, activeCount), Q_ARG(QVariant, QStringLiteral("active")));
    QCOMPARE(activeCount.toInt(), 1);

    auto* activeCard = findByName(view.get(), QStringLiteral("downloadRow_cloud:dcj_q"));
    QVERIFY(activeCard != nullptr);
    auto* activeCancel = findByName(view.get(), QStringLiteral("downloadCancel_cloud:dcj_q"));
    QVERIFY(activeCancel != nullptr && activeCancel->isVisible());
    QList<QQuickItem*> activeBars;
    collectProgressBars(activeCard, activeBars);
    QCOMPARE(activeBars.size(), 1);
    QCOMPARE(activeBars.first()->isVisible(), true);

    // Switch to Completed tab: ready Debrid row has no ProgressBar, Cancel hidden, Remove & Open Album visible.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "switchTab", Q_ARG(QVariant, QStringLiteral("completed"))));
    const QVariantList completedRows{cloudRow(QStringLiteral("dcj_ready"), QStringLiteral("ready"), 100, 2, QStringLiteral("alb-1"))};
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.list")),
                 QStringLiteral("downloads.list"),
                 m36Payload(completedRows, 1, 1, 1));
    QTest::qWait(40);

    auto* readyCard = findByName(view.get(), QStringLiteral("downloadRow_cloud:dcj_ready"));
    QVERIFY(readyCard != nullptr);
    auto* readyCancel = findByName(view.get(), QStringLiteral("downloadCancel_cloud:dcj_ready"));
    auto* readyRemove = findByName(view.get(), QStringLiteral("downloadRemove_cloud:dcj_ready"));
    auto* readyOpenAlbum = findByName(view.get(), QStringLiteral("downloadOpenAlbum_cloud:dcj_ready"));
    auto* readyExpand = findByName(view.get(), QStringLiteral("downloadExpand_cloud:dcj_ready"));
    auto* readyShowFolder = findByName(view.get(), QStringLiteral("downloadShowFolder_cloud:dcj_ready"));
    QVERIFY(readyCancel != nullptr && !readyCancel->isVisible());
    QVERIFY(readyRemove != nullptr && readyRemove->isVisible());
    QVERIFY(readyOpenAlbum != nullptr && readyOpenAlbum->isVisible());
    QVERIFY(readyExpand != nullptr && readyExpand->isVisible());
    QVERIFY(readyShowFolder != nullptr && !readyShowFolder->isVisible());

    QList<QQuickItem*> readyBars;
    collectProgressBars(readyCard, readyBars);
    QCOMPARE(readyBars.size(), 1);
    QCOMPARE(readyBars.first()->isVisible(), false);
    m16::verifyNoWarnings(harness.warnings);
}

void TestM36Ui::tracksExpansionPopulatesAndHandlesUnavailable()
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

    QVariantList preview{
        QVariantMap{{QStringLiteral("track_key"), QStringLiteral("rec-1")}, {QStringLiteral("title"), QStringLiteral("One More Time")}, {QStringLiteral("state"), QStringLiteral("ready")}},
    };
    const QVariantList rows{
        cloudRow(QStringLiteral("dcj_ready"), QStringLiteral("ready"), 100, 2, QStringLiteral("alb-1"), preview),
        cloudRow(QStringLiteral("dcj_empty"), QStringLiteral("ready"), 100, 0, QString()),
    };
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.list")),
                 QStringLiteral("downloads.list"),
                 m36Payload(rows, 0, 2, 0));
    QTest::qWait(30);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "switchTab", Q_ARG(QVariant, QStringLiteral("completed"))));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.list")),
                 QStringLiteral("downloads.list"),
                 m36Payload(rows, 0, 2, 0));
    QTest::qWait(40);

    auto* expandBtn = findByName(view.get(), QStringLiteral("downloadExpand_cloud:dcj_ready"));
    QVERIFY(expandBtn != nullptr && expandBtn->isVisible());
    const QPointF center = expandBtn->mapToScene(QPointF(expandBtn->width() / 2, expandBtn->height() / 2));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(30);

    const StubCoreBridge::Call* itemsCall = bridge.lastCallFor(QStringLiteral("downloads.items"));
    QVERIFY(itemsCall != nullptr);
    QCOMPARE(itemsCall->params.value(QStringLiteral("download_id")).toString(), QStringLiteral("cloud:dcj_ready"));

    QVariantList fullItems{
        QVariantMap{{QStringLiteral("track_key"), QStringLiteral("rec-1")}, {QStringLiteral("title"), QStringLiteral("One More Time")}, {QStringLiteral("state"), QStringLiteral("ready")}},
        QVariantMap{{QStringLiteral("track_key"), QStringLiteral("rec-2")}, {QStringLiteral("title"), QStringLiteral("Aerodynamic")}, {QStringLiteral("state"), QStringLiteral("ready")}},
    };
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.items")),
                 QStringLiteral("downloads.items"),
                 QVariantMap{
                     {QStringLiteral("download_id"), QStringLiteral("cloud:dcj_ready")},
                     {QStringLiteral("items"), fullItems},
                     {QStringLiteral("total"), 2},
                 });
    QTest::qWait(40);

    QCOMPARE(view->property("expandedItems").toList().size(), 2);
    auto* readyCard = findByName(view.get(), QStringLiteral("downloadRow_cloud:dcj_ready"));
    QStringList texts;
    collectTexts(readyCard, texts);
    QVERIFY(texts.contains(QStringLiteral("One More Time")));
    QVERIFY(texts.contains(QStringLiteral("Aerodynamic")));
    QVERIFY(texts.contains(QStringLiteral("Cached on Debrid")));

    // Unavailable track list renders explicit copy instead of blank expander.
    auto* emptyExpand = findByName(view.get(), QStringLiteral("downloadExpand_cloud:dcj_empty"));
    QVERIFY(emptyExpand != nullptr && emptyExpand->isVisible());
    const QPointF emptyCenter = emptyExpand->mapToScene(QPointF(emptyExpand->width() / 2, emptyExpand->height() / 2));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, emptyCenter.toPoint());
    QTest::qWait(30);
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.items")),
                 QStringLiteral("downloads.items"),
                 QVariantMap{
                     {QStringLiteral("download_id"), QStringLiteral("cloud:dcj_empty")},
                     {QStringLiteral("items"), QVariantList()},
                     {QStringLiteral("total"), 0},
                     {QStringLiteral("track_list_unavailable"), true},
                     {QStringLiteral("track_list_reason"), QStringLiteral("Track list unavailable for this cache job.")},
                 });
    QTest::qWait(40);
    auto* emptyCard = findByName(view.get(), QStringLiteral("downloadRow_cloud:dcj_empty"));
    QStringList emptyTexts;
    collectTexts(emptyCard, emptyTexts);
    QVERIFY(emptyTexts.contains(QStringLiteral("Track list unavailable for this cache job.")));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM36Ui::cloudRemoveConfirmationCopyIsNonDestructive()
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

    const QVariantList rows{cloudRow(QStringLiteral("dcj_ready"), QStringLiteral("ready"), 100, 2, QStringLiteral("alb-1"))};
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.list")),
                 QStringLiteral("downloads.list"),
                 m36Payload(rows, 0, 1, 0));
    QTest::qWait(40);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "switchTab", Q_ARG(QVariant, QStringLiteral("completed"))));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.list")),
                 QStringLiteral("downloads.list"),
                 m36Payload(rows, 0, 1, 0));
    QTest::qWait(40);

    auto* removeBtn = findByName(view.get(), QStringLiteral("downloadRemove_cloud:dcj_ready"));
    QVERIFY(removeBtn != nullptr && removeBtn->isVisible());
    const QPointF center = removeBtn->mapToScene(QPointF(removeBtn->width() / 2, removeBtn->height() / 2));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(40);

    QObject* modal = view->findChild<QObject*>(QStringLiteral("downloadRemoveConfirm"));
    QVERIFY(modal != nullptr);
    QCOMPARE(modal->property("title").toString(), QStringLiteral("Remove Debrid cache entry?"));
    QStringList overlayTexts;
    collectTexts(host.window.contentItem(), overlayTexts);
    QVERIFY(overlayTexts.join(QStringLiteral(" ")).contains(QStringLiteral("Local offline downloads on this device are not touched.")));

    auto* confirmBtn = findByName(host.window.contentItem(), QStringLiteral("downloadRemoveConfirmButton"));
    QVERIFY(confirmBtn != nullptr);
    const QPointF confirmCenter = confirmBtn->mapToScene(QPointF(confirmBtn->width() / 2, confirmBtn->height() / 2));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, confirmCenter.toPoint());
    QTest::qWait(30);

    const StubCoreBridge::Call* rmCall = bridge.lastCallFor(QStringLiteral("downloads.removeOffline"));
    QVERIFY(rmCall != nullptr);
    QCOMPARE(rmCall->params.value(QStringLiteral("download_id")).toString(), QStringLiteral("cloud:dcj_ready"));
    QCOMPARE(rmCall->params.value(QStringLiteral("confirm")).toBool(), true);
    m16::verifyNoWarnings(harness.warnings);
}

void TestM36Ui::failedTracksHideDownloadedBadgeAndOfferPerTrackRetry()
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

    QVariantMap failedItem;
    failedItem.insert(QStringLiteral("track_key"), QStringLiteral("tk-bad"));
    failedItem.insert(QStringLiteral("title"), QStringLiteral("Failed Track"));
    failedItem.insert(QStringLiteral("state"), QStringLiteral("failed"));
    failedItem.insert(QStringLiteral("pin_kind"), QStringLiteral("deliberate"));
    failedItem.insert(QStringLiteral("error_text"), QStringLiteral("Peer timeout"));

    QVariantMap pinnedItem;
    pinnedItem.insert(QStringLiteral("track_key"), QStringLiteral("tk-good"));
    pinnedItem.insert(QStringLiteral("title"), QStringLiteral("Good Track"));
    pinnedItem.insert(QStringLiteral("state"), QStringLiteral("pinned"));
    pinnedItem.insert(QStringLiteral("percent"), 100);
    pinnedItem.insert(QStringLiteral("pin_kind"), QStringLiteral("deliberate"));

    QVariantMap row;
    row.insert(QStringLiteral("download_id"), QStringLiteral("sess-partial"));
    row.insert(QStringLiteral("scope_type"), QStringLiteral("album"));
    row.insert(QStringLiteral("scope_id"), QStringLiteral("alb-1"));
    row.insert(QStringLiteral("scope_key"), QStringLiteral("album:alb-1"));
    row.insert(QStringLiteral("kind"), QStringLiteral("album"));
    row.insert(QStringLiteral("title"), QStringLiteral("Test Album"));
    row.insert(QStringLiteral("subtitle"), QStringLiteral("Test Artist"));
    row.insert(QStringLiteral("state"), QStringLiteral("failed"));
    row.insert(QStringLiteral("pin_kind"), QStringLiteral("deliberate"));
    row.insert(QStringLiteral("total_tracks"), 2);
    row.insert(QStringLiteral("completed_tracks"), 0);
    row.insert(QStringLiteral("failed_tracks"), 2);
    row.insert(QStringLiteral("bytes_total"), 0);
    row.insert(QStringLiteral("items"), QVariantList{pinnedItem, failedItem});
    QVariantMap actions;
    actions.insert(QStringLiteral("retry"), true);
    actions.insert(QStringLiteral("remove"), true);
    row.insert(QStringLiteral("actions"), actions);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "switchTab", Q_ARG(QVariant, QStringLiteral("failed"))));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.list")),
                 QStringLiteral("downloads.list"),
                 m36Payload(QVariantList{row}, 0, 0, 1));
    QTest::qWait(40);

    // Parent failed row with 0 completed tracks must NOT show a green "Downloaded" badge.
    QQuickItem* rowBadge = findByName(view.get(), QStringLiteral("downloadPinKindBadge_sess-partial"));
    QVERIFY(rowBadge == nullptr || !rowBadge->isVisible());

    auto* expandBtn = findByName(view.get(), QStringLiteral("downloadExpand_sess-partial"));
    QVERIFY(expandBtn != nullptr && expandBtn->isVisible());
    const QPointF expandCenter = expandBtn->mapToScene(QPointF(expandBtn->width() / 2, expandBtn->height() / 2));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, expandCenter.toPoint());
    QTest::qWait(30);
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("downloads.items")),
                 QStringLiteral("downloads.items"),
                 QVariantMap{
                     {QStringLiteral("download_id"), QStringLiteral("sess-partial")},
                     {QStringLiteral("items"), QVariantList{pinnedItem, failedItem}},
                     {QStringLiteral("total"), 2},
                 });
    QTest::qWait(40);

    // Pinned track shows Downloaded badge and hides Retry; failed track hides Downloaded badge and shows Retry.
    QQuickItem* goodBadge = findByName(view.get(), QStringLiteral("downloadTrackPinKindBadge_tk-good"));
    QVERIFY(goodBadge != nullptr && goodBadge->isVisible());
    QQuickItem* goodRetry = findByName(view.get(), QStringLiteral("downloadTrackRetry_tk-good"));
    QVERIFY(goodRetry == nullptr || !goodRetry->isVisible());

    QQuickItem* badBadge = findByName(view.get(), QStringLiteral("downloadTrackPinKindBadge_tk-bad"));
    QVERIFY(badBadge == nullptr || !badBadge->isVisible());
    QQuickItem* badRetry = findByName(view.get(), QStringLiteral("downloadTrackRetry_tk-bad"));
    QVERIFY(badRetry != nullptr && badRetry->isVisible());

    const QPointF retryCenter = badRetry->mapToScene(QPointF(badRetry->width() / 2, badRetry->height() / 2));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, retryCenter.toPoint());
    QTest::qWait(30);

    const StubCoreBridge::Call* actionCall = bridge.lastCallFor(QStringLiteral("downloads.trackAction"));
    QVERIFY(actionCall != nullptr);
    QCOMPARE(actionCall->params.value(QStringLiteral("download_id")).toString(), QStringLiteral("sess-partial"));
    QCOMPARE(actionCall->params.value(QStringLiteral("action")).toString(), QStringLiteral("retry"));
    const QVariantList keys = actionCall->params.value(QStringLiteral("track_keys")).toList();
    QCOMPARE(keys.size(), 1);
    QCOMPARE(keys.at(0).toString(), QStringLiteral("tk-bad"));
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM36Ui)
#include "test_m36_ui.moc"
