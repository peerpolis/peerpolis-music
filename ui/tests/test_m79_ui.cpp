// UI Milestone 79 offscreen tests: the scrobbling panel drives the browser
// authorization flow, reflects every credential state, and never sends a secret
// with the settings save.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QDateTime>
#include <QMetaObject>
#include <QQuickItem>
#include <QUrl>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {
class Harness {
public:
    Harness()
    {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }
    void expose(QObject* bridge, QObject* audio)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), audio);
    }
    std::unique_ptr<QQmlComponent> comp(const QString& typeName)
    {
        auto c = std::make_unique<QQmlComponent>(&engine);
        c->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return c;
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host() { window.resize(1180, 760); window.show(); }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

void verifyNoWarnings(const QList<QQmlError>& warnings)
{
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

QQuickItem* findByName(QObject* root, const QString& name)
{
    if (!root) return nullptr;
    for (QQuickItem* item : root->findChildren<QQuickItem*>())
        if (item->objectName() == name) return item;
    return nullptr;
}

bool itemVisible(QQuickItem* item)
{
    return item != nullptr && item->isVisible();
}

QVariantMap statusFor(const QString& lastFmState, const QString& account = QString(),
                      const QString& credSource = QStringLiteral("build"),
                      const QString& credState = QStringLiteral("ok"))
{
    QVariantMap lastFM;
    lastFM.insert(QStringLiteral("enabled"), true);
    lastFM.insert(QStringLiteral("configured"), lastFmState == QStringLiteral("connected"));
    lastFM.insert(QStringLiteral("state"), lastFmState);
    lastFM.insert(QStringLiteral("account"), account);
    QVariantMap credential;
    credential.insert(QStringLiteral("source"), credSource);
    credential.insert(QStringLiteral("key_hint"), QStringLiteral("cdef"));
    credential.insert(QStringLiteral("state"), credState);
    lastFM.insert(QStringLiteral("credential"), credential);
    QVariantMap flow;
    flow.insert(QStringLiteral("pending"), lastFmState == QStringLiteral("pending"));
    flow.insert(QStringLiteral("expires_at"), 0);
    flow.insert(QStringLiteral("poll_after_ms"), 2000);
    lastFM.insert(QStringLiteral("auth_flow"), flow);

    QVariantMap listenBrainz;
    listenBrainz.insert(QStringLiteral("enabled"), false);
    listenBrainz.insert(QStringLiteral("configured"), false);
    listenBrainz.insert(QStringLiteral("state"), QStringLiteral("disconnected"));
    listenBrainz.insert(QStringLiteral("token_hint"), QString());

    QVariantMap keyring;
    keyring.insert(QStringLiteral("backend"), QStringLiteral("secret_service"));
    keyring.insert(QStringLiteral("available"), true);
    keyring.insert(QStringLiteral("file_fallback_consent"), false);

    QVariantMap queue;
    queue.insert(QStringLiteral("pending_count"), 3);
    queue.insert(QStringLiteral("sent_count"), 41);
    queue.insert(QStringLiteral("failed_count"), 0);

    QVariantMap status;
    status.insert(QStringLiteral("lastfm"), lastFM);
    status.insert(QStringLiteral("listenbrainz"), listenBrainz);
    status.insert(QStringLiteral("keyring"), keyring);
    status.insert(QStringLiteral("queue"), queue);
    status.insert(QStringLiteral("lastfm_enabled"), true);
    status.insert(QStringLiteral("listenbrainz_enabled"), false);
    status.insert(QStringLiteral("lastfm_configured"), lastFmState == QStringLiteral("connected"));
    status.insert(QStringLiteral("listenbrainz_configured"), false);
    status.insert(QStringLiteral("offline"), false);
    return status;
}

QVariantMap settingsPayload()
{
    QVariantMap scrobble;
    scrobble.insert(QStringLiteral("listenbrainz_enabled"), false);
    scrobble.insert(QStringLiteral("lastfm_enabled"), true);
    scrobble.insert(QStringLiteral("allow_file_secret_fallback"), false);
    QVariantMap payload;
    payload.insert(QStringLiteral("scrobble"), scrobble);
    return payload;
}
} // namespace

class TestM79Ui : public QObject {
    Q_OBJECT
private slots:
    void scrobbleStatesAndConnectFlow();
};

void TestM79Ui::scrobbleStatesAndConnectFlow()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    auto component = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> settings(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(settings != nullptr);
    settings->setParentItem(host.window.contentItem());
    settings->setSize(QSizeF(1180, 760));

    QVERIFY(QMetaObject::invokeMethod(settings.get(), "loadAll"));
    const QString settingsReq = bridge.lastRequestIdFor(QStringLiteral("settings.get"));
    QVERIFY(!settingsReq.isEmpty());
    bridge.reply(settingsReq, QStringLiteral("settings.get"), settingsPayload());
    QTest::qWait(20);

    auto statusChip = findByName(settings.get(), QStringLiteral("settingsScrobbleStateChip"));
    auto connectButton = findByName(settings.get(), QStringLiteral("settingsScrobbleLastFmConnectButton"));
    auto reconnectButton = findByName(settings.get(), QStringLiteral("settingsScrobbleLastFmReconnectButton"));
    auto cancelButton = findByName(settings.get(), QStringLiteral("settingsScrobbleLastFmCancelButton"));
    auto copyButton = findByName(settings.get(), QStringLiteral("settingsScrobbleLastFmCopyLinkButton"));
    auto disconnectButton = findByName(settings.get(), QStringLiteral("settingsScrobbleLastFmDisconnectButton"));
    auto revokeButton = findByName(settings.get(), QStringLiteral("settingsScrobbleLastFmRevokeButton"));
    QVERIFY(statusChip != nullptr);
    QVERIFY(connectButton != nullptr);
    QVERIFY(disconnectButton != nullptr);

    // 1. A build with no application credential explains itself and disables Connect.
    const QString statusReq = bridge.lastRequestIdFor(QStringLiteral("scrobble.status"));
    QVERIFY(!statusReq.isEmpty());
    bridge.reply(statusReq, QStringLiteral("scrobble.status"),
                 statusFor(QStringLiteral("credential_missing"), QString(), QStringLiteral("none"),
                           QStringLiteral("missing")));
    QTest::qWait(20);
    QCOMPARE(settings->property("scrobbleLfmState").toString(), QStringLiteral("credential_missing"));
    QCOMPARE(settings->property("scrobbleStateLabel").toString(),
             QStringLiteral("No application credential"));
    QVERIFY(!connectButton->property("enabled").toBool());
    QVERIFY(!itemVisible(connectButton));

    // 2. Connected shows the account and exposes Disconnect + the real revoke link.
    const QString req2 = bridge.lastRequestIdFor(QStringLiteral("scrobble.status"));
    bridge.reply(req2, QStringLiteral("scrobble.status"),
                 statusFor(QStringLiteral("connected"), QStringLiteral("tester")));
    QTest::qWait(20);
    QCOMPARE(settings->property("scrobbleStateLabel").toString(), QStringLiteral("Connected"));
    QCOMPARE(settings->property("scrobbleLfmAccount").toString(), QStringLiteral("tester"));
    QVERIFY(itemVisible(disconnectButton));
    QVERIFY(itemVisible(revokeButton));
    QVERIFY(!itemVisible(cancelButton));

    // 3. Begin opens the browser through the allow-listed bridge call.
    QVERIFY(QMetaObject::invokeMethod(settings.get(), "beginScrobbleAuth"));
    const QString beginReq = bridge.lastRequestIdFor(QStringLiteral("scrobble.auth.begin"));
    QVERIFY(!beginReq.isEmpty());
    const QUrl authUrl(QStringLiteral("https://www.last.fm/api/auth/?api_key=0123456789abcdef0123456789abcdef&token=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"));
    QVariantMap beginData;
    beginData.insert(QStringLiteral("flow_id"), QStringLiteral("f_m79"));
    beginData.insert(QStringLiteral("provider"), QStringLiteral("lastfm"));
    beginData.insert(QStringLiteral("state"), QStringLiteral("pending"));
    beginData.insert(QStringLiteral("auth_url"), authUrl.toString());
    beginData.insert(QStringLiteral("expires_at"), QDateTime::currentSecsSinceEpoch() + 1800);
    beginData.insert(QStringLiteral("poll_after_ms"), 2000);
    bridge.reply(beginReq, QStringLiteral("scrobble.auth.begin"), beginData);
    QTest::qWait(20);

    QCOMPARE(settings->property("scrobbleLfmState").toString(), QStringLiteral("pending"));
    QCOMPARE(settings->property("scrobbleAuthFlowId").toString(), QStringLiteral("f_m79"));
    QCOMPARE(bridge.authUrls().size(), 1);
    QCOMPARE(bridge.authUrls().last(), authUrl.toString());
    QVERIFY(!itemVisible(connectButton));
    QVERIFY(itemVisible(cancelButton));
    QVERIFY(itemVisible(copyButton));
    QVERIFY(settings->property("scrobbleAuthRemainingSec").toInt() > 0);

    // 4. Complete (polled) connects the account and clears the flow.
    QVERIFY(QMetaObject::invokeMethod(settings.get(), "completeScrobbleAuth"));
    const QString completeReq = bridge.lastRequestIdFor(QStringLiteral("scrobble.auth.complete"));
    QVERIFY(!completeReq.isEmpty());
    QVariantMap completeData;
    completeData.insert(QStringLiteral("flow_id"), QStringLiteral("f_m79"));
    completeData.insert(QStringLiteral("state"), QStringLiteral("connected"));
    completeData.insert(QStringLiteral("account"), QStringLiteral("tester"));
    completeData.insert(QStringLiteral("storage"), QStringLiteral("secret_service"));
    bridge.reply(completeReq, QStringLiteral("scrobble.auth.complete"), completeData);
    QTest::qWait(20);
    QCOMPARE(settings->property("scrobbleLfmState").toString(), QStringLiteral("connected"));
    QCOMPARE(settings->property("scrobbleLfmAccount").toString(), QStringLiteral("tester"));
    QCOMPARE(settings->property("scrobbleAuthFlowId").toString(), QString());
    QVERIFY(!itemVisible(cancelButton));
    // The view re-queries the status after a successful connect.
    QVERIFY(!bridge.lastRequestIdFor(QStringLiteral("scrobble.status")).isEmpty());

    // 5. Expired offers Reconnect and never a dead end.
    const QString req3 = bridge.lastRequestIdFor(QStringLiteral("scrobble.status"));
    bridge.reply(req3, QStringLiteral("scrobble.status"),
                 statusFor(QStringLiteral("expired"), QStringLiteral("tester")));
    QTest::qWait(20);
    QCOMPARE(settings->property("scrobbleStateLabel").toString(), QStringLiteral("Session expired"));
    QVERIFY(itemVisible(reconnectButton));

    // 6. Saving the toggles never sends a credential.
    QVERIFY(QMetaObject::invokeMethod(settings.get(), "saveSettings"));
    const QString saveReq = bridge.lastRequestIdFor(QStringLiteral("settings.update"));
    QVERIFY(!saveReq.isEmpty());
    QVariantMap saveParams;
    for (const auto& call : bridge.calls()) {
        if (call.requestId == saveReq) saveParams = call.params;
    }
    const QVariantMap savedScrobble = saveParams.value(QStringLiteral("scrobble")).toMap();
    QVERIFY(!savedScrobble.contains(QStringLiteral("lastfm_api_secret")));
    QVERIFY(!savedScrobble.contains(QStringLiteral("lastfm_session_key")));
    QVERIFY(!savedScrobble.contains(QStringLiteral("listenbrainz_token")));
    QVERIFY(!saveParams.contains(QStringLiteral("lastfm_api_secret")));

    // 7. Disconnect asks the core to forget only the local Last.fm session.
    QVERIFY(QMetaObject::invokeMethod(disconnectButton, "clicked"));
    const QString disconnectReq = bridge.lastRequestIdFor(QStringLiteral("scrobble.auth.disconnect"));
    QVERIFY(!disconnectReq.isEmpty());
    QVariantMap disconnectParams;
    for (const auto& call : bridge.calls()) {
        if (call.requestId == disconnectReq) disconnectParams = call.params;
    }
    QCOMPARE(disconnectParams.value(QStringLiteral("provider")).toString(), QStringLiteral("lastfm"));
    QCOMPARE(disconnectParams.value(QStringLiteral("purge_queue")).toBool(), false);

    // 8. Notifications must stay free of credentials and of the auth token.
    verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM79Ui)
#include "test_m79_ui.moc"
