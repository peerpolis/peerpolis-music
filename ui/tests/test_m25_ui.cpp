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
};

QTEST_MAIN(TestM25Ui)
#include "test_m25_ui.moc"
