// UI Milestone 29 offscreen focus-modality suite (plan §5.6).
//
// Proves the white window border cannot be produced by the transient window
// indicator, that pointer/touch focus changes never draw rings, and that
// keyboard / TV-remote / key-mapped gamepad input keeps the M16 dual ring.

#include "test_keyboard_harness.h"

#include <QCoreApplication>
#include <QEvent>
#include <QPointingDevice>
#include <QtTest/QtTest>

using namespace m16;

namespace {

QQuickItem* indicatorRing(QQuickWindow* window) {
    return window ? window->findChild<QQuickItem*>(QStringLiteral("focusIndicatorRing")) : nullptr;
}

QPoint windowPointFor(QQuickWindow* window, QQuickItem* item) {
    if (!window || !item || !window->contentItem()) {
        return {};
    }
    const QPointF p = item->mapToItem(window->contentItem(), QPointF(item->width() / 2.0, item->height() / 2.0));
    return p.toPoint();
}

} // namespace

class TestM29Focus : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    // The window root is Qt's fallback focused item on activation. The predicate
    // must reject it and no window-filling ring may be created (the reported bug).
    void initialRootFocusDrawsNoWindowRing() {
        MainFixture f;
        QVERIFY(f.init());

        QQuickItem* indicator = f.findItem(QStringLiteral("focusIndicator"));
        QVERIFY(indicator != nullptr);
        QObject* modality = f.harness.singleton(QStringLiteral("InputModality"));
        QVERIFY2(modality != nullptr, "InputModality singleton is not registered");

        f.window->contentItem()->forceActiveFocus();
        f.waitSettled();

        QCOMPARE(modality->property("mode").toString(), QStringLiteral("keyboard"));
        QVERIFY2(indicator->property("target").value<QObject*>() == nullptr,
                 "window root focus must not create a focus indicator ring");
        QVERIFY2(indicatorRing(f.window) == nullptr, "no transient ring may exist for the window root");

        QVariant shown;
        const bool invoked = QMetaObject::invokeMethod(
            f.window, "shouldShowFocusIndicator", Q_RETURN_ARG(QVariant, shown),
            Q_ARG(QVariant, QVariant::fromValue(static_cast<QObject*>(f.window->contentItem()))));
        QVERIFY(invoked);
        QVERIFY2(!shown.toBool(), "window root item must be rejected by shouldShowFocusIndicator");

        verifyNoWarnings(f.harness.warnings);
    }

    // Mouse focus changes must not ring controls; keyboard restores the ring.
    void pointerFocusNeverShowsRings() {
        MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.navigateTo(QStringLiteral("Settings")));

        QObject* modality = f.harness.singleton(QStringLiteral("InputModality"));
        QVERIFY(modality != nullptr);
        QQuickItem* indicator = f.findItem(QStringLiteral("focusIndicator"));
        QQuickItem* debugSwitch = f.findItem(QStringLiteral("settingsDebugModeSwitch"));
        QVERIFY(indicator != nullptr);
        QVERIFY(debugSwitch != nullptr);

        // Programmatic keyboard-first focus draws a ring.
        debugSwitch->forceActiveFocus();
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("keyboard"));
        QCOMPARE(indicator->property("target").value<QObject*>(), static_cast<QObject*>(debugSwitch));
        QVERIFY(indicatorRing(f.window) != nullptr);

        // A pointer press flips modality before/with the focus change: no ring.
        QTest::mouseClick(f.window, Qt::LeftButton, Qt::NoModifier, windowPointFor(f.window, debugSwitch));
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("pointer"));
        QVERIFY2(indicator->property("target").value<QObject*>() == nullptr,
                 "pointer focus must clear the focus indicator");
        QVERIFY2(indicatorRing(f.window) == nullptr, "pointer focus must not keep a transient ring");

        // Keyboard input restores the ring on the focused control.
        QTest::keyClick(f.window, Qt::Key_Down);
        debugSwitch->forceActiveFocus();
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("keyboard"));
        QCOMPARE(indicator->property("target").value<QObject*>(), static_cast<QObject*>(debugSwitch));
        QVERIFY(indicatorRing(f.window) != nullptr);

        verifyNoWarnings(f.harness.warnings);
    }

    // Touch is pointer-like even when the platform synthesizes mouse presses.
    void touchSuppressesRings() {
        MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.navigateTo(QStringLiteral("Settings")));

        QObject* modality = f.harness.singleton(QStringLiteral("InputModality"));
        QVERIFY(modality != nullptr);
        QQuickItem* debugSwitch = f.findItem(QStringLiteral("settingsDebugModeSwitch"));
        QQuickItem* indicator = f.findItem(QStringLiteral("focusIndicator"));
        QVERIFY(debugSwitch != nullptr);
        QVERIFY(indicator != nullptr);

        debugSwitch->forceActiveFocus();
        f.waitSettled();
        QCOMPARE(indicator->property("target").value<QObject*>(), static_cast<QObject*>(debugSwitch));

        QPointingDevice touchDevice(QStringLiteral("m29-touch"), 1, QInputDevice::DeviceType::TouchScreen,
                                    QPointingDevice::PointerType::Finger,
                                    QInputDevice::Capability::Position, 1, 0);
        QTest::touchEvent(f.window, &touchDevice).press(0, windowPointFor(f.window, debugSwitch));
        f.waitSettled();

        QCOMPARE(modality->property("mode").toString(), QStringLiteral("pointer"));
        QVERIFY2(indicator->property("target").value<QObject*>() == nullptr,
                 "touch input must never show a focus ring");
        QVERIFY(indicatorRing(f.window) == nullptr);

        verifyNoWarnings(f.harness.warnings);
    }

    // TV remotes and key-mapped gamepads arrive as key events: rings keep working.
    void gamepadRemoteKeysRestoreKeyboardRings() {
        MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.navigateTo(QStringLiteral("Settings")));

        QObject* modality = f.harness.singleton(QStringLiteral("InputModality"));
        QVERIFY(modality != nullptr);
        QQuickItem* debugSwitch = f.findItem(QStringLiteral("settingsDebugModeSwitch"));
        QVERIFY(debugSwitch != nullptr);

        // First make it pointer, then drive navigation with remote/controller keys.
        QTest::mouseClick(f.window, Qt::LeftButton, Qt::NoModifier, windowPointFor(f.window, debugSwitch));
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("pointer"));

        QTest::keyClick(f.window, Qt::Key_Down);
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("keyboard"));
        QVERIFY(modality->property("keyboardActive").toBool());
        QTest::keyClick(f.window, Qt::Key_Return);
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("keyboard"));

        verifyNoWarnings(f.harness.warnings);
    }

    // Losing activation hides rings; returning must not resurrect a stale ring.
    void windowDeactivateHidesRingUntilNextInput() {
        MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.navigateTo(QStringLiteral("Settings")));

        QObject* modality = f.harness.singleton(QStringLiteral("InputModality"));
        QVERIFY(modality != nullptr);
        QQuickItem* indicator = f.findItem(QStringLiteral("focusIndicator"));
        QQuickItem* debugSwitch = f.findItem(QStringLiteral("settingsDebugModeSwitch"));
        QVERIFY(indicator != nullptr);
        QVERIFY(debugSwitch != nullptr);

        debugSwitch->forceActiveFocus();
        f.waitSettled();
        QVERIFY(indicatorRing(f.window) != nullptr);

        QEvent deactivate(QEvent::WindowDeactivate);
        QCoreApplication::sendEvent(f.window, &deactivate);
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("unknown"));
        QVERIFY2(indicator->property("target").value<QObject*>() == nullptr,
                 "deactivated window must not keep a focus ring");

        QEvent activate(QEvent::WindowActivate);
        QCoreApplication::sendEvent(f.window, &activate);
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("unknown"));
        QVERIFY(indicator->property("target").value<QObject*>() == nullptr);

        QTest::keyClick(f.window, Qt::Key_Tab);
        f.waitSettled();
        QCOMPARE(modality->property("mode").toString(), QStringLiteral("keyboard"));
        QVERIFY2(indicator->property("target").value<QObject*>() != nullptr,
                 "first keyboard input must restore the ring");

        verifyNoWarnings(f.harness.warnings);
    }
};

QTEST_MAIN(TestM29Focus)
#include "test_m29_focus_ui.moc"
