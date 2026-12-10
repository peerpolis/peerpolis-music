// UI Milestone 62.1: the Active filter must consume the Go `transfer_class`
// instead of re-deriving activity from raw state, so offline/playing content is
// never active while genuinely moving transfers and seeding still are.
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
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findByName(child, name)) return hit;
    }
    return nullptr;
}

class Host {
public:
    Host()
    {
        window.resize(960, 720);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QVariantMap payloadWithCounts(int active, int seeding)
{
    QVariantMap counts;
    counts.insert(QStringLiteral("active_tab"), active);
    counts.insert(QStringLiteral("completed_tab"), 1);
    counts.insert(QStringLiteral("failed_tab"), 0);
    QVariantMap data;
    data.insert(QStringLiteral("rows"), QVariantList{});
    data.insert(QStringLiteral("counts"), counts);
    data.insert(QStringLiteral("seeding"), seeding);
    data.insert(QStringLiteral("storage"), QVariantMap{
        {QStringLiteral("offline_dir"), QStringLiteral("/tmp/offline")},
        {QStringLiteral("used_bytes"), 100},
        {QStringLiteral("free_bytes"), 1000},
    });
    data.insert(QStringLiteral("bandwidth"), QVariantMap{
        {QStringLiteral("download_bps"), 0},
        {QStringLiteral("upload_bps"), 0},
    });
    return data;
}

} // namespace

class TestM62Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void classifierExcludesAvailableAndCompleted();
    void classifierKeepsMovingAndSeedingActive();
    void viewFallsBackToStateWithoutClassifier();
    void activeCountComesFromPayloadAndSeedingIsSeparate();
};

void TestM62Ui::classifierExcludesAvailableAndCompleted()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    const QVariantMap available{
        {QStringLiteral("state"), QStringLiteral("active")},
        {QStringLiteral("transfer_class"), QStringLiteral("available")},
        {QStringLiteral("completed_tracks"), 12},
        {QStringLiteral("total_tracks"), 12},
    };
    QVariant active;
    QVERIFY(QMetaObject::invokeMethod(view.get(), "isRowActive", Q_RETURN_ARG(QVariant, active),
                                      Q_ARG(QVariant, available)));
    QVERIFY2(!active.toBool(), "available/offline rows must never be active");

    QVariantMap completed = available;
    completed.insert(QStringLiteral("transfer_class"), QStringLiteral("completed"));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "isRowActive", Q_RETURN_ARG(QVariant, active),
                                      Q_ARG(QVariant, completed)));
    QVERIFY(!active.toBool());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM62Ui::classifierKeepsMovingAndSeedingActive()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    for (const QString& cls : {QStringLiteral("active"), QStringLiteral("queued"),
                               QStringLiteral("paused"), QStringLiteral("seeding")}) {
        QVariantMap row{{QStringLiteral("state"), QStringLiteral("active")},
                        {QStringLiteral("transfer_class"), cls}};
        QVariant active;
        QVERIFY(QMetaObject::invokeMethod(view.get(), "isRowActive", Q_RETURN_ARG(QVariant, active),
                                          Q_ARG(QVariant, row)));
        QVERIFY2(active.toBool(), qPrintable(QStringLiteral("class %1 must stay active").arg(cls)));
    }
    m16::verifyNoWarnings(harness.warnings);
}

void TestM62Ui::viewFallsBackToStateWithoutClassifier()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    const QVariantMap legacyActive{{QStringLiteral("state"), QStringLiteral("active")}};
    QVariant active;
    QVERIFY(QMetaObject::invokeMethod(view.get(), "isRowActive", Q_RETURN_ARG(QVariant, active),
                                      Q_ARG(QVariant, legacyActive)));
    QVERIFY(active.toBool());
    const QVariantMap legacyDone{{QStringLiteral("state"), QStringLiteral("completed")}};
    QVERIFY(QMetaObject::invokeMethod(view.get(), "isRowActive", Q_RETURN_ARG(QVariant, active),
                                      Q_ARG(QVariant, legacyDone)));
    QVERIFY(!active.toBool());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM62Ui::activeCountComesFromPayloadAndSeedingIsSeparate()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("TransfersView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(960, 720));
    QVERIFY(host.ready());
    QTest::qWait(30);

    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.list")),
                 QStringLiteral("transfers.list"), payloadWithCounts(1, 2));
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("transfers.stats")),
                 QStringLiteral("transfers.stats"), payloadWithCounts(1, 2));
    QTest::qWait(40);

    QVariant activeCount;
    QVERIFY(QMetaObject::invokeMethod(view.get(), "countFor", Q_RETURN_ARG(QVariant, activeCount),
                                      Q_ARG(QVariant, QStringLiteral("active"))));
    QCOMPARE(activeCount.toInt(), 1);
    QVERIFY(findByName(view.get(), QStringLiteral("transfersTitle")) != nullptr);
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM62Ui)
#include "test_m62_ui.moc"
