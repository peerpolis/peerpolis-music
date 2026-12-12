// UI Milestone 73 offscreen tests: readable discography album rows, precise
// album-row hit targets (artist link only over the name) and immediate action
// feedback for asynchronous buttons.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickWindow>
#include <QFile>
#include <QQmlExpression>
#include <QSignalSpy>
#include <QtTest/QtTest>

#include <cmath>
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

QQuickItem* findByName(QObject* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    const auto items = root->findChildren<QQuickItem*>();
    for (QQuickItem* item : items) {
        if (item->objectName() == name) return item;
    }
    return nullptr;
}

double channelLuminance(double c)
{
    return c <= 0.03928 ? c / 12.92 : std::pow((c + 0.055) / 1.055, 2.4);
}

double contrastRatio(const QColor& a, const QColor& b)
{
    const double la = 0.2126 * channelLuminance(a.redF()) + 0.7152 * channelLuminance(a.greenF())
        + 0.0722 * channelLuminance(a.blueF());
    const double lb = 0.2126 * channelLuminance(b.redF()) + 0.7152 * channelLuminance(b.greenF())
        + 0.0722 * channelLuminance(b.blueF());
    const double hi = std::max(la, lb);
    const double lo = std::min(la, lb);
    return (hi + 0.05) / (lo + 0.05);
}

} // namespace

class TestM73Ui : public QObject {
    Q_OBJECT

private slots:
    void albumListContrast();
    void albumRowHitTargets();
    void actionButtonFeedback();
};

void TestM73Ui::albumListContrast()
{
    // The regression was an undefined token (Theme.bgBase) leaving the expanded
    // discography rows white. Guard the source and the theme pair that replaced
    // it: row surface vs primary text must clear WCAG AA.
    QFile transfers(QStringLiteral(QT_TESTCASE_SOURCEDIR "/../qml/views/TransfersView.qml"));
    QVERIFY(transfers.open(QIODevice::ReadOnly));
    const QString source = QString::fromUtf8(transfers.readAll());
    QVERIFY(!source.contains(QStringLiteral("Theme.bgBase")));
    QVERIFY(source.contains(QStringLiteral("objectName: \"discographyAlbumRow\"")));

    Harness harness;
    QQmlComponent themeComponent(&harness.engine);
    themeComponent.setData(
        "import QtQuick\n"
        "import PeerPolis.Music\n"
        "QtObject { property color bg: Theme.bgSurface; property color fg: Theme.textPrimary }",
        QUrl());
    QVERIFY2(themeComponent.status() == QQmlComponent::Ready, qPrintable(themeComponent.errorString()));
    std::unique_ptr<QObject> theme(themeComponent.create(harness.engine.rootContext()));
    QVERIFY(theme != nullptr);
    const QColor background = theme->property("bg").value<QColor>();
    const QColor foreground = theme->property("fg").value<QColor>();
    QVERIFY2(contrastRatio(background, foreground) >= 4.5,
             qPrintable(QStringLiteral("contrast %1 for %2 on %3")
                            .arg(contrastRatio(background, foreground))
                            .arg(foreground.name(), background.name())));
    QVERIFY(background != QColor(Qt::white));
}

void TestM73Ui::albumRowHitTargets()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* row = createItem(harness, host, QStringLiteral("TrackRow"));
    QVERIFY(row != nullptr);
    row->setProperty("title", QStringLiteral("Everything In Its Right Place"));
    row->setProperty("artistName", QStringLiteral("Radiohead"));
    row->setProperty("artistMbid", QStringLiteral("artist-m73"));
    row->setProperty("showAlbum", false);
    row->setSize(QSizeF(680, 56));
    QTest::qWait(30);

    QSignalSpy clicked(row, SIGNAL(clicked()));
    QSignalSpy artistClicked(row, SIGNAL(artistClicked()));

    // The lower-right part of the row is not the artist name: it must play.
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier,
                      row->mapToScene(QPointF(row->width() * 0.9, row->height() * 0.85)).toPoint());
    QTRY_COMPARE(clicked.count(), 1);
    QCOMPARE(artistClicked.count(), 0);

    // Only the artist name itself opens the artist.
    QQuickItem* link = findByName(row, QStringLiteral("trackArtistLink"));
    QVERIFY(link != nullptr);
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier,
                      link->mapToScene(QPointF(link->width() / 2, link->height() / 2)).toPoint());
    QTRY_COMPARE(artistClicked.count(), 1);
}

void TestM73Ui::actionButtonFeedback()
{
    Harness harness;
    Host host;
    QVERIFY(host.ready());

    QQuickItem* button = createItem(harness, host, QStringLiteral("RadioActionButton"));
    QVERIFY(button != nullptr);
    QSignalSpy requested(button, SIGNAL(radioRequested()));

    QCOMPARE(button->property("text").toString(), QStringLiteral("◉ Start Radio"));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier,
                      button->mapToScene(QPointF(button->width() / 2, button->height() / 2)).toPoint());
    QTRY_COMPARE(requested.count(), 1);
    QCOMPARE(button->property("busy").toBool(), true);
    QCOMPARE(button->property("enabled").toBool(), false);
    QVERIFY(button->property("text").toString().contains(QStringLiteral("Starting")));
}

QTEST_MAIN(TestM73Ui)
#include "test_m73_ui.moc"
