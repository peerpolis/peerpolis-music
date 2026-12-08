// UI Milestone 34 offscreen tests: source ordering configuration in Settings,
// active-order explanation in SourcesPanel / AlbumSourcesDialog, and
// post-render Debrid re-ranking preserving selectedSourceKey.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QDateTime>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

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

QVariantMap makeAlbumSource(const QString& id, const QString& key, int tier, int rank, const QString& debridStatus)
{
    QVariantMap source;
    source.insert(QStringLiteral("source_id"), id);
    source.insert(QStringLiteral("source_key"), key);
    source.insert(QStringLiteral("rank"), rank);
    source.insert(QStringLiteral("release_title"), id + QStringLiteral(" Release"));
    source.insert(QStringLiteral("tier"), tier);
    source.insert(QStringLiteral("visibility"), tier < 4 ? QStringLiteral("ISOLATED") : QStringLiteral("PUBLIC_OPEN"));
    if (tier == 4) {
        source.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('a')));
    }
    source.insert(QStringLiteral("seeders"), 10);
    source.insert(QStringLiteral("downloadable"), true);
    if (!debridStatus.isEmpty()) {
        source.insert(QStringLiteral("debrid_status"), debridStatus);
    }
    if (debridStatus == QStringLiteral("cached")) {
        source.insert(QStringLiteral("delivery"), QStringLiteral("debrid"));
        source.insert(QStringLiteral("debrid_provider_id"), QStringLiteral("p1"));
        source.insert(QStringLiteral("debrid_provider_name"), QStringLiteral("Fake"));
        source.insert(QStringLiteral("debrid_state_source"), QStringLiteral("provider"));
        source.insert(QStringLiteral("debrid_checked_at_unix_ms"), QDateTime::currentMSecsSinceEpoch());
    }
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), 1);
    coverage.insert(QStringLiteral("total_tracks"), 1);
    coverage.insert(QStringLiteral("percent"), 100);
    coverage.insert(QStringLiteral("complete"), true);
    source.insert(QStringLiteral("coverage"), coverage);
    return source;
}

} // namespace

class TestM34Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    void settingsSourceOrderMoveAndReset();
    void sourcesPanelDisplaysOrderingSummary();
    void albumSourcesReordersOnDebridRankedKeysPreservingSelection();
};

void TestM34Ui::settingsSourceOrderMoveAndReset()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1024, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    const QString settingsReq = bridge.lastRequestIdFor(QStringLiteral("settings.get"));
    QVERIFY(!settingsReq.isEmpty());
    QVariantMap settingsData;
    QVariantMap playback;
    playback.insert(QStringLiteral("quality_profile"), QStringLiteral("lossless"));
    playback.insert(QStringLiteral("prefer_peerpolis_groups"), true);
    playback.insert(QStringLiteral("prefer_debrid_over_swarm"), true);
    playback.insert(QStringLiteral("external_fallback_mode"), QStringLiteral("auto"));
    playback.insert(QStringLiteral("source_order"),
                    QStringList{QStringLiteral("archive"), QStringLiteral("debrid_cached"),
                                QStringLiteral("peerpolis_groups"), QStringLiteral("public_swarm")});
    settingsData.insert(QStringLiteral("playback"), playback);
    bridge.reply(settingsReq, QStringLiteral("settings.get"), settingsData);
    QTest::qWait(40);

    QQuickItem* list = findVisualByName(view.get(), QStringLiteral("settingsSourceOrderList"));
    QVERIFY(list != nullptr);
    QQuickItem* summary = findVisualByName(view.get(), QStringLiteral("settingsSourceOrderSummary"));
    QVERIFY(summary != nullptr);
    QVERIFY(summary->property("text").toString().contains(QStringLiteral("Internet Archive → Debrid Cached")));

    QQuickItem* moveUp = findVisualByName(view.get(), QStringLiteral("settingsSourceOrderUp_debrid_cached"));
    QVERIFY(moveUp != nullptr);
    QVERIFY(moveUp->property("enabled").toBool());
    const int callsBefore = bridge.calls().size();
    QVERIFY(QMetaObject::invokeMethod(moveUp, "clicked"));
    QTest::qWait(30);

    QVERIFY(bridge.calls().size() > callsBefore);
    const auto updateCall = bridge.calls().last();
    QCOMPARE(updateCall.method, QStringLiteral("settings.update"));
    const QVariantList savedOrder = updateCall.params.value(QStringLiteral("playback")).toMap()
                                        .value(QStringLiteral("source_order")).toList();
    QCOMPARE(savedOrder.size(), 5);
    QCOMPARE(savedOrder.at(0).toString(), QStringLiteral("debrid_cached"));
    QCOMPARE(savedOrder.at(1).toString(), QStringLiteral("archive"));
    QCOMPARE(savedOrder.at(4).toString(), QStringLiteral("youtube_music"));
    QVERIFY(summary->property("text").toString().contains(QStringLiteral("Debrid Cached → Internet Archive")));

    QQuickItem* resetBtn = findVisualByName(view.get(), QStringLiteral("settingsSourceOrderResetButton"));
    QVERIFY(resetBtn != nullptr);
    QVERIFY(QMetaObject::invokeMethod(resetBtn, "clicked"));
    QTest::qWait(30);

    const auto resetCall = bridge.calls().last();
    QCOMPARE(resetCall.method, QStringLiteral("settings.update"));
    const QVariantList resetOrder = resetCall.params.value(QStringLiteral("playback")).toMap()
                                        .value(QStringLiteral("source_order")).toList();
    QCOMPARE(resetOrder.size(), 5);
    QCOMPARE(resetOrder.at(0).toString(), QStringLiteral("archive"));
    QCOMPARE(resetOrder.at(1).toString(), QStringLiteral("debrid_cached"));
    QCOMPARE(resetOrder.at(4).toString(), QStringLiteral("youtube_music"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM34Ui::sourcesPanelDisplaysOrderingSummary()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QVariantMap track;
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-m34"));
    track.insert(QStringLiteral("title"), QStringLiteral("M34 Track"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Artist"));
    controller.inspectedTrack = track;
    controller.currentTrack = track;
    controller.sourcesOrderingSummary =
        QStringLiteral("Local → Internet Archive → Debrid Cached → PeerPolis Groups → Public Swarm (Lossless First)");

    QQuickWindow window;
    window.resize(480, 720);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    QQuickItem* summary = findVisualByName(view.get(), QStringLiteral("sourcesOrderingSummary"));
    QVERIFY(summary != nullptr);
    QVERIFY(summary->isVisible());
    QVERIFY(summary->property("text").toString().contains(QStringLiteral("Internet Archive → Debrid Cached")));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM34Ui::albumSourcesReordersOnDebridRankedKeysPreservingSelection()
{
    m16::MainFixture f;
    QVERIFY(f.init());
    QVERIFY(f.loadAlbum(QStringLiteral("alb-m34"), QStringLiteral("Discovery"), 2));
    f.waitSettled(40);

    QObject* albumView = f.findObject(QStringLiteral("albumView"));
    QVERIFY(albumView != nullptr);
    QVERIFY(QMetaObject::invokeMethod(albumView, "chooseSource"));
    f.waitSettled(40);

    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    QVERIFY(dialog != nullptr);
    QVERIFY(dialog->property("opened").toBool());
    const QString token = dialog->property("clientToken").toString();
    QVERIFY(!token.isEmpty());

    const QString grpKey = QStringLiteral("group:pp:isolated:g1:album");
    const QString extKey = QStringLiteral("external:hash:") + QString(40, QLatin1Char('a'));
    QVariantMap resolveResp;
    resolveResp.insert(QStringLiteral("session_id"), QStringLiteral("sess-m34"));
    resolveResp.insert(QStringLiteral("album_key"), QStringLiteral("mbid:alb-m34"));
    resolveResp.insert(QStringLiteral("state"), QStringLiteral("ready"));
    resolveResp.insert(QStringLiteral("complete"), true);
    resolveResp.insert(QStringLiteral("total_tracks"), 1);
    resolveResp.insert(QStringLiteral("expires_in_ms"), 1800000);
    resolveResp.insert(QStringLiteral("daemon_connected"), true);
    resolveResp.insert(QStringLiteral("external_providers_available"), 1);
    resolveResp.insert(QStringLiteral("external_included"), true);
    resolveResp.insert(QStringLiteral("debrid_enabled"), true);
    resolveResp.insert(QStringLiteral("debrid_providers_available"), 1);
    resolveResp.insert(QStringLiteral("ordering_summary"),
                       QStringLiteral("Local → Internet Archive → Debrid Cached → PeerPolis Groups → Public Swarm (Lossless First)"));
    resolveResp.insert(QStringLiteral("sources"), QVariantList{
        makeAlbumSource(QStringLiteral("src_1"), grpKey, 2, 1, QString()),
        makeAlbumSource(QStringLiteral("src_2"), extKey, 4, 2, QStringLiteral("checking")),
    });

    const QString reqId = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    QVERIFY(!reqId.isEmpty());
    f.bridge.reply(reqId, QStringLiteral("album.sources.resolve"), resolveResp);
    f.waitSettled(50);

    QQuickItem* summary = findVisualByName(f.window->contentItem(), QStringLiteral("albumSourcesOrderingSummary"));
    QVERIFY(summary != nullptr);
    QVERIFY(summary->isVisible());
    QVERIFY(summary->property("text").toString().contains(QStringLiteral("Internet Archive → Debrid Cached")));

    QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource", Q_ARG(QVariant, QStringLiteral("src_2"))));
    f.waitSettled(20);
    QCOMPARE(dialog->property("selectedSourceKey").toString(), extKey);
    QCOMPARE(dialog->property("selectedSourceId").toString(), QStringLiteral("src_2"));

    QJsonObject debridEvent;
    debridEvent.insert(QStringLiteral("client_token"), token);
    debridEvent.insert(QStringLiteral("seq"), 1);
    debridEvent.insert(QStringLiteral("phase"), QStringLiteral("debrid"));
    debridEvent.insert(QStringLiteral("sources"),
                       QJsonArray{QJsonObject::fromVariantMap(makeAlbumSource(QStringLiteral("src_2"), extKey, 4, 1, QStringLiteral("cached")))});
    debridEvent.insert(QStringLiteral("ranked_keys"), QJsonArray{extKey, grpKey});
    debridEvent.insert(QStringLiteral("debrid_providers_done"), 1);
    debridEvent.insert(QStringLiteral("debrid_providers_total"), 1);
    debridEvent.insert(QStringLiteral("debrid_done"), true);
    f.bridge.emitCoreEvent(QStringLiteral("album.sources.progress"),
                           QString::fromUtf8(QJsonDocument(debridEvent).toJson(QJsonDocument::Compact)));
    f.waitSettled(50);

    const QVariantList reordered = dialog->property("sources").toList();
    QCOMPARE(reordered.size(), 2);
    QCOMPARE(reordered.at(0).toMap().value(QStringLiteral("source_key")).toString(), extKey);
    QCOMPARE(reordered.at(0).toMap().value(QStringLiteral("rank")).toInt(), 1);
    QCOMPARE(reordered.at(1).toMap().value(QStringLiteral("source_key")).toString(), grpKey);
    QCOMPARE(reordered.at(1).toMap().value(QStringLiteral("rank")).toInt(), 2);
    QCOMPARE(dialog->property("selectedSourceKey").toString(), extKey);
    QCOMPARE(dialog->property("selectedSourceId").toString(), QStringLiteral("src_2"));

    m16::verifyNoWarnings(f.harness.warnings);
    QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
    f.waitSettled(20);
}

QTEST_MAIN(TestM34Ui)
#include "test_m34_ui.moc"
