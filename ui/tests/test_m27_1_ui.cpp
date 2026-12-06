// UI Milestone 27.1 offscreen tests: AlbumView missing-state wiring from the
// shell's offline.list projection, explicit-only re-download actions, and the
// Settings legacy-folder retirement flow. No daemon and no network involved.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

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

QList<QQuickItem*> allItems(QQuickItem* root)
{
    QList<QQuickItem*> out;
    if (root == nullptr) {
        return out;
    }
    QList<QQuickItem*> stack{root};
    while (!stack.isEmpty()) {
        QQuickItem* item = stack.takeLast();
        out.append(item);
        for (QQuickItem* child : item->childItems()) {
            stack.append(child);
        }
    }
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

QVariantMap missingProjection(int albumCount, const QString& albumKey, const QString& trackKey)
{
    QVariantMap keys;
    QVariantMap scopes;
    if (albumCount > 0) {
        keys.insert(albumKey, true);
        keys.insert(trackKey, true);
        scopes.insert(albumKey, albumCount);
    }
    QVariantMap projection;
    projection.insert(QStringLiteral("count"), albumCount);
    projection.insert(QStringLiteral("keys"), keys);
    projection.insert(QStringLiteral("scopes"), scopes);
    return projection;
}

QVariantMap offlineListPayload(const QVariantMap& projection)
{
    QVariantMap data;
    data.insert(QStringLiteral("pins"), QVariantList());
    data.insert(QStringLiteral("pinned_track_keys"), QVariantList{});
    data.insert(QStringLiteral("pinned_scopes"), QVariantList{});
    data.insert(QStringLiteral("pinned_scope_tracks"), QVariantMap());
    data.insert(QStringLiteral("stats"), QVariantMap());
    data.insert(QStringLiteral("missing_pinned"), projection);
    return data;
}

class Host {
public:
    explicit Host(int width = 1100, int height = 800)
    {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QQuickItem* createView(m16::Harness& harness, Host& host, const QString& typeName, bool& ok)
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
    item->setParentItem(host.window.contentItem());
    item->setSize(QSizeF(host.window.width(), host.window.height()));
    QTest::qWait(30);
    return item;
}

} // namespace

class TestM27_1Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void shellFeedsAlbumMissingBanner();
    void albumMissingBannerClearsAfterScan();
    void albumMissingActionsAreExplicitOnly();
    void albumMissingBannerSurvivesRouteReset();
    void settingsOffersLegacyRootRetirementWhenEmpty();
    void settingsHidesRetirementWhenNotEmpty();
    void settingsLegacyRootConfirmationSendsConfirmedCommand();
    void settingsLegacyRootAlreadyAbsent();
};

void TestM27_1Ui::shellFeedsAlbumMissingBanner()
{
    m16::MainFixture f;
    f.bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
    QVERIFY2(f.init(), "Main.qml failed to load");
    QQuickItem* album = f.findItem(QStringLiteral("albumView"));
    QVERIFY(album != nullptr);

    // Navigate before answering offline.list: this runs AlbumView's navigation
    // reset and proves the shell binding is not broken by internal writes.
    QVERIFY(f.loadAlbum(QStringLiteral("rg-1"), QStringLiteral("Missing Album"), 1));
    const QString offlineReq = f.window->property("reqOfflineListId").toString();
    QVERIFY(!offlineReq.isEmpty());
    f.bridge.reply(offlineReq, QStringLiteral("offline.list"),
                   offlineListPayload(missingProjection(1, QStringLiteral("album:rg-1"), QStringLiteral("rec-1"))));
    QTest::qWait(40);

    QCOMPARE(album->property("libraryMissing").toBool(), true);
    QCOMPARE(album->property("missingPinnedCount").toInt(), 1);
    const QVariant keys = album->property("missingPinnedKeys");
    QVERIFY(keys.toMap().contains(QStringLiteral("album:rg-1")));

    QQuickItem* banner = firstItem(album, QStringLiteral("albumLibraryMissingBanner"));
    QVERIFY2(banner != nullptr && banner->isVisible(), "missing banner did not render");
    QQuickItem* locate = firstItem(album, QStringLiteral("albumLocateInLibraryButton"));
    QVERIFY(locate != nullptr && locate->property("enabled").toBool());
    QCOMPARE(locate->property("text").toString(), QStringLiteral("Locate in library"));
    verifyNoWarnings(f.harness.warnings);
}

void TestM27_1Ui::albumMissingBannerClearsAfterScan()
{
    m16::MainFixture f;
    f.bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
    QVERIFY(f.init());
    QQuickItem* album = f.findItem(QStringLiteral("albumView"));
    QVERIFY(album != nullptr);
    QVERIFY(f.loadAlbum(QStringLiteral("rg-1"), QStringLiteral("Missing Album"), 1));
    const QString offlineReq = f.window->property("reqOfflineListId").toString();
    f.bridge.reply(offlineReq, QStringLiteral("offline.list"),
                   offlineListPayload(missingProjection(1, QStringLiteral("album:rg-1"), QStringLiteral("rec-1"))));
    QTest::qWait(40);
    QQuickItem* banner = firstItem(album, QStringLiteral("albumLibraryMissingBanner"));
    QVERIFY(banner != nullptr && banner->isVisible());

    QQuickItem* locate = firstItem(album, QStringLiteral("albumLocateInLibraryButton"));
    QVERIFY(clickItem(locate));
    QTest::qWait(20);
    const QString scanReq = f.bridge.lastRequestIdFor(QStringLiteral("library.scan"));
    QVERIFY(!scanReq.isEmpty());
    f.bridge.reply(scanReq, QStringLiteral("library.scan"),
                   QVariantMap{{QStringLiteral("reattached"), 1}, {QStringLiteral("missing"), 0}});
    QTest::qWait(40);

    const QString refreshReq = f.window->property("reqOfflineListId").toString();
    QVERIFY(!refreshReq.isEmpty());
    f.bridge.reply(refreshReq, QStringLiteral("offline.list"), offlineListPayload(missingProjection(0, QString(), QString())));
    QTest::qWait(40);

    QCOMPARE(album->property("libraryMissing").toBool(), false);
    QCOMPARE(album->property("missingPinnedCount").toInt(), 0);
    QVERIFY2(!banner->isVisible(), "banner did not clear after the scan refetch");
    verifyNoWarnings(f.harness.warnings);
}

void TestM27_1Ui::albumMissingActionsAreExplicitOnly()
{
    m16::MainFixture f;
    f.bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
    QVERIFY(f.init());
    QQuickItem* album = f.findItem(QStringLiteral("albumView"));
    QVERIFY(album != nullptr);
    QVERIFY(f.loadAlbum(QStringLiteral("rg-1"), QStringLiteral("Missing Album"), 1));
    const QString offlineReq = f.window->property("reqOfflineListId").toString();
    f.bridge.reply(offlineReq, QStringLiteral("offline.list"),
                   offlineListPayload(missingProjection(1, QStringLiteral("album:rg-1"), QStringLiteral("rec-1"))));
    QTest::qWait(40);

    // Merely showing the banner must not download or scan anything.
    QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), 0);
    QCOMPARE(f.bridge.requestCount(QStringLiteral("library.scan")), 0);
    QCOMPARE(f.bridge.requestCount(QStringLiteral("downloads.retry")), 0);

    QQuickItem* again = firstItem(album, QStringLiteral("albumDownloadAgainButton"));
    QVERIFY(again != nullptr);
    QVERIFY(clickItem(again));
    QTest::qWait(20);
    const StubCoreBridge::Call* pinCall = f.bridge.lastCallFor(QStringLiteral("offline.pin"));
    QVERIFY(pinCall != nullptr);
    QCOMPARE(pinCall->params.value(QStringLiteral("scope_type")).toString(), QStringLiteral("album"));
    QCOMPARE(pinCall->params.value(QStringLiteral("scope_id")).toString(), QStringLiteral("rg-1"));
    QCOMPARE(f.bridge.requestCount(QStringLiteral("downloads.retry")), 0);
    verifyNoWarnings(f.harness.warnings);
}

void TestM27_1Ui::albumMissingBannerSurvivesRouteReset()
{
    m16::MainFixture f;
    f.bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
    QVERIFY(f.init());
    QQuickItem* album = f.findItem(QStringLiteral("albumView"));
    QVERIFY(album != nullptr);
    QVERIFY(f.loadAlbum(QStringLiteral("rg-1"), QStringLiteral("Missing Album"), 1));
    const QString offlineReq = f.window->property("reqOfflineListId").toString();
    f.bridge.reply(offlineReq, QStringLiteral("offline.list"),
                   offlineListPayload(missingProjection(1, QStringLiteral("album:rg-1"), QStringLiteral("rec-1"))));
    QTest::qWait(40);
    QCOMPARE(album->property("libraryMissing").toBool(), true);

    // Leaving and re-entering the route re-runs resetForNavigation; the shell
    // binding must stay authoritative instead of being overwritten by the view.
    QVERIFY(f.navigateTo(QStringLiteral("Home"), QVariantMap()));
    QCOMPARE(album->property("libraryMissing").toBool(), false);
    QVERIFY(f.loadAlbum(QStringLiteral("rg-1"), QStringLiteral("Missing Album"), 1));
    QCOMPARE(album->property("libraryMissing").toBool(), true);
    QCOMPARE(album->property("missingPinnedCount").toInt(), 1);
    verifyNoWarnings(f.harness.warnings);
}

void TestM27_1Ui::settingsOffersLegacyRootRetirementWhenEmpty()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    bool ok = false;
    QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"), ok);
    QVERIFY2(ok && view != nullptr, "SettingsView failed to instantiate");

    view->setProperty("libraryMigration", QVariantMap{
        {QStringLiteral("total"), 3}, {QStringLiteral("pending"), 0},
        {QStringLiteral("complete"), true}});
    view->setProperty("libraryLegacyRoot", QVariantMap{
        {QStringLiteral("path"), QStringLiteral("/home/u/.local/share/peerpolis-music/offline")},
        {QStringLiteral("exists"), true}, {QStringLiteral("is_dir"), true},
        {QStringLiteral("is_symlink"), false}, {QStringLiteral("empty"), true},
        {QStringLiteral("file_count"), 0}, {QStringLiteral("dir_count"), 1},
        {QStringLiteral("truncated"), false}, {QStringLiteral("removable"), true}});
    view->setProperty("libraryLoaded", true);
    view->setProperty("libraryConnected", true);
    view->setProperty("librarySupported", true);
    QTest::qWait(40);

    QQuickItem* section = firstItem(view, QStringLiteral("libraryLegacyRootSection"));
    QVERIFY2(section != nullptr && section->isVisible(), "legacy root section missing");
    QQuickItem* emptyLabel = firstItem(view, QStringLiteral("libraryLegacyRootEmpty"));
    QVERIFY(emptyLabel != nullptr && emptyLabel->isVisible());
    QQuickItem* remove = firstItem(view, QStringLiteral("libraryRemoveLegacyRootButton"));
    QVERIFY(remove != nullptr && remove->isVisible() && remove->property("enabled").toBool());
    QCOMPARE(bridge.requestCount(QStringLiteral("library.removeLegacyRoot")), 0);
    verifyNoWarnings(harness.warnings);
}

void TestM27_1Ui::settingsHidesRetirementWhenNotEmpty()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    bool ok = false;
    QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"), ok);
    QVERIFY(ok && view != nullptr);

    view->setProperty("libraryMigration", QVariantMap{
        {QStringLiteral("total"), 3}, {QStringLiteral("pending"), 0},
        {QStringLiteral("complete"), true}});
    view->setProperty("libraryLegacyRoot", QVariantMap{
        {QStringLiteral("path"), QStringLiteral("/home/u/.local/share/peerpolis-music/offline")},
        {QStringLiteral("exists"), true}, {QStringLiteral("is_dir"), true},
        {QStringLiteral("is_symlink"), false}, {QStringLiteral("empty"), false},
        {QStringLiteral("file_count"), 2}, {QStringLiteral("dir_count"), 1},
        {QStringLiteral("truncated"), false}, {QStringLiteral("removable"), false}});
    view->setProperty("libraryLoaded", true);
    view->setProperty("libraryConnected", true);
    view->setProperty("librarySupported", true);
    QTest::qWait(40);

    QQuickItem* items = firstItem(view, QStringLiteral("libraryLegacyRootItems"));
    QVERIFY(items != nullptr && items->isVisible());
    QQuickItem* remove = firstItem(view, QStringLiteral("libraryRemoveLegacyRootButton"));
    QVERIFY(remove != nullptr && !remove->isVisible());
    QQuickItem* open = firstItem(view, QStringLiteral("libraryOpenLegacyRootButton"));
    QVERIFY(open != nullptr && open->isVisible());
    QCOMPARE(bridge.requestCount(QStringLiteral("library.removeLegacyRoot")), 0);
    verifyNoWarnings(harness.warnings);
}

void TestM27_1Ui::settingsLegacyRootConfirmationSendsConfirmedCommand()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    bool ok = false;
    QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"), ok);
    QVERIFY(ok && view != nullptr);

    const QString path = QStringLiteral("/home/u/.local/share/peerpolis-music/offline");
    view->setProperty("libraryMigration", QVariantMap{
        {QStringLiteral("total"), 3}, {QStringLiteral("pending"), 0},
        {QStringLiteral("complete"), true}});
    view->setProperty("libraryLegacyRoot", QVariantMap{
        {QStringLiteral("path"), path}, {QStringLiteral("exists"), true},
        {QStringLiteral("is_dir"), true}, {QStringLiteral("is_symlink"), false},
        {QStringLiteral("empty"), true}, {QStringLiteral("file_count"), 0},
        {QStringLiteral("dir_count"), 1}, {QStringLiteral("truncated"), false},
        {QStringLiteral("removable"), true}});
    view->setProperty("libraryLoaded", true);
    view->setProperty("libraryConnected", true);
    view->setProperty("librarySupported", true);
    QTest::qWait(40);

    QQuickItem* remove = firstItem(view, QStringLiteral("libraryRemoveLegacyRootButton"));
    QVERIFY(remove != nullptr);
    QVERIFY(clickItem(remove));
    QTest::qWait(20);
    QObject* dialog = view->findChild<QObject*>(QStringLiteral("libraryRemoveLegacyRootDialog"));
    QVERIFY(dialog != nullptr);
    QCOMPARE(dialog->property("opened").toBool(), true);

    QQuickItem* cancel = dialog->findChild<QQuickItem*>(QStringLiteral("libraryRemoveLegacyRootCancel"));
    QVERIFY(cancel != nullptr);
    QVERIFY(clickItem(cancel));
    QTest::qWait(20);
    QCOMPARE(bridge.requestCount(QStringLiteral("library.removeLegacyRoot")), 0);
    QCOMPARE(dialog->property("opened").toBool(), false);

    QVERIFY(clickItem(remove));
    QTest::qWait(20);
    QQuickItem* confirm = dialog->findChild<QQuickItem*>(QStringLiteral("libraryRemoveLegacyRootConfirm"));
    QVERIFY(confirm != nullptr);
    QVERIFY(clickItem(confirm));
    QTest::qWait(20);
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("library.removeLegacyRoot"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("confirm")).toBool(), true);
    QCOMPARE(call->params.value(QStringLiteral("path")).toString(), path);
    QCOMPARE(bridge.requestCount(QStringLiteral("library.removeLegacyRoot")), 1);
    verifyNoWarnings(harness.warnings);
}

void TestM27_1Ui::settingsLegacyRootAlreadyAbsent()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    bool ok = false;
    QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"), ok);
    QVERIFY(ok && view != nullptr);

    view->setProperty("libraryMigration", QVariantMap{
        {QStringLiteral("total"), 3}, {QStringLiteral("pending"), 0},
        {QStringLiteral("complete"), true}});
    view->setProperty("libraryLegacyRoot", QVariantMap{
        {QStringLiteral("path"), QStringLiteral("/home/u/.local/share/peerpolis-music/offline")},
        {QStringLiteral("exists"), false}, {QStringLiteral("is_dir"), false},
        {QStringLiteral("is_symlink"), false}, {QStringLiteral("empty"), false},
        {QStringLiteral("file_count"), 0}, {QStringLiteral("dir_count"), 0},
        {QStringLiteral("truncated"), false}, {QStringLiteral("removable"), false}});
    view->setProperty("libraryLoaded", true);
    view->setProperty("libraryConnected", true);
    view->setProperty("librarySupported", true);
    QTest::qWait(40);

    QQuickItem* removed = firstItem(view, QStringLiteral("libraryLegacyRootRemoved"));
    QVERIFY(removed != nullptr && removed->isVisible());
    QQuickItem* remove = firstItem(view, QStringLiteral("libraryRemoveLegacyRootButton"));
    QVERIFY(remove == nullptr || !remove->isVisible());
    QCOMPARE(bridge.requestCount(QStringLiteral("library.removeLegacyRoot")), 0);
    verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM27_1Ui)
#include "test_m27_1_ui.moc"
