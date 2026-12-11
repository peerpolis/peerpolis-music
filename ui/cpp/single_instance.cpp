#include "single_instance.h"

#include <QDir>
#include <QFileInfo>
#include <QLockFile>
#include <QStandardPaths>

#ifdef PEERPOLIS_HAS_DBUS
#include <QDBusConnection>
#include <QDBusConnectionInterface>
#include <QDBusInterface>
#endif

#ifdef Q_OS_UNIX
#include <unistd.h>
#endif

SingleInstance::SingleInstance(QObject* parent)
    : QObject(parent)
{
    QString runtime = QStandardPaths::writableLocation(QStandardPaths::RuntimeLocation);
    if (runtime.trimmed().isEmpty()) {
        runtime = QStandardPaths::writableLocation(QStandardPaths::TempLocation);
    }
    if (runtime.trimmed().isEmpty()) {
        runtime = QDir::tempPath();
    }
    quint64 uid = 0;
#ifdef Q_OS_UNIX
    uid = static_cast<quint64>(::getuid());
#endif
    m_lockPath = runtime + QStringLiteral("/peerpolis-music-%1.lock").arg(uid);
}

SingleInstance::~SingleInstance() = default;

bool SingleInstance::acquire()
{
    QDir().mkpath(QFileInfo(m_lockPath).absolutePath());
    m_lock = std::make_unique<QLockFile>(m_lockPath);
    m_lock->setStaleLockTime(30000);
    if (m_lock->tryLock(0)) {
        return true;
    }
    if (m_lock->error() == QLockFile::LockFailedError && m_lock->removeStaleLockFile()) {
        m_lock = std::make_unique<QLockFile>(m_lockPath);
        m_lock->setStaleLockTime(30000);
        return m_lock->tryLock(0);
    }
    return false;
}

bool SingleInstance::notifyExistingInstance()
{
#ifdef PEERPOLIS_HAS_DBUS
    const QDBusConnection bus = QDBusConnection::sessionBus();
    const QDBusConnectionInterface* busIface = bus.interface();
    if (busIface == nullptr || !busIface->isServiceRegistered(m_serviceName)) {
        return false;
    }
    QDBusInterface iface(m_serviceName,
                         QStringLiteral("/org/mpris/MediaPlayer2"),
                         QStringLiteral("org.mpris.MediaPlayer2"),
                         bus);
    if (!iface.isValid()) {
        return false;
    }
    const auto reply = iface.call(QStringLiteral("Raise"));
    return reply.type() != QDBusMessage::ErrorMessage;
#else
    return false;
#endif
}
