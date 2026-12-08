// UI Milestone 27.2 offscreen tests: Remote-Daemon Library Mirror settings,
// provenance badges, mirror reconcile/evict maintenance, and LibraryView mirror status pill.
// All state is fed through StubCoreBridge; no daemon and no network is involved.
#include "stub_core_bridge.h"

#include <QGuiApplication>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlEngine>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

void collectItems(QQuickItem* root, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    out.append(root);
    for (QQuickItem* child : root->childItems()) {
        collectItems(child, out);
    }
}

QQuickItem* firstItem(QQuickItem* root, const QString& objectName)
{
    if (root == nullptr) return nullptr;
    QList<QQuickItem*> items;
    collectItems(root, items);
    for (QQuickItem* item : items) {
        if (item->objectName() == objectName) {
            return item;
        }
    }
    return nullptr;
}

bool clickItem(QQuickItem* item)
{
    return item != nullptr && QMetaObject::invokeMethod(item, "clicked");
}

void verifyNoWarnings(const QList<QQmlError>& warnings)
{
    QStringList strings;
    for (const QQmlError& error : warnings) {
        strings.append(error.toString());
    }
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

QStringList labelTexts(QQuickItem* root)
{
    QStringList out;
    if (root == nullptr) return out;
    QList<QQuickItem*> items;
    collectItems(root, items);
    for (QQuickItem* item : items) {
        const QVariant text = item->property("text");
        if (text.isValid() && !text.toString().isEmpty()) {
            out.append(text.toString());
        }
    }
    return out;
}

class Harness {
public:
    Harness()
    {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }

    void expose(QObject* bridge, QObject* ctrl)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), ctrl);
    }

    std::unique_ptr<QQmlComponent> comp(const QString& name)
    {
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), name);
        return component;
    }

    QObject* singleton(const QString& typeName)
    {
        return engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"), typeName);
    }

    QVariant call(const QString& typeName, const QString& method, const QVariant& argument)
    {
        QObject* target = singleton(typeName);
        if (!target) return {};
        QVariant result;
        QMetaObject::invokeMethod(target, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, result),
                                  Q_ARG(QVariant, argument));
        return result;
    }

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    explicit Host(int width = 1100, int height = 800)
    {
        window.resize(width, height);
        window.show();
    }

    bool ready() { return QTest::qWaitForWindowExposed(&window); }

    void attach(QQuickItem* item)
    {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(window.width(), window.height()));
    }

    QQuickWindow window;
};

QQuickItem* createView(Harness& harness, Host& host, const QString& typeName)
{
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item == nullptr) {
        return nullptr;
    }
    host.attach(item);
    QTest::qWait(30);
    return item;
}

constexpr qint64 kMiB = 1048576;

QVariantMap makeMirrorStatus(bool localDaemon, bool enabled, const QString& dir,
                             const QString& defaultDir, const QString& dirOverride,
                             qint64 maxBytes, int presentItems, int totalItems,
                             qint64 totalBytes, int delibItems, qint64 delibBytes,
                             int evictItems, qint64 evictBytes, int dedupeHits,
                             int missingItems, int corruptItems)
{
    QVariantMap stats;
    stats.insert(QStringLiteral("mirror_dir"), dir);
    stats.insert(QStringLiteral("enabled"), enabled);
    stats.insert(QStringLiteral("max_bytes"), static_cast<double>(maxBytes));
    stats.insert(QStringLiteral("total_items"), totalItems);
    stats.insert(QStringLiteral("present_items"), presentItems);
    stats.insert(QStringLiteral("missing_items"), missingItems);
    stats.insert(QStringLiteral("corrupt_items"), corruptItems);
    stats.insert(QStringLiteral("total_bytes"), static_cast<double>(totalBytes));
    stats.insert(QStringLiteral("deliberate_items"), delibItems);
    stats.insert(QStringLiteral("deliberate_bytes"), static_cast<double>(delibBytes));
    stats.insert(QStringLiteral("evictable_items"), evictItems);
    stats.insert(QStringLiteral("evictable_bytes"), static_cast<double>(evictBytes));
    stats.insert(QStringLiteral("ref_count"), presentItems);
    stats.insert(QStringLiteral("dedupe_hits"), dedupeHits);
    stats.insert(QStringLiteral("shared_refs"), 1);
    stats.insert(QStringLiteral("free_bytes"), static_cast<double>(4096) * kMiB);
    stats.insert(QStringLiteral("disk_total_bytes"), static_cast<double>(16384) * kMiB);
    stats.insert(QStringLiteral("space_supported"), true);

    QVariantMap status;
    status.insert(QStringLiteral("local_daemon"), localDaemon);
    status.insert(QStringLiteral("daemon_connected"), true);
    status.insert(QStringLiteral("mirror_active"), !localDaemon && enabled);
    status.insert(QStringLiteral("enabled"), enabled);
    status.insert(QStringLiteral("dir"), dir);
    status.insert(QStringLiteral("default_dir"), defaultDir);
    status.insert(QStringLiteral("dir_override"), dirOverride);
    status.insert(QStringLiteral("max_bytes"), static_cast<double>(maxBytes));
    status.insert(QStringLiteral("min_max_bytes"), static_cast<double>(256) * kMiB);
    status.insert(QStringLiteral("stats"), stats);
    return status;
}

QVariantMap makeDownloadRow(const QString& id, const QString& provenance, const QString& libraryState)
{
    QVariantMap row;
    row.insert(QStringLiteral("download_id"), id);
    row.insert(QStringLiteral("scope_type"), QStringLiteral("album"));
    row.insert(QStringLiteral("scope_id"), QStringLiteral("alb-") + id);
    row.insert(QStringLiteral("scope_key"), QStringLiteral("album:alb-") + id);
    row.insert(QStringLiteral("kind"), QStringLiteral("album"));
    row.insert(QStringLiteral("title"), QStringLiteral("Album ") + id);
    row.insert(QStringLiteral("subtitle"), QStringLiteral("Artist"));
    row.insert(QStringLiteral("state"), QStringLiteral("completed"));
    row.insert(QStringLiteral("pin_kind"), QStringLiteral("deliberate"));
    row.insert(QStringLiteral("storage_provenance"), provenance);
    row.insert(QStringLiteral("library_state"), libraryState);
    row.insert(QStringLiteral("canonical_path"), QStringLiteral("Artist/Album [2024]/01 - Track.flac"));
    row.insert(QStringLiteral("total_tracks"), 1);
    row.insert(QStringLiteral("completed_tracks"), 1);
    row.insert(QStringLiteral("bytes_total"), 1024);
    row.insert(QStringLiteral("items"), QVariantList{});
    row.insert(QStringLiteral("actions"), QVariantMap{});
    return row;
}

} // namespace

class TestM27_2Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void settingsMirrorDormantVsActiveAndConfigActions()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());

        QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"));
        QVERIFY2(view != nullptr, "SettingsView failed to load");

        const QString statusReq = bridge.lastRequestIdFor(QStringLiteral("library.mirror.status"));
        QVERIFY(!statusReq.isEmpty());

        // 1. Co-located daemon -> Dormant (co-located)
        bridge.reply(statusReq, QStringLiteral("library.mirror.status"),
                     makeMirrorStatus(true, true, QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"),
                                      QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"), QString(),
                                      static_cast<qint64>(1024) * kMiB, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0));
        QTest::qWait(30);

        QQuickItem* card = firstItem(view, QStringLiteral("libraryMirrorCard"));
        QQuickItem* modeBadge = firstItem(view, QStringLiteral("mirrorModeBadge"));
        QQuickItem* pathLbl = firstItem(view, QStringLiteral("mirrorActivePathLabel"));
        QQuickItem* statsLbl = firstItem(view, QStringLiteral("mirrorStatsSummary"));
        QQuickItem* dedupeLbl = firstItem(view, QStringLiteral("mirrorDedupeSummary"));
        QVERIFY(card && modeBadge && pathLbl && statsLbl && dedupeLbl);
        QCOMPARE(modeBadge->property("stateName").toString(), QStringLiteral("Dormant (co-located)"));

        // 2. Remote daemon active -> Active (remote daemon)
        bridge.emitCoreEvent(QStringLiteral("library.mirror.updated"));
        QTest::qWait(20);
        const QString refreshReq = bridge.lastRequestIdFor(QStringLiteral("library.mirror.status"));
        QVERIFY(refreshReq != statusReq);
        bridge.reply(refreshReq, QStringLiteral("library.mirror.status"),
                     makeMirrorStatus(false, true, QStringLiteral("/mnt/mirror"),
                                      QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"),
                                      QStringLiteral("/mnt/mirror"),
                                      static_cast<qint64>(2048) * kMiB, 5, 6,
                                      static_cast<qint64>(300) * kMiB, 2, static_cast<qint64>(120) * kMiB,
                                      3, static_cast<qint64>(180) * kMiB, 4, 1, 0));
        QTest::qWait(30);

        QCOMPARE(modeBadge->property("stateName").toString(), QStringLiteral("Active (remote daemon)"));
        QVERIFY(pathLbl->property("text").toString().contains(QStringLiteral("/mnt/mirror")));
        QVERIFY(statsLbl->property("text").toString().contains(QStringLiteral("5 of 6")));
        QVERIFY(dedupeLbl->property("text").toString().contains(QStringLiteral("Dedupe hits: 4")));
        QVERIFY(dedupeLbl->property("text").toString().contains(QStringLiteral("Missing: 1")));

        // 3. Edit directory & click Apply -> library.mirror.setConfig({ dir })
        QQuickItem* dirField = firstItem(view, QStringLiteral("mirrorDirField"));
        QQuickItem* dirApply = firstItem(view, QStringLiteral("mirrorDirApplyButton"));
        QQuickItem* dirReset = firstItem(view, QStringLiteral("mirrorDirResetButton"));
        QVERIFY(dirField && dirApply && dirReset);
        dirField->setProperty("text", QStringLiteral("/tmp/new-mirror"));
        QTest::qWait(20);
        QVERIFY(dirApply->isEnabled());
        QVERIFY(clickItem(dirApply));
        QTest::qWait(20);

        const StubCoreBridge::Call* setDirCall = bridge.lastCallFor(QStringLiteral("library.mirror.setConfig"));
        QVERIFY(setDirCall != nullptr);
        QCOMPARE(setDirCall->params.value(QStringLiteral("dir")).toString(), QStringLiteral("/tmp/new-mirror"));
        bridge.reply(setDirCall->requestId, QStringLiteral("library.mirror.setConfig"),
                     makeMirrorStatus(false, true, QStringLiteral("/tmp/new-mirror"),
                                      QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"),
                                      QStringLiteral("/tmp/new-mirror"),
                                      static_cast<qint64>(2048) * kMiB, 5, 6,
                                      static_cast<qint64>(300) * kMiB, 2, static_cast<qint64>(120) * kMiB,
                                      3, static_cast<qint64>(180) * kMiB, 4, 1, 0));
        QTest::qWait(20);

        // 4. Edit max_bytes & click Apply limit -> library.mirror.setConfig({ max_bytes })
        QQuickItem* maxSpin = firstItem(view, QStringLiteral("mirrorMaxSizeMibSpin"));
        QQuickItem* maxApply = firstItem(view, QStringLiteral("mirrorMaxSizeApplyButton"));
        QVERIFY(maxSpin && maxApply);
        maxSpin->setProperty("value", 4096);
        QTest::qWait(20);
        QVERIFY(clickItem(maxApply));
        QTest::qWait(20);

        const StubCoreBridge::Call* setMaxCall = bridge.lastCallFor(QStringLiteral("library.mirror.setConfig"));
        QVERIFY(setMaxCall != nullptr);
        QCOMPARE(setMaxCall->params.value(QStringLiteral("max_bytes")).toDouble(), static_cast<double>(4096) * kMiB);
        bridge.reply(setMaxCall->requestId, QStringLiteral("library.mirror.setConfig"),
                     makeMirrorStatus(false, true, QStringLiteral("/tmp/new-mirror"),
                                      QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"),
                                      QStringLiteral("/tmp/new-mirror"),
                                      static_cast<qint64>(4096) * kMiB, 5, 6,
                                      static_cast<qint64>(300) * kMiB, 2, static_cast<qint64>(120) * kMiB,
                                      3, static_cast<qint64>(180) * kMiB, 4, 1, 0));
        QTest::qWait(20);

        // 5. Toggle mirrorEnabledSwitch off -> library.mirror.setConfig({ enabled: false })
        QQuickItem* enabledSwitch = firstItem(view, QStringLiteral("mirrorEnabledSwitch"));
        QVERIFY(enabledSwitch != nullptr);
        enabledSwitch->setProperty("checked", false);
        QTest::qWait(20);
        const StubCoreBridge::Call* setEnabledCall = bridge.lastCallFor(QStringLiteral("library.mirror.setConfig"));
        QVERIFY(setEnabledCall != nullptr);
        QCOMPARE(setEnabledCall->params.value(QStringLiteral("enabled")).toBool(), false);
        bridge.reply(setEnabledCall->requestId, QStringLiteral("library.mirror.setConfig"),
                     makeMirrorStatus(false, false, QStringLiteral("/tmp/new-mirror"),
                                      QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"),
                                      QStringLiteral("/tmp/new-mirror"),
                                      static_cast<qint64>(4096) * kMiB, 5, 6,
                                      static_cast<qint64>(300) * kMiB, 2, static_cast<qint64>(120) * kMiB,
                                      3, static_cast<qint64>(180) * kMiB, 4, 1, 0));
        QTest::qWait(20);
        QCOMPARE(modeBadge->property("stateName").toString(), QStringLiteral("Disabled"));

        // 6. Click Reconcile & Evict -> library.mirror.reconcile / library.mirror.evict
        QQuickItem* reconcileBtn = firstItem(view, QStringLiteral("mirrorReconcileButton"));
        QQuickItem* evictBtn = firstItem(view, QStringLiteral("mirrorEvictButton"));
        QQuickItem* statusLbl = firstItem(view, QStringLiteral("mirrorMaintenanceStatusLabel"));
        QVERIFY(reconcileBtn && evictBtn && statusLbl);

        QVERIFY(clickItem(reconcileBtn));
        QTest::qWait(20);
        const StubCoreBridge::Call* recCall = bridge.lastCallFor(QStringLiteral("library.mirror.reconcile"));
        QVERIFY(recCall != nullptr);
        QCOMPARE(recCall->params.value(QStringLiteral("dry_run")).toBool(), false);
        QCOMPARE(recCall->params.value(QStringLiteral("verify_hashes")).toBool(), true);
        bridge.reply(recCall->requestId, QStringLiteral("library.mirror.reconcile"), QVariantMap{
            {QStringLiteral("scanned"), 6},
            {QStringLiteral("present"), 5},
            {QStringLiteral("reattached"), 1},
            {QStringLiteral("missing"), 0},
            {QStringLiteral("corrupt"), 0},
            {QStringLiteral("orphans"), 2},
        });
        QTest::qWait(20);
        QVERIFY(statusLbl->isVisible());
        QVERIFY(statusLbl->property("text").toString().contains(QStringLiteral("6 scanned")));
        QVERIFY(statusLbl->property("text").toString().contains(QStringLiteral("1 reattached")));

        QVERIFY(clickItem(evictBtn));
        QTest::qWait(20);
        const StubCoreBridge::Call* evCall = bridge.lastCallFor(QStringLiteral("library.mirror.evict"));
        QVERIFY(evCall != nullptr);
        QCOMPARE(evCall->params.value(QStringLiteral("evict_all_cache")).toBool(), true);
        bridge.reply(evCall->requestId, QStringLiteral("library.mirror.evict"), QVariantMap{
            {QStringLiteral("evicted_items"), 3},
            {QStringLiteral("reclaimed_bytes"), static_cast<double>(180) * kMiB},
            {QStringLiteral("skipped_playing"), 0},
            {QStringLiteral("protected_deliberate"), 2},
        });
        QTest::qWait(20);
        QVERIFY(statusLbl->property("text").toString().contains(QStringLiteral("Evicted 3 item(s)")));
        QVERIFY(statusLbl->property("text").toString().contains(QStringLiteral("2 deliberate")));

        verifyNoWarnings(harness.warnings);
    }

    void downloadsProvenanceAndMirrorLocate()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());

        QQuickItem* view = createView(harness, host, QStringLiteral("DownloadsView"));
        QVERIFY2(view != nullptr, "DownloadsView failed to load");

        view->setProperty("rows", QVariantList{
            makeDownloadRow(QStringLiteral("m1"), QStringLiteral("mirror"), QStringLiteral("missing")),
            makeDownloadRow(QStringLiteral("d1"), QStringLiteral("daemon_library"), QStringLiteral("missing")),
            makeDownloadRow(QStringLiteral("l1"), QStringLiteral("legacy_offline"), QString()),
        });
        QTest::qWait(40);

        QQuickItem* provMirror = firstItem(view, QStringLiteral("downloadProvenanceBadge_m1"));
        QQuickItem* provDaemon = firstItem(view, QStringLiteral("downloadProvenanceBadge_d1"));
        QQuickItem* provLegacy = firstItem(view, QStringLiteral("downloadProvenanceBadge_l1"));
        QVERIFY(provMirror && provMirror->isVisible());
        QVERIFY(provDaemon && provDaemon->isVisible());
        QVERIFY(provLegacy && provLegacy->isVisible());
        QVERIFY(labelTexts(provMirror).contains(QStringLiteral("Mirrored locally")));
        QVERIFY(labelTexts(provDaemon).contains(QStringLiteral("Daemon library")));
        QVERIFY(labelTexts(provLegacy).contains(QStringLiteral("Legacy folder")));

        QQuickItem* locateMirror = firstItem(view, QStringLiteral("downloadLocate_m1"));
        QQuickItem* locateDaemon = firstItem(view, QStringLiteral("downloadLocate_d1"));
        QVERIFY(locateMirror && locateDaemon);
        QCOMPARE(locateMirror->property("text").toString(), QStringLiteral("Locate in mirror"));
        QCOMPARE(locateDaemon->property("text").toString(), QStringLiteral("Locate in library"));

        QVERIFY(clickItem(locateMirror));
        QTest::qWait(20);
        const StubCoreBridge::Call* recCall = bridge.lastCallFor(QStringLiteral("library.mirror.reconcile"));
        QVERIFY(recCall != nullptr);
        QCOMPARE(recCall->params.value(QStringLiteral("dry_run")).toBool(), false);
        QCOMPARE(bridge.requestCount(QStringLiteral("library.scan")), 0);
        bridge.reply(recCall->requestId, QStringLiteral("library.mirror.reconcile"), QVariantMap{
            {QStringLiteral("reattached"), 1},
            {QStringLiteral("missing"), 0},
        });
        QTest::qWait(20);

        QVERIFY(clickItem(locateDaemon));
        QTest::qWait(20);
        const StubCoreBridge::Call* scanCall = bridge.lastCallFor(QStringLiteral("library.scan"));
        QVERIFY(scanCall != nullptr);
        QCOMPARE(scanCall->params.value(QStringLiteral("dry_run")).toBool(), false);

        verifyNoWarnings(harness.warnings);
    }

    void libraryMirrorPillVisibilityAndProvenance()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());

        QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
        QVERIFY2(view != nullptr, "LibraryView failed to load");

        const QString statusReq = bridge.lastRequestIdFor(QStringLiteral("library.mirror.status"));
        QVERIFY(!statusReq.isEmpty());

        // Co-located -> pill hidden
        bridge.reply(statusReq, QStringLiteral("library.mirror.status"),
                     makeMirrorStatus(true, true, QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"),
                                      QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"), QString(),
                                      static_cast<qint64>(1024) * kMiB, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0));
        QTest::qWait(30);
        QQuickItem* pill = firstItem(view, QStringLiteral("libraryMirrorStatusBadge"));
        QVERIFY(pill != nullptr);
        QVERIFY(!pill->isVisible());

        // Remote mirror active via event -> pill visible
        bridge.emitCoreEvent(QStringLiteral("library.mirror.updated"));
        QTest::qWait(20);
        const QString refreshReq = bridge.lastRequestIdFor(QStringLiteral("library.mirror.status"));
        QVERIFY(refreshReq != statusReq);
        bridge.reply(refreshReq, QStringLiteral("library.mirror.status"),
                     makeMirrorStatus(false, true, QStringLiteral("/mnt/mirror"),
                                      QStringLiteral("/home/u/.local/share/peerpolis-music/mirror"),
                                      QString(), static_cast<qint64>(1024) * kMiB, 4, 4,
                                      static_cast<qint64>(200) * kMiB, 2, static_cast<qint64>(100) * kMiB,
                                      2, static_cast<qint64>(100) * kMiB, 1, 0, 0));
        QTest::qWait(30);
        QVERIFY(pill->isVisible());
        QVERIFY(pill->property("stateName").toString().contains(QStringLiteral("Mirror: 4 items")));

        // offline.list provenance populates libraryTrackProvenanceBadge
        const QString offlineReq = bridge.lastRequestIdFor(QStringLiteral("offline.list"));
        QVERIFY(!offlineReq.isEmpty());
        bridge.reply(offlineReq, QStringLiteral("offline.list"), QVariantMap{
            {QStringLiteral("pins"), QVariantList{
                QVariantMap{
                    {QStringLiteral("track_key"), QStringLiteral("rec-m1")},
                    {QStringLiteral("recording_mbid"), QStringLiteral("rec-m1")},
                    {QStringLiteral("status"), QStringLiteral("pinned")},
                    {QStringLiteral("pin_kind"), QStringLiteral("deliberate")},
                    {QStringLiteral("storage_provenance"), QStringLiteral("mirror")},
                }
            }}
        });
        const QString likedReq = bridge.lastRequestIdFor(QStringLiteral("library.liked.list"));
        bridge.reply(likedReq, QStringLiteral("library.liked.list"), QVariantMap{
            {QStringLiteral("tracks"), QVariantList{
                QVariantMap{
                    {QStringLiteral("track_key"), QStringLiteral("rec-m1")},
                    {QStringLiteral("recording_mbid"), QStringLiteral("rec-m1")},
                    {QStringLiteral("title"), QStringLiteral("Mirrored Song")},
                    {QStringLiteral("artist_name"), QStringLiteral("Artist")},
                    {QStringLiteral("album_title"), QStringLiteral("Album")},
                    {QStringLiteral("duration_ms"), 210000},
                    {QStringLiteral("availability_tier"), QStringLiteral("local")},
                }
            }}
        });
        QTest::qWait(40);

        QQuickItem* provBadge = firstItem(view, QStringLiteral("libraryTrackProvenanceBadge"));
        QVERIFY(provBadge != nullptr && provBadge->isVisible());
        QVERIFY(labelTexts(provBadge).contains(QStringLiteral("Mirrored locally")));

        verifyNoWarnings(harness.warnings);
    }

    void hintRegistryAndSettingsHelpCoverM27_2()
    {
        Harness harness;
        const QStringList requiredControls = {
            QStringLiteral("mirrorModeBadge"),
            QStringLiteral("mirrorEnabledSwitch"),
            QStringLiteral("mirrorDirField"),
            QStringLiteral("mirrorDirBrowseButton"),
            QStringLiteral("mirrorDirApplyButton"),
            QStringLiteral("mirrorDirResetButton"),
            QStringLiteral("mirrorMaxSizeMibSpin"),
            QStringLiteral("mirrorMaxSizeApplyButton"),
            QStringLiteral("mirrorReconcileButton"),
            QStringLiteral("mirrorEvictButton"),
            QStringLiteral("downloadProvenanceBadge_"),
            QStringLiteral("libraryMirrorStatusBadge"),
            QStringLiteral("libraryTrackProvenanceBadge"),
            QStringLiteral("libraryPlaylistProvenanceBadge"),
        };
        for (const QString& name : requiredControls) {
            const QVariantMap entry = harness.call(QStringLiteral("HintRegistry"),
                                                   QStringLiteral("entry"), name).toMap();
            QVERIFY2(!entry.isEmpty(), qPrintable(name + QStringLiteral(": missing from HintRegistry")));
        }

        const QStringList requiredHelpKeys = {
            QStringLiteral("library.mirror_enabled"),
            QStringLiteral("library.mirror_dir"),
            QStringLiteral("library.mirror_actions"),
            QStringLiteral("library.mirror_max_bytes"),
            QStringLiteral("library.mirror_maintenance"),
        };
        for (const QString& key : requiredHelpKeys) {
            QVERIFY2(harness.call(QStringLiteral("SettingsHelp"), QStringLiteral("has"), key).toBool(),
                     qPrintable(key + QStringLiteral(": missing from SettingsHelp")));
        }
    }
};

QTEST_MAIN(TestM27_2Ui)
#include "test_m27_2_ui.moc"
