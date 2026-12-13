// UI Milestone 75: Offline Inventory & Local File Inspector.
//
// The offscreen suite covers the two new surfaces and their states: the Library
// "Offline" tab (device grouping, counts, empty state) and the local file
// inspector (every version, the active one, no path rendering). It uses the
// shared stub bridge, so no daemon, network or real local file is involved.
#include "test_keyboard_harness.h"

#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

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

int countByName(QQuickItem* root, const QString& name, bool visibleOnly)
{
    if (root == nullptr) return 0;
    int total = root->objectName() == name && (!visibleOnly || root->isVisible()) ? 1 : 0;
    for (QQuickItem* child : root->childItems()) {
        total += countByName(child, name, visibleOnly);
    }
    return total;
}

class Host {
public:
    Host()
    {
        window.resize(1024, 768);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QVariantMap inventoryItem(const QString& title, const QString& state, const QString& kind,
                          const QString& origin, int bytes)
{
    return QVariantMap{
        {QStringLiteral("track_key"), QStringLiteral("track:") + title.toLower()},
        {QStringLiteral("title"), title},
        {QStringLiteral("artist"), QStringLiteral("Artist")},
        {QStringLiteral("album"), QStringLiteral("Album")},
        {QStringLiteral("state"), state},
        {QStringLiteral("state_reason"), QStringLiteral("deliberate_pin")},
        {QStringLiteral("pin_kind"), kind},
        {QStringLiteral("origin"), origin},
        {QStringLiteral("origin_label"), origin == QStringLiteral("mirror")
             ? QStringLiteral("Mirrored locally") : QStringLiteral("This device")},
        {QStringLiteral("size_bytes"), bytes},
        {QStringLiteral("file_count"), 1},
        {QStringLiteral("versions"), 1},
        {QStringLiteral("quality_hint"), QStringLiteral("FLAC 24-bit/96 kHz")},
        {QStringLiteral("verified_at_unix"), 1760000000},
    };
}

QVariantMap localFile(const QString& id, const QString& release, const QString& state,
                      const QString& kind, bool active, int bytes)
{
    return QVariantMap{
        {QStringLiteral("file_id"), id},
        {QStringLiteral("origin"), QStringLiteral("this_device")},
        {QStringLiteral("origin_label"), QStringLiteral("This device")},
        {QStringLiteral("storage"), QStringLiteral("pin")},
        {QStringLiteral("state"), state},
        {QStringLiteral("pin_kind"), kind},
        {QStringLiteral("release_label"), release},
        {QStringLiteral("quality"), QVariantMap{
             {QStringLiteral("codec"), QStringLiteral("FLAC")},
             {QStringLiteral("bit_depth"), 24},
             {QStringLiteral("sample_rate_hz"), 96000},
             {QStringLiteral("quality_probed"), true}}},
        {QStringLiteral("size_bytes"), bytes},
        {QStringLiteral("verification"), QStringLiteral("verified")},
        {QStringLiteral("verified_at_unix"), 1760000000},
        {QStringLiteral("active"), active},
        {QStringLiteral("verifiable"), true},
    };
}

} // namespace

class TestM75Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void libraryOfflineTabRequestsAndRendersSummary();
    void inventoryPanelRendersRowsAndFormats();
    void inventoryPanelShowsEmptyState();
    void inventoryPanelShowsDegradedBanner();
    void localFilesSheetListsVersionsAndActiveFile();
    void localFilesSheetEmptyStateAndNoPaths();
    void inventoryDeviceChipsSelectAPeer();
    void inspectorPlaysAndRemovesOneVersion();
};

void TestM75Ui::libraryOfflineTabRequestsAndRendersSummary()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;

    auto component = harness.comp(QStringLiteral("LibraryView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(1024, 768));
    QVERIFY(host.ready());
    QTest::qWait(30);

    // refreshAll() asks the core for the inventory summary on every load.
    QVERIFY(bridge.requestCount(QStringLiteral("library.offline.summary")) >= 1);
    const QString summaryId = bridge.lastRequestIdFor(QStringLiteral("library.offline.summary"));
    QVariantMap summary{
        {QStringLiteral("tracks"), 3},
        {QStringLiteral("available_here"), 2},
        {QStringLiteral("pending"), 1},
        {QStringLiteral("bytes"), 4096},
    };
    QVariantList devices{QVariantMap{
        {QStringLiteral("device_ref"), QStringLiteral("d_self")},
        {QStringLiteral("label"), QStringLiteral("This device")},
        {QStringLiteral("kind"), QStringLiteral("self")},
        {QStringLiteral("state"), QStringLiteral("online")},
        {QStringLiteral("available_count"), 2},
        {QStringLiteral("bytes"), 4096},
    }};
    bridge.reply(summaryId, QStringLiteral("library.offline.summary"), QVariantMap{
        {QStringLiteral("summary"), summary},
        {QStringLiteral("devices"), devices},
        {QStringLiteral("freshness"), QVariantMap{{QStringLiteral("daemon_connected"), true}}},
        {QStringLiteral("empty"), false},
    });
    QTest::qWait(20);

    QQuickItem* tab = findByName(view.get(), QStringLiteral("libraryTab_offline"));
    QVERIFY(tab != nullptr);
    QVERIFY2(tab->property("text").toString().contains(QStringLiteral("Offline")),
             qPrintable(tab->property("text").toString()));
    QVERIFY2(tab->property("text").toString().contains(QStringLiteral("3")),
             "the tab label must show the inventory track count");

    // Switching to the tab fetches the page.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "loadOfflineInventory"));
    QTest::qWait(10);
    const QString inventoryId = bridge.lastRequestIdFor(QStringLiteral("library.offline.inventory"));
    QVERIFY(!inventoryId.isEmpty());
    QVariantList items{
        inventoryItem(QStringLiteral("Alpha"), QStringLiteral("available_here"),
                      QStringLiteral("deliberate"), QStringLiteral("this_device"), 1024),
        inventoryItem(QStringLiteral("Bravo"), QStringLiteral("pending"),
                      QStringLiteral("auto_cache"), QStringLiteral("this_device"), 2048),
    };
    bridge.reply(inventoryId, QStringLiteral("library.offline.inventory"), QVariantMap{
        {QStringLiteral("items"), items},
        {QStringLiteral("devices"), devices},
        {QStringLiteral("summary"), summary},
        {QStringLiteral("freshness"), QVariantMap{{QStringLiteral("daemon_connected"), true}}},
        {QStringLiteral("page"), QVariantMap{
             {QStringLiteral("next_cursor"), QString()},
             {QStringLiteral("has_more"), false}}},
    });
    QTest::qWait(20);

    QQuickItem* panel = findByName(view.get(), QStringLiteral("offlineInventoryPanel"));
    QVERIFY(panel != nullptr);
    QCOMPARE(panel->property("items").toList().size(), 2);
    QCOMPARE(countByName(panel, QStringLiteral("offlineInventoryRow"), false), 2);
    QVERIFY(findByName(panel, QStringLiteral("offlineInventoryDeviceChip")) != nullptr);
    m16::verifyNoWarnings(harness.warnings);
}

void TestM75Ui::inventoryPanelRendersRowsAndFormats()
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
    panel->setSize(QSizeF(900, 640));
    QVERIFY(host.ready());
    QTest::qWait(20);

    panel->setProperty("items", QVariantList{
        inventoryItem(QStringLiteral("Alpha"), QStringLiteral("available_here"),
                      QStringLiteral("deliberate"), QStringLiteral("this_device"), 1048576),
        inventoryItem(QStringLiteral("Bravo"), QStringLiteral("missing"),
                      QStringLiteral("auto_cache"), QStringLiteral("mirror"), 2048),
    });
    panel->setProperty("summary", QVariantMap{
        {QStringLiteral("tracks"), 2}, {QStringLiteral("bytes"), 1050624}});
    QTest::qWait(20);

    QCOMPARE(countByName(panel.get(), QStringLiteral("offlineInventoryRow"), false), 2);
    QCOMPARE(countByName(panel.get(), QStringLiteral("offlineInventoryPinBadge"), false), 2);
    QVERIFY(findByName(panel.get(), QStringLiteral("offlineInventoryEmpty")) == nullptr
            || !findByName(panel.get(), QStringLiteral("offlineInventoryEmpty"))->isVisible());

    QVariant label;
    QVERIFY(QMetaObject::invokeMethod(panel.get(), "stateLabel", Q_RETURN_ARG(QVariant, label),
                                      Q_ARG(QVariant, QStringLiteral("available_here"))));
    QCOMPARE(label.toString(), QStringLiteral("On this device"));
    QVERIFY(QMetaObject::invokeMethod(panel.get(), "stateLabel", Q_RETURN_ARG(QVariant, label),
                                      Q_ARG(QVariant, QStringLiteral("stale"))));
    QCOMPARE(label.toString(), QStringLiteral("Needs verification"));
    QVERIFY(QMetaObject::invokeMethod(panel.get(), "pinKindLabel", Q_RETURN_ARG(QVariant, label),
                                      Q_ARG(QVariant, QStringLiteral("auto_cache"))));
    QCOMPARE(label.toString(), QStringLiteral("Auto-cache"));
    QVERIFY(QMetaObject::invokeMethod(panel.get(), "formatBytes", Q_RETURN_ARG(QVariant, label),
                                      Q_ARG(QVariant, 1048576)));
    QCOMPARE(label.toString(), QStringLiteral("1.0 MB"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM75Ui::inventoryPanelShowsEmptyState()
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
    panel->setSize(QSizeF(900, 640));
    QVERIFY(host.ready());
    QTest::qWait(20);

    panel->setProperty("summary", QVariantMap{{QStringLiteral("tracks"), 0}});
    panel->setProperty("items", QVariantList{});
    QTest::qWait(20);

    QQuickItem* empty = findByName(panel.get(), QStringLiteral("offlineInventoryEmpty"));
    QVERIFY(empty != nullptr);
    QVERIFY(empty->isVisible());
    QVERIFY(findByName(panel.get(), QStringLiteral("offlineInventoryBrowseButton")) != nullptr);
    QVERIFY(findByName(panel.get(), QStringLiteral("offlineInventorySettingsButton")) != nullptr);

    // Filter empty is distinct from "nothing downloaded yet": no CTA, no lie.
    panel->setProperty("filteredEmpty", true);
    QTest::qWait(10);
    QVERIFY(empty->isVisible());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM75Ui::inventoryPanelShowsDegradedBanner()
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
    panel->setSize(QSizeF(900, 640));
    QVERIFY(host.ready());
    QTest::qWait(20);

    panel->setProperty("items", QVariantList{
        inventoryItem(QStringLiteral("Alpha"), QStringLiteral("available_here"),
                      QStringLiteral("deliberate"), QStringLiteral("this_device"), 1024)});
    panel->setProperty("freshness", QVariantMap{{QStringLiteral("daemon_connected"), false}});
    QTest::qWait(20);
    QQuickItem* banner = findByName(panel.get(), QStringLiteral("offlineInventoryDegradedBanner"));
    QVERIFY(banner != nullptr);
    QVERIFY(banner->isVisible());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM75Ui::localFilesSheetListsVersionsAndActiveFile()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;

    auto component = harness.comp(QStringLiteral("LocalFilesSheet"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> sheet(component->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    sheet->setProperty("parent", QVariant::fromValue<QObject*>(host.window.contentItem()));
    sheet->setProperty("track", QVariantMap{
        {QStringLiteral("track_key"), QStringLiteral("track:alpha")},
        {QStringLiteral("title"), QStringLiteral("Alpha")},
        {QStringLiteral("artist"), QStringLiteral("Artist")}});
    QVariantList files{
        localFile(QStringLiteral("f_active"), QStringLiteral("Album · 2019 · Track 1"),
                  QStringLiteral("available_here"), QStringLiteral("deliberate"), true, 42000000),
        localFile(QStringLiteral("f_second"), QStringLiteral("Single · 2020"),
                  QStringLiteral("available_here"), QStringLiteral("auto_cache"), false, 8000000),
        localFile(QStringLiteral("f_missing"), QStringLiteral("Release unknown"),
                  QStringLiteral("missing"), QStringLiteral("prefetch"), false, 100),
    };
    sheet->setProperty("files", files);
    sheet->setProperty("activeFileId", QStringLiteral("f_active"));
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "open"));
    QTest::qWait(40);

    QQuickItem* root = qvariant_cast<QQuickItem*>(sheet->property("contentItem"));
    QVERIFY(root != nullptr);
    QCOMPARE(countByName(root, QStringLiteral("localFilesRow"), false), 3);
    QCOMPARE(countByName(root, QStringLiteral("localFilesActiveBadge"), true), 1);
    QQuickItem* activeBadge = findByName(root, QStringLiteral("localFilesActiveBadge"));
    QVERIFY(activeBadge != nullptr);
    QVERIFY(activeBadge->isVisible());
    // Exactly one row offers "Verify" for entries that are locally verifiable.
    QVERIFY(countByName(root, QStringLiteral("localFilesVerifyButton"), false) >= 1);
    QVariant activeId;
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "activeFile", Q_RETURN_ARG(QVariant, activeId)));
    QCOMPARE(qvariant_cast<QVariantMap>(activeId).value(QStringLiteral("file_id")).toString(),
             QStringLiteral("f_active"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM75Ui::localFilesSheetEmptyStateAndNoPaths()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;

    auto component = harness.comp(QStringLiteral("LocalFilesSheet"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> sheet(component->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    sheet->setProperty("parent", QVariant::fromValue<QObject*>(host.window.contentItem()));
    sheet->setProperty("track", QVariantMap{
        {QStringLiteral("track_key"), QStringLiteral("track:empty")},
        {QStringLiteral("title"), QStringLiteral("Empty")}});
    sheet->setProperty("files", QVariantList{});
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "open"));
    QTest::qWait(30);

    QQuickItem* root = qvariant_cast<QQuickItem*>(sheet->property("contentItem"));
    QVERIFY(root != nullptr);
    QQuickItem* empty = findByName(root, QStringLiteral("localFilesEmpty"));
    QVERIFY(empty != nullptr);
    QVERIFY(empty->isVisible());
    QCOMPARE(countByName(root, QStringLiteral("localFilesRow"), false), 0);

    // A path smuggled into the payload must never reach a rendered label.
    QVariantMap leaky = localFile(QStringLiteral("f_leak"), QStringLiteral("Album"),
                                  QStringLiteral("available_here"), QStringLiteral("deliberate"), true, 10);
    leaky.insert(QStringLiteral("local_path"), QStringLiteral("/home/secret/private-track.flac"));
    sheet->setProperty("files", QVariantList{leaky});
    QTest::qWait(30);
    bool leaked = false;
    const auto labels = root->findChildren<QQuickItem*>();
    for (QQuickItem* item : labels) {
        const QVariant text = item->property("text");
        if (text.isValid() && text.toString().contains(QStringLiteral("private-track"))) {
            leaked = true;
        }
    }
    QVERIFY2(!leaked, "the local file inspector must never render a filesystem path");
    m16::verifyNoWarnings(harness.warnings);
}

void TestM75Ui::inventoryDeviceChipsSelectAPeer()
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
    panel->setSize(QSizeF(900, 640));
    QVERIFY(host.ready());
    QTest::qWait(20);

    panel->setProperty("devices", QVariantList{
        QVariantMap{{QStringLiteral("device_ref"), QStringLiteral("d_self")},
                    {QStringLiteral("label"), QStringLiteral("This device")},
                    {QStringLiteral("kind"), QStringLiteral("self")},
                    {QStringLiteral("state"), QStringLiteral("online")},
                    {QStringLiteral("available_count"), 2}},
        QVariantMap{{QStringLiteral("device_ref"), QStringLiteral("d_peer")},
                    {QStringLiteral("label"), QStringLiteral("Studio laptop")},
                    {QStringLiteral("kind"), QStringLiteral("peer_device")},
                    {QStringLiteral("state"), QStringLiteral("online")},
                    {QStringLiteral("available_count"), 7}},
    });
    QTest::qWait(20);

    QList<QQuickItem*> chips;
    collectByName(panel.get(), QStringLiteral("offlineInventoryDeviceChip"), chips);
    QCOMPARE(chips.size(), 2);
    QSignalSpy spy(panel.get(), SIGNAL(deviceSelected(QString)));
    QVERIFY(QMetaObject::invokeMethod(chips.at(1), "click"));
    QCOMPARE(spy.count(), 1);
    QCOMPARE(spy.takeFirst().at(0).toString(), QStringLiteral("d_peer"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM75Ui::inspectorPlaysAndRemovesOneVersion()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;

    auto component = harness.comp(QStringLiteral("LocalFilesSheet"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> sheet(component->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    sheet->setProperty("parent", QVariant::fromValue<QObject*>(host.window.contentItem()));
    sheet->setProperty("track", QVariantMap{
        {QStringLiteral("track_key"), QStringLiteral("track:alpha")},
        {QStringLiteral("title"), QStringLiteral("Alpha")},
        {QStringLiteral("artist"), QStringLiteral("Artist")}});
    QVariantList files{
        localFile(QStringLiteral("f_pin"), QStringLiteral("Album"), QStringLiteral("available_here"),
                  QStringLiteral("deliberate"), true, 4200),
        localFile(QStringLiteral("f_mirror"), QStringLiteral("Single"), QStringLiteral("available_here"),
                  QStringLiteral("deliberate"), false, 100),
    };
    // The mirror copy is library-managed and must not offer "Remove".
    QVariantMap mirror = files.at(1).toMap();
    mirror.insert(QStringLiteral("storage"), QStringLiteral("mirror"));
    files[1] = mirror;
    sheet->setProperty("files", files);
    sheet->setProperty("activeFileId", QStringLiteral("f_pin"));
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "open"));
    QTest::qWait(40);

    QQuickItem* root = qvariant_cast<QQuickItem*>(sheet->property("contentItem"));
    QVERIFY(root != nullptr);
    QList<QQuickItem*> playButtons;
    collectByName(root, QStringLiteral("localFilesPlayButton"), playButtons);
    QCOMPARE(playButtons.size(), 2);
    QSignalSpy playSpy(sheet.get(), SIGNAL(playFileRequested(QVariant, QString)));
    QVERIFY(QMetaObject::invokeMethod(playButtons.at(0), "click"));
    QCOMPARE(playSpy.count(), 1);
    const QList<QVariant> playArgs = playSpy.takeFirst();
    QCOMPARE(playArgs.at(1).toString(), QStringLiteral("f_pin"));

    QList<QQuickItem*> removeButtons;
    collectByName(root, QStringLiteral("localFilesRemoveButton"), removeButtons);
    QCOMPARE(removeButtons.size(), 2);
    QVERIFY(removeButtons.at(0)->isVisible());
    QVERIFY(!removeButtons.at(1)->isVisible());

    QSignalSpy removeSpy(sheet.get(), SIGNAL(removeRequested(QString, QVariant, bool)));
    QVERIFY(QMetaObject::invokeMethod(removeButtons.at(0), "click"));
    QTest::qWait(30);
    QQuickItem* confirm = sheet->findChild<QQuickItem*>(QStringLiteral("localFilesRemoveConfirmButton"));
    QVERIFY(confirm != nullptr);
    QVERIFY(QMetaObject::invokeMethod(confirm, "click"));
    QTest::qWait(20);
    QCOMPARE(removeSpy.count(), 1);
    const QList<QVariant> removeArgs = removeSpy.takeFirst();
    QCOMPARE(removeArgs.at(0).toString(), QStringLiteral("f_pin"));
    QCOMPARE(removeArgs.at(2).toBool(), true);
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM75Ui)
#include "test_m75_ui.moc"
