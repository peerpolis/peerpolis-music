#include <QtTest/QtTest>
#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickWindow>

#include "test_keyboard_harness.h"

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

QVariantMap m20Source(const QString& id, const QString& title, int matched, int total, bool downloadable = true)
{
    QVariantMap source;
    source.insert("source_id", id);
    source.insert("rank", 1);
    source.insert("release_title", title);
    source.insert("tier", 4);
    source.insert("visibility", "PUBLIC_OPEN");
    source.insert("provider_name", "Indexer");
    source.insert("codec", "FLAC");
    source.insert("quality", "lossless");
    source.insert("size_bytes", 450000000);
    source.insert("seeders", 42);
    source.insert("info_hash", QString(40, QChar('a')));
    source.insert("downloadable", downloadable);
    source.insert("requires_debrid_cache", false);
    source.insert("debrid_status", "cached");
    QVariantMap coverage;
    coverage.insert("matched_tracks", matched);
    coverage.insert("total_tracks", total);
    coverage.insert("percent", total > 0 ? matched * 100 / total : 0);
    coverage.insert("complete", matched == total);
    source.insert("coverage", coverage);
    source.insert("unmatched_count", total - matched);
    if (matched < total) {
        QVariantList unmatched;
        QVariantMap u;
        u.insert("track_key", "rec-3");
        u.insert("title", "Nightvision");
        u.insert("reason", "not_in_release");
        unmatched.append(u);
        source.insert("unmatched_tracks", unmatched);
    }
    return source;
}

QVariantMap m20DownloadRow(const QString& id, const QString& state)
{
    QVariantMap row;
    row.insert("download_id", id);
    row.insert("scope_type", "album");
    row.insert("scope_id", "alb-1");
    row.insert("scope_key", "album:alb-1");
    row.insert("kind", "album");
    row.insert("title", "Discovery");
    row.insert("subtitle", "Daft Punk");
    row.insert("state", state);
    row.insert("total_tracks", 12);
    row.insert("completed_tracks", state == "completed" ? 12 : 8);
    row.insert("failed_tracks", 0);
    row.insert("unmatched_tracks", 0);
    row.insert("bytes_total", 450000000);
    row.insert("items", QVariantList());
    QVariantMap actions;
    actions.insert("cancel", state == "active" || state == "paused");
    actions.insert("pause", state == "active");
    actions.insert("resume", state == "paused");
    actions.insert("retry", state == "failed" || state == "partial");
    actions.insert("verify", state == "completed" || state == "partial");
    actions.insert("remove", state != "active" && state != "paused");
    row.insert("actions", actions);
    return row;
}

class DownloadsHost {
public:
    DownloadsHost() {
        window.resize(960, 720);
        window.show();
    }
    QQuickWindow window;
};

} // namespace

class TestM20Ui : public QObject {
    Q_OBJECT

private slots:
    void albumSourcesDialogListsAndDownloads() {
        m16::MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.loadAlbum("alb-1", "Discovery", 3));
        f.waitSettled(30);

        QObject* dialog = f.findObject("albumSourcesDialog");
        QVERIFY2(dialog != nullptr, "albumSourcesDialog not found");
        QVariantList tracks;
        for (int i = 1; i <= 3; ++i) tracks.append(m16::makeTrack(i, "alb-1", "Discovery"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "openFor", Q_ARG(QVariant, "alb-1"),
                                          Q_ARG(QVariant, "Discovery"), Q_ARG(QVariant, "Daft Punk"),
                                          Q_ARG(QVariant, tracks)));
        f.waitSettled(30);
        const QString req = f.bridge.lastRequestIdFor("album.sources.resolve");
        QVERIFY(!req.isEmpty());
        QVariantMap data;
        data.insert("session_id", "as-1");
        data.insert("expires_in_ms", 1800000);
        data.insert("sources", QVariantList{m20Source("src_1", "Discovery [FLAC]", 3, 3),
                                            m20Source("src_2", "Discovery [MP3]", 2, 3)});
        f.bridge.reply(req, "album.sources.resolve", data);
        f.waitSettled(40);
        QVERIFY(findVisualByName(f.window->contentItem(), "sourceRow_src_1") != nullptr);
        QVERIFY(findVisualByName(f.window->contentItem(), "sourceRow_src_2") != nullptr);

        QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource", Q_ARG(QVariant, "src_1")));
        QVERIFY(QMetaObject::invokeMethod(dialog, "downloadSelected"));
        f.waitSettled(30);
        const StubCoreBridge::Call* call = f.bridge.lastCallFor("offline.pin");
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value("album_source_id").toString(), QStringLiteral("src_1"));
        QCOMPARE(call->params.value("source_session_id").toString(), QStringLiteral("as-1"));
        m16::verifyNoWarnings(f.harness.warnings);
    }

    void downloadsTabsAndActions() {
        m16::Harness harness;
        StubCoreBridge bridge;
        StubAudioController ctrl;
        harness.expose(&bridge, &ctrl);
        DownloadsHost host;
        auto component = harness.comp(QStringLiteral("DownloadsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        view->setParentItem(host.window.contentItem());
        view->setSize(QSizeF(960, 720));
        QVERIFY(QTest::qWaitForWindowExposed(&host.window));
        QTest::qWait(30);

        const QString listReq = bridge.lastRequestIdFor("downloads.list");
        QVERIFY(!listReq.isEmpty());
        QVariantMap data;
        data.insert("rows", QVariantList{m20DownloadRow("dl_1", "active"), m20DownloadRow("dl_2", "completed")});
        QVariantMap counts;
        counts.insert("active_tab", 1);
        counts.insert("completed_tab", 1);
        counts.insert("failed_tab", 0);
        data.insert("counts", counts);
        data.insert("storage", QVariantMap{{"offline_dir", "/tmp/offline"}, {"used_bytes", 100}, {"free_bytes", 1000}});
        data.insert("bandwidth", QVariantMap{{"download_bps", 0}});
        bridge.reply(listReq, "downloads.list", data);
        QTest::qWait(40);
        QVERIFY(findVisualByName(view.get(), "downloadRow_dl_1") != nullptr);
        QVERIFY(findVisualByName(view.get(), "downloadCancel_dl_1") != nullptr);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "switchTab", Q_ARG(QVariant, "completed")));
        const QString list2 = bridge.lastRequestIdFor("downloads.list");
        bridge.reply(list2, "downloads.list", data);
        QTest::qWait(30);
        QCOMPARE(view->property("activeTab").toString(), QStringLiteral("completed"));

        QVERIFY(QMetaObject::invokeMethod(view.get(), "cancelRow", Q_ARG(QVariant, m20DownloadRow("dl_1", "active"))));
        QTest::qWait(20);
        QVERIFY(bridge.lastCallFor("offline.cancel") != nullptr);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "bulk", Q_ARG(QVariant, "clear")));
        QTest::qWait(20);
        QVERIFY(view->findChild<QObject*>("downloadsClearConfirm") != nullptr);
        m16::verifyNoWarnings(harness.warnings);
    }

    void sidebarAndShortcut() {
        m16::MainFixture f;
        QVERIFY(f.init());
        QObject* sidebar = f.findObject("sidebar");
        Q_UNUSED(sidebar);
        QVERIFY(f.navigateTo("Home"));
        f.press(Qt::Key_J, Qt::ControlModifier);
        QCOMPARE(f.window->property("currentRoute").toMap().value("view").toString(), QStringLiteral("Downloads"));
        QVERIFY(f.findObject("downloadsView") != nullptr);
        m16::verifyNoWarnings(f.harness.warnings);
    }
};

QTEST_MAIN(TestM20Ui)
#include "test_m20_ui.moc"
