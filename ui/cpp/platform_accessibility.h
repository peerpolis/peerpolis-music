#pragma once

#include <QObject>
#include <QString>

// UI Milestone 81: thin, read-only bridge between the platform's accessibility
// preferences and QML.
//
// Qt exposes these hints through QStyleHints::accessibility() from Qt 6.10
// (contrast) and Qt 6.12 (motion). Older builds report false, so the karaoke
// surface falls back to its always-accessible presentation instead of inventing
// an in-app preference. This adapter holds no state and no business logic.
class PlatformAccessibility : public QObject {
    Q_OBJECT
    Q_PROPERTY(bool reduceMotion READ reduceMotion NOTIFY reduceMotionChanged)
    Q_PROPERTY(bool highContrast READ highContrast NOTIFY highContrastChanged)
    Q_PROPERTY(QString source READ source CONSTANT)

public:
    explicit PlatformAccessibility(QObject* parent = nullptr);

    bool reduceMotion() const;
    bool highContrast() const;
    QString source() const;

signals:
    void reduceMotionChanged();
    void highContrastChanged();

private:
    void connectPlatformHints();
};
