// UI Milestone 25 offscreen tests (Phase 1, Core M16 port mapping).
//
// Core M17 connection/tracker telemetry is not in the mirrored contract yet, so
// this suite covers the UPnP/NAT-PMP card, its view wiring, the four M16 display
// states that exist today, hint/accessibility coverage, and secret absence.
#include "stub_core_bridge.h"

#include <QFile>
#include <QGuiApplication>
#include <QJsonDocument>
#include <QJsonObject>
#include <QJsonParseError>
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
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        collectItems(child, out);
    }
}

QList<QQuickItem*> allItems(QQuickItem* root)
{
    QList<QQuickItem*> out;
    collectItems(root, out);
    return out;
}

QList<QQuickItem*> findItems(QQuickItem* root, const QString& objectName)
{
    QList<QQuickItem*> out;
    for (QQuickItem* item : allItems(root)) {
        if (item->objectName() == objectName) {
            out.append(item);
        }
    }
    return out;
}

QObject* accessibleAttached(QQuickItem* item)
{
    if (item == nullptr) {
        return nullptr;
    }
    for (QObject* child : item->children()) {
        if (QString::fromLatin1(child->metaObject()->className())
                .contains(QStringLiteral("AccessibleAttached"))) {
            return child;
        }
    }
    return nullptr;
}

QString accessibleName(QQuickItem* item)
{
    if (item == nullptr) {
        return {};
    }
    if (QObject* attached = accessibleAttached(item)) {
        const QString name = attached->property("name").toString();
        if (!name.isEmpty()) {
            return name;
        }
    }
    const QString fallback = item->property("accessibleName").toString();
    return fallback;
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

    void expose(QObject* bridge)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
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

    QVariant call0(const QString& typeName, const QString& method)
    {
        QObject* target = singleton(typeName);
        if (target == nullptr) {
            return {};
        }
        QVariant result;
        QMetaObject::invokeMethod(target, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, result));
        return result;
    }

    QVariant call(const QString& typeName, const QString& method, const QVariant& argument)
    {
        QObject* target = singleton(typeName);
        if (target == nullptr) {
            return {};
        }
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
    Host(int width = 960, int height = 720)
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

QVariantMap loadFixture()
{
    QFile file(QStringLiteral(M25_FIXTURE_PATH));
    if (!file.open(QIODevice::ReadOnly)) {
        return {};
    }
    QJsonParseError error {};
    const QJsonDocument document = QJsonDocument::fromJson(file.readAll(), &error);
    if (error.error != QJsonParseError::NoError) {
        return {};
    }
    return document.object().toVariantMap();
}

QVariantMap fixtureDiagnostics()
{
    const QVariantMap fixture = loadFixture();
    return fixture.value(QStringLiteral("diagnostics")).toMap();
}

QQuickItem* createCard(Harness& harness, Host& host, const QVariantMap& properties, bool& ok)
{
    auto component = harness.comp(QStringLiteral("PortMappingCard"));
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
    for (auto it = properties.constBegin(); it != properties.constEnd(); ++it) {
        item->setProperty(it.key().toUtf8().constData(), it.value());
    }
    item->setSize(QSizeF(800, 420));
    host.attach(item);
    QTest::qWait(20);
    return item;
}

QQuickItem* createConfigured(Harness& harness, Host& host, const QString& typeName,
                             const QVariantMap& properties, bool& ok)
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
    for (auto it = properties.constBegin(); it != properties.constEnd(); ++it) {
        item->setProperty(it.key().toUtf8().constData(), it.value());
    }
    item->setSize(QSizeF(900, 520));
    host.attach(item);
    QTest::qWait(20);
    return item;
}

int countVisible(QQuickItem* root, const QString& objectName)
{
    int count = 0;
    for (QQuickItem* item : findItems(root, objectName)) {
        if (item->isVisible()) {
            ++count;
        }
    }
    return count;
}

bool hasVisibleText(QQuickItem* root, const QString& needle)
{
    for (QQuickItem* item : allItems(root)) {
        if (!item->isVisible()) {
            continue;
        }
        const QVariant text = item->property("text");
        if (text.isValid() && text.toString().contains(needle)) {
            return true;
        }
    }
    return false;
}

bool clickItem(QQuickItem* item)
{
    return item != nullptr && QMetaObject::invokeMethod(item, "clicked");
}

QVariantMap fixtureDiagnosticsForTables()
{
    return fixtureDiagnostics();
}

QVariantList fixtureConnections()
{
    return fixtureDiagnostics().value(QStringLiteral("connections")).toList();
}

QVariantList fixtureTrackers()
{
    return fixtureDiagnostics().value(QStringLiteral("trackers")).toList();
}

QVariantMap fixtureSummary()
{
    return fixtureDiagnostics().value(QStringLiteral("connections_summary")).toMap();
}

QVariantList fixtureTrackerStates()
{
    return fixtureDiagnostics().value(QStringLiteral("tracker_states")).toList();
}

QVariantList makeConnectionRows(int count)
{
    QVariantList out;
    for (int i = 0; i < count; ++i) {
        QVariantMap row;
        row.insert(QStringLiteral("peer_id"), QStringLiteral("12D3KooWGeneratedPeer%1").arg(i));
        row.insert(QStringLiteral("peer_id_short"), QStringLiteral("gen%1").arg(i));
        row.insert(QStringLiteral("user_id"), QString());
        row.insert(QStringLiteral("direction"), i % 2 == 0 ? QStringLiteral("inbound") : QStringLiteral("outbound"));
        row.insert(QStringLiteral("transport"), i % 3 == 0 ? QStringLiteral("quic") : QStringLiteral("tcp"));
        row.insert(QStringLiteral("relayed"), i % 4 == 0);
        row.insert(QStringLiteral("limited"), false);
        row.insert(QStringLiteral("remote_addr"), QStringLiteral("/ip4/198.51.100.%1/tcp/4001").arg((i % 250) + 1));
        row.insert(QStringLiteral("opened_at"), 1700000000 + i);
        row.insert(QStringLiteral("last_activity_at"), 1700000100 + i);
        row.insert(QStringLiteral("protocols"), QStringList { QStringLiteral("/peerpolis/sync/1.0.0") });
        row.insert(QStringLiteral("active_streams"), 1);
        row.insert(QStringLiteral("bytes_in"), 1024);
        row.insert(QStringLiteral("bytes_out"), 2048);
        row.insert(QStringLiteral("rate_in_bps"), 10);
        row.insert(QStringLiteral("rate_out_bps"), 20);
        row.insert(QStringLiteral("discovery_source"), QStringLiteral("dht"));
        out.append(row);
    }
    return out;
}

QVariantMap networkDiagnosticsReply(const QVariantList& connections, int connectionsTotal,
                                   const QVariantList& trackers, int trackersTotal,
                                   const QString& state)
{
    const QVariantMap fixture = fixtureDiagnostics();
    QVariantMap reply;
    reply.insert(QStringLiteral("daemon_connected"), true);
    reply.insert(QStringLiteral("internet_reachability"),
                 fixture.value(QStringLiteral("internet_reachability")));
    reply.insert(QStringLiteral("internet_reachable"), fixture.value(QStringLiteral("internet_reachable")));
    reply.insert(QStringLiteral("nat_reachability_forced"),
                 fixture.value(QStringLiteral("nat_reachability_forced")));
    reply.insert(QStringLiteral("port_mapping"), fixture.value(QStringLiteral("port_mapping")));
    reply.insert(QStringLiteral("network_diagnostics_state"), state);
    reply.insert(QStringLiteral("connections"), connections);
    reply.insert(QStringLiteral("connections_total"), connectionsTotal);
    reply.insert(QStringLiteral("connections_limit"), 50);
    reply.insert(QStringLiteral("connections_summary"), fixtureSummary());
    reply.insert(QStringLiteral("trackers"), trackers);
    reply.insert(QStringLiteral("trackers_total"), trackersTotal);
    reply.insert(QStringLiteral("trackers_limit"), 100);
    reply.insert(QStringLiteral("tracker_states"), fixtureTrackerStates());
    return reply;
}

} // namespace

class TestM25Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void fixtureMatchesContract()
    {
        const QVariantMap fixture = loadFixture();
        QVERIFY2(!fixture.isEmpty(), "m25_diagnostics.json did not load");
        QCOMPARE(fixture.value(QStringLiteral("schema")).toString(),
                 QStringLiteral("peerpolis.m25.diagnostics.v1"));

        const QVariantMap diagnostics = fixture.value(QStringLiteral("diagnostics")).toMap();
        QCOMPARE(diagnostics.value(QStringLiteral("connections")).toList().size(), 3);
        QCOMPARE(diagnostics.value(QStringLiteral("trackers")).toList().size(), 3);
        QVERIFY(diagnostics.contains(QStringLiteral("connections_summary")));
        QVERIFY(diagnostics.contains(QStringLiteral("tracker_states")));
        QVERIFY(diagnostics.contains(QStringLiteral("port_mapping")));
        QCOMPARE(diagnostics.value(QStringLiteral("connections_total")).toInt(), 3);
        QCOMPARE(diagnostics.value(QStringLiteral("trackers_total")).toInt(), 3);

        const QByteArray diagnosticsJson =
                QJsonDocument::fromVariant(diagnostics).toJson(QJsonDocument::Compact);
        QVERIFY2(!diagnosticsJson.contains("SECRET_M25_FIXTURE_PASSKEY"),
                 "the DTO-shaped diagnostics fixture must not carry a raw passkey");
        const QString rawProbe = fixture.value(QStringLiteral("redaction_probe")).toMap()
                                         .value(QStringLiteral("raw_error")).toString();
        QVERIFY2(rawProbe.contains(QStringLiteral("passkey=")),
                 "the redaction probe must carry the raw passkey the mapper strips");
    }

    void portMappingPopulated()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        const QVariantMap diagnostics = fixtureDiagnostics();
        QVariantMap properties;
        properties.insert(QStringLiteral("portMapping"), diagnostics.value(QStringLiteral("port_mapping")));
        properties.insert(QStringLiteral("internetReachability"),
                          diagnostics.value(QStringLiteral("internet_reachability")));
        properties.insert(QStringLiteral("internetReachable"),
                          diagnostics.value(QStringLiteral("internet_reachable")));
        properties.insert(QStringLiteral("natForced"),
                          diagnostics.value(QStringLiteral("nat_reachability_forced")));
        properties.insert(QStringLiteral("daemonOnline"), true);
        properties.insert(QStringLiteral("supported"), true);

        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QCOMPARE(findItems(card, QStringLiteral("portMappingCard")).size(), 1);
        QCOMPARE(findItems(card, QStringLiteral("portMappingReachabilityBadge")).size(), 1);
        QCOMPARE(findItems(card, QStringLiteral("portMappingExternalIp")).size(), 1);
        QCOMPARE(findItems(card, QStringLiteral("portMappingRow")).size(), 2);

        auto* externalIp = findItems(card, QStringLiteral("portMappingExternalIp")).first();
        QCOMPARE(externalIp->property("text").toString(), QStringLiteral("203.0.113.7"));

        auto* badge = findItems(card, QStringLiteral("portMappingReachabilityBadge")).first();
        QCOMPARE(findItems(badge, QStringLiteral("hoverToolTip")).size(), 1);

        auto* lastError = findItems(card, QStringLiteral("portMappingLastError")).first();
        QVERIFY(lastError->isVisible());
        QVERIFY(lastError->property("text").toString().contains(QStringLiteral("timeout")));

        QVERIFY(!findItems(card, QStringLiteral("portMappingEmptyNotice")).first()->isVisible());
        QVERIFY(!findItems(card, QStringLiteral("portMappingUnsupportedNotice")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void portMappingEmpty()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap properties;
        properties.insert(QStringLiteral("portMapping"), QVariantMap {});
        properties.insert(QStringLiteral("internetReachability"), QStringLiteral("unknown"));
        properties.insert(QStringLiteral("daemonOnline"), true);
        properties.insert(QStringLiteral("supported"), true);

        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QCOMPARE(findItems(card, QStringLiteral("portMappingRow")).size(), 0);
        QCOMPARE(findItems(card, QStringLiteral("portMappingExternalIp")).first()->property("text").toString(),
                 QStringLiteral("Not mapped"));
        QVERIFY(findItems(card, QStringLiteral("portMappingEmptyNotice")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void portMappingUnsupported()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap properties;
        properties.insert(QStringLiteral("portMapping"), QVariantMap {});
        properties.insert(QStringLiteral("daemonOnline"), true);
        properties.insert(QStringLiteral("supported"), false);

        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QVERIFY(findItems(card, QStringLiteral("portMappingUnsupportedNotice")).first()->isVisible());
        QCOMPARE(findItems(card, QStringLiteral("portMappingRow")).size(), 0);
        verifyNoWarnings(harness.warnings);
    }

    void portMappingOffline()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap properties;
        properties.insert(QStringLiteral("portMapping"), QVariantMap {});
        properties.insert(QStringLiteral("daemonOnline"), false);
        properties.insert(QStringLiteral("supported"), true);

        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QVERIFY(findItems(card, QStringLiteral("portMappingOfflineNotice")).first()->isVisible());
        QCOMPARE(findItems(card, QStringLiteral("portMappingRow")).size(), 0);
        verifyNoWarnings(harness.warnings);
    }

    void portMappingCgnatAndForced()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap portMapping = fixtureDiagnostics().value(QStringLiteral("port_mapping")).toMap();
        portMapping.insert(QStringLiteral("cgnat_suspected"), true);
        portMapping.insert(QStringLiteral("state"), QStringLiteral("degraded"));

        QVariantMap properties;
        properties.insert(QStringLiteral("portMapping"), portMapping);
        properties.insert(QStringLiteral("internetReachability"), QStringLiteral("cgnat_suspected"));
        properties.insert(QStringLiteral("natForced"), true);
        properties.insert(QStringLiteral("daemonOnline"), true);
        properties.insert(QStringLiteral("supported"), true);

        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QVERIFY(findItems(card, QStringLiteral("portMappingCgnatWarning")).first()->isVisible());
        QVERIFY(findItems(card, QStringLiteral("portMappingForcedNote")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void diagnosticsViewPopulated()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
                qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");
        bridge.reply(diagId, QStringLiteral("diagnostics.get"), fixtureDiagnostics());
        QTest::qWait(40);

        QCOMPARE(findItems(view.get(), QStringLiteral("portMappingCard")).size(), 1);
        QVERIFY(findItems(view.get(), QStringLiteral("portMappingCard")).first()->isVisible());
        QCOMPARE(findItems(view.get(), QStringLiteral("portMappingExternalIp")).first()->property("text").toString(),
                 QStringLiteral("203.0.113.7"));
        QCOMPARE(findItems(view.get(), QStringLiteral("portMappingRow")).size(), 2);
        verifyNoWarnings(harness.warnings);
    }

    void diagnosticsViewOffline()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(false);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
                qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(20);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        if (!diagId.isEmpty()) {
            QVariantMap offline;
            offline.insert(QStringLiteral("daemon_connected"), false);
            offline.insert(QStringLiteral("internet_reachability"), QStringLiteral("unknown"));
            offline.insert(QStringLiteral("port_mapping"), QVariantMap {
                {QStringLiteral("mode"), QStringLiteral("unknown")},
                {QStringLiteral("protocol"), QStringLiteral("unknown")},
                {QStringLiteral("state"), QStringLiteral("unknown")},
                {QStringLiteral("mappings"), QVariantList {}},
            });
            bridge.reply(diagId, QStringLiteral("diagnostics.get"), offline);
        }
        QTest::qWait(30);

        QVERIFY(findItems(view.get(), QStringLiteral("diagnosticsOfflineBanner")).first()->isVisible());
        QCOMPARE(findItems(view.get(), QStringLiteral("portMappingCard")).size(), 1);
        QVERIFY(!findItems(view.get(), QStringLiteral("portMappingCard")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void diagnosticsViewError()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
                qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(20);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");
        bridge.fail(diagId, QStringLiteral("diagnostics.get"),
                    QStringLiteral("diagnostics backend unavailable"));
        QTest::qWait(30);

        QVERIFY(findItems(view.get(), QStringLiteral("diagnosticsErrorBanner")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void hintsAndAccessibility()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        const QStringList names {
            QStringLiteral("portMappingCard"),
            QStringLiteral("portMappingExternalIp"),
            QStringLiteral("portMappingReachabilityBadge"),
            QStringLiteral("portMappingRefreshHint"),
            QStringLiteral("portMappingRows"),
        };
        for (const QString& name : names) {
            const QVariantMap entry = harness.call(QStringLiteral("HintRegistry"),
                                                   QStringLiteral("entry"), name).toMap();
            QVERIFY2(!entry.isEmpty(), qPrintable(QStringLiteral("%1 missing from HintRegistry").arg(name)));
            QCOMPARE(entry.value(QStringLiteral("screen")).toString(), QStringLiteral("diagnostics"));
            QCOMPARE(entry.value(QStringLiteral("accessible")).toBool(), true);
        }

        bool ok = false;
        QQuickItem* card = createCard(harness, host, QVariantMap {
            {QStringLiteral("portMapping"), fixtureDiagnostics().value(QStringLiteral("port_mapping"))},
            {QStringLiteral("internetReachability"), QStringLiteral("mapped_unverified")},
            {QStringLiteral("daemonOnline"), true},
            {QStringLiteral("supported"), true},
        }, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        for (const QString& name : names) {
            const QList<QQuickItem*> items = findItems(card, name);
            QCOMPARE(items.size(), 1);
            QVERIFY2(!accessibleName(items.first()).isEmpty(),
                     qPrintable(QStringLiteral("%1 has no accessible name").arg(name)));
        }
        QCOMPARE(findItems(findItems(card, QStringLiteral("portMappingReachabilityBadge")).first(),
                           QStringLiteral("hoverToolTip")).size(), 1);
        verifyNoWarnings(harness.warnings);
    }

    void noSecretLeak()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* card = createCard(harness, host, QVariantMap {
            {QStringLiteral("portMapping"), fixtureDiagnostics().value(QStringLiteral("port_mapping"))},
            {QStringLiteral("internetReachability"), QStringLiteral("mapped_unverified")},
            {QStringLiteral("daemonOnline"), true},
            {QStringLiteral("supported"), true},
        }, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        const QString secret = QStringLiteral("SECRET_M25_FIXTURE_PASSKEY");
        const QStringList texts = labelTexts(card);
        for (const QString& text : texts) {
            QVERIFY2(!text.contains(secret), "a fixture passkey reached a rendered label");
            QVERIFY2(!text.contains(QStringLiteral("passkey")), "a passkey parameter reached a rendered label");
            QVERIFY2(!text.contains(QStringLiteral("http://")), "a raw gateway URL reached a rendered label");
        }
        verifyNoWarnings(harness.warnings);
    }

    void connectionTablePopulated()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* table = createConfigured(harness, host, QStringLiteral("ConnectionTable"), QVariantMap {
            {QStringLiteral("rows"), fixtureConnections()},
            {QStringLiteral("summary"), fixtureSummary()},
            {QStringLiteral("total"), 8},
            {QStringLiteral("loaded"), 3},
            {QStringLiteral("loadingMore"), false},
        }, ok);
        QVERIFY2(ok && table != nullptr, "ConnectionTable failed to instantiate");

        QCOMPARE(findItems(table, QStringLiteral("connectionTable")).size(), 1);
        QCOMPARE(findItems(table, QStringLiteral("connectionRow")).size(), 3);
        QCOMPARE(findItems(table, QStringLiteral("connectionShowingLabel")).first()->property("text").toString(),
                 QStringLiteral("showing 3 of 8"));
        QCOMPARE(countVisible(table, QStringLiteral("connectionRelayBadge")), 1);
        QCOMPARE(countVisible(table, QStringLiteral("connectionLimitedBadge")), 1);
        QVERIFY(findItems(table, QStringLiteral("connectionLoadMoreButton")).first()->isVisible());
        QVERIFY(hasVisibleText(table, QStringLiteral("WebTransport")));
        QVERIFY(hasVisibleText(table, QStringLiteral("inbound")));
        verifyNoWarnings(harness.warnings);
    }

    void connectionFilters()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* table = createConfigured(harness, host, QStringLiteral("ConnectionTable"), QVariantMap {
            {QStringLiteral("rows"), fixtureConnections()},
            {QStringLiteral("summary"), fixtureSummary()},
            {QStringLiteral("total"), 8},
            {QStringLiteral("loaded"), 3},
        }, ok);
        QVERIFY2(ok && table != nullptr, "ConnectionTable failed to instantiate");

        table->setProperty("directionFilter", QStringLiteral("inbound"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 1);
        QCOMPARE(findItems(table, QStringLiteral("connectionRow")).size(), 1);

        table->setProperty("directionFilter", QStringLiteral("all"));
        table->setProperty("transportFilter", QStringLiteral("webtransport"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 1);
        QCOMPARE(findItems(table, QStringLiteral("connectionRow")).size(), 1);

        table->setProperty("transportFilter", QStringLiteral("all"));
        table->setProperty("relayFilter", QStringLiteral("relayed"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 1);

        table->setProperty("relayFilter", QStringLiteral("direct"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 2);
        QCOMPARE(findItems(table, QStringLiteral("connectionRow")).size(), 2);

        table->setProperty("relayFilter", QStringLiteral("all"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 3);
        verifyNoWarnings(harness.warnings);
    }

    void connectionLoadMore()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* table = createConfigured(harness, host, QStringLiteral("ConnectionTable"), QVariantMap {
            {QStringLiteral("rows"), fixtureConnections()},
            {QStringLiteral("summary"), fixtureSummary()},
            {QStringLiteral("total"), 8},
            {QStringLiteral("loaded"), 3},
        }, ok);
        QVERIFY2(ok && table != nullptr, "ConnectionTable failed to instantiate");

        QSignalSpy spy(table, SIGNAL(loadMoreRequested()));
        QVERIFY(clickItem(findItems(table, QStringLiteral("connectionLoadMoreButton")).first()));
        QCOMPARE(spy.count(), 1);
        verifyNoWarnings(harness.warnings);
    }

    void trackerTablePopulated()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* table = createConfigured(harness, host, QStringLiteral("TrackerTable"), QVariantMap {
            {QStringLiteral("rows"), fixtureTrackers()},
            {QStringLiteral("stateCounts"), fixtureTrackerStates()},
            {QStringLiteral("total"), 3},
            {QStringLiteral("loaded"), 3},
        }, ok);
        QVERIFY2(ok && table != nullptr, "TrackerTable failed to instantiate");

        QCOMPARE(findItems(table, QStringLiteral("trackerTable")).size(), 1);
        QCOMPARE(findItems(table, QStringLiteral("trackerRow")).size(), 3);
        QCOMPARE(findItems(table, QStringLiteral("trackerShowingLabel")).first()->property("text").toString(),
                 QStringLiteral("showing 3 of 3"));
        QCOMPARE(countVisible(table, QStringLiteral("trackerPrivateBadge")), 1);
        QCOMPARE(countVisible(table, QStringLiteral("trackerInjectedBadge")), 1);
        QVERIFY(hasVisibleText(table, QStringLiteral("https://[redacted]")));
        QVERIFY(hasVisibleText(table, QStringLiteral("Next: unknown")));
        QVERIFY(!findItems(table, QStringLiteral("trackerLoadMoreButton")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void trackerFilters()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* table = createConfigured(harness, host, QStringLiteral("TrackerTable"), QVariantMap {
            {QStringLiteral("rows"), fixtureTrackers()},
            {QStringLiteral("stateCounts"), fixtureTrackerStates()},
            {QStringLiteral("total"), 3},
            {QStringLiteral("loaded"), 3},
        }, ok);
        QVERIFY2(ok && table != nullptr, "TrackerTable failed to instantiate");

        table->setProperty("stateFilter", QStringLiteral("error"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 1);
        QCOMPARE(findItems(table, QStringLiteral("trackerRow")).size(), 1);

        table->setProperty("stateFilter", QStringLiteral("all"));
        table->setProperty("originFilter", QStringLiteral("config"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 1);

        table->setProperty("originFilter", QStringLiteral("all"));
        table->setProperty("stateFilter", QStringLiteral("active"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 1);

        table->setProperty("stateFilter", QStringLiteral("all"));
        QTest::qWait(20);
        QCOMPARE(table->property("filtered").toList().size(), 3);
        verifyNoWarnings(harness.warnings);
    }

    void trackerLoadMore()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* table = createConfigured(harness, host, QStringLiteral("TrackerTable"), QVariantMap {
            {QStringLiteral("rows"), fixtureTrackers()},
            {QStringLiteral("stateCounts"), fixtureTrackerStates()},
            {QStringLiteral("total"), 5},
            {QStringLiteral("loaded"), 3},
        }, ok);
        QVERIFY2(ok && table != nullptr, "TrackerTable failed to instantiate");

        QSignalSpy spy(table, SIGNAL(loadMoreRequested()));
        QVERIFY(clickItem(findItems(table, QStringLiteral("trackerLoadMoreButton")).first()));
        QCOMPARE(spy.count(), 1);
        verifyNoWarnings(harness.warnings);
    }

    void diagnosticsViewNetworkOk()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        bridge.setCapabilities(true,
                                QVariantMap { {QStringLiteral("network_diagnostics"), true} },
                                QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
                qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");
        bridge.reply(diagId, QStringLiteral("diagnostics.get"), fixtureDiagnosticsForTables());
        QTest::qWait(50);

        QCOMPARE(findItems(view.get(), QStringLiteral("connectionTable")).size(), 1);
        QVERIFY(findItems(view.get(), QStringLiteral("connectionTable")).first()->isVisible());
        QCOMPARE(findItems(view.get(), QStringLiteral("connectionRow")).size(), 3);
        QCOMPARE(findItems(view.get(), QStringLiteral("trackerTable")).size(), 1);
        QVERIFY(findItems(view.get(), QStringLiteral("trackerTable")).first()->isVisible());
        QCOMPARE(findItems(view.get(), QStringLiteral("trackerRow")).size(), 3);
        QVERIFY(!findItems(view.get(), QStringLiteral("diagnosticsErrorBanner")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void diagnosticsViewNetworkEmpty()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        bridge.setCapabilities(true,
                                QVariantMap { {QStringLiteral("network_diagnostics"), true} },
                                QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
                qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");
        bridge.reply(diagId, QStringLiteral("diagnostics.get"),
                     networkDiagnosticsReply(QVariantList {}, 0, QVariantList {}, 0, QStringLiteral("empty")));
        QTest::qWait(50);

        QVERIFY(findItems(view.get(), QStringLiteral("networkDiagnosticsEmptyNotice")).first()->isVisible());
        QCOMPARE(findItems(view.get(), QStringLiteral("networkDiagnosticsEmptyRefresh")).size(), 1);
        QVERIFY(!findItems(view.get(), QStringLiteral("connectionTable")).first()->isVisible());
        QVERIFY(!findItems(view.get(), QStringLiteral("trackerTable")).first()->isVisible());
        QVERIFY(!findItems(view.get(), QStringLiteral("diagnosticsErrorBanner")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void diagnosticsViewNetworkUnsupported()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        const QString upgrade =
                QStringLiteral("Connection and tracker telemetry require peerpolisd 0.17.0 or newer.");
        bridge.setCapabilities(true,
                                QVariantMap { {QStringLiteral("network_diagnostics"), false} },
                                QVariantMap { {QStringLiteral("network_diagnostics"), upgrade} });
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
                qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");
        bridge.reply(diagId, QStringLiteral("diagnostics.get"),
                     networkDiagnosticsReply(QVariantList {}, 0, QVariantList {}, 0,
                                             QStringLiteral("unsupported")));
        QTest::qWait(50);

        QVERIFY(findItems(view.get(), QStringLiteral("networkDiagnosticsUnsupportedNotice")).first()->isVisible());
        QVERIFY(hasVisibleText(view.get(), QStringLiteral("0.17.0")));
        QVERIFY(!findItems(view.get(), QStringLiteral("diagnosticsErrorBanner")).first()->isVisible());
        QVERIFY(!findItems(view.get(), QStringLiteral("connectionTable")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void diagnosticsViewNetworkError()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        bridge.setCapabilities(true,
                                QVariantMap { {QStringLiteral("network_diagnostics"), true} },
                                QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
                qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");
        bridge.fail(diagId, QStringLiteral("diagnostics.get"),
                    QStringLiteral("diagnostics backend unavailable"));
        QTest::qWait(30);

        QVERIFY(findItems(view.get(), QStringLiteral("diagnosticsErrorBanner")).first()->isVisible());
        QCOMPARE(view->property("networkDiagnosticsState").toString(), QStringLiteral("error"));
        QVERIFY(!findItems(view.get(), QStringLiteral("connectionTable")).first()->isVisible());
        verifyNoWarnings(harness.warnings);
    }

    void paginationWindowPreserved()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        bridge.setCapabilities(true,
                                QVariantMap { {QStringLiteral("network_diagnostics"), true} },
                                QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
                qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");
        bridge.reply(diagId, QStringLiteral("diagnostics.get"),
                     networkDiagnosticsReply(makeConnectionRows(50), 60, QVariantList {}, 0,
                                             QStringLiteral("ok")));
        QTest::qWait(50);
        QCOMPARE(view->property("connections").toList().size(), 50);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "loadMoreConnections"));
        QTest::qWait(30);
        const StubCoreBridge::Call* moreCall = bridge.lastCallFor(QStringLiteral("diagnostics.get"));
        QVERIFY(moreCall != nullptr);
        QCOMPARE(moreCall->params.value(QStringLiteral("connections_offset")).toInt(), 50);
        QCOMPARE(moreCall->params.value(QStringLiteral("connections_limit")).toInt(), 50);
        const QString moreId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY(!moreId.isEmpty());
        QVERIFY(moreId != diagId);

        QVariantMap more;
        more.insert(QStringLiteral("connections"), makeConnectionRows(60).mid(48, 12));
        more.insert(QStringLiteral("connections_total"), 60);
        bridge.reply(moreId, QStringLiteral("diagnostics.get"), more);
        QTest::qWait(50);
        QCOMPARE(view->property("connections").toList().size(), 60);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);
        const StubCoreBridge::Call* refreshCall = bridge.lastCallFor(QStringLiteral("diagnostics.get"));
        QVERIFY(refreshCall != nullptr);
        QCOMPARE(refreshCall->params.value(QStringLiteral("connections_limit")).toInt(), 60);
        QCOMPARE(refreshCall->params.value(QStringLiteral("trackers_limit")).toInt(), 100);
        verifyNoWarnings(harness.warnings);
    }

    void networkTableHints()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        const QStringList tableNames {
            QStringLiteral("connectionTable"),
            QStringLiteral("connectionDirectionFilter"),
            QStringLiteral("connectionTransportFilter"),
            QStringLiteral("connectionRelayFilter"),
            QStringLiteral("connectionLoadMoreButton"),
            QStringLiteral("connectionRows"),
            QStringLiteral("connectionEmptyNotice"),
            QStringLiteral("connectionShowingLabel"),
            QStringLiteral("trackerTable"),
            QStringLiteral("trackerStateFilter"),
            QStringLiteral("trackerOriginFilter"),
            QStringLiteral("trackerLoadMoreButton"),
            QStringLiteral("trackerRows"),
            QStringLiteral("trackerEmptyNotice"),
            QStringLiteral("trackerShowingLabel"),
            QStringLiteral("trackerStateCounts"),
            QStringLiteral("trackerPrivateBadge"),
            QStringLiteral("trackerInjectedBadge"),
        };
        for (const QString& name : tableNames) {
            const QVariantMap entry = harness.call(QStringLiteral("HintRegistry"),
                                                   QStringLiteral("entry"), name).toMap();
            QVERIFY2(!entry.isEmpty(), qPrintable(QStringLiteral("%1 missing from HintRegistry").arg(name)));
            QCOMPARE(entry.value(QStringLiteral("screen")).toString(), QStringLiteral("diagnostics"));
        }

        const QStringList viewNames {
            QStringLiteral("networkDiagnosticsUnsupportedNotice"),
            QStringLiteral("networkDiagnosticsEmptyNotice"),
            QStringLiteral("networkDiagnosticsEmptyRefresh"),
        };
        for (const QString& name : viewNames) {
            const QVariantMap entry = harness.call(QStringLiteral("HintRegistry"),
                                                   QStringLiteral("entry"), name).toMap();
            QVERIFY2(!entry.isEmpty(), qPrintable(QStringLiteral("%1 missing from HintRegistry").arg(name)));
            QCOMPARE(entry.value(QStringLiteral("screen")).toString(), QStringLiteral("diagnostics"));
        }

        bool ok = false;
        QQuickItem* connections = createConfigured(harness, host, QStringLiteral("ConnectionTable"), QVariantMap {
            {QStringLiteral("rows"), fixtureConnections()},
            {QStringLiteral("summary"), fixtureSummary()},
            {QStringLiteral("total"), 8},
            {QStringLiteral("loaded"), 3},
        }, ok);
        QVERIFY2(ok && connections != nullptr, "ConnectionTable failed to instantiate");
        for (const QString& name : QStringList {
                 QStringLiteral("connectionTable"),
                 QStringLiteral("connectionDirectionFilter"),
                 QStringLiteral("connectionTransportFilter"),
                 QStringLiteral("connectionRelayFilter"),
                 QStringLiteral("connectionLoadMoreButton"),
                 QStringLiteral("connectionRows"),
                 QStringLiteral("connectionEmptyNotice"),
                 QStringLiteral("connectionShowingLabel"),
             }) {
            const QList<QQuickItem*> items = findItems(connections, name);
            QVERIFY2(!items.isEmpty(), qPrintable(QStringLiteral("%1 not instantiated").arg(name)));
            QVERIFY2(!accessibleName(items.first()).isEmpty(),
                     qPrintable(QStringLiteral("%1 has no accessible name").arg(name)));
        }

        QQuickItem* tracker = createConfigured(harness, host, QStringLiteral("TrackerTable"), QVariantMap {
            {QStringLiteral("rows"), fixtureTrackers()},
            {QStringLiteral("stateCounts"), fixtureTrackerStates()},
            {QStringLiteral("total"), 3},
            {QStringLiteral("loaded"), 3},
        }, ok);
        QVERIFY2(ok && tracker != nullptr, "TrackerTable failed to instantiate");
        for (const QString& name : QStringList {
                 QStringLiteral("trackerTable"),
                 QStringLiteral("trackerStateFilter"),
                 QStringLiteral("trackerOriginFilter"),
                 QStringLiteral("trackerRows"),
                 QStringLiteral("trackerEmptyNotice"),
                 QStringLiteral("trackerShowingLabel"),
                 QStringLiteral("trackerStateCounts"),
                 QStringLiteral("trackerPrivateBadge"),
                 QStringLiteral("trackerInjectedBadge"),
             }) {
            const QList<QQuickItem*> items = findItems(tracker, name);
            QVERIFY2(!items.isEmpty(), qPrintable(QStringLiteral("%1 not instantiated").arg(name)));
            QVERIFY2(!accessibleName(items.first()).isEmpty(),
                     qPrintable(QStringLiteral("%1 has no accessible name").arg(name)));
        }
        verifyNoWarnings(harness.warnings);
    }

    void m66_12CastDiagnosticsCardRendersRedactedSummary()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        bridge.setCapabilities(true,
                               QVariantMap { {QStringLiteral("network_diagnostics"), true} },
                               QVariantMap {});
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        auto component = harness.comp(QStringLiteral("DiagnosticsView"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> view(
            qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        QVERIFY(view != nullptr);
        host.attach(view.get());
        QTest::qWait(30);

        QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
        QTest::qWait(30);
        const QString diagId = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
        QVERIFY2(!diagId.isEmpty(), "diagnostics.get was not requested");

        QVariantMap reply = networkDiagnosticsReply(QVariantList {}, 0, QVariantList {}, 0,
                                                    QStringLiteral("empty"));
        reply.insert(QStringLiteral("cast"), QVariantMap {
            {QStringLiteral("chromecast_enabled"), true},
            {QStringLiteral("supported"), true},
            {QStringLiteral("discovery"), QVariantMap {
                {QStringLiteral("avahi_active"), true},
                {QStringLiteral("mdns_active"), true},
                {QStringLiteral("continuous_running"), true},
                {QStringLiteral("interfaces"), QStringList { QStringLiteral("wlp0s20f3") }},
                {QStringLiteral("devices_count"), 2},
                {QStringLiteral("chromecast_count"), 1},
                {QStringLiteral("dlna_count"), 1},
            }},
            {QStringLiteral("media_server"), QVariantMap {
                {QStringLiteral("daemon_lan_available"), true},
                {QStringLiteral("daemon_port"), 18420},
                {QStringLiteral("client_feeder_running"), true},
                {QStringLiteral("client_feeder_port"), 49201},
            }},
            {QStringLiteral("session"), QVariantMap {
                {QStringLiteral("state"), QStringLiteral("active")},
                {QStringLiteral("connected"), true},
                {QStringLiteral("active_kind"), QStringLiteral("chromecast")},
                {QStringLiteral("transport"), QStringLiteral("PLAYING")},
                {QStringLiteral("last_error_code"), QStringLiteral("load_failed")},
                {QStringLiteral("last_detailed_error_code"), 104},
            }},
        });
        bridge.reply(diagId, QStringLiteral("diagnostics.get"), reply);
        QTest::qWait(50);

        const QList<QQuickItem*> cards = findItems(view.get(), QStringLiteral("castDiagnosticsCard"));
        QCOMPARE(cards.size(), 1);
        QVERIFY(cards.first()->isVisible());

        const QString cardText = labelTexts(cards.first()).join(QStringLiteral(" | "));
        QVERIFY2(cardText.contains(QStringLiteral("Enabled")), qPrintable(cardText));
        QVERIFY2(cardText.contains(QStringLiteral("Supported")), qPrintable(cardText));
        QVERIFY2(cardText.contains(QStringLiteral("wlp0s20f3")), qPrintable(cardText));
        QVERIFY2(cardText.contains(QStringLiteral("port 18420")), qPrintable(cardText));
        QVERIFY2(cardText.contains(QStringLiteral("port 49201")), qPrintable(cardText));
        QVERIFY2(cardText.contains(QStringLiteral("load_failed (104)")), qPrintable(cardText));
        QVERIFY2(!cardText.contains(QStringLiteral("http://")), qPrintable(cardText));
        QVERIFY2(!cardText.contains(QStringLiteral("file://")), qPrintable(cardText));
        QVERIFY2(!cardText.contains(QStringLiteral("/cast/")), qPrintable(cardText));
        verifyNoWarnings(harness.warnings);
    }
};

QTEST_MAIN(TestM25Ui)
#include "test_m25_ui.moc"
