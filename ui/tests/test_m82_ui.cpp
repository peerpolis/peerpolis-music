// UI Milestone 82 offscreen tests: genre/decade are edited inline on the shelf
// header, persisted through settings, restored on load and refresh immediately.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQuickItem>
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
QQuickItem* findByName(QObject* root, const QString& name)
{
    if (!root) return nullptr;
    for (QQuickItem* item : root->findChildren<QQuickItem*>())
        if (item->objectName() == name) return item;
    return nullptr;
}
QVariantMap shelfFeed(const QString& genre, int decade)
{
    return QVariantMap{
        {QStringLiteral("config"), QVariantMap{
            {QStringLiteral("selected_genre"), genre},
            {QStringLiteral("selected_decade"), decade},
            {QStringLiteral("popular_by_genre_enabled"), true},
            {QStringLiteral("popular_by_decade_enabled"), true}}},
        {QStringLiteral("shelves"), QVariantList{
            QVariantMap{{QStringLiteral("title"), QStringLiteral("Popular in ") + genre},
                        {QStringLiteral("subtitle"), QString()},
                        {QStringLiteral("items"), QVariantList{}}},
            QVariantMap{{QStringLiteral("title"), QStringLiteral("Popular in the %1s").arg(decade)},
                        {QStringLiteral("subtitle"), QString()},
                        {QStringLiteral("items"), QVariantList{}}},
        }},
    };
}
} // namespace

class TestM82Ui : public QObject {
    Q_OBJECT
private slots:
    void discoverInlineSelection();
    void discoverSelectionPersists();
};

void TestM82Ui::discoverInlineSelection()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());
    auto component = harness.comp(QStringLiteral("HomeView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(1100, 760));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
    const QString homeReq = bridge.lastRequestIdFor(QStringLiteral("catalog.home"));
    QVERIFY(!homeReq.isEmpty());
    bridge.reply(homeReq, QStringLiteral("catalog.home"), shelfFeed(QStringLiteral("electronic"), 2000));
    QTest::qWait(40);

    QCOMPARE(view->property("selectedGenre").toString(), QStringLiteral("electronic"));
    QCOMPARE(view->property("selectedDecade").toInt(), 2000);
    QObject* shelves = view->findChild<QObject*>(QStringLiteral("homeShelvesRepeater"));
    QVERIFY(shelves != nullptr);
    QTRY_COMPARE(shelves->property("count").toInt(), 2);
    QQuickItem* genreShelf = nullptr;
    QQuickItem* decadeShelf = nullptr;
    QMetaObject::invokeMethod(shelves, "itemAt", Q_RETURN_ARG(QQuickItem*, genreShelf), Q_ARG(int, 0));
    QMetaObject::invokeMethod(shelves, "itemAt", Q_RETURN_ARG(QQuickItem*, decadeShelf), Q_ARG(int, 1));
    QVERIFY(genreShelf != nullptr);
    QVERIFY(decadeShelf != nullptr);
    QQuickItem* genreCombo = findByName(genreShelf, QStringLiteral("homeShelfGenreCombo"));
    QVERIFY(genreCombo != nullptr);
    QVERIFY(genreCombo->isVisible());
    QQuickItem* decadeCombo = findByName(decadeShelf, QStringLiteral("homeShelfDecadeCombo"));
    QVERIFY(decadeCombo != nullptr);
    QVERIFY(decadeCombo->isVisible());

    view->setProperty("selectedGenre", QStringLiteral("jazz"));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "saveHomeDiscoverPreferences"));
    const StubCoreBridge::Call* save = bridge.lastCallFor(QStringLiteral("settings.update"));
    QVERIFY(save != nullptr);
    QCOMPARE(save->params.value(QStringLiteral("home_discover")).toMap().value(QStringLiteral("selected_genre")).toString(),
             QStringLiteral("jazz"));
    const QString saveReq = bridge.lastRequestIdFor(QStringLiteral("settings.update"));
    bridge.reply(saveReq, QStringLiteral("settings.update"), QVariantMap{
        {QStringLiteral("home_discover"), QVariantMap{
            {QStringLiteral("selected_genre"), QStringLiteral("jazz")},
            {QStringLiteral("selected_decade"), 2000}}}});
    QTest::qWait(40);
    const StubCoreBridge::Call* refreshCall = bridge.lastCallFor(QStringLiteral("catalog.home"));
    QVERIFY(refreshCall != nullptr);
    QCOMPARE(refreshCall->params.value(QStringLiteral("genre")).toString(), QStringLiteral("jazz"));
}

void TestM82Ui::discoverSelectionPersists()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());
    auto component = harness.comp(QStringLiteral("HomeView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(host.window.contentItem());
    view->setSize(QSizeF(1100, 760));
    QVERIFY(QMetaObject::invokeMethod(view.get(), "refresh"));
    const QString homeReq = bridge.lastRequestIdFor(QStringLiteral("catalog.home"));
    bridge.reply(homeReq, QStringLiteral("catalog.home"), shelfFeed(QStringLiteral("jazz"), 1980));
    QTest::qWait(40);
    QCOMPARE(view->property("selectedGenre").toString(), QStringLiteral("jazz"));
    QCOMPARE(view->property("selectedDecade").toInt(), 1980);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "resetDiscoverGenre"));
    QTRY_VERIFY(bridge.lastCallFor(QStringLiteral("settings.update")) != nullptr);
    const StubCoreBridge::Call* save = bridge.lastCallFor(QStringLiteral("settings.update"));
    QCOMPARE(save->params.value(QStringLiteral("home_discover")).toMap().value(QStringLiteral("selected_genre")).toString(),
             QStringLiteral("rock"));
}
QTEST_MAIN(TestM82Ui)
#include "test_m82_ui.moc"
