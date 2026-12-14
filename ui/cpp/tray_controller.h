#pragma once

#include <QObject>
#include <QString>
#include <QVector>

#include <functional>

class AudioController;
class CastController;

// UI Milestone 68: the tray is split into a testable controller (this file,
// Qt Core only) and a platform presenter (app-only, Qt Widgets). The
// controller owns menu/icon/tooltip policy and calls the same AudioController
// slots the keyboard shortcuts and MPRIS use; it never implements playback.

enum class TrayIconState {
    Idle,
    Playing,
    Paused,
};

struct TrayMenuAction {
    QString id;
    QString label;
    bool enabled = true;
    bool checkable = false;
    bool checked = false;
};

class TrayPresenter {
public:
    virtual ~TrayPresenter() = default;

    virtual bool available() const = 0;
    virtual void setIcon(TrayIconState state) = 0;
    virtual void setTooltip(const QString& text) = 0;
    virtual void setMenu(const QVector<TrayMenuAction>& actions) = 0;
    virtual void setActionHandler(std::function<void(const QString&)> handler) = 0;
    virtual void showMessage(const QString& title, const QString& body) = 0;
};

class TrayController : public QObject {
    Q_OBJECT

public:
    explicit TrayController(AudioController* audio, QObject* parent = nullptr);

    // The presenter is owned by the caller and must outlive the controller.
    void setPresenter(TrayPresenter* presenter);
    void setCastController(CastController* cast);

    bool available() const;
    TrayIconState iconState() const;
    QString tooltip() const;
    QVector<TrayMenuAction> menuActions() const;

    Q_INVOKABLE void triggerAction(const QString& id);
    Q_INVOKABLE void refresh();

    void setTooltipMaxLengthForTesting(int length) { m_tooltipMaxLength = length; }

signals:
    void showMainWindowRequested();
    void toggleMiniPlayerRequested();
    void quitRequested();

private:
    void rebuild();
    QString nowPlayingTitle() const;

    AudioController* m_audio{nullptr};
    CastController* m_cast{nullptr};
    TrayPresenter* m_presenter{nullptr};
    TrayIconState m_iconState{TrayIconState::Idle};
    QString m_tooltip;
    QVector<TrayMenuAction> m_actions;
    int m_tooltipMaxLength{120};
};
