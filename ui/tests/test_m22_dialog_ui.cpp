// UI Milestone 22 — Choose Source dialog state machine tests (plan §8.1).
//
// Covers T-D1..T-D15 plus T-C4/T-C6 from the M22 plan. Every slot mounts the real
// Main.qml against StubCoreBridge and drives the dialog through its public QML API;
// no test hits a provider or a network.

#include <QtTest/QtTest>
#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QVariantList>
#include <QVariantMap>

#include "test_keyboard_harness.h"

namespace {

const QString kAlbumMbid = QStringLiteral("alb-1");
const QString kAlbumTitle = QStringLiteral("Discovery");
const QString kArtist = QStringLiteral("Daft Punk");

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

bool itemVisible(QQuickWindow* window, const QString& name)
{
    if (window == nullptr) return false;
    QQuickItem* item = findVisualByName(window->contentItem(), name);
    return item != nullptr && item->isVisible();
}

QString itemText(QQuickWindow* window, const QString& name)
{
    QQuickItem* item = findVisualByName(window != nullptr ? window->contentItem() : nullptr, name);
    return item != nullptr ? item->property("text").toString() : QString();
}

QVariantList albumTracks(int count = 3)
{
    QVariantList tracks;
    for (int i = 1; i <= count; ++i) {
        tracks.append(m16::makeTrack(i, kAlbumMbid, kAlbumTitle));
    }
    return tracks;
}

QVariantMap albumSource(const QString& id,
                        const QString& title = QStringLiteral("Discovery [FLAC]"),
                        int matched = 3,
                        int total = 3,
                        bool downloadable = true)
{
    QVariantMap source;
    source.insert(QStringLiteral("source_id"), id);
    source.insert(QStringLiteral("rank"), 1);
    source.insert(QStringLiteral("release_title"), title);
    source.insert(QStringLiteral("tier"), 4);
    source.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));
    source.insert(QStringLiteral("provider_name"), QStringLiteral("Indexer"));
    source.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    source.insert(QStringLiteral("quality"), QStringLiteral("lossless"));
    source.insert(QStringLiteral("size_bytes"), 450000000);
    source.insert(QStringLiteral("seeders"), 42);
    source.insert(QStringLiteral("info_hash"), QString(40, QChar('a')));
    source.insert(QStringLiteral("downloadable"), downloadable);
    source.insert(QStringLiteral("requires_debrid_cache"), false);
    source.insert(QStringLiteral("debrid_status"), QStringLiteral("cached"));
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), matched);
    coverage.insert(QStringLiteral("total_tracks"), total);
    coverage.insert(QStringLiteral("percent"), total > 0 ? matched * 100 / total : 0);
    coverage.insert(QStringLiteral("complete"), matched == total);
    source.insert(QStringLiteral("coverage"), coverage);
    source.insert(QStringLiteral("unmatched_count"), total - matched);
    if (matched < total) {
        QVariantList unmatched;
        QVariantMap entry;
        entry.insert(QStringLiteral("track_key"), QStringLiteral("rec-3"));
        entry.insert(QStringLiteral("title"), QStringLiteral("Nightvision"));
        entry.insert(QStringLiteral("reason"), QStringLiteral("not_in_release"));
        unmatched.append(entry);
        source.insert(QStringLiteral("unmatched_tracks"), unmatched);
    }
    return source;
}

QVariantMap readyPayload(const QVariantList& sources)
{
    QVariantMap data;
    data.insert(QStringLiteral("session_id"), QStringLiteral("sess-1"));
    data.insert(QStringLiteral("expires_in_ms"), 1800000);
    data.insert(QStringLiteral("sources"), sources);
    return data;
}

bool openDialog(QObject* dialog, const QString& mbid, const QVariantList& tracks)
{
    return QMetaObject::invokeMethod(dialog, "openFor",
                                     Q_ARG(QVariant, mbid),
                                     Q_ARG(QVariant, kAlbumTitle),
                                     Q_ARG(QVariant, kArtist),
                                     Q_ARG(QVariant, tracks));
}

QString dialogState(QObject* dialog)
{
    return dialog ? dialog->property("dialogState").toString() : QString();
}

bool dialogLoading(QObject* dialog)
{
    return dialog ? dialog->property("loading").toBool() : true;
}

QVariantMap lastResolveParams(StubCoreBridge& bridge)
{
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("album.sources.resolve"));
    return call != nullptr ? call->params : QVariantMap();
}

int escapeBlockers(m16::MainFixture& fixture)
{
    QObject* focusContext = fixture.harness.singleton(QStringLiteral("FocusContext"));
    return focusContext != nullptr ? focusContext->property("escapeBlockers").toInt() : -1;
}

bool prepareDialog(m16::MainFixture& fixture, int trackCount, QObject** outDialog)
{
    if (!fixture.init()) return false;
    if (!fixture.loadAlbum(kAlbumMbid, kAlbumTitle, trackCount)) return false;
    fixture.waitSettled(40);
    *outDialog = fixture.findObject(QStringLiteral("albumSourcesDialog"));
    return *outDialog != nullptr;
}

} // namespace

class TestM22DialogUi : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    // T-D1: no connected core — explicit offline state, retryable copy, no request.
    void noConnectedCoreShowsOfflineState()
    {
        m16::MainFixture f;
        QVERIFY(f.init());
        f.bridge.setCoreConnected(false);
        QVariantMap routeParams;
        routeParams.insert(QStringLiteral("id"), kAlbumMbid);
        QVERIFY(f.navigateTo(QStringLiteral("Album"), routeParams));
        f.waitSettled(40);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY2(dialog != nullptr, "albumSourcesDialog not found");

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(40);
        QCOMPARE(dialogState(dialog), QStringLiteral("offline"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesOffline")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesRetry")));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 0);
        QVERIFY(dialog->property("errorText").toString().contains(QStringLiteral("not connected")));

        // Retry while disconnected must not issue a request.
        QVERIFY(QMetaObject::invokeMethod(dialog, "retry"));
        f.waitSettled(30);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 0);
        QCOMPARE(dialogState(dialog), QStringLiteral("offline"));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        QCOMPARE(escapeBlockers(f), 0);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D1 (strict): a dialog mounted without any coreBridge context property must
    // still open, settle offline, and never touch an undefined bridge.
    void dialogWithoutBridgeContextDoesNotRequest()
    {
        m16::Harness harness;
        QQuickWindow window;
        window.resize(900, 680);
        window.show();
        QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

        auto component = harness.comp(QStringLiteral("AlbumSourcesDialog"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QObject> dialog(component->create(harness.engine.rootContext()));
        QVERIFY(dialog != nullptr);
        dialog->setProperty("parent", QVariant::fromValue<QQuickItem*>(window.contentItem()));

        QVERIFY(openDialog(dialog.get(), kAlbumMbid, albumTracks()));
        QTest::qWait(60);
        QCOMPARE(dialogState(dialog.get()), QStringLiteral("offline"));
        QVERIFY(itemVisible(&window, QStringLiteral("albumSourcesOffline")));
        QVERIFY(itemVisible(&window, QStringLiteral("albumSourcesRetry")));
        QVERIFY(dialog->property("opened").toBool());
        QVERIFY(QMetaObject::invokeMethod(dialog.get(), "retry"));
        QTest::qWait(30);
        QCOMPARE(dialogState(dialog.get()), QStringLiteral("offline"));
        QVERIFY(QMetaObject::invokeMethod(dialog.get(), "close"));
        QTest::qWait(30);
        QVERIFY(!dialog->property("opened").toBool());
        m16::verifyNoWarnings(harness.warnings);
    }

    // T-D2: a stale spinner must be cleared on the next open.
    void stuckSpinnerResetOnReopen()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        const QString firstRequest = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVERIFY(!firstRequest.isEmpty());

        // Never reply: close while loading, disconnect, reopen, reconnect, retry.
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(30);
        QVERIFY(!dialog->property("opened").toBool());
        QVERIFY(!dialogLoading(dialog));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.cancel")), 1);

        f.bridge.setCoreConnected(false);
        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        QCOMPARE(dialogState(dialog), QStringLiteral("offline"));
        QVERIFY(!dialogLoading(dialog));
        QVERIFY(!itemVisible(f.window, QStringLiteral("albumSourcesLoading")));

        f.bridge.setCoreConnected(true);
        QVERIFY(QMetaObject::invokeMethod(dialog, "retry"));
        f.waitSettled(30);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        QVERIFY(dialogLoading(dialog));
        const QString secondRequest = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVERIFY(secondRequest != firstRequest);

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        QCOMPARE(escapeBlockers(f), 0);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D3: empty tracklist short-circuits before any resolve.
    void emptyTracklistShowsNoTracks()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));
        const int resolvesBefore = f.bridge.requestCount(QStringLiteral("album.sources.resolve"));

        QVERIFY(openDialog(dialog, kAlbumMbid, QVariantList()));
        f.waitSettled(40);
        QCOMPARE(dialogState(dialog), QStringLiteral("no_tracks"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesNoTracks")));
        QVERIFY(!itemVisible(f.window, QStringLiteral("albumSourcesRetry")));
        QVERIFY(itemText(f.window, QStringLiteral("albumSourcesNoTracks"))
                    .contains(QStringLiteral("no tracklist")));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), resolvesBefore);

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D4: resolve failure maps to the error state; Retry forces a refresh and the
    // 3 s cooldown suppresses an immediate second retry.
    void resolveErrorRetryUsesForceRefresh()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        const QString firstRequest = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVERIFY(!firstRequest.isEmpty());
        const QString firstToken = lastResolveParams(f.bridge).value(QStringLiteral("client_token")).toString();
        QVERIFY(!firstToken.isEmpty());

        f.bridge.failWithCode(firstRequest, QStringLiteral("album.sources.resolve"),
                              QStringLiteral("Could not resolve album sources."),
                              QStringLiteral("album_sources_failed"));
        f.waitSettled(40);
        QCOMPARE(dialogState(dialog), QStringLiteral("error"));
        QCOMPARE(dialog->property("errorCode").toString(), QStringLiteral("album_sources_failed"));
        QVERIFY(dialog->property("errorText").toString().contains(QStringLiteral("Could not check album sources")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesError")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesRetry")));

        QVERIFY(QMetaObject::invokeMethod(dialog, "retry"));
        f.waitSettled(40);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 2);
        const QVariantMap retryParams = lastResolveParams(f.bridge);
        QCOMPARE(retryParams.value(QStringLiteral("force_refresh")).toBool(), true);
        QVERIFY(retryParams.value(QStringLiteral("client_token")).toString() != firstToken);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.cancel")), 1);

        // Fail again and retry immediately: the cooldown blocks the second request.
        const QString secondRequest = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.failWithCode(secondRequest, QStringLiteral("album.sources.resolve"),
                              QStringLiteral("Could not resolve album sources."),
                              QStringLiteral("album_sources_failed"));
        f.waitSettled(40);
        QCOMPARE(dialogState(dialog), QStringLiteral("error"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "retry"));
        f.waitSettled(30);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 2);

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D5: OK-empty is a neutral state, not an error.
    void emptySuccessShowsEmptyState()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVariantMap data;
        data.insert(QStringLiteral("state"), QStringLiteral("empty"));
        data.insert(QStringLiteral("sources"), QVariantList());
        data.insert(QStringLiteral("session_id"), QString());
        data.insert(QStringLiteral("expires_in_ms"), 0);
        QVariantMap budget;
        budget.insert(QStringLiteral("provider_queries_used"), 8);
        budget.insert(QStringLiteral("limit"), 8);
        data.insert(QStringLiteral("query_budget"), budget);
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"), data);
        f.waitSettled(50);

        QCOMPARE(dialogState(dialog), QStringLiteral("empty"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesEmpty")));
        QVERIFY(itemText(f.window, QStringLiteral("albumSourcesEmpty"))
                    .contains(QStringLiteral("No release covers this album yet.")));
        QVERIFY(!itemVisible(f.window, QStringLiteral("albumSourcesError")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesRetry")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesBudget")));
        QVERIFY(itemText(f.window, QStringLiteral("albumSourcesBudget")).contains(QStringLiteral("8/8")));
        QVERIFY(!itemVisible(f.window, QStringLiteral("albumSourcesLoading")));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D6: loading is explicit, shows the spinner block and disables mutations.
    void loadingStateDisablesControlsAndShowsElapsed()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        QVERIFY(dialogLoading(dialog));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesLoading")));

        QObject* external = f.findObject(QStringLiteral("albumSourcesExternal"));
        QObject* refresh = f.findObject(QStringLiteral("albumSourcesRefresh"));
        QVERIFY(external != nullptr);
        QVERIFY(refresh != nullptr);
        QCOMPARE(external->property("enabled").toBool(), false);
        QCOMPARE(refresh->property("enabled").toBool(), false);

        // The slow-resolve hint appears once the 8 s budget is exceeded (the timer
        // increments resolveElapsedMs; the test drives the property directly).
        dialog->setProperty("resolveElapsedMs", 9000);
        f.waitSettled(20);
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesElapsed")));

        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) }));
        f.waitSettled(50);
        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QVERIFY(!itemVisible(f.window, QStringLiteral("albumSourcesLoading")));
        QCOMPARE(external->property("enabled").toBool(), true);
        QCOMPARE(refresh->property("enabled").toBool(), true);

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D7: a reply for a previous open must never paint the new album.
    void staleReplyFromPreviousOpenIgnored()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        const QString firstRequest = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVERIFY(!firstRequest.isEmpty());

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(30);
        f.bridge.setCoreConnected(false);
        QVERIFY(openDialog(dialog, QStringLiteral("alb-2"), albumTracks()));
        f.waitSettled(30);
        QCOMPARE(dialogState(dialog), QStringLiteral("offline"));

        f.bridge.setCoreConnected(true);
        f.bridge.reply(firstRequest, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_A")) }));
        f.waitSettled(50);
        QCOMPARE(dialogState(dialog), QStringLiteral("offline"));
        QCOMPARE(dialog->property("sessionId").toString(), QString());
        QVERIFY(!itemVisible(f.window, QStringLiteral("sourceRow_src_A")));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D8 + T-C6: local albums never resolve and never show background cache badges.
    void localAlbumSkipsResolve()
    {
        m16::MainFixture f;
        QVERIFY(f.init());
        QVariantMap routeParams;
        routeParams.insert(QStringLiteral("id"), QStringLiteral("local:album:Daft Punk:Discovery"));
        QVERIFY(f.navigateTo(QStringLiteral("Album"), routeParams));
        f.waitSettled(40);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY2(dialog != nullptr, "albumSourcesDialog not found");

        QVariantMap cacheStatus;
        cacheStatus.insert(QStringLiteral("state"), QStringLiteral("running"));
        cacheStatus.insert(QStringLiteral("completed_tracks"), 4);
        cacheStatus.insert(QStringLiteral("total_tracks"), 12);
        dialog->setProperty("cacheStatus", cacheStatus);

        const int resolvesBefore = f.bridge.requestCount(QStringLiteral("album.sources.resolve"));
        QVERIFY(openDialog(dialog, QStringLiteral("local:album:Daft Punk:Discovery"), albumTracks()));
        f.waitSettled(40);
        QCOMPARE(dialogState(dialog), QStringLiteral("local_album"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesLocal")));
        QVERIFY(itemText(f.window, QStringLiteral("albumSourcesLocal"))
                    .contains(QStringLiteral("local file tags")));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), resolvesBefore);
        QVERIFY(!itemVisible(f.window, QStringLiteral("albumSourcesCacheBadge")));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D9: daemon offline forces local-only resolution and a visible banner.
    void daemonOfflineForcesLocalOnlyRequest()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));
        f.bridge.setDaemonConnected(false);
        f.waitSettled(30);

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(40);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesOfflineBanner")));
        QObject* external = f.findObject(QStringLiteral("albumSourcesExternal"));
        QVERIFY(external != nullptr);
        QCOMPARE(external->property("enabled").toBool(), false);
        const QVariantMap params = lastResolveParams(f.bridge);
        QCOMPARE(params.value(QStringLiteral("include_external")).toBool(), false);

        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) }));
        f.waitSettled(50);
        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesOfflineBanner")));
        QVERIFY(itemVisible(f.window, QStringLiteral("sourceRow_src_1")));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D10: budget, warnings and provider errors are rendered (ready state).
    void budgetWarningsAndProviderErrors()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVariantMap data = readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) });
        QVariantMap budget;
        budget.insert(QStringLiteral("provider_queries_used"), 8);
        budget.insert(QStringLiteral("limit"), 8);
        data.insert(QStringLiteral("query_budget"), budget);
        data.insert(QStringLiteral("warnings"), QVariantList{ QStringLiteral("Indexer timed out") });
        QVariantMap providerError;
        providerError.insert(QStringLiteral("provider_name"), QStringLiteral("Indexer"));
        providerError.insert(QStringLiteral("error"), QStringLiteral("timeout"));
        data.insert(QStringLiteral("provider_errors"), QVariantList{ providerError });
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"), data);
        f.waitSettled(50);

        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QVERIFY(itemVisible(f.window, QStringLiteral("sourceRow_src_1")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesBudget")));
        QVERIFY(itemText(f.window, QStringLiteral("albumSourcesBudget")).contains(QStringLiteral("8/8")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesWarnings")));
        QVERIFY(itemText(f.window, QStringLiteral("albumSourcesWarnings"))
                    .contains(QStringLiteral("providers were unavailable"), Qt::CaseInsensitive));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D11: cached results are labelled and still render the source list.
    void cachedResultShowsChip()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVariantMap data = readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) });
        data.insert(QStringLiteral("cached"), true);
        data.insert(QStringLiteral("expires_in_ms"), 60000);
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"), data);
        f.waitSettled(50);

        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesCachedChip")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesExpiry")));
        QVERIFY(itemVisible(f.window, QStringLiteral("sourceRow_src_1")));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // M22b: pinned/downloading are read-only REFERENCE views of the real source
    // list, not list-less shortcut states (plan D3).
    void referenceModesResolveAndListSources()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVariantMap progress;
        progress.insert(QStringLiteral("scope_state"), QStringLiteral("downloading"));
        progress.insert(QStringLiteral("completed_tracks"), 4);
        progress.insert(QStringLiteral("total_tracks"), 12);
        progress.insert(QStringLiteral("percent"), 38);
        QVariantList progressTracks;
        QVariantMap progressTrack;
        progressTrack.insert(QStringLiteral("track_key"), QStringLiteral("rec-1"));
        progressTrack.insert(QStringLiteral("title"), QStringLiteral("Track 1"));
        progressTrack.insert(QStringLiteral("status"), QStringLiteral("downloading"));
        progressTrack.insert(QStringLiteral("percent"), 42);
        progressTrack.insert(QStringLiteral("source_label"), QStringLiteral("Indexer"));
        progressTrack.insert(QStringLiteral("source_tier"), 4);
        progressTracks.append(progressTrack);
        progress.insert(QStringLiteral("tracks"), progressTracks);
        dialog->setProperty("downloadProgress", progress);
        dialog->setProperty("albumDownloadActive", true);

        const int resolvesBefore = f.bridge.requestCount(QStringLiteral("album.sources.resolve"));
        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(40);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), resolvesBefore + 1);
        QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")),
                                                  albumSource(QStringLiteral("src_2")) }));
        f.waitSettled(60);
        QCOMPARE(dialogState(dialog), QStringLiteral("reference_downloading"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesReferenceBanner")));
        QVERIFY(itemVisible(f.window, QStringLiteral("sourceRow_src_1")));
        QQuickItem* downloadBtn = findVisualByName(f.window->contentItem(),
                                                   QStringLiteral("albumSourceDownload_src_1"));
        QVERIFY(downloadBtn != nullptr);
        QVERIFY2(!downloadBtn->isEnabled(), "reference mode must disable download actions");
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesOpenDownloads")));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), 0);

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(30);

        dialog->setProperty("albumDownloadActive", false);
        dialog->setProperty("albumPinned", true);
        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(40);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) }));
        f.waitSettled(60);
        QCOMPARE(dialogState(dialog), QStringLiteral("reference_pinned"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesReferenceBanner")));
        QVERIFY(itemVisible(f.window, QStringLiteral("sourceRow_src_1")));
        QQuickItem* pinnedDownload = findVisualByName(f.window->contentItem(),
                                                      QStringLiteral("albumSourceDownload_src_1"));
        QVERIFY(pinnedDownload != nullptr && !pinnedDownload->isEnabled());
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesOpenDownloads")));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), 0);

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D12: initial focus lands on the first Download button; the standard
    // Qt Quick Controls activation key (Space) triggers it, and Escape closes the
    // dialog without leaving an escape blocker behind.
    void keyboardFocusAndEscape()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) }));
        f.waitSettled(80);
        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QVERIFY(escapeBlockers(f) > 0);
        QTRY_COMPARE_WITH_TIMEOUT(f.activeFocusName(),
                                  QStringLiteral("albumSourceDownload_src_1"), 1500);

        // Qt Quick Controls AbstractButton activates on Space (Return/Enter are
        // not handled by the control unless it is a default/dialog button).
        QTest::keyClick(f.window, Qt::Key_Space);
        f.waitSettled(60);
        QVERIFY(f.bridge.lastCallFor(QStringLiteral("offline.pin")) != nullptr);
        QVERIFY(!dialog->property("opened").toBool());
        QCOMPARE(escapeBlockers(f), 0);

        // Escape closes a reopened dialog.
        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) }));
        f.waitSettled(80);
        QTest::keyClick(f.window, Qt::Key_Escape);
        f.waitSettled(60);
        QVERIFY(!dialog->property("opened").toBool());
        QCOMPARE(escapeBlockers(f), 0);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D13: the external toggle cannot race a resolve; after ready it cancels the
    // previous token before issuing a new resolve with the new include_external.
    void externalToggleRace()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        QObject* external = f.findObject(QStringLiteral("albumSourcesExternal"));
        QVERIFY(external != nullptr);
        QCOMPARE(external->property("enabled").toBool(), false);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 1);
        QMetaObject::invokeMethod(external, "click");
        f.waitSettled(30);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 1);

        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) }));
        f.waitSettled(50);
        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QCOMPARE(external->property("enabled").toBool(), true);
        QCOMPARE(external->property("checked").toBool(), true);

        QVERIFY(QMetaObject::invokeMethod(external, "click"));
        f.waitSettled(50);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.cancel")), 1);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 2);
        const QVariantMap params = lastResolveParams(f.bridge);
        QCOMPARE(params.value(QStringLiteral("include_external")).toBool(), false);
        QCOMPARE(params.value(QStringLiteral("force_refresh")).toBool(), false);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D14: Refresh ignores the loading state, then cancels the previous token,
    // clears stale sources/session and issues exactly one forced resolve.
    void refreshCancelsInflightAndKeepsRows()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "refresh"));
        f.waitSettled(30);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 1);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.cancel")), 0);

        QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) }));
        f.waitSettled(50);
        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        const QString firstToken = lastResolveParams(f.bridge).value(QStringLiteral("client_token")).toString();

        QVERIFY(QMetaObject::invokeMethod(dialog, "refresh"));
        f.waitSettled(50);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.resolve")), 2);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("album.sources.cancel")), 1);
        const QVariantMap refreshParams = lastResolveParams(f.bridge);
        QCOMPARE(refreshParams.value(QStringLiteral("force_refresh")).toBool(), true);
        QVERIFY(refreshParams.value(QStringLiteral("client_token")).toString() != firstToken);
        QCOMPARE(dialogState(dialog), QStringLiteral("loading"));
        // UI Milestone 60: refresh recomputes without discarding visible rows.
        QCOMPARE(dialog->property("sessionId").toString(), QStringLiteral("sess-1"));
        QCOMPARE(dialog->property("selectedSourceId").toString(), QStringLiteral("src_1"));
        QCOMPARE(dialog->property("refreshing").toBool(), true);
        QVERIFY(itemVisible(f.window, QStringLiteral("sourceRow_src_1")));

        request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.failWithCode(request, QStringLiteral("album.sources.resolve"),
                              QStringLiteral("Could not prepare the source list."),
                              QStringLiteral("session_error"));
        f.waitSettled(40);
        // A failed refresh restores the previous list with a warning.
        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QCOMPARE(dialog->property("sources").toList().size(), 1);
        QVERIFY(itemVisible(f.window, QStringLiteral("sourceRow_src_1")));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-D15: at a small window the footer stays inside the popup (plan §6.1).
    void smallWindowKeepsFooterReachable()
    {
        m16::MainFixture f;
        QVERIFY(f.init());
        f.window->setMinimumWidth(0);
        f.window->setMinimumHeight(0);
        f.window->resize(640, 480);
        f.waitSettled(100);
        QTRY_VERIFY_WITH_TIMEOUT(f.window->height() < 620, 1500);

        QVERIFY(f.loadAlbum(kAlbumMbid, kAlbumTitle, 3));
        f.waitSettled(40);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY2(dialog != nullptr, "albumSourcesDialog not found");

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QString longError = QStringLiteral("Could not check album sources. Check your connection and try again. ");
        longError += QString(160, QLatin1Char('x'));
        f.bridge.failWithCode(request, QStringLiteral("album.sources.resolve"), longError,
                              QStringLiteral("album_sources_failed"));
        f.waitSettled(80);
        QCOMPARE(dialogState(dialog), QStringLiteral("error"));
        QVERIFY(dialog->property("opened").toBool());
        QVERIFY(dialog->property("height").toReal() <= f.window->height() + 1.0);

        QQuickItem* closeItem = findVisualByName(f.window->contentItem(), QStringLiteral("albumSourcesClose"));
        QQuickItem* downloadItem = findVisualByName(f.window->contentItem(),
                                                    QStringLiteral("albumSourcesDownloadSelected"));
        QVERIFY(closeItem != nullptr);
        QVERIFY(downloadItem != nullptr);
        QVERIFY(closeItem->isVisible());
        QVERIFY(downloadItem->isVisible());
        const QPointF closeBottom = closeItem->mapToItem(f.window->contentItem(),
                                                        QPointF(0, closeItem->height()));
        QVERIFY2(closeBottom.y() <= f.window->height() + 1.0,
                 qPrintable(QStringLiteral("footer clipped: bottom=%1 window=%2")
                                .arg(closeBottom.y())
                                .arg(f.window->height())));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // T-C4: the dialog mirrors the album badge row (warmup + auto-cache + pin chip).
    void dialogBadgesVisible()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVariantMap warmup;
        warmup.insert(QStringLiteral("state"), QStringLiteral("ready"));
        warmup.insert(QStringLiteral("ready_tracks"), 3);
        warmup.insert(QStringLiteral("resolved_tracks"), 3);
        warmup.insert(QStringLiteral("target_tracks"), 3);
        dialog->setProperty("warmup", warmup);

        QVariantMap cacheStatus;
        cacheStatus.insert(QStringLiteral("state"), QStringLiteral("running"));
        cacheStatus.insert(QStringLiteral("completed_tracks"), 4);
        cacheStatus.insert(QStringLiteral("total_tracks"), 12);
        cacheStatus.insert(QStringLiteral("origin"), QStringLiteral("auto"));
        dialog->setProperty("cacheStatus", cacheStatus);

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ albumSource(QStringLiteral("src_1")) }));
        f.waitSettled(60);

        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesWarmupPill")));
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesCacheBadge")));

        QQuickItem* warmupPill = findVisualByName(f.window->contentItem(),
                                                  QStringLiteral("albumSourcesWarmupPill"));
        QQuickItem* cacheBadge = findVisualByName(f.window->contentItem(),
                                                  QStringLiteral("albumSourcesCacheBadge"));
        QVERIFY(warmupPill != nullptr);
        QVERIFY(cacheBadge != nullptr);
        QCOMPARE(cacheBadge->property("state").toString(), QStringLiteral("running"));
        QCOMPARE(cacheBadge->property("completedTracks").toInt(), 4);
        QCOMPARE(cacheBadge->property("totalTracks").toInt(), 12);
        QCOMPARE(cacheBadge->property("origin").toString(), QStringLiteral("auto"));
        const QString warmupLabel = warmupPill->property("label").toString();
        const QString cacheLabel = cacheBadge->property("label").toString();
        QVERIFY(!warmupLabel.isEmpty());
        QVERIFY(!cacheLabel.isEmpty());
        QVERIFY(warmupLabel != cacheLabel);

        dialog->setProperty("albumPinned", true);
        f.waitSettled(30);
        QVERIFY(itemVisible(f.window, QStringLiteral("albumSourcesPinChip")));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // UI M43: album source rows show codec, bitrate, sample rate, and bit depth,
    // distinguishing unprobed title hints from probed file/stream telemetry.
    void albumSourcesQualityTelemetryAndHintLabel()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(prepareDialog(f, 3, &dialog));

        QVariantMap probedSource = albumSource(QStringLiteral("src_probed"));
        probedSource.insert(QStringLiteral("tier"), 1);
        probedSource.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
        probedSource.insert(QStringLiteral("bitrate_kbps"), 1411);
        probedSource.insert(QStringLiteral("sample_rate_hz"), 44100);
        probedSource.insert(QStringLiteral("bit_depth"), 16);
        probedSource.insert(QStringLiteral("quality_probed"), true);
        probedSource.insert(QStringLiteral("quality"), QString());

        QVariantMap hintSource = albumSource(QStringLiteral("src_hint"));
        hintSource.insert(QStringLiteral("rank"), 2);
        hintSource.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
        hintSource.insert(QStringLiteral("bitrate_kbps"), 2800);
        hintSource.insert(QStringLiteral("sample_rate_hz"), 96000);
        hintSource.insert(QStringLiteral("bit_depth"), 24);
        hintSource.insert(QStringLiteral("quality_probed"), false);
        hintSource.insert(QStringLiteral("quality"), QString());

        QVERIFY(openDialog(dialog, kAlbumMbid, albumTracks()));
        f.waitSettled(30);
        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"),
                       readyPayload(QVariantList{ probedSource, hintSource }));
        f.waitSettled(60);

        QCOMPARE(dialogState(dialog), QStringLiteral("ready"));
        QQuickItem* list = findVisualByName(f.window->contentItem(), QStringLiteral("albumSourcesList"));
        QVERIFY(list != nullptr);

        QStringList rendered;
        QList<QQuickItem*> queue{list};
        while (!queue.isEmpty()) {
            QQuickItem* cur = queue.takeFirst();
            const QVariant textVar = cur->property("text");
            if (textVar.isValid() && !textVar.toString().isEmpty()) {
                rendered.append(textVar.toString());
            }
            queue.append(cur->childItems());
        }
        const QString joined = rendered.join(QStringLiteral("\n"));
        QVERIFY2(joined.contains(QStringLiteral("FLAC \u2022 1411 kbps \u2022 44.1 kHz \u2022 16-bit")),
                 qPrintable(joined));
        QVERIFY2(joined.contains(QStringLiteral("FLAC \u2022 2800 kbps \u2022 96 kHz \u2022 24-bit (hint)")),
                 qPrintable(joined));

        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
        m16::verifyNoWarnings(f.harness.warnings);
    }
};

QTEST_MAIN(TestM22DialogUi)
#include "test_m22_dialog_ui.moc"
