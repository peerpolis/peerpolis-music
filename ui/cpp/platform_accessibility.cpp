#include "platform_accessibility.h"

#include <QGuiApplication>
#include <QStyleHints>

#if QT_VERSION >= QT_VERSION_CHECK(6, 10, 0)
#include <QAccessibilityHints>
#endif

PlatformAccessibility::PlatformAccessibility(QObject* parent)
    : QObject(parent) {
    connectPlatformHints();
}

bool PlatformAccessibility::reduceMotion() const {
#if QT_VERSION >= QT_VERSION_CHECK(6, 12, 0)
    const QAccessibilityHints* hints = QGuiApplication::styleHints()->accessibility();
    return hints != nullptr && hints->motionPreference() == Qt::MotionPreference::ReducedMotion;
#else
    return false;
#endif
}

bool PlatformAccessibility::highContrast() const {
#if QT_VERSION >= QT_VERSION_CHECK(6, 10, 0)
    const QAccessibilityHints* hints = QGuiApplication::styleHints()->accessibility();
    return hints != nullptr && hints->contrastPreference() == Qt::ContrastPreference::HighContrast;
#else
    return false;
#endif
}

QString PlatformAccessibility::source() const {
#if QT_VERSION >= QT_VERSION_CHECK(6, 12, 0)
    return QStringLiteral("qt-stylehints");
#elif QT_VERSION >= QT_VERSION_CHECK(6, 10, 0)
    return QStringLiteral("qt-stylehints-contrast-only");
#else
    return QStringLiteral("unavailable");
#endif
}

void PlatformAccessibility::connectPlatformHints() {
#if QT_VERSION >= QT_VERSION_CHECK(6, 10, 0)
    const QAccessibilityHints* hints = QGuiApplication::styleHints()->accessibility();
    if (hints == nullptr) {
        return;
    }
#if QT_VERSION >= QT_VERSION_CHECK(6, 12, 0)
    connect(hints, &QAccessibilityHints::motionPreferenceChanged, this,
            [this](Qt::MotionPreference) { emit reduceMotionChanged(); });
#endif
    connect(hints, &QAccessibilityHints::contrastPreferenceChanged, this,
            [this](Qt::ContrastPreference) { emit highContrastChanged(); });
#endif
}
