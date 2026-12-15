// UI Milestone 89 offscreen tests: provenance preservation, availability/origin
// separation, reciprocal seeding status and Library Sources & Quality analytics.
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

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

void collectByName(QQuickItem* root, const QString& name, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collectByName(child, name, out);
}

QString labelText(QQuickItem* root, const QString& name)
{
    QQuickItem* item = findByName(root, name);
    return item ? item->property("text").toString() : QString();
}

QObject* accessibleAttached(QQuickItem* item)
{
    if (item == nullptr) return nullptr;
    for (QObject* child : item->children()) {
        if (QString::fromLatin1(child->metaObject()->className())
                .contains(QStringLiteral("AccessibleAttached"))) {
            return child;
        }
    }
    return nullptr;
}

class Host {
public:
    Host(int w = 1280, int h = 820)
    {
        window.resize(w, h);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QVariantMap provenanceItem(const QString& title, bool seedingActive, qulonglong uploadedBytes)
{
    return QVariantMap{
        {QStringLiteral("track_key"), QStringLiteral("rec:") + title.toLower()},
        {QStringLiteral("title"), title},
        {QStringLiteral("artist"), QStringLiteral("Artist")},
        {QStringLiteral("album"), QStringLiteral("Discovery")},
        {QStringLiteral("state"), QStringLiteral("available_here")},
        {QStringLiteral("state_reason"), QStringLiteral("deliberate_pin")},
        {QStringLiteral("pin_kind"), QStringLiteral("deliberate")},
        {QStringLiteral("origin"), QStringLiteral("this_device")},
        {QStringLiteral("origin_label"), QStringLiteral("This device")},
        {QStringLiteral("size_bytes"), 1048576},
        {QStringLiteral("file_count"), 1},
        {QStringLiteral("versions"), 1},
        {QStringLiteral("quality_hint"), QStringLiteral("FLAC 16-bit/44 kHz")},
        {QStringLiteral("verified_at_unix"), 1760000000},
        {QStringLiteral("original_source_label"), QStringLiteral("BitTorrent • RuTracker")},
        {QStringLiteral("is_torrent_source"), true},
        {QStringLiteral("seeding_active"), seedingActive},
        {QStringLiteral("uploaded_bytes"), QVariant::fromValue<qulonglong>(uploadedBytes)},
        {QStringLiteral("seed_links_count"), 1},
    };
}

} // namespace

class TestM89Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void playerBarSeparatesOfflineAvailabilityFromSourceProvenance();
    void sourcesPanelAndNowPlayingSeparateAvailabilityOriginAndSeeding();
    void offlineInventoryShowsOriginSeedingAndOlderDaemonFallback();
    void librarySourcesQualitySectionRendersSortsAndEmptyState();
};

void TestM89Ui::playerBarSeparatesOfflineAvailabilityFromSourceProvenance()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    ctrl.hasCurrentTrack = true;
    ctrl.hasCurrentTrack = true;
    QVariantMap track = m16::makeTrack(1);
    ctrl.currentTrack = track;
    ctrl.currentStreamUrl = QUrl(QStringLiteral("file:///music/Discovery/01.flac"));
    ctrl.streamTier = 1;
    ctrl.streamIsLocal = true;
    ctrl.streamSeedingActive = true;
    ctrl.streamUploadedBytes = 42300000ULL;
    ctrl.streamCodec = QStringLiteral("FLAC");
    ctrl.streamBitrateKbps = 900;
    ctrl.streamSampleRateHz = 44100;
    ctrl.streamBitDepth = 16;
    ctrl.streamProviderKind = QStringLiteral("torznab");
    ctrl.streamProviderName = QStringLiteral("RuTracker");
    ctrl.streamDelivery = QStringLiteral("swarm");
    ctrl.streamSourceLabel = QStringLiteral("RuTracker");

    Host host;
    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> bar(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(bar != nullptr);
    bar->setParentItem(host.window.contentItem());
    bar->setSize(QSizeF(1280, 220));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QQuickItem* offlinePill = findByName(bar.get(), QStringLiteral("playerOfflinePill"));
    QVERIFY(offlinePill != nullptr);
    QVERIFY(offlinePill->isVisible());
    QCOMPARE(labelText(bar.get(), QStringLiteral("playerOfflineLabel")), QStringLiteral("Offline"));

    QQuickItem* chip = findByName(bar.get(), QStringLiteral("playerSourceChip"));
    QVERIFY(chip != nullptr);
    const QString pill = chip->property("pillLabel").toString();
    QVERIFY2(pill.contains(QStringLiteral("FLAC")), qPrintable(pill));
    QVERIFY2(pill.contains(QStringLiteral("BitTorrent (RuTracker)")), qPrintable(pill));
    QVERIFY2(!pill.contains(QStringLiteral("Offline Pin")), qPrintable(pill));
    QVERIFY2(!pill.contains(QStringLiteral("Daemon Library")), qPrintable(pill));

    QQuickItem* seeding = findByName(bar.get(), QStringLiteral("playerSeedingStatus"));
    QVERIFY(seeding != nullptr);
    QVERIFY(seeding->isVisible());
    QVERIFY2(seeding->property("text").toString().contains(QStringLiteral("Seeding reciprocally")),
             qPrintable(seeding->property("text").toString()));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM89Ui::sourcesPanelAndNowPlayingSeparateAvailabilityOriginAndSeeding()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QVariantMap track = m16::makeTrack(1);
    ctrl.hasCurrentTrack = true;
    ctrl.inspectedTrack = track;
    ctrl.currentTrack = track;
    ctrl.currentStreamUrl = QUrl(QStringLiteral("file:///music/Discovery/01.flac"));
    ctrl.streamTier = 1;
    ctrl.streamIsLocal = true;
    ctrl.streamSeedingActive = true;
    ctrl.streamUploadedBytes = 42300000ULL;
    ctrl.streamCodec = QStringLiteral("FLAC");
    ctrl.streamSampleRateHz = 44100;
    ctrl.streamBitDepth = 16;
    ctrl.streamProviderKind = QStringLiteral("torznab");
    ctrl.streamProviderName = QStringLiteral("RuTracker");
    ctrl.streamDelivery = QStringLiteral("swarm");
    ctrl.streamSourceLabel = QStringLiteral("RuTracker");

    Host host;
    auto sourcesComp = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(sourcesComp->status() == QQmlComponent::Ready, qPrintable(sourcesComp->errorString()));
    std::unique_ptr<QQuickItem> sources(qobject_cast<QQuickItem*>(sourcesComp->create(harness.engine.rootContext())));
    QVERIFY(sources != nullptr);
    sources->setParentItem(host.window.contentItem());
    sources->setSize(QSizeF(520, 760));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QVERIFY(labelText(sources.get(), QStringLiteral("sourcesActiveAvailability")).contains(QStringLiteral("Available offline")));
    const QString srcOrigin = labelText(sources.get(), QStringLiteral("sourcesActiveOriginalSource"));
    QVERIFY2(srcOrigin.contains(QStringLiteral("Downloaded from BitTorrent • RuTracker")), qPrintable(srcOrigin));
    const QString seeding = labelText(sources.get(), QStringLiteral("sourcesActiveSeedingStatus"));
    QVERIFY2(seeding.contains(QStringLiteral("Seeding reciprocally")), qPrintable(seeding));
    QVERIFY2(seeding.contains(QStringLiteral("40.3 MB")), qPrintable(seeding));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM89Ui::offlineInventoryShowsOriginSeedingAndOlderDaemonFallback()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("OfflineInventoryPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> panel(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(panel != nullptr);
    panel->setParentItem(host.window.contentItem());
    panel->setSize(QSizeF(960, 700));
    QVERIFY(host.ready());
    QTest::qWait(20);

    panel->setProperty("items", QVariantList{provenanceItem(QStringLiteral("One"), true, 42300000ULL)});
    panel->setProperty("freshness", QVariantMap{
        {QStringLiteral("daemon_connected"), true},
        {QStringLiteral("daemon_seeding_supported"), true},
    });
    QTest::qWait(20);

    QCOMPARE(labelText(panel.get(), QStringLiteral("offlineInventoryAvailabilityLabel")),
             QStringLiteral("Available offline • Local Library"));
    QCOMPARE(labelText(panel.get(), QStringLiteral("offlineInventoryOriginalSourceLabel")),
             QStringLiteral("Downloaded from BitTorrent • RuTracker"));
    const QString seeding = labelText(panel.get(), QStringLiteral("offlineInventorySeedingStatus"));
    QVERIFY2(seeding.contains(QStringLiteral("Seeding reciprocally")), qPrintable(seeding));
    QVERIFY2(seeding.contains(QStringLiteral("MB")), qPrintable(seeding));
    QVERIFY2(!seeding.contains(QStringLiteral("Requires peerpolisd")), qPrintable(seeding));

    panel->setProperty("freshness", QVariantMap{
        {QStringLiteral("daemon_connected"), true},
        {QStringLiteral("daemon_seeding_supported"), false},
    });
    QTest::qWait(20);
    QCOMPARE(labelText(panel.get(), QStringLiteral("offlineInventorySeedingStatus")),
             QStringLiteral("Requires peerpolisd 0.66.0+"));

    QVariantMap notTorrent = provenanceItem(QStringLiteral("Two"), false, 0);
    notTorrent.insert(QStringLiteral("original_source_label"), QStringLiteral("YouTube Music"));
    notTorrent.insert(QStringLiteral("is_torrent_source"), false);
    panel->setProperty("items", QVariantList{notTorrent});
    panel->setProperty("freshness", QVariantMap{
        {QStringLiteral("daemon_connected"), true},
        {QStringLiteral("daemon_seeding_supported"), true},
    });
    QTest::qWait(20);
    QCOMPARE(labelText(panel.get(), QStringLiteral("offlineInventorySeedingStatus")),
             QStringLiteral("Not a torrent source"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM89Ui::librarySourcesQualitySectionRendersSortsAndEmptyState()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;

    auto component = harness.comp(QStringLiteral("MusicTasteView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(1100, 1600));
    QVERIFY(host.ready());
    QTest::qWait(30);

    const QString statsId = bridge.lastRequestIdFor(QStringLiteral("library.sources.stats"));
    QVERIFY(!statsId.isEmpty());
    QVariantMap ru{
        {QStringLiteral("source_key"), QStringLiteral("torznab:rutracker")},
        {QStringLiteral("provider_kind"), QStringLiteral("torznab")},
        {QStringLiteral("provider_name"), QStringLiteral("RuTracker")},
        {QStringLiteral("delivery"), QStringLiteral("swarm")},
        {QStringLiteral("display_label"), QStringLiteral("BitTorrent • RuTracker")},
        {QStringLiteral("tracks_in_library"), 54},
        {QStringLiteral("library_share_pct"), 45.0},
        {QStringLiteral("total_bytes"), 2100000000.0},
        {QStringLiteral("download_attempts"), 58},
        {QStringLiteral("download_successes"), 54},
        {QStringLiteral("download_failures"), 4},
        {QStringLiteral("success_rate_pct"), 93.1},
        {QStringLiteral("lossless_tracks"), 50},
        {QStringLiteral("lossy_tracks"), 4},
        {QStringLiteral("lossless_pct"), 92.6},
        {QStringLiteral("hi_res_tracks"), 12},
        {QStringLiteral("avg_bitrate_kbps"), 942},
        {QStringLiteral("dominant_codec"), QStringLiteral("FLAC")},
        {QStringLiteral("seeding_tracks"), 48},
        {QStringLiteral("uploaded_bytes"), 1020000000.0},
    };
    QVariantMap yt{
        {QStringLiteral("source_key"), QStringLiteral("youtube_music:youtube-music")},
        {QStringLiteral("provider_kind"), QStringLiteral("youtube_music")},
        {QStringLiteral("provider_name"), QStringLiteral("YouTube Music")},
        {QStringLiteral("delivery"), QStringLiteral("youtube_music")},
        {QStringLiteral("display_label"), QStringLiteral("YouTube Music")},
        {QStringLiteral("tracks_in_library"), 20},
        {QStringLiteral("library_share_pct"), 16.7},
        {QStringLiteral("total_bytes"), 320000000.0},
        {QStringLiteral("download_attempts"), 20},
        {QStringLiteral("download_successes"), 20},
        {QStringLiteral("download_failures"), 0},
        {QStringLiteral("success_rate_pct"), 100.0},
        {QStringLiteral("lossless_tracks"), 0},
        {QStringLiteral("lossy_tracks"), 20},
        {QStringLiteral("lossless_pct"), 0.0},
        {QStringLiteral("hi_res_tracks"), 0},
        {QStringLiteral("avg_bitrate_kbps"), 148},
        {QStringLiteral("dominant_codec"), QStringLiteral("OPUS")},
        {QStringLiteral("seeding_tracks"), 0},
        {QStringLiteral("uploaded_bytes"), 0.0},
    };
    QVariantMap unknown{
        {QStringLiteral("source_key"), QStringLiteral("unknown")},
        {QStringLiteral("provider_kind"), QStringLiteral("")},
        {QStringLiteral("provider_name"), QStringLiteral("")},
        {QStringLiteral("delivery"), QStringLiteral("")},
        {QStringLiteral("display_label"), QStringLiteral("Unknown / Legacy Import")},
        {QStringLiteral("tracks_in_library"), 8},
        {QStringLiteral("library_share_pct"), 6.7},
        {QStringLiteral("total_bytes"), 50000000.0},
        {QStringLiteral("download_attempts"), 0},
        {QStringLiteral("download_successes"), 0},
        {QStringLiteral("download_failures"), 0},
        {QStringLiteral("success_rate_pct"), 0.0},
        {QStringLiteral("lossless_tracks"), 0},
        {QStringLiteral("lossy_tracks"), 8},
        {QStringLiteral("lossless_pct"), 0.0},
        {QStringLiteral("hi_res_tracks"), 0},
        {QStringLiteral("avg_bitrate_kbps"), 192},
        {QStringLiteral("dominant_codec"), QStringLiteral("MP3")},
        {QStringLiteral("seeding_tracks"), 0},
        {QStringLiteral("uploaded_bytes"), 0.0},
    };
    bridge.reply(statsId, QStringLiteral("library.sources.stats"), QVariantMap{
        {QStringLiteral("daemon_seeding_supported"), true},
        {QStringLiteral("total_tracks"), 120},
        {QStringLiteral("total_bytes"), 4200000000.0},
        {QStringLiteral("known_provenance_tracks"), 112},
        {QStringLiteral("unknown_provenance_tracks"), 8},
        {QStringLiteral("total_seeding_tracks"), 64},
        {QStringLiteral("total_uploaded_bytes"), 1280000000.0},
        {QStringLiteral("sources"), QVariantList{ru, yt, unknown}},
    });
    QTest::qWait(40);

    QVERIFY(findByName(view.get(), QStringLiteral("librarySourcesQualitySection")) != nullptr);
    QCOMPARE(labelText(view.get(), QStringLiteral("librarySourcesTitle")), QStringLiteral("Library Sources & Quality"));
    QList<QQuickItem*> rows;
    collectByName(view.get(), QStringLiteral("librarySourceStatsRow"), rows);
    QCOMPARE(rows.size(), 3);
    QVERIFY2(labelText(view.get(), QStringLiteral("librarySourceDisplayLabel")).contains(QStringLiteral("RuTracker"))
             || labelText(rows.at(0), QStringLiteral("librarySourceDisplayLabel")).contains(QStringLiteral("RuTracker")),
             "ranked source row must show provider name");
    QList<QQuickItem*> successLabels;
    collectByName(view.get(), QStringLiteral("librarySourceSuccessLabel"), successLabels);
    QVERIFY(!successLabels.isEmpty());
    QVERIFY2(successLabels.at(0)->property("text").toString().contains(QStringLiteral("93.1%")),
             qPrintable(successLabels.at(0)->property("text").toString()));
    QList<QQuickItem*> qualityLabels;
    collectByName(view.get(), QStringLiteral("librarySourceQualityLabel"), qualityLabels);
    QVERIFY(!qualityLabels.isEmpty());
    QVERIFY2(qualityLabels.at(0)->property("text").toString().contains(QStringLiteral("FLAC")),
             qPrintable(qualityLabels.at(0)->property("text").toString()));
    QList<QQuickItem*> seedingLabels;
    collectByName(view.get(), QStringLiteral("librarySourceSeedingLabel"), seedingLabels);
    QVERIFY(!seedingLabels.isEmpty());
    QVERIFY2(seedingLabels.at(0)->property("text").toString().contains(QStringLiteral("seeding")),
             qPrintable(seedingLabels.at(0)->property("text").toString()));

    QQuickItem* successSort = findByName(view.get(), QStringLiteral("librarySourcesSort_success_rate"));
    QVERIFY(successSort != nullptr);
    QVERIFY(QMetaObject::invokeMethod(successSort, "click"));
    QTest::qWait(20);
    QCOMPARE(bridge.lastCallFor(QStringLiteral("library.sources.stats"))->params.value(QStringLiteral("sort")).toString(),
             QStringLiteral("success_rate"));
    const QString sortReq = bridge.lastRequestIdFor(QStringLiteral("library.sources.stats"));
    bridge.reply(sortReq, QStringLiteral("library.sources.stats"), QVariantMap{
        {QStringLiteral("daemon_seeding_supported"), true},
        {QStringLiteral("total_tracks"), 120},
        {QStringLiteral("sources"), QVariantList{ru, yt, unknown}},
    });
    QTest::qWait(30);
    rows.clear();
    collectByName(view.get(), QStringLiteral("librarySourceStatsRow"), rows);
    QCOMPARE(rows.size(), 3);
    QVERIFY2(labelText(rows.at(0), QStringLiteral("librarySourceDisplayLabel")).contains(QStringLiteral("YouTube Music")),
             qPrintable(labelText(rows.at(0), QStringLiteral("librarySourceDisplayLabel"))));

    QObject* accessible = accessibleAttached(successSort);
    QVERIFY(accessible != nullptr);
    QVERIFY(!accessible->property("name").toString().isEmpty());

    // Empty state explains where downloaded tracks will appear.
    view->setProperty("librarySourcesStats", QVariantMap{
        {QStringLiteral("daemon_seeding_supported"), true},
        {QStringLiteral("total_tracks"), 0},
        {QStringLiteral("sources"), QVariantList{}},
    });
    QTest::qWait(30);
    QQuickItem* empty = findByName(view.get(), QStringLiteral("librarySourcesEmpty"));
    QVERIFY(empty != nullptr);
    QVERIFY(empty->isVisible());
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM89Ui)
#include "test_m89_ui.moc"
