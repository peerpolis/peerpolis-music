// UI M33 — Debrid-aware Album Sources.
//
// Covers the post-render state line (checking -> cached / not cached / unknown /
// rate limited / unavailable / cloud), the debrid progress merge, the 8 s
// watchdog, and the explicit cache-then-download confirmation.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QDateTime>
#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

namespace {

const QString kAlbumMbid = QStringLiteral("alb-ready");
const QString kAlbumTitle = QStringLiteral("Discovery");
const QString kHash = QString(40, QLatin1Char('a'));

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

bool openAlbum(m16::MainFixture& f)
{
    if (!f.init()) return false;
    if (!f.loadAlbum(kAlbumMbid, kAlbumTitle, 3)) return false;
    f.waitSettled(40);
    return f.findObject(QStringLiteral("albumSourcesDialog")) != nullptr;
}

bool openDialog(const m16::MainFixture& f)
{
    QObject* albumView = f.findObject(QStringLiteral("albumView"));
    if (albumView == nullptr) return false;
    if (!QMetaObject::invokeMethod(albumView, "chooseSource")) return false;
    f.waitSettled(40);
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    return dialog != nullptr && dialog->property("opened").toBool();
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

QVariantMap m33Source(const QString& status, const QString& reason = QString())
{
    QVariantMap source;
    source.insert(QStringLiteral("source_id"), QStringLiteral("src_ext"));
    source.insert(QStringLiteral("source_key"), QStringLiteral("external:hash:") + kHash);
    source.insert(QStringLiteral("release_title"), QStringLiteral("Album [FLAC]"));
    source.insert(QStringLiteral("tier"), 4);
    source.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));
    source.insert(QStringLiteral("info_hash"), kHash);
    source.insert(QStringLiteral("seeders"), 10);
    source.insert(QStringLiteral("downloadable"), status != QStringLiteral("not_cached"));
    source.insert(QStringLiteral("debrid_status"), status);
    if (!reason.isEmpty()) source.insert(QStringLiteral("debrid_check_reason"), reason);
    if (status == QStringLiteral("cached")) {
        source.insert(QStringLiteral("debrid_provider_name"), QStringLiteral("Fake"));
        source.insert(QStringLiteral("debrid_provider_id"), QStringLiteral("p1"));
        source.insert(QStringLiteral("debrid_state_source"), QStringLiteral("provider"));
        source.insert(QStringLiteral("debrid_checked_at_unix_ms"),
                      QDateTime::currentMSecsSinceEpoch());
    }
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), 1);
    coverage.insert(QStringLiteral("total_tracks"), 1);
    coverage.insert(QStringLiteral("percent"), 100);
    coverage.insert(QStringLiteral("complete"), true);
    source.insert(QStringLiteral("coverage"), coverage);
    return source;
}

QVariantMap m33Response(const QVariantMap& source)
{
    QVariantMap data;
    data.insert(QStringLiteral("session_id"), QStringLiteral("sess-m33"));
    data.insert(QStringLiteral("album_key"), QStringLiteral("mbid:") + kAlbumMbid);
    data.insert(QStringLiteral("state"), QStringLiteral("ready"));
    data.insert(QStringLiteral("complete"), true);
    data.insert(QStringLiteral("total_tracks"), 1);
    data.insert(QStringLiteral("expires_in_ms"), 1800000);
    data.insert(QStringLiteral("daemon_connected"), true);
    data.insert(QStringLiteral("external_providers_available"), 1);
    data.insert(QStringLiteral("external_included"), true);
    data.insert(QStringLiteral("debrid_enabled"), true);
    data.insert(QStringLiteral("debrid_providers_available"), 1);
    data.insert(QStringLiteral("sources"), QVariantList{source});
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

void emitDebridEvent(m16::MainFixture& f, const QString& token, const QVariantMap& row)
{
    QJsonObject payload;
    payload.insert(QStringLiteral("client_token"), token);
    payload.insert(QStringLiteral("seq"), 1);
    payload.insert(QStringLiteral("phase"), QStringLiteral("debrid"));
    payload.insert(QStringLiteral("sources"), QJsonArray{QJsonObject::fromVariantMap(row)});
    payload.insert(QStringLiteral("debrid_providers_done"), 1);
    payload.insert(QStringLiteral("debrid_providers_total"), 1);
    payload.insert(QStringLiteral("debrid_done"), true);
    f.bridge.emitCoreEvent(QStringLiteral("album.sources.progress"),
                           QString::fromUtf8(QJsonDocument(payload).toJson(QJsonDocument::Compact)));
    f.waitSettled(40);
}

QVariantMap invokeDebridState(const m16::MainFixture& f, const QVariant& source)
{
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVariant result;
    if (dialog == nullptr) return {};
    if (!QMetaObject::invokeMethod(dialog, "debridState", Q_RETURN_ARG(QVariant, result),
                                   Q_ARG(QVariant, source))) {
        return {};
    }
    return result.toMap();
}

} // namespace

class TestM33Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    // The state line is a pure function of the row: every state has explicit copy and
    // the legacy/empty values are unknown, never "not checked" or "not cached".
    void debridStateMatrix()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));

        auto expect = [&](const QVariantMap& source, const QString& text, const QString& detailPart) {
            const QVariantMap state = invokeDebridState(f, source);
            QVERIFY2(!state.isEmpty(), "debridState did not return an object");
            QCOMPARE(state.value(QStringLiteral("text")).toString(), text);
            const QString detail = state.value(QStringLiteral("detail")).toString();
            if (!detailPart.isEmpty()) {
                QVERIFY2(detail.contains(detailPart, Qt::CaseInsensitive),
                         qPrintable(QStringLiteral("detail %1 does not contain %2").arg(detail, detailPart)));
            }
            QVERIFY2(!state.value(QStringLiteral("text")).toString()
                          .contains(QStringLiteral("not checked"), Qt::CaseInsensitive),
                     "the legacy string must not survive");
        };

        QVariantMap checking = m33Source(QStringLiteral("checking"));
        expect(checking, QStringLiteral("Debrid: checking"), QStringLiteral("Checking whether"));

        QVariantMap cached = m33Source(QStringLiteral("cached"));
        expect(cached, QStringLiteral("Debrid: cached · Fake"), QStringLiteral("Checked"));

        QVariantMap mapping = m33Source(QStringLiteral("cached"));
        mapping.insert(QStringLiteral("debrid_state_source"), QStringLiteral("mapping"));
        expect(mapping, QStringLiteral("Debrid: cached · Fake"), QStringLiteral("earlier download"));

        QVariantMap cloudReady = m33Source(QStringLiteral("checking"));
        cloudReady.insert(QStringLiteral("debrid_cloud_status"), QStringLiteral("ready"));
        expect(cloudReady, QStringLiteral("Debrid: cached in cloud"), QStringLiteral("cloud job finished"));

        QVariantMap caching = m33Source(QStringLiteral("checking"));
        caching.insert(QStringLiteral("debrid_cloud_status"), QStringLiteral("downloading"));
        caching.insert(QStringLiteral("debrid_cloud_progress_pct"), 42);
        expect(caching, QStringLiteral("Debrid: caching 42%"), QStringLiteral("caching this release"));

        QVariantMap notCached = m33Source(QStringLiteral("not_cached"), QStringLiteral("all_negative"));
        expect(notCached, QStringLiteral("Debrid: not cached"), QStringLiteral("none of your Debrid providers"));

        QVariantMap unknown = m33Source(QStringLiteral("unknown"), QStringLiteral("no_answer"));
        expect(unknown, QStringLiteral("Debrid: unknown"), QStringLiteral("did not answer"));

        QVariantMap unchecked = m33Source(QStringLiteral("unchecked"));
        expect(unchecked, QStringLiteral("Debrid: unknown"), QStringLiteral("did not answer"));

        QVariantMap limited = m33Source(QStringLiteral("rate_limited"), QStringLiteral("rate_limited"));
        expect(limited, QStringLiteral("Debrid: rate limited"), QStringLiteral("slow down"));

        QVariantMap noProvider = m33Source(QStringLiteral("unavailable"), QStringLiteral("no_provider"));
        expect(noProvider, QStringLiteral("Debrid: unavailable"), QStringLiteral("Add a Debrid provider"));

        QVariantMap v2 = m33Source(QStringLiteral("unavailable"), QStringLiteral("v2_only"));
        expect(v2, QStringLiteral("Debrid: unavailable"), QStringLiteral("v2 info hash"));

        // An empty status (old response or a lost event) defaults to unknown.
        QVariantMap empty = m33Source(QString());
        expect(empty, QStringLiteral("Debrid: unknown"), QString());

        // Local/group rows never show a Debrid line.
        QVariantMap local = m33Source(QStringLiteral("cached"));
        local.insert(QStringLiteral("tier"), 2);
        QCOMPARE(invokeDebridState(f, local).value(QStringLiteral("text")).toString(), QString());

        m16::verifyNoWarnings(f.harness.warnings);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    void debridUpdateAfterFinalRows()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);
        const QString token = dialog->property("clientToken").toString();
        QVERIFY(!token.isEmpty());

        QVERIFY(replyResolve(f, m33Response(m33Source(QStringLiteral("checking")))));
        QQuickItem* debrid = visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_ext"));
        QVERIFY(debrid != nullptr);
        QCOMPARE(labelText(debrid), QStringLiteral("Debrid: checking"));
        const QString selected = dialog->property("selectedSourceId").toString();

        emitDebridEvent(f, token, m33Source(QStringLiteral("cached")));
        debrid = visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_ext"));
        QVERIFY(debrid != nullptr);
        QVERIFY2(labelText(debrid).contains(QStringLiteral("cached"), Qt::CaseInsensitive),
                 qPrintable(labelText(debrid)));
        QVERIFY2(!labelText(debrid).contains(QStringLiteral("checking"), Qt::CaseInsensitive),
                 qPrintable(labelText(debrid)));
        QCOMPARE(dialog->property("selectedSourceId").toString(), selected);

        QQuickItem* download = visibleItem(f.window, QStringLiteral("albumSourceDownload_src_ext"));
        QVERIFY(download != nullptr);
        QCOMPARE(download->property("text").toString(), QStringLiteral("Download via Debrid"));
        QVERIFY(download->property("enabled").toBool());

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    // The C-ABI queues the response and the event independently; an event that arrives
    // before the final list must be applied after it, not lost.
    void debridUpdateBeforeFinalIsHeld()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);
        const QString token = dialog->property("clientToken").toString();
        QVERIFY(!token.isEmpty());

        emitDebridEvent(f, token, m33Source(QStringLiteral("cached")));
        QVERIFY(replyResolve(f, m33Response(m33Source(QStringLiteral("checking")))));

        QQuickItem* debrid = visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_ext"));
        QVERIFY(debrid != nullptr);
        QVERIFY2(labelText(debrid).contains(QStringLiteral("cached"), Qt::CaseInsensitive),
                 qPrintable(labelText(debrid)));

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    void checkingRowDownloadsFromSwarm()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QVERIFY(replyResolve(f, m33Response(m33Source(QStringLiteral("checking")))));

        QQuickItem* download = visibleItem(f.window, QStringLiteral("albumSourceDownload_src_ext"));
        QVERIFY(download != nullptr);
        QVERIFY(download->property("enabled").toBool());
        QVERIFY2(!download->property("text").toString().contains(QStringLiteral("Debrid")),
                 qPrintable(download->property("text").toString()));

        m16::verifyNoWarnings(f.harness.warnings);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    void notCachedRequiresConfirmation()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);
        QVERIFY(replyResolve(f, m33Response(m33Source(QStringLiteral("not_cached"), QStringLiteral("all_negative")))));

        QQuickItem* download = visibleItem(f.window, QStringLiteral("albumSourceDownload_src_ext"));
        QVERIFY(download != nullptr);
        QVERIFY(!download->property("enabled").toBool());

        QQuickItem* cache = visibleItem(f.window, QStringLiteral("albumSourceCache_src_ext"));
        QVERIFY(cache != nullptr);
        QVERIFY(cache->property("visible").toBool());

        const QVariantList sources = dialog->property("sources").toList();
        QVERIFY(!sources.isEmpty());
        QVERIFY(QMetaObject::invokeMethod(dialog, "openDebridConfirm",
                                          Q_ARG(QVariant, sources.first())));
        f.waitSettled(20);

        // The confirmation reads the global policy and the client cache slots.
        const QString settingsReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.settings"));
        const QString listReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.list"));
        QVERIFY(!settingsReq.isEmpty());
        QVERIFY(!listReq.isEmpty());
        QVariantMap settings;
        settings.insert(QStringLiteral("auto_download_after_cache"), false);
        settings.insert(QStringLiteral("cache_candidates"), QVariantList{QVariantMap{
            {QStringLiteral("provider_id"), QStringLiteral("p1")},
            {QStringLiteral("name"), QStringLiteral("Fake Provider")},
            {QStringLiteral("enabled"), true},
            {QStringLiteral("capable"), true},
        }});
        f.bridge.reply(settingsReq, QStringLiteral("debrid.cloud.settings"), settings);
        QVariantMap list;
        QVariantMap slotMap;
        slotMap.insert(QStringLiteral("global_used"), 1);
        slotMap.insert(QStringLiteral("global_max"), 2);
        list.insert(QStringLiteral("slots"), slotMap);
        f.bridge.reply(listReq, QStringLiteral("debrid.cloud.list"), list);
        f.waitSettled(30);

        QQuickItem* panel = visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirm"));
        QVERIFY(panel != nullptr);
        QVERIFY2(labelText(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmProvider")))
                     .contains(QStringLiteral("Fake Provider")),
                 qPrintable(labelText(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmProvider")))));
        QVERIFY2(labelText(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmSlots")))
                     .contains(QStringLiteral("1 of 2")),
                 qPrintable(labelText(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmSlots")))));
        QVERIFY2(labelText(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmAuto")))
                     .contains(QStringLiteral("does not download")),
                 qPrintable(labelText(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmAuto")))));

        QVERIFY(QMetaObject::invokeMethod(dialog, "startDebridCache"));
        f.waitSettled(20);
        const StubCoreBridge::Call* submit = f.bridge.lastCallFor(QStringLiteral("debrid.cloud.submit"));
        QVERIFY(submit != nullptr);
        QCOMPARE(submit->params.value(QStringLiteral("auto_download_after_cache")).toBool(), false);
        QCOMPARE(submit->params.value(QStringLiteral("info_hash")).toString(), kHash);
        QCOMPARE(submit->params.value(QStringLiteral("provider_id")).toString(), QStringLiteral("p1"));
        QVERIFY(submit->params.value(QStringLiteral("tracks")).toList().size() >= 1);

        const QString submitReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.submit"));
        QVariantMap job;
        job.insert(QStringLiteral("job_id"), QStringLiteral("j1"));
        job.insert(QStringLiteral("status"), QStringLiteral("queued"));
        job.insert(QStringLiteral("progress_percent"), 0);
        QVariantMap reply;
        reply.insert(QStringLiteral("job"), job);
        reply.insert(QStringLiteral("deduplicated"), false);
        f.bridge.reply(submitReq, QStringLiteral("debrid.cloud.submit"), reply);
        f.waitSettled(50);

        // The dialog stays open and the row switches to the cloud caching state.
        QVERIFY(dialog->property("opened").toBool());
        QQuickItem* debrid = visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_ext"));
        QVERIFY(debrid != nullptr);
        QVERIFY2(labelText(debrid).contains(QStringLiteral("caching"), Qt::CaseInsensitive),
                 qPrintable(labelText(debrid)));
        QVERIFY(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirm")) == nullptr);

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    void confirmationHonorsAutoDownloadOn()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);
        QVERIFY(replyResolve(f, m33Response(m33Source(QStringLiteral("not_cached"), QStringLiteral("all_negative")))));
        const QVariantList sources = dialog->property("sources").toList();
        QVERIFY(QMetaObject::invokeMethod(dialog, "openDebridConfirm", Q_ARG(QVariant, sources.first())));
        f.waitSettled(20);

        const QString settingsReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.settings"));
        QVariantMap settings;
        settings.insert(QStringLiteral("auto_download_after_cache"), true);
        settings.insert(QStringLiteral("cache_candidates"), QVariantList{QVariantMap{
            {QStringLiteral("provider_id"), QStringLiteral("p1")},
            {QStringLiteral("name"), QStringLiteral("Fake Provider")},
            {QStringLiteral("enabled"), true},
            {QStringLiteral("capable"), true},
        }});
        f.bridge.reply(settingsReq, QStringLiteral("debrid.cloud.settings"), settings);
        f.waitSettled(30);

        QQuickItem* autoLabel = visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmAuto"));
        QVERIFY(autoLabel != nullptr);
        QVERIFY2(labelText(autoLabel).contains(QStringLiteral("downloads to this device")),
                 qPrintable(labelText(autoLabel)));

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    void watchdogFlipsCheckingToUnknown()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);
        QVERIFY(replyResolve(f, m33Response(m33Source(QStringLiteral("checking")))));
        QVERIFY(QMetaObject::invokeMethod(dialog, "debridWatchdogFired"));
        f.waitSettled(30);

        QQuickItem* debrid = visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_ext"));
        QVERIFY(debrid != nullptr);
        QCOMPARE(labelText(debrid), QStringLiteral("Debrid: unknown"));
        QQuickItem* download = visibleItem(f.window, QStringLiteral("albumSourceDownload_src_ext"));
        QVERIFY(download != nullptr);
        QVERIFY(download->property("enabled").toBool());

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }
};

QTEST_MAIN(TestM33Ui)
#include "test_m33_ui.moc"
