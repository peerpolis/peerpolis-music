// UI Milestone 92 offscreen tests: the dedicated footer "Download via Debrid"
// action across every Debrid-eligible v1 torrent state (cached, unknown,
// provider_unsupported), the pre-checked auto-download confirmation with
// session-scoped debrid.cloud.submit, the unambiguous BitTorrent relabel,
// and the truthful provider_unsupported copy.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QDateTime>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QtTest/QtTest>

namespace {

const QString kAlbumMbid = QStringLiteral("alb-m92");
const QString kAlbumTitle = QStringLiteral("Coração Vagabundo");
const QString kHash = QString(40, QLatin1Char('a'));
const QString kSession = QStringLiteral("sess-m92");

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

QQuickItem* visibleItem(QQuickWindow* window, const QString& name)
{
    QQuickItem* item = findVisualByName(window ? window->contentItem() : nullptr, name);
    return (item != nullptr && item->isVisible()) ? item : nullptr;
}

QString labelText(QQuickItem* item)
{
    return item != nullptr ? item->property("text").toString() : QString();
}

bool openAlbum(m16::MainFixture& f)
{
    if (!f.init()) return false;
    if (!f.loadAlbum(kAlbumMbid, kAlbumTitle, 3)) return false;
    f.waitSettled(40);
    return f.findObject(QStringLiteral("albumSourcesDialog")) != nullptr;
}

bool openDialog(m16::MainFixture& f)
{
    QObject* albumView = f.findObject(QStringLiteral("albumView"));
    if (albumView == nullptr) return false;
    if (!QMetaObject::invokeMethod(albumView, "chooseSource")) return false;
    f.waitSettled(40);
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    return dialog != nullptr && dialog->property("opened").toBool();
}

QVariantMap m92TorrentSource(const QString& id, const QString& status, const QString& reason = QString())
{
    QVariantMap source;
    source.insert(QStringLiteral("source_id"), id);
    source.insert(QStringLiteral("source_key"), QStringLiteral("external:hash:") + kHash);
    source.insert(QStringLiteral("release_title"), kAlbumTitle + QStringLiteral(" [FLAC]"));
    source.insert(QStringLiteral("tier"), 4);
    source.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));
    source.insert(QStringLiteral("info_hash"), kHash);
    source.insert(QStringLiteral("seeders"), 12);
    source.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    source.insert(QStringLiteral("inspect_state"), QStringLiteral("inspected"));
    source.insert(QStringLiteral("downloadable"), true);
    if (!status.isEmpty()) source.insert(QStringLiteral("debrid_status"), status);
    if (!reason.isEmpty()) source.insert(QStringLiteral("debrid_check_reason"), reason);
    if (status == QStringLiteral("cached")) {
        source.insert(QStringLiteral("debrid_provider_name"), QStringLiteral("Fake"));
        source.insert(QStringLiteral("debrid_provider_id"), QStringLiteral("p1"));
        source.insert(QStringLiteral("debrid_state_source"), QStringLiteral("provider"));
        source.insert(QStringLiteral("debrid_checked_at_unix_ms"), QDateTime::currentMSecsSinceEpoch());
    }
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), 3);
    coverage.insert(QStringLiteral("total_tracks"), 3);
    coverage.insert(QStringLiteral("percent"), 100);
    coverage.insert(QStringLiteral("complete"), true);
    source.insert(QStringLiteral("coverage"), coverage);
    return source;
}

QVariantMap m92UninspectedSource(const QString& id, const QString& status,
                                 const QString& reason = QString(), bool downloadable = false)
{
    QVariantMap source = m92TorrentSource(id, status, reason);
    source.insert(QStringLiteral("inspect_state"), QStringLiteral("uninspected"));
    source.insert(QStringLiteral("downloadable"), downloadable);
    source.insert(QStringLiteral("download_disabled_reason"),
                  QStringLiteral("File list not inspected yet. Click Inspect Files to check tracks."));
    source.insert(QStringLiteral("unmatched_count"), 3);
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), 0);
    coverage.insert(QStringLiteral("total_tracks"), 3);
    coverage.insert(QStringLiteral("percent"), 0);
    coverage.insert(QStringLiteral("complete"), false);
    coverage.insert(QStringLiteral("provisional"), true);
    source.insert(QStringLiteral("coverage"), coverage);
    return source;
}

QVariantMap m92NonTorrentSource(const QString& id, const QString& kind)
{
    QVariantMap source = m92TorrentSource(id, QString());
    source.insert(QStringLiteral("source_key"), QStringLiteral("external:") + kind + QStringLiteral(":x"));
    source.insert(QStringLiteral("info_hash"), QString());
    source.insert(QStringLiteral("delivery"), kind);
    if (kind == QStringLiteral("archive")) {
        source.insert(QStringLiteral("archive_identifier"), QStringLiteral("m92-item"));
        source.insert(QStringLiteral("provider_kind"), QStringLiteral("archive_org"));
    } else {
        source.insert(QStringLiteral("youtube_album_id"), QStringLiteral("MPREb_m92"));
        source.insert(QStringLiteral("provider_kind"), QStringLiteral("youtube_music"));
    }
    return source;
}

QVariantMap m92Response(const QVariantList& sources, bool debridEnabled = true)
{
    QVariantMap data;
    data.insert(QStringLiteral("session_id"), kSession);
    data.insert(QStringLiteral("album_key"), QStringLiteral("mbid:") + kAlbumMbid);
    data.insert(QStringLiteral("state"), QStringLiteral("ready"));
    data.insert(QStringLiteral("complete"), true);
    data.insert(QStringLiteral("total_tracks"), 3);
    data.insert(QStringLiteral("expires_in_ms"), 1800000);
    data.insert(QStringLiteral("daemon_connected"), true);
    data.insert(QStringLiteral("external_providers_available"), 1);
    data.insert(QStringLiteral("external_included"), true);
    data.insert(QStringLiteral("debrid_enabled"), debridEnabled);
    data.insert(QStringLiteral("debrid_providers_available"), debridEnabled ? 1 : 0);
    data.insert(QStringLiteral("sources"), sources);
    return data;
}

bool replyResolve(m16::MainFixture& f, const QVariantMap& data)
{
    const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    if (request.isEmpty()) return false;
    f.bridge.reply(request, QStringLiteral("album.sources.resolve"), data);
    f.waitSettled(50);
    return true;
}

void replyDebridSettings(m16::MainFixture& f, bool autoDownload)
{
    const QString settingsReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.settings"));
    QVariantMap settings;
    settings.insert(QStringLiteral("auto_download_after_cache"), autoDownload);
    settings.insert(QStringLiteral("cache_candidates"), QVariantList{QVariantMap{
        {QStringLiteral("provider_id"), QStringLiteral("p1")},
        {QStringLiteral("name"), QStringLiteral("Fake Provider")},
        {QStringLiteral("enabled"), true},
        {QStringLiteral("capable"), true},
    }});
    f.bridge.reply(settingsReq, QStringLiteral("debrid.cloud.settings"), settings);
    const QString listReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.list"));
    QVariantMap list;
    QVariantMap slotMap;
    slotMap.insert(QStringLiteral("global_used"), 0);
    slotMap.insert(QStringLiteral("global_max"), 2);
    list.insert(QStringLiteral("slots"), slotMap);
    f.bridge.reply(listReq, QStringLiteral("debrid.cloud.list"), list);
    f.waitSettled(30);
}

} // namespace

class TestM92Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    // Real-Debrid shape: a v1 torrent whose instant check never answered
    // (unknown or provider_unsupported). The footer Debrid action is visible,
    // opens the confirmation with auto-download pre-checked (even when the
    // global setting is off), and submits session-scoped parameters.
    void unknownRowDownloadsViaDebridThroughPrecheckedConfirm();

    // A cached release downloads immediately through the Debrid handoff, and
    // the primary footer action names BitTorrent explicitly on a seeded row.
    void cachedRowDownloadsImmediatelyAndSeededPrimaryIsBitTorrent();

    // YouTube Music, Internet Archive and Debrid-disabled surfaces hide the
    // footer Debrid action; a row already caching on Debrid disables it and
    // points at Transfers.
    void nonEligibleRowsHideOrDisableTheDebridAction();

    // Every new interactive control is HintRegistry v2 registered and
    // accessible.
    void hintRegistryEntriesCoverTheNewControls();

    // UI M92.1: uninspected releases resolve their track list provider-side
    // instead of dead-ending or claiming "0 of N tracks matched".
    void uninspectedRowShowsProviderResolutionCopyAndSubmits();

    // UI M92.1: a cached + uninspected row opens the confirmation instead of
    // silently no-op'ing, and the confirmation auto-downloads.
    void cachedUninspectedRowOpensConfirmInsteadOfNoOp();

    // UI M92.1: new backend error codes map to specific actionable copy and
    // single-file CUE/FLAC images are excluded from the Debrid action.
    void debridSubmitErrorCopyMapsNewErrorCodesAndSingleFileImageIsExcluded();
};

void TestM92Ui::unknownRowDownloadsViaDebridThroughPrecheckedConfirm()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    QVERIFY(openDialog(f));
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog != nullptr);

    QVariantMap unknown = m92TorrentSource(QStringLiteral("src_u"), QStringLiteral("unknown"));
    QVariantMap unsupported = m92TorrentSource(QStringLiteral("src_p"),
        QStringLiteral("unavailable"), QStringLiteral("provider_unsupported"));
    unsupported.insert(QStringLiteral("source_key"), QStringLiteral("external:hash:") + QString(40, QLatin1Char('b')));
    unsupported.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('b')));
    QVERIFY(replyResolve(f, m92Response(QVariantList{unknown, unsupported})));

    // Truthful copy for the Real-Debrid row.
    QCOMPARE(labelText(visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_p"))),
             QStringLiteral("Debrid: ready (no instant check)"));
    QCOMPARE(labelText(visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_u"))),
             QStringLiteral("Debrid: unknown"));

    // Both unknown and provider_unsupported rows keep the row cache affordance.
    QVERIFY(visibleItem(f.window, QStringLiteral("albumSourceCache_src_u")) != nullptr);
    QVERIFY(visibleItem(f.window, QStringLiteral("albumSourceCache_src_p")) != nullptr);

    // The footer Debrid action appears for the selected unknown row.
    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource",
                                      Q_ARG(QVariant, QStringLiteral("src_u"))));
    f.waitSettled(20);
    QQuickItem* debridBtn = visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid"));
    QVERIFY2(debridBtn != nullptr, "Download via Debrid footer button missing on an unknown row");
    QCOMPARE(debridBtn->property("text").toString(), QStringLiteral("Download via Debrid"));
    QVERIFY(debridBtn->property("enabled").toBool());

    QVERIFY(QMetaObject::invokeMethod(debridBtn, "clicked"));
    f.waitSettled(20);

    // The confirmation opened with auto-download pre-checked.
    QVERIFY(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirm")) != nullptr);
    QQuickItem* autoCheck = visibleItem(f.window, QStringLiteral("debridConfirmAutoCheck"));
    QVERIFY(autoCheck != nullptr);
    QCOMPARE(autoCheck->property("checked").toBool(), true);

    // The global policy is OFF: the pre-check from the intent must win.
    replyDebridSettings(f, false);
    autoCheck = visibleItem(f.window, QStringLiteral("debridConfirmAutoCheck"));
    QVERIFY(autoCheck != nullptr);
    QCOMPARE(autoCheck->property("checked").toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(dialog, "startDebridCache"));
    f.waitSettled(20);
    const StubCoreBridge::Call* submit = f.bridge.lastCallFor(QStringLiteral("debrid.cloud.submit"));
    QVERIFY2(submit != nullptr, "confirm did not submit debrid.cloud.submit");
    QCOMPARE(submit->params.value(QStringLiteral("source_session_id")).toString(), kSession);
    QCOMPARE(submit->params.value(QStringLiteral("album_source_id")).toString(), QStringLiteral("src_u"));
    QCOMPARE(submit->params.value(QStringLiteral("auto_download_after_cache")).toBool(), true);
    QCOMPARE(submit->params.value(QStringLiteral("info_hash")).toString(), kHash);
    QVERIFY(!submit->params.contains(QStringLiteral("cache_all")));

    // A queued job flips the row and the footer button into the caching state.
    const QString submitReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.submit"));
    QVariantMap job;
    job.insert(QStringLiteral("job_id"), QStringLiteral("j-m92"));
    job.insert(QStringLiteral("status"), QStringLiteral("queued"));
    job.insert(QStringLiteral("progress_percent"), 0);
    QVariantMap reply;
    reply.insert(QStringLiteral("job"), job);
    reply.insert(QStringLiteral("deduplicated"), false);
    f.bridge.reply(submitReq, QStringLiteral("debrid.cloud.submit"), reply);
    f.waitSettled(50);

    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource",
                                      Q_ARG(QVariant, QStringLiteral("src_u"))));
    f.waitSettled(20);
    QQuickItem* caching = visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid"));
    QVERIFY(caching != nullptr);
    QVERIFY2(caching->property("text").toString().contains(QStringLiteral("Caching on Debrid")),
              qPrintable(caching->property("text").toString()));
    QVERIFY(!caching->property("enabled").toBool());

    m16::verifyNoWarnings(f.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
    f.waitSettled(20);
}

void TestM92Ui::cachedRowDownloadsImmediatelyAndSeededPrimaryIsBitTorrent()
{
    // Cached release: the footer Debrid action downloads immediately through
    // the Debrid handoff (delivery_mode "debrid") and closes the dialog.
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);

        QVERIFY(replyResolve(f, m92Response(QVariantList{
            m92TorrentSource(QStringLiteral("src_c"), QStringLiteral("cached"))})));

        QQuickItem* debridBtn = visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid"));
        QVERIFY2(debridBtn != nullptr, "Download via Debrid footer button missing on a cached row");
        QVERIFY(debridBtn->property("enabled").toBool());
        QCOMPARE(debridBtn->property("text").toString(), QStringLiteral("Download via Debrid"));

        // The seeded primary action names BitTorrent explicitly; the Debrid
        // action says Debrid. No ambiguity between the adjacent buttons.
        QQuickItem* primary = visibleItem(f.window, QStringLiteral("albumSourcesDownloadSelected"));
        QVERIFY(primary != nullptr);
        QCOMPARE(primary->property("text").toString(), QStringLiteral("Download via BitTorrent"));

        QSignalSpy debridSpy(dialog, SIGNAL(downloadRequested(QString, QString, bool, QString, QString)));
        QVERIFY(QMetaObject::invokeMethod(debridBtn, "clicked"));
        f.waitSettled(30);
        QCOMPARE(debridSpy.count(), 1);
        const QList<QVariant> debridArgs = debridSpy.takeFirst();
        QCOMPARE(debridArgs.at(0).toString(), kSession);
        QCOMPARE(debridArgs.at(1).toString(), QStringLiteral("src_c"));
        QCOMPARE(debridArgs.at(4).toString(), QStringLiteral("debrid"));
        QVERIFY(!dialog->property("opened").toBool());

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    // The primary BitTorrent action forwards the torrent delivery mode.
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);

        QVERIFY(replyResolve(f, m92Response(QVariantList{
            m92TorrentSource(QStringLiteral("src_c"), QStringLiteral("cached"))})));

        QVariant mode;
        QVERIFY(QMetaObject::invokeMethod(dialog, "primaryDeliveryMode", Q_RETURN_ARG(QVariant, mode)));
        QCOMPARE(mode.toString(), QStringLiteral("torrent"));

        QQuickItem* primary = visibleItem(f.window, QStringLiteral("albumSourcesDownloadSelected"));
        QVERIFY(primary != nullptr);
        QVERIFY(primary->property("enabled").toBool());
        QSignalSpy torrentSpy(dialog, SIGNAL(downloadRequested(QString, QString, bool, QString, QString)));
        QVERIFY(QMetaObject::invokeMethod(primary, "clicked"));
        f.waitSettled(30);
        QCOMPARE(torrentSpy.count(), 1);
        QCOMPARE(torrentSpy.takeFirst().at(4).toString(), QStringLiteral("torrent"));

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }
}

void TestM92Ui::nonEligibleRowsHideOrDisableTheDebridAction()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    QVERIFY(openDialog(f));
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog != nullptr);

    QVariantList sources;
    sources.append(m92NonTorrentSource(QStringLiteral("src_yt"), QStringLiteral("youtube_music")));
    sources.append(m92NonTorrentSource(QStringLiteral("src_ar"), QStringLiteral("archive")));
    sources.append(m92TorrentSource(QStringLiteral("src_t"), QString()));
    QVERIFY(replyResolve(f, m92Response(sources)));

    // Debrid never applies to YouTube Music or Internet Archive rows.
    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource",
                                      Q_ARG(QVariant, QStringLiteral("src_yt"))));
    f.waitSettled(20);
    QVERIFY(visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid")) == nullptr);
    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource",
                                      Q_ARG(QVariant, QStringLiteral("src_ar"))));
    f.waitSettled(20);
    QVERIFY(visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid")) == nullptr);

    // A v1 torrent row shows the action again.
    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource",
                                      Q_ARG(QVariant, QStringLiteral("src_t"))));
    f.waitSettled(20);
    QVERIFY(visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid")) != nullptr);

    m16::verifyNoWarnings(f.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
    f.waitSettled(20);

    // With Debrid disabled the footer stays clean.
    m16::MainFixture f2;
    QVERIFY(openAlbum(f2));
    QVERIFY(openDialog(f2));
    QObject* dialog2 = f2.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog2 != nullptr);
    QVERIFY(replyResolve(f2, m92Response(QVariantList{
        m92TorrentSource(QStringLiteral("src_t"), QString())}, false)));
    QVERIFY(visibleItem(f2.window, QStringLiteral("albumSourcesDownloadDebrid")) == nullptr);

    m16::verifyNoWarnings(f2.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dialog2, "close"));
    f2.waitSettled(20);
}

void TestM92Ui::hintRegistryEntriesCoverTheNewControls()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    QVERIFY(openDialog(f));
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog != nullptr);

    const QVariantMap debridMeta = f.harness.call(QStringLiteral("HintRegistry"), QStringLiteral("meta"),
        QVariant(QStringLiteral("albumSourcesDownloadDebrid"))).toMap();
    QVERIFY2(!debridMeta.isEmpty(), "albumSourcesDownloadDebrid missing from HintRegistry");
    QCOMPARE(debridMeta.value(QStringLiteral("tooltip")).toString(), QStringLiteral("required"));
    QCOMPARE(debridMeta.value(QStringLiteral("accessible")).toString(), QStringLiteral("name+desc"));
    QCOMPARE(debridMeta.value(QStringLiteral("consequence")).toString(), QStringLiteral("network"));

    const QVariantMap autoMeta = f.harness.call(QStringLiteral("HintRegistry"), QStringLiteral("meta"),
        QVariant(QStringLiteral("debridConfirmAutoCheck"))).toMap();
    QVERIFY2(!autoMeta.isEmpty(), "debridConfirmAutoCheck missing from HintRegistry");
    QCOMPARE(autoMeta.value(QStringLiteral("tooltip")).toString(), QStringLiteral("required"));
    QCOMPARE(autoMeta.value(QStringLiteral("accessible")).toString(), QStringLiteral("name+desc"));

    QVERIFY(replyResolve(f, m92Response(QVariantList{
        m92TorrentSource(QStringLiteral("src_h"), QStringLiteral("unknown"))})));
    QQuickItem* debridBtn = visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid"));
    QVERIFY(debridBtn != nullptr);
    QVERIFY(debridBtn->property("enabled").toBool());

    m16::verifyNoWarnings(f.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
    f.waitSettled(20);
}

void TestM92Ui::uninspectedRowShowsProviderResolutionCopyAndSubmits()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    QVERIFY(openDialog(f));
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog != nullptr);

    QVERIFY(replyResolve(f, m92Response(QVariantList{
        m92UninspectedSource(QStringLiteral("src_un"), QStringLiteral("unknown"))})));

    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource",
                                      Q_ARG(QVariant, QStringLiteral("src_un"))));
    f.waitSettled(20);
    QQuickItem* debridBtn = visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid"));
    QVERIFY2(debridBtn != nullptr, "Download via Debrid footer button missing on an uninspected row");
    QVERIFY(debridBtn->property("enabled").toBool());

    QVERIFY(QMetaObject::invokeMethod(debridBtn, "clicked"));
    f.waitSettled(20);
    QVERIFY(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirm")) != nullptr);
    replyDebridSettings(f, false);

    QQuickItem* tracksLabel = visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmTracks"));
    QVERIFY(tracksLabel != nullptr);
    const QString tracksText = labelText(tracksLabel);
    QVERIFY2(tracksText.contains(QStringLiteral("Track list will be resolved via Fake Provider before caching")),
             qPrintable(tracksText));
    QVERIFY2(!tracksText.contains(QStringLiteral("0 of 3 tracks matched")), qPrintable(tracksText));

    QQuickItem* autoCheck = visibleItem(f.window, QStringLiteral("debridConfirmAutoCheck"));
    QVERIFY(autoCheck != nullptr);
    QCOMPARE(autoCheck->property("checked").toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(dialog, "startDebridCache"));
    f.waitSettled(20);
    const StubCoreBridge::Call* submit = f.bridge.lastCallFor(QStringLiteral("debrid.cloud.submit"));
    QVERIFY2(submit != nullptr, "uninspected confirm did not submit debrid.cloud.submit");
    QCOMPARE(submit->params.value(QStringLiteral("source_session_id")).toString(), kSession);
    QCOMPARE(submit->params.value(QStringLiteral("album_source_id")).toString(), QStringLiteral("src_un"));
    QCOMPARE(submit->params.value(QStringLiteral("auto_download_after_cache")).toBool(), true);
    QVERIFY(!submit->params.contains(QStringLiteral("cache_all")));

    m16::verifyNoWarnings(f.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
    f.waitSettled(20);
}

void TestM92Ui::cachedUninspectedRowOpensConfirmInsteadOfNoOp()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    QVERIFY(openDialog(f));
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog != nullptr);

    // Cached on Debrid, but the local file list was never inspected: the source
    // is not directly downloadable (canDownload false).
    QVERIFY(replyResolve(f, m92Response(QVariantList{
        m92UninspectedSource(QStringLiteral("src_cu"), QStringLiteral("cached"), QString(), false)})));

    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource",
                                      Q_ARG(QVariant, QStringLiteral("src_cu"))));
    f.waitSettled(20);
    QQuickItem* debridBtn = visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid"));
    QVERIFY2(debridBtn != nullptr, "Download via Debrid footer button missing on a cached uninspected row");
    QVERIFY(debridBtn->property("enabled").toBool());

    QSignalSpy downloadSpy(dialog, SIGNAL(downloadRequested(QString, QString, bool, QString, QString)));
    QVERIFY(QMetaObject::invokeMethod(debridBtn, "clicked"));
    f.waitSettled(20);

    // The click must not be a silent no-op: the confirmation opens instead, and
    // no immediate download request is emitted.
    QVERIFY2(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirm")) != nullptr,
             "cached uninspected row must open the Debrid confirmation");
    QVERIFY(dialog->property("opened").toBool());
    QCOMPARE(downloadSpy.count(), 0);

    replyDebridSettings(f, false);
    QQuickItem* autoCheck = visibleItem(f.window, QStringLiteral("debridConfirmAutoCheck"));
    QVERIFY(autoCheck != nullptr);
    QCOMPARE(autoCheck->property("checked").toBool(), true);
    QQuickItem* tracksLabel = visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmTracks"));
    QVERIFY(tracksLabel != nullptr);
    QVERIFY2(labelText(tracksLabel).contains(QStringLiteral("Track list will be resolved via")),
             qPrintable(labelText(tracksLabel)));

    m16::verifyNoWarnings(f.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
    f.waitSettled(20);
}

void TestM92Ui::debridSubmitErrorCopyMapsNewErrorCodesAndSingleFileImageIsExcluded()
{
    m16::MainFixture f;
    QVERIFY(openAlbum(f));
    QVERIFY(openDialog(f));
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog != nullptr);

    auto errorCopy = [&](const QString& code) {
        f.bridge.setLastErrorCode(code);
        QVariant result;
        if (!QMetaObject::invokeMethod(dialog, "debridSubmitErrorCopy", Q_RETURN_ARG(QVariant, result),
                                       Q_ARG(QVariant, QStringLiteral("raw error")))) {
            return QString();
        }
        return result.toString();
    };

    QCOMPARE(errorCopy(QStringLiteral("source_expired")),
             QStringLiteral("The source selection expired. Refresh the album sources and try again."));
    QCOMPARE(errorCopy(QStringLiteral("no_album_in_discography")),
             QStringLiteral("This discography does not contain this album's tracks. Pick another source or choose Full Discography."));
    QCOMPARE(errorCopy(QStringLiteral("single_file_image")),
             QStringLiteral("This release is a single-file album image (CUE/FLAC); individual tracks are not split."));

    // A single-file FLAC+CUE album image is excluded from the Debrid action.
    QVariantMap single = m92TorrentSource(QStringLiteral("src_single"), QString());
    single.insert(QStringLiteral("single_file_image"), true);
    single.insert(QStringLiteral("inspect_state"), QStringLiteral("inspected"));
    QVERIFY(replyResolve(f, m92Response(QVariantList{single})));
    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource",
                                      Q_ARG(QVariant, QStringLiteral("src_single"))));
    f.waitSettled(20);
    QVERIFY2(visibleItem(f.window, QStringLiteral("albumSourcesDownloadDebrid")) == nullptr,
             "single-file CUE/FLAC image must not expose Download via Debrid");

    m16::verifyNoWarnings(f.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
    f.waitSettled(20);
}

QTEST_MAIN(TestM92Ui)
#include "test_m92_ui.moc"
