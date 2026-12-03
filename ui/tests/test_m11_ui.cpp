// UI Milestone 11 P1 offscreen QML tests.
//
// These load the production QML views from the PeerPolis.Music module against the
// deterministic doubles in stub_core_bridge.h (context properties "coreBridge" and
// "audioController"). They assert zero QML warnings and the P1 invariants:
//   * AddonsView: masked/write-only Debrid token, capability notice, provider row/Test.
//   * SourcesPanel: Debrid delivery chip, "Not cached" chip, external_streams notice.
//   * SettingsView: prefetch/album-cache toggles persist the exact settings keys and the
//     album cache summary is refreshed from cache.album.status (event type only).
//
// Registration note (integrator): this target is intentionally NOT registered in
// ui/tests/CMakeLists.txt (owned by the C++/bridge task). Suggested registration:
//
//   qt_add_executable(test_m11_ui
//       test_m11_ui.cpp
//       stub_core_bridge.h
//   )
//   target_compile_options(test_m11_ui PRIVATE -Wall -Wextra)
//   target_link_libraries(test_m11_ui PRIVATE
//       peerpolis_music_ui
//       peerpolis_music_uiplugin
//       Qt6::Test
//   )
//   set_target_properties(test_m11_ui PROPERTIES
//       BUILD_RPATH "${MUSICCORE_LIB_DIR}"
//   )
//   add_test(NAME m11_ui COMMAND test_m11_ui)
//
// Run with: QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui -R m11_ui --output-on-failure

#include "stub_core_bridge.h"

#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

// Canonical copy from G3 (must stay in sync with Go FeatureDisabledMessage).
const QString kDebridUnsupported = QStringLiteral(
    "Debrid handoff is unavailable: this peerpolisd build does not expose the Debrid stream RPCs. "
    "Providers can still be configured, but they will be ignored until peerpolisd is upgraded.");
const QString kExternalStreamsUnsupported = QStringLiteral(
    "External torrent streaming is unavailable: this peerpolisd build does not expose the external "
    "stream RPCs. Upgrade peerpolisd to enable Tier 4 playback.");
const QString kCheckingPeerpolisd = QStringLiteral("Checking peerpolisd\u2026");
const QString kTier4InfoHash = QStringLiteral("0123456789abcdef0123456789abcdef01234567");
const QString kSecretToken = QStringLiteral("SECRET-TOKEN-VALUE-must-never-be-rendered");
const QString kStorageUnsupported = QStringLiteral(
    "Daemon storage settings require peerpolisd with Milestone 12. Paths cannot be changed from "
    "this client on this daemon.");
const QString kGlobalSharesUnsupported = QStringLiteral(
    "Global shared folders require peerpolisd with Milestone 12. This daemon is older; per-group "
    "share mounts still work.");
const QString kStorageNoMoveConfirmation = QStringLiteral(
    "This changes the configured location only. Existing pool/cache files are not moved. After "
    "restart, data in the old folder is reported as detached leases and storage GC will not sweep it.");

void collectItemsByObjectName(QQuickItem* root, const QString& name, QList<QQuickItem*>& out) {
    if (root == nullptr) {
        return;
    }
    if (root->objectName() == name) {
        out.append(root);
    }
    const QList<QQuickItem*> children = root->childItems();
    for (QQuickItem* child : children) {
        collectItemsByObjectName(child, name, out);
    }
}

QList<QQuickItem*> findVisualItems(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collectItemsByObjectName(root, name, out);
    return out;
}

QList<QQuickItem*> findVisibleItems(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    for (QQuickItem* item : findVisualItems(root, name)) {
        if (item->isVisible()) {
            out.append(item);
        }
    }
    return out;
}

QStringList allRenderedTexts(QQuickItem* root) {
    QStringList texts;
    if (root == nullptr) {
        return texts;
    }
    if (root->metaObject()->indexOfProperty("text") >= 0) {
        const QString text = root->property("text").toString();
        if (!text.isEmpty()) {
            texts.append(text);
        }
    }
    const QList<QQuickItem*> children = root->childItems();
    for (QQuickItem* child : children) {
        texts.append(allRenderedTexts(child));
    }
    return texts;
}

void collectWindowItems(QQuickItem* root, QList<QQuickItem*>& out) {
    if (root == nullptr) {
        return;
    }
    out.append(root);
    const QList<QQuickItem*> children = root->childItems();
    for (QQuickItem* child : children) {
        collectWindowItems(child, out);
    }
}

QVariantMap providerRecord(const QString& id, const QString& kind, const QString& name,
                           bool enabled, int priorityOrder, bool tokenSet, const QString& tokenHint) {
    QVariantMap provider;
    provider.insert(QStringLiteral("id"), id);
    provider.insert(QStringLiteral("kind"), kind);
    provider.insert(QStringLiteral("name"), name);
    provider.insert(QStringLiteral("base_url"), QString());
    provider.insert(QStringLiteral("enabled"), enabled);
    provider.insert(QStringLiteral("priority_order"), priorityOrder);
    provider.insert(QStringLiteral("token_set"), tokenSet);
    provider.insert(QStringLiteral("token_hint"), tokenHint);
    provider.insert(QStringLiteral("account_label"), QString());
    provider.insert(QStringLiteral("plan"), QString());
    provider.insert(QStringLiteral("last_test_at_unix"), static_cast<qint64>(0));
    provider.insert(QStringLiteral("last_test_ok"), false);
    provider.insert(QStringLiteral("last_error"), QString());
    return provider;
}

QString maskedTokenHint(const QString& hint) {
    return QStringLiteral("Saved ") + QString(4, QChar(0x2022)) + hint;
}

QObject* findQObject(QObject* root, const QString& name) {
    if (root == nullptr) {
        return nullptr;
    }
    return root->findChild<QObject*>(name);
}

QQuickItem* dialogContentItem(QObject* root, const QString& dialogObjectName) {
    QObject* dialog = findQObject(root, dialogObjectName);
    if (dialog == nullptr) {
        return nullptr;
    }
    return dialog->property("contentItem").value<QQuickItem*>();
}

QVariantMap globalShareRecord(const QString& id, const QString& title, const QString& localPath,
                              bool proactiveSeed = true) {
    QVariantMap share;
    share.insert(QStringLiteral("global_share_id"), id);
    share.insert(QStringLiteral("local_path"), localPath);
    share.insert(QStringLiteral("title"), title);
    share.insert(QStringLiteral("request_proactive_seed"), proactiveSeed);
    share.insert(QStringLiteral("created_at"), static_cast<qint64>(0));
    share.insert(QStringLiteral("updated_at"), static_cast<qint64>(0));
    share.insert(QStringLiteral("last_indexed_at"), static_cast<qint64>(0));
    share.insert(QStringLiteral("active_group_count"), 1);
    share.insert(QStringLiteral("pending_group_count"), 1);
    share.insert(QStringLiteral("error_group_count"), 0);
    share.insert(QStringLiteral("excluded_group_count"), 1);
    return share;
}

QVariantMap globalShareGroupRecord(const QString& shareId, const QString& groupId,
                                   const QString& groupName, const QString& tier, bool enabled,
                                   bool overridden, const QString& exclusionReason,
                                   const QString& state) {
    QVariantMap group;
    group.insert(QStringLiteral("global_share_id"), shareId);
    group.insert(QStringLiteral("group_id"), groupId);
    group.insert(QStringLiteral("group_name"), groupName);
    group.insert(QStringLiteral("tier"), tier);
    group.insert(QStringLiteral("enabled"), enabled);
    group.insert(QStringLiteral("overridden"), overridden);
    group.insert(QStringLiteral("exclusion_reason"), exclusionReason);
    group.insert(QStringLiteral("state"), state);
    group.insert(QStringLiteral("effective_visibility"), QStringLiteral("ISOLATED"));
    group.insert(QStringLiteral("manifest_id"), QString());
    group.insert(QStringLiteral("derived_mount_id"), QString());
    group.insert(QStringLiteral("last_error"), QString());
    group.insert(QStringLiteral("materialized_at"), static_cast<qint64>(0));
    group.insert(QStringLiteral("updated_at"), static_cast<qint64>(0));
    group.insert(QStringLiteral("warning"), QString());
    return group;
}

QVariantMap storagePathInfo(const QString& kind, const QString& path, const QString& defaultPath,
                            bool exists, bool writable, bool managed,
                            const QString& foreignStoreUuid = QString(),
                            const QString& error = QString()) {
    QVariantMap info;
    info.insert(QStringLiteral("kind"), kind);
    info.insert(QStringLiteral("path"), path);
    info.insert(QStringLiteral("default_path"), defaultPath);
    info.insert(QStringLiteral("exists"), exists);
    info.insert(QStringLiteral("writable"), writable);
    info.insert(QStringLiteral("free_bytes"), static_cast<qint64>(1000) * 1000 * 1000);
    info.insert(QStringLiteral("total_bytes"), static_cast<qint64>(4000) * 1000 * 1000);
    info.insert(QStringLiteral("used_bytes"), static_cast<qint64>(500) * 1000 * 1000);
    info.insert(QStringLiteral("tracked_bytes"), static_cast<qint64>(250) * 1000 * 1000);
    info.insert(QStringLiteral("error"), error);
    info.insert(QStringLiteral("managed"), managed);
    info.insert(QStringLiteral("foreign_store_uuid"), foreignStoreUuid);
    return info;
}

QVariantMap storageConfigRecord(bool restartRequired, bool dataDirReadOnly, qint64 detachedLeaseBytes,
                                bool mutationAllowed, const QString& blockedReason,
                                bool localDaemon) {
    QVariantMap config;
    config.insert(QStringLiteral("data"),
                  storagePathInfo(QStringLiteral("DATA_DIR"), QStringLiteral("/var/lib/peerpolis"),
                                  QStringLiteral("/var/lib/peerpolis"), true, true, true));
    config.insert(QStringLiteral("pool"),
                  storagePathInfo(QStringLiteral("POOL_DIR"), QStringLiteral("/old/pool"),
                                  QStringLiteral("/default/pool"), true, true, true));
    config.insert(QStringLiteral("cache"),
                  storagePathInfo(QStringLiteral("CACHE_DIR"), QStringLiteral("/old/cache"),
                                  QStringLiteral("/default/cache"), true, true, true));
    config.insert(QStringLiteral("manifests"),
                  storagePathInfo(QStringLiteral("MANIFESTS_DIR"),
                                  QStringLiteral("/var/lib/peerpolis/manifests"),
                                  QStringLiteral("/var/lib/peerpolis/manifests"), true, true, true));
    config.insert(QStringLiteral("config_path"), QStringLiteral("/etc/peerpolis/config.toml"));
    config.insert(QStringLiteral("active_pool_dir"), QStringLiteral("/old/pool"));
    config.insert(QStringLiteral("active_cache_dir"), QStringLiteral("/old/cache"));
    config.insert(QStringLiteral("configured_pool_dir"), QStringLiteral("/old/pool"));
    config.insert(QStringLiteral("configured_cache_dir"), QStringLiteral("/old/cache"));
    config.insert(QStringLiteral("restart_required"), restartRequired);
    config.insert(QStringLiteral("data_dir_read_only"), dataDirReadOnly);
    config.insert(QStringLiteral("warnings"), QVariantList{QStringLiteral("daemon lease warning")});
    config.insert(QStringLiteral("detached_lease_bytes"), detachedLeaseBytes);
    config.insert(QStringLiteral("store_uuid"), QStringLiteral("uuid-store-1"));
    config.insert(QStringLiteral("mutation_allowed"), mutationAllowed);
    config.insert(QStringLiteral("mutation_blocked_reason"), blockedReason);
    config.insert(QStringLiteral("local_daemon"), localDaemon);
    return config;
}

void verifyNoQmlWarnings(const QList<QQmlError>& warnings) {
    QStringList warningStrings;
    for (const QQmlError& error : warnings) {
        warningStrings.append(error.toString());
    }
    QVERIFY2(warnings.isEmpty(), qPrintable(warningStrings.join(QStringLiteral("\n"))));
}

class OffscreenHarness {
public:
    OffscreenHarness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }

    void expose(QObject* bridge, QObject* audioController) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), audioController);
    }

    std::unique_ptr<QQmlComponent> componentFor(const QString& typeName) {
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return component;
    }

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

// Creates a real (offscreen) window so bindings, layouts and delegates are polished.
class ViewHost {
public:
    ViewHost() {
        window.resize(960, 720);
        window.show();
    }

    bool waitExposed() { return QTest::qWaitForWindowExposed(&window); }

    void attach(QQuickItem* item) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(960, 720));
    }

    QQuickWindow window;
};

} // namespace

class TestM11Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void addonsDebridCardRendersMaskedTokenAndCapabilityNotice();
    void addonsDebridProviderActionsSendLockedCommands();
    void sourcesPanelRendersDeliveryProvenance();
    void settingsViewTogglesPersistExactKeysAndAlbumSummary();
    void debridCardHasNoSeedingToggle();
    // UI Milestone 11 P2
    void groupsViewGlobalSharesNoticeAndTriState();
    void groupsViewPreviewPlanAndForceOn();
    void groupsViewDerivedMountHasScopedActions();
    void settingsStorageRestartDetachedAndConfirmation();
    void settingsStorageRemoteDaemonDisabled();
};

void TestM11Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM11Ui::addonsDebridCardRendersMaskedTokenAndCapabilityNotice() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    QVariantMap tier4Candidate;
    tier4Candidate.insert(QStringLiteral("candidate_id"), QStringLiteral("cand-tier4"));
    tier4Candidate.insert(QStringLiteral("tier"), 4);
    tier4Candidate.insert(QStringLiteral("info_hash"), kTier4InfoHash);
    tier4Candidate.insert(QStringLiteral("delivery"), QStringLiteral("debrid"));
    audioController.resolvedCandidates = QVariantList{tier4Candidate};

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("AddonsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(20);

    // The Debrid card exists (between the subprocess plugins and Live Test cards).
    QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridProvidersCard")).size(), 1);

    // Token field is write-only: empty on load, password echo, no mouse selection.
    const QList<QQuickItem*> tokenFields = findVisualItems(view.get(), QStringLiteral("debridTokenField"));
    QCOMPARE(tokenFields.size(), 1);
    QQuickItem* tokenField = tokenFields.first();
    QCOMPARE(tokenField->property("text").toString(), QString());
    QCOMPARE(tokenField->property("echoMode").toInt(), 2); // TextInput.Password
    QCOMPARE(tokenField->property("selectByMouse").toBool(), false);
    QVERIFY((tokenField->property("inputMethodHints").toInt() & Qt::ImhHiddenText) != 0);

    // Capability notice: before the first probe it says "Checking peerpolisd…", never
    // the upgrade copy.
    const QList<QQuickItem*> notices = findVisualItems(view.get(), QStringLiteral("debridCapabilityNotice"));
    QCOMPARE(notices.size(), 1);
    QQuickItem* notice = notices.first();
    const QList<QQuickItem*> noticeTexts = findVisualItems(notice, QStringLiteral("capabilityNoticeText"));
    QCOMPARE(noticeTexts.size(), 1);
    QCOMPARE(noticeTexts.first()->property("text").toString(), kCheckingPeerpolisd);

    // Provider list reply: the row shows only the masked hint, never a token.
    const QString listRequestId = bridge.lastRequestIdFor(QStringLiteral("debrid.providers.list"));
    QVERIFY(!listRequestId.isEmpty());
    QVariantMap listReply;
    listReply.insert(QStringLiteral("providers"),
                     QVariantList{providerRecord(QStringLiteral("rd-main"), QStringLiteral("realdebrid"),
                                                 QStringLiteral("Real-Debrid"), true, 10, true,
                                                 QStringLiteral("a1b2"))});
    listReply.insert(QStringLiteral("debrid_enabled"), true);
    listReply.insert(QStringLiteral("prefer_debrid_over_swarm"), true);
    listReply.insert(QStringLiteral("supported"), false);
    listReply.insert(QStringLiteral("message"), QString());
    bridge.reply(listRequestId, QStringLiteral("debrid.providers.list"), listReply);
    QTest::qWait(30);

    QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridProviderRow_rd-main")).size(), 1);
    const QList<QQuickItem*> tokenHints = findVisibleItems(view.get(), QStringLiteral("debridTokenHint_rd-main"));
    QCOMPARE(tokenHints.size(), 1);
    QCOMPARE(tokenHints.first()->property("text").toString(), maskedTokenHint(QStringLiteral("a1b2")));

    // Static copy is present; Test button stays enabled even when the daemon lacks debrid.
    const QStringList texts = allRenderedTexts(view.get());
    QVERIFY(texts.contains(QStringLiteral("Reciprocal seeding is always on")));
    QVERIFY(texts.contains(QStringLiteral("Instant-cache only (no provider downloads)")));
    QVERIFY(texts.contains(QStringLiteral("Checking instant availability sends torrent info hashes to api.real-debrid.com.")));
    const QList<QQuickItem*> testButtons = findVisualItems(view.get(), QStringLiteral("debridTestButton"));
    QCOMPARE(testButtons.size(), 1);
    QVERIFY(testButtons.first()->property("enabled").toBool());

    // A probed-but-unsupported daemon renders the canonical debrid copy...
    QVariantMap supportedFeatures;
    supportedFeatures.insert(QStringLiteral("debrid"), false);
    QVariantMap capabilityMessages;
    capabilityMessages.insert(QStringLiteral("debrid"), kDebridUnsupported);
    bridge.setCapabilities(true, supportedFeatures, capabilityMessages);
    QTest::qWait(20);
    QCOMPARE(noticeTexts.first()->property("text").toString(), kDebridUnsupported);
    QCOMPARE(notice->property("visible").toBool(), true);

    // ...and hides once the feature is supported.
    supportedFeatures.insert(QStringLiteral("debrid"), true);
    capabilityMessages.insert(QStringLiteral("debrid"), QString());
    bridge.setCapabilities(true, supportedFeatures, capabilityMessages);
    QTest::qWait(20);
    QCOMPARE(notice->property("visible").toBool(), false);

    // Test uses the Tier 4 candidate's info hash when one is available.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "testDebridProvider",
                                      Q_ARG(QVariant, QStringLiteral("rd-main"))));
    const StubCoreBridge::Call* testCall = bridge.lastCallFor(QStringLiteral("debrid.test"));
    QVERIFY(testCall != nullptr);
    QCOMPARE(testCall->params.value(QStringLiteral("provider_id")).toString(), QStringLiteral("rd-main"));
    QCOMPARE(testCall->params.value(QStringLiteral("info_hash")).toString(), kTier4InfoHash);

    QVariantMap testData;
    testData.insert(QStringLiteral("success"), true);
    testData.insert(QStringLiteral("provider_id"), QStringLiteral("rd-main"));
    testData.insert(QStringLiteral("account_label"), QStringLiteral("user@example.org"));
    testData.insert(QStringLiteral("plan"), QStringLiteral("Premium"));
    testData.insert(QStringLiteral("expires_at_unix"), static_cast<qint64>(0));
    testData.insert(QStringLiteral("latency_ms"), 42);
    QVariantMap instantCache;
    instantCache.insert(QStringLiteral("checked"), true);
    instantCache.insert(QStringLiteral("cached"), true);
    instantCache.insert(QStringLiteral("message"), QString());
    testData.insert(QStringLiteral("instant_cache"), instantCache);
    bridge.reply(testCall->requestId, QStringLiteral("debrid.test"), testData);
    QTest::qWait(30);
    bool sawAccountOk = false;
    for (const QString& text : allRenderedTexts(view.get())) {
        if (text.startsWith(QStringLiteral("Account OK"))) {
            sawAccountOk = true;
        }
    }
    QVERIFY(sawAccountOk);

    // Saving a token sends it to the command only; it is never rendered and the field
    // is cleared after the save.
    QVERIFY(view->setProperty("debridFormToken", kSecretToken));
    QTest::qWait(10);
    QCOMPARE(tokenField->property("text").toString(), kSecretToken);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "saveDebridProvider"));
    const StubCoreBridge::Call* saveCall = bridge.lastCallFor(QStringLiteral("debrid.providers.save"));
    QVERIFY(saveCall != nullptr);
    QCOMPARE(saveCall->params.value(QStringLiteral("token")).toString(), kSecretToken);
    QVariantMap saveReply;
    saveReply.insert(QStringLiteral("provider"),
                     providerRecord(QStringLiteral("rd-main"), QStringLiteral("realdebrid"),
                                    QStringLiteral("Real-Debrid"), true, 10, true, QStringLiteral("a1b2")));
    bridge.reply(saveCall->requestId, QStringLiteral("debrid.providers.save"), saveReply);
    QTest::qWait(30);
    QCOMPARE(tokenField->property("text").toString(), QString());
    for (const QString& text : allRenderedTexts(view.get())) {
        QVERIFY2(!text.contains(kSecretToken), qPrintable(text));
    }

    verifyNoQmlWarnings(harness.warnings);
}

void TestM11Ui::addonsDebridProviderActionsSendLockedCommands() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("AddonsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(20);

    QVariantList providers{
        providerRecord(QStringLiteral("rd-main"), QStringLiteral("realdebrid"),
                       QStringLiteral("Real-Debrid"), true, 10, true, QStringLiteral("a1b2")),
        providerRecord(QStringLiteral("tb-main"), QStringLiteral("torbox"),
                       QStringLiteral("TorBox"), true, 20, true, QStringLiteral("c3d4")),
    };
    QVERIFY(view->setProperty("debridProviders", providers));
    QTest::qWait(20);
    QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridProviderRow_rd-main")).size(), 1);
    QCOMPARE(findVisualItems(view.get(), QStringLiteral("debridProviderRow_tb-main")).size(), 1);

    // Reorder sends the full ordered id list.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "moveDebridProvider",
                                      Q_ARG(QVariant, 1), Q_ARG(QVariant, QStringLiteral("up"))));
    const StubCoreBridge::Call* reorderCall = bridge.lastCallFor(QStringLiteral("debrid.providers.reorder"));
    QVERIFY(reorderCall != nullptr);
    const QVariantList reorderedIds = reorderCall->params.value(QStringLiteral("ids")).toList();
    QCOMPARE(reorderedIds.size(), 2);
    QCOMPARE(reorderedIds.at(0).toString(), QStringLiteral("tb-main"));
    QCOMPARE(reorderedIds.at(1).toString(), QStringLiteral("rd-main"));

    // Toggle sends {id, enabled}.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "toggleDebridProvider",
                                      Q_ARG(QVariant, QStringLiteral("rd-main")), Q_ARG(QVariant, false)));
    const StubCoreBridge::Call* toggleCall = bridge.lastCallFor(QStringLiteral("debrid.providers.toggle"));
    QVERIFY(toggleCall != nullptr);
    QCOMPARE(toggleCall->params.value(QStringLiteral("id")).toString(), QStringLiteral("rd-main"));
    QCOMPARE(toggleCall->params.value(QStringLiteral("enabled")).toBool(), false);

    // Remove sends {id}.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "removeDebridProvider",
                                      Q_ARG(QVariant, QStringLiteral("tb-main"))));
    const StubCoreBridge::Call* removeCall = bridge.lastCallFor(QStringLiteral("debrid.providers.remove"));
    QVERIFY(removeCall != nullptr);
    QCOMPARE(removeCall->params.value(QStringLiteral("id")).toString(), QStringLiteral("tb-main"));

    // The generic form requires a base URL before saving.
    QVERIFY(view->setProperty("debridFormKind", QStringLiteral("generic")));
    QVERIFY(view->setProperty("debridFormBaseUrl", QString()));
    const int saveCountBefore = bridge.requestCount(QStringLiteral("debrid.providers.save"));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "saveDebridProvider"));
    QCOMPARE(bridge.requestCount(QStringLiteral("debrid.providers.save")), saveCountBefore);
    QVERIFY(view->property("statusIsError").toBool());

    verifyNoQmlWarnings(harness.warnings);
}

void TestM11Ui::sourcesPanelRendersDeliveryProvenance() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    QVariantMap cappedCandidate;
    cappedCandidate.insert(QStringLiteral("candidate_id"), QStringLiteral("cand-cached"));
    cappedCandidate.insert(QStringLiteral("tier"), 4);
    cappedCandidate.insert(QStringLiteral("delivery"), QStringLiteral("debrid"));
    cappedCandidate.insert(QStringLiteral("debrid_provider_name"), QStringLiteral("Real-Debrid"));
    cappedCandidate.insert(QStringLiteral("debrid_provider_id"), QStringLiteral("rd-main"));
    cappedCandidate.insert(QStringLiteral("debrid_status"), QStringLiteral("cached"));
    cappedCandidate.insert(QStringLiteral("info_hash"), kTier4InfoHash);
    cappedCandidate.insert(QStringLiteral("seeders"), 12);
    cappedCandidate.insert(QStringLiteral("leechers"), 0);
    cappedCandidate.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));

    QVariantMap uncachedCandidate;
    uncachedCandidate.insert(QStringLiteral("candidate_id"), QStringLiteral("cand-uncached"));
    uncachedCandidate.insert(QStringLiteral("tier"), 4);
    uncachedCandidate.insert(QStringLiteral("delivery"), QStringLiteral("debrid"));
    uncachedCandidate.insert(QStringLiteral("debrid_provider_id"), QStringLiteral("tb-main"));
    uncachedCandidate.insert(QStringLiteral("debrid_status"), QStringLiteral("not_cached"));
    uncachedCandidate.insert(QStringLiteral("info_hash"), kTier4InfoHash);
    uncachedCandidate.insert(QStringLiteral("seeders"), 3);
    uncachedCandidate.insert(QStringLiteral("leechers"), 1);
    uncachedCandidate.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));

    audioController.inspectedTrack = QVariantMap{
        {QStringLiteral("title"), QStringLiteral("Digital Love")},
        {QStringLiteral("artist_name"), QStringLiteral("Daft Punk")},
    };
    audioController.resolvedCandidates = QVariantList{cappedCandidate, uncachedCandidate};

    QVariantMap supportedFeatures;
    supportedFeatures.insert(QStringLiteral("external_streams"), false);
    QVariantMap capabilityMessages;
    capabilityMessages.insert(QStringLiteral("external_streams"), kExternalStreamsUnsupported);
    bridge.setCapabilities(true, supportedFeatures, capabilityMessages);

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("SourcesPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(30);

    // Debrid delivery chips render for delivery == "debrid", with the provider name.
    const QList<QQuickItem*> deliveryChipTexts = findVisibleItems(view.get(), QStringLiteral("sourcesDeliveryChipText"));
    QCOMPARE(deliveryChipTexts.size(), 2);
    QCOMPARE(deliveryChipTexts.at(0)->property("text").toString(), QStringLiteral("Debrid \u2022 Real-Debrid"));
    QCOMPARE(deliveryChipTexts.at(1)->property("text").toString(), QStringLiteral("Debrid \u2022 tb-main"));

    // "Not cached" chip only for debrid_status == "not_cached".
    const QList<QQuickItem*> notCachedChips = findVisibleItems(view.get(), QStringLiteral("sourcesNotCachedChip"));
    QCOMPARE(notCachedChips.size(), 1);
    const QList<QQuickItem*> notCachedTexts = findVisualItems(notCachedChips.first(), QStringLiteral("sourcesNotCachedChipText"));
    QCOMPARE(notCachedTexts.size(), 1);
    QCOMPARE(notCachedTexts.first()->property("text").toString(), QStringLiteral("Not cached"));

    // external_streams capability notice renders the canonical copy, then disappears.
    const QList<QQuickItem*> notices = findVisualItems(view.get(), QStringLiteral("sourcesCapabilityNotice"));
    QCOMPARE(notices.size(), 1);
    QQuickItem* notice = notices.first();
    QCOMPARE(findVisualItems(notice, QStringLiteral("capabilityNoticeText")).first()->property("text").toString(),
             kExternalStreamsUnsupported);
    supportedFeatures.insert(QStringLiteral("external_streams"), true);
    capabilityMessages.insert(QStringLiteral("external_streams"), QString());
    bridge.setCapabilities(true, supportedFeatures, capabilityMessages);
    QTest::qWait(20);
    QCOMPARE(notice->property("visible").toBool(), false);

    // Click-to-play remains the only action exposed by a candidate.
    const QList<QQuickItem*> cards = findVisualItems(view.get(), QStringLiteral("sourcesDeliveryChip"));
    QVERIFY(!cards.isEmpty());

    verifyNoQmlWarnings(harness.warnings);
}

void TestM11Ui::settingsViewTogglesPersistExactKeysAndAlbumSummary() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(20);

    QVariantMap playback;
    playback.insert(QStringLiteral("prefetch_enabled"), false);
    playback.insert(QStringLiteral("prefetch_tier4"), false);
    playback.insert(QStringLiteral("prefer_debrid_over_swarm"), false);
    playback.insert(QStringLiteral("album_auto_cache"), false);
    QVariantMap network;
    network.insert(QStringLiteral("wifi_only_album_cache"), false);
    network.insert(QStringLiteral("prefetch_on_metered"), true);
    QVariantMap settingsData;
    settingsData.insert(QStringLiteral("metadata"), QVariantMap());
    settingsData.insert(QStringLiteral("daemon"), QVariantMap());
    settingsData.insert(QStringLiteral("playback"), playback);
    settingsData.insert(QStringLiteral("network"), network);
    settingsData.insert(QStringLiteral("acoustid"), QVariantMap());
    settingsData.insert(QStringLiteral("scrobble"), QVariantMap());

    const QString settingsRequestId = bridge.lastRequestIdFor(QStringLiteral("settings.get"));
    QVERIFY(!settingsRequestId.isEmpty());
    bridge.reply(settingsRequestId, QStringLiteral("settings.get"), settingsData);
    QTest::qWait(30);

    // All six controls exist with the documented objectNames and applied values.
    const QHash<QString, bool> expectedChecked{
        {QStringLiteral("prefetchToggle"), false},
        {QStringLiteral("prefetchTier4Toggle"), false},
        {QStringLiteral("preferDebridToggle"), false},
        {QStringLiteral("albumAutoCacheToggle"), false},
        {QStringLiteral("wifiOnlyAlbumCacheToggle"), false},
        {QStringLiteral("prefetchOnMeteredToggle"), true},
    };
    for (auto it = expectedChecked.cbegin(); it != expectedChecked.cend(); ++it) {
        const QList<QQuickItem*> toggles = findVisualItems(view.get(), it.key());
        QCOMPARE(toggles.size(), 1);
        QCOMPARE(toggles.first()->property("checked").toBool(), it.value());
    }

    // Album cache summary from cache.album.status.
    const QString albumStatusRequestId = bridge.lastRequestIdFor(QStringLiteral("cache.album.status"));
    QVERIFY(!albumStatusRequestId.isEmpty());
    QVariantList albumItems;
    albumItems.append(QVariantMap{{QStringLiteral("album_key"), QStringLiteral("a1")}, {QStringLiteral("state"), QStringLiteral("running")}});
    albumItems.append(QVariantMap{{QStringLiteral("album_key"), QStringLiteral("a2")}, {QStringLiteral("state"), QStringLiteral("running")}});
    for (int i = 0; i < 5; ++i) {
        albumItems.append(QVariantMap{{QStringLiteral("album_key"), QStringLiteral("q%1").arg(i)}, {QStringLiteral("state"), QStringLiteral("queued")}});
    }
    albumItems.append(QVariantMap{{QStringLiteral("album_key"), QStringLiteral("d1")}, {QStringLiteral("state"), QStringLiteral("done")}});
    QVariantMap albumStatusReply;
    albumStatusReply.insert(QStringLiteral("items"), albumItems);
    bridge.reply(albumStatusRequestId, QStringLiteral("cache.album.status"), albumStatusReply);
    QTest::qWait(30);

    const QList<QQuickItem*> summaryLabels = findVisualItems(view.get(), QStringLiteral("albumCacheSummary"));
    QCOMPARE(summaryLabels.size(), 1);
    QCOMPARE(summaryLabels.first()->property("text").toString(), QStringLiteral("Album cache: 2 running, 5 queued"));
    QCOMPARE(summaryLabels.first()->property("visible").toBool(), true);

    // Toggling a control saves the exact settings.update keys and values.
    const QList<QQuickItem*> prefetchToggles = findVisualItems(view.get(), QStringLiteral("prefetchToggle"));
    QCOMPARE(prefetchToggles.size(), 1);
    // `toggle()` changes `checked` programmatically without emitting AbstractButton::toggled(),
    // so drive the same path as a user click; it emits toggled() and runs the QML handler.
    QVERIFY(QMetaObject::invokeMethod(prefetchToggles.first(), "click"));
    QTest::qWait(20);
    QCOMPARE(prefetchToggles.first()->property("checked").toBool(), true);
    QCOMPARE(view->property("playbackPrefetchEnabled").toBool(), true);

    const StubCoreBridge::Call* saveCall = bridge.lastCallFor(QStringLiteral("settings.update"));
    QVERIFY(saveCall != nullptr);
    const QVariantMap savedPlayback = saveCall->params.value(QStringLiteral("playback")).toMap();
    const QVariantMap savedNetwork = saveCall->params.value(QStringLiteral("network")).toMap();
    QVERIFY(savedPlayback.contains(QStringLiteral("prefetch_enabled")));
    QCOMPARE(savedPlayback.value(QStringLiteral("prefetch_enabled")).toBool(), true);
    QVERIFY(savedPlayback.contains(QStringLiteral("prefetch_tier4")));
    QCOMPARE(savedPlayback.value(QStringLiteral("prefetch_tier4")).toBool(), false);
    QVERIFY(savedPlayback.contains(QStringLiteral("prefer_debrid_over_swarm")));
    QCOMPARE(savedPlayback.value(QStringLiteral("prefer_debrid_over_swarm")).toBool(), false);
    QVERIFY(savedPlayback.contains(QStringLiteral("album_auto_cache")));
    QCOMPARE(savedPlayback.value(QStringLiteral("album_auto_cache")).toBool(), false);
    QVERIFY(savedNetwork.contains(QStringLiteral("wifi_only_album_cache")));
    QCOMPARE(savedNetwork.value(QStringLiteral("wifi_only_album_cache")).toBool(), false);
    QVERIFY(savedNetwork.contains(QStringLiteral("prefetch_on_metered")));
    QCOMPARE(savedNetwork.value(QStringLiteral("prefetch_on_metered")).toBool(), true);

    // After save the view re-queries cache.album.status...
    const int statusRequestsBeforeSaveReply = bridge.requestCount(QStringLiteral("cache.album.status"));
    bridge.reply(saveCall->requestId, QStringLiteral("settings.update"), settingsData);
    QTest::qWait(30);
    QVERIFY(bridge.requestCount(QStringLiteral("cache.album.status")) > statusRequestsBeforeSaveReply);

    // ...and a cache.album.updated event triggers a re-query (event type only).
    const int statusRequestsBeforeEvent = bridge.requestCount(QStringLiteral("cache.album.status"));
    bridge.emitCoreEvent(QStringLiteral("cache.album.updated"));
    QTest::qWait(20);
    QCOMPARE(bridge.requestCount(QStringLiteral("cache.album.status")), statusRequestsBeforeEvent + 1);

    verifyNoQmlWarnings(harness.warnings);
}

void TestM11Ui::debridCardHasNoSeedingToggle() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("AddonsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(20);

    QVERIFY(view->setProperty("debridProviders",
                              QVariantList{providerRecord(QStringLiteral("rd-main"), QStringLiteral("realdebrid"),
                                                          QStringLiteral("Real-Debrid"), true, 10, true,
                                                          QStringLiteral("a1b2"))}));
    QTest::qWait(30);

    const QList<QQuickItem*> cards = findVisualItems(view.get(), QStringLiteral("debridProvidersCard"));
    QCOMPARE(cards.size(), 1);

    QList<QQuickItem*> allItems;
    collectWindowItems(cards.first(), allItems);
    for (QQuickItem* item : allItems) {
        const QByteArray className = item->metaObject()->className();
        const bool isControl = className.contains("Button") || className.contains("Switch")
            || className.contains("CheckBox") || className.contains("Slider");
        const QString objectName = item->objectName().toLower();
        if (isControl) {
            const QString controlText = item->property("text").toString().toLower();
            QVERIFY2(!controlText.contains(QStringLiteral("seed")), qPrintable(controlText));
            QVERIFY2(!controlText.contains(QStringLiteral("upload")), qPrintable(controlText));
            QVERIFY2(!controlText.contains(QStringLiteral("leech")), qPrintable(controlText));
        }
        QVERIFY2(!objectName.contains(QStringLiteral("seed")), qPrintable(objectName));
        QVERIFY2(!objectName.contains(QStringLiteral("upload")), qPrintable(objectName));
        QVERIFY2(!objectName.contains(QStringLiteral("leech")), qPrintable(objectName));
    }

    // The only seeding statement in the card is the fixed, non-editable line.
    const QStringList texts = allRenderedTexts(cards.first());
    QVERIFY(texts.contains(QStringLiteral("Reciprocal seeding is always on")));

    verifyNoQmlWarnings(harness.warnings);
}

// ---------------------------------------------------------------------------
// UI Milestone 11 P2 slots
// ---------------------------------------------------------------------------

void TestM11Ui::groupsViewGlobalSharesNoticeAndTriState() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("GroupsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(30);

    QVariantMap groupMap;
    groupMap.insert(QStringLiteral("group_id"), QStringLiteral("grp-1"));
    groupMap.insert(QStringLiteral("name"), QStringLiteral("Friends"));
    groupMap.insert(QStringLiteral("tier"), QStringLiteral("GROUP_TIER_PRIVATE"));
    QVERIFY(view->setProperty("selectedGroup", groupMap));
    QVERIFY(view->setProperty("selectedGroupId", QStringLiteral("grp-1")));
    QTest::qWait(20);

    // Before the first probe the notice is neutral, never the "upgrade peerpolisd" copy.
    QList<QQuickItem*> notices = findVisualItems(view.get(), QStringLiteral("globalSharesCapabilityNotice"));
    QCOMPARE(notices.size(), 1);
    QQuickItem* notice = notices.first();
    QCOMPARE(findVisualItems(notice, QStringLiteral("capabilityNoticeText")).first()->property("text").toString(),
             kCheckingPeerpolisd);

    // Probed but unsupported: the canonical M12 message replaces the section controls.
    QVariantMap unsupported;
    unsupported.insert(QStringLiteral("global_shares"), false);
    QVariantMap unsupportedMessages;
    unsupportedMessages.insert(QStringLiteral("global_shares"), kGlobalSharesUnsupported);
    bridge.setCapabilities(true, unsupported, unsupportedMessages);
    QTest::qWait(20);
    QCOMPARE(findVisualItems(notice, QStringLiteral("capabilityNoticeText")).first()->property("text").toString(),
             kGlobalSharesUnsupported);
    QCOMPARE(notice->property("visible").toBool(), true);

    // Supported: the first fetch is always unfiltered (daemon derives share counts from the rows).
    QVariantMap supported;
    supported.insert(QStringLiteral("global_shares"), true);
    QVariantMap supportedMessages;
    supportedMessages.insert(QStringLiteral("global_shares"), QString());
    bridge.setCapabilities(true, supported, supportedMessages);
    QTest::qWait(30);
    const StubCoreBridge::Call* listCall = bridge.lastCallFor(QStringLiteral("globalShares.list"));
    QVERIFY(listCall != nullptr);
    QVERIFY(listCall->params.isEmpty());
    const QString initialListRequestId = listCall->requestId;

    QVariantMap listReply;
    listReply.insert(QStringLiteral("shares"),
                     QVariantList{globalShareRecord(QStringLiteral("gsh-1"), QStringLiteral("Shared Music"),
                                                    QStringLiteral("/music/shared"))});
    listReply.insert(QStringLiteral("groups"),
                     QVariantList{
                         globalShareGroupRecord(QStringLiteral("gsh-1"), QStringLiteral("grp-1"),
                                                QStringLiteral("Friends"), QStringLiteral("PRIVATE"), true,
                                                false, QStringLiteral("NONE"), QStringLiteral("PENDING")),
                         globalShareGroupRecord(QStringLiteral("gsh-2"), QStringLiteral("grp-1"),
                                                QStringLiteral("Friends"), QStringLiteral("PRIVATE"), true,
                                                true, QStringLiteral("NONE"), QStringLiteral("ACTIVE")),
                         globalShareGroupRecord(QStringLiteral("gsh-3"), QStringLiteral("grp-1"),
                                                QStringLiteral("Friends"), QStringLiteral("PRIVATE"), false,
                                                true, QStringLiteral("DISABLED_BY_OVERRIDE"),
                                                QStringLiteral("EXCLUDED")),
                         globalShareGroupRecord(QStringLiteral("gsh-4"), QStringLiteral("grp-1"),
                                                QStringLiteral("Friends"), QStringLiteral("SELF"), false,
                                                false, QStringLiteral("TIER_SELF"),
                                                QStringLiteral("EXCLUDED")),
                     });
    listReply.insert(QStringLiteral("fetched_at_unix_ms"), static_cast<qint64>(0));
    listReply.insert(QStringLiteral("supported"), true);
    listReply.insert(QStringLiteral("message"), QString());
    bridge.reply(initialListRequestId, QStringLiteral("globalShares.list"), listReply);
    QTest::qWait(50);

    // Tri-state: Inherited / Forced on / Forced off, derived from overridden + enabled.
    QList<QQuickItem*> combos = findVisualItems(view.get(), QStringLiteral("groupOverrideTriState"));
    QCOMPARE(combos.size(), 4);
    QCOMPARE(combos.at(0)->property("currentIndex").toInt(), 0);
    QCOMPARE(combos.at(1)->property("currentIndex").toInt(), 1);
    QCOMPARE(combos.at(2)->property("currentIndex").toInt(), 2);
    QCOMPARE(combos.at(3)->property("currentIndex").toInt(), 0);
    QCOMPARE(combos.at(0)->property("enabled").toBool(), true);
    QCOMPARE(combos.at(3)->property("enabled").toBool(), false); // SELF stays locked at Inherited
    const QVariantList triStateModel = combos.at(0)->property("model").toList();
    QCOMPARE(triStateModel.size(), 3);
    QCOMPARE(triStateModel.at(0).toString(), QStringLiteral("Inherited"));
    QCOMPARE(triStateModel.at(1).toString(), QStringLiteral("Forced on"));
    QCOMPARE(triStateModel.at(2).toString(), QStringLiteral("Forced off"));
    QVERIFY(allRenderedTexts(view.get()).join(QStringLiteral("\n"))
                .contains(QStringLiteral("Personal (Tier 0) groups never receive global folders")));

    // PENDING is an amber "Indexing…" chip with spinner copy, never success.
    const QList<QQuickItem*> pendingChips = findVisualItems(view.get(), QStringLiteral("globalSharePendingChip"));
    QCOMPARE(pendingChips.size(), 1);
    QQuickItem* pendingChip = pendingChips.first();
    QCOMPARE(findVisualItems(pendingChip, QStringLiteral("globalShareStateChipText")).first()->property("text").toString(),
             QStringLiteral("Indexing\u2026"));
    const QStringList chipTexts = allRenderedTexts(pendingChip);
    QVERIFY(!chipTexts.contains(QStringLiteral("Active")));
    const QList<QQuickItem*> chipBodies = findVisualItems(view.get(), QStringLiteral("globalShareStateChipBody"));
    QVERIFY(!chipBodies.isEmpty());
    QVERIFY(chipBodies.first()->property("text").toString().contains(QStringLiteral("not success yet")));

    // The tri-state control sends the exact override enum.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "setShareOverride",
                                      Q_ARG(QVariant, QStringLiteral("gsh-2")),
                                      Q_ARG(QVariant, QStringLiteral("grp-1")),
                                      Q_ARG(QVariant, QStringLiteral("CLEAR"))));
    const StubCoreBridge::Call* overrideCall = bridge.lastCallFor(QStringLiteral("globalShares.setOverride"));
    QVERIFY(overrideCall != nullptr);
    QCOMPARE(overrideCall->params.value(QStringLiteral("global_share_id")).toString(), QStringLiteral("gsh-2"));
    QCOMPARE(overrideCall->params.value(QStringLiteral("group_id")).toString(), QStringLiteral("grp-1"));
    QCOMPARE(overrideCall->params.value(QStringLiteral("action")).toString(), QStringLiteral("CLEAR"));

    QVariantMap overrideReply;
    overrideReply.insert(QStringLiteral("group"),
                         globalShareGroupRecord(QStringLiteral("gsh-2"), QStringLiteral("grp-1"),
                                                QStringLiteral("Friends"), QStringLiteral("PRIVATE"), true,
                                                false, QStringLiteral("NONE"), QStringLiteral("ACTIVE")));
    overrideReply.insert(QStringLiteral("manifest_revoked"), false);
    overrideReply.insert(QStringLiteral("manifest_published"), false);
    bridge.reply(overrideCall->requestId, QStringLiteral("globalShares.setOverride"), overrideReply);
    QTest::qWait(40);

    // Every refresh re-syncs currentIndex from daemon data (a user selection would otherwise
    // break a one-way binding and go stale after the 20 s poll).
    const StubCoreBridge::Call* refreshCall = bridge.lastCallFor(QStringLiteral("globalShares.list"));
    QVERIFY(refreshCall != nullptr);
    QVERIFY(refreshCall->requestId != initialListRequestId);
    QVariantMap refreshReply;
    refreshReply.insert(QStringLiteral("shares"),
                        QVariantList{globalShareRecord(QStringLiteral("gsh-1"), QStringLiteral("Shared Music"),
                                                       QStringLiteral("/music/shared"))});
    refreshReply.insert(QStringLiteral("groups"),
                        QVariantList{
                            globalShareGroupRecord(QStringLiteral("gsh-1"), QStringLiteral("grp-1"),
                                                   QStringLiteral("Friends"), QStringLiteral("PRIVATE"), false,
                                                   true, QStringLiteral("DISABLED_BY_OVERRIDE"),
                                                   QStringLiteral("EXCLUDED")),
                            globalShareGroupRecord(QStringLiteral("gsh-2"), QStringLiteral("grp-1"),
                                                   QStringLiteral("Friends"), QStringLiteral("PRIVATE"), true,
                                                   true, QStringLiteral("NONE"), QStringLiteral("ACTIVE")),
                            globalShareGroupRecord(QStringLiteral("gsh-3"), QStringLiteral("grp-1"),
                                                   QStringLiteral("Friends"), QStringLiteral("PRIVATE"), false,
                                                   true, QStringLiteral("DISABLED_BY_OVERRIDE"),
                                                   QStringLiteral("EXCLUDED")),
                            globalShareGroupRecord(QStringLiteral("gsh-4"), QStringLiteral("grp-1"),
                                                   QStringLiteral("Friends"), QStringLiteral("SELF"), false,
                                                   false, QStringLiteral("TIER_SELF"),
                                                   QStringLiteral("EXCLUDED")),
                        });
    refreshReply.insert(QStringLiteral("fetched_at_unix_ms"), static_cast<qint64>(0));
    refreshReply.insert(QStringLiteral("supported"), true);
    refreshReply.insert(QStringLiteral("message"), QString());
    bridge.reply(refreshCall->requestId, QStringLiteral("globalShares.list"), refreshReply);
    QTest::qWait(50);
    combos = findVisualItems(view.get(), QStringLiteral("groupOverrideTriState"));
    QCOMPARE(combos.size(), 4);
    QCOMPARE(combos.at(0)->property("currentIndex").toInt(), 2);
    QCOMPARE(combos.at(1)->property("currentIndex").toInt(), 1);

    // Removal: keep_manifests defaults to false and an aborted removal says nothing changed.
    QCOMPARE(view->property("globalShareFormKeepManifests").toBool(), false);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "beginRemoveGlobalShare",
                                      Q_ARG(QVariant, QStringLiteral("gsh-1"))));
    QTest::qWait(20);
    QObject* removeDialog = findQObject(view.get(), QStringLiteral("globalShareRemoveDialog"));
    QVERIFY(removeDialog != nullptr);
    QCOMPARE(removeDialog->property("opened").toBool(), true);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "removeGlobalShare",
                                      Q_ARG(QVariant, QStringLiteral("gsh-1")),
                                      Q_ARG(QVariant, view->property("globalShareFormKeepManifests"))));
    const StubCoreBridge::Call* removeCall = bridge.lastCallFor(QStringLiteral("globalShares.remove"));
    QVERIFY(removeCall != nullptr);
    QCOMPARE(removeCall->params.value(QStringLiteral("keep_manifests")).toBool(), false);
    bridge.fail(removeCall->requestId, QStringLiteral("globalShares.remove"),
                QStringLiteral("rpc error: code = Internal desc = failed to revoke group manifest"));
    QTest::qWait(30);
    QVERIFY(allRenderedTexts(view.get()).join(QStringLiteral("\n"))
                .contains(QStringLiteral("Nothing was removed")));

    verifyNoQmlWarnings(harness.warnings);
}

void TestM11Ui::groupsViewPreviewPlanAndForceOn() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    QVariantMap supported;
    supported.insert(QStringLiteral("global_shares"), true);
    QVariantMap supportedMessages;
    supportedMessages.insert(QStringLiteral("global_shares"), QString());
    bridge.setCapabilities(true, supported, supportedMessages);

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("GroupsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(30);

    QVariantMap groupMap;
    groupMap.insert(QStringLiteral("group_id"), QStringLiteral("grp-1"));
    groupMap.insert(QStringLiteral("name"), QStringLiteral("Friends"));
    groupMap.insert(QStringLiteral("tier"), QStringLiteral("GROUP_TIER_PRIVATE"));
    QVERIFY(view->setProperty("selectedGroup", groupMap));
    QVERIFY(view->setProperty("selectedGroupId", QStringLiteral("grp-1")));

    // Drain the initial view-open fetch so the view is not busy when the wizard opens.
    const StubCoreBridge::Call* initialList = bridge.lastCallFor(QStringLiteral("globalShares.list"));
    QVERIFY(initialList != nullptr);
    const QString initialListRequestId = initialList->requestId;
    QVariantMap emptyList;
    emptyList.insert(QStringLiteral("shares"), QVariantList{});
    emptyList.insert(QStringLiteral("groups"), QVariantList{});
    emptyList.insert(QStringLiteral("fetched_at_unix_ms"), static_cast<qint64>(0));
    emptyList.insert(QStringLiteral("supported"), true);
    emptyList.insert(QStringLiteral("message"), QString());
    bridge.reply(initialListRequestId, QStringLiteral("globalShares.list"), emptyList);
    QTest::qWait(30);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "openGlobalShareDialog"));
    QTest::qWait(30);
    QVERIFY(view->setProperty("globalShareFormPath", QStringLiteral("/music/shared")));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "previewGlobalShare"));
    const StubCoreBridge::Call* previewCall = bridge.lastCallFor(QStringLiteral("globalShares.preview"));
    QVERIFY(previewCall != nullptr);
    QCOMPARE(previewCall->params.value(QStringLiteral("local_path")).toString(),
             QStringLiteral("/music/shared"));
    QCOMPARE(previewCall->params.value(QStringLiteral("request_proactive_seed")).toBool(), true);

    QVariantMap previewReply;
    previewReply.insert(QStringLiteral("preview"), true);
    previewReply.insert(QStringLiteral("persisted"), false);
    previewReply.insert(QStringLiteral("share"),
                        globalShareRecord(QStringLiteral("gsh-1"), QStringLiteral("Shared Music"),
                                          QStringLiteral("/music/shared")));
    previewReply.insert(QStringLiteral("groups"),
                        QVariantList{
                            globalShareGroupRecord(QStringLiteral("gsh-1"), QStringLiteral("grp-priv"),
                                                   QStringLiteral("Friends"), QStringLiteral("PRIVATE"), true,
                                                   false, QStringLiteral("NONE"), QStringLiteral("PENDING")),
                            globalShareGroupRecord(QStringLiteral("gsh-1"), QStringLiteral("grp-pub"),
                                                   QStringLiteral("Public Circle"), QStringLiteral("PUBLIC"),
                                                   false, false, QStringLiteral("TIER_PUBLIC_NOT_OPTED_IN"),
                                                   QStringLiteral("PENDING")),
                            globalShareGroupRecord(QStringLiteral("gsh-1"), QStringLiteral("grp-self"),
                                                   QStringLiteral("Personal"), QStringLiteral("SELF"), false,
                                                   false, QStringLiteral("TIER_SELF"),
                                                   QStringLiteral("PENDING")),
                        });
    previewReply.insert(QStringLiteral("warnings"), QVariantList{QStringLiteral("preview warning")});
    bridge.reply(previewCall->requestId, QStringLiteral("globalShares.preview"), previewReply);
    QTest::qWait(50);

    QQuickItem* dialogContent = dialogContentItem(view.get(), QStringLiteral("globalShareAddDialog"));
    QVERIFY(dialogContent != nullptr);
    const QList<QQuickItem*> tables = findVisualItems(dialogContent, QStringLiteral("globalSharePreviewTable"));
    QCOMPARE(tables.size(), 1);

    // The plan is rendered from enabled + exclusion_reason, labelled "Planned (not persisted)".
    const QString dialogText = allRenderedTexts(dialogContent).join(QStringLiteral("\n"));
    QVERIFY(dialogText.contains(QStringLiteral("Planned (not persisted)")));
    QVERIFY(dialogText.contains(QStringLiteral("Will be included")));
    QVERIFY(dialogText.contains(QStringLiteral(
        "Excluded \u2014 Public groups are off by default. Switch this group to Forced on to share the folder here.")));
    QVERIFY(dialogText.contains(QStringLiteral(
        "Excluded \u2014 Personal (Tier 0) groups never receive global folders. This is permanent.")));
    QVERIFY(dialogText.contains(QStringLiteral("preview warning")));
    const QStringList tableTexts = allRenderedTexts(tables.first());
    QVERIFY(!tableTexts.join(QStringLiteral("\n")).contains(QStringLiteral("Indexing\u2026")));
    QVERIFY(!tableTexts.contains(QStringLiteral("Active")));
    QCOMPARE(findVisualItems(dialogContent, QStringLiteral("globalSharePendingChip")).size(), 0);

    // Commit uses skip_materialization=false so the returned states are real.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "commitGlobalShare"));
    const StubCoreBridge::Call* addCall = bridge.lastCallFor(QStringLiteral("globalShares.add"));
    QVERIFY(addCall != nullptr);
    QCOMPARE(addCall->params.value(QStringLiteral("local_path")).toString(), QStringLiteral("/music/shared"));
    QCOMPARE(addCall->params.value(QStringLiteral("skip_materialization")).toBool(), false);
    const QList<QQuickItem*> busyLabels = findVisualItems(dialogContent, QStringLiteral("globalShareBusyLabel"));
    QCOMPARE(busyLabels.size(), 1);
    QCOMPARE(busyLabels.first()->property("text").toString(), QStringLiteral("Indexing 3 groups\u2026"));
    QCOMPARE(busyLabels.first()->property("visible").toBool(), true);

    QVariantMap addReply;
    addReply.insert(QStringLiteral("persisted"), true);
    addReply.insert(QStringLiteral("timed_out"), false);
    addReply.insert(QStringLiteral("share"),
                    globalShareRecord(QStringLiteral("gsh-1"), QStringLiteral("Shared Music"),
                                      QStringLiteral("/music/shared")));
    addReply.insert(QStringLiteral("groups"), previewReply.value(QStringLiteral("groups")));
    addReply.insert(QStringLiteral("warnings"), QVariantList{});
    bridge.reply(addCall->requestId, QStringLiteral("globalShares.add"), addReply);
    QTest::qWait(50);

    const StubCoreBridge::Call* refreshList = bridge.lastCallFor(QStringLiteral("globalShares.list"));
    QVERIFY(refreshList != nullptr);
    QVERIFY(refreshList->requestId != initialListRequestId);
    QVariantMap refreshReply;
    refreshReply.insert(QStringLiteral("shares"), QVariantList{globalShareRecord(
                            QStringLiteral("gsh-1"), QStringLiteral("Shared Music"),
                            QStringLiteral("/music/shared"))});
    refreshReply.insert(QStringLiteral("groups"), addReply.value(QStringLiteral("groups")));
    refreshReply.insert(QStringLiteral("fetched_at_unix_ms"), static_cast<qint64>(0));
    refreshReply.insert(QStringLiteral("supported"), true);
    refreshReply.insert(QStringLiteral("message"), QString());
    bridge.reply(refreshList->requestId, QStringLiteral("globalShares.list"), refreshReply);
    QTest::qWait(50);

    QCOMPARE(findVisualItems(dialogContent, QStringLiteral("globalSharePreviewHeading")).first()->property("text").toString(),
             QStringLiteral("Added (persisted)"));
    const QList<QQuickItem*> forceOnButtons = findVisibleItems(dialogContent, QStringLiteral("globalShareForceOnButton"));
    QCOMPARE(forceOnButtons.size(), 1);
    QVERIFY(QMetaObject::invokeMethod(forceOnButtons.first(), "click"));
    const StubCoreBridge::Call* overrideCall = bridge.lastCallFor(QStringLiteral("globalShares.setOverride"));
    QVERIFY(overrideCall != nullptr);
    QCOMPARE(overrideCall->params.value(QStringLiteral("global_share_id")).toString(), QStringLiteral("gsh-1"));
    QCOMPARE(overrideCall->params.value(QStringLiteral("group_id")).toString(), QStringLiteral("grp-pub"));
    QCOMPARE(overrideCall->params.value(QStringLiteral("action")).toString(), QStringLiteral("ENABLE"));

    verifyNoQmlWarnings(harness.warnings);
}

void TestM11Ui::groupsViewDerivedMountHasScopedActions() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    QVariantMap supported;
    supported.insert(QStringLiteral("global_shares"), true);
    QVariantMap supportedMessages;
    supportedMessages.insert(QStringLiteral("global_shares"), QString());
    bridge.setCapabilities(true, supported, supportedMessages);

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("GroupsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(30);

    const StubCoreBridge::Call* initialList = bridge.lastCallFor(QStringLiteral("globalShares.list"));
    QVERIFY(initialList != nullptr);
    QVariantMap emptyList;
    emptyList.insert(QStringLiteral("shares"), QVariantList{});
    emptyList.insert(QStringLiteral("groups"), QVariantList{});
    emptyList.insert(QStringLiteral("fetched_at_unix_ms"), static_cast<qint64>(0));
    emptyList.insert(QStringLiteral("supported"), true);
    emptyList.insert(QStringLiteral("message"), QString());
    bridge.reply(initialList->requestId, QStringLiteral("globalShares.list"), emptyList);
    QTest::qWait(30);

    QVariantMap groupMap;
    groupMap.insert(QStringLiteral("group_id"), QStringLiteral("grp-1"));
    groupMap.insert(QStringLiteral("name"), QStringLiteral("Friends"));
    groupMap.insert(QStringLiteral("tier"), QStringLiteral("GROUP_TIER_PRIVATE"));
    QVERIFY(view->setProperty("selectedGroup", groupMap));
    QVERIFY(view->setProperty("selectedGroupId", QStringLiteral("grp-1")));
    QVERIFY(view->setProperty("globalShares", QVariantList{globalShareRecord(
                                                     QStringLiteral("gsh-1"), QStringLiteral("Shared Music"),
                                                     QStringLiteral("/music/shared"))}));

    QVariantMap derivedMount;
    derivedMount.insert(QStringLiteral("mount_id"), QStringLiteral("mnt-derived"));
    derivedMount.insert(QStringLiteral("group_id"), QStringLiteral("grp-1"));
    derivedMount.insert(QStringLiteral("local_path"), QStringLiteral("/music/shared"));
    derivedMount.insert(QStringLiteral("origin"), QStringLiteral("GLOBAL"));
    derivedMount.insert(QStringLiteral("global_share_id"), QStringLiteral("gsh-1"));
    derivedMount.insert(QStringLiteral("swarm_visibility"), QStringLiteral("ISOLATED"));
    derivedMount.insert(QStringLiteral("request_proactive_seed"), true);
    QVERIFY(view->setProperty("shareMountsList", QVariantList{derivedMount}));
    QTest::qWait(50);

    QCOMPARE(findVisibleItems(view.get(), QStringLiteral("mountGlobalBadge")).size(), 1);
    QCOMPARE(findVisibleItems(view.get(), QStringLiteral("mountRemoveButton")).size(), 0);
    QCOMPARE(findVisibleItems(view.get(), QStringLiteral("mountDisableInGroupButton")).size(), 1);
    QCOMPARE(findVisibleItems(view.get(), QStringLiteral("mountManageGlobalButton")).size(), 1);
    QVERIFY(allRenderedTexts(view.get()).join(QStringLiteral("\n"))
                .contains(QStringLiteral("From global folder \u201cShared Music\u201d")));

    const int removeRequestsBefore = bridge.requestCount(QStringLiteral("shares.remove"));
    QVERIFY(QMetaObject::invokeMethod(
        findVisibleItems(view.get(), QStringLiteral("mountDisableInGroupButton")).first(), "click"));
    const StubCoreBridge::Call* overrideCall = bridge.lastCallFor(QStringLiteral("globalShares.setOverride"));
    QVERIFY(overrideCall != nullptr);
    QCOMPARE(overrideCall->params.value(QStringLiteral("global_share_id")).toString(), QStringLiteral("gsh-1"));
    QCOMPARE(overrideCall->params.value(QStringLiteral("group_id")).toString(), QStringLiteral("grp-1"));
    QCOMPARE(overrideCall->params.value(QStringLiteral("action")).toString(), QStringLiteral("DISABLE"));
    QCOMPARE(bridge.requestCount(QStringLiteral("shares.remove")), removeRequestsBefore);

    QVERIFY(QMetaObject::invokeMethod(
        findVisibleItems(view.get(), QStringLiteral("mountManageGlobalButton")).first(), "click"));
    QCOMPARE(view->property("selectedGlobalShareId").toString(), QStringLiteral("gsh-1"));

    // An explicit mount keeps the old Remove action and gets no global-folder affordances.
    QVariantMap explicitMount;
    explicitMount.insert(QStringLiteral("mount_id"), QStringLiteral("mnt-explicit"));
    explicitMount.insert(QStringLiteral("group_id"), QStringLiteral("grp-1"));
    explicitMount.insert(QStringLiteral("local_path"), QStringLiteral("/music/explicit"));
    explicitMount.insert(QStringLiteral("origin"), QStringLiteral("EXPLICIT"));
    explicitMount.insert(QStringLiteral("swarm_visibility"), QStringLiteral("ISOLATED"));
    QVERIFY(view->setProperty("shareMountsList", QVariantList{explicitMount}));
    QTest::qWait(40);
    QCOMPARE(findVisibleItems(view.get(), QStringLiteral("mountRemoveButton")).size(), 1);
    QCOMPARE(findVisibleItems(view.get(), QStringLiteral("mountGlobalBadge")).size(), 0);
    QCOMPARE(findVisibleItems(view.get(), QStringLiteral("mountDisableInGroupButton")).size(), 0);
    QCOMPARE(findVisibleItems(view.get(), QStringLiteral("mountManageGlobalButton")).size(), 0);

    verifyNoQmlWarnings(harness.warnings);
}

void TestM11Ui::settingsStorageRestartDetachedAndConfirmation() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(30);

    QList<QQuickItem*> notices = findVisualItems(view.get(), QStringLiteral("storageCapabilityNotice"));
    QCOMPARE(notices.size(), 1);
    QQuickItem* notice = notices.first();
    QCOMPARE(findVisualItems(notice, QStringLiteral("capabilityNoticeText")).first()->property("text").toString(),
             kCheckingPeerpolisd);

    // Feature off: honest canonical notice, no path controls.
    QVariantMap unsupported;
    unsupported.insert(QStringLiteral("storage_config"), false);
    QVariantMap unsupportedMessages;
    unsupportedMessages.insert(QStringLiteral("storage_config"), kStorageUnsupported);
    bridge.setCapabilities(true, unsupported, unsupportedMessages);
    QTest::qWait(20);
    QCOMPARE(findVisualItems(notice, QStringLiteral("capabilityNoticeText")).first()->property("text").toString(),
             kStorageUnsupported);
    QVERIFY(findVisibleItems(view.get(), QStringLiteral("storagePoolRow")).isEmpty());

    // Feature on: storage.get is the only source of truth.
    QVariantMap supported;
    supported.insert(QStringLiteral("storage_config"), true);
    QVariantMap supportedMessages;
    supportedMessages.insert(QStringLiteral("storage_config"), QString());
    bridge.setCapabilities(true, supported, supportedMessages);
    QTest::qWait(30);
    const StubCoreBridge::Call* getCall = bridge.lastCallFor(QStringLiteral("storage.get"));
    QVERIFY(getCall != nullptr);
    QVERIFY(getCall->params.isEmpty());
    const QVariantMap config = storageConfigRecord(true, true, 2048, true, QString(), true);
    bridge.reply(getCall->requestId, QStringLiteral("storage.get"), config);
    QTest::qWait(50);

    QCOMPARE(findVisualItems(view.get(), QStringLiteral("storageCard")).size(), 1);
    QList<QQuickItem*> restartBanners = findVisualItems(view.get(), QStringLiteral("storageRestartBanner"));
    QCOMPARE(restartBanners.size(), 1);
    QCOMPARE(restartBanners.first()->property("visible").toBool(), true);
    QCOMPARE(findVisualItems(restartBanners.first(), QStringLiteral("storageRestartBannerText"))
                 .first()->property("text").toString(),
             QStringLiteral("Configured paths differ from the running daemon. Restart peerpolisd to apply."));
    QCOMPARE(findVisualItems(view.get(), QStringLiteral("storagePoolRow")).size(), 1);
    QCOMPARE(findVisualItems(view.get(), QStringLiteral("storageCacheRow")).size(), 1);

    const QString rendered = allRenderedTexts(view.get()).join(QStringLiteral("\n"));
    QVERIFY(rendered.contains(QStringLiteral(
        "The data directory (database, identity, manifests) can only be changed when starting peerpolisd.")));
    QVERIFY(rendered.contains(QStringLiteral("Detached leases: 2048 B")));
    QVERIFY(rendered.contains(QStringLiteral("Store UUID: uuid-store-1")));
    QVERIFY(rendered.contains(QStringLiteral("daemon lease warning")));

    const QList<QQuickItem*> validateButtons = findVisualItems(view.get(), QStringLiteral("storageValidateButton"));
    QCOMPARE(validateButtons.size(), 2);
    for (QQuickItem* button : validateButtons) {
        QVERIFY(button->property("enabled").toBool());
    }

    // Apply validates first and must not persist before the mandatory "data is not moved"
    // confirmation has been acknowledged.
    QVERIFY(view->setProperty("storagePoolInput", QStringLiteral("/new/pool")));
    QTest::qWait(10);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "beginStorageApplyPool"));
    const StubCoreBridge::Call* validateCall = bridge.lastCallFor(QStringLiteral("storage.validate"));
    QVERIFY(validateCall != nullptr);
    QCOMPARE(validateCall->params.value(QStringLiteral("pool_dir")).toString(), QStringLiteral("/new/pool"));
    QCOMPARE(validateCall->params.value(QStringLiteral("create_if_missing")).toBool(), true);
    QCOMPARE(bridge.requestCount(QStringLiteral("storage.set")), 0);

    QVariantMap validateReply;
    validateReply.insert(QStringLiteral("config"), config);
    validateReply.insert(QStringLiteral("persisted"), false);
    validateReply.insert(QStringLiteral("warnings"), QVariantList{QStringLiteral("validation warning")});
    validateReply.insert(QStringLiteral("mutation_allowed"), true);
    validateReply.insert(QStringLiteral("mutation_blocked_reason"), QString());
    bridge.reply(validateCall->requestId, QStringLiteral("storage.validate"), validateReply);
    QTest::qWait(50);
    QCOMPARE(bridge.requestCount(QStringLiteral("storage.set")), 0);

    QObject* confirmDialog = findQObject(view.get(), QStringLiteral("storageApplyConfirm"));
    QVERIFY(confirmDialog != nullptr);
    QVERIFY(confirmDialog->property("opened").toBool());
    QQuickItem* confirmContent = dialogContentItem(view.get(), QStringLiteral("storageApplyConfirm"));
    QVERIFY(confirmContent != nullptr);
    const QString confirmText = allRenderedTexts(confirmContent).join(QStringLiteral("\n"));
    QVERIFY2(confirmText.contains(kStorageNoMoveConfirmation), qPrintable(confirmText));
    QVERIFY(confirmText.contains(QStringLiteral("validation warning")));

    QVERIFY(QMetaObject::invokeMethod(view.get(), "confirmStorageApply"));
    const StubCoreBridge::Call* setCall = bridge.lastCallFor(QStringLiteral("storage.set"));
    QVERIFY(setCall != nullptr);
    QCOMPARE(setCall->params.value(QStringLiteral("pool_dir")).toString(), QStringLiteral("/new/pool"));
    QCOMPARE(setCall->params.value(QStringLiteral("create_if_missing")).toBool(), true);
    QVariantMap setReply;
    setReply.insert(QStringLiteral("config"), storageConfigRecord(false, true, 2048, true, QString(), true));
    setReply.insert(QStringLiteral("persisted"), true);
    setReply.insert(QStringLiteral("warnings"), QVariantList{});
    bridge.reply(setCall->requestId, QStringLiteral("storage.set"), setReply);
    QTest::qWait(50);
    QCOMPARE(restartBanners.first()->property("visible").toBool(), false);

    verifyNoQmlWarnings(harness.warnings);
}

void TestM11Ui::settingsStorageRemoteDaemonDisabled() {
    StubCoreBridge bridge;
    StubAudioController audioController;

    QVariantMap supported;
    supported.insert(QStringLiteral("storage_config"), true);
    QVariantMap supportedMessages;
    supportedMessages.insert(QStringLiteral("storage_config"), QString());
    bridge.setCapabilities(true, supported, supportedMessages);

    OffscreenHarness harness;
    harness.expose(&bridge, &audioController);

    ViewHost host;
    QVERIFY(host.waitExposed());

    std::unique_ptr<QQmlComponent> component = harness.componentFor(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    host.attach(view.get());
    QTest::qWait(30);

    const StubCoreBridge::Call* getCall = bridge.lastCallFor(QStringLiteral("storage.get"));
    QVERIFY(getCall != nullptr);
    bridge.reply(getCall->requestId, QStringLiteral("storage.get"),
                 storageConfigRecord(false, true, 0, false, QStringLiteral("remote_daemon"), false));
    QTest::qWait(50);

    QList<QQuickItem*> notices = findVisualItems(view.get(), QStringLiteral("storageRemoteNotice"));
    QCOMPARE(notices.size(), 1);
    QCOMPARE(notices.first()->property("visible").toBool(), true);
    QCOMPARE(findVisualItems(notices.first(), QStringLiteral("storageRemoteNoticeText"))
                 .first()->property("text").toString(),
             QStringLiteral("Storage paths belong to the connected daemon. Path changes are disabled for this daemon."));

    const QList<QQuickItem*> browseButtons = findVisualItems(view.get(), QStringLiteral("storageBrowseButton"));
    QCOMPARE(browseButtons.size(), 2);
    for (QQuickItem* button : browseButtons) {
        QCOMPARE(button->property("enabled").toBool(), false);
    }
    const QList<QQuickItem*> applyButtons = findVisualItems(view.get(), QStringLiteral("storageApplyButton"));
    QCOMPARE(applyButtons.size(), 2);
    for (QQuickItem* button : applyButtons) {
        QCOMPARE(button->property("enabled").toBool(), false);
    }
    const QList<QQuickItem*> resetButtons = findVisualItems(view.get(), QStringLiteral("storageResetButton"));
    QCOMPARE(resetButtons.size(), 2);
    for (QQuickItem* button : resetButtons) {
        QCOMPARE(button->property("enabled").toBool(), false);
    }
    const QList<QQuickItem*> validateButtons = findVisualItems(view.get(), QStringLiteral("storageValidateButton"));
    QCOMPARE(validateButtons.size(), 2);
    for (QQuickItem* button : validateButtons) {
        QCOMPARE(button->property("enabled").toBool(), true);
    }
    const QList<QQuickItem*> pathFields = findVisualItems(view.get(), QStringLiteral("storagePathField"));
    QCOMPARE(pathFields.size(), 2);
    for (QQuickItem* field : pathFields) {
        QCOMPARE(field->property("readOnly").toBool(), true);
    }
    QCOMPARE(findVisualItems(view.get(), QStringLiteral("storageRestartBanner")).first()->property("visible").toBool(),
             false);

    // Nothing can be persisted on a remote daemon, even if the flow is forced.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "confirmStorageApply"));
    QCOMPARE(bridge.requestCount(QStringLiteral("storage.set")), 0);
    QCOMPARE(bridge.requestCount(QStringLiteral("storage.reset")), 0);

    verifyNoQmlWarnings(harness.warnings);
}

QTEST_MAIN(TestM11Ui)
#include "test_m11_ui.moc"
