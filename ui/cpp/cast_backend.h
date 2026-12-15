#pragma once

#include <QLoggingCategory>
#include <QObject>
#include <QString>
#include <QVariantList>
#include <QVariantMap>

Q_DECLARE_LOGGING_CATEGORY(lcPeerPolisCast)

class CoreBridge;

// UI Milestone 66: the platform cast capability interface.
//
// GoCastBackend is the only available implementation since M66; it forwards
// every call to the Go core's `cast.*` commands and serves both DLNA and
// Chromecast devices (the transport is chosen inside Go). AirPlay remains an
// explicit UnavailableCastBackend: it reports why it cannot run instead of
// pretending to discover devices.
class CastBackend : public QObject {
    Q_OBJECT

public:
    // Go-backed transports (DLNA and Chromecast) share one backend; the device
    // kind is carried by the device list, not by the backend.
    enum class Kind { Go, AirPlay };

    explicit CastBackend(QObject* parent = nullptr) : QObject(parent) {}
    ~CastBackend() override = default;

    virtual Kind kind() const = 0;
    virtual bool available() const = 0;
    virtual QString unavailableReason() const = 0;
    virtual QString unavailableHint() const = 0;

    virtual void refreshStatus() = 0;
    virtual void discover() = 0;
    virtual void prepare(const QVariantMap& track) = 0;
    virtual void connectDevice(const QString& deviceUdn) = 0;
    virtual void start(const QString& prepareId, const QString& deviceUdn, qint64 positionMs,
                       bool localPaused) = 0;
    virtual void stop(const QString& reason) = 0;
    virtual void transport(const QString& action, qint64 positionMs) = 0;
    virtual void forgetLastDevice() {}
    virtual QVariantMap status() const = 0;

signals:
    void statusChanged(const QVariantMap& status);
    void devicesChanged(const QVariantList& devices);
    void discoveryFailed(const QString& code, const QString& message);
    void prepared(const QString& prepareId, const QString& title, qint64 durationMs);
    void connected(const QString& deviceName);
    void connectFailed(const QString& code, const QString& message);
    void prepareFailed(const QString& code, const QString& message);
    void started(const QString& deviceName, qint64 positionMs, qint64 durationMs = 0,
                 const QString& transport = QString());
    void startFailed(const QString& code, const QString& message, qint64 fallbackPositionMs);
    void transportChanged(const QString& transport, qint64 positionMs);
    void transportFailed(const QString& code, const QString& message);
    void stopFinished(qint64 lastPositionMs);
    void castStateChanged(const QVariantMap& state);
};

// UnavailableCastBackend truthfully reports a platform backend this build cannot
// provide. It never emits devices and never claims availability.
class UnavailableCastBackend : public CastBackend {
    Q_OBJECT

public:
    UnavailableCastBackend(Kind kind, QString reason, QString hint, QObject* parent = nullptr);

    Kind kind() const override { return m_kind; }
    bool available() const override { return false; }
    QString unavailableReason() const override { return m_reason; }
    QString unavailableHint() const override { return m_hint; }

    void refreshStatus() override {}
    void discover() override {}
    void prepare(const QVariantMap&) override {}
    void start(const QString&, const QString&, qint64, bool) override {}
    void stop(const QString&) override {}
    void transport(const QString&, qint64) override {}
    QVariantMap status() const override;

private:
    Kind m_kind;
    QString m_reason;
    QString m_hint;
};

// GoCastBackend delegates to the Go control point through the C-ABI bridge.
class GoCastBackend : public CastBackend {
    Q_OBJECT

public:
    explicit GoCastBackend(CoreBridge* bridge, QObject* parent = nullptr);

    Kind kind() const override { return Kind::Go; }
    bool available() const override;
    QString unavailableReason() const override;
    QString unavailableHint() const override;

    void refreshStatus() override;
    void discover() override;
    void prepare(const QVariantMap& track) override;
    void connectDevice(const QString& deviceUdn) override;
    void start(const QString& prepareId, const QString& deviceUdn, qint64 positionMs,
               bool localPaused) override;
    void stop(const QString& reason) override;
    void transport(const QString& action, qint64 positionMs) override;
    void forgetLastDevice() override;
    QVariantMap status() const override { return m_status; }

private slots:
    void onCallCompleted(const QString& requestId, const QString& method, bool ok,
                         const QVariant& data, const QString& error);
    void onCoreEvent(const QString& eventType, const QString& payloadJson);

private:
    void failForMethod(const QString& method, const QString& code, const QString& message);

    CoreBridge* m_bridge = nullptr;
    QVariantMap m_status;
};
