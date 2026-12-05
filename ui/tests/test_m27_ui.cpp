// UI Milestone 27 offscreen tests: unified-library pin kinds, canonical paths,
// missing-state actions, daemon library settings and the legacy migration banner.
// All state is fed through the stub bridge; no daemon and no network is involved.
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
    if (root == nullptr) {
        return;
    }
    out.append(root);
    for (QQuickItem* child : root->childItems()) {
        collectItems(child, out);
    }
}

QList<QQuickItem*> allItems(QQuickItem* root)
{
    QList<QQuickItem*> out;
    collectItems(root, out);
    return out;
}

QQuickItem* firstItem(QQuickItem* root, const QString& objectName)
{
    for (QQuickItem* item : allItems(root)) {
        if (item->objectName() == objectName) {
            return item;
        }
    }
    return nullptr;
}

int countItems(QQuickItem* root, const QString& objectName)
{
    int count = 0;
    for (QQuickItem* item : allItems(root)) {
        if (item->objectName() == objectName) {
            ++count;
        }
    }
    return count;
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
    for (QQuickItem* item : allItems(root)) {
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

    void expose(QObject* bridge) { engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge); }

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

    QVariant call0(const QString& typeName, const QString& method)
    {
        QObject* target = singleton(typeName);
        if (!target) return {};
        QVariant result;
        QMetaObject::invokeMethod(target, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, result));
        return result;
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

QQuickItem* createView(Harness& harness, Host& host, const QString& typeName, bool& ok)
{
    auto component = harness.comp(typeName);
    ok = component->status() == QQmlComponent::Ready;
    if (!ok) {
        qWarning() << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item == nullptr) {
        ok = false;
        return nullptr;
    }
    item->setSize(QSizeF(1000, 760));
    host.attach(item);
    QTest::qWait(30);
    return item;
}

QVariantMap downloadRow(const QString& id, const QString& kind, const QString& canonical, const QString& missing)
{
    QVariantMap item;
    item.insert(QStringLiteral("track_key"), QStringLiteral("tk-") + id);
    item.insert(QStringLiteral("title"), QStringLiteral("Track ") + id);
    item.insert(QStringLiteral("state"), QStringLiteral("pinned"));
    item.insert(QStringLiteral("percent"), 100);
    item.insert(QStringLiteral("pin_kind"), kind);
    item.insert(QStringLiteral("canonical_path"), canonical);
    item.insert(QStringLiteral("library_state"), missing);
    QVariantMap row;
    row.insert(QStringLiteral("download_id"), id);
    row.insert(QStringLiteral("scope_type"), QStringLiteral("album"));
    row.insert(QStringLiteral("scope_id"), QStringLiteral("album-") + id);
    row.insert(QStringLiteral("scope_key"), QStringLiteral("album:album-") + id);
    row.insert(QStringLiteral("kind"), QStringLiteral("album"));
    row.insert(QStringLiteral("title"), QStringLiteral("Album ") + id);
    row.insert(QStringLiteral("subtitle"), QStringLiteral("Artist"));
    row.insert(QStringLiteral("state"), QStringLiteral("completed"));
    row.insert(QStringLiteral("pin_kind"), kind);
    row.insert(QStringLiteral("canonical_path"), canonical);
    row.insert(QStringLiteral("library_state"), missing);
    row.insert(QStringLiteral("total_tracks"), 1);
    row.insert(QStringLiteral("completed_tracks"), 1);
    row.insert(QStringLiteral("bytes_total"), 100);
    row.insert(QStringLiteral("items"), QVariantList { item });
    row.insert(QStringLiteral("actions"), QVariantMap {});
    return row;
}

} // namespace

class TestM27Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void downloadsPinKindBadgesFilterAndCanonicalPath()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("library"), true } }, QVariantMap {});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("DownloadsView"), ok);
        QVERIFY2(ok && view != nullptr, "DownloadsView failed to instantiate");

        const QString canonical = QStringLiteral("/data/library/Artist/Album [2020]/01 - Track.flac");
        view->setProperty("rows", QVariantList {
            downloadRow(QStringLiteral("d1"), QStringLiteral("deliberate"), canonical, QString()),
            downloadRow(QStringLiteral("d2"), QStringLiteral("auto_cache"), canonical, QStringLiteral("missing")),
        });
        QTest::qWait(40);

        QQuickItem* badge1 = firstItem(view, QStringLiteral("downloadPinKindBadge_d1"));
        QQuickItem* badge2 = firstItem(view, QStringLiteral("downloadPinKindBadge_d2"));
        QVERIFY(badge1 != nullptr && badge1->isVisible());
        QVERIFY(badge2 != nullptr && badge2->isVisible());
        QVERIFY(labelTexts(badge1).contains(QStringLiteral("Downloaded")));
        QVERIFY(labelTexts(badge2).contains(QStringLiteral("Auto-cache")));
        QVERIFY(firstItem(view, QStringLiteral("downloadMissingBadge_d2")) != nullptr);
        QQuickItem* canonicalPath = firstItem(view, QStringLiteral("downloadCanonicalPath_d2"));
        QVERIFY(canonicalPath != nullptr);
        QVERIFY(labelTexts(canonicalPath).join(QStringLiteral(" ")).contains(QStringLiteral("01 - Track.flac")));

        QQuickItem* filter = firstItem(view, QStringLiteral("downloadsPinKindFilter"));
        QVERIFY(filter != nullptr);
        view->setProperty("pinKindFilter", QStringLiteral("auto_cache"));
        QTest::qWait(40);
        QVERIFY(countItems(view, QStringLiteral("downloadPinKindBadge_d1")) == 0);
        QVERIFY(countItems(view, QStringLiteral("downloadPinKindBadge_d2")) == 1);

        QQuickItem* locate = firstItem(view, QStringLiteral("downloadLocate_d2"));
        QVERIFY(locate != nullptr);
        QVERIFY(clickItem(locate));
        QTest::qWait(20);
        const StubCoreBridge::Call* scan = bridge.lastCallFor(QStringLiteral("library.scan"));
        QVERIFY(scan != nullptr);
        QCOMPARE(scan->params.value(QStringLiteral("dry_run")).toBool(), false);
        verifyNoWarnings(harness.warnings);
    }

    void settingsLibraryCardAndMigrationBanner()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("library"), true } }, QVariantMap {});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"), ok);
        QVERIFY2(ok && view != nullptr, "SettingsView failed to instantiate");

        QVariantMap migration;
        migration.insert(QStringLiteral("total"), 3);
        migration.insert(QStringLiteral("pending"), 2);
        migration.insert(QStringLiteral("imported"), 1);
        migration.insert(QStringLiteral("duplicate"), 0);
        migration.insert(QStringLiteral("verified"), 1);
        migration.insert(QStringLiteral("deleted"), 0);
        migration.insert(QStringLiteral("failed"), 0);
        migration.insert(QStringLiteral("complete"), false);
        QVariantMap stats;
        stats.insert(QStringLiteral("items"), 12);
        stats.insert(QStringLiteral("bytes"), 1 << 20);
        stats.insert(QStringLiteral("dedupe_hits"), 4);
        stats.insert(QStringLiteral("duplicates_prevented_bytes"), 8 << 20);
        stats.insert(QStringLiteral("pins_deliberate"), 2);
        stats.insert(QStringLiteral("pins_auto_cache"), 3);
        stats.insert(QStringLiteral("pins_prefetch"), 1);
        QVariantMap config;
        config.insert(QStringLiteral("connected"), true);
        config.insert(QStringLiteral("supported"), true);
        config.insert(QStringLiteral("library_dir"), QStringLiteral("/data/library"));
        config.insert(QStringLiteral("active_library_dir"), QStringLiteral("/data/library"));
        config.insert(QStringLiteral("free_bytes"), 10 << 30);
        config.insert(QStringLiteral("marker_state"), QStringLiteral("ok"));
        config.insert(QStringLiteral("stats"), stats);
        config.insert(QStringLiteral("migration"), migration);
        view->setProperty("libraryConfig", config);
        view->setProperty("libraryStats", stats);
        view->setProperty("libraryActiveDir", QStringLiteral("/data/library"));
        view->setProperty("libraryConfiguredDir", QStringLiteral("/data/library"));
        view->setProperty("libraryMigration", migration);
        view->setProperty("libraryLoaded", true);
        view->setProperty("libraryConnected", true);
        view->setProperty("librarySupported", true);
        QTest::qWait(50);

        QQuickItem* card = firstItem(view, QStringLiteral("libraryCard"));
        QVERIFY(card != nullptr);
        QQuickItem* active = firstItem(view, QStringLiteral("libraryActivePath"));
        QVERIFY(active != nullptr);
        QVERIFY(labelTexts(view).join(QStringLiteral(" ")).contains(QStringLiteral("/data/library")));
        QVERIFY(firstItem(view, QStringLiteral("libraryStatsSummary")) != nullptr);
        QVERIFY(firstItem(view, QStringLiteral("libraryDuplicatesPrevented")) != nullptr);
        QQuickItem* migrationCard = firstItem(view, QStringLiteral("libraryMigrationCard"));
        QVERIFY(migrationCard != nullptr && migrationCard->isVisible());
        QVERIFY(firstItem(view, QStringLiteral("offlineDirLegacyNotice")) != nullptr);

        QQuickItem* import = firstItem(view, QStringLiteral("libraryMigrationImportButton"));
        QVERIFY(import != nullptr);
        QVERIFY(clickItem(import));
        QTest::qWait(20);
        const StubCoreBridge::Call* importCall = bridge.lastCallFor(QStringLiteral("library.importLegacy"));
        QVERIFY(importCall != nullptr);
        QCOMPARE(importCall->params.value(QStringLiteral("batch_size")).toInt(), 50);

        view->setProperty("libraryBusy", false);
        QTest::qWait(10);
        QQuickItem* cleanup = firstItem(view, QStringLiteral("libraryMigrationCleanupButton"));
        QVERIFY(cleanup != nullptr);
        QVERIFY(clickItem(cleanup));
        QTest::qWait(20);
        const StubCoreBridge::Call* cleanupCall = bridge.lastCallFor(QStringLiteral("library.cleanupLegacy"));
        QVERIFY(cleanupCall != nullptr);
        QCOMPARE(cleanupCall->params.value(QStringLiteral("confirm")).toBool(), true);
        verifyNoWarnings(harness.warnings);
    }

    void libraryPinKindFilterPresent()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("library"), true } }, QVariantMap {});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"), ok);
        QVERIFY2(ok && view != nullptr, "LibraryView failed to instantiate");
        view->setProperty("offlinePinKinds", QVariantMap {
            { QStringLiteral("tk-1"), QStringLiteral("deliberate") },
            { QStringLiteral("tk-2"), QStringLiteral("auto_cache") },
        });
        view->setProperty("pinnedTrackKeys", QVariantMap { { QStringLiteral("tk-1"), true } });
        QTest::qWait(40);
        QVERIFY(firstItem(view, QStringLiteral("libraryPinKindFilter")) != nullptr);
        verifyNoWarnings(harness.warnings);
    }

    void albumMissingBannerActions()
    {
        StubCoreBridge bridge;
        bridge.setCapabilities(true, QVariantMap { { QStringLiteral("library"), true } }, QVariantMap {});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());
        bool ok = false;
        QQuickItem* view = createView(harness, host, QStringLiteral("AlbumView"), ok);
        QVERIFY2(ok && view != nullptr, "AlbumView failed to instantiate");
        view->setProperty("albumMbid", QStringLiteral("mbid-1"));
        view->setProperty("libraryMissing", true);
        view->setProperty("missingPinnedCount", 2);
        QTest::qWait(50);
        QQuickItem* banner = firstItem(view, QStringLiteral("albumLibraryMissingBanner"));
        QVERIFY(banner != nullptr && banner->isVisible());
        QQuickItem* locate = firstItem(view, QStringLiteral("albumLocateInLibraryButton"));
        QVERIFY(locate != nullptr);
        QVERIFY(clickItem(locate));
        QTest::qWait(20);
        QVERIFY(bridge.lastCallFor(QStringLiteral("library.scan")) != nullptr);
        QVERIFY(firstItem(view, QStringLiteral("albumDownloadAgainButton")) != nullptr);
        verifyNoWarnings(harness.warnings);
    }

    void hintRegistryCoversM27Controls()
    {
        Harness harness;
        const QStringList required = {
            QStringLiteral("downloadsPinKindFilter"),
            QStringLiteral("downloadPinKindBadge_"),
            QStringLiteral("downloadMissingBadge_"),
            QStringLiteral("downloadCanonicalPath_"),
            QStringLiteral("downloadTrackPinKindBadge_"),
            QStringLiteral("downloadLocate_"),
            QStringLiteral("downloadAgain_"),
            QStringLiteral("libraryRefreshButton"),
            QStringLiteral("libraryFolderField"),
            QStringLiteral("libraryFolderBrowseButton"),
            QStringLiteral("libraryApplyButton"),
            QStringLiteral("libraryMigrationCard"),
            QStringLiteral("libraryMigrationImportButton"),
            QStringLiteral("libraryMigrationCleanupButton"),
            QStringLiteral("libraryMigrationComplete"),
            QStringLiteral("libraryActivePath"),
            QStringLiteral("libraryFreeSpace"),
            QStringLiteral("libraryStatsSummary"),
            QStringLiteral("libraryDuplicatesPrevented"),
            QStringLiteral("libraryPinsByKind"),
            QStringLiteral("libraryRestartNotice"),
            QStringLiteral("libraryCapabilityNotice"),
            QStringLiteral("offlineDirLegacyNotice"),
            QStringLiteral("libraryPinKindFilter"),
            QStringLiteral("libraryPinKindBadge"),
            QStringLiteral("albumLibraryMissingBanner"),
            QStringLiteral("albumLocateInLibraryButton"),
            QStringLiteral("albumDownloadAgainButton"),
        };
        QStringList failures;
        for (const QString& name : required) {
            const QVariantMap entry = harness.call(QStringLiteral("HintRegistry"),
                                                   QStringLiteral("entry"), name).toMap();
            if (entry.isEmpty()) {
                failures.append(name + QStringLiteral(": missing"));
                continue;
            }
            if (entry.value(QStringLiteral("screen")).toString().isEmpty()) {
                failures.append(name + QStringLiteral(": screen missing"));
            }
            const QString helpKey = entry.value(QStringLiteral("helpKey")).toString();
            if (!helpKey.isEmpty()
                && !harness.call(QStringLiteral("SettingsHelp"), QStringLiteral("has"), helpKey).toBool()) {
                failures.append(name + QStringLiteral(": unknown helpKey ") + helpKey);
            }
        }
        QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
    }
};

QTEST_MAIN(TestM27Ui)
#include "test_m27_ui.moc"
