#pragma once

#include <QObject>
#include <QString>

#include <memory>

class QLockFile;

// UI Milestone 68: one desktop instance, without a second IPC stack.
//
// A per-user QLockFile in the runtime directory guards the process. A second
// launch asks the first instance to raise itself through the already-running
// MPRIS service (QtDBus is already a dependency when available) and exits.
// There is no Qt Network dependency and no extra socket.

class SingleInstance : public QObject {
    Q_OBJECT

public:
    explicit SingleInstance(QObject* parent = nullptr);
    ~SingleInstance() override;

    bool acquire();
    bool notifyExistingInstance();
    QString lockPath() const { return m_lockPath; }

    void setLockPathForTesting(const QString& path) { m_lockPath = path; }
    void setServiceNameForTesting(const QString& name) { m_serviceName = name; }

signals:
    void activationRequested();

private:
    std::unique_ptr<QLockFile> m_lock;
    QString m_lockPath;
    QString m_serviceName{QStringLiteral("org.mpris.MediaPlayer2.peerpolis_music")};
};
