// UI Milestone 49 offscreen tests: Home "Recently Played" album-level shelf,
// openAlbum / openAlbumSearchRequested navigation, and context menu wiring.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QImage>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QtTest/QtTest>

#include <memory>

namespace {

void collectItemsByName(QQuickItem* root, const QString& name, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) {
        collectItemsByName(child, name, out);
    }
}

QList<QQuickItem*> findItemsByName(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collectItemsByName(root, name, out);
    return out;
}

QString createTestCover(const QTemporaryDir& dir, const QString& fileName, const QColor& color) {
    QImage img(4, 4, QImage::Format_RGBA8888);
    img.fill(color);
    const QString path = dir.filePath(fileName);
    img.save(path, "PNG");
    return path;
}

QVariantMap makeRecentAlbum(const QString& albumKey,
                            const QString& albumMbid,
                            const QString& title,
                            const QString& artistName,
                            const QString& artistMbid,
                            const QString& releaseDate,
                            const QString& releaseType,
                            const QString& coverPath,
                            const QString& accentHex) {
    QVariantMap m;
    m.insert(QStringLiteral("album_key"), albumKey);
    m.insert(QStringLiteral("album_mbid"), albumMbid);
    m.insert(QStringLiteral("title"), title);
    m.insert(QStringLiteral("artist_name"), artistName);
    m.insert(QStringLiteral("artist_mbid"), artistMbid);
    m.insert(QStringLiteral("release_date"), releaseDate);
    m.insert(QStringLiteral("release_type"), releaseType);
    m.insert(QStringLiteral("cover_path"), coverPath);
    m.insert(QStringLiteral("accent_hex"), accentHex);
    return m;
}

} // namespace

class TestM49Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    void recentAlbumsQueriedOnLoadAndHistoryUpdated();
    void recentAlbumsRendersDistinctCardsWithBadgesAndSubtitles();
    void clickingAlbumCardWithMbidEmitsOpenAlbumWithHint();
    void clickingAlbumCardWithoutMbidEmitsOpenAlbumSearch();
    void contextMenuTriggersPlayShufflePinAndCopy();
};

void TestM49Ui::recentAlbumsQueriedOnLoadAndHistoryUpdated() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1280, 800);
    window.show();
    QVERIFY(QTest::qWaitForWindowExposed(&window));

    auto component = harness.comp(QStringLiteral("HomeView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setSize(QSizeF(window.width(), window.height()));
    QTest::qWait(30);

    QCOMPARE(bridge.requestCount(QStringLiteral("library.history.list")), 0);
    QCOMPARE(bridge.requestCount(QStringLiteral("library.history.recentAlbums")), 1);
    const StubCoreBridge::Call* initialCall = bridge.lastCallFor(QStringLiteral("library.history.recentAlbums"));
    QVERIFY(initialCall != nullptr);
    QCOMPARE(initialCall->params.value(QStringLiteral("limit")).toInt(), 12);

    // Non-history section updates must not re-query recentAlbums.
    bridge.emitCoreEvent(QStringLiteral("library.updated"), QStringLiteral("{\"section\":\"liked\"}"));
    QTest::qWait(20);
    QCOMPARE(bridge.requestCount(QStringLiteral("library.history.recentAlbums")), 1);

    // History section updates must re-query recentAlbums.
    bridge.emitCoreEvent(QStringLiteral("library.updated"), QStringLiteral("{\"section\":\"history\"}"));
    QTest::qWait(20);
    QCOMPARE(bridge.requestCount(QStringLiteral("library.history.recentAlbums")), 2);

    // Empty / section-less library.updated events also refresh recentAlbums.
    bridge.emitCoreEvent(QStringLiteral("library.updated"), QStringLiteral("{}"));
    QTest::qWait(20);
    QCOMPARE(bridge.requestCount(QStringLiteral("library.history.recentAlbums")), 3);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM49Ui::recentAlbumsRendersDistinctCardsWithBadgesAndSubtitles() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1280, 800);
    window.show();
    QVERIFY(QTest::qWaitForWindowExposed(&window));

    auto component = harness.comp(QStringLiteral("HomeView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setSize(QSizeF(window.width(), window.height()));
    QTest::qWait(30);

    const QString reqId = bridge.lastRequestIdFor(QStringLiteral("library.history.recentAlbums"));
    QVERIFY(!reqId.isEmpty());

    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    const QString cover1 = createTestCover(tempDir, QStringLiteral("cover1.png"), QColor(0x12, 0x34, 0x56));
    const QString cover2 = createTestCover(tempDir, QStringLiteral("cover2.png"), QColor(0x65, 0x43, 0x21));

    QVariantList albums;
    albums.append(makeRecentAlbum(
        QStringLiteral("album:daft punk|discovery"),
        QStringLiteral("alb-1"),
        QStringLiteral("Discovery"),
        QStringLiteral("Daft Punk"),
        QStringLiteral("art-1"),
        QStringLiteral("2001-03-12"),
        QStringLiteral("Album"),
        cover1,
        QStringLiteral("#123456")));
    albums.append(makeRecentAlbum(
        QStringLiteral("album:boards of canada|in a beautiful place"),
        QStringLiteral("alb-2"),
        QStringLiteral("In a Beautiful Place"),
        QStringLiteral("Boards of Canada"),
        QStringLiteral("art-2"),
        QStringLiteral("2000-11-27"),
        QStringLiteral("EP"),
        cover2,
        QStringLiteral("#654321")));

    bridge.reply(reqId, QStringLiteral("library.history.recentAlbums"), QVariantMap{
        {QStringLiteral("albums"), albums},
    });
    QTest::qWait(40);

    QCOMPARE(findItemsByName(view.get(), QStringLiteral("homeRecentTrackCard")).size(), 0);
    const QList<QQuickItem*> cards = findItemsByName(view.get(), QStringLiteral("homeRecentAlbumCard"));
    QCOMPARE(cards.size(), 2);

    QCOMPARE(cards.at(0)->property("title").toString(), QStringLiteral("Discovery"));
    QCOMPARE(cards.at(0)->property("subtitle").toString(), QStringLiteral("Daft Punk \u2022 2001"));
    QCOMPARE(cards.at(0)->property("badgeText").toString(), QString());

    QCOMPARE(cards.at(1)->property("title").toString(), QStringLiteral("In a Beautiful Place"));
    QCOMPARE(cards.at(1)->property("subtitle").toString(), QStringLiteral("Boards of Canada \u2022 2000"));
    QCOMPARE(cards.at(1)->property("badgeText").toString(), QStringLiteral("EP"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM49Ui::clickingAlbumCardWithMbidEmitsOpenAlbumWithHint() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1280, 800);
    window.show();
    QVERIFY(QTest::qWaitForWindowExposed(&window));

    auto component = harness.comp(QStringLiteral("HomeView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setSize(QSizeF(window.width(), window.height()));
    QTest::qWait(30);

    QSignalSpy openAlbumSpy(view.get(), SIGNAL(openAlbum(QString, QVariant)));
    QSignalSpy openSearchSpy(view.get(), SIGNAL(openAlbumSearchRequested(QString)));
    QVERIFY(openAlbumSpy.isValid());
    QVERIFY(openSearchSpy.isValid());

    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    const QString cover1 = createTestCover(tempDir, QStringLiteral("cover1.png"), QColor(0x12, 0x34, 0x56));

    const QString reqId = bridge.lastRequestIdFor(QStringLiteral("library.history.recentAlbums"));
    QVERIFY(!reqId.isEmpty());
    QVariantList albums;
    albums.append(makeRecentAlbum(
        QStringLiteral("album:daft punk|discovery"),
        QStringLiteral("alb-1"),
        QStringLiteral("Discovery"),
        QStringLiteral("Daft Punk"),
        QStringLiteral("art-1"),
        QStringLiteral("2001-03-12"),
        QStringLiteral("Album"),
        cover1,
        QStringLiteral("#123456")));
    bridge.reply(reqId, QStringLiteral("library.history.recentAlbums"), QVariantMap{
        {QStringLiteral("albums"), albums},
    });
    QTest::qWait(40);

    const QList<QQuickItem*> cards = findItemsByName(view.get(), QStringLiteral("homeRecentAlbumCard"));
    QCOMPARE(cards.size(), 1);
    QQuickItem* card = cards.first();
    const QPointF center = card->mapToScene(QPointF(card->width() / 2.0, card->height() / 2.0));
    QVERIFY(center.y() > 0 && center.y() < window.height());
    QTest::mouseClick(&window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(20);

    QCOMPARE(openSearchSpy.count(), 0);
    QCOMPARE(openAlbumSpy.count(), 1);
    QCOMPARE(openAlbumSpy.first().at(0).toString(), QStringLiteral("alb-1"));
    const QVariantMap hint = openAlbumSpy.first().at(1).toMap();
    QCOMPARE(hint.value(QStringLiteral("title")).toString(), QStringLiteral("Discovery"));
    QCOMPARE(hint.value(QStringLiteral("artist_name")).toString(), QStringLiteral("Daft Punk"));
    QCOMPARE(hint.value(QStringLiteral("artist_mbid")).toString(), QStringLiteral("art-1"));
    QCOMPARE(hint.value(QStringLiteral("cover_thumb_path")).toString(), cover1);
    QCOMPARE(hint.value(QStringLiteral("accent_hex")).toString(), QStringLiteral("#123456"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM49Ui::clickingAlbumCardWithoutMbidEmitsOpenAlbumSearch() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1280, 800);
    window.show();
    QVERIFY(QTest::qWaitForWindowExposed(&window));

    auto component = harness.comp(QStringLiteral("HomeView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setSize(QSizeF(window.width(), window.height()));
    QTest::qWait(30);

    QSignalSpy openAlbumSpy(view.get(), SIGNAL(openAlbum(QString, QVariant)));
    QSignalSpy openSearchSpy(view.get(), SIGNAL(openAlbumSearchRequested(QString)));
    QVERIFY(openAlbumSpy.isValid());
    QVERIFY(openSearchSpy.isValid());

    const QString reqId = bridge.lastRequestIdFor(QStringLiteral("library.history.recentAlbums"));
    QVERIFY(!reqId.isEmpty());
    QVariantList albums;
    albums.append(makeRecentAlbum(
        QStringLiteral("album:unknown artist|bootleg tape"),
        QString(),
        QStringLiteral("Bootleg Tape"),
        QStringLiteral("Unknown Artist"),
        QString(),
        QString(),
        QString(),
        QString(),
        QStringLiteral("#1DB954")));
    bridge.reply(reqId, QStringLiteral("library.history.recentAlbums"), QVariantMap{
        {QStringLiteral("albums"), albums},
    });
    QTest::qWait(40);

    const QList<QQuickItem*> cards = findItemsByName(view.get(), QStringLiteral("homeRecentAlbumCard"));
    QCOMPARE(cards.size(), 1);
    QQuickItem* card = cards.first();
    const QPointF center = card->mapToScene(QPointF(card->width() / 2.0, card->height() / 2.0));
    QTest::mouseClick(&window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(20);

    QCOMPARE(openAlbumSpy.count(), 0);
    QCOMPARE(openSearchSpy.count(), 1);
    QCOMPARE(openSearchSpy.first().at(0).toString(), QStringLiteral("Unknown Artist Bootleg Tape"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM49Ui::contextMenuTriggersPlayShufflePinAndCopy() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1280, 800);
    window.show();
    QVERIFY(QTest::qWaitForWindowExposed(&window));

    auto component = harness.comp(QStringLiteral("HomeView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setSize(QSizeF(window.width(), window.height()));
    QTest::qWait(30);

    QTemporaryDir tempDir;
    QVERIFY(tempDir.isValid());
    const QString cover1 = createTestCover(tempDir, QStringLiteral("cover1.png"), QColor(0x12, 0x34, 0x56));

    const QString reqId = bridge.lastRequestIdFor(QStringLiteral("library.history.recentAlbums"));
    QVERIFY(!reqId.isEmpty());
    QVariantList albums;
    albums.append(makeRecentAlbum(
        QStringLiteral("album:daft punk|discovery"),
        QStringLiteral("alb-1"),
        QStringLiteral("Discovery"),
        QStringLiteral("Daft Punk"),
        QStringLiteral("art-1"),
        QStringLiteral("2001-03-12"),
        QStringLiteral("Album"),
        cover1,
        QStringLiteral("#123456")));
    bridge.reply(reqId, QStringLiteral("library.history.recentAlbums"), QVariantMap{
        {QStringLiteral("albums"), albums},
    });
    QTest::qWait(40);

    const QList<QQuickItem*> cards = findItemsByName(view.get(), QStringLiteral("homeRecentAlbumCard"));
    QCOMPARE(cards.size(), 1);
    QQuickItem* card = cards.first();

    const QPointF center = card->mapToScene(QPointF(card->width() / 2.0, card->height() / 2.0));
    QTest::mouseClick(&window, Qt::RightButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(30);

    QObject* menu = view->findChild<QObject*>(QStringLiteral("contextMenuHomeRecent"));
    QVERIFY(menu != nullptr);
    QCOMPARE(menu->property("opened").toBool(), true);
    const QVariantList recentActions = menu->property("actions").toList();
    QCOMPARE(recentActions.size(), 10); // UI M83 appended a Remove action after a separator
    QCOMPARE(recentActions.last().toMap().value(QStringLiteral("id")).toString(),
             QStringLiteral("card_album_recent_remove"));

    QSignalSpy playSpy(view.get(), SIGNAL(playAlbumRequested(QString, bool)));
    QSignalSpy pinSpy(view.get(), SIGNAL(pinOfflineRequested(QString, QString, QVariant)));
    QSignalSpy openAlbumSpy(view.get(), SIGNAL(openAlbum(QString, QVariant)));
    QVERIFY(playSpy.isValid());
    QVERIFY(pinSpy.isValid());
    QVERIFY(openAlbumSpy.isValid());

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("card_album_play"))));
    QCOMPARE(playSpy.count(), 1);
    QCOMPARE(playSpy.at(0).at(0).toString(), QStringLiteral("alb-1"));
    QCOMPARE(playSpy.at(0).at(1).toBool(), false);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("card_album_shuffle"))));
    QCOMPARE(playSpy.count(), 2);
    QCOMPARE(playSpy.at(1).at(0).toString(), QStringLiteral("alb-1"));
    QCOMPARE(playSpy.at(1).at(1).toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("card_album_offline"))));
    QCOMPARE(pinSpy.count(), 1);
    QCOMPARE(pinSpy.at(0).at(0).toString(), QStringLiteral("album"));
    QCOMPARE(pinSpy.at(0).at(1).toString(), QStringLiteral("alb-1"));
    QCOMPARE(pinSpy.at(0).at(2).toList().size(), 0);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("card_album_sources"))));
    QCOMPARE(openAlbumSpy.count(), 1);
    QCOMPARE(openAlbumSpy.at(0).at(0).toString(), QStringLiteral("alb-1"));
    QCOMPARE(openAlbumSpy.at(0).at(1).toMap().value(QStringLiteral("open_sources")).toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("card_album_go"))));
    QCOMPARE(openAlbumSpy.count(), 2);
    QCOMPARE(openAlbumSpy.at(1).at(0).toString(), QStringLiteral("alb-1"));
    QCOMPARE(openAlbumSpy.at(1).at(1).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Discovery"));

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("card_album_copy_title"))));
    const StubCoreBridge::Call* copyTitleCall = bridge.lastCallFor(QStringLiteral("clipboard.album"));
    QVERIFY(copyTitleCall != nullptr);
    QCOMPARE(copyTitleCall->params.value(QStringLiteral("album_mbid")).toString(), QStringLiteral("alb-1"));
    QCOMPARE(copyTitleCall->params.value(QStringLiteral("title")).toString(), QStringLiteral("Discovery"));
    QCOMPARE(copyTitleCall->params.value(QStringLiteral("field")).toString(), QStringLiteral("title"));
    bridge.reply(copyTitleCall->requestId, QStringLiteral("clipboard.album"), QVariantMap{
        {QStringLiteral("text"), QStringLiteral("Discovery")},
    });
    QTest::qWait(20);
    QVERIFY(bridge.clipboardWrites.contains(QStringLiteral("Discovery")));

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("card_album_copy_mbid"))));
    const StubCoreBridge::Call* copyMbidCall = bridge.lastCallFor(QStringLiteral("clipboard.album"));
    QVERIFY(copyMbidCall != nullptr);
    QCOMPARE(copyMbidCall->params.value(QStringLiteral("album_mbid")).toString(), QStringLiteral("alb-1"));
    QCOMPARE(copyMbidCall->params.value(QStringLiteral("field")).toString(), QStringLiteral("mbid"));
    bridge.reply(copyMbidCall->requestId, QStringLiteral("clipboard.album"), QVariantMap{
        {QStringLiteral("text"), QStringLiteral("alb-1")},
    });
    QTest::qWait(20);
    QVERIFY(bridge.clipboardWrites.contains(QStringLiteral("alb-1")));

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM49Ui)
#include "test_m49_ui.moc"
