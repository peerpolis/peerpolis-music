// UI Milestone 80 offscreen tests: hashtag chips, the tag page, empty/invalid
// states, back stack and deep links. Hermetic: stubs only, no daemon, no network.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlEngine>
#include <QQmlExpression>
#include <QQuickItem>
#include <QQuickStyle>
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

    QObject* singleton(const QString& typeName)
    {
        return engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"), typeName);
    }

    QVariant call0(const QString& typeName, const QString& method)
    {
        QObject* target = singleton(typeName);
        if (!target) return {};
        QVariant result;
        QMetaObject::invokeMethod(target, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, result));
        return result;
    }

    QVariant call1(const QString& typeName, const QString& method, const QVariant& argument)
    {
        QObject* target = singleton(typeName);
        if (!target) return {};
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

void collectItems(QQuickItem* root, const QString& name, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    const auto children = root->childItems();
    for (QQuickItem* child : children) collectItems(child, name, out);
}

// Repeater delegates are visual children (their QObject parent can be null), so
// search the item tree instead of QObject::findChildren.
QQuickItem* findByName(QObject* root, const QString& name)
{
    QQuickItem* item = qobject_cast<QQuickItem*>(root);
    if (item == nullptr) {
        if (auto* window = qobject_cast<QQuickWindow*>(root)) item = window->contentItem();
    }
    if (item == nullptr) return nullptr;
    QList<QQuickItem*> out;
    collectItems(item, name, out);
    return out.isEmpty() ? nullptr : out.first();
}

QVariantMap tagPageData(bool known = true, int trackCount = 1)
{
    QVariantMap tag;
    tag.insert(QStringLiteral("key"), QStringLiteral("jazzfusion"));
    tag.insert(QStringLiteral("label"), QStringLiteral("Jazz Fusion"));
    tag.insert(QStringLiteral("known"), known);
    tag.insert(QStringLiteral("artist_count"), 1);
    tag.insert(QStringLiteral("album_count"), 1);
    tag.insert(QStringLiteral("track_count"), trackCount);
    tag.insert(QStringLiteral("total_count"), 2 + trackCount);

    QVariantMap artist;
    artist.insert(QStringLiteral("mbid"), QStringLiteral("artist-1"));
    artist.insert(QStringLiteral("name"), QStringLiteral("Blue Train"));
    artist.insert(QStringLiteral("disambiguation"), QString());
    artist.insert(QStringLiteral("avatar_local_path"), QString());
    artist.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));

    QVariantMap album;
    album.insert(QStringLiteral("release_group_mbid"), QStringLiteral("rg-1"));
    album.insert(QStringLiteral("title"), QStringLiteral("Kind of Blue"));
    album.insert(QStringLiteral("artist_mbid"), QStringLiteral("artist-1"));
    album.insert(QStringLiteral("artist_name"), QStringLiteral("Blue Train"));
    album.insert(QStringLiteral("release_type"), QStringLiteral("Album"));
    album.insert(QStringLiteral("release_date"), QStringLiteral("1959-08-17"));
    album.insert(QStringLiteral("cover_thumb_path"), QString());
    album.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));

    QVariantMap track;
    track.insert(QStringLiteral("track_key"), QStringLiteral("track-1"));
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-1"));
    track.insert(QStringLiteral("title"), QStringLiteral("So What"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Blue Train"));
    track.insert(QStringLiteral("artist_mbid"), QStringLiteral("artist-1"));
    track.insert(QStringLiteral("album_mbid"), QStringLiteral("rg-1"));
    track.insert(QStringLiteral("album_title"), QStringLiteral("Kind of Blue"));
    track.insert(QStringLiteral("duration_ms"), 545000);
    track.insert(QStringLiteral("cover_path"), QString());
    track.insert(QStringLiteral("availability_tier"), QStringLiteral("local"));

    QVariantMap truncated;
    truncated.insert(QStringLiteral("artists"), false);
    truncated.insert(QStringLiteral("albums"), false);
    truncated.insert(QStringLiteral("tracks"), trackCount > 50);

    QVariantMap page;
    page.insert(QStringLiteral("tag"), tag);
    page.insert(QStringLiteral("artists"), known ? QVariantList{artist} : QVariantList{});
    page.insert(QStringLiteral("albums"), known ? QVariantList{album} : QVariantList{});
    page.insert(QStringLiteral("tracks"), known ? QVariantList{track} : QVariantList{});
    page.insert(QStringLiteral("truncated"), truncated);
    page.insert(QStringLiteral("indexing"), false);
    page.insert(QStringLiteral("limit"), 50);
    page.insert(QStringLiteral("offset"), 0);
    return page;
}

QVariantMap artistData()
{
    QVariantMap data;
    data.insert(QStringLiteral("mbid"), QStringLiteral("artist-1"));
    data.insert(QStringLiteral("name"), QStringLiteral("Blue Train"));
    data.insert(QStringLiteral("genres"), QVariantList{QStringLiteral("Jazz Fusion")});
    data.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    data.insert(QStringLiteral("albums"), QVariantList{});
    data.insert(QStringLiteral("singles_and_eps"), QVariantList{});
    data.insert(QStringLiteral("compilations"), QVariantList{});
    data.insert(QStringLiteral("live_albums"), QVariantList{});
    data.insert(QStringLiteral("popular_tracks"), QVariantList{});
    data.insert(QStringLiteral("similar_artists"), QVariantList{});
    data.insert(QStringLiteral("is_followed"), false);
    return data;
}

QVariantMap chipData()
{
    QVariantMap hashtag;
    hashtag.insert(QStringLiteral("key"), QStringLiteral("jazzfusion"));
    hashtag.insert(QStringLiteral("label"), QStringLiteral("Jazz Fusion"));
    hashtag.insert(QStringLiteral("total_count"), 3);

    QVariantMap entity;
    entity.insert(QStringLiteral("kind"), QStringLiteral("artist"));
    entity.insert(QStringLiteral("id"), QStringLiteral("artist-1"));
    entity.insert(QStringLiteral("hashtags"), QVariantList{hashtag});

    QVariantMap data;
    data.insert(QStringLiteral("entities"), QVariantList{entity});
    return data;
}

} // namespace

class TestM80Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void tagPageGroupsAndLoadMore();
    void tagPageEmptyState();
    void tagPageInvalidState();
    void artistChipNavigatesAndBackRestores();
    void deepLinkedTagRouteLoads();
    void sameTagNavigationIsNoOp();
    void trackRowChipsAreBoundedAndClickable();
    void hintRegistryRegistersHashtagChip();
};

void TestM80Ui::tagPageGroupsAndLoadMore()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* tagView = createItem(harness, host, QStringLiteral("TagView"));
    QVERIFY(tagView != nullptr);

    QVERIFY(QMetaObject::invokeMethod(tagView, "loadTag", Q_ARG(QVariant, QStringLiteral("Jazz-Fusion"))));
    QTest::qWait(20);
    const QString replyId = bridge.lastRequestIdFor(QStringLiteral("library.hashtags.page"));
    QVERIFY(!replyId.isEmpty());
    const auto* call = bridge.lastCallFor(QStringLiteral("library.hashtags.page"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("tag")).toString(), QStringLiteral("Jazz-Fusion"));

    bridge.reply(replyId, QStringLiteral("library.hashtags.page"), tagPageData(true, 120));
    QTest::qWait(50);

    QCOMPARE(tagView->property("tagKey").toString(), QStringLiteral("jazzfusion"));
    QCOMPARE(tagView->property("tagLabel").toString(), QStringLiteral("Jazz Fusion"));
    QCOMPARE(tagView->property("known").toBool(), true);
    QCOMPARE(tagView->property("artistCount").toInt(), 1);
    QCOMPARE(tagView->property("trackCount").toInt(), 120);
    QVERIFY(findByName(tagView, QStringLiteral("tagArtistRow_artist-1")) != nullptr);
    QVERIFY(findByName(tagView, QStringLiteral("tagAlbumRow_rg-1")) != nullptr);
    QVERIFY(findByName(tagView, QStringLiteral("tagTrackRow")) != nullptr);
    QVERIFY(findByName(tagView, QStringLiteral("tagViewCounts")) != nullptr);

    QQuickItem* loadMore = findByName(tagView, QStringLiteral("tagViewLoadMore"));
    QVERIFY(loadMore != nullptr);
    QVERIFY(loadMore->isVisible());
    QVERIFY(QMetaObject::invokeMethod(loadMore, "click"));
    QTest::qWait(20);
    const auto* second = bridge.lastCallFor(QStringLiteral("library.hashtags.page"));
    QVERIFY(second != nullptr);
    QCOMPARE(second->params.value(QStringLiteral("limit")).toInt(), 100);
}

void TestM80Ui::tagPageEmptyState()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* tagView = createItem(harness, host, QStringLiteral("TagView"));
    QVERIFY(tagView != nullptr);
    QVERIFY(QMetaObject::invokeMethod(tagView, "loadTag", Q_ARG(QVariant, QStringLiteral("No Such Tag"))));
    QTest::qWait(20);
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("library.hashtags.page")),
                 QStringLiteral("library.hashtags.page"), tagPageData(false));
    QTest::qWait(50);

    QCOMPARE(tagView->property("known").toBool(), false);
    QQuickItem* empty = findByName(tagView, QStringLiteral("tagViewEmptyState"));
    QVERIFY(empty != nullptr);
    QVERIFY(empty->isVisible());
    QQuickItem* retry = findByName(tagView, QStringLiteral("tagViewRetryButton"));
    QVERIFY(retry != nullptr);
    QVERIFY(retry->isVisible());
    QVERIFY(findByName(tagView, QStringLiteral("tagArtistRow_artist-1")) == nullptr);
}

void TestM80Ui::tagPageInvalidState()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* tagView = createItem(harness, host, QStringLiteral("TagView"));
    QVERIFY(tagView != nullptr);
    QVERIFY(QMetaObject::invokeMethod(tagView, "loadTag", Q_ARG(QVariant, QStringLiteral("%%"))));
    QTest::qWait(20);
    bridge.failWithCode(bridge.lastRequestIdFor(QStringLiteral("library.hashtags.page")),
                        QStringLiteral("library.hashtags.page"),
                        QStringLiteral("That tag is not valid."), QStringLiteral("invalid_tag"));
    QTest::qWait(50);

    QCOMPARE(tagView->property("errorCode").toString(), QStringLiteral("invalid_tag"));
    QQuickItem* invalid = findByName(tagView, QStringLiteral("tagViewInvalidState"));
    QVERIFY(invalid != nullptr);
    QVERIFY(invalid->isVisible());
    QQuickItem* empty = findByName(tagView, QStringLiteral("tagViewEmptyState"));
    QVERIFY(empty != nullptr);
    QVERIFY(!empty->isVisible());
}

void TestM80Ui::artistChipNavigatesAndBackRestores()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);

    QQmlComponent component(&harness.engine);
    component.loadFromModule(QStringLiteral("PeerPolis.Music"), QStringLiteral("Main"));
    QVERIFY2(component.status() == QQmlComponent::Ready, qPrintable(component.errorString()));
    std::unique_ptr<QObject> root(component.create(harness.engine.rootContext()));
    auto* window = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(window != nullptr);
    window->show();
    QVERIFY(QTest::qWaitForWindowExposed(window));

    QVariantMap params;
    params.insert(QStringLiteral("id"), QStringLiteral("artist-1"));
    QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
                                      Q_ARG(QVariant, QStringLiteral("Artist")), Q_ARG(QVariant, params)));
    QTest::qWait(30);
    const QString artistReq = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
    QVERIFY(!artistReq.isEmpty());
    bridge.reply(artistReq, QStringLiteral("catalog.artist"), artistData());
    QTest::qWait(30);

    const QString chipReq = bridge.lastRequestIdFor(QStringLiteral("library.hashtags.forEntities"));
    QVERIFY(!chipReq.isEmpty());
    bridge.reply(chipReq, QStringLiteral("library.hashtags.forEntities"), chipData());
    QTest::qWait(50);

    QQuickItem* artistView = findByName(window, QStringLiteral("artistView"));
    QVERIFY(artistView != nullptr);
    QQuickItem* chip = findByName(artistView, QStringLiteral("hashtagChip_jazzfusion"));
    QVERIFY(chip != nullptr);
    QVERIFY(chip->isVisible());
    QVERIFY(QMetaObject::invokeMethod(chip, "click"));
    QTest::qWait(30);

    QVariantMap route = window->property("currentRoute").toMap();
    QCOMPARE(route.value(QStringLiteral("view")).toString(), QStringLiteral("Tag"));
    QCOMPARE(route.value(QStringLiteral("id")).toString(), QStringLiteral("jazzfusion"));
    QCOMPARE(window->property("backStack").toList().size(), 2);

    const QString pageReq = bridge.lastRequestIdFor(QStringLiteral("library.hashtags.page"));
    QVERIFY(!pageReq.isEmpty());
    bridge.reply(pageReq, QStringLiteral("library.hashtags.page"), tagPageData());
    QTest::qWait(50);

    QQuickItem* tagView = findByName(window, QStringLiteral("tagView"));
    QVERIFY(tagView != nullptr);
    QVERIFY(tagView->isVisible());
    QCOMPARE(tagView->property("known").toBool(), true);
    QVERIFY(findByName(tagView, QStringLiteral("tagArtistRow_artist-1")) != nullptr);

    QVERIFY(QMetaObject::invokeMethod(window, "goBack"));
    QTest::qWait(30);
    route = window->property("currentRoute").toMap();
    QCOMPARE(route.value(QStringLiteral("view")).toString(), QStringLiteral("Artist"));
    QCOMPARE(window->property("backStack").toList().size(), 1);
}

void TestM80Ui::deepLinkedTagRouteLoads()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);

    QQmlComponent component(&harness.engine);
    component.loadFromModule(QStringLiteral("PeerPolis.Music"), QStringLiteral("Main"));
    QVERIFY2(component.status() == QQmlComponent::Ready, qPrintable(component.errorString()));
    std::unique_ptr<QObject> root(component.create(harness.engine.rootContext()));
    auto* window = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(window != nullptr);
    window->show();
    QVERIFY(QTest::qWaitForWindowExposed(window));

    QVariantMap params;
    params.insert(QStringLiteral("id"), QStringLiteral("Jazz-Fusion"));
    QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
                                      Q_ARG(QVariant, QStringLiteral("Tag")), Q_ARG(QVariant, params)));
    QTest::qWait(30);

    const auto* call = bridge.lastCallFor(QStringLiteral("library.hashtags.page"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("tag")).toString(), QStringLiteral("Jazz-Fusion"));

    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("library.hashtags.page")),
                 QStringLiteral("library.hashtags.page"), tagPageData());
    QTest::qWait(50);

    QQuickItem* tagView = findByName(window, QStringLiteral("tagView"));
    QVERIFY(tagView != nullptr);
    QCOMPARE(tagView->property("tagKey").toString(), QStringLiteral("jazzfusion"));
    QCOMPARE(tagView->property("tagLabel").toString(), QStringLiteral("Jazz Fusion"));
}

void TestM80Ui::sameTagNavigationIsNoOp()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);

    QQmlComponent component(&harness.engine);
    component.loadFromModule(QStringLiteral("PeerPolis.Music"), QStringLiteral("Main"));
    QVERIFY2(component.status() == QQmlComponent::Ready, qPrintable(component.errorString()));
    std::unique_ptr<QObject> root(component.create(harness.engine.rootContext()));
    auto* window = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(window != nullptr);
    window->show();
    QVERIFY(QTest::qWaitForWindowExposed(window));

    QVariantMap params;
    params.insert(QStringLiteral("id"), QStringLiteral("jazzfusion"));
    QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
                                      Q_ARG(QVariant, QStringLiteral("Tag")), Q_ARG(QVariant, params)));
    QTest::qWait(30);
    bridge.reply(bridge.lastRequestIdFor(QStringLiteral("library.hashtags.page")),
                 QStringLiteral("library.hashtags.page"), tagPageData());
    QTest::qWait(30);

    const int before = window->property("backStack").toList().size();
    QVERIFY(QMetaObject::invokeMethod(window, "navigateToHashtag", Q_ARG(QVariant, QStringLiteral("jazzfusion"))));
    QTest::qWait(20);
    QCOMPARE(window->property("backStack").toList().size(), before);
    QCOMPARE(window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
             QStringLiteral("Tag"));
}

void TestM80Ui::trackRowChipsAreBoundedAndClickable()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    auto component = harness.comp(QStringLiteral("TrackRow"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    QQuickItem* row = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    QVERIFY(row != nullptr);
    row->setParentItem(host.window.contentItem());
    row->setSize(QSizeF(640, 72));

    QVariantList tags;
    for (int i = 0; i < 3; ++i) {
        QVariantMap tag;
        tag.insert(QStringLiteral("key"), QStringLiteral("tag%1").arg(i));
        tag.insert(QStringLiteral("label"), QStringLiteral("Tag %1").arg(i));
        tag.insert(QStringLiteral("total_count"), i + 1);
        tags.append(tag);
    }
    row->setProperty("hashtags", tags);
    row->setProperty("showHashtags", true);
    row->setProperty("title", QStringLiteral("So What"));
    row->setProperty("artistName", QStringLiteral("Blue Train"));
    QTest::qWait(30);

    QCOMPARE(row->property("implicitHeight").toInt(), 72);
    QVERIFY(findByName(row, QStringLiteral("hashtagChip_tag0")) != nullptr);
    QVERIFY(findByName(row, QStringLiteral("hashtagChip_tag1")) != nullptr);
    // maxVisible is 2: the third chip exists but is hidden.
    QQuickItem* third = findByName(row, QStringLiteral("hashtagChip_tag2"));
    QVERIFY(third != nullptr);
    QVERIFY(!third->isVisible());

    QSignalSpy spy(row, SIGNAL(hashtagSelected(QString)));
    QQuickItem* chip = findByName(row, QStringLiteral("hashtagChip_tag0"));
    QVERIFY(chip != nullptr);
    QVERIFY(QMetaObject::invokeMethod(chip, "click"));
    QTest::qWait(20);
    QCOMPARE(spy.count(), 1);
    QCOMPARE(spy.first().first().toString(), QStringLiteral("tag0"));

    row->setProperty("showHashtags", false);
    QTest::qWait(20);
    QCOMPARE(row->property("implicitHeight").toInt(), 54);
}

void TestM80Ui::hintRegistryRegistersHashtagChip()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);

    const QVariantMap resolved = harness.call1(QStringLiteral("HintRegistry"),
                                               QStringLiteral("meta"),
                                               QStringLiteral("hashtagChip_jazzfusion")).toMap();
    QVERIFY(!resolved.isEmpty());
    QCOMPARE(resolved.value(QStringLiteral("key")).toString(), QStringLiteral("hashtagChip_"));
    QCOMPARE(resolved.value(QStringLiteral("pattern")).toBool(), true);
    QCOMPARE(resolved.value(QStringLiteral("tooltip")).toString(), QStringLiteral("required"));
    QCOMPARE(resolved.value(QStringLiteral("accessible")).toString(), QStringLiteral("name+desc"));

    const QVariantList errors = harness.call0(QStringLiteral("HintRegistry"),
                                              QStringLiteral("validate")).toList();
    QVERIFY2(errors.isEmpty(), qPrintable(QStringLiteral("HintRegistry validation failed")));
}

QTEST_MAIN(TestM80Ui)
#include "test_m80_ui.moc"
