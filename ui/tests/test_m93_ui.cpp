// UI Milestone 93 offscreen tests: editable persisted sleep/speed preset rows,
// end-of-album sleep option, hover edit buttons, wheel and middle-click
// gestures on both PlayerBar and NowPlayingSheet.
#include "test_keyboard_harness.h"

#include <QCoreApplication>
#include <QQmlComponent>
#include <QQuickItem>
#include <QQuickWindow>
#include <QWheelEvent>
#include <QtTest/QtTest>
#include <cmath>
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
    explicit Host(int width = 1280, int height = 760)
    {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QQuickItem* menuItem(QObject* menu, const QString& name)
{
    return menu ? menu->findChild<QQuickItem*>(name) : nullptr;
}

QPoint windowPoint(QQuickItem* item)
{
    return item->mapToScene(item->boundingRect().center()).toPoint();
}

constexpr int kWheelSettleMs = 150;

void sendWheel(QQuickWindow* window, const QPointF& pos, int angleY, int pixelY = 0)
{
    QVERIFY(window != nullptr);
    QTest::wheelEvent(window, pos, QPoint(0, angleY), QPoint(0, pixelY));
    QTest::qWait(kWheelSettleMs);
}

void sendWheelToItem(QQuickItem* item, int angleY)
{
    QVERIFY(item != nullptr);
    QVERIFY(item->window() != nullptr);
    sendWheel(item->window(), item->mapToScene(item->boundingRect().center()), angleY);
}

// Many touchpads and smooth/high-resolution mice report pixelDelta only.
void sendPixelWheelToItem(QQuickItem* item, int pixelY)
{
    QVERIFY(item != nullptr);
    QVERIFY(item->window() != nullptr);
    sendWheel(item->window(), item->mapToScene(item->boundingRect().center()), 0, pixelY);
}

// Rapid burst without settling between events: exercises the per-control
// wheel cooldown.
void sendWheelBurstToItem(QQuickItem* item, int count, int angleY)
{
    QVERIFY(item != nullptr);
    QVERIFY(item->window() != nullptr);
    const QPointF pos = item->mapToScene(item->boundingRect().center());
    for (int i = 0; i < count; ++i) {
        QTest::wheelEvent(item->window(), pos, QPoint(0, angleY));
    }
    QTest::qWait(kWheelSettleMs);
}

void middleClickItem(QQuickItem* item)
{
    QVERIFY(item != nullptr);
    QVERIFY(item->window() != nullptr);
    const QPoint pos = windowPoint(item);
    QTest::mouseClick(item->window(), Qt::MiddleButton, Qt::NoModifier, pos);
    QTest::qWait(40);
}

void leftClickItem(QQuickItem* item)
{
    QVERIFY(item != nullptr);
    QVERIFY(item->window() != nullptr);
    const QPoint pos = windowPoint(item);
    QTest::mouseClick(item->window(), Qt::LeftButton, Qt::NoModifier, pos);
    QTest::qWait(40);
}

void clickButton(QObject* button)
{
    QVERIFY(button != nullptr);
    QVERIFY(QMetaObject::invokeMethod(button, "click"));
}

QStringList itemTexts(QObject* menu, const QString& prefix, int count)
{
    QStringList out;
    for (int i = 0; i < count; ++i) {
        QQuickItem* item = menuItem(menu, prefix + QString::number(i));
        out.append(item ? item->property("text").toString() : QStringLiteral("<missing>"));
    }
    return out;
}

bool hasBridgeCall(const StubCoreBridge& bridge, const QString& method, const QString& key, double value)
{
    for (int i = bridge.calls().size() - 1; i >= 0; --i) {
        const StubCoreBridge::Call& call = bridge.calls().at(i);
        if (call.method != method) continue;
        if (key.isEmpty()) return true;
        return std::abs(call.params.value(key).toDouble() - value) < 1e-6;
    }
    return false;
}

struct PlayerFixture {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Host host;
    std::unique_ptr<QQuickItem> bar;

    bool init()
    {
        harness.expose(&bridge, &ctrl);
        auto component = harness.comp(QStringLiteral("PlayerBar"));
        if (component->status() != QQmlComponent::Ready) {
            qWarning("PlayerBar load error: %s", qPrintable(component->errorString()));
            return false;
        }
        bar.reset(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
        if (!bar) return false;
        bar->setParentItem(host.window.contentItem());
        bar->setSize(QSizeF(1280, 220));
        return host.ready();
    }
};

} // namespace

class TestM93Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void sleepMenuRowsActivationAndCheckedState();
    void speedMenuRowsActivationAndCheckedState();
    void hoverEditButtonsWheelAndMiddleClickRows();
    void buttonsAndVolumeWheelGestures();
    void wheelGesturesRateLimitRapidRepeats();
    void sheetParity();
};

void TestM93Ui::sleepMenuRowsActivationAndCheckedState()
{
    PlayerFixture f;
    QVERIFY(f.init());
    QTest::qWait(30);

    QQuickItem* sleepButton = findByName(f.bar.get(), QStringLiteral("playerSleepTimerButton"));
    QVERIFY(sleepButton != nullptr);
    QObject* sleepMenu = f.bar->findChild<QObject*>(QStringLiteral("playerSleepTimerMenu"));
    QVERIFY(sleepMenu != nullptr);

    clickButton(sleepButton);
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QTest::qWait(30);

    QCOMPARE(itemTexts(sleepMenu, QStringLiteral("playerSleepTimerItem_"), 7),
             QStringList({QStringLiteral("Sleep off"), QStringLiteral("End of track"),
                          QStringLiteral("End of album"), QStringLiteral("15 min"),
                          QStringLiteral("30 min"), QStringLiteral("60 min"),
                          QStringLiteral("90 min")}));

    // End of album row arms the Go mode and checks itself.
    clickButton(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_2")));
    QCOMPARE(f.ctrl.startSleepTimerEndOfAlbumCalls, 1);
    QCOMPARE(f.ctrl.sleepTimerMode, QStringLiteral("end_of_album"));
    QTRY_VERIFY(!sleepMenu->property("opened").toBool());
    f.ctrl.setSleepTimerModeFixture(QStringLiteral("end_of_album"));
    clickButton(sleepButton);
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QCOMPARE(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_2"))->property("checked").toBool(), true);

    // Timed row activates startSleepTimer(minutes) from the preset.
    clickButton(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_4")));
    QCOMPARE(f.ctrl.startSleepTimerCalls, 1);
    QCOMPARE(f.ctrl.sleepTimerMinutes, 30);
    QTRY_VERIFY(!sleepMenu->property("opened").toBool());

    // Persisted edited minutes render on the rows and drive the checked row.
    f.ctrl.setSleepPresetFixture(QVariantList{10, 25, 45, 120});
    f.ctrl.setSleepTimerModeFixture(QStringLiteral("deadline"), 45);
    QTest::qWait(30);
    clickButton(sleepButton);
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QCOMPARE(itemTexts(sleepMenu, QStringLiteral("playerSleepTimerItem_"), 7).mid(3),
             QStringList({QStringLiteral("10 min"), QStringLiteral("25 min"),
                          QStringLiteral("45 min"), QStringLiteral("120 min")}));
    QCOMPARE(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_5"))->property("checked").toBool(), true);

    // An armed non-preset deadline checks no row; sleep off checks row 0.
    f.ctrl.setSleepTimerModeFixture(QStringLiteral("deadline"), 33);
    QTest::qWait(20);
    for (int i = 0; i < 7; ++i) {
        QCOMPARE(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_") + QString::number(i))
                     ->property("checked").toBool(),
                 false);
    }
    f.ctrl.setSleepTimerModeFixture(QStringLiteral("off"));
    QTest::qWait(20);
    QCOMPARE(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_0"))->property("checked").toBool(), true);
    clickButton(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_0")));
    QCOMPARE(f.ctrl.cancelSleepTimerCalls, 1);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM93Ui::speedMenuRowsActivationAndCheckedState()
{
    PlayerFixture f;
    QVERIFY(f.init());
    QTest::qWait(30);

    QQuickItem* speedButton = findByName(f.bar.get(), QStringLiteral("playerSpeedButton"));
    QVERIFY(speedButton != nullptr);
    QObject* speedMenu = f.bar->findChild<QObject*>(QStringLiteral("playerSpeedMenu"));
    QVERIFY(speedMenu != nullptr);

    clickButton(speedButton);
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QTest::qWait(30);
    QCOMPARE(itemTexts(speedMenu, QStringLiteral("playerSpeedItem_"), 8),
             QStringList({QStringLiteral("0.50×"), QStringLiteral("0.75×"), QStringLiteral("0.90×"),
                          QStringLiteral("1.00×"), QStringLiteral("1.25×"), QStringLiteral("1.50×"),
                          QStringLiteral("1.75×"), QStringLiteral("2.00×")}));

    // Clicking a row applies its value.
    clickButton(menuItem(speedMenu, QStringLiteral("playerSpeedItem_7")));
    QVERIFY(!speedMenu->property("opened").toBool());
    QCOMPARE(f.ctrl.userSpeedCalls, 1);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 2.0) < 1e-9);

    // Checked state follows playbackSpeed and ignores values without a row.
    f.ctrl.setPlaybackSpeed(0.9);
    QTest::qWait(20);
    clickButton(speedButton);
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QCOMPARE(menuItem(speedMenu, QStringLiteral("playerSpeedItem_2"))->property("checked").toBool(), true);
    QCOMPARE(menuItem(speedMenu, QStringLiteral("playerSpeedItem_3"))->property("checked").toBool(), false);
    f.ctrl.setPlaybackSpeed(0.93);
    QTest::qWait(20);
    for (int i = 0; i < 8; ++i) {
        QCOMPARE(menuItem(speedMenu, QStringLiteral("playerSpeedItem_") + QString::number(i))
                     ->property("checked").toBool(),
                 false);
    }

    // Persisted edited speed rows update labels and row activation values.
    f.ctrl.setSpeedPresetFixture(QVariantList{0.5, 0.8, 0.95, 1.0, 1.3, 1.6, 1.9, 2.0});
    QTest::qWait(30);
    QCOMPARE(itemTexts(speedMenu, QStringLiteral("playerSpeedItem_"), 8).mid(0, 3),
             QStringList({QStringLiteral("0.50×"), QStringLiteral("0.80×"), QStringLiteral("0.95×")}));
    clickButton(menuItem(speedMenu, QStringLiteral("playerSpeedItem_2")));
    QCOMPARE(f.ctrl.userSpeedCalls, 2);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 0.95) < 1e-9);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM93Ui::hoverEditButtonsWheelAndMiddleClickRows()
{
    PlayerFixture f;
    QVERIFY(f.init());
    QTest::qWait(30);

    QQuickItem* speedButton = findByName(f.bar.get(), QStringLiteral("playerSpeedButton"));
    QQuickItem* sleepButton = findByName(f.bar.get(), QStringLiteral("playerSleepTimerButton"));
    QObject* speedMenu = f.bar->findChild<QObject*>(QStringLiteral("playerSpeedMenu"));
    QObject* sleepMenu = f.bar->findChild<QObject*>(QStringLiteral("playerSleepTimerMenu"));
    QVERIFY(speedButton && sleepButton && speedMenu && sleepMenu);

    // Sleep timed rows: hover reveals + / - and adjusts slot without activating.
    clickButton(sleepButton);
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QTest::qWait(30);
    QQuickItem* sleepRow3 = menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_3"));
    QVERIFY(sleepRow3 != nullptr);
    sleepRow3->setProperty("highlighted", true);
    QTest::qWait(30);
    QQuickItem* sleepPlus3 = menuItem(sleepMenu, QStringLiteral("playerSleepTimerItemPlus_3"));
    QQuickItem* sleepMinus3 = menuItem(sleepMenu, QStringLiteral("playerSleepTimerItemMinus_3"));
    QVERIFY(sleepPlus3 != nullptr);
    QVERIFY(sleepMinus3 != nullptr);
    QVERIFY(sleepPlus3->property("visible").toBool());
    QVERIFY(sleepMinus3->property("visible").toBool());
    QCOMPARE(sleepPlus3->implicitWidth(), 22.0);
    QCOMPARE(sleepPlus3->implicitHeight(), 22.0);
    leftClickItem(sleepPlus3);
    QCOMPARE(f.ctrl.adjustSleepPresetCalls, 1);
    QCOMPARE(f.ctrl.lastPresetKind, QStringLiteral("sleep"));
    QCOMPARE(f.ctrl.lastPresetSlot, 0);
    QCOMPARE(f.ctrl.lastPresetDelta, 5.0);
    QCOMPARE(f.ctrl.startSleepTimerCalls, 0);
    QVERIFY(sleepMenu->property("opened").toBool());
    clickButton(sleepMinus3);
    QCOMPARE(f.ctrl.adjustSleepPresetCalls, 2);
    QCOMPARE(f.ctrl.lastPresetDelta, -5.0);

    // Non-timed sleep rows expose no edit buttons.
    QVERIFY(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItemPlus_0")) == nullptr);
    QVERIFY(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItemMinus_1")) == nullptr);

    // Wheel over timed sleep rows adjusts ±5 minutes (angle or pixel delta).
    sendWheelToItem(sleepRow3, 120);
    QCOMPARE(f.ctrl.adjustSleepPresetCalls, 3);
    QCOMPARE(f.ctrl.lastPresetKind, QStringLiteral("sleep"));
    QCOMPARE(f.ctrl.lastPresetSlot, 0);
    QCOMPARE(f.ctrl.lastPresetDelta, 5.0);
    QVERIFY(sleepMenu->property("opened").toBool());
    sendPixelWheelToItem(sleepRow3, -15);
    QCOMPARE(f.ctrl.adjustSleepPresetCalls, 4);
    QCOMPARE(f.ctrl.lastPresetDelta, -5.0);
    sendWheelToItem(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_0")), 120);
    QCOMPARE(f.ctrl.adjustSleepPresetCalls, 4);
    QVERIFY(sleepMenu->property("opened").toBool());

    // Speed rows: hover reveals + / -; the 1.00x slot has none.
    QMetaObject::invokeMethod(sleepMenu, "close");
    QTest::qWait(20);
    clickButton(speedButton);
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QTest::qWait(30);
    QQuickItem* speedRow0 = menuItem(speedMenu, QStringLiteral("playerSpeedItem_0"));
    QVERIFY(speedRow0 != nullptr);
    speedRow0->setProperty("highlighted", true);
    QTest::qWait(30);
    QQuickItem* speedPlus0 = menuItem(speedMenu, QStringLiteral("playerSpeedItemPlus_0"));
    QQuickItem* speedMinus0 = menuItem(speedMenu, QStringLiteral("playerSpeedItemMinus_0"));
    QVERIFY(speedPlus0 != nullptr && speedMinus0 != nullptr);
    QVERIFY(speedPlus0->property("visible").toBool());
    clickButton(speedPlus0);
    QCOMPARE(f.ctrl.adjustSpeedPresetCalls, 1);
    QCOMPARE(f.ctrl.lastPresetKind, QStringLiteral("speed"));
    QCOMPARE(f.ctrl.lastPresetSlot, 0);
    QVERIFY(std::abs(f.ctrl.lastPresetDelta - 0.05) < 1e-9);
    QCOMPARE(f.ctrl.userSpeedCalls, 0);
    QVERIFY(speedMenu->property("opened").toBool());
    clickButton(speedMinus0);
    QCOMPARE(f.ctrl.adjustSpeedPresetCalls, 2);
    QVERIFY(std::abs(f.ctrl.lastPresetDelta + 0.05) < 1e-9);
    QVERIFY(menuItem(speedMenu, QStringLiteral("playerSpeedItemPlus_3")) == nullptr);
    QVERIFY(menuItem(speedMenu, QStringLiteral("playerSpeedItemMinus_3")) == nullptr);

    // Wheel over a speed row adjusts ±0.10x; slot 3 ignores it.
    QQuickItem* speedRow2 = menuItem(speedMenu, QStringLiteral("playerSpeedItem_2"));
    QVERIFY(speedRow2 != nullptr);
    sendWheelToItem(speedRow2, 120);
    QCOMPARE(f.ctrl.adjustSpeedPresetCalls, 3);
    QCOMPARE(f.ctrl.lastPresetSlot, 2);
    QVERIFY(std::abs(f.ctrl.lastPresetDelta - 0.10) < 1e-9);
    QCOMPARE(f.ctrl.userSpeedCalls, 0);
    QVERIFY(speedMenu->property("opened").toBool());
    sendWheelToItem(speedRow2, -120);
    QCOMPARE(f.ctrl.adjustSpeedPresetCalls, 4);
    QVERIFY(std::abs(f.ctrl.lastPresetDelta + 0.10) < 1e-9);
    sendPixelWheelToItem(speedRow2, 15);
    QCOMPARE(f.ctrl.adjustSpeedPresetCalls, 5);
    QCOMPARE(f.ctrl.lastPresetSlot, 2);
    QVERIFY(std::abs(f.ctrl.lastPresetDelta - 0.10) < 1e-9);
    QQuickItem* speedRow3 = menuItem(speedMenu, QStringLiteral("playerSpeedItem_3"));
    QVERIFY(speedRow3 != nullptr);
    sendWheelToItem(speedRow3, 120);
    QCOMPARE(f.ctrl.adjustSpeedPresetCalls, 5);
    QVERIFY(speedMenu->property("opened").toBool());

    // Middle-click resets editable rows without activating or closing.
    middleClickItem(speedRow2);
    QCOMPARE(f.ctrl.resetSpeedPresetCalls, 1);
    QCOMPARE(f.ctrl.lastPresetKind, QStringLiteral("speed"));
    QCOMPARE(f.ctrl.lastPresetSlot, 2);
    QCOMPARE(f.ctrl.userSpeedCalls, 0);
    QVERIFY(speedMenu->property("opened").toBool());
    middleClickItem(speedRow3);
    QCOMPARE(f.ctrl.resetSpeedPresetCalls, 1);
    QVERIFY(speedMenu->property("opened").toBool());

    QMetaObject::invokeMethod(speedMenu, "close");
    QTest::qWait(20);
    clickButton(sleepButton);
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QTest::qWait(30);
    QQuickItem* sleepRow4 = menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_4"));
    QVERIFY(sleepRow4 != nullptr);
    middleClickItem(sleepRow4);
    QCOMPARE(f.ctrl.resetSleepPresetCalls, 1);
    QCOMPARE(f.ctrl.lastPresetKind, QStringLiteral("sleep"));
    QCOMPARE(f.ctrl.lastPresetSlot, 1);
    QCOMPARE(f.ctrl.startSleepTimerCalls, 0);
    QVERIFY(sleepMenu->property("opened").toBool());
    middleClickItem(menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_0")));
    QCOMPARE(f.ctrl.resetSleepPresetCalls, 1);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM93Ui::buttonsAndVolumeWheelGestures()
{
    PlayerFixture f;
    QVERIFY(f.init());
    QTest::qWait(30);

    QQuickItem* speedButton = findByName(f.bar.get(), QStringLiteral("playerSpeedButton"));
    QQuickItem* sleepButton = findByName(f.bar.get(), QStringLiteral("playerSleepTimerButton"));
    QQuickItem* volumeSlider = findByName(f.bar.get(), QStringLiteral("volumeSlider"));
    QObject* speedMenu = f.bar->findChild<QObject*>(QStringLiteral("playerSpeedMenu"));
    QObject* sleepMenu = f.bar->findChild<QObject*>(QStringLiteral("playerSleepTimerMenu"));
    QVERIFY(speedButton && sleepButton && volumeSlider && speedMenu && sleepMenu);

    // Middle-click on the speed button restores 1.00x and leaves the menu closed.
    f.ctrl.setPlaybackSpeed(1.5);
    middleClickItem(speedButton);
    QCOMPARE(f.ctrl.resetPlaybackSpeedCalls, 1);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 1.0) < 1e-9);
    QVERIFY(!speedMenu->property("opened").toBool());

    // Middle-click on the sleep button cancels the timer and leaves the menu closed.
    f.ctrl.setSleepTimerModeFixture(QStringLiteral("deadline"), 15);
    middleClickItem(sleepButton);
    QCOMPARE(f.ctrl.cancelSleepTimerCalls, 1);
    QCOMPARE(f.ctrl.sleepTimerMode, QStringLiteral("off"));
    QVERIFY(!sleepMenu->property("opened").toBool());

    // Wheel over the speed button nudges playbackSpeed by ±0.10x.
    f.ctrl.setPlaybackSpeed(1.0);
    sendWheelToItem(speedButton, 120);
    QCOMPARE(f.ctrl.nudgePlaybackSpeedCalls, 1);
    QVERIFY(std::abs(f.ctrl.lastSpeedNudge - 0.10) < 1e-9);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 1.1) < 1e-9);
    QVERIFY(!speedMenu->property("opened").toBool());
    sendWheelToItem(speedButton, -120);
    QCOMPARE(f.ctrl.nudgePlaybackSpeedCalls, 2);
    QVERIFY(std::abs(f.ctrl.lastSpeedNudge + 0.10) < 1e-9);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 1.0) < 1e-9);
    sendPixelWheelToItem(speedButton, 15);
    QCOMPARE(f.ctrl.nudgePlaybackSpeedCalls, 3);
    QVERIFY(std::abs(f.ctrl.lastSpeedNudge - 0.10) < 1e-9);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 1.1) < 1e-9);
    sendPixelWheelToItem(speedButton, -15);
    QCOMPARE(f.ctrl.nudgePlaybackSpeedCalls, 4);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 1.0) < 1e-9);

    // Wheel over the player-bar volume slider adjusts ±0.05, unmutes and saves.
    f.ctrl.setVolume(0.5);
    f.ctrl.setMuted(true);
    const int volumeCallsBefore = f.ctrl.setVolumeCalls;
    f.bridge.calls(); // ensure baseline snapshot is available
    sendWheelToItem(volumeSlider, 120);
    QCOMPARE(f.ctrl.setVolumeCalls, volumeCallsBefore + 1);
    QVERIFY(std::abs(f.ctrl.volume - 0.55) < 1e-9);
    QVERIFY(!f.ctrl.muted);
    QTRY_VERIFY_WITH_TIMEOUT(
        hasBridgeCall(f.bridge, QStringLiteral("playback.volume.set"), QStringLiteral("volume"), 0.55),
        1500);
    sendWheelToItem(volumeSlider, -120);
    QVERIFY(std::abs(f.ctrl.volume - 0.5) < 1e-9);
    f.ctrl.setVolume(0.98);
    sendWheelToItem(volumeSlider, 120);
    QVERIFY(std::abs(f.ctrl.volume - 1.0) < 1e-9);
    f.ctrl.setVolume(0.02);
    sendWheelToItem(volumeSlider, -120);
    QVERIFY(std::abs(f.ctrl.volume - 0.0) < 1e-9);
    f.ctrl.setVolume(0.5);
    f.ctrl.setMuted(true);
    sendPixelWheelToItem(volumeSlider, 15);
    QVERIFY(std::abs(f.ctrl.volume - 0.55) < 1e-9);
    QVERIFY(!f.ctrl.muted);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM93Ui::wheelGesturesRateLimitRapidRepeats()
{
    PlayerFixture f;
    QVERIFY(f.init());
    QTest::qWait(30);

    QQuickItem* speedButton = findByName(f.bar.get(), QStringLiteral("playerSpeedButton"));
    QQuickItem* sleepButton = findByName(f.bar.get(), QStringLiteral("playerSleepTimerButton"));
    QQuickItem* volumeSlider = findByName(f.bar.get(), QStringLiteral("volumeSlider"));
    QObject* speedMenu = f.bar->findChild<QObject*>(QStringLiteral("playerSpeedMenu"));
    QObject* sleepMenu = f.bar->findChild<QObject*>(QStringLiteral("playerSleepTimerMenu"));
    QVERIFY(speedButton && sleepButton && volumeSlider && speedMenu && sleepMenu);

    // A rapid burst on the speed button produces one step; after the cooldown
    // the next event is accepted again.
    sendWheelBurstToItem(speedButton, 5, 120);
    QCOMPARE(f.ctrl.nudgePlaybackSpeedCalls, 1);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 1.1) < 1e-9);
    sendWheelToItem(speedButton, 120);
    QCOMPARE(f.ctrl.nudgePlaybackSpeedCalls, 2);
    QVERIFY(std::abs(f.ctrl.playbackSpeed - 1.2) < 1e-9);

    // Speed popup row burst.
    clickButton(speedButton);
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QTest::qWait(30);
    QQuickItem* speedRow2 = menuItem(speedMenu, QStringLiteral("playerSpeedItem_2"));
    QVERIFY(speedRow2 != nullptr);
    sendWheelBurstToItem(speedRow2, 5, 120);
    QCOMPARE(f.ctrl.adjustSpeedPresetCalls, 1);
    QCOMPARE(f.ctrl.lastPresetSlot, 2);
    QVERIFY(std::abs(f.ctrl.lastPresetDelta - 0.10) < 1e-9);
    sendWheelToItem(speedRow2, 120);
    QCOMPARE(f.ctrl.adjustSpeedPresetCalls, 2);
    QMetaObject::invokeMethod(speedMenu, "close");
    QTest::qWait(20);

    // Sleep popup row burst.
    clickButton(sleepButton);
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QTest::qWait(30);
    QQuickItem* sleepRow3 = menuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_3"));
    QVERIFY(sleepRow3 != nullptr);
    sendWheelBurstToItem(sleepRow3, 5, -120);
    QCOMPARE(f.ctrl.adjustSleepPresetCalls, 1);
    QCOMPARE(f.ctrl.lastPresetSlot, 0);
    QCOMPARE(f.ctrl.lastPresetDelta, -5.0);
    sendPixelWheelToItem(sleepRow3, 15);
    QCOMPARE(f.ctrl.adjustSleepPresetCalls, 2);
    QCOMPARE(f.ctrl.lastPresetDelta, 5.0);
    QMetaObject::invokeMethod(sleepMenu, "close");
    QTest::qWait(20);

    // Volume slider burst.
    f.ctrl.setVolume(0.5);
    f.ctrl.setMuted(true);
    const int volumeCallsBefore = f.ctrl.setVolumeCalls;
    sendWheelBurstToItem(volumeSlider, 5, 120);
    QCOMPARE(f.ctrl.setVolumeCalls, volumeCallsBefore + 1);
    QVERIFY(std::abs(f.ctrl.volume - 0.55) < 1e-9);
    QVERIFY(!f.ctrl.muted);
    sendWheelToItem(volumeSlider, 120);
    QCOMPARE(f.ctrl.setVolumeCalls, volumeCallsBefore + 2);
    QVERIFY(std::abs(f.ctrl.volume - 0.60) < 1e-9);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM93Ui::sheetParity()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host(1280, 1200);

    auto sheetComponent = harness.comp(QStringLiteral("NowPlayingSheet"));
    QVERIFY2(sheetComponent->status() == QQmlComponent::Ready, qPrintable(sheetComponent->errorString()));
    std::unique_ptr<QObject> sheet(sheetComponent->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    sheet->setProperty("parent", QVariant::fromValue<QObject*>(host.window.contentItem()));
    QQuickItem* sheetRoot = qvariant_cast<QQuickItem*>(sheet->property("contentItem"));
    QVERIFY(sheetRoot != nullptr);
    QVERIFY(host.ready());
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "open"));
    QTest::qWait(40);

    QQuickItem* sleepButton = findByName(sheetRoot, QStringLiteral("sheetSleepTimerButton"));
    QQuickItem* speedButton = findByName(sheetRoot, QStringLiteral("sheetSpeedButton"));
    QObject* sleepMenu = sheet->findChild<QObject*>(QStringLiteral("sheetSleepTimerMenu"));
    QObject* speedMenu = sheet->findChild<QObject*>(QStringLiteral("sheetSpeedMenu"));
    QVERIFY(sleepButton && speedButton && sleepMenu && speedMenu);

    clickButton(sleepButton);
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QTest::qWait(30);
    QCOMPARE(itemTexts(sleepMenu, QStringLiteral("sheetSleepTimerItem_"), 7),
             QStringList({QStringLiteral("Sleep off"), QStringLiteral("End of track"),
                          QStringLiteral("End of album"), QStringLiteral("15 min"),
                          QStringLiteral("30 min"), QStringLiteral("60 min"),
                          QStringLiteral("90 min")}));
    QQuickItem* sheetSleepRow3 = menuItem(sleepMenu, QStringLiteral("sheetSleepTimerItem_3"));
    QVERIFY(sheetSleepRow3 != nullptr);
    sendPixelWheelToItem(sheetSleepRow3, 15);
    QCOMPARE(ctrl.adjustSleepPresetCalls, 1);
    QCOMPARE(ctrl.lastPresetKind, QStringLiteral("sleep"));
    QCOMPARE(ctrl.lastPresetSlot, 0);
    QCOMPARE(ctrl.lastPresetDelta, 5.0);
    QVERIFY(sleepMenu->property("opened").toBool());
    sendWheelBurstToItem(sheetSleepRow3, 4, 120);
    QCOMPARE(ctrl.adjustSleepPresetCalls, 2);
    QCOMPARE(ctrl.lastPresetDelta, 5.0);
    clickButton(menuItem(sleepMenu, QStringLiteral("sheetSleepTimerItem_2")));
    QCOMPARE(ctrl.startSleepTimerEndOfAlbumCalls, 1);

    clickButton(speedButton);
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QTest::qWait(30);
    QCOMPARE(itemTexts(speedMenu, QStringLiteral("sheetSpeedItem_"), 8).value(2),
             QStringLiteral("0.90×"));
    QQuickItem* sheetSpeedRow2 = menuItem(speedMenu, QStringLiteral("sheetSpeedItem_2"));
    QVERIFY(sheetSpeedRow2 != nullptr);
    sendWheelToItem(sheetSpeedRow2, 120);
    QCOMPARE(ctrl.adjustSpeedPresetCalls, 1);
    QCOMPARE(ctrl.lastPresetKind, QStringLiteral("speed"));
    QCOMPARE(ctrl.lastPresetSlot, 2);
    QVERIFY(std::abs(ctrl.lastPresetDelta - 0.10) < 1e-9);
    QVERIFY(speedMenu->property("opened").toBool());
    sendPixelWheelToItem(sheetSpeedRow2, -15);
    QCOMPARE(ctrl.adjustSpeedPresetCalls, 2);
    QVERIFY(std::abs(ctrl.lastPresetDelta + 0.10) < 1e-9);
    sendWheelBurstToItem(sheetSpeedRow2, 4, 120);
    QCOMPARE(ctrl.adjustSpeedPresetCalls, 3);
    QVERIFY(std::abs(ctrl.lastPresetDelta - 0.10) < 1e-9);
    sheetSpeedRow2->setProperty("highlighted", true);
    QTest::qWait(30);
    QVERIFY(menuItem(speedMenu, QStringLiteral("sheetSpeedItemPlus_2")) != nullptr);
    QVERIFY(menuItem(speedMenu, QStringLiteral("sheetSpeedItemPlus_3")) == nullptr);
    middleClickItem(sheetSpeedRow2);
    QCOMPARE(ctrl.resetSpeedPresetCalls, 1);
    QMetaObject::invokeMethod(speedMenu, "close");
    QTest::qWait(20);

    ctrl.setPlaybackSpeed(1.5);
    middleClickItem(speedButton);
    QCOMPARE(ctrl.resetPlaybackSpeedCalls, 1);
    QVERIFY(std::abs(ctrl.playbackSpeed - 1.0) < 1e-9);
    QVERIFY(!speedMenu->property("opened").toBool());

    QQuickItem* sheetVolumeSlider = findByName(sheetRoot, QStringLiteral("sheetVolumeSlider"));
    QVERIFY(sheetVolumeSlider != nullptr);
    ctrl.setVolume(0.5);
    ctrl.setMuted(true);
    sendPixelWheelToItem(sheetVolumeSlider, 15);
    QVERIFY(std::abs(ctrl.volume - 0.55) < 1e-9);
    QVERIFY(!ctrl.muted);
    sendWheelToItem(sheetVolumeSlider, -120);
    QVERIFY(std::abs(ctrl.volume - 0.5) < 1e-9);
    const int sheetVolumeCallsBefore = ctrl.setVolumeCalls;
    sendWheelBurstToItem(sheetVolumeSlider, 4, 120);
    QCOMPARE(ctrl.setVolumeCalls, sheetVolumeCallsBefore + 1);
    QVERIFY(std::abs(ctrl.volume - 0.55) < 1e-9);
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "close"));

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM93Ui)
#include "test_m93_ui.moc"
