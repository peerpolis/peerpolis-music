// UI Milestone 90 offscreen tests: clicking the player-bar artwork of the
// playing track opens that track's album on both bar layouts, while tracks
// without a catalog album degrade honestly (compact falls back to the Now
// Playing sheet; wide stays inert).
#include "test_keyboard_harness.h"

#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>
#include <memory>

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
        window.resize(1280, 760);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

void clickCenter(QQuickWindow* window, QQuickItem* item)
{
    const QPointF center = item->mapToScene(QPointF(item->width() / 2.0, item->height() / 2.0));
    QTest::mouseClick(window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
}

} // namespace

class TestM90Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void artworkClickEmitsOpenAlbum();
    void artworkWithoutAlbumMbidFallsBackToSheet();
};

void TestM90Ui::artworkClickEmitsOpenAlbum()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    ctrl.hasCurrentTrack = true;
    ctrl.currentTrack = m16::makeTrack(1);

    Host host;
    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> bar(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(bar != nullptr);
    bar->setParentItem(host.window.contentItem());
    bar->setSize(QSizeF(1280, 220));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QSignalSpy openAlbumSpy(bar.get(), SIGNAL(openAlbum(QString, QVariant)));
    QSignalSpy expandSpy(bar.get(), SIGNAL(expandNowPlaying()));

    // Wide layout first (compactLayout defaults to false).
    QQuickItem* wideArt = findByName(bar.get(), QStringLiteral("playerBarArtworkWide"));
    QVERIFY2(wideArt != nullptr, "playerBarArtworkWide MouseArea missing");
    QVERIFY(wideArt->isVisible());
    QVERIFY(wideArt->property("enabled").toBool());
    clickCenter(&host.window, wideArt);
    QTest::qWait(20);
    QCOMPARE(openAlbumSpy.count(), 1);
    QCOMPARE(openAlbumSpy.first().at(0).toString(), QStringLiteral("alb-1"));
    const QVariantMap wideHint = openAlbumSpy.first().at(1).toMap();
    QCOMPARE(wideHint.value(QStringLiteral("title")).toString(), QStringLiteral("Discovery"));
    QCOMPARE(wideHint.value(QStringLiteral("artist_name")).toString(), QStringLiteral("Daft Punk"));
    QCOMPARE(wideHint.value(QStringLiteral("artist_mbid")).toString(), QStringLiteral("art-1"));
    QCOMPARE(expandSpy.count(), 0);

    // Compact layout: the mini artwork must emit the same navigation.
    openAlbumSpy.clear();
    bar->setProperty("compactLayout", true);
    QTest::qWait(30);
    QQuickItem* compactArt = findByName(bar.get(), QStringLiteral("playerBarArtworkCompact"));
    QVERIFY2(compactArt != nullptr, "playerBarArtworkCompact MouseArea missing");
    QVERIFY(compactArt->isVisible());
    QVERIFY(compactArt->property("enabled").toBool());
    clickCenter(&host.window, compactArt);
    QTest::qWait(20);
    QCOMPARE(openAlbumSpy.count(), 1);
    QCOMPARE(openAlbumSpy.first().at(0).toString(), QStringLiteral("alb-1"));
    const QVariantMap compactHint = openAlbumSpy.first().at(1).toMap();
    QCOMPARE(compactHint.value(QStringLiteral("title")).toString(), QStringLiteral("Discovery"));
    QCOMPARE(compactHint.value(QStringLiteral("artist_name")).toString(), QStringLiteral("Daft Punk"));
    QCOMPARE(compactHint.value(QStringLiteral("artist_mbid")).toString(), QStringLiteral("art-1"));
    QCOMPARE(expandSpy.count(), 0);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM90Ui::artworkWithoutAlbumMbidFallsBackToSheet()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    ctrl.hasCurrentTrack = true;
    ctrl.currentTrack = m16::makeTrack(2, QString(), QStringLiteral("Local Session"));

    Host host;
    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> bar(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(bar != nullptr);
    bar->setParentItem(host.window.contentItem());
    bar->setSize(QSizeF(1280, 220));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QSignalSpy openAlbumSpy(bar.get(), SIGNAL(openAlbum(QString, QVariant)));
    QSignalSpy expandSpy(bar.get(), SIGNAL(expandNowPlaying()));

    // Compact layout: a disabled artwork MouseArea lets the press fall through
    // to the background info-region MouseArea, opening the Now Playing sheet.
    bar->setProperty("compactLayout", true);
    QTest::qWait(30);
    QQuickItem* compactArt = findByName(bar.get(), QStringLiteral("playerBarArtworkCompact"));
    QVERIFY(compactArt != nullptr);
    QVERIFY(compactArt->isVisible());
    QVERIFY(!compactArt->property("enabled").toBool());
    clickCenter(&host.window, compactArt);
    QTest::qWait(20);
    QCOMPARE(expandSpy.count(), 1);
    QCOMPARE(openAlbumSpy.count(), 0);

    // Wide layout: the artwork is inert exactly like the disabled title link.
    bar->setProperty("compactLayout", false);
    QTest::qWait(30);
    QQuickItem* wideArt = findByName(bar.get(), QStringLiteral("playerBarArtworkWide"));
    QVERIFY(wideArt != nullptr);
    QVERIFY(wideArt->isVisible());
    QVERIFY(!wideArt->property("enabled").toBool());

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM90Ui)
#include "test_m90_ui.moc"
