#pragma once

#include <QObject>
#include <QString>
#include <QVariantMap>

#include <functional>

// UI Milestone 68: presentation-side state for the Go update check.
//
// The Go core owns fetching, signature verification and version comparison.
// This class only maps the reply to the §5.5 states, keeps the last result for
// the Settings card, and emits one signal when a newer release should raise an
// OS notification. It never downloads or installs anything.

class UpdateChecker : public QObject {
    Q_OBJECT

public:
    using Rpc = std::function<QString(const QString& method, const QVariantMap& params)>;

    explicit UpdateChecker(QObject* parent = nullptr);

    void setRpc(Rpc rpc) { m_rpc = std::move(rpc); }
    void setChannel(const QString& channel);
    void setCheckEnabled(bool enabled);

    Q_INVOKABLE void check(bool force = false);
    void handleReply(const QString& requestId, const QString& method, bool ok, const QVariant& data, const QString& error);

    QString state() const { return m_state; }
    QString reason() const { return m_reason; }
    QString latestVersion() const { return m_latestVersion; }
    QString signatureStatus() const { return m_signatureStatus; }
    QString downloadUrl() const { return m_downloadUrl; }
    QString message() const { return m_message; }
    QString currentVersion() const { return m_currentVersion; }
    QString channel() const { return m_channel; }
    bool checkEnabled() const { return m_checkEnabled; }
    bool inFlight() const { return !m_requestId.isEmpty(); }

    void resetForTesting();

    // Only the constructed GitHub release page may ever be opened.
    static bool isAllowedDownloadUrl(const QString& url);

signals:
    void changed();
    void updateAvailable(const QString& version, bool verified);

private:
    void applyMap(const QVariantMap& data);

    Rpc m_rpc;
    QString m_requestId;
    QString m_state{QStringLiteral("not_checked")};
    QString m_reason;
    QString m_latestVersion;
    QString m_signatureStatus;
    QString m_downloadUrl;
    QString m_message;
    QString m_currentVersion;
    QString m_channel{QStringLiteral("stable")};
    bool m_checkEnabled{false};
};
