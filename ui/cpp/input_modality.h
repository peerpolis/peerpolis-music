#pragma once

#include <QObject>
#include <QString>
#include <QtQml/qqmlregistration.h>

// UI Milestone 29 (D4): one window-owned input-modality signal consumed by the
// focus-ring components. It answers a single question — was the last meaningful
// input keyboard-like (keyboard, TV remote, key-mapped gamepad) or pointer-like
// (mouse, touch, pen)? Focus visuals show only in keyboard modality; the app is
// keyboard-first, so the initial mode is "keyboard" until a pointer/touch event
// or a window deactivation says otherwise.
//
// The class is intentionally a thin Qt event observer: no business logic, no
// dependencies beyond QtCore/QtGui, no QML state of its own.
class InputModality : public QObject {
    Q_OBJECT
    QML_ELEMENT
    QML_SINGLETON

    // "keyboard" | "pointer" | "unknown"
    Q_PROPERTY(QString mode READ mode NOTIFY modeChanged)
    Q_PROPERTY(bool keyboardActive READ keyboardActive NOTIFY modeChanged)

public:
    explicit InputModality(QObject* parent = nullptr);
    ~InputModality() override;

    QString mode() const { return m_mode; }
    bool keyboardActive() const { return m_mode == QStringLiteral("keyboard"); }

    // Explicit hook for a future gamepad/TV integration that does not deliver
    // Qt key events (e.g. a native gamepad manager). Today remotes/controllers
    // arrive as key events and need no call.
    Q_INVOKABLE void noteKeyboardNavigation();

    // Drops to the unknown state (rings hidden) until the next input event.
    // Used on window/application deactivation so a stale ring never reappears.
    Q_INVOKABLE void reset();

signals:
    void modeChanged();

protected:
    bool eventFilter(QObject* watched, QEvent* event) override;

private:
    void setMode(const QString& mode);

    QString m_mode{QStringLiteral("keyboard")};
    bool m_filterInstalled{false};
};
