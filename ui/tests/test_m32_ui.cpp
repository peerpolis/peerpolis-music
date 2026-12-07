// UI Milestone 32 offscreen tests: Debrid warm consent and the per-download
// "Cache on Debrid" action. Hermetic: StubCoreBridge replaces the Go core and no
// provider, daemon or network is contacted.
#include "test_keyboard_harness.h"

#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

namespace {

QQuickItem* findByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* hit = findByName(child, name)) return hit;
    }
    return nullptr;
}

class Host {
public:
    explicit Host(int width = 960, int height = 720)
    {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QVariantMap m32Candidate(const QString& id, const QString& name, bool capable, bool enabled, const QString& reason)
{
    QVariantMap candidate;
    candidate.insert("provider_id", id);
    candidate.insert("name", name);
    candidate.insert("capable", capable);
    candidate.insert("enabled", enabled);
    candidate.insert("reason", reason);
    return candidate;
}

QVariantMap m32Settings()
{
    QVariantMap data;
    data.insert("debrid_enabled", true);
    data.insert("mode", "manual");
    data.insert("max_concurrent_jobs", 2);
    data.insert("per_provider_cap", 1);
    data.insert("auto_download_after_cache", false);
    data.insert("cache_downloaded_torrents", false);
    data.insert("cache_provider_ids", QVariantList());
    data.insert("cache_candidates", QVariantList{
        m32Candidate("p1", "Real-Debrid", true, true, QString()),
        m32Candidate("p2", "Disabled Provider", true, false, QStringLiteral("This provider is disabled.")),
        m32Candidate("p3", "Unsupported Provider", false, true, QStringLiteral("This provider does not support server-side caching.")),
    });
    return data;
}

QVariantMap m32Row(const QString& id, const QString& state, const QString& mapState, const QString& mapID)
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
    row.insert("total_tracks", 2);
    row.insert("completed_tracks", 2);
    row.insert("failed_tracks", 0);
    row.insert("unmatched_tracks", 0);
    row.insert("bytes_total", 450000000);
    row.insert("items", QVariantList());
    row.insert("debrid_map_id", mapID);
    row.insert("debrid_map_state", mapState);
    QVariantMap actions;
    actions.insert("cancel", false);
    actions.insert("pause", false);
    actions.insert("resume", false);
    actions.insert("retry", false);
    actions.insert("verify", true);
    actions.insert("remove", true);
    actions.insert("cache_on_debrid", mapState == "mapped" || mapState == "failed" || mapState == "stale");
    row.insert("actions", actions);
    return row;
}

QVariantMap m32DownloadsPayload(const QVariantList& rows)
{
    QVariantMap data;
    data.insert("rows", rows);
    data.insert("counts", QVariantMap{
        {"active_tab", 0}, {"completed_tab", rows.size()}, {"failed_tab", 0},
    });
    data.insert("storage", QVariantMap{{"offline_dir", "/tmp/offline"}, {"used_bytes", 100}, {"free_bytes", 1000}});
    data.insert("bandwidth", QVariantMap{{"download_bps", 0}});
    return data;
}

} // namespace

class TestM32Ui : public QObject {
    Q_OBJECT

private slots:
    void settingsDefaultOffAndConsentSave();
    void providerChecklistReflectsCapability();
    void downloadsCacheActionSendsOnlyMappingID();
    void downloadsStatusCopyForMappingStates();
};

void TestM32Ui::settingsDefaultOffAndConsentSave()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("DebridCloudSettings"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> card(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(card != nullptr);
    card->setParentItem(host.window.contentItem());
    card->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QVERIFY(QMetaObject::invokeMethod(card.get(), "applySettings",
                                      Q_ARG(QVariant, QVariant::fromValue(m32Settings()))));
    QTest::qWait(30);

    auto* toggle = findByName(card.get(), "debridCloudWarmToggle");
    QVERIFY(toggle != nullptr);
    QCOMPARE(toggle->property("checked").toBool(), false);
    auto* note = findByName(card.get(), "debridCloudWarmCostNote");
    QVERIFY(note != nullptr);
    QCOMPARE(note->isVisible(), false);

    toggle->setProperty("checked", true);
    QVERIFY(QMetaObject::invokeMethod(card.get(), "saveSettings"));
    QTest::qWait(30);
    const StubCoreBridge::Call* call = bridge.lastCallFor("debrid.cloud.settings.set");
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value("cache_downloaded_torrents").toBool(), true);
    QCOMPARE(call->params.value("cache_provider_ids").toList().size(), 0);
    note = findByName(card.get(), "debridCloudWarmCostNote");
    QVERIFY(note != nullptr);
    QCOMPARE(note->isVisible(), true);
    m16::verifyNoWarnings(harness.warnings);
}

void TestM32Ui::providerChecklistReflectsCapability()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("DebridCloudSettings"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> card(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(card != nullptr);
    card->setParentItem(host.window.contentItem());
    card->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);
    QVERIFY(QMetaObject::invokeMethod(card.get(), "applySettings",
                                      Q_ARG(QVariant, QVariant::fromValue(m32Settings()))));
    QTest::qWait(30);

    auto* toggle = findByName(card.get(), "debridCloudWarmToggle");
    QVERIFY(toggle != nullptr);
    toggle->setProperty("checked", true);
    QTest::qWait(20);

    auto* capable = findByName(card.get(), "debridCloudWarmProvider_p1");
    auto* disabled = findByName(card.get(), "debridCloudWarmProvider_p2");
    auto* unsupported = findByName(card.get(), "debridCloudWarmProvider_p3");
    QVERIFY(capable != nullptr);
    QVERIFY(disabled != nullptr);
    QVERIFY(unsupported != nullptr);
    QCOMPARE(capable->property("enabled").toBool(), true);
    QCOMPARE(disabled->property("enabled").toBool(), false);
    QCOMPARE(unsupported->property("enabled").toBool(), false);

    QVERIFY(QMetaObject::invokeMethod(card.get(), "setWarmSelected",
                                      Q_ARG(QVariant, "p1"), Q_ARG(QVariant, true)));
    QVERIFY(QMetaObject::invokeMethod(card.get(), "saveSettings"));
    QTest::qWait(30);
    const StubCoreBridge::Call* call = bridge.lastCallFor("debrid.cloud.settings.set");
    QVERIFY(call != nullptr);
    const QVariantList ids = call->params.value("cache_provider_ids").toList();
    QCOMPARE(ids.size(), 1);
    QCOMPARE(ids.first().toString(), QStringLiteral("p1"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM32Ui::downloadsCacheActionSendsOnlyMappingID()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("DownloadsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QVariantList rows{m32Row("dl_1", "completed", "mapped", "dcm_1")};
    bridge.reply(bridge.lastRequestIdFor("downloads.list"), "downloads.list", m32DownloadsPayload(rows));
    QTest::qWait(40);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "switchTab", Q_ARG(QVariant, "completed")));
    bridge.reply(bridge.lastRequestIdFor("downloads.list"), "downloads.list", m32DownloadsPayload(rows));
    QTest::qWait(40);

    auto* button = findByName(view.get(), "downloadCacheDebrid_dl_1");
    QVERIFY(button != nullptr);
    QCOMPARE(button->isVisible(), true);
    const QPointF center = button->mapToScene(QPointF(button->width() / 2, button->height() / 2));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(30);

    const StubCoreBridge::Call* call = bridge.lastCallFor("debrid.cloud.submit");
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value("mapping_id").toString(), QStringLiteral("dcm_1"));
    QVERIFY(!call->params.contains("info_hash"));
    QVERIFY(!call->params.contains("provider_id"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM32Ui::downloadsStatusCopyForMappingStates()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("DownloadsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QVariantList rows{m32Row("dl_2", "completed", "cached", "dcm_2")};
    bridge.reply(bridge.lastRequestIdFor("downloads.list"), "downloads.list", m32DownloadsPayload(rows));
    QTest::qWait(40);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "switchTab", Q_ARG(QVariant, "completed")));
    bridge.reply(bridge.lastRequestIdFor("downloads.list"), "downloads.list", m32DownloadsPayload(rows));
    QTest::qWait(40);

    auto* label = findByName(view.get(), "downloadDebridMap_dl_2");
    QVERIFY(label != nullptr);
    QCOMPARE(label->isVisible(), true);
    QVERIFY(label->property("text").toString().contains(QStringLiteral("Cached on Debrid")));
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM32Ui)
#include "test_m32_ui.moc"
