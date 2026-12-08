// UI Milestone 35 offscreen tests: progressive source rows stay interactive
// while a resolve is running, and Album Sources renders provisional coverage
// rows before inspection finishes.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QJsonDocument>
#include <QJsonObject>
#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    for (QQuickItem* child : root->childItems()) {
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
    QQuickItem* item = findVisualByName(window->contentItem(), name);
    return item != nullptr ? item->property("text").toString() : QString();
}

QVariantMap m35Candidate(const QString& id, const QString& streamUrl)
{
    QVariantMap candidate;
    candidate.insert(QStringLiteral("candidate_id"), id);
    candidate.insert(QStringLiteral("tier"), 1);
    candidate.insert(QStringLiteral("source_label"), QStringLiteral("Local"));
    candidate.insert(QStringLiteral("visibility"), QStringLiteral("ISOLATED"));
    candidate.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    candidate.insert(QStringLiteral("seeders"), 1);
    candidate.insert(QStringLiteral("stream_url"), streamUrl);
    return candidate;
}

} // namespace

class TestM35Ui : public QObject {
    Q_OBJECT

private slots:
    void sourcesRowsAndContextMenuDuringLoad();
    void albumSourcesProgressiveRowsDuringSearch();
    void m43QualityDisplayAcrossPlayerAndSources();
    void m44SpecificOriginLabelsInPlayerBarSheetQueueAndSources();
};

void TestM35Ui::sourcesRowsAndContextMenuDuringLoad()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QVariantMap track;
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-m35-ui"));
    track.insert(QStringLiteral("title"), QStringLiteral("M35 Track"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Artist"));
    controller.inspectedTrack = track;
    controller.currentTrack = track;

    QQuickWindow window;
    window.resize(1000, 760);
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

    QVariantMap progress;
    progress.insert(QStringLiteral("resolve_token"), QStringLiteral("1"));
    progress.insert(QStringLiteral("phase"), QStringLiteral("local"));
    progress.insert(QStringLiteral("candidates"),
                    QVariantList{m35Candidate(QStringLiteral("local-1"),
                                              QStringLiteral("http://127.0.0.1:17420/stream/local/1"))});
    progress.insert(QStringLiteral("external_phase"), QStringLiteral("pending"));
    progress.insert(QStringLiteral("external_available"), true);
    progress.insert(QStringLiteral("external_queried"), false);
    progress.insert(QStringLiteral("local_playable"), true);
    progress.insert(QStringLiteral("providers_total"), 2);
    progress.insert(QStringLiteral("providers_done"), 0);
    QVERIFY(QMetaObject::invokeMethod(&controller, "applyResolveProgress",
                                      Q_ARG(QVariantMap, progress)));
    QTest::qWait(40);

    QQuickItem* card = findVisualByName(view.get(), QStringLiteral("sourcesCandidateCard"));
    QVERIFY2(card != nullptr, "progressive candidate card was not rendered");
    QVERIFY(card->isVisible());
    QVERIFY(controller.sourcesLoading);
    QVERIFY(itemVisible(&window, QStringLiteral("sourcesPhaseText")));
    QVERIFY(itemText(&window, QStringLiteral("sourcesPhaseText")).contains(QStringLiteral("Searching")));
    QQuickItem* stopButton = findVisualByName(window.contentItem(), QStringLiteral("sourcesStopSearchButton"));
    QVERIFY(stopButton != nullptr);
    QVERIFY(stopButton->isVisible());
    QVERIFY(stopButton->property("enabled").toBool());
    QQuickItem* refreshButton = findVisualByName(window.contentItem(), QStringLiteral("sourcesRefreshButton"));
    QVERIFY(refreshButton != nullptr);
    QVERIFY(refreshButton->property("enabled").toBool());

    const QPointF sceneCenter = card->mapToScene(QPointF(card->width() / 2.0, card->height() / 2.0));
    QTest::mouseClick(&window, Qt::RightButton, Qt::NoModifier, sceneCenter.toPoint());
    QTest::qWait(40);
    QObject* menu = view->findChild<QObject*>(QStringLiteral("contextMenuSources"));
    QVERIFY2(menu != nullptr, "context menu was not created");
    QVERIFY2(menu->property("opened").toBool(), "context menu did not open while sources were loading");
    QCOMPARE(menu->property("actions").toList().size(), 9);

    QVERIFY(QMetaObject::invokeMethod(&controller, "cancelSourceResolve"));
    QTest::qWait(20);
    QVERIFY(!controller.sourcesLoading);
    QCOMPARE(controller.sourcesPhase, QStringLiteral("canceled"));
    QCOMPARE(controller.resolvedCandidates.size(), 1);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM35Ui::albumSourcesProgressiveRowsDuringSearch()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1000, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("AlbumSourcesDialog"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> dialog(component->create(harness.engine.rootContext()));
    QVERIFY(dialog != nullptr);
    dialog->setProperty("parent", QVariant::fromValue<QQuickItem*>(window.contentItem()));

    QVariantList tracks;
    for (int i = 1; i <= 3; ++i) {
        tracks.append(m16::makeTrack(i, QStringLiteral("alb-m35"), QStringLiteral("M35 Album")));
    }
    QVERIFY(QMetaObject::invokeMethod(dialog.get(), "openFor",
                                      Q_ARG(QVariant, QStringLiteral("alb-m35")),
                                      Q_ARG(QVariant, QStringLiteral("M35 Album")),
                                      Q_ARG(QVariant, QStringLiteral("Artist")),
                                      Q_ARG(QVariant, tracks)));
    QTest::qWait(50);

    const QString token = dialog->property("clientToken").toString();
    QVERIFY(!token.isEmpty());
    QCOMPARE(dialog->property("dialogState").toString(), QStringLiteral("loading"));

    QVariantMap source;
    source.insert(QStringLiteral("source_key"), QStringLiteral("external:hash:") + QString(40, QChar('a')));
    source.insert(QStringLiteral("source_id"), QString());
    source.insert(QStringLiteral("release_title"), QStringLiteral("M35 Album [FLAC]"));
    source.insert(QStringLiteral("tier"), 4);
    source.insert(QStringLiteral("provider_name"), QStringLiteral("M35 Addon"));
    source.insert(QStringLiteral("info_hash"), QString(40, QChar('a')));
    source.insert(QStringLiteral("seeders"), 7);
    source.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    source.insert(QStringLiteral("inspect_state"), QStringLiteral("pending"));
    source.insert(QStringLiteral("downloadable"), false);
    source.insert(QStringLiteral("download_disabled_reason"),
                  QStringLiteral("Available when the source search finishes."));
    source.insert(QStringLiteral("debrid_status"), QStringLiteral("checking"));
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), 1);
    coverage.insert(QStringLiteral("total_tracks"), 3);
    coverage.insert(QStringLiteral("percent"), 33);
    coverage.insert(QStringLiteral("complete"), false);
    coverage.insert(QStringLiteral("provisional"), true);
    source.insert(QStringLiteral("coverage"), coverage);

    QVariantMap progress;
    progress.insert(QStringLiteral("client_token"), token);
    progress.insert(QStringLiteral("seq"), 1);
    progress.insert(QStringLiteral("phase"), QStringLiteral("provider"));
    progress.insert(QStringLiteral("sources"), QVariantList{source});
    progress.insert(QStringLiteral("providers_total"), 1);
    progress.insert(QStringLiteral("providers_done"), 1);
    progress.insert(QStringLiteral("inspect_total"), 3);
    progress.insert(QStringLiteral("partial"), true);
    const QString payload = QString::fromUtf8(
        QJsonDocument(QJsonObject::fromVariantMap(progress)).toJson(QJsonDocument::Compact));
    bridge.emitCoreEvent(QStringLiteral("album.sources.progress"), payload);
    QTest::qWait(50);

    QVERIFY(itemVisible(&window, QStringLiteral("albumSourcesList")));
    QVERIFY(itemVisible(&window, QStringLiteral("albumSourcesSearching")));
    QVERIFY(!itemVisible(&window, QStringLiteral("albumSourcesLoading")));
    QQuickItem* download = findVisualByName(window.contentItem(), QStringLiteral("albumSourceDownload_0"));
    QVERIFY2(download != nullptr, "progressive album row was not rendered");
    QVERIFY(!download->property("enabled").toBool());
    QVERIFY(!itemVisible(&window, QStringLiteral("albumSourcesCachedChip")));

    QVariantMap finalSource = source;
    finalSource.insert(QStringLiteral("source_id"), QStringLiteral("src_1"));
    finalSource.insert(QStringLiteral("inspect_state"), QStringLiteral("inspected"));
    finalSource.insert(QStringLiteral("downloadable"), true);
    finalSource.insert(QStringLiteral("download_disabled_reason"), QString());
    QVariantMap finalCoverage;
    finalCoverage.insert(QStringLiteral("matched_tracks"), 3);
    finalCoverage.insert(QStringLiteral("total_tracks"), 3);
    finalCoverage.insert(QStringLiteral("percent"), 100);
    finalCoverage.insert(QStringLiteral("complete"), true);
    finalCoverage.insert(QStringLiteral("provisional"), false);
    finalSource.insert(QStringLiteral("coverage"), finalCoverage);

    QVariantMap finalData;
    finalData.insert(QStringLiteral("session_id"), QStringLiteral("sess-m35"));
    finalData.insert(QStringLiteral("expires_in_ms"), 1800000);
    finalData.insert(QStringLiteral("sources"), QVariantList{finalSource});
    finalData.insert(QStringLiteral("complete"), true);
    finalData.insert(QStringLiteral("state"), QStringLiteral("ready"));
    finalData.insert(QStringLiteral("daemon_connected"), true);
    finalData.insert(QStringLiteral("external_providers_available"), 1);
    finalData.insert(QStringLiteral("external_included"), true);
    const QString requestId = bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    QVERIFY(!requestId.isEmpty());
    bridge.reply(requestId, QStringLiteral("album.sources.resolve"), finalData);
    QTest::qWait(60);

    QCOMPARE(dialog->property("dialogState").toString(), QStringLiteral("ready"));
    QVERIFY(!itemVisible(&window, QStringLiteral("albumSourcesSearching")));
    QCOMPARE(dialog->property("selectedSourceId").toString(), QStringLiteral("src_1"));
    QCOMPARE(dialog->property("sources").toList().size(), 1);
    QQuickItem* finalDownload = findVisualByName(window.contentItem(), QStringLiteral("albumSourceDownload_src_1"));
    QVERIFY(finalDownload != nullptr);
    QVERIFY(finalDownload->property("enabled").toBool());

    m16::verifyNoWarnings(harness.warnings);
}

void TestM35Ui::m43QualityDisplayAcrossPlayerAndSources()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QVariantMap track;
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-m43-ui"));
    track.insert(QStringLiteral("title"), QStringLiteral("M43 Track"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Artist"));
    controller.inspectedTrack = track;
    controller.currentTrack = track;
    controller.currentStreamUrl = QUrl(QStringLiteral("http://127.0.0.1:17420/stream/local/1"));
    controller.streamTier = 1;
    controller.streamCodec = QStringLiteral("FLAC");
    controller.streamBitrateKbps = 2800;
    controller.streamSampleRateHz = 96000;
    controller.streamBitDepth = 24;
    controller.streamQualityProbed = true;

    QVariantMap probedCand = m35Candidate(QStringLiteral("local-probed"),
                                          QStringLiteral("http://127.0.0.1:17420/stream/local/1"));
    probedCand.insert(QStringLiteral("bitrate_kbps"), 1411);
    probedCand.insert(QStringLiteral("sample_rate_hz"), 44100);
    probedCand.insert(QStringLiteral("bit_depth"), 16);
    probedCand.insert(QStringLiteral("quality_probed"), true);

    QVariantMap hintCand = m35Candidate(QStringLiteral("ext-hint"),
                                        QStringLiteral("http://127.0.0.1:17420/stream/external/hint/0"));
    hintCand.insert(QStringLiteral("tier"), 4);
    hintCand.insert(QStringLiteral("sample_rate_hz"), 96000);
    hintCand.insert(QStringLiteral("bit_depth"), 24);
    hintCand.insert(QStringLiteral("quality_probed"), false);
    controller.resolvedCandidates = QVariantList{probedCand, hintCand};

    QQuickWindow window;
    window.resize(1000, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> srcComp = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(srcComp->status() == QQmlComponent::Ready, qPrintable(srcComp->errorString()));
    std::unique_ptr<QQuickItem> srcView(qobject_cast<QQuickItem*>(srcComp->create(harness.engine.rootContext())));
    QVERIFY(srcView != nullptr);
    srcView->setParentItem(window.contentItem());
    srcView->setWidth(window.width());
    srcView->setHeight(window.height());
    QTest::qWait(40);

    QCOMPARE(itemText(&window, QStringLiteral("sourcesActiveQualityText")),
             QStringLiteral("FLAC \u2022 2800 kbps \u2022 96 kHz \u2022 24-bit"));

    QList<QQuickItem*> cards;
    QList<QQuickItem*> queue{srcView.get()};
    while (!queue.isEmpty()) {
        QQuickItem* cur = queue.takeFirst();
        if (cur->objectName() == QStringLiteral("sourcesCandidateCard")) {
            cards.append(cur);
        }
        queue.append(cur->childItems());
    }
    QVERIFY(cards.size() >= 2);
    QCOMPARE(cards.at(0)->property("codecText").toString(),
             QStringLiteral("FLAC \u2022 16-bit/44.1 kHz"));
    QCOMPARE(cards.at(1)->property("codecText").toString(),
             QStringLiteral("FLAC \u2022 24-bit/96 kHz (hint)"));

    std::unique_ptr<QQmlComponent> barComp = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(barComp->status() == QQmlComponent::Ready, qPrintable(barComp->errorString()));
    std::unique_ptr<QQuickItem> barView(qobject_cast<QQuickItem*>(barComp->create(harness.engine.rootContext())));
    QVERIFY(barView != nullptr);
    barView->setParentItem(window.contentItem());
    barView->setWidth(window.width());
    barView->setHeight(96);
    QTest::qWait(40);

    QQuickItem* chip = findVisualByName(barView.get(), QStringLiteral("playerSourceChip"));
    QVERIFY(chip != nullptr);
    QVERIFY(chip->isVisible());
    QCOMPARE(chip->property("pillLabel").toString(),
             QStringLiteral("FLAC \u2022 24-bit/96 kHz \u2022 Local"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM35Ui::m44SpecificOriginLabelsInPlayerBarSheetQueueAndSources()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QVariantMap track;
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-m44-ui"));
    track.insert(QStringLiteral("title"), QStringLiteral("M44 Track"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Artist"));
    controller.hasCurrentTrack = true;
    controller.inspectedTrack = track;
    controller.currentTrack = track;
    controller.currentStreamUrl = QUrl(QStringLiteral("http://127.0.0.1:17420/stream/external/1"));
    controller.streamTier = 4;
    controller.streamCodec = QStringLiteral("OPUS");
    controller.streamBitrateKbps = 160;
    controller.streamSampleRateHz = 48000;
    controller.streamProviderKind = QStringLiteral("youtube_music");
    controller.streamDelivery = QStringLiteral("youtube_music");
    controller.streamProviderName = QStringLiteral("YouTube Music");
    controller.streamSourceLabel = QStringLiteral("YouTube Music");

    QQuickWindow window;
    window.resize(1000, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> barComp = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(barComp->status() == QQmlComponent::Ready, qPrintable(barComp->errorString()));
    std::unique_ptr<QQuickItem> barView(qobject_cast<QQuickItem*>(barComp->create(harness.engine.rootContext())));
    QVERIFY(barView != nullptr);
    barView->setParentItem(window.contentItem());
    barView->setWidth(window.width());
    barView->setHeight(96);

    std::unique_ptr<QQmlComponent> sheetComp = harness.comp(QStringLiteral("NowPlayingSheet"));
    QVERIFY2(sheetComp->status() == QQmlComponent::Ready, qPrintable(sheetComp->errorString()));
    std::unique_ptr<QObject> sheetObj(sheetComp->create(harness.engine.rootContext()));
    QVERIFY(sheetObj != nullptr);
    sheetObj->setProperty("parent", QVariant::fromValue(window.contentItem()));
    sheetObj->setProperty("width", 420);
    sheetObj->setProperty("height", 640);
    QVERIFY(QMetaObject::invokeMethod(sheetObj.get(), "open"));
    QTest::qWait(30);
    QQuickItem* sheetContent = sheetObj->property("contentItem").value<QQuickItem*>();
    QVERIFY(sheetContent != nullptr);

    std::unique_ptr<QQmlComponent> queueComp = harness.comp(QStringLiteral("QueuePanel"));
    QVERIFY2(queueComp->status() == QQmlComponent::Ready, qPrintable(queueComp->errorString()));
    std::unique_ptr<QQuickItem> queueView(qobject_cast<QQuickItem*>(queueComp->create(harness.engine.rootContext())));
    QVERIFY(queueView != nullptr);
    queueView->setParentItem(window.contentItem());
    queueView->setWidth(360);
    queueView->setHeight(500);

    std::unique_ptr<QQmlComponent> srcComp = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(srcComp->status() == QQmlComponent::Ready, qPrintable(srcComp->errorString()));
    std::unique_ptr<QQuickItem> srcView(qobject_cast<QQuickItem*>(srcComp->create(harness.engine.rootContext())));
    QVERIFY(srcView != nullptr);
    srcView->setParentItem(window.contentItem());
    srcView->setWidth(420);
    srcView->setHeight(500);

    QQuickItem* barChip = findVisualByName(barView.get(), QStringLiteral("playerSourceChip"));
    QQuickItem* sheetChip = findVisualByName(sheetContent, QStringLiteral("sheetSourceChip"));
    QQuickItem* queueLabel = findVisualByName(queueView.get(), QStringLiteral("queueActiveQualityOriginLabel"));
    QQuickItem* srcOrigin = findVisualByName(srcView.get(), QStringLiteral("sourcesActiveOriginText"));
    QVERIFY(barChip && sheetChip && queueLabel && srcOrigin);

    auto settle = [&]() {
        QMetaObject::invokeMethod(&controller, "propertyChanged");
        QTest::qWait(30);
    };

    // 1. YouTube Music (replaces generic "Addon")
    settle();
    QCOMPARE(barChip->property("pillLabel").toString(), QStringLiteral("OPUS \u2022 160 kbps \u2022 YouTube Music"));
    QCOMPARE(sheetChip->property("text").toString(), QStringLiteral("OPUS \u2022 160 kbps \u2022 48 kHz \u2022 YouTube Music"));
    QCOMPARE(queueLabel->property("text").toString(), QStringLiteral("OPUS \u2022 160 kbps \u2022 YouTube Music"));
    QCOMPARE(srcOrigin->property("text").toString(), QStringLiteral("YouTube Music"));

    // 2. Internet Archive / Archive.org
    controller.streamCodec = QStringLiteral("FLAC");
    controller.streamBitrateKbps = 1411;
    controller.streamSampleRateHz = 44100;
    controller.streamBitDepth = 16;
    controller.streamProviderKind = QStringLiteral("archive_org");
    controller.streamDelivery = QStringLiteral("archive");
    controller.streamProviderName = QStringLiteral("Internet Archive");
    controller.streamSourceLabel = QStringLiteral("Internet Archive");
    settle();
    QCOMPARE(barChip->property("pillLabel").toString(), QStringLiteral("FLAC \u2022 16-bit/44.1 kHz \u2022 Archive.org"));
    QCOMPARE(srcOrigin->property("text").toString(), QStringLiteral("Internet Archive"));

    // 3. BitTorrent / Torznab swarm
    controller.streamProviderKind = QStringLiteral("torznab");
    controller.streamDelivery = QStringLiteral("swarm");
    controller.streamProviderName = QStringLiteral("Jackett");
    controller.streamSourceLabel = QStringLiteral("Torznab Indexer");
    settle();
    QCOMPARE(barChip->property("pillLabel").toString(), QStringLiteral("FLAC \u2022 16-bit/44.1 kHz \u2022 BitTorrent (Jackett)"));
    QCOMPARE(srcOrigin->property("text").toString(), QStringLiteral("BitTorrent \u2022 Jackett"));

    // 4. Debrid stream
    controller.streamDelivery = QStringLiteral("debrid");
    controller.streamDebridProviderName = QStringLiteral("Real-Debrid");
    settle();
    QCOMPARE(barChip->property("pillLabel").toString(), QStringLiteral("FLAC \u2022 16-bit/44.1 kHz \u2022 Real-Debrid"));
    QCOMPARE(srcOrigin->property("text").toString(), QStringLiteral("Real-Debrid (Jackett)"));

    // 5. PeerPolis private group
    controller.streamTier = 2;
    controller.streamProviderKind = QStringLiteral("peerpolis");
    controller.streamDelivery = QStringLiteral("peerpolis");
    controller.streamDebridProviderName.clear();
    controller.streamGroupName = QStringLiteral("Jazz Club");
    controller.streamProviderName = QStringLiteral("Jazz Club");
    controller.streamSourceLabel = QStringLiteral("Private Group");
    settle();
    QCOMPARE(barChip->property("pillLabel").toString(), QStringLiteral("FLAC \u2022 16-bit/44.1 kHz \u2022 PeerPolis (Jazz Club)"));
    QCOMPARE(srcOrigin->property("text").toString(), QStringLiteral("PeerPolis Group \u2022 Jazz Club"));

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM35Ui)
#include "test_m35_ui.moc"
