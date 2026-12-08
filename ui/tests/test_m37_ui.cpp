// UI Milestone 37 offscreen tests: Library auto-promotion policy editing,
// validation, budget/authority display, promotion & deduplication telemetry,
// capability degradation (<0.31.0 / <0.32.0), and HintRegistry/SettingsHelp coverage.
// Hermetic: StubCoreBridge replaces the Go core and no daemon/network is contacted.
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

QQuickItem* createSettingsView(Harness& harness, Host& host)
{
    auto component = harness.comp(QStringLiteral("SettingsView"));
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << component->errorString();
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

QVariantMap makePolicy(bool autoPromote, const QVariantList& origins,
                       int maxFileMib, int maxAlbumMib, int maxTotalMib,
                       int minFreeMib, int minFreePercent,
                       const QString& pinKind = QStringLiteral("auto_cache"))
{
    QVariantMap policy;
    policy.insert(QStringLiteral("auto_promote"), autoPromote);
    policy.insert(QStringLiteral("auto_promote_origins"), origins);
    policy.insert(QStringLiteral("auto_promote_max_file_bytes"), static_cast<double>(maxFileMib) * kMiB);
    policy.insert(QStringLiteral("auto_promote_max_album_bytes"), static_cast<double>(maxAlbumMib) * kMiB);
    policy.insert(QStringLiteral("auto_promote_max_total_bytes"), static_cast<double>(maxTotalMib) * kMiB);
    policy.insert(QStringLiteral("auto_promote_min_free_bytes"), static_cast<double>(minFreeMib) * kMiB);
    policy.insert(QStringLiteral("auto_promote_min_free_percent"), minFreePercent);
    policy.insert(QStringLiteral("auto_promote_pin_kind"), pinKind);
    return policy;
}

QVariantMap makeLibraryConfig(bool policySupported, const QVariantMap& policy,
                              bool policyRestartRequired = false,
                              const QString& policyMessage = QString())
{
    QVariantMap config;
    config.insert(QStringLiteral("connected"), true);
    config.insert(QStringLiteral("supported"), true);
    config.insert(QStringLiteral("library_dir"), QStringLiteral("/data/library"));
    config.insert(QStringLiteral("active_library_dir"), QStringLiteral("/data/library"));
    config.insert(QStringLiteral("free_bytes"), static_cast<double>(50) * 1024 * kMiB);
    config.insert(QStringLiteral("marker_state"), QStringLiteral("ok"));
    config.insert(QStringLiteral("stats"), QVariantMap{
        {QStringLiteral("items"), 10},
        {QStringLiteral("bytes"), static_cast<double>(500) * kMiB},
    });
    config.insert(QStringLiteral("migration"), QVariantMap{});
    config.insert(QStringLiteral("policy_supported"), policySupported);
    config.insert(QStringLiteral("policy_message"), policyMessage);
    config.insert(QStringLiteral("policy_restart_required"), policyRestartRequired);
    if (policySupported) {
        config.insert(QStringLiteral("policy"), policy);
        config.insert(QStringLiteral("auto_cache_max_total_bytes"),
                      policy.value(QStringLiteral("auto_promote_max_total_bytes")));
        config.insert(QStringLiteral("auto_cache_budget_authority"), QStringLiteral("library"));
    }
    return config;
}

QVariantMap makeDiagnosticsResponse(bool promotionSupported, const QVariantMap& telemetry = QVariantMap())
{
    QVariantMap diag;
    diag.insert(QStringLiteral("library_promotion_supported"), promotionSupported);
    if (promotionSupported) {
        diag.insert(QStringLiteral("library_promotion"), telemetry);
    }
    return diag;
}

} // namespace

class TestM37Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void loadTriggersLibraryConfigAndDiagnostics()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());

        QQuickItem* view = createSettingsView(harness, host);
        QVERIFY2(view != nullptr, "SettingsView failed to instantiate");

        const StubCoreBridge::Call* libCall = bridge.lastCallFor(QStringLiteral("library.config"));
        QVERIFY(libCall != nullptr);
        const StubCoreBridge::Call* diagCall = bridge.lastCallFor(QStringLiteral("diagnostics.get"));
        QVERIFY(diagCall != nullptr);
        QCOMPARE(diagCall->params.value(QStringLiteral("connections_limit")).toInt(), 1);
        QCOMPARE(diagCall->params.value(QStringLiteral("trackers_limit")).toInt(), 1);

        verifyNoWarnings(harness.warnings);
    }

    void policyControlsRenderLoadedStateAndRestartNotice()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());

        QQuickItem* view = createSettingsView(harness, host);
        QVERIFY(view != nullptr);

        const QVariantMap pol = makePolicy(
            true,
            QVariantList{QStringLiteral("debrid")},
            1024, 4096, 20480, 2048, 10,
            QStringLiteral("auto_cache"));
        bridge.reply(bridge.lastRequestIdFor(QStringLiteral("library.config")),
                     QStringLiteral("library.config"),
                     makeLibraryConfig(true, pol, true));
        QTest::qWait(40);

        QQuickItem* capNotice = firstItem(view, QStringLiteral("libraryPolicyCapabilityNotice"));
        QVERIFY(capNotice != nullptr);
        QVERIFY(!capNotice->isVisible());

        QQuickItem* budgetLabel = firstItem(view, QStringLiteral("libraryPolicyBudgetSummary"));
        QVERIFY(budgetLabel != nullptr && budgetLabel->isVisible());
        QVERIFY(budgetLabel->property("text").toString().contains(QStringLiteral("authority: library")));

        QQuickItem* restartNotice = firstItem(view, QStringLiteral("libraryPolicyRestartNotice"));
        QVERIFY(restartNotice != nullptr && restartNotice->isVisible());

        QQuickItem* autoSwitch = firstItem(view, QStringLiteral("libraryAutoPromoteSwitch"));
        QQuickItem* debridCheck = firstItem(view, QStringLiteral("libraryOriginDebridCheck"));
        QQuickItem* externalCheck = firstItem(view, QStringLiteral("libraryOriginExternalCheck"));
        QQuickItem* maxFileSpin = firstItem(view, QStringLiteral("libraryPolicyMaxFileMibSpin"));
        QQuickItem* maxAlbumSpin = firstItem(view, QStringLiteral("libraryPolicyMaxAlbumMibSpin"));
        QQuickItem* maxTotalSpin = firstItem(view, QStringLiteral("libraryPolicyMaxTotalMibSpin"));
        QQuickItem* minFreeSpin = firstItem(view, QStringLiteral("libraryPolicyMinFreeMibSpin"));
        QQuickItem* minPctSpin = firstItem(view, QStringLiteral("libraryPolicyMinFreePercentSpin"));
        QQuickItem* pinKindLbl = firstItem(view, QStringLiteral("libraryPolicyPinKindLabel"));
        QQuickItem* applyBtn = firstItem(view, QStringLiteral("libraryPolicyApplyButton"));
        QQuickItem* resetBtn = firstItem(view, QStringLiteral("libraryPolicyResetButton"));

        QVERIFY(autoSwitch && debridCheck && externalCheck);
        QVERIFY(maxFileSpin && maxAlbumSpin && maxTotalSpin && minFreeSpin && minPctSpin);
        QVERIFY(pinKindLbl && applyBtn && resetBtn);

        QCOMPARE(autoSwitch->property("checked").toBool(), true);
        QCOMPARE(debridCheck->property("checked").toBool(), true);
        QCOMPARE(externalCheck->property("checked").toBool(), false);
        QCOMPARE(maxFileSpin->property("value").toInt(), 1024);
        QCOMPARE(maxAlbumSpin->property("value").toInt(), 4096);
        QCOMPARE(maxTotalSpin->property("value").toInt(), 20480);
        QCOMPARE(minFreeSpin->property("value").toInt(), 2048);
        QCOMPARE(minPctSpin->property("value").toInt(), 10);
        QCOMPARE(pinKindLbl->property("text").toString(), QStringLiteral("auto_cache"));
        QVERIFY(!applyBtn->isEnabled());
        QVERIFY(!resetBtn->isEnabled());

        verifyNoWarnings(harness.warnings);
    }

    void policyEditingValidationResetAndApply()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());

        QQuickItem* view = createSettingsView(harness, host);
        QVERIFY(view != nullptr);

        const QVariantMap pol = makePolicy(
            true,
            QVariantList{QStringLiteral("debrid"), QStringLiteral("external")},
            512, 2048, 8192, 1024, 5);
        bridge.reply(bridge.lastRequestIdFor(QStringLiteral("library.config")),
                     QStringLiteral("library.config"),
                     makeLibraryConfig(true, pol, false));
        QTest::qWait(40);

        QQuickItem* debridCheck = firstItem(view, QStringLiteral("libraryOriginDebridCheck"));
        QQuickItem* externalCheck = firstItem(view, QStringLiteral("libraryOriginExternalCheck"));
        QQuickItem* maxFileSpin = firstItem(view, QStringLiteral("libraryPolicyMaxFileMibSpin"));
        QQuickItem* maxAlbumSpin = firstItem(view, QStringLiteral("libraryPolicyMaxAlbumMibSpin"));
        QQuickItem* maxTotalSpin = firstItem(view, QStringLiteral("libraryPolicyMaxTotalMibSpin"));
        QQuickItem* errLabel = firstItem(view, QStringLiteral("libraryPolicyValidationError"));
        QQuickItem* applyBtn = firstItem(view, QStringLiteral("libraryPolicyApplyButton"));
        QQuickItem* resetBtn = firstItem(view, QStringLiteral("libraryPolicyResetButton"));
        QVERIFY(debridCheck && externalCheck && maxFileSpin && maxAlbumSpin && maxTotalSpin && errLabel && applyBtn && resetBtn);

        // 1. max_file > max_album -> invalid
        maxFileSpin->setProperty("value", 3072);
        QTest::qWait(20);
        QVERIFY(view->property("libraryPolicyDirty").toBool());
        QVERIFY(!view->property("libraryPolicyValid").toBool());
        QVERIFY(errLabel->isVisible());
        QVERIFY(errLabel->property("text").toString().contains(QStringLiteral("Max file size cannot exceed max album size.")));
        QVERIFY(!applyBtn->isEnabled());
        QVERIFY(resetBtn->isEnabled());

        // Reset restores baseline
        QVERIFY(clickItem(resetBtn));
        QTest::qWait(20);
        QCOMPARE(maxFileSpin->property("value").toInt(), 512);
        QVERIFY(!view->property("libraryPolicyDirty").toBool());
        QVERIFY(view->property("libraryPolicyValid").toBool());
        QVERIFY(!errLabel->isVisible());

        // 2. max_album > max_total -> invalid
        maxAlbumSpin->setProperty("value", 9000);
        QTest::qWait(20);
        QVERIFY(errLabel->isVisible());
        QVERIFY(errLabel->property("text").toString().contains(QStringLiteral("Max album size cannot exceed total auto-cache budget.")));
        QVERIFY(!applyBtn->isEnabled());

        QVERIFY(clickItem(resetBtn));
        QTest::qWait(20);

        // 3. auto_promote=true with zero origins -> invalid
        debridCheck->setProperty("checked", false);
        externalCheck->setProperty("checked", false);
        QTest::qWait(20);
        QVERIFY(errLabel->isVisible());
        QVERIFY(errLabel->property("text").toString().contains(QStringLiteral("Select at least one auto-promotion origin")));
        QVERIFY(!applyBtn->isEnabled());

        // 4. Valid edit and Apply
        debridCheck->setProperty("checked", true);
        maxTotalSpin->setProperty("value", 16384);
        QTest::qWait(20);
        QVERIFY(!errLabel->isVisible());
        QVERIFY(view->property("libraryPolicyValid").toBool());
        QVERIFY(view->property("libraryPolicyDirty").toBool());
        QVERIFY(applyBtn->isEnabled());

        const int beforeConfigCalls = bridge.requestCount(QStringLiteral("library.config"));
        QVERIFY(clickItem(applyBtn));
        QTest::qWait(20);

        const StubCoreBridge::Call* setCall = bridge.lastCallFor(QStringLiteral("library.setConfig"));
        QVERIFY(setCall != nullptr);
        QVERIFY(!setCall->params.contains(QStringLiteral("library_dir")));
        QVERIFY(setCall->params.contains(QStringLiteral("policy")));
        const QVariantMap sentPolicy = setCall->params.value(QStringLiteral("policy")).toMap();
        QCOMPARE(sentPolicy.value(QStringLiteral("auto_promote")).toBool(), true);
        QCOMPARE(sentPolicy.value(QStringLiteral("auto_promote_origins")).toStringList(),
                 QStringList{QStringLiteral("debrid")});
        QCOMPARE(sentPolicy.value(QStringLiteral("auto_promote_max_total_bytes")).toDouble(),
                 static_cast<double>(16384) * kMiB);

        bridge.reply(setCall->requestId, QStringLiteral("library.setConfig"),
                     QVariantMap{{QStringLiteral("policy_restart_required"), false}});
        QTest::qWait(20);
        QVERIFY(bridge.requestCount(QStringLiteral("library.config")) > beforeConfigCalls);
        QVERIFY(view->property("statusMessage").toString().contains(QStringLiteral("Auto-promotion policy saved.")));

        verifyNoWarnings(harness.warnings);
    }

    void promotionTelemetryRendersCountersAndReasonMaps()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());

        QQuickItem* view = createSettingsView(harness, host);
        QVERIFY(view != nullptr);

        const QVariantMap pol = makePolicy(true, QVariantList{QStringLiteral("debrid")}, 1024, 4096, 20480, 2048, 5);
        bridge.reply(bridge.lastRequestIdFor(QStringLiteral("library.config")),
                     QStringLiteral("library.config"),
                     makeLibraryConfig(true, pol, false));

        QVariantMap telemetry;
        telemetry.insert(QStringLiteral("promoted_items_total"), 7);
        telemetry.insert(QStringLiteral("promoted_bytes_total"), 7000000);
        telemetry.insert(QStringLiteral("skipped_items_total"), 4);
        telemetry.insert(QStringLiteral("deferred_items_total"), 1);
        telemetry.insert(QStringLiteral("failed_items_total"), 2);
        telemetry.insert(QStringLiteral("evictions_total"), 3);
        telemetry.insert(QStringLiteral("evicted_bytes_total"), 3000000);
        telemetry.insert(QStringLiteral("preflight_dedupe_hits_total"), 5);
        telemetry.insert(QStringLiteral("preflight_dedupe_bytes_total"), 5000000);
        telemetry.insert(QStringLiteral("duplicate_items_total"), 2);
        telemetry.insert(QStringLiteral("library_dedupe_hits"), 9);
        telemetry.insert(QStringLiteral("library_duplicates_prevented_bytes"), 9000000);
        telemetry.insert(QStringLiteral("library_auto_cache_pins"), 11);
        telemetry.insert(QStringLiteral("skips_by_reason"), QVariantList{
            QVariantMap{{QStringLiteral("reason"), QStringLiteral("low_disk")}, {QStringLiteral("count"), 1}},
            QVariantMap{{QStringLiteral("reason"), QStringLiteral("exceeds_file_cap")}, {QStringLiteral("count"), 3}},
        });
        telemetry.insert(QStringLiteral("failures_by_reason"), QVariantList{});

        bridge.reply(bridge.lastRequestIdFor(QStringLiteral("diagnostics.get")),
                     QStringLiteral("diagnostics.get"),
                     makeDiagnosticsResponse(true, telemetry));
        QTest::qWait(40);

        QQuickItem* diagNotice = firstItem(view, QStringLiteral("libraryPromotionCapabilityNotice"));
        QVERIFY(diagNotice != nullptr);
        QVERIFY(!diagNotice->isVisible());

        QQuickItem* countsLabel = firstItem(view, QStringLiteral("libraryPromotionCountsSummary"));
        QQuickItem* dedupeLabel = firstItem(view, QStringLiteral("libraryPromotionDedupeSummary"));
        QQuickItem* skipsLabel = firstItem(view, QStringLiteral("libraryPromotionSkipsByReason"));
        QQuickItem* failsLabel = firstItem(view, QStringLiteral("libraryPromotionFailuresByReason"));
        QVERIFY(countsLabel && dedupeLabel && skipsLabel && failsLabel);
        QVERIFY(countsLabel->isVisible() && dedupeLabel->isVisible());
        QVERIFY(skipsLabel->isVisible() && failsLabel->isVisible());

        const QString countsText = countsLabel->property("text").toString();
        QVERIFY(countsText.contains(QStringLiteral("Promoted: 7")));
        QVERIFY(countsText.contains(QStringLiteral("Skipped: 4")));
        QVERIFY(countsText.contains(QStringLiteral("Deferred: 1")));
        QVERIFY(countsText.contains(QStringLiteral("Failed: 2")));
        QVERIFY(countsText.contains(QStringLiteral("Evicted: 3")));

        const QString dedupeText = dedupeLabel->property("text").toString();
        QVERIFY(dedupeText.contains(QStringLiteral("Pre-flight dedupe: 5")));
        QVERIFY(dedupeText.contains(QStringLiteral("Ingest duplicates: 2")));
        QVERIFY(dedupeText.contains(QStringLiteral("Persisted dedupe: 9")));
        QVERIFY(dedupeText.contains(QStringLiteral("Active auto-cache pins: 11")));

        QVERIFY(skipsLabel->property("text").toString().contains(QStringLiteral("exceeds_file_cap: 3, low_disk: 1")));
        QVERIFY(failsLabel->property("text").toString().contains(QStringLiteral("None")));

        verifyNoWarnings(harness.warnings);
    }

    void capabilityDegradationForOlderDaemonsAndDisconnect()
    {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        bridge.setCapabilities(true, QVariantMap{{QStringLiteral("library"), true}}, QVariantMap{});
        bridge.setCoreConnected(true);
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());

        QQuickItem* view = createSettingsView(harness, host);
        QVERIFY(view != nullptr);

        // < 0.31.0: policy_supported = false, < 0.32.0: library_promotion_supported = false
        bridge.reply(bridge.lastRequestIdFor(QStringLiteral("library.config")),
                     QStringLiteral("library.config"),
                     makeLibraryConfig(false, QVariantMap{}, false,
                                       QStringLiteral("Auto-promotion policy controls require peerpolisd 0.31.0 or newer.")));
        bridge.reply(bridge.lastRequestIdFor(QStringLiteral("diagnostics.get")),
                     QStringLiteral("diagnostics.get"),
                     makeDiagnosticsResponse(false));
        QTest::qWait(40);

        QQuickItem* policyNotice = firstItem(view, QStringLiteral("libraryPolicyCapabilityNotice"));
        QQuickItem* promoNotice = firstItem(view, QStringLiteral("libraryPromotionCapabilityNotice"));
        QQuickItem* autoSwitch = firstItem(view, QStringLiteral("libraryAutoPromoteSwitch"));
        QQuickItem* countsLabel = firstItem(view, QStringLiteral("libraryPromotionCountsSummary"));
        QVERIFY(policyNotice && promoNotice && autoSwitch && countsLabel);

        QVERIFY(policyNotice->isVisible());
        QVERIFY(policyNotice->property("message").toString().contains(QStringLiteral("0.31.0")));
        QVERIFY(!autoSwitch->isVisible());

        QVERIFY(promoNotice->isVisible());
        QVERIFY(promoNotice->property("message").toString().contains(QStringLiteral("0.32.0")));
        QVERIFY(!countsLabel->isVisible());

        // Disconnect daemon: policy & promotion state reset cleanly
        QVERIFY(QMetaObject::invokeMethod(view, "loadLibraryConfig"));
        QTest::qWait(20);
        const QVariantMap pol = makePolicy(true, QVariantList{QStringLiteral("debrid")}, 1024, 4096, 20480, 2048, 5);
        bridge.reply(bridge.lastRequestIdFor(QStringLiteral("library.config")),
                     QStringLiteral("library.config"),
                     makeLibraryConfig(true, pol, false));
        bridge.reply(bridge.lastRequestIdFor(QStringLiteral("diagnostics.get")),
                     QStringLiteral("diagnostics.get"),
                     makeDiagnosticsResponse(true, QVariantMap{{QStringLiteral("promoted_items_total"), 1}}));
        QTest::qWait(20);
        QVERIFY(view->property("libraryPolicySupported").toBool());
        QVERIFY(view->property("libraryPromotionSupported").toBool());

        bridge.setDaemonConnected(false);
        QTest::qWait(20);
        QVERIFY(!view->property("libraryPolicySupported").toBool());
        QVERIFY(!view->property("libraryPromotionLoaded").toBool());
        QVERIFY(!view->property("libraryPromotionSupported").toBool());

        verifyNoWarnings(harness.warnings);
    }

    void hintRegistryAndSettingsHelpCoverM37Controls()
    {
        Harness harness;
        const QStringList requiredControls = {
            QStringLiteral("libraryAutoPromoteSwitch"),
            QStringLiteral("libraryOriginDebridCheck"),
            QStringLiteral("libraryOriginExternalCheck"),
            QStringLiteral("libraryPolicyMaxFileMibSpin"),
            QStringLiteral("libraryPolicyMaxAlbumMibSpin"),
            QStringLiteral("libraryPolicyMaxTotalMibSpin"),
            QStringLiteral("libraryPolicyMinFreeMibSpin"),
            QStringLiteral("libraryPolicyMinFreePercentSpin"),
            QStringLiteral("libraryPolicyApplyButton"),
            QStringLiteral("libraryPolicyResetButton"),
            QStringLiteral("libraryPolicyCapabilityNotice"),
            QStringLiteral("libraryPolicyBudgetSummary"),
            QStringLiteral("libraryPolicyRestartNotice"),
            QStringLiteral("libraryPolicyPinKindLabel"),
            QStringLiteral("libraryPolicyValidationError"),
            QStringLiteral("libraryPromotionCapabilityNotice"),
            QStringLiteral("libraryPromotionCountsSummary"),
            QStringLiteral("libraryPromotionDedupeSummary"),
            QStringLiteral("libraryPromotionSkipsByReason"),
            QStringLiteral("libraryPromotionFailuresByReason"),
        };

        QStringList failures;
        for (const QString& name : requiredControls) {
            const QVariantMap entry = harness.call(QStringLiteral("HintRegistry"),
                                                   QStringLiteral("entry"), name).toMap();
            if (entry.isEmpty()) {
                failures.append(name + QStringLiteral(": missing in HintRegistry"));
                continue;
            }
            if (entry.value(QStringLiteral("schema")).toInt() != 2) {
                failures.append(name + QStringLiteral(": expected schema 2"));
            }
            if (entry.value(QStringLiteral("screen")).toString() != QStringLiteral("settings")) {
                failures.append(name + QStringLiteral(": expected screen settings"));
            }
            const QString helpKey = entry.value(QStringLiteral("helpKey")).toString();
            if (!helpKey.isEmpty()
                && !harness.call(QStringLiteral("SettingsHelp"), QStringLiteral("has"), helpKey).toBool()) {
                failures.append(name + QStringLiteral(": unknown helpKey ") + helpKey);
            }
        }

        const QStringList requiredHelpKeys = {
            QStringLiteral("library.auto_promote"),
            QStringLiteral("library.auto_promote_origins"),
            QStringLiteral("library.auto_promote_max_file_bytes"),
            QStringLiteral("library.auto_promote_max_album_bytes"),
            QStringLiteral("library.auto_promote_max_total_bytes"),
            QStringLiteral("library.auto_promote_min_free_bytes"),
            QStringLiteral("library.auto_promote_min_free_percent"),
            QStringLiteral("library.policy_actions"),
        };
        for (const QString& key : requiredHelpKeys) {
            if (!harness.call(QStringLiteral("SettingsHelp"), QStringLiteral("has"), key).toBool()) {
                failures.append(key + QStringLiteral(": missing in SettingsHelp"));
            }
        }

        QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
        verifyNoWarnings(harness.warnings);
    }
};

QTEST_MAIN(TestM37Ui)
#include "test_m37_ui.moc"
