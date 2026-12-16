// UI Milestone 87 offscreen tests: the bundled Material Symbols Rounded font
// is registered through the module qrc, the frozen codepoint map resolves,
// and the map and the font binary can never drift apart silently.
#include "test_keyboard_harness.h"

#include <QDirIterator>
#include <QFile>
#include <QFileInfo>
#include <QFont>
#include <QFontDatabase>
#include <QPainterPath>
#include <QQmlComponent>
#include <QQuickItem>
#include <QQuickWindow>
#include <QRawFont>
#include <QRegularExpression>
#include <QSet>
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
    void filledVariantIsBundledAndLockstep();
    void iconRendersGlyphAndFallsBackToName();
    void speedAndSleepButtonsDriveController();
    void popupOpensAboveButton();
    void checkedMarkIsRightAlignedAndNeverOverlapsLabel();
    void collapsedButtonsRenderWithImplicitSize();
    void noUnsizedBareItemContentItem();
    void iconSourceSweep();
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

// UI M87.3: the filled (FILL=1) variant is bundled as its own family, in
// lockstep with the fillable name set, and Icon.filled selects it only for
// those names.
void TestM87Ui::filledVariantIsBundledAndLockstep()
{
    m16::Harness harness;
    QObject* iconFont = harness.singleton(QStringLiteral("IconFont"));
    QVERIFY(iconFont != nullptr);
    QTRY_COMPARE(iconFont->property("ready").toBool(), true);
    QTRY_COMPARE(iconFont->property("filledReady").toBool(), true);
    const QString family = iconFont->property("family").toString();
    const QString filledFamily = iconFont->property("filledFamily").toString();
    QVERIFY2(!filledFamily.isEmpty(), "filled FontLoader ready but family name is empty");
    QVERIFY2(filledFamily != family, "filled family must be distinct from the unfilled family");
    QVERIFY(QFontDatabase::families().contains(filledFamily));

    QObject* codepoints = harness.singleton(QStringLiteral("MaterialCodepoints"));
    QVERIFY(codepoints != nullptr);
    const QVariantMap map = codepoints->property("map").toMap();
    const QVariantMap fillable = codepoints->property("fillable").toMap();
    QVERIFY2(fillable.size() >= 2, qPrintable(QStringLiteral("fillable entries: %1").arg(fillable.size())));
    QVERIFY(fillable.contains(QStringLiteral("favorite")));
    QVERIFY(fillable.contains(QStringLiteral("star")));

    // Both fonts come from the module qrc; each fillable name has a glyph
    // in the filled subset and its outline differs from the unfilled form.
    QFile unfilledFile(QStringLiteral(":/qt/qml/PeerPolis/Music/ui/qml/theme/fonts/MaterialSymbolsRounded.ttf"));
    QVERIFY2(unfilledFile.open(QIODevice::ReadOnly), qPrintable(unfilledFile.errorString()));
    QRawFont rawUnfilled(unfilledFile.readAll(), 20.0);
    QVERIFY(rawUnfilled.isValid());
    QFile filledFile(QStringLiteral(":/qt/qml/PeerPolis/Music/ui/qml/theme/fonts/MaterialSymbolsRoundedFilled.ttf"));
    QVERIFY2(filledFile.open(QIODevice::ReadOnly),
             qPrintable(QStringLiteral("filled font missing from the module qrc: %1").arg(filledFile.errorString())));
    QRawFont rawFilled(filledFile.readAll(), 20.0);
    QVERIFY(rawFilled.isValid());

    QStringList failures;
    for (auto it = fillable.constBegin(); it != fillable.constEnd(); ++it) {
        const QString name = it.key();
        if (!map.contains(name)) {
            failures.append(QStringLiteral("%1: fillable name missing from the codepoint map").arg(name));
            continue;
        }
        const QString glyph = map.value(name).toString();
        const QVector<quint32> unfilledIndexes = rawUnfilled.glyphIndexesForString(glyph);
        const QVector<quint32> filledIndexes = rawFilled.glyphIndexesForString(glyph);
        if (unfilledIndexes.isEmpty() || unfilledIndexes.first() == 0) {
            failures.append(QStringLiteral("%1: no glyph in the unfilled font").arg(name));
            continue;
        }
        if (filledIndexes.isEmpty() || filledIndexes.first() == 0) {
            failures.append(QStringLiteral("%1: no glyph in the filled font (regenerate via scripts/regen-icon-font.sh)").arg(name));
            continue;
        }
        const QPainterPath unfilledPath = rawUnfilled.pathForGlyph(unfilledIndexes.first());
        const QPainterPath filledPath = rawFilled.pathForGlyph(filledIndexes.first());
        if (unfilledPath.elementCount() == 0 || filledPath.elementCount() == 0) {
            failures.append(QStringLiteral("%1: empty glyph outline").arg(name));
            continue;
        }
        if (unfilledPath == filledPath) {
            failures.append(QStringLiteral("%1: filled outline is identical to the unfilled form").arg(name));
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));

    // Icon.filled selects the filled family only for fillable names and
    // falls back to the unfilled family otherwise.
    auto component = harness.comp(QStringLiteral("Icon"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> icon(
        qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(icon != nullptr);
    auto familyOf = [&]() { return icon->property("font").value<QFont>().family(); };
    icon->setProperty("name", QStringLiteral("favorite"));
    QTest::qWait(10);
    QCOMPARE(familyOf(), family);
    icon->setProperty("filled", true);
    QTest::qWait(10);
    QCOMPARE(familyOf(), filledFamily);
    QCOMPARE(icon->property("usesFilled").toBool(), true);
    icon->setProperty("name", QStringLiteral("close"));
    QTest::qWait(10);
    QCOMPARE(familyOf(), family);
    icon->setProperty("name", QStringLiteral("star"));
    icon->setProperty("filled", false);
    QTest::qWait(10);
    QCOMPARE(familyOf(), family);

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
    QObject* checkedItem = speedMenu->findChild<QObject*>(QStringLiteral("playerSpeedItem_5"));
    QVERIFY(checkedItem != nullptr);
    QCOMPARE(checkedItem->property("checked").toBool(), true);
    QTest::keyClick(menuWindow, Qt::Key_Escape);
    QTRY_VERIFY(!speedMenu->property("opened").toBool());

    // Sleep timer: five Downs land on "30 min" (index 4 after the UI M93
    // End of album row), Enter starts the deadline timer.
    QVERIFY(QMetaObject::invokeMethod(sleepButton, "click"));
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    for (int i = 0; i < 5; ++i) QTest::keyClick(menuWindow, Qt::Key_Down);
    QTest::keyClick(menuWindow, Qt::Key_Return);
    QTRY_VERIFY(!sleepMenu->property("opened").toBool());
    QCOMPARE(ctrl.startSleepTimerCalls, 1);
    QCOMPARE(ctrl.sleepTimerMinutes, 30);

    m16::verifyNoWarnings(harness.warnings);
}

// UI M87 case C: source gates over ui/qml. (a) every Icon name literal
// resolves through the frozen codepoint map; (b) every icon-only control
// keeps its accessible name and hover hint; (c) no raw pictogram literals
// survive outside Icon.qml beyond the committed migration allowlist.
namespace {

const QString kTypoChars = QStringLiteral("•·…—–−→×§“”‘’");

bool isPictogramLiteral(const QString& literal)
{
    const QString t = literal.trimmed();
    if (t.isEmpty()) return false;
    if (t == QStringLiteral("||") || t == QStringLiteral("|<") || t == QStringLiteral(">|")) return true;
    // A pictogram char at the leading or trailing edge marks the control
    // (▶ Play, ⚠ reason, ✓ Verified); the same char embedded mid-sentence
    // is typography (Bandwidth: ↓ 1/s · ↑ 2/s) and stays text.
    auto isPictoChar = [](const QChar c) { return c.unicode() > 127 && !kTypoChars.contains(c); };
    return isPictoChar(t.front()) || isPictoChar(t.back());
}

QString braceBlock(const QString& source, int openIndex, int* nextFrom = nullptr)
{
    int depth = 0;
    int end = openIndex;
    for (; end < source.size(); ++end) {
        if (source.at(end) == QLatin1Char('{')) ++depth;
        else if (source.at(end) == QLatin1Char('}')) {
            --depth;
            if (depth == 0) break;
        }
    }
    if (nextFrom) *nextFrom = end + 1;
    return source.mid(openIndex, end - openIndex + 1);
}

} // namespace

// UI M87.1 case A: the sleep/speed popups open anchored above the button
// that spawned them, not at the parent-layout origin, on both surfaces.
namespace {

// Positions the popup (via its x/y/width/height relative to its parent
// item) against the button mapped into the same space.
bool popupSitsAboveButton(QObject* menu, QQuickItem* button, QString* why)
{
    QQuickItem* menuParent = qvariant_cast<QQuickItem*>(menu->property("parent"));
    if (menuParent == nullptr) {
        *why = QStringLiteral("menu has no parent item");
        return false;
    }
    const qreal menuX = menu->property("x").toReal();
    const qreal menuY = menu->property("y").toReal();
    const qreal menuW = menu->property("width").toReal();
    const qreal menuH = menu->property("height").toReal();
    if (menuW <= 0 || menuH <= 0) {
        *why = QStringLiteral("menu not sized (%1x%2)").arg(menuW).arg(menuH);
        return false;
    }
    const QPointF btnOrigin = button->mapToItem(menuParent, QPointF(0, 0));
    const qreal btnTop = btnOrigin.y();
    const qreal btnLeft = btnOrigin.x();
    const qreal btnRight = btnLeft + button->width();
    if (menuY + menuH > btnTop + 1.0) {
        *why = QStringLiteral("menu bottom %1 is below button top %2")
                   .arg(menuY + menuH).arg(btnTop);
        return false;
    }
    if (menuX + menuW < btnLeft || menuX > btnRight) {
        *why = QStringLiteral("menu [%1,%2] does not overlap button [%3,%4]")
                   .arg(menuX).arg(menuX + menuW).arg(btnLeft).arg(btnRight);
        return false;
    }
    return true;
}

bool openMenuAndCheckAbove(QObject* menu, QQuickItem* button, QString* why)
{
    if (!QMetaObject::invokeMethod(button, "click")) {
        *why = QStringLiteral("button click failed");
        return false;
    }
    if (!menu->property("opened").toBool()) {
        *why = QStringLiteral("menu did not open");
        return false;
    }
    QTest::qWait(30);  // let the popup positioner settle
    const bool ok = popupSitsAboveButton(menu, button, why);
    QMetaObject::invokeMethod(menu, "close");
    return ok;
}

} // namespace

void TestM87Ui::popupOpensAboveButton()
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
    // The bar is at the window bottom at its real height, so a popup
    // cannot fit below the comfort buttons and must anchor above them.
    bar->setSize(QSizeF(1280, 84));
    bar->setY(host.window.height() - bar->height());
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

    QString why;
    QVERIFY2(openMenuAndCheckAbove(speedMenu, speedButton, &why), qPrintable(why));
    QVERIFY2(openMenuAndCheckAbove(sleepMenu, sleepButton, &why), qPrintable(why));

    // Sheet parity: the Now Playing sheet's comfort menus anchor above
    // their buttons too.
    auto sheetComponent = harness.comp(QStringLiteral("NowPlayingSheet"));
    QVERIFY2(sheetComponent->status() == QQmlComponent::Ready, qPrintable(sheetComponent->errorString()));
    std::unique_ptr<QObject> sheet(sheetComponent->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    sheet->setProperty("parent", QVariant::fromValue<QObject*>(host.window.contentItem()));
    QQuickItem* sheetRoot = qvariant_cast<QQuickItem*>(sheet->property("contentItem"));
    QVERIFY(sheetRoot != nullptr);
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "open"));
    QTest::qWait(30);

    QQuickItem* sheetSpeedButton = findByName(sheetRoot, QStringLiteral("sheetSpeedButton"));
    QQuickItem* sheetSleepButton = findByName(sheetRoot, QStringLiteral("sheetSleepTimerButton"));
    QVERIFY(sheetSpeedButton != nullptr);
    QVERIFY(sheetSleepButton != nullptr);
    QObject* sheetSpeedMenu = sheet->findChild<QObject*>(QStringLiteral("sheetSpeedMenu"));
    QObject* sheetSleepMenu = sheet->findChild<QObject*>(QStringLiteral("sheetSleepTimerMenu"));
    QVERIFY(sheetSpeedMenu != nullptr);
    QVERIFY(sheetSleepMenu != nullptr);

    QVERIFY2(openMenuAndCheckAbove(sheetSpeedMenu, sheetSpeedButton, &why), qPrintable(why));
    QVERIFY2(openMenuAndCheckAbove(sheetSleepMenu, sheetSleepButton, &why), qPrintable(why));
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "close"));

    m16::verifyNoWarnings(harness.warnings);
}

// UI M87.1 case B: the checked item's check mark is a right-edge indicator
// that never overlaps the rendered label, on all four menus.
void TestM87Ui::checkedMarkIsRightAlignedAndNeverOverlapsLabel()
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
    bar->setSize(QSizeF(1280, 84));
    bar->setY(host.window.height() - bar->height());
    QVERIFY(host.ready());
    QTest::qWait(30);

    // Speed: the restored preference selects the top rate (2.00x, index 7).
    ctrl.setPlaybackSpeed(2.0);
    QObject* speedMenu = bar->findChild<QObject*>(QStringLiteral("playerSpeedMenu"));
    QObject* sleepMenu = bar->findChild<QObject*>(QStringLiteral("playerSleepTimerMenu"));
    QVERIFY(speedMenu != nullptr);
    QVERIFY(sleepMenu != nullptr);

    QString why;
    auto checkMarkGeometry = [&](QObject* menu, const QString& itemName) -> bool {
        QQuickItem* item = menu->findChild<QQuickItem*>(itemName);
        if (item == nullptr) return false;
        QQuickItem* check = item->findChild<QQuickItem*>(itemName + QStringLiteral("_check"));
        if (check == nullptr) {
            why = itemName + ": no _check indicator";
            return false;
        }
        if (!check->property("visible").toBool()) {
            why = itemName + ": check not visible on the checked item";
            return false;
        }
        const QPointF checkOrigin = check->mapToItem(item, QPointF(0, 0));
        const qreal checkLeft = checkOrigin.x();
        const qreal checkRight = checkLeft + check->width();
        // The check sits in the item's right half, flush to the right edge.
        if (checkLeft + check->width() / 2 <= item->width() / 2) {
            why = itemName + ": check center not in the right half";
            return false;
        }
        if (checkRight > item->width() + 1.0) {
            why = itemName + ": check overflows the item's right edge";
            return false;
        }
        // The rendered label lane ends before the check begins.
        QQuickItem* label = qvariant_cast<QQuickItem*>(item->property("contentItem"));
        if (label == nullptr) {
            why = itemName + ": no contentItem";
            return false;
        }
        const qreal rightPadding = label->property("rightPadding").toReal();
        const QPointF labelOrigin = label->mapToItem(item, QPointF(0, 0));
        const qreal labelLaneRight = labelOrigin.x() + label->width() - rightPadding;
        if (labelLaneRight > checkLeft + 1.0) {
            why = itemName + QStringLiteral(": label lane %1 overlaps check at %2")
                      .arg(labelLaneRight).arg(checkLeft);
            return false;
        }
        return true;
    };

    QVERIFY(QMetaObject::invokeMethod(bar->findChild<QObject*>(QStringLiteral("playerSpeedButton")), "click"));
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QTest::qWait(30);
    QVERIFY2(checkMarkGeometry(speedMenu, QStringLiteral("playerSpeedItem_7")), qPrintable(why));
    QMetaObject::invokeMethod(speedMenu, "close");
    QTRY_VERIFY(!speedMenu->property("opened").toBool());

    // Sleep: with no timer armed the default "Sleep off" (index 0) is checked.
    QVERIFY(QMetaObject::invokeMethod(bar->findChild<QObject*>(QStringLiteral("playerSleepTimerButton")), "click"));
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QTest::qWait(30);
    QVERIFY2(checkMarkGeometry(sleepMenu, QStringLiteral("playerSleepTimerItem_0")), qPrintable(why));
    QMetaObject::invokeMethod(sleepMenu, "close");
    QTRY_VERIFY(!sleepMenu->property("opened").toBool());

    // Sheet parity.
    auto sheetComponent = harness.comp(QStringLiteral("NowPlayingSheet"));
    QVERIFY2(sheetComponent->status() == QQmlComponent::Ready, qPrintable(sheetComponent->errorString()));
    std::unique_ptr<QObject> sheet(sheetComponent->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    sheet->setProperty("parent", QVariant::fromValue<QObject*>(host.window.contentItem()));
    QQuickItem* sheetRoot = qvariant_cast<QQuickItem*>(sheet->property("contentItem"));
    QVERIFY(sheetRoot != nullptr);
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "open"));
    QTest::qWait(30);

    QObject* sheetSpeedMenu = sheet->findChild<QObject*>(QStringLiteral("sheetSpeedMenu"));
    QVERIFY(sheetSpeedMenu != nullptr);
    QVERIFY(QMetaObject::invokeMethod(sheet->findChild<QObject*>(QStringLiteral("sheetSpeedButton")), "click"));
    QTRY_VERIFY(sheetSpeedMenu->property("opened").toBool());
    QTest::qWait(30);
    QVERIFY2(checkMarkGeometry(sheetSpeedMenu, QStringLiteral("sheetSpeedItem_7")), qPrintable(why));
    QMetaObject::invokeMethod(sheetSpeedMenu, "close");
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "close"));

    m16::verifyNoWarnings(harness.warnings);
}

// UI M87.2 case A: the artist-page Play and Follow buttons (and any other
// view this runtime case can instantiate cheaply) render at a real size
// after the M87 sweep's bare-Item wrappers collapsed them to 0x0.
void TestM87Ui::collapsedButtonsRenderWithImplicitSize()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    auto view = harness.comp(QStringLiteral("ArtistView"));
    QVERIFY2(view->status() == QQmlComponent::Ready, qPrintable(view->errorString()));
    std::unique_ptr<QQuickItem> artistView(
        qobject_cast<QQuickItem*>(view->create(harness.engine.rootContext())));
    QVERIFY(artistView != nullptr);
    artistView->setParentItem(host.window.contentItem());
    artistView->setSize(QSizeF(960, 720));
    QTest::qWait(30);

    QVariantMap hint{{QStringLiteral("title"), QStringLiteral("@")}};
    QVERIFY(QMetaObject::invokeMethod(artistView.get(), "loadArtist",
                                      Q_ARG(QVariant, QStringLiteral("artist-at")),
                                      Q_ARG(QVariant, QVariant::fromValue(hint))));
    QTest::qWait(30);
    const QString statusId = bridge.lastRequestIdFor(QStringLiteral("library.followedArtists.status"));
    QVERIFY(!statusId.isEmpty());
    bridge.reply(statusId, QStringLiteral("library.followedArtists.status"),
                 QVariantMap{{QStringLiteral("followed"), false},
                             {QStringLiteral("artist_key"), QStringLiteral("artist-at")},
                             {QStringLiteral("name"), QStringLiteral("@")}});
    QTest::qWait(50);

    // A padding-only shell renders 16x12 with the content painting
    // outside it; content-driven sizing must give at least icon+label room.
    auto assertSized = [&](const QString& name) {
        QQuickItem* button = findByName(artistView.get(), name);
        QVERIFY2(button != nullptr, qPrintable(name));
        QVERIFY2(button->implicitWidth() >= 40,
                 qPrintable(QStringLiteral("%1: collapsed implicitWidth %2 (expected content-driven size)")
                                .arg(name).arg(button->implicitWidth())));
        QVERIFY2(button->implicitHeight() >= 18,
                 qPrintable(QStringLiteral("%1: collapsed implicitHeight %2").arg(name).arg(button->implicitHeight())));
        QVERIFY2(button->width() >= 40,
                 qPrintable(QStringLiteral("%1: collapsed width %2").arg(name).arg(button->width())));
        QVERIFY2(button->height() >= 18,
                 qPrintable(QStringLiteral("%1: collapsed height %2").arg(name).arg(button->height())));
    };
    assertSized(QStringLiteral("artistPlayButton"));
    assertSized(QStringLiteral("artistFollowButton"));

    QQuickItem* followLabel = findByName(artistView.get(), QStringLiteral("artistFollowLabel"));
    QVERIFY(followLabel != nullptr);
    QVERIFY2(!followLabel->property("text").toString().isEmpty(), "follow label text empty");
    QQuickItem* followButton = findByName(artistView.get(), QStringLiteral("artistFollowButton"));
    QVERIFY(followButton != nullptr);
    const QPointF labelOrigin = followLabel->mapToItem(followButton, QPointF(0, 0));
    QVERIFY2(followLabel->width() > 0, "follow label not laid out");
    QVERIFY2(labelOrigin.x() >= 0,
             qPrintable(QStringLiteral("follow label starts at %1, outside the button").arg(labelOrigin.x())));
    QVERIFY2(labelOrigin.x() + followLabel->width() <= followButton->width() + 1.0,
             qPrintable(QStringLiteral("follow label overflows the button (%1 + %2 > %3)")
                            .arg(labelOrigin.x()).arg(followLabel->width()).arg(followButton->width())));

    m16::verifyNoWarnings(harness.warnings);
}

// UI M87.2 case B: source gate - no control may declare a bare
// contentItem: Item wrapper with visible children unless the wrapper or
// the control itself carries explicit sizing.
void TestM87Ui::noUnsizedBareItemContentItem()
{
    const QString root = QStringLiteral(M87_SOURCE_DIR);
    QStringList failures;
    QDirIterator it(root, {QStringLiteral("*.qml")}, QDir::Files, QDirIterator::Subdirectories);
    while (it.hasNext()) {
        const QString path = it.next();
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) continue;
        const QString source = QString::fromUtf8(file.readAll());
        const QString rel = QDir(root).relativeFilePath(path);

        for (const QString& type : {QStringLiteral("Button"), QStringLiteral("ToolButton"),
                                    QStringLiteral("ItemDelegate"), QStringLiteral("RoundButton")}) {
            const QRegularExpression controlRe(QStringLiteral("(^|[\\s])") + type + QStringLiteral("[\\s]*\\{"));
            int cfrom = 0;
            while ((cfrom = controlRe.match(source, cfrom).hasMatch()
                        ? controlRe.match(source, cfrom).capturedStart()
                        : -1) >= 0) {
                const int open = source.indexOf(QLatin1Char('{'), cfrom);
                const QString block = braceBlock(source, open, &cfrom);
                const QRegularExpression contentRe(QStringLiteral("contentItem:\\s*Item\\s*\\{"));
                const auto cm = contentRe.match(block);
                if (!cm.hasMatch()) continue;
                // The bare wrapper's own body must contain visible children.
                const int wrapperOpen = block.indexOf(QLatin1Char('{'), cm.capturedStart());
                const QString wrapper = braceBlock(block, wrapperOpen);
                const QRegularExpression childRe(
                    QStringLiteral("(RowLayout|ColumnLayout|Icon|Label|Text)\\s*\\{"));
                if (!childRe.match(wrapper).hasMatch()) continue;  // empty on purpose
                // Either the wrapper or the control must carry sizing.
                const QRegularExpression sizedRe(
                    QStringLiteral("(implicitWidth|implicitHeight|Layout\\.preferredWidth|Layout\\.preferredHeight)\\s*:|(^|[\\s])(width|height)\\s*:"));
                if (sizedRe.match(wrapper).hasMatch() || sizedRe.match(block).hasMatch()) continue;
                const auto name = QRegularExpression(QStringLiteral("objectName:\\s*\"([^\"]+)\"")).match(block);
                failures.append(QStringLiteral("%1:%2 unsized contentItem: Item wrapper (%3)")
                                    .arg(rel)
                                    .arg(source.left(open).count(QLatin1Char('\n')) + 1)
                                    .arg(name.hasMatch() ? name.captured(1) : QStringLiteral("<unnamed>")));
            }
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM87Ui::iconSourceSweep()
{
    m16::Harness harness;
    QObject* codepoints = harness.singleton(QStringLiteral("MaterialCodepoints"));
    QVERIFY(codepoints != nullptr);
    const QVariantMap map = codepoints->property("map").toMap();
    QVERIFY(map.size() >= 40);

    const QString root = QStringLiteral(M87_SOURCE_DIR);
    // Step-5 migration allowlist: empty since the full sweep landed. Every
    // remaining `text:` literal with a pictogram is either sanctioned
    // typography (bullet, ellipsis, dashes, multiplication sign, arrow,
    // section sign, quotes) or an Icon reference. Adding an entry without a
    // reported reason is a gate bypass.
    const QSet<QString> migrationAllowlist;

    QStringList nameFailures;
    QStringList a11yFailures;
    QStringList pictoFailures;

    QDirIterator it(root, {QStringLiteral("*.qml")}, QDir::Files, QDirIterator::Subdirectories);
    while (it.hasNext()) {
        const QString path = it.next();
        const QString fileName = QFileInfo(path).fileName();
        if (fileName == QStringLiteral("Icon.qml")
            || fileName == QStringLiteral("IconFont.qml")
            || fileName == QStringLiteral("MaterialCodepoints.qml")) {
            continue;
        }
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) continue;
        const QString source = QString::fromUtf8(file.readAll());
        const QString rel = QDir(root).relativeFilePath(path);

        // (a) every Icon name literal exists in the frozen map.
        int from = 0;
        while ((from = source.indexOf(QStringLiteral("Icon {"), from)) >= 0) {
            const QString block = braceBlock(source, from, &from);
            const QStringList blockLines = block.split(QLatin1Char('\n'));
            for (int i = 0; i < blockLines.size(); ++i) {
                const QRegularExpression nameRe(QStringLiteral("^\\s*name:\\s*(.*)$"));
                const auto nameMatch = nameRe.match(blockLines.at(i));
                if (!nameMatch.hasMatch()) continue;
                // Collect the binding expression until the next property or
                // the end of the block (continuation lines start with ?
                // : or operators, never a new property).
                // Equality comparisons inside the binding (e.g.
                // repeatMode === "one") are values, not icon names.
                QString expr = nameMatch.captured(1);
                for (int j = i + 1; j < blockLines.size(); ++j) {
                    const QString next = blockLines.at(j);
                    if (next.trimmed().startsWith(QLatin1Char('}'))) break;
                    if (QRegularExpression(QStringLiteral("^[a-zA-Z_][a-zA-Z0-9_]*\\s*:")).match(next.trimmed()).hasMatch()) break;
                    expr += QLatin1Char(' ') + next.trimmed();
                }
                expr.remove(QRegularExpression(QStringLiteral("[!=]==?\\s*\"[a-z0-9_]+\"")));
                const QRegularExpression quotedRe(QStringLiteral("\"([a-z0-9_]+)\""));
                auto q = quotedRe.globalMatch(expr);
                while (q.hasNext()) {
                    const QString name = q.next().captured(1);
                    if (!map.contains(name)) {
                        nameFailures.append(QStringLiteral("%1: Icon name '%2' missing from MaterialCodepoints")
                                                .arg(rel, name));
                    }
                }
                break;
            }
        }

        // (b) icon-only controls keep their accessible name and hover hint.
        // Composite icon+label buttons are covered by the m24_1 text
        // contracts; this gate targets controls whose contentItem is an
        // Icon alone.
        for (const QString& type : {QStringLiteral("Button"), QStringLiteral("ToolButton"),
                                    QStringLiteral("ItemDelegate"), QStringLiteral("RoundButton")}) {
            const QRegularExpression controlRe(QStringLiteral("(^|[\\s])") + type + QStringLiteral("[\\s]*\\{"));
            int cfrom = 0;
            while ((cfrom = controlRe.match(source, cfrom).hasMatch()
                        ? controlRe.match(source, cfrom).capturedStart()
                        : -1) >= 0) {
                const int open = source.indexOf(QLatin1Char('{'), cfrom);
                const QString block = braceBlock(source, open, &cfrom);
                if (!block.contains(QRegularExpression(QStringLiteral("contentItem:\\s*Icon\\s*\\{")))) continue;
                if (!block.contains(QRegularExpression(QStringLiteral("Accessible\\.(name|labelledBy)\\s*:")))) {
                    a11yFailures.append(QStringLiteral("%1: icon-only %2 without Accessible.name").arg(rel, type));
                }
                if (!block.contains(QStringLiteral("HoverToolTip"))) {
                    a11yFailures.append(QStringLiteral("%1: icon-only %2 without HoverToolTip").arg(rel, type));
                }
            }
        }

        // (c) no raw pictogram literals outside the migration allowlist.
        if (migrationAllowlist.contains(rel)) continue;
        const QStringList lines = source.split(QLatin1Char('\n'));
        for (int i = 0; i < lines.size(); ++i) {
            const QRegularExpression textRe(QStringLiteral("^\\s*text:\\s*(.*)$"));
            const auto m = textRe.match(lines.at(i));
            if (!m.hasMatch()) continue;
            const QRegularExpression quotedRe(QStringLiteral("\"([^\"]*)\""));
            auto q = quotedRe.globalMatch(m.captured(1));
            while (q.hasNext()) {
                const QString literal = q.next().captured(1);
                if (isPictogramLiteral(literal)) {
                    pictoFailures.append(QStringLiteral("%1:%2 raw pictogram literal '%3'")
                                             .arg(rel)
                                             .arg(i + 1)
                                             .arg(literal.trimmed().left(12)));
                }
            }
        }
    }

    QVERIFY2(nameFailures.isEmpty(), qPrintable(nameFailures.join(QStringLiteral("\n"))));
    QVERIFY2(a11yFailures.isEmpty(), qPrintable(a11yFailures.join(QStringLiteral("\n"))));
    QVERIFY2(pictoFailures.isEmpty(), qPrintable(pictoFailures.join(QStringLiteral("\n"))));
}

QTEST_MAIN(TestM87Ui)
#include "test_m87_ui.moc"
