// UI Milestone 15 offscreen tests: immediate reset, skeletons, route hints,
// stale-response rejection and resolve-only warmup state.
#include "stub_core_bridge.h"

#include <QGuiApplication>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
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

QQuickItem* findFirst(QQuickItem* root, const QString& name) {
    const QList<QQuickItem*> items = findItems(root, name);
    return items.isEmpty() ? nullptr : items.first();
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

bool containsText(QQuickItem* root, const QString& needle) {
    for (const QString& text : renderedTexts(root)) {
        if (text.contains(needle)) return true;
    }
    return false;
}

void verifyNoWarnings(const QList<QQmlError>& warnings) {
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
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

QVariantMap track(const QString& id, const QString& title) {
    QVariantMap map;
    map.insert(QStringLiteral("recording_mbid"), id);
    map.insert(QStringLiteral("title"), title);
    map.insert(QStringLiteral("artist_name"), QStringLiteral("Artist B"));
    map.insert(QStringLiteral("album_mbid"), QStringLiteral("rg-b"));
    map.insert(QStringLiteral("album_title"), QStringLiteral("Album B"));
    map.insert(QStringLiteral("duration_ms"), 180000);
    return map;
}

QVariantMap albumReply(const QString& title, const QString& artist, const QString& trackTitle) {
    QVariantMap data;
    QVariantList tracks;
    tracks.append(track(QStringLiteral("rec-b1"), trackTitle));
    data.insert(QStringLiteral("release_group_mbid"), QStringLiteral("rg-b"));
    data.insert(QStringLiteral("title"), title);
    data.insert(QStringLiteral("artist_name"), artist);
    data.insert(QStringLiteral("artist_mbid"), QStringLiteral("artist-b"));
    data.insert(QStringLiteral("release_type"), QStringLiteral("Album"));
    data.insert(QStringLiteral("release_date"), QStringLiteral("2026-01-01"));
    data.insert(QStringLiteral("label"), QStringLiteral("Label B"));
    data.insert(QStringLiteral("track_count"), 1);
    data.insert(QStringLiteral("total_duration_ms"), 180000);
    data.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    data.insert(QStringLiteral("is_saved"), true);
    data.insert(QStringLiteral("tracks"), tracks);
    return data;
}

QVariantMap artistReply(const QString& name) {
    QVariantMap data;
    data.insert(QStringLiteral("mbid"), QStringLiteral("artist-b"));
    data.insert(QStringLiteral("name"), name);
    data.insert(QStringLiteral("disambiguation"), QStringLiteral("Band"));
    data.insert(QStringLiteral("country"), QStringLiteral("BR"));
    data.insert(QStringLiteral("bio"), QStringLiteral("Bio B"));
    data.insert(QStringLiteral("genres"), QVariantList{QStringLiteral("rock")});
    data.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    data.insert(QStringLiteral("is_followed"), true);
    data.insert(QStringLiteral("popular_tracks"), QVariantList{track(QStringLiteral("rec-b1"), QStringLiteral("Popular B"))});
    data.insert(QStringLiteral("albums"), QVariantList{});
    return data;
}

QString warmupEventJson(const QString& token, const QString& state, int ready, int resolved, int target) {
    QJsonObject obj;
    obj.insert(QStringLiteral("album_mbid"), QStringLiteral("rg-b"));
    obj.insert(QStringLiteral("client_token"), token);
    obj.insert(QStringLiteral("session_id"), QStringLiteral("warmup-1"));
    obj.insert(QStringLiteral("state"), state);
    obj.insert(QStringLiteral("target_tracks"), target);
    obj.insert(QStringLiteral("ready_tracks"), ready);
    obj.insert(QStringLiteral("resolved_tracks"), resolved);
    QJsonObject mix;
    mix.insert(QStringLiteral("1"), 0);
    mix.insert(QStringLiteral("2"), 0);
    mix.insert(QStringLiteral("3"), resolved);
    mix.insert(QStringLiteral("4"), 0);
    obj.insert(QStringLiteral("tier_mix"), mix);
    return QString::fromUtf8(QJsonDocument(obj).toJson(QJsonDocument::Compact));
}

} // namespace

class TestM15Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    void albumResetHidesPreviousContent() {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createView(harness, host, QStringLiteral("AlbumView"));
        QVERIFY(view != nullptr);

        QVariantMap hintA;
        hintA.insert(QStringLiteral("title"), QStringLiteral("Album A"));
        QMetaObject::invokeMethod(view, "loadAlbum", Q_ARG(QVariant, QStringLiteral("rg-a")), Q_ARG(QVariant, hintA));
        const QString idA = bridge.lastRequestIdFor(QStringLiteral("catalog.album"));
        QVERIFY(!idA.isEmpty());
        bridge.reply(idA, QStringLiteral("catalog.album"), albumReply(QStringLiteral("Album A"), QStringLiteral("Artist A"), QStringLiteral("Track A")));
        QTest::qWait(30);
        QVERIFY(containsText(view, QStringLiteral("Album A")));
        QVERIFY(view->property("loaded").toBool());

        QVariantMap hintB;
        hintB.insert(QStringLiteral("title"), QStringLiteral("Album B"));
        QMetaObject::invokeMethod(view, "loadAlbum", Q_ARG(QVariant, QStringLiteral("rg-b")), Q_ARG(QVariant, hintB));
        QTest::qWait(10);
        QVERIFY(!containsText(view, QStringLiteral("Album A")));
        QVERIFY(!containsText(view, QStringLiteral("Artist A")));
        QVERIFY(!containsText(view, QStringLiteral("Track A")));
        QVERIFY(containsText(view, QStringLiteral("Album B"))); // hint
        QVERIFY(!view->property("loaded").toBool());
        QVERIFY(findFirst(view, QStringLiteral("albumHeaderSkeleton")) != nullptr);
        QVERIFY(findFirst(view, QStringLiteral("albumHeaderSkeleton"))->property("visible").toBool());
        QQuickItem* save = findFirst(view, QStringLiteral("albumSaveButton"));
        QVERIFY(save != nullptr);
        QVERIFY(!save->property("enabled").toBool());

        // A late response for the old album must not repaint.
        bridge.reply(idA, QStringLiteral("catalog.album"), albumReply(QStringLiteral("Album A"), QStringLiteral("Artist A"), QStringLiteral("Track A")));
        QTest::qWait(10);
        QVERIFY(!containsText(view, QStringLiteral("Album A")));

        const QString idB = bridge.lastRequestIdFor(QStringLiteral("catalog.album"));
        QVERIFY(idB != idA);
        bridge.reply(idB, QStringLiteral("catalog.album"), albumReply(QStringLiteral("Album B"), QStringLiteral("Artist B"), QStringLiteral("Track B")));
        QTest::qWait(30);
        QVERIFY(containsText(view, QStringLiteral("Album B")));
        QVERIFY(containsText(view, QStringLiteral("Track B")));
        QVERIFY(view->property("loaded").toBool());
        QVERIFY(view->property("isSaved").toBool());
        QQuickItem* savedButton = findFirst(view, QStringLiteral("albumSaveButton"));
        QVERIFY(savedButton != nullptr);
        QVERIFY(savedButton->property("enabled").toBool());
        QVERIFY(savedButton->property("text").toString().contains(QStringLiteral("Favorited")));

        // Warmup starts after data; resolve-only state pill accepts events.
        const StubCoreBridge::Call* warmCall = bridge.lastCallFor(QStringLiteral("album.warmup"));
        QVERIFY(warmCall != nullptr);
        const QString token = warmCall->params.value(QStringLiteral("client_token")).toString();
        QVERIFY(!token.isEmpty());
        bridge.emitCoreEvent(QStringLiteral("album.warmup"), warmupEventJson(token, QStringLiteral("ready"), 1, 1, 1));
        QTest::qWait(10);
        QVERIFY(containsText(view, QStringLiteral("Album sources ready")));

        QMetaObject::invokeMethod(view, "leaveView");
        QTest::qWait(10);
        const StubCoreBridge::Call* cancelCall = bridge.lastCallFor(QStringLiteral("album.warmup.cancel"));
        QVERIFY(cancelCall != nullptr);
        QCOMPARE(cancelCall->params.value(QStringLiteral("client_token")).toString(), token);
        verifyNoWarnings(harness.warnings);
    }

    void artistResetHidesPreviousContent() {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createView(harness, host, QStringLiteral("ArtistView"));
        QVERIFY(view != nullptr);

        QVariantMap hintA;
        hintA.insert(QStringLiteral("title"), QStringLiteral("Artist A"));
        QMetaObject::invokeMethod(view, "loadArtist", Q_ARG(QVariant, QStringLiteral("artist-a")), Q_ARG(QVariant, hintA));
        const QString idA = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
        bridge.reply(idA, QStringLiteral("catalog.artist"), artistReply(QStringLiteral("Artist A")));
        QTest::qWait(30);
        QVERIFY(containsText(view, QStringLiteral("Artist A")));
        QVERIFY(view->property("loaded").toBool());
        QVERIFY(view->property("isFollowed").toBool());

        QVariantMap hintB;
        hintB.insert(QStringLiteral("title"), QStringLiteral("Artist B"));
        QMetaObject::invokeMethod(view, "loadArtist", Q_ARG(QVariant, QStringLiteral("artist-b")), Q_ARG(QVariant, hintB));
        QTest::qWait(10);
        QVERIFY(!containsText(view, QStringLiteral("Artist A")));
        QVERIFY(!containsText(view, QStringLiteral("Bio B")));
        QVERIFY(containsText(view, QStringLiteral("Artist B")));
        QVERIFY(!view->property("loaded").toBool());
        QVERIFY(findFirst(view, QStringLiteral("artistHeaderSkeleton")) != nullptr);
        QVERIFY(findFirst(view, QStringLiteral("artistHeaderSkeleton"))->property("visible").toBool());
        QQuickItem* follow = findFirst(view, QStringLiteral("artistFollowButton"));
        QVERIFY(follow != nullptr);
        QVERIFY(!follow->property("enabled").toBool());

        bridge.reply(idA, QStringLiteral("catalog.artist"), artistReply(QStringLiteral("Artist A")));
        QTest::qWait(10);
        QVERIFY(!containsText(view, QStringLiteral("Artist A")));

        const QString idB = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
        bridge.reply(idB, QStringLiteral("catalog.artist"), artistReply(QStringLiteral("Artist B")));
        QTest::qWait(30);
        QVERIFY(containsText(view, QStringLiteral("Artist B")));
        QVERIFY(view->property("isFollowed").toBool());
        verifyNoWarnings(harness.warnings);
    }

    void sourcesPanelShowsWarmupOnlyForTargetAlbum() {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        QVariantMap current;
        current.insert(QStringLiteral("title"), QStringLiteral("Track B"));
        current.insert(QStringLiteral("album_mbid"), QStringLiteral("rg-b"));
        ctrl.currentTrack = current;
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createView(harness, host, QStringLiteral("SourcesPanel"));
        QVERIFY(view != nullptr);
        QVariantMap warmup;
        warmup.insert(QStringLiteral("album_mbid"), QStringLiteral("rg-b"));
        warmup.insert(QStringLiteral("state"), QStringLiteral("ready"));
        warmup.insert(QStringLiteral("target_tracks"), 3);
        warmup.insert(QStringLiteral("ready_tracks"), 3);
        warmup.insert(QStringLiteral("resolved_tracks"), 3);
        view->setProperty("albumWarmup", warmup);
        QTest::qWait(20);
        QQuickItem* chip = findFirst(view, QStringLiteral("albumWarmupChip"));
        QVERIFY(chip != nullptr);
        QVERIFY(chip->property("visible").toBool());
        QVERIFY(containsText(view, QStringLiteral("Album sources ready")));

        QVariantMap other;
        other.insert(QStringLiteral("album_mbid"), QStringLiteral("rg-other"));
        other.insert(QStringLiteral("state"), QStringLiteral("ready"));
        other.insert(QStringLiteral("target_tracks"), 3);
        other.insert(QStringLiteral("ready_tracks"), 3);
        other.insert(QStringLiteral("resolved_tracks"), 3);
        view->setProperty("albumWarmup", other);
        QTest::qWait(10);
        QVERIFY(!chip->property("visible").toBool());
        verifyNoWarnings(harness.warnings);
    }

    void settingsWarmOnAlbumViewToggleSavesAndHasHelp() {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createView(harness, host, QStringLiteral("SettingsView"));
        QVERIFY(view != nullptr);
        QTest::qWait(50);
        QQuickItem* toggle = findFirst(view, QStringLiteral("warmOnAlbumViewToggle"));
        QVERIFY(toggle != nullptr);
        QCOMPARE(toggle->property("checked").toBool(), false);
        QVERIFY(QMetaObject::invokeMethod(toggle, "click"));
        QTest::qWait(20);
        const StubCoreBridge::Call* save = bridge.lastCallFor(QStringLiteral("settings.update"));
        QVERIFY(save != nullptr);
        const QVariantMap playback = save->params.value(QStringLiteral("playback")).toMap();
        QVERIFY(playback.contains(QStringLiteral("warm_on_album_view")));
        QCOMPARE(playback.value(QStringLiteral("warm_on_album_view")).toBool(), true);
        bool helpFound = false;
        for (QQuickItem* caption : findItems(view, QStringLiteral("settingsHelpText"))) {
            if (caption->property("helpKey").toString() == QStringLiteral("playback.warm_on_album_view")) {
                helpFound = true;
            }
        }
        QVERIFY(helpFound);
        verifyNoWarnings(harness.warnings);
    }

    void searchClearsOldResultsImmediately() {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        harness.expose(&bridge, &ctrl);
        Host host;
        QVERIFY(host.ready());
        QQuickItem* view = createView(harness, host, QStringLiteral("SearchView"));
        QVERIFY(view != nullptr);

        QMetaObject::invokeMethod(view, "runSearch", Q_ARG(QVariant, QStringLiteral("alpha")), Q_ARG(QVariant, QStringLiteral("")));
        const QString first = bridge.lastRequestIdFor(QStringLiteral("catalog.search"));
        QVariantMap data;
        data.insert(QStringLiteral("tracks"), QVariantList{QVariantMap{{QStringLiteral("recording_mbid"), QStringLiteral("rec-alpha")}, {QStringLiteral("title"), QStringLiteral("Alpha Track")}}});
        bridge.reply(first, QStringLiteral("catalog.search"), data);
        QTest::qWait(30);
        QVERIFY(containsText(view, QStringLiteral("Alpha Track")));

        QMetaObject::invokeMethod(view, "runSearch", Q_ARG(QVariant, QStringLiteral("beta")), Q_ARG(QVariant, QStringLiteral("")));
        QTest::qWait(10);
        QVERIFY(!containsText(view, QStringLiteral("Alpha Track")));
        const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("catalog.search"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("query")).toString(), QStringLiteral("beta"));
        verifyNoWarnings(harness.warnings);
    }
};

QTEST_MAIN(TestM15Ui)
#include "test_m15_ui.moc"
