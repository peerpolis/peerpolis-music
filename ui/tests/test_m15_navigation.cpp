// UI Milestone 15 router-level offscreen test: route hints, album leave/cancel,
// and back/forward reset behavior through the real Main.qml.
#include "stub_core_bridge.h"

#include <QGuiApplication>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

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
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

QVariantMap albumData(const QString& title, const QString& artist, const QString& track) {
    QVariantMap t;
    t.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-nav"));
    t.insert(QStringLiteral("title"), track);
    t.insert(QStringLiteral("artist_name"), artist);
    t.insert(QStringLiteral("album_mbid"), QStringLiteral("rg-nav"));
    t.insert(QStringLiteral("album_title"), title);
    QVariantMap data;
    data.insert(QStringLiteral("release_group_mbid"), QStringLiteral("rg-nav"));
    data.insert(QStringLiteral("title"), title);
    data.insert(QStringLiteral("artist_name"), artist);
    data.insert(QStringLiteral("artist_mbid"), QStringLiteral("artist-nav"));
    data.insert(QStringLiteral("release_type"), QStringLiteral("Album"));
    data.insert(QStringLiteral("track_count"), 1);
    data.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    data.insert(QStringLiteral("tracks"), QVariantList{t});
    return data;
}

QVariantMap artistData(const QString& name) {
    QVariantMap data;
    data.insert(QStringLiteral("mbid"), QStringLiteral("artist-nav"));
    data.insert(QStringLiteral("name"), name);
    data.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    data.insert(QStringLiteral("popular_tracks"), QVariantList{});
    data.insert(QStringLiteral("albums"), QVariantList{});
    return data;
}

} // namespace

class TestM15Navigation : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void leavingAlbumInvalidatesPendingCatalog() {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        harness.engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), &bridge);
        harness.engine.rootContext()->setContextProperty(QStringLiteral("audioController"), &ctrl);
        QQmlComponent component(&harness.engine);
        component.loadFromModule(QStringLiteral("PeerPolis.Music"), QStringLiteral("Main"));
        QVERIFY2(component.status() == QQmlComponent::Ready, qPrintable(component.errorString()));
        std::unique_ptr<QObject> obj(component.create(harness.engine.rootContext()));
        auto* window = qobject_cast<QQuickWindow*>(obj.get());
        QVERIFY(window != nullptr);
        window->show();
        QVERIFY(QTest::qWaitForWindowExposed(window));
        QQuickItem* album = window->findChild<QQuickItem*>(QStringLiteral("albumView"));
        QVERIFY(album != nullptr);
        QVariantMap hint;
        hint.insert(QStringLiteral("title"), QStringLiteral("Album Stale"));
        QVariantMap params;
        params.insert(QStringLiteral("id"), QStringLiteral("rg-stale"));
        params.insert(QStringLiteral("hint"), hint);
        QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
                                          Q_ARG(QVariant, QStringLiteral("Album")), Q_ARG(QVariant, params)));
        QTest::qWait(20);
        const QString pending = bridge.lastRequestIdFor(QStringLiteral("catalog.album"));
        QVERIFY(!pending.isEmpty());
        QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
                                          Q_ARG(QVariant, QStringLiteral("Home")), Q_ARG(QVariant, QVariantMap{})));
        QTest::qWait(20);
        bridge.reply(pending, QStringLiteral("catalog.album"), albumData(QStringLiteral("Album Stale"), QStringLiteral("Artist"), QStringLiteral("Track")));
        QTest::qWait(20);
        QVERIFY(!album->property("loaded").toBool());
        QVERIFY(bridge.lastCallFor(QStringLiteral("album.warmup")) == nullptr);
        verifyNoWarnings(harness.warnings);
    }

    void routeHintsAndBackForwardReset() {
        StubCoreBridge bridge;
        StubAudioController ctrl;
        Harness harness;
        harness.engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), &bridge);
        harness.engine.rootContext()->setContextProperty(QStringLiteral("audioController"), &ctrl);
        QQmlComponent component(&harness.engine);
        component.loadFromModule(QStringLiteral("PeerPolis.Music"), QStringLiteral("Main"));
        QVERIFY2(component.status() == QQmlComponent::Ready, qPrintable(component.errorString()));
        std::unique_ptr<QObject> obj(component.create(harness.engine.rootContext()));
        QVERIFY(obj != nullptr);
        auto* window = qobject_cast<QQuickWindow*>(obj.get());
        QVERIFY(window != nullptr);
        window->show();
        QVERIFY(QTest::qWaitForWindowExposed(window));
        QQuickItem* album = window->findChild<QQuickItem*>(QStringLiteral("albumView"));
        QQuickItem* artist = window->findChild<QQuickItem*>(QStringLiteral("artistView"));
        QVERIFY(album != nullptr);
        QVERIFY(artist != nullptr);

        QVariantMap hint;
        hint.insert(QStringLiteral("title"), QStringLiteral("Album Nav"));
        QVariantMap params;
        params.insert(QStringLiteral("id"), QStringLiteral("rg-nav"));
        params.insert(QStringLiteral("hint"), hint);
        QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
                                          Q_ARG(QVariant, QStringLiteral("Album")), Q_ARG(QVariant, params)));
        QTest::qWait(20);
        QCOMPARE(album->property("albumTitle").toString(), QStringLiteral("Album Nav"));
        QVERIFY(!album->property("loaded").toBool());
        const QString albumReq = bridge.lastRequestIdFor(QStringLiteral("catalog.album"));
        QVERIFY(!albumReq.isEmpty());
        bridge.reply(albumReq, QStringLiteral("catalog.album"), albumData(QStringLiteral("Album Nav"), QStringLiteral("Artist Nav"), QStringLiteral("Track Nav")));
        QTest::qWait(30);
        QVERIFY(album->property("loaded").toBool());
        QVERIFY(album->property("albumTitle").toString() == QStringLiteral("Album Nav"));

        QVariantMap artistParams;
        artistParams.insert(QStringLiteral("id"), QStringLiteral("artist-nav"));
        QVERIFY(QMetaObject::invokeMethod(window, "navigateTo",
                                          Q_ARG(QVariant, QStringLiteral("Artist")), Q_ARG(QVariant, artistParams)));
        QTest::qWait(20);
        const QString artistReq = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
        bridge.reply(artistReq, QStringLiteral("catalog.artist"), artistData(QStringLiteral("Artist Nav")));
        QTest::qWait(30);
        QVERIFY(artist->property("loaded").toBool());

        // Back returns to the album with the stored hint immediately; the view
        // must not show the artist's data while the fresh album request is pending.
        QVERIFY(QMetaObject::invokeMethod(window, "goBack"));
        QTest::qWait(20);
        QCOMPARE(album->property("albumTitle").toString(), QStringLiteral("Album Nav"));
        QVERIFY(!album->property("loaded").toBool());
        const QString backReq = bridge.lastRequestIdFor(QStringLiteral("catalog.album"));
        QVERIFY(!backReq.isEmpty());
        bridge.reply(backReq, QStringLiteral("catalog.album"), albumData(QStringLiteral("Album Nav"), QStringLiteral("Artist Nav"), QStringLiteral("Track Nav")));
        QTest::qWait(30);
        QVERIFY(album->property("loaded").toBool());
        verifyNoWarnings(harness.warnings);
    }
};

QTEST_MAIN(TestM15Navigation)
#include "test_m15_navigation.moc"
