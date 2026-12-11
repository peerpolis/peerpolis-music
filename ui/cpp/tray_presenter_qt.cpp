#include "tray_presenter_qt.h"

#include <QAction>
#include <QColor>
#include <QIcon>
#include <QMenu>
#include <QPainter>
#include <QPixmap>
#include <QPolygon>
#include <QSystemTrayIcon>

namespace {

QIcon makeTrayIcon(bool playing, const QColor& color)
{
    QPixmap pixmap(64, 64);
    pixmap.fill(Qt::transparent);
    QPainter painter(&pixmap);
    painter.setRenderHint(QPainter::Antialiasing, true);
    painter.setPen(Qt::NoPen);
    painter.setBrush(color);
    painter.drawEllipse(4, 4, 56, 56);
    painter.setBrush(QColor(255, 255, 255));
    if (playing) {
        QPolygon triangle;
        triangle << QPoint(25, 19) << QPoint(47, 32) << QPoint(25, 45);
        painter.drawPolygon(triangle);
    } else {
        painter.drawRoundedRect(QRectF(22, 20, 7, 24), 2, 2);
        painter.drawRoundedRect(QRectF(35, 20, 7, 24), 2, 2);
    }
    painter.end();
    return QIcon(pixmap);
}

} // namespace

QtTrayPresenter::QtTrayPresenter(QObject* parent)
    : QObject(parent)
    , m_playingIcon(makeTrayIcon(true, QColor(QStringLiteral("#1DB954"))))
    , m_pausedIcon(makeTrayIcon(false, QColor(QStringLiteral("#1DB954"))))
    , m_idleIcon(makeTrayIcon(false, QColor(QStringLiteral("#6B7280"))))
{
    if (!QSystemTrayIcon::isSystemTrayAvailable()) {
        return;
    }
    m_available = true;
    m_tray = new QSystemTrayIcon(m_idleIcon, this);
    m_menu = new QMenu();
    m_tray->setContextMenu(m_menu);
    connect(m_tray, &QSystemTrayIcon::activated, this, [this](QSystemTrayIcon::ActivationReason reason) {
        if ((reason == QSystemTrayIcon::Trigger || reason == QSystemTrayIcon::DoubleClick) && m_handler) {
            m_handler(QStringLiteral("show_main"));
        }
    });
    m_tray->show();
}

QtTrayPresenter::~QtTrayPresenter()
{
    if (m_tray != nullptr) {
        m_tray->hide();
    }
    delete m_menu;
}

bool QtTrayPresenter::available() const
{
    return m_available && m_tray != nullptr;
}

void QtTrayPresenter::setIcon(TrayIconState state)
{
    if (m_tray == nullptr) {
        return;
    }
    switch (state) {
    case TrayIconState::Playing:
        m_tray->setIcon(m_playingIcon);
        break;
    case TrayIconState::Paused:
        m_tray->setIcon(m_pausedIcon);
        break;
    case TrayIconState::Idle:
        m_tray->setIcon(m_idleIcon);
        break;
    }
}

void QtTrayPresenter::setTooltip(const QString& text)
{
    if (m_tray != nullptr) {
        m_tray->setToolTip(text);
    }
}

void QtTrayPresenter::setMenu(const QVector<TrayMenuAction>& actions)
{
    m_actions = actions;
    rebuildMenu();
}

void QtTrayPresenter::setActionHandler(std::function<void(const QString&)> handler)
{
    m_handler = std::move(handler);
}

void QtTrayPresenter::showMessage(const QString& title, const QString& body)
{
    if (m_tray != nullptr) {
        m_tray->showMessage(title, body, QSystemTrayIcon::Information, 5000);
    }
}

void QtTrayPresenter::rebuildMenu()
{
    if (m_menu == nullptr) {
        return;
    }
    m_menu->clear();
    for (const TrayMenuAction& action : m_actions) {
        QAction* item = m_menu->addAction(action.label);
        item->setEnabled(action.enabled);
        item->setCheckable(action.checkable);
        item->setChecked(action.checked);
        const QString id = action.id;
        connect(item, &QAction::triggered, this, [this, id]() {
            if (m_handler) {
                m_handler(id);
            }
        });
    }
}
