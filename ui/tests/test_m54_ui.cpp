// UI Milestone 54 offscreen tests: Discography badge & dual download scope options
// ("current_album" vs "full_discography") in Choose Source dialog -> Main.qml offline.pin.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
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

QVariantMap makeSource(
    const QString& id,
    const QString& key,
    int rank,
    bool isDiscog,
    int audioFileCount,
    const QString& matchedFolder)
{
    QVariantMap source;
    source.insert(QStringLiteral("source_id"), id);
    source.insert(QStringLiteral("source_key"), key);
    source.insert(QStringLiteral("rank"), rank);
    source.insert(QStringLiteral("release_title"),
                  isDiscog ? QStringLiteral("Artist - Complete Discography") : QStringLiteral("Single Album FLAC"));
    source.insert(QStringLiteral("tier"), 4);
    source.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));
    source.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('b')));
    source.insert(QStringLiteral("seeders"), 18);
    source.insert(QStringLiteral("downloadable"), true);
    source.insert(QStringLiteral("inspect_state"), QStringLiteral("inspected"));
    source.insert(QStringLiteral("is_discography"), isDiscog);
    if (isDiscog) {
        source.insert(QStringLiteral("audio_file_count"), audioFileCount);
        source.insert(QStringLiteral("matched_folder"), matchedFolder);
    }
    QVariantMap cov;
    cov.insert(QStringLiteral("matched_tracks"), 2);
    cov.insert(QStringLiteral("total_tracks"), 2);
    cov.insert(QStringLiteral("percent"), 100);
    cov.insert(QStringLiteral("complete"), true);
    source.insert(QStringLiteral("coverage"), cov);
    source.insert(QStringLiteral("unmatched_count"), 0);
    return source;
}

} // namespace

class TestM54Ui : public QObject {
    Q_OBJECT

private slots:
    void discographyBadgeAndDualScopeOptions();
};

void TestM54Ui::discographyBadgeAndDualScopeOptions()
{
    m16::MainFixture f;
    QVERIFY(f.init());
    QVERIFY(f.loadAlbum(QStringLiteral("alb-m54"), QStringLiteral("Second Dawn"), 2));
    f.waitSettled(40);

    QObject* albumView = f.findObject(QStringLiteral("albumView"));
    QVERIFY(albumView != nullptr);
    QVERIFY(QMetaObject::invokeMethod(albumView, "chooseSource"));
    f.waitSettled(40);

    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog != nullptr);
    QVERIFY(dialog->property("opened").toBool());

    QVariantMap resolveResp;
    resolveResp.insert(QStringLiteral("session_id"), QStringLiteral("sess-m54"));
    resolveResp.insert(QStringLiteral("album_key"), QStringLiteral("mbid:alb-m54"));
    resolveResp.insert(QStringLiteral("state"), QStringLiteral("ready"));
    resolveResp.insert(QStringLiteral("complete"), true);
    resolveResp.insert(QStringLiteral("total_tracks"), 2);
    resolveResp.insert(QStringLiteral("expires_in_ms"), 1800000);
    resolveResp.insert(QStringLiteral("daemon_connected"), true);
    resolveResp.insert(QStringLiteral("external_providers_available"), 1);
    resolveResp.insert(QStringLiteral("external_included"), true);
    resolveResp.insert(QStringLiteral("sources"), QVariantList{
        makeSource(QStringLiteral("src_single"), QStringLiteral("external:hash:") + QString(40, QLatin1Char('a')), 1, false, 0, QString()),
        makeSource(QStringLiteral("src_discog"), QStringLiteral("external:hash:") + QString(40, QLatin1Char('b')), 2, true, 142, QStringLiteral("2004 - Second Dawn")),
    });

    const QString reqId = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    QVERIFY(!reqId.isEmpty());
    f.bridge.reply(reqId, QStringLiteral("album.sources.resolve"), resolveResp);
    f.waitSettled(60);

    // 1. Selecting non-discography hides the discography scope selector.
    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource", Q_ARG(QVariant, QStringLiteral("src_single"))));
    f.waitSettled(30);
    QQuickItem* scopePanel = findVisualByName(f.window->contentItem(), QStringLiteral("albumSourcesDiscographyScopePanel"));
    QVERIFY(scopePanel != nullptr);
    QVERIFY(!scopePanel->isVisible());

    // 2. Selecting discography reveals the scope panel and row badge, defaulting to current_album.
    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource", Q_ARG(QVariant, QStringLiteral("src_discog"))));
    f.waitSettled(40);
    QVERIFY(scopePanel->isVisible());

    QQuickItem* badge = findVisualByName(f.window->contentItem(), QStringLiteral("albumSourceDiscogBadge_src_discog"));
    QVERIFY(badge != nullptr);
    QVERIFY(badge->isVisible());
    QVERIFY(badge->property("text").toString().contains(QStringLiteral("142")));
    QVERIFY(badge->property("text").toString().contains(QStringLiteral("2004 - Second Dawn")));

    QQuickItem* currentRadio = findVisualByName(f.window->contentItem(), QStringLiteral("albumSourcesScopeCurrentAlbum"));
    QQuickItem* fullRadio = findVisualByName(f.window->contentItem(), QStringLiteral("albumSourcesScopeFullDiscography"));
    QVERIFY(currentRadio != nullptr && fullRadio != nullptr);
    QVERIFY(currentRadio->property("checked").toBool());
    QVERIFY(!fullRadio->property("checked").toBool());

    // 3. Switching to full_discography and triggering download passes download_scope="full_discography".
    QVERIFY(fullRadio->setProperty("checked", true));
    QVERIFY(QMetaObject::invokeMethod(fullRadio, "toggled"));
    f.waitSettled(20);
    QCOMPARE(dialog->property("downloadScope").toString(), QStringLiteral("full_discography"));

    QVERIFY(QMetaObject::invokeMethod(dialog, "downloadSelected"));
    f.waitSettled(40);

    QString pinReqId;
    QVariantMap pinParams;
    for (const auto& call : f.bridge.calls()) {
        if (call.method == QStringLiteral("offline.pin")) {
            pinReqId = call.requestId;
            pinParams = call.params;
        }
    }
    QVERIFY2(!pinReqId.isEmpty(), "expected offline.pin call after downloadSelected");
    QCOMPARE(pinParams.value(QStringLiteral("album_source_id")).toString(), QStringLiteral("src_discog"));
    QCOMPARE(pinParams.value(QStringLiteral("download_scope")).toString(), QStringLiteral("full_discography"));
    m16::verifyNoWarnings(f.harness.warnings);
}

QTEST_MAIN(TestM54Ui)
#include "test_m54_ui.moc"
