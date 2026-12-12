// UI Milestone 77 offscreen tests: the artist page keeps the catalog's popular
// track order, deduplicates, shows the first ten and reveals ten more per click.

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

QQuickItem* findByName(QObject* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    for (QQuickItem* item : root->findChildren<QQuickItem*>()) {
        if (item->objectName() == name) return item;
    }
    return nullptr;
}

QVariantList popularFixture(int count, bool duplicateSecond = false)
{
    QVariantList out;
    for (int i = 0; i < count; ++i) {
        const int rank = i + 1;
        out.append(QVariantMap{
            {QStringLiteral("recording_mbid"), duplicateSecond && i == 1 ? QStringLiteral("rec-1") : QStringLiteral("rec-%1").arg(rank)},
            {QStringLiteral("title"), QStringLiteral("Song %1").arg(rank)},
            {QStringLiteral("artist_name"), QStringLiteral("Artist")},
            {QStringLiteral("duration_ms"), 180000 + i},
            {QStringLiteral("availability_tier"), QStringLiteral("unknown")},
        });
    }
    return out;
}

std::unique_ptr<QQuickItem> createArtistView(Harness& harness, Host& host)
{
    auto component = harness.comp(QStringLiteral("ArtistView"));
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << component->errorString();
        return nullptr;
    }
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    if (view) {
        view->setParentItem(host.window.contentItem());
        view->setSize(QSizeF(1000, 760));
    }
    return view;
}

void replyArtist(StubCoreBridge& bridge, QQuickItem* view, const QVariantList& popular)
{
    QVERIFY(QMetaObject::invokeMethod(view, "loadArtist",
        Q_ARG(QVariant, QVariant(QStringLiteral("artist-m77"))),
        Q_ARG(QVariant, QVariant())));
    const QString requestId = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
    QVERIFY(!requestId.isEmpty());
    bridge.reply(requestId, QStringLiteral("catalog.artist"), QVariantMap{
        {QStringLiteral("mbid"), QStringLiteral("artist-m77")},
        {QStringLiteral("name"), QStringLiteral("Artist")},
        {QStringLiteral("popular_tracks"), popular},
    });
    QTest::qWait(40);
}

} // namespace

class TestM77Ui : public QObject {
    Q_OBJECT

private slots:
    void artistTopTracksRanking();
    void topTracksBatchExpansion();
    void emptyPopularityDataExplained();
};

void TestM77Ui::artistTopTracksRanking()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());
    auto view = createArtistView(harness, host);
    QVERIFY(view != nullptr);
    replyArtist(bridge, view.get(), popularFixture(25, true));

    const QVariantList all = view->property("popularTracksAll").toList();
    QCOMPARE(all.size(), 24); // duplicate recording removed, catalog order kept
    QCOMPARE(view->property("popularVisibleCount").toInt(), 10);
    QCOMPARE(all.first().toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Song 1"));
    QCOMPARE(all.at(1).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Song 3"));
    QQuickItem* count = findByName(view.get(), QStringLiteral("artistPopularCountLabel"));
    QVERIFY(count != nullptr);
    QVERIFY(count->property("text").toString().contains(QStringLiteral("24")));
}

void TestM77Ui::topTracksBatchExpansion()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());
    auto view = createArtistView(harness, host);
    QVERIFY(view != nullptr);
    replyArtist(bridge, view.get(), popularFixture(25));

    QObject* model = view->findChild<QObject*>(QStringLiteral("artistPopularModel"));
    QVERIFY(model != nullptr);
    QCOMPARE(model->property("count").toInt(), 10);
    QCOMPARE(view->property("popularHasMore").toBool(), true);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "showMorePopular"));
    QCOMPARE(model->property("count").toInt(), 20);
    QVERIFY(QMetaObject::invokeMethod(view.get(), "showMorePopular"));
    QCOMPARE(model->property("count").toInt(), 25);
    QCOMPARE(view->property("popularHasMore").toBool(), false);

    QQuickItem* showMore = findByName(view.get(), QStringLiteral("artistPopularShowMore"));
    QVERIFY(showMore != nullptr);
    QVERIFY(!showMore->isVisible());
}

void TestM77Ui::emptyPopularityDataExplained()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());
    auto view = createArtistView(harness, host);
    QVERIFY(view != nullptr);
    replyArtist(bridge, view.get(), {});

    QCOMPARE(view->property("popularEmpty").toBool(), true);
    QQuickItem* empty = findByName(view.get(), QStringLiteral("artistPopularEmpty"));
    QVERIFY(empty != nullptr);
    QVERIFY(empty->isVisible());
    QVERIFY(!empty->property("text").toString().isEmpty());
}

QTEST_MAIN(TestM77Ui)
#include "test_m77_ui.moc"
