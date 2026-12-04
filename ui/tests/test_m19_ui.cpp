#include <QtTest/QtTest>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>

#include "stub_core_bridge.h"

namespace {

void collectItemsByObjectName(QQuickItem* item, const QString& name, QList<QQuickItem*>& out)
{
    if (item == nullptr) {
        return;
    }
    if (item->objectName() == name) {
        out.append(item);
    }
    const auto children = item->childItems();
    for (QQuickItem* child : children) {
        collectItemsByObjectName(child, name, out);
    }
}

QList<QQuickItem*> findVisualItems(QQuickItem* root, const QString& name)
{
    QList<QQuickItem*> out;
    collectItemsByObjectName(root, name, out);
    return out;
}

void verifyNoQmlWarnings(const QList<QQmlError>& warnings)
{
    QStringList strings;
    for (const QQmlError& error : warnings) {
        strings.append(error.toString());
    }
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

class OffscreenHarness {
public:
    OffscreenHarness()
    {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }
    void expose(QObject* bridge)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
    }
    std::unique_ptr<QQmlComponent> componentFor(const QString& typeName)
    {
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return component;
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class ViewHost {
public:
    ViewHost()
    {
        window.resize(960, 720);
        window.show();
    }
    bool waitExposed() { return QTest::qWaitForWindowExposed(&window); }
    void attach(QQuickItem* item)
    {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(960, 720));
    }
    QQuickWindow window;
};

QVariantMap m19DebridPayload()
{
    QVariantList providers;
    QVariantMap provider;
    provider.insert(QStringLiteral("provider_id"), QStringLiteral("rd-1"));
    provider.insert(QStringLiteral("kind"), QStringLiteral("realdebrid"));
    provider.insert(QStringLiteral("name"), QStringLiteral("Real-Debrid"));
    provider.insert(QStringLiteral("priority"), 10);
    provider.insert(QStringLiteral("enabled"), true);
    provider.insert(QStringLiteral("cloud_supported"), true);
    provider.insert(QStringLiteral("plan"), QStringLiteral("premium"));
    provider.insert(QStringLiteral("plan_expires_in_days"), 45);
    provider.insert(QStringLiteral("reachable"), true);
    provider.insert(QStringLiteral("latency_ms_avg_rolling"), 180.0);
    provider.insert(QStringLiteral("jobs_active"), 1);
    provider.insert(QStringLiteral("jobs_ready"), 2);
    QVariantMap errors;
    errors.insert(QStringLiteral("auth"), 0);
    errors.insert(QStringLiteral("rate_limited"), 1);
    errors.insert(QStringLiteral("no_cache"), 2);
    errors.insert(QStringLiteral("unavailable"), 0);
    provider.insert(QStringLiteral("errors"), errors);
    providers.append(provider);

    QVariantList jobs;
    QVariantMap job;
    job.insert(QStringLiteral("job_id"), QStringLiteral("dcj_1"));
    job.insert(QStringLiteral("provider_id"), QStringLiteral("rd-1"));
    job.insert(QStringLiteral("provider_name"), QStringLiteral("Real-Debrid"));
    job.insert(QStringLiteral("album_title"), QStringLiteral("Discovery"));
    job.insert(QStringLiteral("status"), QStringLiteral("downloading"));
    job.insert(QStringLiteral("progress_percent"), 42);
    job.insert(QStringLiteral("wait_reason"), QStringLiteral("awaiting_metadata"));
    job.insert(QStringLiteral("error_text"), QStringLiteral(""));
    jobs.append(job);

    QVariantMap jobsCounts;
    jobsCounts.insert(QStringLiteral("queued"), 1);
    jobsCounts.insert(QStringLiteral("downloading"), 1);
    jobsCounts.insert(QStringLiteral("ready"), 2);
    jobsCounts.insert(QStringLiteral("error"), 0);
    jobsCounts.insert(QStringLiteral("canceled"), 0);
    jobsCounts.insert(QStringLiteral("total"), 4);
    QVariantMap slotMap;
    slotMap.insert(QStringLiteral("global_used"), 1);
    slotMap.insert(QStringLiteral("global_max"), 2);
    QVariantList slotProviders;
    QVariantMap slot;
    slot.insert(QStringLiteral("provider_id"), QStringLiteral("rd-1"));
    slot.insert(QStringLiteral("used"), 1);
    slot.insert(QStringLiteral("max"), 1);
    slotProviders.append(slot);
    slotMap.insert(QStringLiteral("providers"), slotProviders);
    QVariantMap cloud;
    cloud.insert(QStringLiteral("mode"), QStringLiteral("manual"));
    cloud.insert(QStringLiteral("max_concurrent_jobs"), 2);
    cloud.insert(QStringLiteral("per_provider_cap"), 1);
    cloud.insert(QStringLiteral("auto_download_after_cache"), false);
    cloud.insert(QStringLiteral("jobs"), jobsCounts);
    cloud.insert(QStringLiteral("slots"), slotMap);
    cloud.insert(QStringLiteral("active_jobs"), jobs);

    QVariantMap availability;
    availability.insert(QStringLiteral("checks"), 100);
    availability.insert(QStringLiteral("hits"), 55);
    availability.insert(QStringLiteral("misses"), 45);
    availability.insert(QStringLiteral("hit_rate_pct"), 55.0);
    availability.insert(QStringLiteral("errors"), 1);

    QVariantMap cache;
    cache.insert(QStringLiteral("entries"), 12);
    cache.insert(QStringLiteral("expired_entries"), 2);

    QVariantMap reciprocity;
    reciprocity.insert(QStringLiteral("streams_opened"), 7);
    reciprocity.insert(QStringLiteral("bytes_ingested_finalized"), 1048576);
    reciprocity.insert(QStringLiteral("bytes_ingested_pending"), 2048);
    reciprocity.insert(QStringLiteral("bytes_seeded_estimated"), 4096);
    reciprocity.insert(QStringLiteral("open_transfers"), 1);
    reciprocity.insert(QStringLiteral("stale"), true);

    QVariantMap debrid;
    debrid.insert(QStringLiteral("configured"), true);
    debrid.insert(QStringLiteral("enabled"), true);
    debrid.insert(QStringLiteral("daemon_connected"), false);
    debrid.insert(QStringLiteral("cloud"), cloud);
    debrid.insert(QStringLiteral("availability"), availability);
    debrid.insert(QStringLiteral("cache"), cache);
    debrid.insert(QStringLiteral("providers"), providers);
    debrid.insert(QStringLiteral("reciprocity"), reciprocity);
    return debrid;
}

} // namespace

class TestM19Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void m19DiagnosticsDebridPopulated()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(false);
        OffscreenHarness harness;
        harness.expose(&bridge);
        ViewHost host;
        QVERIFY(host.waitExposed());
        auto component = harness.componentFor(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(20);
        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);

        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        const QString statsId = bridge.lastRequestIdFor(QStringLiteral("debrid.stats"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");
        QVERIFY2(!statsId.isEmpty(), "debrid.stats was not requested");
        QVariantMap diag;
        diag.insert(QStringLiteral("daemon_connected"), false);
        diag.insert(QStringLiteral("nat_reachability"), QStringLiteral("UNKNOWN"));
        diag.insert(QStringLiteral("active_relay_addrs"), QVariantList{});
        diag.insert(QStringLiteral("active_swarms"), QVariantList{});
        diag.insert(QStringLiteral("debrid"), m19DebridPayload());
        bridge.reply(diagId, QStringLiteral("diagnostics.get"), diag);
        bridge.reply(statsId, QStringLiteral("debrid.stats"), m19DebridPayload());
        QTest::qWait(40);

        QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridProvidersCard")).size(), 1);
        QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridProviderHealthCard_rd-1")).size(), 1);
        QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridClearCacheButton")).size(), 1);
        QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridCloudJobRow_dcj_1")).size(), 1);
        QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridReciprocityCard")).size(), 1);
        QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridStaleBadge")).size(), 1);
        verifyNoQmlWarnings(harness.warnings);
    }

    void m19DiagnosticsClearCache()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(false);
        OffscreenHarness harness;
        harness.expose(&bridge);
        ViewHost host;
        QVERIFY(host.waitExposed());
        auto component = harness.componentFor(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(40);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        const QString statsId = bridge.lastRequestIdFor(QStringLiteral("debrid.stats"));
        bridge.reply(diagId, QStringLiteral("diagnostics.get"), QVariantMap{{QStringLiteral("debrid"), m19DebridPayload()}});
        bridge.reply(statsId, QStringLiteral("debrid.stats"), m19DebridPayload());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "clearDebridCache"));
        const QString clearId = bridge.lastRequestIdFor(QStringLiteral("debrid.cache.clear"));
        QVERIFY2(!clearId.isEmpty(), "debrid.cache.clear was not called");
        bridge.reply(clearId, QStringLiteral("debrid.cache.clear"), QVariantMap{
            {QStringLiteral("provider_id"), QString()},
            {QStringLiteral("cleared_entries"), 12},
            {QStringLiteral("cleared_memory"), 3},
            {QStringLiteral("stats"), m19DebridPayload()},
        });
        QTest::qWait(30);
        QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridAvailabilityCard")).size(), 1);
        verifyNoQmlWarnings(harness.warnings);
    }

    void m19DiagnosticsOffline()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(false);
        OffscreenHarness harness;
        harness.expose(&bridge);
        ViewHost host;
        QVERIFY(host.waitExposed());
        auto component = harness.componentFor(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(40);
        const QString statsId = bridge.lastRequestIdFor(QStringLiteral("debrid.stats"));
        QVariantMap stats = m19DebridPayload();
        bridge.reply(statsId, QStringLiteral("debrid.stats"), stats);
        QTest::qWait(30);
        QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridOfflineNotice")).size(), 1);
        verifyNoQmlWarnings(harness.warnings);
    }
};

QTEST_MAIN(TestM19Ui)
#include "test_m19_ui.moc"
