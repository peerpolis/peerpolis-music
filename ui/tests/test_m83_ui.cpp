// UI Milestone 83 offscreen tests: remove from Recently Played hides the album,
// refreshes the shelf and offers an Undo that restores it.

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
QVariantList recentAlbums()
{
    return {
        QVariantMap{{QStringLiteral("album_key"), QStringLiteral("album:1")},
                    {QStringLiteral("title"), QStringLiteral("First Album")},
                    {QStringLiteral("artist_name"), QStringLiteral("Artist")},
                    {QStringLiteral("played_at_unix"), 1800000000}},
        QVariantMap{{QStringLiteral("album_key"), QStringLiteral("album:2")},
                    {QStringLiteral("title"), QStringLiteral("Second Album")},
                    {QStringLiteral("artist_name"), QStringLiteral("Artist")},
                    {QStringLiteral("played_at_unix"), 1799999000}},
    };
}
} // namespace

class TestM83Ui : public QObject {
    Q_OBJECT
private slots:
    void recentlyPlayedRemovalAndUndo();
};

void TestM83Ui::recentlyPlayedRemovalAndUndo()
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
    const QString historyReq = bridge.lastRequestIdFor(QStringLiteral("library.history.recentAlbums"));
    QVERIFY(!historyReq.isEmpty());
    bridge.reply(historyReq, QStringLiteral("library.history.recentAlbums"), QVariantMap{
        {QStringLiteral("albums"), recentAlbums()}});
    QTest::qWait(40);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "removeRecentAlbum",
        Q_ARG(QVariant, QVariant(QStringLiteral("album:1"))),
        Q_ARG(QVariant, QVariant(QStringLiteral("First Album")))));
    const StubCoreBridge::Call* remove = bridge.lastCallFor(QStringLiteral("library.recentlyPlayed.remove"));
    QVERIFY(remove != nullptr);
    QCOMPARE(remove->params.value(QStringLiteral("album_key")).toString(), QStringLiteral("album:1"));
    const QString removeReq = bridge.lastRequestIdFor(QStringLiteral("library.recentlyPlayed.remove"));
    bridge.reply(removeReq, QStringLiteral("library.recentlyPlayed.remove"), QVariantMap{
        {QStringLiteral("album_key"), QStringLiteral("album:1")},
        {QStringLiteral("hidden"), true}});
    QTest::qWait(40);

    QVERIFY(view->property("recentUndoAlbum").toMap().value(QStringLiteral("album_key")).toString() == QStringLiteral("album:1"));
    QQuickItem* banner = findByName(view.get(), QStringLiteral("recentlyPlayedUndoBanner"));
    QVERIFY(banner != nullptr);
    QVERIFY(banner->isVisible());
    const QString refreshReq = bridge.lastRequestIdFor(QStringLiteral("library.history.recentAlbums"));
    QVERIFY(!refreshReq.isEmpty());
    bridge.reply(refreshReq, QStringLiteral("library.history.recentAlbums"), QVariantMap{
        {QStringLiteral("albums"), QVariantList{recentAlbums().at(1)}}});
    QTest::qWait(40);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "undoRemoveRecentAlbum"));
    const StubCoreBridge::Call* restore = bridge.lastCallFor(QStringLiteral("library.recentlyPlayed.restore"));
    QVERIFY(restore != nullptr);
    QCOMPARE(restore->params.value(QStringLiteral("album_key")).toString(), QStringLiteral("album:1"));
    const QString restoreReq = bridge.lastRequestIdFor(QStringLiteral("library.recentlyPlayed.restore"));
    bridge.reply(restoreReq, QStringLiteral("library.recentlyPlayed.restore"), QVariantMap{
        {QStringLiteral("album_key"), QStringLiteral("album:1")},
        {QStringLiteral("hidden"), false}});
    QTest::qWait(40);
    QVERIFY(view->property("recentUndoAlbum").toMap().isEmpty());
    QVERIFY(!banner->isVisible());
}

QTEST_MAIN(TestM83Ui)
#include "test_m83_ui.moc"
