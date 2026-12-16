// UI Milestone 64 offscreen tests: the playback-comforts controls exist, are
// wired to the audio controller, and publish the expected state changes without
// touching the library.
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

QObject* findMenu(QQuickItem* root, const QString& name)
{
    return root->findChild<QObject*>(name);
}

QObject* findMenuItem(QObject* menu, const QString& prefix, int index)
{
    return menu->findChild<QObject*>(prefix + QString::number(index));
}

bool openMenu(QObject* menu)
{
    return QMetaObject::invokeMethod(menu, "open");
}

bool triggerMenuItem(QObject* menu, const QString& prefix, int index)
{
    QObject* item = findMenuItem(menu, prefix, index);
    if (item == nullptr) return false;
    // trigger() is not invokable on MenuItem; click() emits the same
    // activated/triggered path (proven end-to-end by the m87 keyboard test).
    return QMetaObject::invokeMethod(item, "click");
}

} // namespace

class TestM64Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void playerBarSpeedAndSleepControlsDriveCore();
    void settingsAndNowPlayingExposeComforts();
    void qtFallbackExplainsInactiveSilenceSkip();
};

void TestM64Ui::playerBarSpeedAndSleepControlsDriveCore()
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
    QVERIFY(speedButton->isVisible());
    QVERIFY(sleepButton->isVisible());

    QObject* speedMenu = findMenu(bar.get(), QStringLiteral("playerSpeedMenu"));
    QObject* sleepMenu = findMenu(bar.get(), QStringLiteral("playerSleepTimerMenu"));
    QVERIFY(speedMenu != nullptr);
    QVERIFY(sleepMenu != nullptr);

    // External state (persisted preference restored by the core) updates the
    // checked menu item.
    ctrl.setPlaybackSpeed(1.5);
    QVERIFY(openMenu(speedMenu));
    QTRY_VERIFY(speedMenu->property("opened").toBool());
    QObject* checkedItem = findMenuItem(speedMenu, QStringLiteral("playerSpeedItem_"), 5);
    QVERIFY(checkedItem != nullptr);
    QCOMPARE(checkedItem->property("checked").toBool(), true);

    // User selection applies and persists through the core command.
    QVERIFY(triggerMenuItem(speedMenu, QStringLiteral("playerSpeedItem_"), 6));
    QTRY_VERIFY(!speedMenu->property("opened").toBool());
    QCOMPARE(ctrl.userSpeedCalls, 1);
    QCOMPARE(ctrl.playbackSpeed, 1.75);

    // Sleep timer: end of track, a deadline, then cancel.
    QVERIFY(openMenu(sleepMenu));
    QTRY_VERIFY(sleepMenu->property("opened").toBool());
    QVERIFY(triggerMenuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_"), 1));
    QCOMPARE(ctrl.startSleepTimerEndOfTrackCalls, 1);
    QVERIFY(openMenu(sleepMenu));
    QVERIFY(triggerMenuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_"), 4));
    QCOMPARE(ctrl.startSleepTimerCalls, 1);
    QCOMPARE(ctrl.sleepTimerMinutes, 30);
    QVERIFY(openMenu(sleepMenu));
    QVERIFY(triggerMenuItem(sleepMenu, QStringLiteral("playerSleepTimerItem_"), 0));
    QCOMPARE(ctrl.cancelSleepTimerCalls, 1);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM64Ui::settingsAndNowPlayingExposeComforts()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;

    auto settingsComponent = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(settingsComponent->status() == QQmlComponent::Ready,
             qPrintable(settingsComponent->errorString()));
    std::unique_ptr<QQuickItem> settings(
        qobject_cast<QQuickItem*>(settingsComponent->create(harness.engine.rootContext())));
    QVERIFY(settings != nullptr);
    settings->setParentItem(host.window.contentItem());
    settings->setSize(QSizeF(1280, 760));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QQuickItem* speedSlider = findByName(settings.get(), QStringLiteral("settingsPlaybackSpeedSlider"));
    QQuickItem* silenceSwitch = findByName(settings.get(), QStringLiteral("settingsSilenceSkipSwitch"));
    QVERIFY(speedSlider != nullptr);
    QVERIFY(silenceSwitch != nullptr);
    QVERIFY(QMetaObject::invokeMethod(silenceSwitch, "click"));
    QVERIFY(ctrl.silenceSkipEnabled);

    // The Now Playing sheet mirrors the same controls on compact layouts.
    auto sheetComponent = harness.comp(QStringLiteral("NowPlayingSheet"));
    QVERIFY2(sheetComponent->status() == QQmlComponent::Ready,
             qPrintable(sheetComponent->errorString()));
    std::unique_ptr<QObject> sheet(sheetComponent->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    sheet->setProperty("parent", QVariant::fromValue<QObject*>(host.window.contentItem()));
    QQuickItem* sheetRoot = qvariant_cast<QQuickItem*>(sheet->property("contentItem"));
    QVERIFY(sheetRoot != nullptr);
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "open"));
    QTest::qWait(30);

    QQuickItem* sheetSpeed = findByName(sheetRoot, QStringLiteral("sheetSpeedButton"));
    QQuickItem* sheetSleep = findByName(sheetRoot, QStringLiteral("sheetSleepTimerButton"));
    QQuickItem* sheetSilence = findByName(sheetRoot, QStringLiteral("sheetSilenceSkipSwitch"));
    QVERIFY(sheetSpeed != nullptr);
    QVERIFY(sheetSleep != nullptr);
    QVERIFY(sheetSilence != nullptr);

    QObject* sheetSpeedMenu = findMenu(sheetRoot, QStringLiteral("sheetSpeedMenu"));
    QVERIFY(sheetSpeedMenu != nullptr);
    QVERIFY(triggerMenuItem(sheetSpeedMenu, QStringLiteral("sheetSpeedItem_"), 1));
    QCOMPARE(ctrl.userSpeedCalls, 1);
    QCOMPARE(ctrl.playbackSpeed, 0.75);
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "close"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM64Ui::qtFallbackExplainsInactiveSilenceSkip()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    ctrl.supportsSilenceSkip = false;
    ctrl.silenceSkipEnabled = true;
    ctrl.silenceSkipActive = false;
    harness.expose(&bridge, &ctrl);
    Host host;

    auto settingsComponent = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(settingsComponent->status() == QQmlComponent::Ready,
             qPrintable(settingsComponent->errorString()));
    std::unique_ptr<QQuickItem> settings(
        qobject_cast<QQuickItem*>(settingsComponent->create(harness.engine.rootContext())));
    QVERIFY(settings != nullptr);
    // Simulate the persisted [playback] silence_skip preference loaded from settings.
    settings->setProperty("silenceSkip", true);
    settings->setParentItem(host.window.contentItem());
    settings->setSize(QSizeF(1280, 760));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QQuickItem* settingsSwitch = findByName(settings.get(), QStringLiteral("settingsSilenceSkipSwitch"));
    QQuickItem* settingsStatus = findByName(settings.get(), QStringLiteral("settingsSilenceSkipStatus"));
    QVERIFY(settingsSwitch != nullptr);
    QVERIFY(settingsStatus != nullptr);
    QVERIFY(!settingsSwitch->property("enabled").toBool());
    QVERIFY(settingsSwitch->property("checked").toBool());
    QVERIFY(settingsStatus->isVisible());
    QVERIFY(!settingsStatus->property("text").toString().isEmpty());

    auto sheetComponent = harness.comp(QStringLiteral("NowPlayingSheet"));
    QVERIFY2(sheetComponent->status() == QQmlComponent::Ready,
             qPrintable(sheetComponent->errorString()));
    std::unique_ptr<QObject> sheet(sheetComponent->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    sheet->setProperty("parent", QVariant::fromValue<QObject*>(host.window.contentItem()));
    QQuickItem* sheetRoot = qvariant_cast<QQuickItem*>(sheet->property("contentItem"));
    QVERIFY(sheetRoot != nullptr);
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "open"));
    QTest::qWait(30);

    QQuickItem* sheetSwitch = findByName(sheetRoot, QStringLiteral("sheetSilenceSkipSwitch"));
    QQuickItem* sheetStatus = findByName(sheetRoot, QStringLiteral("sheetSilenceSkipStatus"));
    QVERIFY(sheetSwitch != nullptr);
    QVERIFY(sheetStatus != nullptr);
    QVERIFY(!sheetSwitch->property("enabled").toBool());
    QVERIFY(sheetStatus->isVisible());
    QVERIFY(!sheetStatus->property("text").toString().isEmpty());
    QVERIFY(QMetaObject::invokeMethod(sheet.get(), "close"));

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM64Ui)
#include "test_m64_ui.moc"
