#include "input_modality.h"

#include <QCoreApplication>
#include <QEvent>
#include <QFocusEvent>
#include <QGuiApplication>

namespace {
const QString kKeyboard = QStringLiteral("keyboard");
const QString kPointer = QStringLiteral("pointer");
const QString kUnknown = QStringLiteral("unknown");
} // namespace

InputModality::InputModality(QObject* parent) : QObject(parent) {
    if (auto* app = qobject_cast<QGuiApplication*>(QCoreApplication::instance())) {
        app->installEventFilter(this);
        m_filterInstalled = true;
    }
}

InputModality::~InputModality() {
    if (!m_filterInstalled) {
        return;
    }
    if (auto* app = qobject_cast<QGuiApplication*>(QCoreApplication::instance())) {
        app->removeEventFilter(this);
    }
}

void InputModality::noteKeyboardNavigation() {
    setMode(kKeyboard);
}

void InputModality::reset() {
    setMode(kUnknown);
}

void InputModality::setMode(const QString& mode) {
    if (m_mode == mode) {
        return;
    }
    m_mode = mode;
    emit modeChanged();
}

bool InputModality::eventFilter(QObject* watched, QEvent* event) {
    if (event == nullptr) {
        return QObject::eventFilter(watched, event);
    }
    switch (event->type()) {
    // Keyboard-first inputs. Shortcut events are included because Qt can deliver
    // an activated QML Shortcut without a preceding unhandled KeyPress.
    case QEvent::KeyPress:
    case QEvent::KeyRelease:
    case QEvent::Shortcut:
        noteKeyboardNavigation();
        break;

    // Pointer-like inputs. Hover/move is deliberately ignored: hovering must
    // never change the modality (UI M24: hovering never steals the ring).
    case QEvent::MouseButtonPress:
    case QEvent::MouseButtonDblClick:
    case QEvent::Wheel:
    case QEvent::TabletPress:
    case QEvent::TouchBegin:
    case QEvent::TouchUpdate:
        setMode(kPointer);
        break;

    // FocusReason is corroboration only. Programmatic forceActiveFocus() uses
    // OtherFocusReason and must keep the current modality (keyboard-first).
    case QEvent::FocusIn: {
        const auto* focusEvent = static_cast<const QFocusEvent*>(event);
        switch (focusEvent->reason()) {
        case Qt::TabFocusReason:
        case Qt::BacktabFocusReason:
        case Qt::ShortcutFocusReason:
        case Qt::PopupFocusReason:
            noteKeyboardNavigation();
            break;
        case Qt::MouseFocusReason:
            setMode(kPointer);
            break;
        default:
            break;
        }
        break;
    }

    case QEvent::WindowDeactivate:
    case QEvent::ApplicationDeactivate:
        reset();
        break;

    default:
        break;
    }
    return QObject::eventFilter(watched, event);
}
