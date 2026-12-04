// UI Milestone 13 offscreen tests: context menus, hints, settings help and the
// client-owned offline downloads directory.
#include "stub_core_bridge.h"

#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QGuiApplication>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QtTest/QtTest>

#include <memory>

namespace {

void collect(QQuickItem* root, const QString& name, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collect(child, name, out);
}

QList<QQuickItem*> findItems(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collect(root, name, out);
    return out;
}

QStringList renderedTexts(QQuickItem* root) {
    QStringList out;
    if (root == nullptr) return out;
    if (root->metaObject()->indexOfProperty("text") >= 0) {
        const QString text = root->property("text").toString();
        if (!text.isEmpty()) out.append(text);
    }
    for (QQuickItem* child : root->childItems()) out.append(renderedTexts(child));
    return out;
}

void verifyNoWarnings(const QList<QQmlError>& warnings) {
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

QVariantMap actionById(const QVariantList& actions, const QString& id) {
    for (const QVariant& item : actions) {
        const QVariantMap map = item.toMap();
        if (map.value(QStringLiteral("id")).toString() == id) return map;
    }
    return {};
}

class Harness {
public:
    Harness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }
    void expose(QObject* bridge, QObject* ctrl) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), ctrl);
    }
    std::unique_ptr<QQmlComponent> comp(const QString& name) {
        auto c = std::make_unique<QQmlComponent>(&engine);
        c->loadFromModule(QStringLiteral("PeerPolis.Music"), name);
        return c;
    }
    QObject* singleton(const QString& typeName) {
        return engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"), typeName);
    }
    QVariant call0(const QString& typeName, const QString& method) {
        QObject* target = singleton(typeName);
        if (!target) return {};
        QVariant result;
        const bool ok = QMetaObject::invokeMethod(target, method.toUtf8().constData(),
                                                  Q_RETURN_ARG(QVariant, result));
        if (!ok) qWarning() << "failed to call" << typeName << method;
        return result;
    }
    QVariant call(const QString& typeName, const QString& method, const QVariant& argument) {
        QObject* target = singleton(typeName);
        if (!target) {
            qWarning() << "missing singleton" << typeName;
            return {};
        }
        QVariant result;
        const bool ok = QMetaObject::invokeMethod(target, method.toUtf8().constData(),
                                                  Q_RETURN_ARG(QVariant, result),
                                                  Q_ARG(QVariant, argument));
        if (!ok) qWarning() << "failed to call" << typeName << method;
        return result;
    }
    QVariantList actions(const QString& builder, const QVariantMap& ctx) {
        return call(QStringLiteral("MenuActions"), builder, ctx).toList();
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host() { window.resize(960, 720); window.show(); }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    void attach(QQuickItem* item) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(960, 720));
    }
    QQuickWindow window;
};

QQuickItem* createView(Harness& harness, Host& host, const QString& name) {
    auto component = harness.comp(name);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << name << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item) host.attach(item);
    return item;
}

} // namespace

class TestM13Ui : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void menuActionsAlbumStates();
    void menuActionsArtistAndCards();
    void menuActionsQueue();
    void menuActionsSource();
    void menuActionsRowCap();
    void contextMenuReasonVisibleWithoutHover();
    void contextMenuClearsDelegatesOnClose();
    void contextMenuCopyRoundTrip();
    void contextMenuCopyFailure();
    void hoverToolTipMaxWidthAndShortcut();
    void hoverToolTipDoesNotSwallowClicks();
    void shortcutsMapMatchesDialog();
    void albumMenuWiring();
    void searchCardMenuSignal();
    void queueMenuWiring();
    void sourceMenuWiring();
    void offlineDirCardStates();
    void settingsHelpCoverage();
    void offlineDirSection();
    void allComponentsLoad();
};

void TestM13Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM13Ui::menuActionsAlbumStates() {
    Harness harness;
    QVariantMap ctx;
    ctx.insert(QStringLiteral("mbid"), QStringLiteral("alb-1"));
    ctx.insert(QStringLiteral("title"), QStringLiteral("Discovery"));
    ctx.insert(QStringLiteral("artistName"), QStringLiteral("Daft Punk"));
    ctx.insert(QStringLiteral("artistMbid"), QStringLiteral("art-1"));
    ctx.insert(QStringLiteral("trackCount"), 12);
    ctx.insert(QStringLiteral("loading"), false);
    ctx.insert(QStringLiteral("isPinned"), false);
    ctx.insert(QStringLiteral("offlineActive"), false);
    const QVariantList normal = harness.actions(QStringLiteral("album"), ctx);
    QVERIFY2(normal.size() == 12, qPrintable(QStringLiteral("rows=%1").arg(normal.size())));
    QCOMPARE(actionById(normal, QStringLiteral("album_play_all")).value(QStringLiteral("enabled")).toBool(), true);
    QCOMPARE(actionById(normal, QStringLiteral("album_copy_title")).value(QStringLiteral("enabled")).toBool(), true);

    QVariantMap loadingCtx = ctx;
    loadingCtx.insert(QStringLiteral("loading"), true);
    loadingCtx.insert(QStringLiteral("trackCount"), 0);
    const QVariantList loading = harness.actions(QStringLiteral("album"), loadingCtx);
    const QVariantMap loadingPlay = actionById(loading, QStringLiteral("album_play_all"));
    QCOMPARE(loadingPlay.value(QStringLiteral("enabled")).toBool(), false);
    QVERIFY(loadingPlay.value(QStringLiteral("reason")).toString().contains(QStringLiteral("loading")));

    QVariantMap emptyCtx = ctx;
    emptyCtx.insert(QStringLiteral("trackCount"), 0);
    const QVariantList empty = harness.actions(QStringLiteral("album"), emptyCtx);
    const QVariantMap emptyPlay = actionById(empty, QStringLiteral("album_play_all"));
    QCOMPARE(emptyPlay.value(QStringLiteral("enabled")).toBool(), false);
    QVERIFY(!emptyPlay.value(QStringLiteral("reason")).toString().isEmpty());

    QVariantMap pinnedCtx = ctx;
    pinnedCtx.insert(QStringLiteral("isPinned"), true);
    const QVariantList pinned = harness.actions(QStringLiteral("album"), pinnedCtx);
    const QVariantMap pinnedOffline = actionById(pinned, QStringLiteral("album_offline"));
    QCOMPARE(pinnedOffline.value(QStringLiteral("label")).toString(), QStringLiteral("Remove Offline Download"));
    QCOMPARE(pinnedOffline.value(QStringLiteral("destructive")).toBool(), true);

    QVariantMap localCtx = ctx;
    localCtx.insert(QStringLiteral("mbid"), QStringLiteral("local:album:x"));
    const QVariantList local = harness.actions(QStringLiteral("album"), localCtx);
    const QVariantMap localMbid = actionById(local, QStringLiteral("album_copy_mbid"));
    QCOMPARE(localMbid.value(QStringLiteral("enabled")).toBool(), false);
    QVERIFY(localMbid.value(QStringLiteral("reason")).toString().contains(QStringLiteral("local file tags")));

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::menuActionsArtistAndCards() {
    Harness harness;
    QVariantMap artistCtx;
    artistCtx.insert(QStringLiteral("mbid"), QStringLiteral("art-1"));
    artistCtx.insert(QStringLiteral("name"), QStringLiteral("Artist"));
    artistCtx.insert(QStringLiteral("hasTracks"), true);
    artistCtx.insert(QStringLiteral("loading"), false);
    const QVariantList artist = harness.actions(QStringLiteral("artist"), artistCtx);
    QCOMPARE(artist.size(), 9);
    QCOMPARE(actionById(artist, QStringLiteral("artist_play_top")).value(QStringLiteral("enabled")).toBool(), true);

    QVariantMap localArtist = artistCtx;
    localArtist.insert(QStringLiteral("mbid"), QStringLiteral("local:artist:x"));
    const QVariantList local = harness.actions(QStringLiteral("artist"), localArtist);
    QCOMPARE(actionById(local, QStringLiteral("artist_copy_mbid")).value(QStringLiteral("enabled")).toBool(), false);

    QVariantMap albumCardCtx;
    albumCardCtx.insert(QStringLiteral("mbid"), QStringLiteral("alb-2"));
    albumCardCtx.insert(QStringLiteral("title"), QStringLiteral("Title"));
    const QVariantList albumCard = harness.actions(QStringLiteral("albumCard"), albumCardCtx);
    QCOMPARE(albumCard.size(), 7);
    QCOMPARE(actionById(albumCard, QStringLiteral("card_album_play")).value(QStringLiteral("enabled")).toBool(), true);

    QVariantMap artistCardCtx;
    artistCardCtx.insert(QStringLiteral("mbid"), QStringLiteral("art-2"));
    artistCardCtx.insert(QStringLiteral("name"), QStringLiteral("Artist"));
    const QVariantList artistCard = harness.actions(QStringLiteral("artistCard"), artistCardCtx);
    QCOMPARE(artistCard.size(), 5);
    QCOMPARE(actionById(artistCard, QStringLiteral("card_artist_radio")).value(QStringLiteral("enabled")).toBool(), true);

    QVariantMap heroCtx;
    heroCtx.insert(QStringLiteral("entityType"), QStringLiteral("track"));
    heroCtx.insert(QStringLiteral("albumMbid"), QStringLiteral("alb-3"));
    heroCtx.insert(QStringLiteral("artistMbid"), QString());
    const QVariantList heroTrack = harness.actions(QStringLiteral("hero"), heroCtx);
    QCOMPARE(heroTrack.size(), 2);
    QCOMPARE(actionById(heroTrack, QStringLiteral("hero_go_album")).value(QStringLiteral("enabled")).toBool(), true);
    QCOMPARE(actionById(heroTrack, QStringLiteral("hero_go_artist")).value(QStringLiteral("enabled")).toBool(), false);

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::menuActionsQueue() {
    Harness harness;
    QVariantMap track;
    track.insert(QStringLiteral("title"), QStringLiteral("Track"));
    track.insert(QStringLiteral("track_key"), QStringLiteral("key"));
    QVariantMap ctx;
    ctx.insert(QStringLiteral("index"), 0);
    ctx.insert(QStringLiteral("count"), 3);
    ctx.insert(QStringLiteral("track"), track);
    ctx.insert(QStringLiteral("isPinned"), false);
    ctx.insert(QStringLiteral("partyActive"), false);
    const QVariantList manual = harness.actions(QStringLiteral("queueManual"), ctx);
    QCOMPARE(manual.size(), 8);
    QCOMPARE(actionById(manual, QStringLiteral("queue_move_top")).value(QStringLiteral("enabled")).toBool(), false);
    QCOMPARE(actionById(manual, QStringLiteral("queue_move_down")).value(QStringLiteral("enabled")).toBool(), true);
    QCOMPARE(actionById(manual, QStringLiteral("queue_remove")).value(QStringLiteral("destructive")).toBool(), true);

    QVariantMap partyCtx = ctx;
    partyCtx.insert(QStringLiteral("index"), 1);
    partyCtx.insert(QStringLiteral("partyActive"), true);
    const QVariantList party = harness.actions(QStringLiteral("queueManual"), partyCtx);
    const QVariantMap partyPlay = actionById(party, QStringLiteral("queue_play_now"));
    QCOMPARE(partyPlay.value(QStringLiteral("enabled")).toBool(), false);
    QVERIFY(partyPlay.value(QStringLiteral("reason")).toString().contains(QStringLiteral("party host")));

    QVariantMap upCtx;
    upCtx.insert(QStringLiteral("index"), 2);
    upCtx.insert(QStringLiteral("track"), track);
    const QVariantList upNext = harness.actions(QStringLiteral("queueUpNext"), upCtx);
    QCOMPARE(upNext.size(), 4);
    QVERIFY(actionById(upNext, QStringLiteral("queue_move_top")).isEmpty());
    QVERIFY(actionById(upNext, QStringLiteral("queue_remove")).isEmpty());

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::menuActionsSource() {
    Harness harness;
    QVariantMap cached;
    cached.insert(QStringLiteral("candidate_id"), QStringLiteral("c1"));
    cached.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('a')));
    cached.insert(QStringLiteral("stream_url"), QStringLiteral("http://127.0.0.1:17420/stream/x"));
    cached.insert(QStringLiteral("debrid_status"), QStringLiteral("cached"));
    QVariantMap ctx;
    ctx.insert(QStringLiteral("candidate"), cached);
    ctx.insert(QStringLiteral("hasTargetTrack"), true);
    const QVariantList actions = harness.actions(QStringLiteral("source"), ctx);
    QCOMPARE(actions.size(), 8);
    QCOMPARE(actionById(actions, QStringLiteral("source_play")).value(QStringLiteral("enabled")).toBool(), true);
    QCOMPARE(actionById(actions, QStringLiteral("source_cache_debrid")).value(QStringLiteral("enabled")).toBool(), false);
    QCOMPARE(actionById(actions, QStringLiteral("source_offline")).value(QStringLiteral("enabled")).toBool(), true);
    QCOMPARE(actionById(actions, QStringLiteral("source_copy_magnet")).value(QStringLiteral("enabled")).toBool(), true);
    QCOMPARE(actionById(actions, QStringLiteral("source_copy_stream_url")).value(QStringLiteral("enabled")).toBool(), true);

    QVariantMap notCached;
    notCached.insert(QStringLiteral("candidate_id"), QStringLiteral("c2"));
    notCached.insert(QStringLiteral("debrid_status"), QStringLiteral("not_cached"));
    QVariantMap notCachedCtx;
    notCachedCtx.insert(QStringLiteral("candidate"), notCached);
    notCachedCtx.insert(QStringLiteral("hasTargetTrack"), true);
    const QVariantList notCachedActions = harness.actions(QStringLiteral("source"), notCachedCtx);
    const QVariantMap offline = actionById(notCachedActions, QStringLiteral("source_offline"));
    QCOMPARE(offline.value(QStringLiteral("enabled")).toBool(), false);
    QVERIFY(offline.value(QStringLiteral("reason")).toString().contains(QStringLiteral("not cached")));
    QCOMPARE(actionById(notCachedActions, QStringLiteral("source_copy_stream_url"))
                 .value(QStringLiteral("enabled")).toBool(), false);

    QVariantMap fileCandidate;
    fileCandidate.insert(QStringLiteral("candidate_id"), QStringLiteral("c3"));
    fileCandidate.insert(QStringLiteral("stream_url"), QStringLiteral("file:///home/u/track.flac"));
    QVariantMap fileCtx;
    fileCtx.insert(QStringLiteral("candidate"), fileCandidate);
    fileCtx.insert(QStringLiteral("hasTargetTrack"), true);
    const QVariantList fileActions = harness.actions(QStringLiteral("source"), fileCtx);
    QCOMPARE(actionById(fileActions, QStringLiteral("source_copy_stream_url")).value(QStringLiteral("enabled")).toBool(), false);

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::menuActionsRowCap() {
    Harness harness;
    QVariantMap albumCtx;
    albumCtx.insert(QStringLiteral("mbid"), QStringLiteral("a"));
    albumCtx.insert(QStringLiteral("title"), QStringLiteral("t"));
    albumCtx.insert(QStringLiteral("trackCount"), 3);
    QVariantMap artistCtx;
    artistCtx.insert(QStringLiteral("mbid"), QStringLiteral("a"));
    artistCtx.insert(QStringLiteral("name"), QStringLiteral("n"));
    artistCtx.insert(QStringLiteral("hasTracks"), true);
    QVariantMap cardCtx;
    cardCtx.insert(QStringLiteral("mbid"), QStringLiteral("a"));
    cardCtx.insert(QStringLiteral("title"), QStringLiteral("t"));
    cardCtx.insert(QStringLiteral("name"), QStringLiteral("n"));
    QVariantMap track;
    track.insert(QStringLiteral("title"), QStringLiteral("t"));
    QVariantMap queueCtx;
    queueCtx.insert(QStringLiteral("index"), 1);
    queueCtx.insert(QStringLiteral("count"), 3);
    queueCtx.insert(QStringLiteral("track"), track);
    QVariantMap sourceCtx;
    QVariantMap candidate;
    candidate.insert(QStringLiteral("candidate_id"), QStringLiteral("c"));
    sourceCtx.insert(QStringLiteral("candidate"), candidate);
    sourceCtx.insert(QStringLiteral("hasTargetTrack"), true);

    const QList<QPair<QString, QVariantMap>> builders = {
        {QStringLiteral("album"), albumCtx},
        {QStringLiteral("artist"), artistCtx},
        {QStringLiteral("albumCard"), cardCtx},
        {QStringLiteral("artistCard"), cardCtx},
        {QStringLiteral("queueManual"), queueCtx},
        {QStringLiteral("queueUpNext"), queueCtx},
        {QStringLiteral("source"), sourceCtx},
    };
    for (const auto& entry : builders) {
        const QVariantList actions = harness.actions(entry.first, entry.second);
        QVERIFY2(!actions.isEmpty(), qPrintable(entry.first));
        QVERIFY2(actions.size() <= 12,
                 qPrintable(QStringLiteral("%1 -> %2 rows").arg(entry.first).arg(actions.size())));
    }
    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::contextMenuReasonVisibleWithoutHover() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* row = createView(harness, host, QStringLiteral("TrackRow"));
    QVERIFY(row != nullptr);
    row->setProperty("title", QStringLiteral("One More Time"));
    row->setProperty("artistName", QStringLiteral("Daft Punk"));
    row->setProperty("albumMbid", QString());
    QTest::qWait(20);

    QVERIFY(QMetaObject::invokeMethod(row, "openTrackMenu", Q_ARG(QVariant, 10), Q_ARG(QVariant, 10)));
    QTest::qWait(60);

    QObject* menu = row->findChild<QObject*>(QStringLiteral("contextMenuHelper"));
    QVERIFY(menu != nullptr);
    const QVariantList actions = menu->property("actions").toList();
    const QVariantMap goAlbum = actionById(actions, QStringLiteral("go_album"));
    QCOMPARE(goAlbum.value(QStringLiteral("enabled")).toBool(), false);
    const QString expected = goAlbum.value(QStringLiteral("reason")).toString();
    QVERIFY(!expected.isEmpty());

    const QList<QObject*> reasonLabels = menu->findChildren<QObject*>(QStringLiteral("contextMenuReason"));
    QVERIFY2(!reasonLabels.isEmpty(),
             qPrintable(QStringLiteral("menu delegates were not created (children=%1)")
                            .arg(menu->children().size())));
    bool found = false;
    for (QObject* label : reasonLabels) {
        if (label->property("text").toString() == expected && label->property("visible").toBool()) {
            found = true;
        }
    }
    QVERIFY2(found, qPrintable(QStringLiteral("reason not rendered: %1").arg(expected)));

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::contextMenuClearsDelegatesOnClose() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* row = createView(harness, host, QStringLiteral("TrackRow"));
    QVERIFY(row != nullptr);
    QVERIFY(QMetaObject::invokeMethod(row, "openTrackMenu", Q_ARG(QVariant, 10), Q_ARG(QVariant, 10)));
    QTest::qWait(40);
    QObject* menu = row->findChild<QObject*>(QStringLiteral("contextMenuHelper"));
    QVERIFY(menu != nullptr);
    QVERIFY(menu->property("actions").toList().size() >= 13);

    QVERIFY(QMetaObject::invokeMethod(menu, "close"));
    QTest::qWait(60);
    QCOMPARE(menu->property("actions").toList().size(), 0);
    QCOMPARE(menu->property("rowCount").toInt(), 0);

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::contextMenuCopyRoundTrip() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* row = createView(harness, host, QStringLiteral("TrackRow"));
    QVERIFY(row != nullptr);
    QObject* menu = row->findChild<QObject*>(QStringLiteral("contextMenuHelper"));
    QVERIFY(menu != nullptr);

    QVariantMap copyParams;
    copyParams.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-1"));
    copyParams.insert(QStringLiteral("field"), QStringLiteral("mbid"));
    QVERIFY(QMetaObject::invokeMethod(menu, "copyViaCore",
                                      Q_ARG(QVariant, QStringLiteral("clipboard.track")),
                                      Q_ARG(QVariant, copyParams),
                                      Q_ARG(QVariant, QStringLiteral("Copied MusicBrainz ID."))));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("clipboard.track"));
    QVERIFY(call != nullptr);
    bridge.reply(call->requestId, call->method,
                 QVariantMap{{QStringLiteral("text"), QStringLiteral("rec-1")}});
    QTest::qWait(20);
    QVERIFY(bridge.clipboardWrites.contains(QStringLiteral("rec-1")));
    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::contextMenuCopyFailure() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* row = createView(harness, host, QStringLiteral("TrackRow"));
    QVERIFY(row != nullptr);
    QObject* menu = row->findChild<QObject*>(QStringLiteral("contextMenuHelper"));
    QVERIFY(menu != nullptr);
    QSignalSpy spy(menu, SIGNAL(copyFailed(QString, QString)));
    QVERIFY(spy.isValid());

    QVariantMap albumParams;
    albumParams.insert(QStringLiteral("album_mbid"), QStringLiteral("local:album:x"));
    albumParams.insert(QStringLiteral("field"), QStringLiteral("mbid"));
    QVERIFY(QMetaObject::invokeMethod(menu, "copyViaCore",
                                      Q_ARG(QVariant, QStringLiteral("clipboard.album")),
                                      Q_ARG(QVariant, albumParams),
                                      Q_ARG(QVariant, QStringLiteral("Copied."))));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("clipboard.album"));
    QVERIFY(call != nullptr);
    bridge.fail(call->requestId, call->method, QStringLiteral("This release comes from local file tags."));
    QTest::qWait(20);
    QCOMPARE(spy.count(), 1);
    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::hoverToolTipMaxWidthAndShortcut() {
    Harness harness;
    auto component = harness.comp(QStringLiteral("HoverToolTip"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> object(component->create(harness.engine.rootContext()));
    QVERIFY(object != nullptr);
    QCOMPARE(object->property("delay").toInt(), 500);
    QCOMPARE(object->property("maxWidth").toInt(), 320);
    object->setProperty("text", QStringLiteral(
        "A very long tooltip body that would overflow a narrow control if maxWidth were ignored entirely."));
    object->setProperty("shortcut", QStringLiteral("Ctrl + L"));
    object->setProperty("maxWidth", 120);
    QTest::qWait(10);
    QVERIFY2(object->property("contentWidth").toInt() <= 120,
             qPrintable(QStringLiteral("contentWidth=%1").arg(object->property("contentWidth").toInt())));
    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::hoverToolTipDoesNotSwallowClicks() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* row = createView(harness, host, QStringLiteral("TrackRow"));
    QVERIFY(row != nullptr);
    row->setProperty("title", QStringLiteral("Track"));
    row->setProperty("showCover", false);
    QTest::qWait(30);
    QSignalSpy likeSpy(row, SIGNAL(likeToggled()));
    QVERIFY(likeSpy.isValid());

    QQuickItem* heart = row->findChild<QQuickItem*>(QStringLiteral("trackLikeButton"));
    QVERIFY2(heart != nullptr, "trackLikeButton missing");
    const QPointF center = heart->mapToScene(QPointF(heart->width() / 2, heart->height() / 2));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(20);
    QCOMPARE(likeSpy.count(), 1);

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::shortcutsMapMatchesDialog() {
    Harness harness;
    QCOMPARE(harness.call(QStringLiteral("Shortcuts"), QStringLiteral("sequence"),
                          QStringLiteral("playPause")).toString(), QStringLiteral("Space"));
    QCOMPARE(harness.call(QStringLiteral("Shortcuts"), QStringLiteral("pretty"),
                          QStringLiteral("Ctrl+L")).toString(), QStringLiteral("Ctrl + L"));
    QObject* shortcuts = harness.singleton(QStringLiteral("Shortcuts"));
    QVERIFY(shortcuts != nullptr);
    QCOMPARE(shortcuts->property("bindings").toList().size(), 32);
    const QVariantList sections = harness.call0(QStringLiteral("Shortcuts"), QStringLiteral("sections")).toList();
    QCOMPARE(sections.size(), 5);

    auto component = harness.comp(QStringLiteral("KeyboardShortcutsDialog"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> dialog(component->create(harness.engine.rootContext()));
    QVERIFY(dialog != nullptr);
    const QVariant rows = dialog->property("shortcutSections");
    QVERIFY2(rows.isValid(), "dialog does not expose shortcutSections");
    QCOMPARE(rows.toList().size(), sections.size());

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::albumMenuWiring() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("AlbumView"));
    QVERIFY(view != nullptr);
    view->setProperty("albumMbid", QStringLiteral("alb-1"));
    view->setProperty("albumTitle", QStringLiteral("Discovery"));
    view->setProperty("artistName", QStringLiteral("Daft Punk"));
    view->setProperty("artistMbid", QStringLiteral("art-1"));
    view->setProperty("loading", false);
    QTest::qWait(20);

    QVariant anchor = QVariant::fromValue<QObject*>(view);
    QVERIFY(QMetaObject::invokeMethod(view, "openAlbumMenu", Q_ARG(QVariant, anchor),
                                      Q_ARG(QVariant, 10), Q_ARG(QVariant, 10)));
    QTest::qWait(20);

    QObject* menu = view->findChild<QObject*>(QStringLiteral("contextMenuAlbum"));
    QVERIFY(menu != nullptr);
    QCOMPARE(menu->property("actions").toList().size(), 12);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("album_copy_title"))));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("clipboard.album"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("field")).toString(), QStringLiteral("title"));

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::searchCardMenuSignal() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("SearchView"));
    QVERIFY(view != nullptr);
    QSignalSpy spy(view, SIGNAL(playAlbumRequested(QString, bool)));
    QVERIFY(spy.isValid());

    QVariant anchor = QVariant::fromValue<QObject*>(view);
    QVERIFY(QMetaObject::invokeMethod(view, "openCardMenu", Q_ARG(QVariant, anchor),
                                      Q_ARG(QVariant, 10), Q_ARG(QVariant, 10),
                                      Q_ARG(QVariant, QStringLiteral("album")),
                                      Q_ARG(QVariant, QStringLiteral("alb-9")),
                                      Q_ARG(QVariant, QStringLiteral("Card Title"))));
    QTest::qWait(20);
    QObject* menu = view->findChild<QObject*>(QStringLiteral("contextMenuSearch"));
    QVERIFY(menu != nullptr);
    QCOMPARE(menu->property("actions").toList().size(), 7);
    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("card_album_play"))));
    QCOMPARE(spy.count(), 1);
    QCOMPARE(spy.first().at(0).toString(), QStringLiteral("alb-9"));
    QCOMPARE(spy.first().at(1).toBool(), false);

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::queueMenuWiring() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("QueuePanel"));
    QVERIFY(view != nullptr);
    QVariantMap track;
    track.insert(QStringLiteral("title"), QStringLiteral("One More Time"));
    track.insert(QStringLiteral("track_key"), QStringLiteral("rec-1"));
    QVariant anchor = QVariant::fromValue<QObject*>(view);
    QVERIFY(QMetaObject::invokeMethod(view, "openManualMenu", Q_ARG(QVariant, anchor),
                                      Q_ARG(QVariant, 10), Q_ARG(QVariant, 10),
                                      Q_ARG(QVariant, 2), Q_ARG(QVariant, track), Q_ARG(QVariant, 5)));
    QTest::qWait(20);
    QObject* menu = view->findChild<QObject*>(QStringLiteral("contextMenuQueue"));
    QVERIFY(menu != nullptr);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("queue_move_top"))));
    QCOMPARE(ctrl.moveToTopCalls, 1);
    QCOMPARE(ctrl.lastQueueIndex, 2);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("queue_play_now"))));
    QCOMPARE(ctrl.playQueueItemCalls, 1);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("queue_copy"))));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("clipboard.track"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("track_key")).toString(), QStringLiteral("rec-1"));

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::sourceMenuWiring() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    QVariantMap inspected;
    inspected.insert(QStringLiteral("title"), QStringLiteral("Track"));
    inspected.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-1"));
    ctrl.inspectedTrack = inspected;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"));
    QVERIFY(view != nullptr);
    QSignalSpy pinSpy(view, SIGNAL(pinSourceRequested(QVariant, QString)));
    QVERIFY(pinSpy.isValid());

    QVariantMap candidate;
    candidate.insert(QStringLiteral("candidate_id"), QStringLiteral("cand-1"));
    candidate.insert(QStringLiteral("info_hash"), QString(40, QLatin1Char('a')));
    QVariant anchor = QVariant::fromValue<QObject*>(view);
    QVERIFY(QMetaObject::invokeMethod(view, "openSourceMenu", Q_ARG(QVariant, anchor),
                                      Q_ARG(QVariant, 10), Q_ARG(QVariant, 10),
                                      Q_ARG(QVariant, candidate)));
    QTest::qWait(20);
    QObject* menu = view->findChild<QObject*>(QStringLiteral("contextMenuSources"));
    QVERIFY(menu != nullptr);
    QCOMPARE(menu->property("actions").toList().size(), 8);

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("source_offline"))));
    QCOMPARE(pinSpy.count(), 1);
    QCOMPARE(pinSpy.first().at(1).toString(), QStringLiteral("cand-1"));

    QVERIFY(QMetaObject::invokeMethod(menu, "actionTriggered", Q_ARG(QString, QStringLiteral("source_copy_magnet"))));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("clipboard.source"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("candidate_id")).toString(), QStringLiteral("cand-1"));
    QCOMPARE(call->params.value(QStringLiteral("field")).toString(), QStringLiteral("magnet"));

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::offlineDirCardStates() {
    Harness harness;
    auto component = harness.comp(QStringLiteral("OfflineDirCard"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> card(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(card != nullptr);
    card->setObjectName(QStringLiteral("offlineDirCard"));

    QVariantMap ok;
    ok.insert(QStringLiteral("path"), QStringLiteral("/home/u/Music"));
    ok.insert(QStringLiteral("default_path"), QStringLiteral("/home/u/.local/share/peerpolis-music/offline"));
    ok.insert(QStringLiteral("override"), QStringLiteral("/home/u/Music"));
    ok.insert(QStringLiteral("exists"), true);
    ok.insert(QStringLiteral("writable"), true);
    ok.insert(QStringLiteral("space_supported"), true);
    ok.insert(QStringLiteral("free_bytes"), 1000);
    ok.insert(QStringLiteral("total_bytes"), 2000);
    ok.insert(QStringLiteral("pin_count"), 3);
    ok.insert(QStringLiteral("pinned_bytes"), 500);
    ok.insert(QStringLiteral("pins_outside_dir"), 0);
    ok.insert(QStringLiteral("active_downloads"), 0);
    ok.insert(QStringLiteral("source"), QStringLiteral("settings"));
    card->setProperty("info", ok);
    card->setProperty("configuredPath", QStringLiteral("/home/u/Music"));
    card->setProperty("input", QStringLiteral("/home/u/Music"));
    QTest::qWait(20);
    QCOMPARE(findItems(card.get(), QStringLiteral("offlineDirField")).size(), 1);
    QCOMPARE(findItems(card.get(), QStringLiteral("offlineDirApplyButton")).size(), 1);
    QCOMPARE(findItems(card.get(), QStringLiteral("offlineDirError")).size(), 1);
    QVERIFY(!card->property("applyEnabled").toBool());
    QCOMPARE(card->property("resetEnabled").toBool(), true);
    QVERIFY(renderedTexts(card.get()).join(QStringLiteral("\n")).contains(QStringLiteral("Downloaded tracks: 3")));

    QVariantMap bad = ok;
    bad.insert(QStringLiteral("error"), QStringLiteral("That folder is not writable."));
    bad.insert(QStringLiteral("writable"), false);
    card->setProperty("info", bad);
    QTest::qWait(10);
    const auto errors = findItems(card.get(), QStringLiteral("offlineDirError"));
    QCOMPARE(errors.size(), 1);
    QCOMPARE(errors.first()->property("text").toString(), QStringLiteral("That folder is not writable."));

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::settingsHelpCoverage() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(view != nullptr);
    QTest::qWait(40);

    const auto captions = findItems(view, QStringLiteral("settingsHelpText"));
    QVERIFY2(captions.size() >= 45, qPrintable(QStringLiteral("captions=%1").arg(captions.size())));

    QStringList keys;
    int withText = 0;
    for (QQuickItem* caption : captions) {
        const QString key = caption->property("helpKey").toString();
        if (!key.isEmpty()) keys.append(key);
        if (caption->property("description").toString().length() > 0) ++withText;
    }
    const QStringList required = {
        QStringLiteral("daemon.grpc_addr"),
        QStringLiteral("playback.album_auto_cache"),
        QStringLiteral("network.offline_mode_forced"),
        QStringLiteral("storage.pool_dir"),
        QStringLiteral("scrobble.listenbrainz_token"),
        QStringLiteral("metadata.musicbrainz_enabled"),
        QStringLiteral("debug.enabled"),
        QStringLiteral("offline.dir"),
    };
    for (const QString& key : required) {
        QVERIFY2(keys.contains(key), qPrintable(QStringLiteral("missing help for %1").arg(key)));
    }
    QCOMPARE(withText, captions.size());
    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::offlineDirSection() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(view != nullptr);
    QTest::qWait(40);
    QVERIFY(!findItems(view, QStringLiteral("offlineDirCard")).isEmpty());

    // Resolve the initial offline.getDir so the card is no longer busy.
    const StubCoreBridge::Call* getCall = bridge.lastCallFor(QStringLiteral("offline.getDir"));
    QVERIFY(getCall != nullptr);
    bridge.reply(getCall->requestId, getCall->method,
                 QVariantMap{{QStringLiteral("path"), QStringLiteral("/home/u/.local/share/peerpolis-music/offline")},
                             {QStringLiteral("default_path"), QStringLiteral("/home/u/.local/share/peerpolis-music/offline")},
                             {QStringLiteral("override"), QString()},
                             {QStringLiteral("valid"), true}});
    QTest::qWait(20);

    view->setProperty("offlineDirInput", QStringLiteral("/tmp/pcm-offline-test"));
    QMetaObject::invokeMethod(view, "validateOfflineDir");
    const StubCoreBridge::Call* validateCall = bridge.lastCallFor(QStringLiteral("offline.validateDir"));
    QVERIFY(validateCall != nullptr);
    QCOMPARE(validateCall->params.value(QStringLiteral("create_if_missing")).toBool(), true);
    bridge.reply(validateCall->requestId, validateCall->method,
                 QVariantMap{{QStringLiteral("path"), QStringLiteral("/tmp/pcm-offline-test")},
                             {QStringLiteral("default_path"), QStringLiteral("/tmp/default")},
                             {QStringLiteral("override"), QString()},
                             {QStringLiteral("valid"), true}});
    QTest::qWait(20);

    QMetaObject::invokeMethod(view, "applyOfflineDir");
    const StubCoreBridge::Call* setCall = bridge.lastCallFor(QStringLiteral("offline.setDir"));
    QVERIFY(setCall != nullptr);
    bridge.reply(setCall->requestId, setCall->method,
                 QVariantMap{{QStringLiteral("path"), QStringLiteral("/tmp/pcm-offline-test")},
                             {QStringLiteral("override"), QStringLiteral("/tmp/pcm-offline-test")},
                             {QStringLiteral("message"), QStringLiteral("Downloads folder updated.")}});
    QTest::qWait(20);

    QMetaObject::invokeMethod(view, "resetOfflineDir");
    QVERIFY(bridge.lastCallFor(QStringLiteral("offline.resetDir")) != nullptr);

    verifyNoWarnings(harness.warnings);
}

void TestM13Ui::allComponentsLoad() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    const QStringList components = {
        QStringLiteral("ContextMenuHelper"), QStringLiteral("HoverToolTip"),
        QStringLiteral("MediaCard"), QStringLiteral("TrackRow"),
        QStringLiteral("QueuePanel"), QStringLiteral("SourcesPanel"),
        QStringLiteral("PlayerBar"), QStringLiteral("AlbumView"),
        QStringLiteral("ArtistView"), QStringLiteral("SearchView"),
        QStringLiteral("SettingsView"), QStringLiteral("OfflineDirCard"),
        QStringLiteral("HelpText"), QStringLiteral("KeyboardShortcutsDialog"),
    };
    for (const QString& name : components) {
        auto component = harness.comp(name);
        QVERIFY2(component->status() == QQmlComponent::Ready,
                 qPrintable(QStringLiteral("%1: %2").arg(name, component->errorString())));
        QObject* object = component->create(harness.engine.rootContext());
        QVERIFY2(object != nullptr, qPrintable(name));
        if (auto* item = qobject_cast<QQuickItem*>(object)) {
            host.attach(item);
        }
        QScopedPointer<QObject> guard(object);
        QTest::qWait(5);
    }
    verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM13Ui)
#include "test_m13_ui.moc"
