// UI Milestone 74 offscreen tests: a failed "Cache on Debrid" becomes an
// actionable, redacted error that routes to diagnostics with its context.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickWindow>
#include <QSignalSpy>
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
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return component;
    }

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host()
    {
        window.resize(1180, 760);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QQuickItem* createItem(Harness& harness, Host& host, const QString& typeName)
{
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(1180, 760));
    }
    return item;
}

QQuickItem* findByName(QObject* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    const auto items = root->findChildren<QQuickItem*>();
    for (QQuickItem* item : items) {
        if (item->objectName() == name) return item;
    }
    return nullptr;
}

} // namespace

class TestM74Ui : public QObject {
    Q_OBJECT

private slots:
    void errorDetailsAreRedacted();
    void debridErrorNavigatesToDiagnostics();
    void diagnosticsShowsAndClearsContext();
};

void TestM74Ui::errorDetailsAreRedacted()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createItem(harness, host, QStringLiteral("TransfersView"));
    QVERIFY(view != nullptr);
    QVERIFY(QMetaObject::invokeMethod(view, "showTransferFailure",
        Q_ARG(QVariant, QVariant(QStringLiteral("failed https://api.example/x?apikey=SECRET Bearer TOKEN123"))),
        Q_ARG(QVariant, QVariant(QVariantMap{
            {QStringLiteral("source"), QStringLiteral("debrid_cache")},
            {QStringLiteral("provider"), QStringLiteral("realdebrid")},
            {QStringLiteral("transfer_id"), QStringLiteral("hash-1")}}))));

    const QString error = view->property("errorText").toString();
    QVERIFY(!error.contains(QStringLiteral("https://")));
    QVERIFY(!error.contains(QStringLiteral("SECRET")));
    QVERIFY(!error.contains(QStringLiteral("TOKEN123")));
    QVERIFY(error.contains(QStringLiteral("[redacted-url]")));
    QCOMPARE(view->property("errorHasContext").toBool(), true);
}

void TestM74Ui::debridErrorNavigatesToDiagnostics()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createItem(harness, host, QStringLiteral("TransfersView"));
    QVERIFY(view != nullptr);
    QVERIFY(QMetaObject::invokeMethod(view, "showTransferFailure",
        Q_ARG(QVariant, QVariant(QStringLiteral("Could not cache on Debrid."))),
        Q_ARG(QVariant, QVariant(QVariantMap{
            {QStringLiteral("source"), QStringLiteral("debrid_cache")},
            {QStringLiteral("provider"), QStringLiteral("realdebrid")},
            {QStringLiteral("transfer_id"), QStringLiteral("hash-1")}}))));

    QSignalSpy requested(view, SIGNAL(openDiagnosticsRequested(QVariant)));
    QQuickItem* button = findByName(view, QStringLiteral("downloadsErrorDiagnosticsButton"));
    QVERIFY(button != nullptr);
    QTRY_VERIFY(button->isVisible());
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier,
                      button->mapToScene(QPointF(button->width() / 2, button->height() / 2)).toPoint());
    QTRY_COMPARE(requested.count(), 1);
    const QVariantMap context = requested.first().first().toMap();
    QCOMPARE(context.value(QStringLiteral("source")).toString(), QStringLiteral("debrid_cache"));
    QCOMPARE(context.value(QStringLiteral("provider")).toString(), QStringLiteral("realdebrid"));
    QCOMPARE(context.value(QStringLiteral("transfer_id")).toString(), QStringLiteral("hash-1"));
}

void TestM74Ui::diagnosticsShowsAndClearsContext()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createItem(harness, host, QStringLiteral("DiagnosticsView"));
    QVERIFY(view != nullptr);
    QVERIFY(QMetaObject::invokeMethod(view, "showContext",
        Q_ARG(QVariant, QVariant(QVariantMap{
            {QStringLiteral("source"), QStringLiteral("debrid_cache")},
            {QStringLiteral("provider"), QStringLiteral("realdebrid")},
            {QStringLiteral("transfer_id"), QStringLiteral("hash-1")},
            {QStringLiteral("message"), QStringLiteral("cache rejected")}}))));
    QCOMPARE(view->property("hasDebugContext").toBool(), true);
    QCOMPARE(view->property("activeSectionTab").toString(), QStringLiteral("debrid"));
    QQuickItem* detail = findByName(view, QStringLiteral("diagnosticsContextDetail"));
    QVERIFY(detail != nullptr);
    QVERIFY(detail->property("text").toString().contains(QStringLiteral("realdebrid")));
    QVERIFY(detail->property("text").toString().contains(QStringLiteral("hash-1")));

    QVERIFY(QMetaObject::invokeMethod(view, "clearContext"));
    QCOMPARE(view->property("hasDebugContext").toBool(), false);
}

QTEST_MAIN(TestM74Ui)
#include "test_m74_ui.moc"
