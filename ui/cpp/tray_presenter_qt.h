#pragma once

#include "tray_controller.h"

#include <QIcon>
#include <QObject>

#include <functional>
#include <memory>

class QAction;
class QMenu;
class QSystemTrayIcon;

// UI Milestone 68: the only Qt Widgets file. Compiled into the desktop
// executable when Qt6::Widgets is available (PEERPOLIS_HAS_TRAY); all policy
// and tests stay in TrayController and never touch QSystemTrayIcon.

class QtTrayPresenter : public QObject, public TrayPresenter {
    Q_OBJECT

public:
    explicit QtTrayPresenter(QObject* parent = nullptr);
    ~QtTrayPresenter() override;

    bool available() const override;
    void setIcon(TrayIconState state) override;
    void setTooltip(const QString& text) override;
    void setMenu(const QVector<TrayMenuAction>& actions) override;
    void setActionHandler(std::function<void(const QString&)> handler) override;
    void showMessage(const QString& title, const QString& body) override;

private:
    void rebuildMenu();

    QSystemTrayIcon* m_tray{nullptr};
    QMenu* m_menu{nullptr};
    std::function<void(const QString&)> m_handler;
    QVector<TrayMenuAction> m_actions;
    QIcon m_playingIcon;
    QIcon m_pausedIcon;
    QIcon m_idleIcon;
    bool m_available{false};
};
