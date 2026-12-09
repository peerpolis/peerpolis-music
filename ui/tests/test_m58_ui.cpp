// UI M58 — Album-scoped Debrid file selection.
//
// Covers the Choose Source cache submission: "current album" forwards the source's
// per-track candidate ids so the provider selects only this album, and the explicit
// "full discography" choice is the only path that asks for every audio file.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

namespace {

const QString kAlbumMbid = QStringLiteral("alb-m58");
const QString kAlbumTitle = QStringLiteral("Discography Pick");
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

bool openDialog(const m16::MainFixture& f)
{
    QObject* albumView = f.findObject(QStringLiteral("albumView"));
    if (albumView == nullptr) return false;
    if (!QMetaObject::invokeMethod(albumView, "chooseSource")) return false;
    f.waitSettled(40);
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    return dialog != nullptr && dialog->property("opened").toBool();
}

QString firstTrackKey(const m16::MainFixture& f)
{
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    if (dialog == nullptr) return {};
    const QVariantList tracks = dialog->property("tracks").toList();
    for (const QVariant& track : tracks) {
        const QVariantMap map = track.toMap();
        const QString key = map.value(QStringLiteral("track_key")).toString();
        if (!key.isEmpty()) return key;
    }
    return {};
}

// A discography source that resolved two album tracks, each with a candidate id.
QVariantMap m58Source(const QString& firstKey, bool discography = true)
{
    QVariantMap source;
    source.insert(QStringLiteral("source_id"), QStringLiteral("src_disc"));
    source.insert(QStringLiteral("source_key"), QStringLiteral("external:hash:") + kHash);
    source.insert(QStringLiteral("release_title"), QStringLiteral("Complete Discography [FLAC]"));
    source.insert(QStringLiteral("tier"), 4);
    source.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));
    source.insert(QStringLiteral("info_hash"), kHash);
    source.insert(QStringLiteral("seeders"), 12);
    source.insert(QStringLiteral("downloadable"), true);
    source.insert(QStringLiteral("is_discography"), discography);
    source.insert(QStringLiteral("audio_file_count"), 300);
    source.insert(QStringLiteral("debrid_status"), QStringLiteral("cached"));
    source.insert(QStringLiteral("debrid_provider_name"), QStringLiteral("Fake"));
    source.insert(QStringLiteral("debrid_provider_id"), QStringLiteral("p1"));
    source.insert(QStringLiteral("debrid_state_source"), QStringLiteral("provider"));
    source.insert(QStringLiteral("debrid_checked_at_unix_ms"), 1730000000000LL);

    QVariantMap candidates;
    candidates.insert(firstKey, QStringLiteral("cand-m58-a"));
    candidates.insert(QStringLiteral("track:other|second"), QStringLiteral("cand-m58-b"));
    source.insert(QStringLiteral("track_candidate_ids"), candidates);

    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), 2);
    coverage.insert(QStringLiteral("total_tracks"), 2);
    coverage.insert(QStringLiteral("percent"), 100);
    coverage.insert(QStringLiteral("complete"), true);
    source.insert(QStringLiteral("coverage"), coverage);
    return source;
}

QVariantMap m58Response(const QVariantMap& source)
{
    QVariantMap data;
    data.insert(QStringLiteral("session_id"), QStringLiteral("sess-m58"));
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

// Drives the M33 cache confirmation to the point where the submit is issued.
bool openCacheConfirm(m16::MainFixture& f)
{
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    if (dialog == nullptr) return false;
    const QVariantList sources = dialog->property("sources").toList();
    if (sources.isEmpty()) return false;
    if (!QMetaObject::invokeMethod(dialog, "openDebridConfirm", Q_ARG(QVariant, sources.first()))) {
        return false;
    }
    f.waitSettled(20);
    const QString settingsReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.settings"));
    const QString listReq = f.bridge.lastRequestIdFor(QStringLiteral("debrid.cloud.list"));
    if (settingsReq.isEmpty() || listReq.isEmpty()) return false;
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
    slotMap.insert(QStringLiteral("global_used"), 0);
    slotMap.insert(QStringLiteral("global_max"), 2);
    list.insert(QStringLiteral("slots"), slotMap);
    f.bridge.reply(listReq, QStringLiteral("debrid.cloud.list"), list);
    f.waitSettled(30);
    return visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirm")) != nullptr;
}

} // namespace

class TestM58Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    // "Current album" must forward the source's per-track candidate ids and never
    // ask for every audio file of the discography.
    void currentAlbumScopesCacheToCandidateIDs()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        const QString trackKey = firstTrackKey(f);
        QVERIFY(!trackKey.isEmpty());
        QVERIFY(replyResolve(f, m58Response(m58Source(trackKey))));
        QVERIFY(openCacheConfirm(f));

        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);
        QCOMPARE(dialog->property("downloadScope").toString(), QStringLiteral("current_album"));
        const QString confirmText =
            labelText(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmTracks")));
        QVERIFY2(confirmText.contains(QStringLiteral("caches this album only")), qPrintable(confirmText));

        QVERIFY(QMetaObject::invokeMethod(dialog, "startDebridCache"));
        f.waitSettled(20);

        const StubCoreBridge::Call* submit = f.bridge.lastCallFor(QStringLiteral("debrid.cloud.submit"));
        QVERIFY(submit != nullptr);
        const QVariantMap ids = submit->params.value(QStringLiteral("track_candidate_ids")).toMap();
        QCOMPARE(ids.size(), 2);
        QCOMPARE(ids.value(trackKey).toString(), QStringLiteral("cand-m58-a"));
        QVERIFY2(!submit->params.contains(QStringLiteral("cache_all")),
                 "current album must not ask for every audio file");
        QVERIFY(submit->params.value(QStringLiteral("tracks")).toList().size() >= 1);

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    // The full-discography choice is the only path that asks for every file, and it
    // says so explicitly.
    void fullDiscographyAsksForEveryFileExplicitly()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        const QString trackKey = firstTrackKey(f);
        QVERIFY(!trackKey.isEmpty());
        QVERIFY(replyResolve(f, m58Response(m58Source(trackKey))));
        QVERIFY(openCacheConfirm(f));

        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);
        QVERIFY(dialog->setProperty("downloadScope", QStringLiteral("full_discography")));
        f.waitSettled(20);
        const QString confirmText =
            labelText(visibleItem(f.window, QStringLiteral("albumSourcesDebridConfirmTracks")));
        QVERIFY2(confirmText.contains(QStringLiteral("caches the full discography")), qPrintable(confirmText));

        QVERIFY(QMetaObject::invokeMethod(dialog, "startDebridCache"));
        f.waitSettled(20);

        const StubCoreBridge::Call* submit = f.bridge.lastCallFor(QStringLiteral("debrid.cloud.submit"));
        QVERIFY(submit != nullptr);
        QCOMPARE(submit->params.value(QStringLiteral("cache_all")).toBool(), true);
        QVERIFY2(!submit->params.contains(QStringLiteral("track_candidate_ids")),
                 "full discography must not send an album scope");

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }
};

QTEST_MAIN(TestM58Ui)
#include "test_m58_ui.moc"
