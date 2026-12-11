#pragma once

#include <QHash>
#include <QObject>
#include <QString>

#include <functional>
#include <memory>

// UI Milestone 68: actionable-only OS notifications.
//
// The policy (dedupe, rate limits, title privacy, active-window suppression)
// lives here and is unit-tested with a fake backend. The platform backend is
// chosen at startup: org.freedesktop.Notifications over D-Bus, a tray balloon,
// or nothing (in-app toasts remain the fallback for the user-visible event).

class NotificationBackend {
public:
    virtual ~NotificationBackend() = default;

    virtual QString name() const = 0;
    virtual bool available() const = 0;
    virtual void show(const QString& summary, const QString& body, const QString& dedupeKey) = 0;
};

class NullNotificationBackend : public NotificationBackend {
public:
    QString name() const override { return QStringLiteral("none"); }
    bool available() const override { return false; }
    void show(const QString&, const QString&, const QString&) override {}
};

class DBusNotificationBackend : public NotificationBackend {
public:
    DBusNotificationBackend();
    ~DBusNotificationBackend() override;

    QString name() const override;
    bool available() const override;
    void show(const QString& summary, const QString& body, const QString& dedupeKey) override;
};

class Notifier : public QObject {
    Q_OBJECT

public:
    enum class Event {
        DownloadFinished,
        DownloadFailed,
        PlaybackError,
        UpdateAvailable,
    };

    explicit Notifier(QObject* parent = nullptr);

    void setBackend(std::unique_ptr<NotificationBackend> backend);
    void setTrayFallback(std::function<void(const QString&, const QString&)> fallback);
    void applySettings(const QVariantMap& desktop);

    void setWindowActive(bool active);
    bool windowActive() const { return m_windowActive; }

    void notifyDownloadFinished(const QVariantMap& scope);
    void notifyDownloadFailed(const QVariantMap& scope);
    void notifyPlaybackError();
    void notifyUpdateAvailable(const QString& version, bool verified);
    void notifyCloseToTray();

    QString backendName() const;
    bool available() const;

    // Deterministic test seams.
    void setNowForTesting(std::function<qint64()> now) { m_now = std::move(now); }
    void setAggregationWindowMsForTesting(int ms) { m_aggregationMs = ms; }
    void flushPendingDownloadsForTesting() { flushPendingDownloads(); }
    void resetForTesting();
    int dedupeSizeForTesting() const { return m_seen.size(); }

private:
    bool allowed(Event event) const;
    void show(const QString& summary, const QString& body, const QString& dedupeKey);
    void flushPendingDownloads();
    QString pendingDownloadTitle() const;
    qint64 nowMs() const;
    static QString scopeKey(const QVariantMap& scope);
    static QString scopeTitle(const QVariantMap& scope);

    std::unique_ptr<NotificationBackend> m_backend;
    std::function<void(const QString&, const QString&)> m_trayFallback;
    std::function<qint64()> m_now;

    bool m_enabled{true};
    bool m_downloads{true};
    bool m_errors{true};
    bool m_updates{true};
    bool m_titles{false};
    bool m_windowActive{false};

    QHash<QString, qint64> m_seen;
    qint64 m_lastDownloadMs{-1};
    qint64 m_lastFailureMs{-1};
    qint64 m_lastPlaybackErrorMs{-1};
    qint64 m_lastUpdateMs{-1};
    int m_playbackErrorsThisHour{0};
    qint64 m_playbackErrorWindowStartMs{0};

    int m_pendingDownloads{0};
    QString m_pendingTitle;
    int m_aggregationMs{5000};

    class PendingTimer;
    PendingTimer* m_pendingTimer{nullptr};
};
