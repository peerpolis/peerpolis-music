// UI Milestone 87 offscreen tests: the bundled Material Symbols Rounded font
// is registered through the module qrc, the frozen codepoint map resolves,
// and the map and the font binary can never drift apart silently.
#include "test_keyboard_harness.h"

#include <QFile>
#include <QFont>
#include <QFontDatabase>
#include <QQmlComponent>
#include <QQuickItem>
#include <QQuickWindow>
#include <QRawFont>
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

} // namespace

class TestM87Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void fontReadyAndFamilyExposed();
    void mapAndFontStayInLockstep();
    void iconRendersGlyphAndFallsBackToName();
    void speedAndSleepButtonsDriveController();
};

void TestM87Ui::fontReadyAndFamilyExposed()
{
    m16::Harness harness;

    // Touching the singleton instantiates its FontLoader; a missing qrc
    // entry or an unreadable font leaves `ready` false and fails here.
    QObject* iconFont = harness.singleton(QStringLiteral("IconFont"));
    QVERIFY2(iconFont != nullptr, "IconFont singleton missing from the module");
    QTRY_COMPARE(iconFont->property("ready").toBool(), true);
    const QString family = iconFont->property("family").toString();
    QVERIFY2(!family.isEmpty(), "FontLoader ready but family name is empty");
    QVERIFY(QFontDatabase::families().contains(family));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM87Ui::mapAndFontStayInLockstep()
{
    m16::Harness harness;
    QObject* iconFont = harness.singleton(QStringLiteral("IconFont"));
    QVERIFY(iconFont != nullptr);
    QTRY_COMPARE(iconFont->property("ready").toBool(), true);

    QObject* codepoints = harness.singleton(QStringLiteral("MaterialCodepoints"));
    QVERIFY(codepoints != nullptr);
    const QVariantMap map = codepoints->property("map").toMap();
    QVERIFY2(map.size() >= 40, qPrintable(QStringLiteral("map entries: %1").arg(map.size())));

    // The bundled font is a subset generated from this map
    // (scripts/regen-icon-font.sh). A name without a glyph means someone
    // edited the map without regenerating the font.
    QFile fontFile(QStringLiteral(":/qt/qml/PeerPolis/Music/ui/qml/theme/fonts/MaterialSymbolsRounded.ttf"));
    QVERIFY2(fontFile.open(QIODevice::ReadOnly),
             qPrintable(QStringLiteral("bundled font missing from the module qrc: %1").arg(fontFile.errorString())));
    QRawFont raw(fontFile.readAll(), 20.0);
    QVERIFY(raw.isValid());
    QStringList missing;
    for (auto it = map.constBegin(); it != map.constEnd(); ++it) {
        const QString glyph = it.value().toString();
        const QVector<quint32> indexes = raw.glyphIndexesForString(glyph);
        if (indexes.isEmpty() || indexes.first() == 0) {
            missing.append(QStringLiteral("%1 (U+%2)")
                               .arg(it.key(),
                                    QString::number(glyph.isEmpty() ? 0 : glyph.at(0).unicode(), 16)));
        }
    }
    QVERIFY2(missing.isEmpty(),
             qPrintable(QStringLiteral("mapped names without a bundled glyph (regenerate the font "
                                       "via scripts/regen-icon-font.sh):\n%1")
                            .arg(missing.join(QStringLiteral("\n")))));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM87Ui::iconRendersGlyphAndFallsBackToName()
{
    m16::Harness harness;
    QObject* iconFont = harness.singleton(QStringLiteral("IconFont"));
    QVERIFY(iconFont != nullptr);
    QTRY_COMPARE(iconFont->property("ready").toBool(), true);
    QObject* codepoints = harness.singleton(QStringLiteral("MaterialCodepoints"));
    QVERIFY(codepoints != nullptr);
    const QVariantMap map = codepoints->property("map").toMap();

    auto component = harness.comp(QStringLiteral("Icon"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));

    // A known name renders the mapped codepoint glyph, never the name.
    std::unique_ptr<QQuickItem> icon(
        qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(icon != nullptr);
    icon->setProperty("name", QStringLiteral("play_arrow"));
    icon->setProperty("size", 20);
    QTest::qWait(30);
    QCOMPARE(icon->property("text").toString(), map.value(QStringLiteral("play_arrow")).toString());

    // Unknown name: the readable name string renders (honest fallback) and
    // IconFont records it once so the warning never floods the log.
    icon->setProperty("name", QStringLiteral("not_a_real_icon"));
    QTest::qWait(30);
    QCOMPARE(icon->property("text").toString(), QStringLiteral("not_a_real_icon"));
    const QVariantMap warned = iconFont->property("warnedNames").toMap();
    QVERIFY2(warned.contains(QStringLiteral("not_a_real_icon")),
             "unknown icon name must be reported once via IconFont.warnOnce");
}

// UI M87 case B: the sleep/speed icon buttons open real menus, and the full
// keyboard path (arrow keys + Enter) drives the audio controller with the
// same contract the old selectors had.
void TestM87Ui::speedAndSleepButtonsDriveController()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> bar(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(bar != nullptr);
    bar->setParentItem(host.window.contentItem());
    bar->setSize(QSizeF(1280, 220));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QQuickItem* speedButton = findByName(bar.get(), QStringLiteral("playerSpeedButton"));
    QQuickItem* sleepButton = findByName(bar.get(), QStringLiteral("playerSleepTimerButton"));
    QVERIFY(speedButton != nullptr);
    QVERIFY(sleepButton != nullptr);
    QObject* speedMenu = bar->findChild<QObject*>(QStringLiteral("playerSpeedMenu"));
    QObject* sleepMenu = bar->findChild<QObject*>(QStringLiteral("playerSleepTimerMenu"));
    QVERIFY(speedMenu != nullptr);
    QVERIFY(sleepMenu != nullptr);

    // Clicking the button opens the popup menu with keyboard control.
    QVERIFY(QMetaObject::invokeMethod(speedButton, "click"));
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QQuickItem* menuContent = qvariant_cast<QQuickItem*>(speedMenu->property("contentItem"));
    QVERIFY(menuContent != nullptr);
    QQuickWindow* menuWindow = nullptr;
    QTRY_VERIFY((menuWindow = menuContent->window()) != nullptr);

    // Full keyboard path: Down highlights item 0, another Down item 1
    // (0.75x), Enter triggers it and closes the menu.
    QTest::keyClick(menuWindow, Qt::Key_Down);
    QTest::keyClick(menuWindow, Qt::Key_Down);
    QTest::keyClick(menuWindow, Qt::Key_Return);
    QTRY_VERIFY(!speedMenu->property("opened").toBool());
    QCOMPARE(ctrl.userSpeedCalls, 1);
    QCOMPARE(ctrl.playbackSpeed, 0.75);

    // External state (persisted preference restored by the core) checks the
    // matching menu item.
    ctrl.setPlaybackSpeed(1.5);
    QVERIFY(QMetaObject::invokeMethod(speedButton, "click"));
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QObject* checkedItem = speedMenu->findChild<QObject*>(QStringLiteral("playerSpeedItem_4"));
    QVERIFY(checkedItem != nullptr);
    QCOMPARE(checkedItem->property("checked").toBool(), true);
    QTest::keyClick(menuWindow, Qt::Key_Escape);
    QTRY_VERIFY(!speedMenu->property("opened").toBool());

    // Sleep timer: four Downs land on "30 min" (index 3), Enter starts the
    // deadline timer.
    QVERIFY(QMetaObject::invokeMethod(sleepButton, "click"));
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    for (int i = 0; i < 4; ++i) QTest::keyClick(menuWindow, Qt::Key_Down);
    QTest::keyClick(menuWindow, Qt::Key_Return);
    QTRY_VERIFY(!sleepMenu->property("opened").toBool());
    QCOMPARE(ctrl.startSleepTimerCalls, 1);
    QCOMPARE(ctrl.sleepTimerMinutes, 30);

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM87Ui)
#include "test_m87_ui.moc"
