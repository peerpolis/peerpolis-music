// UI Milestone 25.1 offscreen tests: Core M16.1 port reachability self-test.
//
// Covers the idle/running/deferred-reply lifecycle, every landed verdict and
// sub-condition, stale evidence, refresh non-interference, double-click
// single-flight, cooldown evidence retention, disconnect/navigation behavior
// and hint/accessibility coverage. No network, no daemon: the stub bridge
// records every call and replies only when the test asks it to.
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
    return item->property("accessibleName").toString();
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

    QVariant call(const QString& typeName, const QString& method, const QVariant& argument)
    {
        QObject* target = engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"), typeName);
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
    Host()
    {
        window.resize(960, 720);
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
    QFile file(QStringLiteral(M25_1_FIXTURE_PATH));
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
    return loadFixture().value(QStringLiteral("diagnostics")).toMap();
}

QVariantMap fixtureResult(const QString& name)
{
    return loadFixture().value(QStringLiteral("results")).toMap().value(name).toMap();
}

QVariantMap diagnosticsWithResult(const QString& resultName)
{
    QVariantMap diagnostics = fixtureDiagnostics();
    diagnostics.insert(QStringLiteral("last_reachability_test"), fixtureResult(resultName));
    return diagnostics;
}

QVariantMap diagnosticsUnsupported()
{
    QVariantMap diagnostics = fixtureDiagnostics();
    diagnostics.insert(QStringLiteral("reachability_test_supported"), false);
    diagnostics.insert(QStringLiteral("reachability_test_action_enabled"), false);
    diagnostics.insert(QStringLiteral("reachability_test_disabled_code"), QStringLiteral("unsupported"));
    diagnostics.insert(QStringLiteral("reachability_test_disabled_message"),
                       QStringLiteral("This peerpolisd build cannot run the external reachability test."));
    return diagnostics;
}

QQuickItem* createItem(Harness& harness, Host& host, const QString& typeName,
                       const QVariantMap& properties, bool& ok, const QSizeF& size = QSizeF(900, 620))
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
    item->setSize(size);
    host.attach(item);
    QTest::qWait(25);
    return item;
}

QQuickItem* createCard(Harness& harness, Host& host, const QVariantMap& properties, bool& ok)
{
    QVariantMap merged;
    merged.insert(QStringLiteral("daemonOnline"), true);
    merged.insert(QStringLiteral("supported"), true);
    merged.insert(QStringLiteral("testSupported"), true);
    merged.insert(QStringLiteral("testActionEnabled"), true);
    for (auto it = properties.constBegin(); it != properties.constEnd(); ++it) {
        merged.insert(it.key(), it.value());
    }
    return createItem(harness, host, QStringLiteral("PortMappingCard"), merged, ok, QSizeF(800, 640));
}

void replyLastDiagnostics(StubCoreBridge& bridge, const QVariantMap& payload)
{
    const QString id = bridge.lastRequestIdFor(QStringLiteral("diagnostics.get"));
    if (id.isEmpty()) {
        return;
    }
    bridge.reply(id, QStringLiteral("diagnostics.get"), payload);
}

void clickItem(QQuickItem* item)
{
    if (item != nullptr) {
        QMetaObject::invokeMethod(item, "clicked");
    }
}

QQuickItem* first(QQuickItem* root, const QString& name)
{
    const auto items = findItems(root, name);
    return items.isEmpty() ? nullptr : items.first();
}

} // namespace

class TestM25_1Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void fixtureMatchesContract()
    {
        const QVariantMap fixture = loadFixture();
        QVERIFY2(!fixture.isEmpty(), "m25_1_reachability.json did not load");
        QCOMPARE(fixture.value(QStringLiteral("schema")).toString(),
                 QStringLiteral("peerpolis.m25_1.reachability.v1"));

        const QVariantMap diagnostics = fixture.value(QStringLiteral("diagnostics")).toMap();
        QVERIFY(diagnostics.contains(QStringLiteral("reachability_test_supported")));
        QVERIFY(diagnostics.contains(QStringLiteral("reachability_test_action_enabled")));
        QVERIFY(diagnostics.contains(QStringLiteral("last_reachability_test")));
        QVERIFY(diagnostics.contains(QStringLiteral("port_mapping")));

        const QVariantMap results = fixture.value(QStringLiteral("results")).toMap();
        const QStringList required {
            QStringLiteral("open"), QStringLiteral("stale_open"), QStringLiteral("closed"),
            QStringLiteral("closed_identity"), QStringLiteral("closed_accept"), QStringLiteral("cgnat"),
            QStringLiteral("timeout"), QStringLiteral("no_peer"), QStringLiteral("cooldown"),
            QStringLiteral("disabled_off"), QStringLiteral("disabled_nat"),
            QStringLiteral("disabled_forced_private"), QStringLiteral("no_mapping"),
            QStringLiteral("unsupported_untraced"), QStringLiteral("unsupported_private"),
            QStringLiteral("unsupported_generic"), QStringLiteral("truncated_open")
        };
        for (const QString& name : required) {
            const QVariantMap result = results.value(name).toMap();
            QVERIFY2(!result.isEmpty(), qPrintable(QStringLiteral("missing result %1").arg(name)));
            QVERIFY2(!result.value(QStringLiteral("verdict")).toString().isEmpty(), qPrintable(name));
            QVERIFY2(result.contains(QStringLiteral("executed")), qPrintable(name));
        }
        QVERIFY2(fixture.value(QStringLiteral("redaction_probe")).toMap()
                         .value(QStringLiteral("raw_error")).toString()
                         .contains(QStringLiteral("passkey=")),
                 "redaction probe must carry the raw secret");
        const QByteArray diagnosticsJson =
                QJsonDocument::fromVariant(diagnostics).toJson(QJsonDocument::Compact);
        QVERIFY2(!diagnosticsJson.contains("SECRET_M251_FIXTURE"),
                 "the DTO-shaped diagnostics fixture must not carry the raw secret");
    }

    void idleStateShowsAction()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* card = createCard(harness, host, {}, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QQuickItem* button = first(card, QStringLiteral("testReachabilityButton"));
        QVERIFY(button != nullptr);
        QCOMPARE(button->property("enabled").toBool(), true);
        QCOMPARE(button->property("text").toString(), QStringLiteral("Test reachability"));
        QVERIFY(!accessibleName(button).trimmed().isEmpty());
        QVERIFY(button->findChild<QQuickItem*>(QStringLiteral("hoverToolTip")) != nullptr);

        QQuickItem* badge = first(card, QStringLiteral("reachabilityTestStatusBadge"));
        QVERIFY(badge != nullptr);
        QVERIFY(hasVisibleText(badge, QStringLiteral("Not tested")));
        QVERIFY(!badge->property("stateName").toString().isEmpty());
        QVERIFY(!badge->property("stateHint").toString().isEmpty());
        QVERIFY(!accessibleName(badge).trimmed().isEmpty());
        QCOMPARE(findItems(card, QStringLiteral("reachabilityTargetRow")).size(), 0);
        verifyNoWarnings(harness.warnings);
    }

    void unsupportedCapabilityDisablesAction()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap properties;
        properties.insert(QStringLiteral("testSupported"), false);
        properties.insert(QStringLiteral("testActionEnabled"), false);
        properties.insert(QStringLiteral("testDisabledMessage"),
                          QStringLiteral("This peerpolisd build cannot run the external reachability test."));
        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QQuickItem* button = first(card, QStringLiteral("testReachabilityButton"));
        QCOMPARE(button->property("enabled").toBool(), false);

        QQuickItem* notice = first(card, QStringLiteral("reachabilityTestDisabledNotice"));
        QVERIFY(notice != nullptr);
        QVERIFY(notice->isVisible());
        QVERIFY(notice->property("text").toString().contains(QStringLiteral("cannot run")));

        // Direct activation must not emit a request when the gate is closed.
        QSignalSpy spy(card, SIGNAL(testRequested()));
        clickItem(button);
        QCOMPARE(spy.size(), 0);
        verifyNoWarnings(harness.warnings);
    }

    void disabledReasonIsVisible()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        const QList<QPair<QString, QString>> cases {
            { QStringLiteral("off"),
              QStringLiteral("Port mapping is set to off. Enable port mapping ([network] port_mapping = auto, upnp or natpmp), then test reachability.") },
            { QStringLiteral("nat"),
              QStringLiteral("The daemon is running with --disable-nat. Restart peerpolisd without that flag to test reachability.") },
            { QStringLiteral("forced"),
              QStringLiteral("Reachability is forced private by configuration; the external test is intentionally disabled.") }
        };
        for (const auto& pair : cases) {
            QVariantMap properties;
            properties.insert(QStringLiteral("testActionEnabled"), false);
            properties.insert(QStringLiteral("testDisabledMessage"), pair.second);
            bool ok = false;
            QQuickItem* card = createCard(harness, host, properties, ok);
            QVERIFY2(ok && card != nullptr, qPrintable(pair.first));
            QQuickItem* notice = first(card, QStringLiteral("reachabilityTestDisabledNotice"));
            QVERIFY2(notice->isVisible(), qPrintable(pair.first));
            QCOMPARE(notice->property("text").toString(), pair.second);
            QCOMPARE(first(card, QStringLiteral("testReachabilityButton"))->property("enabled").toBool(), false);
            card->deleteLater();
        }
        verifyNoWarnings(harness.warnings);
    }

    void runningStateAndDeferredReply()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* view = createItem(harness, host, QStringLiteral("DiagnosticsView"),
                                      QVariantMap {{ QStringLiteral("autoRefreshEnabled"), false }}, ok);
        QVERIFY2(ok && view != nullptr, "DiagnosticsView failed to instantiate");
        QTest::qWait(30);
        QVERIFY(QMetaObject::invokeMethod(view, "refresh"));
        QTest::qWait(30);
        replyLastDiagnostics(bridge, fixtureDiagnostics());
        QTest::qWait(40);

        QQuickItem* card = first(view, QStringLiteral("portMappingCard"));
        QVERIFY(card != nullptr);
        QQuickItem* button = first(card, QStringLiteral("testReachabilityButton"));
        QVERIFY(button != nullptr);
        QCOMPARE(button->property("enabled").toBool(), true);

        clickItem(button);
        const QString id = bridge.lastRequestIdFor(QStringLiteral("diagnostics.runReachabilityTest"));
        QVERIFY2(!id.isEmpty(), "diagnostics.runReachabilityTest was not requested");
        QCOMPARE(bridge.requestCount(QStringLiteral("diagnostics.runReachabilityTest")), 1);
        QTest::qWait(20);

        // Deferred reply: the pending state is visible before the answer.
        QCOMPARE(view->property("reachabilityRunning").toBool(), true);
        QCOMPARE(button->property("enabled").toBool(), false);
        QCOMPARE(button->property("text").toString(), QStringLiteral("Testing…"));
        QVERIFY(hasVisibleText(card, QStringLiteral("Testing")));

        // The handler self-guards even though the harness bypasses `enabled`.
        clickItem(button);
        QCOMPARE(bridge.requestCount(QStringLiteral("diagnostics.runReachabilityTest")), 1);

        bridge.reply(id, QStringLiteral("diagnostics.runReachabilityTest"), fixtureResult(QStringLiteral("open")));
        QTest::qWait(40);
        QCOMPARE(view->property("reachabilityRunning").toBool(), false);
        QCOMPARE(button->property("enabled").toBool(), true);
        QCOMPARE(button->property("text").toString(), QStringLiteral("Test again"));
        QVERIFY(hasVisibleText(card, QStringLiteral("Reachable")));
        verifyNoWarnings(harness.warnings);
    }

    void openResultShowsEvidence()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap properties;
        properties.insert(QStringLiteral("testResult"), fixtureResult(QStringLiteral("open")));
        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QVERIFY(hasVisibleText(card, QStringLiteral("Reachable")));
        QVERIFY(hasVisibleText(card, QStringLiteral("accepted a connection from outside")));

        const auto rows = findItems(card, QStringLiteral("reachabilityTargetRow"));
        QCOMPARE(rows.size(), 1);
        const QStringList rowTexts = labelTexts(rows.first());
        QVERIFY2(rowTexts.join(QStringLiteral(" ")).contains(QStringLiteral("libp2p TCP")),
                 qPrintable(rowTexts.join(QStringLiteral("|"))));
        QVERIFY(rowTexts.join(QStringLiteral(" ")).contains(QStringLiteral("41001")));
        QVERIFY(rowTexts.join(QStringLiteral(" ")).contains(QStringLiteral("4001")));
        QVERIFY(rowTexts.join(QStringLiteral(" ")).contains(QStringLiteral("41 ms")));
        QVERIFY(rowTexts.join(QStringLiteral(" ")).contains(QStringLiteral("peer identity handshake")));
        QVERIFY(!accessibleName(rows.first()).trimmed().isEmpty());

        const QString footer = first(card, QStringLiteral("reachabilityTestFooter"))->property("text").toString();
        QVERIFY2(footer.contains(QStringLiteral("Tested at")), qPrintable(footer));
        QVERIFY2(footer.contains(QStringLiteral("12D3KooW")), qPrintable(footer));
        QVERIFY2(footer.contains(QStringLiteral("took 1.2 s")), qPrintable(footer));

        const QString remediation = first(card, QStringLiteral("reachabilityTestRemediation"))->property("text").toString();
        QVERIFY2(remediation.contains(QStringLiteral("libp2p identity handshake")), qPrintable(remediation));
        QVERIFY2(!remediation.contains(QStringLiteral("internet is configured"), Qt::CaseInsensitive)
                         || remediation.contains(QStringLiteral("does not prove")),
                 qPrintable(remediation));

        QCOMPARE(first(card, QStringLiteral("testReachabilityButton"))->property("text").toString(),
                 QStringLiteral("Test again"));
        verifyNoWarnings(harness.warnings);
    }

    void verdictStateMatrix()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        struct Case {
            QString result;
            QString badge;
            QString copySnippet;
        };
        const QList<Case> cases {
            { QStringLiteral("closed"), QStringLiteral("Not reachable"), QStringLiteral("Enable UPnP or NAT-PMP") },
            { QStringLiteral("closed_identity"), QStringLiteral("Not reachable"), QStringLiteral("point at another device") },
            { QStringLiteral("closed_accept"), QStringLiteral("Not reachable"), QStringLiteral("Another service or device") },
            { QStringLiteral("cgnat"), QStringLiteral("CG-NAT"), QStringLiteral("No router setting can fix CG-NAT") },
            { QStringLiteral("timeout"), QStringLiteral("Timed out"), QStringLiteral("router firewall") },
            { QStringLiteral("no_peer"), QStringLiteral("No peer"), QStringLiteral("Connect to a group") },
            { QStringLiteral("cooldown"), QStringLiteral("Cooling down"), QStringLiteral("about 42 seconds") },
            { QStringLiteral("disabled_off"), QStringLiteral("Test disabled"), QStringLiteral("port_mapping") },
            { QStringLiteral("disabled_nat"), QStringLiteral("Test disabled"), QStringLiteral("--disable-nat") },
            { QStringLiteral("disabled_forced_private"), QStringLiteral("Test disabled"), QStringLiteral("forced private") },
            { QStringLiteral("no_mapping"), QStringLiteral("No mapping"), QStringLiteral("router rejected the mapping") },
            { QStringLiteral("unsupported_untraced"), QStringLiteral("Not testable"), QStringLiteral("cannot be traced") },
            { QStringLiteral("unsupported_private"), QStringLiteral("Not testable"), QStringLiteral("relay or same-LAN") },
            { QStringLiteral("unsupported_generic"), QStringLiteral("Not testable"), QStringLiteral("No supported transport") }
        };

        for (const Case& tc : cases) {
            const QVariantMap result = fixtureResult(tc.result);
            QVariantMap properties;
            properties.insert(QStringLiteral("testOutcome"), result);
            bool ok = false;
            QQuickItem* card = createCard(harness, host, properties, ok);
            QVERIFY2(ok && card != nullptr, qPrintable(tc.result));

            QQuickItem* badge = first(card, QStringLiteral("reachabilityTestStatusBadge"));
            QVERIFY2(badge != nullptr, qPrintable(tc.result));
            QVERIFY2(hasVisibleText(badge, tc.badge), qPrintable(tc.result + ": " + tc.badge));
            QVERIFY2(!hasVisibleText(badge, QStringLiteral("Reachable")),
                     qPrintable(tc.result + " must not render as reachable"));

            const QString remediation =
                    first(card, QStringLiteral("reachabilityTestRemediation"))->property("text").toString();
            QVERIFY2(remediation.contains(tc.copySnippet),
                     qPrintable(tc.result + " remediation: " + remediation));
            card->deleteLater();
        }
        verifyNoWarnings(harness.warnings);
    }

    void staleEvidenceIsMarked()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap properties;
        properties.insert(QStringLiteral("testResult"), fixtureResult(QStringLiteral("stale_open")));
        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QQuickItem* staleBadge = first(card, QStringLiteral("reachabilityTestStaleBadge"));
        QVERIFY(staleBadge != nullptr);
        QVERIFY(staleBadge->isVisible());
        QVERIFY(!staleBadge->property("stateName").toString().isEmpty());
        QVERIFY(!staleBadge->property("stateHint").toString().isEmpty());

        QQuickItem* staleNotice = first(card, QStringLiteral("reachabilityTestStaleNotice"));
        QVERIFY(staleNotice->isVisible());
        QVERIFY(staleNotice->property("text").toString().contains(QStringLiteral("not current reachability")));
        QVERIFY(hasVisibleText(card, QStringLiteral("(stale)")));
        QCOMPARE(findItems(card, QStringLiteral("reachabilityTargetRow")).size(), 1);
        verifyNoWarnings(harness.warnings);
    }

    void truncatedEvidenceIsNoted()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap properties;
        properties.insert(QStringLiteral("testResult"), fixtureResult(QStringLiteral("truncated_open")));
        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");
        QQuickItem* note = first(card, QStringLiteral("reachabilityTestTruncatedNote"));
        QVERIFY(note != nullptr);
        QVERIFY(note->isVisible());
        QVERIFY(note->property("text").toString().contains(QStringLiteral("first mapped endpoints")));
        verifyNoWarnings(harness.warnings);
    }

    void cooldownKeepsPreviousEvidence()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        QVariantMap properties;
        properties.insert(QStringLiteral("testResult"), fixtureResult(QStringLiteral("open")));
        properties.insert(QStringLiteral("testOutcome"), fixtureResult(QStringLiteral("cooldown")));
        bool ok = false;
        QQuickItem* card = createCard(harness, host, properties, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        QVERIFY(hasVisibleText(card, QStringLiteral("Cooling down")));
        QVERIFY(hasVisibleText(card, QStringLiteral("Last verified test")));
        QCOMPARE(findItems(card, QStringLiteral("reachabilityTargetRow")).size(), 1);
        const QString remediation =
                first(card, QStringLiteral("reachabilityTestRemediation"))->property("text").toString();
        QVERIFY2(remediation.contains(QStringLiteral("about 42 seconds")), qPrintable(remediation));
        verifyNoWarnings(harness.warnings);
    }

    void refreshDoesNotTriggerOrClobber()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* view = createItem(harness, host, QStringLiteral("DiagnosticsView"),
                                      QVariantMap {{ QStringLiteral("autoRefreshEnabled"), false }}, ok);
        QVERIFY2(ok && view != nullptr, "DiagnosticsView failed to instantiate");
        QTest::qWait(30);
        QVERIFY(QMetaObject::invokeMethod(view, "refresh"));
        QTest::qWait(30);
        replyLastDiagnostics(bridge, diagnosticsWithResult(QStringLiteral("open")));
        QTest::qWait(40);

        QQuickItem* card = first(view, QStringLiteral("portMappingCard"));
        QVERIFY(card != nullptr);
        QCOMPARE(findItems(card, QStringLiteral("reachabilityTargetRow")).size(), 1);

        // A refresh that carries no result must not clear the evidence, and the
        // refresh loop must never fire the side-effecting probe.
        QVERIFY(QMetaObject::invokeMethod(view, "refresh"));
        QTest::qWait(30);
        replyLastDiagnostics(bridge, fixtureDiagnostics());
        QTest::qWait(40);

        QCOMPARE(bridge.requestCount(QStringLiteral("diagnostics.runReachabilityTest")), 0);
        QCOMPARE(findItems(card, QStringLiteral("reachabilityTargetRow")).size(), 1);
        const QVariant result = view->property("reachabilityResult");
        QVERIFY(!result.value<QVariantMap>().isEmpty());
        verifyNoWarnings(harness.warnings);
    }

    void errorReplyShowsErrorState()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* view = createItem(harness, host, QStringLiteral("DiagnosticsView"),
                                      QVariantMap {{ QStringLiteral("autoRefreshEnabled"), false }}, ok);
        QVERIFY2(ok && view != nullptr, "DiagnosticsView failed to instantiate");
        QTest::qWait(30);
        QVERIFY(QMetaObject::invokeMethod(view, "refresh"));
        QTest::qWait(30);
        replyLastDiagnostics(bridge, fixtureDiagnostics());
        QTest::qWait(40);

        QQuickItem* card = first(view, QStringLiteral("portMappingCard"));
        QVERIFY(card != nullptr);
        QQuickItem* button = first(card, QStringLiteral("testReachabilityButton"));
        clickItem(button);
        const QString id = bridge.lastRequestIdFor(QStringLiteral("diagnostics.runReachabilityTest"));
        QVERIFY(!id.isEmpty());
        bridge.fail(id, QStringLiteral("diagnostics.runReachabilityTest"), QStringLiteral("daemon unavailable"));
        QTest::qWait(40);

        QVERIFY(hasVisibleText(card, QStringLiteral("Test failed")));
        QQuickItem* notice = first(card, QStringLiteral("reachabilityTestErrorNotice"));
        QVERIFY(notice->isVisible());
        QVERIFY(notice->property("text").toString().contains(QStringLiteral("daemon unavailable")));
        QCOMPARE(button->property("enabled").toBool(), true);
        QCOMPARE(view->property("reachabilityRunning").toBool(), false);
        verifyNoWarnings(harness.warnings);
    }

    void unsupportedErrorLatches()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* view = createItem(harness, host, QStringLiteral("DiagnosticsView"),
                                      QVariantMap {{ QStringLiteral("autoRefreshEnabled"), false }}, ok);
        QVERIFY2(ok && view != nullptr, "DiagnosticsView failed to instantiate");
        QTest::qWait(30);
        QVERIFY(QMetaObject::invokeMethod(view, "refresh"));
        QTest::qWait(30);
        replyLastDiagnostics(bridge, fixtureDiagnostics());
        QTest::qWait(40);

        QQuickItem* card = first(view, QStringLiteral("portMappingCard"));
        QVERIFY(card != nullptr);
        QQuickItem* button = first(card, QStringLiteral("testReachabilityButton"));
        clickItem(button);
        const QString id = bridge.lastRequestIdFor(QStringLiteral("diagnostics.runReachabilityTest"));
        QVERIFY(!id.isEmpty());
        bridge.failWithCode(id, QStringLiteral("diagnostics.runReachabilityTest"),
                            QStringLiteral("unimplemented"), QStringLiteral("unsupported"));
        QTest::qWait(40);

        QCOMPARE(view->property("reachabilityUnsupportedLatched").toBool(), true);
        QCOMPARE(button->property("enabled").toBool(), false);
        QTest::qWait(20);
        clickItem(button);
        QCOMPARE(bridge.requestCount(QStringLiteral("diagnostics.runReachabilityTest")), 1);
        verifyNoWarnings(harness.warnings);
    }

    void daemonDisconnectClearsEvidence()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* view = createItem(harness, host, QStringLiteral("DiagnosticsView"),
                                      QVariantMap {{ QStringLiteral("autoRefreshEnabled"), false }}, ok);
        QVERIFY2(ok && view != nullptr, "DiagnosticsView failed to instantiate");
        QTest::qWait(30);
        QVERIFY(QMetaObject::invokeMethod(view, "refresh"));
        QTest::qWait(30);
        replyLastDiagnostics(bridge, diagnosticsWithResult(QStringLiteral("open")));
        QTest::qWait(40);
        QVERIFY(!view->property("reachabilityResult").value<QVariantMap>().isEmpty());

        bridge.setDaemonConnected(false);
        QTest::qWait(30);
        QVERIFY(view->property("reachabilityResult").value<QVariantMap>().isEmpty());
        QVERIFY(view->property("reachabilityOutcome").value<QVariantMap>().isEmpty());
        QCOMPARE(view->property("reachabilityRunning").toBool(), false);
        verifyNoWarnings(harness.warnings);
    }

    void navigationPreservesResult()
    {
        StubCoreBridge bridge;
        bridge.setDaemonConnected(true);
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* view = createItem(harness, host, QStringLiteral("DiagnosticsView"),
                                      QVariantMap {{ QStringLiteral("autoRefreshEnabled"), false }}, ok);
        QVERIFY2(ok && view != nullptr, "DiagnosticsView failed to instantiate");
        QTest::qWait(30);
        QVERIFY(QMetaObject::invokeMethod(view, "refresh"));
        QTest::qWait(30);
        replyLastDiagnostics(bridge, diagnosticsWithResult(QStringLiteral("open")));
        QTest::qWait(40);

        view->setProperty("visible", false);
        QTest::qWait(20);
        view->setProperty("visible", true);
        QTest::qWait(30);
        replyLastDiagnostics(bridge, fixtureDiagnostics());
        QTest::qWait(30);

        const QVariant result = view->property("reachabilityResult");
        QVERIFY(!result.value<QVariantMap>().isEmpty());
        QCOMPARE(result.value<QVariantMap>().value(QStringLiteral("verdict")).toString(),
                 QStringLiteral("open"));
        verifyNoWarnings(harness.warnings);
    }

    void hintCoverage()
    {
        StubCoreBridge bridge;
        Harness harness;
        harness.expose(&bridge);
        Host host;
        QVERIFY(host.ready());

        bool ok = false;
        QQuickItem* card = createCard(harness, host,
                                      QVariantMap {{ QStringLiteral("testResult"),
                                                     fixtureResult(QStringLiteral("open")) }}, ok);
        QVERIFY2(ok && card != nullptr, "PortMappingCard failed to instantiate");

        const QStringList names {
            QStringLiteral("testReachabilityButton"),
            QStringLiteral("reachabilityTestStatusBadge"),
            QStringLiteral("reachabilityTestStaleBadge")
        };
        for (const QString& name : names) {
            const QVariant entry = harness.call(QStringLiteral("HintRegistry"), QStringLiteral("entry"), name);
            const QVariantMap meta = entry.toMap();
            QVERIFY2(!meta.isEmpty(), qPrintable(QStringLiteral("missing hint entry %1").arg(name)));
            QCOMPARE(meta.value(QStringLiteral("screen")).toString(), QStringLiteral("diagnostics"));
            QVERIFY2(!meta.value(QStringLiteral("accessible")).toString().isEmpty(), qPrintable(name));
        }

        QQuickItem* button = first(card, QStringLiteral("testReachabilityButton"));
        QVERIFY(button->findChild<QQuickItem*>(QStringLiteral("hoverToolTip")) != nullptr);
        QVERIFY(!accessibleName(button).trimmed().isEmpty());

        for (const QString& name : { QStringLiteral("reachabilityTestStatusBadge"),
                                     QStringLiteral("reachabilityTestStaleBadge") }) {
            QQuickItem* badge = first(card, name);
            QVERIFY2(badge != nullptr, qPrintable(name));
            QVERIFY2(!badge->property("stateName").toString().isEmpty(), qPrintable(name));
            QVERIFY2(!badge->property("stateHint").toString().isEmpty(), qPrintable(name));
        }
        verifyNoWarnings(harness.warnings);
    }
};

QTEST_MAIN(TestM25_1Ui)
#include "test_m25_1_ui.moc"
