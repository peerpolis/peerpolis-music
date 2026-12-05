// UI Milestone 22 offscreen QML tests: progress lifecycle, dismissal, cache badges.
//
// Covers the plan §8.2 matrix (T-P1 … T-P13) plus the R-P1 M12 regression note. All tests run
// headless (QT_QPA_PLATFORM=offscreen), never touch providers, and drive Main/AlbumView through
// the frozen StubCoreBridge helpers. The progress card itself is owned by another worker; this
// file only relies on the Appendix C objectNames and the §4.2/§6.4 copy contract.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QDateTime>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QtTest/QtTest>

#include <memory>

namespace {

const QString kAlbumMbid = QStringLiteral("alb-1");
const QString kAlbumKey = QStringLiteral("album:alb-1");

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

QList<QQuickItem*> findVisualItems(QQuickItem* root, const QString& name)
{
    QList<QQuickItem*> out;
    if (root == nullptr) return out;
    if (root->objectName() == name) out.append(root);
    const auto children = root->childItems();
    for (QQuickItem* child : children) out.append(findVisualItems(child, name));
    return out;
}

// Collects every non-empty `text` property below `root` (labels, buttons, badges). This is how
// the tests assert copy without depending on the exact inner structure of the progress card or
// the cache badge component.
void collectTexts(QQuickItem* root, QStringList& out)
{
    if (root == nullptr) return;
    const QVariant text = root->property("text");
    if (text.isValid() && text.canConvert<QString>()) {
        const QString value = text.toString();
        if (!value.isEmpty()) out.append(value);
    }
    const auto children = root->childItems();
    for (QQuickItem* child : children) collectTexts(child, out);
}

QStringList renderingTexts(QQuickItem* root)
{
    QStringList out;
    collectTexts(root, out);
    return out;
}

bool hasText(QQuickItem* root, const QString& needle)
{
    const QStringList texts = renderingTexts(root);
    for (const QString& text : texts) {
        if (text.contains(needle)) return true;
    }
    return false;
}

QQuickItem* visibleByName(QQuickItem* root, const QString& name)
{
    QQuickItem* item = findVisualByName(root, name);
    if (item != nullptr && item->isVisible()) return item;
    return nullptr;
}

QVariantList makeTracks(int count)
{
    QVariantList tracks;
    for (int i = 1; i <= count; ++i) tracks.append(m16::makeTrack(i, kAlbumMbid, QStringLiteral("Discovery")));
    return tracks;
}

QVariantMap progressSnapshot(const QString& state, int percent, const QString& progressText,
                             qint64 updatedAtMs, int totalTracks = 12)
{
    QVariantMap snapshot;
    snapshot.insert(QStringLiteral("scope_key"), kAlbumKey);
    snapshot.insert(QStringLiteral("scope_state"), state);
    snapshot.insert(QStringLiteral("percent"), percent);
    snapshot.insert(QStringLiteral("total_tracks"), totalTracks);
    snapshot.insert(QStringLiteral("updated_at_ms"), updatedAtMs);
    snapshot.insert(QStringLiteral("tracks"), QVariantList());
    if (!progressText.isEmpty()) snapshot.insert(QStringLiteral("progress_text"), progressText);
    return snapshot;
}

QVariantMap startingEntry(qint64 startedAtMs, const QString& requestId = QString())
{
    QVariantMap entry;
    entry.insert(QStringLiteral("scope_state"), QStringLiteral("starting"));
    entry.insert(QStringLiteral("total_tracks"), 3);
    entry.insert(QStringLiteral("tracks"), QVariantList());
    entry.insert(QStringLiteral("started_at_ms"), startedAtMs);
    if (!requestId.isEmpty()) entry.insert(QStringLiteral("request_id"), requestId);
    return entry;
}

qint64 nowMs()
{
    return QDateTime::currentMSecsSinceEpoch();
}

// Fixture + loaded album so the progress card / choose-source header are in their normal state.
bool openAlbum(m16::MainFixture& fixture, int trackCount = 3)
{
    if (!fixture.init()) return false;
    if (!fixture.loadAlbum(kAlbumMbid, QStringLiteral("Discovery"), trackCount)) return false;
    fixture.waitSettled(30);
    return true;
}

bool invokeClick(QObject* target)
{
    return target != nullptr && QMetaObject::invokeMethod(target, "clicked");
}

} // namespace

class TestM22Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();

    // §8.2 T-P1 … T-P13
    void snapshotWinsOverOptimisticStarting();   // T-P1
    void optimisticClearedOnFirstEvent();        // T-P2
    void perTrackDownloadBadges();               // T-P3
    void pinFailureShowsDismissibleError();      // T-P4
    void watchdogConvertsStartingToError();      // T-P5
    void doneCardShowsDismissAndSummary();       // T-P6
    void dismissSendsOfflineDismissCommand();    // T-P7
    void dismissHidesCardAfterScopeRemoval();    // T-P8
    void activeDownloadIsNotDismissible();       // T-P9
    void cacheBadgeDistinctFromPinHidesWarmup(); // T-P10
    void progressCardKeyboardActivation();       // T-P11
    void doneSummaryOpensDownloads();            // T-P12
    void reDownloadAfterDoneShowsStarting();     // T-P13

    // R-P1: property-injection path used by test_m12_ui must keep working.
    void m12ProgressPropertyInjectionRegression();
};

void TestM22Ui::initTestCase()
{
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

// T-P1: a stored snapshot newer than the optimistic entry wins; the card shows the truthful
// percent instead of the "Starting download…" spinner (§3.2, §4.2 run freshness).
void TestM22Ui::snapshotWinsOverOptimisticStarting()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));

    QVariantMap starting;
    starting.insert(kAlbumKey, startingEntry(1000));
    f.window->setProperty("offlineStarting", starting);

    QVariantMap snapshot = progressSnapshot(QStringLiteral("downloading"), 38,
                                           QStringLiteral("4/12 • 38%"), 2000);
    QVariantList snapshotTracks;
    for (int i = 1; i <= 4; ++i) {
        QVariantMap track;
        track.insert(QStringLiteral("track_key"), QStringLiteral("rec-%1").arg(i));
        track.insert(QStringLiteral("phase"), QStringLiteral("pinned"));
        track.insert(QStringLiteral("percent"), 100);
        snapshotTracks.append(track);
    }
    snapshot.insert(QStringLiteral("tracks"), snapshotTracks);
    f.bridge.setOfflineScope(kAlbumKey, snapshot);
    f.waitSettled(40);

    // The optimistic entry itself must stay untouched (Main clears it on the first event only).
    QCOMPARE(f.window->property("offlineStarting").toMap().value(kAlbumKey).toMap()
                 .value("scope_state").toString(), QStringLiteral("starting"));

    QQuickItem* text = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressText"));
    QVERIFY2(text != nullptr, "offlineProgressText not visible");
    QCOMPARE(text->property("text").toString(), QStringLiteral("4/12 • 38%"));

    QQuickItem* bar = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressBar"));
    QVERIFY2(bar != nullptr, "offlineProgressBar not visible for a determinate snapshot");
    QCOMPARE(qRound(bar->property("value").toDouble()), 38);

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P2: the optimistic entry is removed on the first live offline.progress event delivered by
// CoreBridge's offlineScopeUpdated signal (no JSON parsing in QML).
void TestM22Ui::optimisticClearedOnFirstEvent()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));

    QVariant ret;
    QVERIFY(QMetaObject::invokeMethod(f.window, "pinOffline", Q_RETURN_ARG(QVariant, ret),
                                      Q_ARG(QVariant, QStringLiteral("album")),
                                      Q_ARG(QVariant, kAlbumMbid),
                                      Q_ARG(QVariant, makeTracks(3))));
    const QString requestId = f.bridge.lastRequestIdFor(QStringLiteral("offline.pin"));
    QVERIFY(!requestId.isEmpty());

    QVariantMap optimistic = f.window->property("offlineStarting").toMap().value(kAlbumKey).toMap();
    QCOMPARE(optimistic.value("scope_state").toString(), QStringLiteral("starting"));
    QVERIFY(optimistic.value("started_at_ms").toLongLong() > 0);
    QCOMPARE(optimistic.value("request_id").toString(), requestId);

    QSignalSpy updatedSpy(&f.bridge, &StubCoreBridge::offlineScopeUpdated);
    f.bridge.emitOfflineProgress(kAlbumKey, progressSnapshot(QStringLiteral("downloading"), 12,
                                                             QStringLiteral("1/8 • 12%"), nowMs() + 1000));
    f.waitSettled(40);

    QCOMPARE(updatedSpy.count(), 1);
    QVERIFY2(!f.window->property("offlineStarting").toMap().contains(kAlbumKey),
             "optimistic starting entry survived the first progress event");

    QQuickItem* text = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressText"));
    QVERIFY(text != nullptr);
    QCOMPARE(text->property("text").toString(), QStringLiteral("1/8 • 12%"));

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P3: per-track rows render live badges once the real snapshot is visible (TrackRow contract).
void TestM22Ui::perTrackDownloadBadges()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f, 3));

    QVariantMap snapshot = progressSnapshot(QStringLiteral("downloading"), 21,
                                           QStringLiteral("1/3 • 21%"), nowMs() + 1000, 3);
    QVariantList tracks;
    QVariantMap first;
    first.insert(QStringLiteral("track_key"), QStringLiteral("rec-1"));
    first.insert(QStringLiteral("phase"), QStringLiteral("downloading"));
    first.insert(QStringLiteral("percent"), 42);
    tracks.append(first);
    QVariantMap second;
    second.insert(QStringLiteral("track_key"), QStringLiteral("rec-2"));
    second.insert(QStringLiteral("phase"), QStringLiteral("queued"));
    second.insert(QStringLiteral("percent"), -1);
    tracks.append(second);
    snapshot.insert(QStringLiteral("tracks"), tracks);
    f.bridge.setOfflineScope(kAlbumKey, snapshot);
    f.waitSettled(40);

    const QList<QQuickItem*> badges = findVisualItems(f.window->contentItem(),
                                                      QStringLiteral("trackDownloadBadge"));
    int visibleBadges = 0;
    for (QQuickItem* badge : badges) {
        if (badge->isVisible()) ++visibleBadges;
    }
    QCOMPARE(visibleBadges, 2);

    QQuickItem* albumView = qobject_cast<QQuickItem*>(f.findObject(QStringLiteral("albumView")));
    QVERIFY(albumView != nullptr);
    const QStringList texts = renderingTexts(albumView);
    QVERIFY2(texts.contains(QStringLiteral("↓ 42%")), "rec-1 badge did not render ↓ 42%");
    QVERIFY2(texts.contains(QStringLiteral("↓ …")), "rec-2 queued badge did not render ↓ …");

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P4: an offline.pin RPC failure falls back to a dismissible error card instead of an immortal
// optimistic entry (§3.2 secondary defect).
void TestM22Ui::pinFailureShowsDismissibleError()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));

    QVariant ret;
    QVERIFY(QMetaObject::invokeMethod(f.window, "pinOffline", Q_RETURN_ARG(QVariant, ret),
                                      Q_ARG(QVariant, QStringLiteral("album")),
                                      Q_ARG(QVariant, kAlbumMbid),
                                      Q_ARG(QVariant, makeTracks(3))));
    const QString requestId = f.bridge.lastRequestIdFor(QStringLiteral("offline.pin"));
    QVERIFY(!requestId.isEmpty());
    f.bridge.fail(requestId, QStringLiteral("offline.pin"), QStringLiteral("Offline scope is busy."));
    f.waitSettled(30);

    QVariantMap entry = f.window->property("offlineStarting").toMap().value(kAlbumKey).toMap();
    QCOMPARE(entry.value("scope_state").toString(), QStringLiteral("error"));
    QCOMPARE(entry.value("error_text").toString(), QStringLiteral("Offline scope is busy."));

    QQuickItem* errorLabel = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressError"));
    QVERIFY2(errorLabel != nullptr, "error card did not render offlineProgressError");
    QCOMPARE(errorLabel->property("text").toString(), QStringLiteral("Offline scope is busy."));

    QQuickItem* dismiss = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDismiss"));
    QVERIFY2(dismiss != nullptr, "terminal error card has no dismiss button");

    // Dismissing clears the QML-only optimistic error entry and sends offline.dismiss.
    QVERIFY(QMetaObject::invokeMethod(f.window, "dismissOfflineProgress", Q_ARG(QVariant, QStringLiteral("album")),
                                      Q_ARG(QVariant, kAlbumMbid), Q_ARG(QVariant, QString())));
    f.waitSettled(30);
    QVERIFY(!f.window->property("offlineStarting").toMap().contains(kAlbumKey));
    QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.dismiss")), 1);
    QVERIFY(!f.findObject(QStringLiteral("albumOfflineProgress"))->property("visible").toBool());

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P5: the watchdog converts a snapshot-less "starting" entry into a retryable error card.
void TestM22Ui::watchdogConvertsStartingToError()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    f.window->setProperty("offlineStartingWatchdogMs", 50);

    QVariant ret;
    QVERIFY(QMetaObject::invokeMethod(f.window, "pinOffline", Q_RETURN_ARG(QVariant, ret),
                                      Q_ARG(QVariant, QStringLiteral("album")),
                                      Q_ARG(QVariant, kAlbumMbid),
                                      Q_ARG(QVariant, makeTracks(2))));
    QVERIFY(!f.window->property("offlineStarting").toMap().isEmpty());

    // No snapshot is ever emitted for this scope.
    QTest::qWait(500);

    QVariantMap entry = f.window->property("offlineStarting").toMap().value(kAlbumKey).toMap();
    QCOMPARE(entry.value("scope_state").toString(), QStringLiteral("error"));
    QCOMPARE(entry.value("error_code").toString(), QStringLiteral("start_timeout"));
    QCOMPARE(entry.value("error_text").toString(), QStringLiteral("Download did not start. Retry."));
    QVERIFY2(f.window->property("offlinePinRequests").toMap().isEmpty(),
             "watchdog did not clear the pending request bookkeeping");

    QVERIFY(visibleByName(f.window->contentItem(), QStringLiteral("offlineRetryButton")) != nullptr);
    QVERIFY(visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDismiss")) != nullptr);
    QVERIFY(!visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressBar")));

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P6: a terminal done snapshot exposes the dismiss control and collapses to the compact summary.
void TestM22Ui::doneCardShowsDismissAndSummary()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));

    QVariantMap snapshot = progressSnapshot(QStringLiteral("done"), 100,
                                           QStringLiteral("Downloaded • 12/12"), 2000);
    snapshot.insert(QStringLiteral("completed_tracks"), 12);
    f.bridge.setOfflineScope(kAlbumKey, snapshot);
    f.waitSettled(40);

    QVERIFY2(visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDismiss")) != nullptr,
             "done card has no × dismiss control");
    QVERIFY2(visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDoneSummary")) != nullptr,
             "done card did not collapse to offlineProgressDoneSummary");

    QQuickItem* bar = findVisualByName(f.window->contentItem(), QStringLiteral("offlineProgressBar"));
    QVERIFY2(bar == nullptr || !bar->property("visible").toBool(), "done card still renders the full bar");

    QQuickItem* progressRoot = qobject_cast<QQuickItem*>(f.findObject(QStringLiteral("albumOfflineProgress")));
    QVERIFY(progressRoot != nullptr);
    QVERIFY(hasText(progressRoot, QStringLiteral("Downloaded")));

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P7: clicking × on a terminal card issues offline.dismiss with the album scope params.
void TestM22Ui::dismissSendsOfflineDismissCommand()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    f.bridge.setOfflineScope(kAlbumKey, progressSnapshot(QStringLiteral("done"), 100,
                                                         QStringLiteral("Downloaded • 12/12"), 2000));
    f.waitSettled(40);

    QQuickItem* dismiss = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDismiss"));
    QVERIFY(dismiss != nullptr);
    QVERIFY(invokeClick(dismiss));
    f.waitSettled(30);

    const StubCoreBridge::Call* call = f.bridge.lastCallFor(QStringLiteral("offline.dismiss"));
    QVERIFY2(call != nullptr, "offline.dismiss was not called");
    QCOMPARE(call->params.value(QStringLiteral("scope_type")).toString(), QStringLiteral("album"));
    QCOMPARE(call->params.value(QStringLiteral("scope_id")).toString(), kAlbumMbid);
    QVERIFY2(!call->params.contains(QStringLiteral("track_key")),
             "album dismissal must not send a track_key");
    QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.dismiss")), 1);

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P8: after the Go snapshot is removed and offline.updated{action:"dismiss"} arrives, the card
// disappears and the pin button returns to its normal (not pinned) copy.
void TestM22Ui::dismissHidesCardAfterScopeRemoval()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    f.bridge.setOfflineScope(kAlbumKey, progressSnapshot(QStringLiteral("partial"), 83,
                                                         QStringLiteral("Downloaded with gaps • 10/12"), 2000));
    f.waitSettled(40);

    QQuickItem* dismiss = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDismiss"));
    QVERIFY(dismiss != nullptr);
    QVERIFY(invokeClick(dismiss));
    f.waitSettled(20);

    // Bridge-side removal mirrors CoreBridge's offline.updated{action:"dismiss"} handling.
    f.bridge.removeOfflineScope(kAlbumKey);
    f.bridge.emitCoreEvent(QStringLiteral("offline.updated"),
                           QStringLiteral("{\"action\":\"dismiss\",\"scope_key\":\"album:alb-1\","
                                          "\"scope_type\":\"album\",\"scope_id\":\"alb-1\"}"));
    f.waitSettled(40);

    QObject* progressRoot = f.findObject(QStringLiteral("albumOfflineProgress"));
    QVERIFY(progressRoot != nullptr);
    QVERIFY2(!progressRoot->property("visible").toBool(), "progress card stayed visible after dismissal");

    QQuickItem* pinButton = f.findObject(QStringLiteral("albumPinButton"))
        ? qobject_cast<QQuickItem*>(f.findObject(QStringLiteral("albumPinButton"))) : nullptr;
    QVERIFY(pinButton != nullptr);
    QCOMPARE(pinButton->property("text").toString(), QStringLiteral("↓ Download for Offline"));

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P9: active/paused downloads never offer dismissal (Go rejects them with not_terminal).
void TestM22Ui::activeDownloadIsNotDismissible()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));

    f.bridge.setOfflineScope(kAlbumKey, progressSnapshot(QStringLiteral("downloading"), 38,
                                                         QStringLiteral("4/12 • 38%"), 2000));
    f.waitSettled(40);
    QVERIFY(visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressText")) != nullptr);
    QVERIFY2(visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDismiss")) == nullptr,
             "active download must not expose the dismiss control");

    f.bridge.setOfflineScope(kAlbumKey, progressSnapshot(QStringLiteral("paused"), 38,
                                                         QStringLiteral("Paused • 4/12"), 3000));
    f.waitSettled(40);
    QVERIFY2(visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDismiss")) == nullptr,
             "paused download must not expose the dismiss control");
    QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.dismiss")), 0);

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P10: a running auto-cache job shows the cache badge (distinct copy from the pin card) and
// hides the warmup pill (§4.4 precedence).
void TestM22Ui::cacheBadgeDistinctFromPinHidesWarmup()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f, 3));

    QObject* albumViewObj = f.findObject(QStringLiteral("albumView"));
    QVERIFY(albumViewObj != nullptr);

    // Publish a warming snapshot so the pill would normally be visible.
    const QString warmupRequest = f.bridge.lastRequestIdFor(QStringLiteral("album.warmup"));
    QVERIFY(!warmupRequest.isEmpty());
    QVariantMap warmup;
    warmup.insert(QStringLiteral("accepted"), true);
    warmup.insert(QStringLiteral("client_token"),
                  albumViewObj->property("warmupClientToken").toString());
    warmup.insert(QStringLiteral("state"), QStringLiteral("warming"));
    warmup.insert(QStringLiteral("album_mbid"), kAlbumMbid);
    warmup.insert(QStringLiteral("target_tracks"), 3);
    warmup.insert(QStringLiteral("ready_tracks"), 1);
    warmup.insert(QStringLiteral("resolved_tracks"), 1);
    f.bridge.reply(warmupRequest, QStringLiteral("album.warmup"), warmup);
    f.waitSettled(30);
    QVERIFY2(visibleByName(f.window->contentItem(), QStringLiteral("albumWarmupPill")) != nullptr,
             "warmup pill did not show a warming snapshot");

    // AlbumView queries cache.album.status from applyAlbum(); answer with a running job.
    const QString cacheRequest = f.bridge.lastRequestIdFor(QStringLiteral("cache.album.status"));
    QVERIFY(!cacheRequest.isEmpty());
    QVariantMap cacheItem;
    cacheItem.insert(QStringLiteral("album_key"), kAlbumMbid);
    cacheItem.insert(QStringLiteral("state"), QStringLiteral("running"));
    cacheItem.insert(QStringLiteral("completed_tracks"), 4);
    cacheItem.insert(QStringLiteral("total_tracks"), 12);
    cacheItem.insert(QStringLiteral("origin"), QStringLiteral("history"));
    f.bridge.reply(cacheRequest, QStringLiteral("cache.album.status"),
                   QVariantMap{{QStringLiteral("items"), QVariantList{cacheItem}}});
    f.waitSettled(40);

    QQuickItem* badge = visibleByName(f.window->contentItem(), QStringLiteral("albumCacheBadge"));
    QVERIFY2(badge != nullptr, "auto-cache badge did not appear for a running job");
    QVERIFY2(hasText(badge, QStringLiteral("Caching album")),
             "auto-cache badge copy is missing the background-caching wording");
    QVERIFY2(visibleByName(f.window->contentItem(), QStringLiteral("albumWarmupPill")) == nullptr,
             "warmup pill stayed visible while auto-cache was running");

    // An in-flight pin owns the progress card; the cache badge is a separate surface with
    // different copy (§6.3 no layout jump, §4.4 truthful wording).
    QVariant ret;
    QVERIFY(QMetaObject::invokeMethod(f.window, "pinOffline", Q_RETURN_ARG(QVariant, ret),
                                      Q_ARG(QVariant, QStringLiteral("album")),
                                      Q_ARG(QVariant, kAlbumMbid),
                                      Q_ARG(QVariant, makeTracks(3))));
    f.waitSettled(30);

    QQuickItem* progressRoot = f.findObject(QStringLiteral("albumOfflineProgress"))
        ? qobject_cast<QQuickItem*>(f.findObject(QStringLiteral("albumOfflineProgress"))) : nullptr;
    QVERIFY(progressRoot != nullptr);
    QVERIFY(progressRoot->property("visible").toBool());
    QQuickItem* progressText = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressText"));
    QVERIFY(progressText != nullptr);
    QCOMPARE(progressText->property("text").toString(), QStringLiteral("Starting download…"));
    QVERIFY2(visibleByName(f.window->contentItem(), QStringLiteral("albumCacheBadge")) != nullptr,
             "auto-cache badge disappeared while a pin was merely starting");

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P11: keyboard activation of the card's terminal actions; Escape must not close the window.
void TestM22Ui::progressCardKeyboardActivation()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    f.bridge.setOfflineScope(kAlbumKey, progressSnapshot(QStringLiteral("done"), 100,
                                                         QStringLiteral("Downloaded • 12/12"), 2000));
    f.waitSettled(40);

    QQuickItem* dismiss = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDismiss"));
    QVERIFY(dismiss != nullptr);
    dismiss->forceActiveFocus();
    f.waitSettled(10);
    f.press(Qt::Key_Space);
    QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.dismiss")), 1);

    // Error card: Retry is reachable by focus and re-issues offline.pin.
    f.bridge.setOfflineScope(kAlbumKey, progressSnapshot(QStringLiteral("error"), -1,
                                                         QStringLiteral("Download failed"), 3000));
    f.waitSettled(40);
    QQuickItem* retry = visibleByName(f.window->contentItem(), QStringLiteral("offlineRetryButton"));
    QVERIFY(retry != nullptr);
    retry->forceActiveFocus();
    f.waitSettled(10);
    f.press(Qt::Key_Space);
    QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), 1);

    f.press(Qt::Key_Escape);
    QVERIFY2(f.window->isVisible(), "Escape closed the main window unexpectedly");

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P12: the compact done row's Downloads action navigates Main to the Downloads view.
void TestM22Ui::doneSummaryOpensDownloads()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    f.bridge.setOfflineScope(kAlbumKey, progressSnapshot(QStringLiteral("done"), 100,
                                                         QStringLiteral("Downloaded • 12/12"), 2000));
    f.waitSettled(40);

    QQuickItem* downloads = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressDownloads"));
    QVERIFY2(downloads != nullptr, "done card did not expose the Downloads action");
    QVERIFY(invokeClick(downloads));
    f.waitSettled(30);

    QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
             QStringLiteral("Downloads"));

    m16::verifyNoWarnings(f.harness.warnings);
}

// T-P13: a stale terminal snapshot must not shadow a fresh pin; the first new event takes over.
void TestM22Ui::reDownloadAfterDoneShowsStarting()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));

    // Previous run finished (updated_at_ms is in the past relative to the new pin).
    f.bridge.setOfflineScope(kAlbumKey, progressSnapshot(QStringLiteral("done"), 100,
                                                         QStringLiteral("Downloaded • 12/12"), 1000));
    f.waitSettled(40);

    QVariant ret;
    QVERIFY(QMetaObject::invokeMethod(f.window, "pinOffline", Q_RETURN_ARG(QVariant, ret),
                                      Q_ARG(QVariant, QStringLiteral("album")),
                                      Q_ARG(QVariant, kAlbumMbid),
                                      Q_ARG(QVariant, makeTracks(4))));
    f.waitSettled(30);

    QQuickItem* text = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressText"));
    QVERIFY2(text != nullptr, "progress card hidden for a fresh optimistic start");
    QCOMPARE(text->property("text").toString(), QStringLiteral("Starting download…"));

    // The first new progress snapshot is newer than started_at_ms and replaces the optimistic card.
    f.bridge.emitOfflineProgress(kAlbumKey, progressSnapshot(QStringLiteral("downloading"), 25,
                                                             QStringLiteral("1/4 • 25%"), nowMs() + 1000, 4));
    f.waitSettled(40);
    QVERIFY(!f.window->property("offlineStarting").toMap().contains(kAlbumKey));
    text = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressText"));
    QVERIFY(text != nullptr);
    QCOMPARE(text->property("text").toString(), QStringLiteral("1/4 • 25%"));

    m16::verifyNoWarnings(f.harness.warnings);
}

// R-P1: test_m12_ui drives AlbumView.offlineProgress through direct property injection (its
// binding is intentionally writable). That M12 behavior must keep passing untouched; this slot
// mirrors its assertions so a regression is caught by the M22 target as well.
void TestM22Ui::m12ProgressPropertyInjectionRegression()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));

    QObject* albumView = f.findObject(QStringLiteral("albumView"));
    QVERIFY(albumView != nullptr);

    QVariantMap progress;
    progress.insert(QStringLiteral("scope_key"), kAlbumKey);
    progress.insert(QStringLiteral("scope_state"), QStringLiteral("downloading"));
    progress.insert(QStringLiteral("progress_text"), QStringLiteral("4/12 • 38%"));
    progress.insert(QStringLiteral("percent"), 38);
    progress.insert(QStringLiteral("tracks"), QVariantList());
    albumView->setProperty("offlineProgress", progress);
    f.waitSettled(30);

    QQuickItem* pinButton = qobject_cast<QQuickItem*>(f.findObject(QStringLiteral("albumPinButton")));
    QVERIFY(pinButton != nullptr);
    QCOMPARE(pinButton->property("text").toString(), QStringLiteral("Cancel Download"));

    QQuickItem* text = visibleByName(f.window->contentItem(), QStringLiteral("offlineProgressText"));
    QVERIFY(text != nullptr);
    QCOMPARE(text->property("text").toString(), QStringLiteral("4/12 • 38%"));

    // Clearing the injected snapshot restores the normal header state.
    albumView->setProperty("offlineProgress", QVariant());
    f.waitSettled(20);
    QCOMPARE(pinButton->property("text").toString(), QStringLiteral("↓ Download for Offline"));

    m16::verifyNoWarnings(f.harness.warnings);
}

QTEST_MAIN(TestM22Ui)
#include "test_m22_ui.moc"
