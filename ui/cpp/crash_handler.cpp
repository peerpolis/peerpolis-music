#include "crash_handler.h"

#include <QCoreApplication>
#include <QDateTime>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QRegularExpression>
#include <QSaveFile>
#include <QStandardPaths>
#include <QSysInfo>
#include <QTextStream>
#include <QtGlobal>

#include <array>
#include <atomic>
#include <csignal>
#include <cstdio>
#include <cstring>
#include <ctime>
#include <mutex>

#ifdef Q_OS_UNIX
#include <fcntl.h>
#include <unistd.h>
#endif
#if defined(Q_OS_LINUX) || defined(Q_OS_UNIX)
#if __has_include(<execinfo.h>)
#include <execinfo.h>
#define PEERPOLIS_HAS_BACKTRACE 1
#endif
#endif

#include "peerpolis_version.h"

namespace {

constexpr int kMaxLines = 100;
constexpr int kMaxLineChars = 512;
constexpr qint64 kMaxReportBytes = 64 * 1024;

std::array<std::array<char, kMaxLineChars>, kMaxLines> g_lines{};
std::atomic<int> g_lineCount{0};
std::atomic<int> g_nextLine{0};
std::mutex g_lineMutex;
CrashHandler* g_handler = nullptr;
char g_pendingDir[4096] = {0};
char g_osName[256] = {0};
char g_qtVersion[64] = {0};

QString scrubCrashText(QString text)
{
    static const QRegularExpression secretRe(
        QStringLiteral("(?i)\\b(passkey|pass_key|token|auth|apikey|api_key|secret|sig|signature|session_key|debrid_token)=([^\\s&\"'<>]+)"));
    static const QRegularExpression bearerRe(
        QStringLiteral("(?i)\\b(Bearer\\s+)[A-Za-z0-9._~+/=-]+"));
    static const QRegularExpression urlRe(
        QStringLiteral("(?i)\\b(?:https?|udp|wss?|ftp)://[^\\s\"'<>]+"));
    static const QRegularExpression pathRe(
        QStringLiteral("(?:[A-Za-z]:\\\\[^\\s\"'<>]+|/(?:[^\\s\"'<>/]+/)+[^\\s\"'<>]*)"));
    text.replace(secretRe, QStringLiteral("\\1=[REDACTED]"));
    text.replace(bearerRe, QStringLiteral("\\1[REDACTED]"));
    text.replace(urlRe, QStringLiteral("[redacted-url]"));
    text.replace(pathRe, QStringLiteral("[redacted-path]"));
    text.replace(QLatin1Char('\n'), QLatin1Char(' '));
    text.replace(QLatin1Char('\r'), QLatin1Char(' '));
    return text.simplified();
}

void writeAll(int fd, const char* data, std::size_t size)
{
#ifdef Q_OS_UNIX
    while (size > 0) {
        const ssize_t written = ::write(fd, data, size);
        if (written <= 0) {
            return;
        }
        data += written;
        size -= static_cast<std::size_t>(written);
    }
#else
    Q_UNUSED(fd);
    Q_UNUSED(data);
    Q_UNUSED(size);
#endif
}

void crashSignalHandler(int signalNumber)
{
#ifdef Q_OS_UNIX
    char path[4200];
    const int pid = static_cast<int>(::getpid());
    const long long now = static_cast<long long>(::time(nullptr));
    std::snprintf(path, sizeof(path), "%s/pending-%lld-%d.txt", g_pendingDir, now, pid);
    const int fd = ::open(path, O_WRONLY | O_CREAT | O_EXCL, 0600);
    if (fd >= 0) {
        char header[1024];
        const int headerLen = std::snprintf(
            header, sizeof(header),
            "PEERPOLIS MUSIC CRASH REPORT\n"
            "crash_version=1\n"
            "occurred_at_epoch=%lld\n"
            "signal=%d\n"
            "app_version=%s\n"
            "qt_version=%s\n"
            "os=%s\n"
            "--- log tail ---\n",
            now, signalNumber, PEERPOLIS_APP_VERSION, g_qtVersion, g_osName);
        if (headerLen > 0) {
            writeAll(fd, header, static_cast<std::size_t>(headerLen));
        }
        const int count = g_lineCount.load(std::memory_order_acquire);
        for (int i = 0; i < count; ++i) {
            const int idx = (g_nextLine.load(std::memory_order_acquire) - count + i + kMaxLines * 2) % kMaxLines;
            writeAll(fd, g_lines[static_cast<std::size_t>(idx)].data(),
                     std::strlen(g_lines[static_cast<std::size_t>(idx)].data()));
            writeAll(fd, "\n", 1);
        }
        writeAll(fd, "--- stack trace ---\n", std::strlen("--- stack trace ---\n"));
#ifdef PEERPOLIS_HAS_BACKTRACE
        void* frames[64];
        const int frameCount = backtrace(frames, 64);
        backtrace_symbols_fd(frames, frameCount, fd);
#endif
        ::close(fd);
    }
    ::signal(signalNumber, SIG_DFL);
    ::raise(signalNumber);
#endif
}

} // namespace

CrashHandler::CrashHandler(QObject* parent)
    : QObject(parent)
{
    m_configDir = QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation)
        + QStringLiteral("/peerpolis-music");
    m_dataDir = QStandardPaths::writableLocation(QStandardPaths::GenericDataLocation)
        + QStringLiteral("/peerpolis-music/crash");
    g_handler = this;
}

CrashHandler::~CrashHandler()
{
    if (g_handler == this) {
        g_handler = nullptr;
    }
}

void CrashHandler::appendLogLine(const QString& line)
{
    const QString scrubbed = scrubCrashText(line);
    if (scrubbed.isEmpty()) {
        return;
    }
    const QByteArray utf8 = scrubbed.toUtf8().left(kMaxLineChars - 1);
    std::lock_guard<std::mutex> lock(g_lineMutex);
    const int slot = g_nextLine.load(std::memory_order_relaxed);
    std::array<char, kMaxLineChars>& target = g_lines[static_cast<std::size_t>(slot)];
    std::memset(target.data(), 0, target.size());
    std::memcpy(target.data(), utf8.constData(), static_cast<std::size_t>(utf8.size()));
    g_nextLine.store((slot + 1) % kMaxLines, std::memory_order_release);
    const int count = g_lineCount.load(std::memory_order_relaxed);
    if (count < kMaxLines) {
        g_lineCount.store(count + 1, std::memory_order_release);
    }
}

QString CrashHandler::consentMarkerPath() const
{
    return m_configDir + QStringLiteral("/crash-reporting.enabled");
}

QString CrashHandler::pendingDirPath() const
{
    return m_dataDir;
}

void CrashHandler::setPathsForTesting(const QString& configDir, const QString& dataDir)
{
    m_configDir = configDir;
    m_dataDir = dataDir;
    refresh();
}

void CrashHandler::installIfConsented()
{
    m_enabled = QFile::exists(consentMarkerPath());
    if (m_enabled && !m_installed) {
        const QByteArray dirUtf8 = pendingDirPath().toUtf8();
        std::snprintf(g_pendingDir, sizeof(g_pendingDir), "%s", dirUtf8.constData());
        const QByteArray osUtf8 = QSysInfo::prettyProductName().toUtf8();
        std::snprintf(g_osName, sizeof(g_osName), "%s", osUtf8.constData());
        std::snprintf(g_qtVersion, sizeof(g_qtVersion), "%s", qVersion());
        QDir().mkpath(pendingDirPath());
        for (int sig : {SIGSEGV, SIGABRT, SIGBUS, SIGILL, SIGFPE}) {
            std::signal(sig, crashSignalHandler);
        }
        m_installed = true;
    }
    scanPending();
}

QString CrashHandler::signalName(int signalNumber)
{
    switch (signalNumber) {
    case SIGSEGV: return QStringLiteral("SIGSEGV");
    case SIGABRT: return QStringLiteral("SIGABRT");
    case SIGBUS: return QStringLiteral("SIGBUS");
    case SIGILL: return QStringLiteral("SIGILL");
    case SIGFPE: return QStringLiteral("SIGFPE");
    default: return QStringLiteral("SIG") + QString::number(signalNumber);
    }
}

QString CrashHandler::firstPendingFile() const
{
    return m_pendingFiles.isEmpty() ? QString() : m_pendingFiles.first();
}

void CrashHandler::scanPending()
{
    m_pendingFiles.clear();
    QDir dir(pendingDirPath());
    if (dir.exists()) {
        const QFileInfoList files = dir.entryInfoList({QStringLiteral("pending-*")}, QDir::Files, QDir::Time);
        for (const QFileInfo& info : files) {
            if (info.size() > kMaxReportBytes) {
                QFile::remove(info.absoluteFilePath());
                continue;
            }
            QFile probe(info.absoluteFilePath());
            if (!probe.open(QIODevice::ReadOnly)
                || !probe.read(64).startsWith("PEERPOLIS MUSIC CRASH REPORT")) {
                probe.close();
                QFile::remove(info.absoluteFilePath());
                continue;
            }
            probe.close();
            m_pendingFiles.append(info.absoluteFilePath());
        }
    }
    emit reportStateChanged();
}

void CrashHandler::refresh()
{
    const bool wasEnabled = m_enabled;
    m_enabled = QFile::exists(consentMarkerPath());
    if (m_enabled && !m_installed) {
        installIfConsented();
        return;
    }
    if (!m_enabled && m_installed) {
        for (int sig : {SIGSEGV, SIGABRT, SIGBUS, SIGILL, SIGFPE}) {
            std::signal(sig, SIG_DFL);
        }
        m_installed = false;
    }
    scanPending();
    if (wasEnabled != m_enabled) {
        emit reportStateChanged();
    }
}

QString CrashHandler::reportSummary() const
{
    if (m_pendingFiles.isEmpty()) {
        return {};
    }
    const QFileInfo info(m_pendingFiles.first());
    return tr("A crash report from %1 is available.").arg(info.lastModified().toString(QStringLiteral("yyyy-MM-dd HH:mm")));
}

QString CrashHandler::previewReport() const
{
    const QString path = firstPendingFile();
    if (path.isEmpty()) {
        return {};
    }
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly)) {
        return {};
    }
    const QByteArray raw = file.read(kMaxReportBytes);
    QString text = QString::fromUtf8(raw);
    text.replace(QRegularExpression(QStringLiteral("(?i)\\b(passkey|token|secret)=([^\\s&\"'<>]+)")),
                 QStringLiteral("\\1=[REDACTED]"));
    return text;
}

bool CrashHandler::saveReport(const QString& path)
{
    const QString source = firstPendingFile();
    if (source.isEmpty() || path.trimmed().isEmpty()) {
        return false;
    }
    QFile input(source);
    if (!input.open(QIODevice::ReadOnly)) {
        return false;
    }
    QSaveFile output(path);
    if (!output.open(QIODevice::WriteOnly)) {
        return false;
    }
    output.write(input.read(kMaxReportBytes));
    if (!output.commit()) {
        return false;
    }
    QFile::setPermissions(path, QFileDevice::ReadOwner | QFileDevice::WriteOwner);
    return true;
}

void CrashHandler::discardReport()
{
    for (const QString& path : m_pendingFiles) {
        QFile::remove(path);
    }
    m_pendingFiles.clear();
    emit reportStateChanged();
}

bool CrashHandler::writeReportForTesting(int signalNumber)
{
    const QString text = buildReport(signalNumber);
    if (text.isEmpty()) {
        return false;
    }
    QDir().mkpath(pendingDirPath());
    const QString path = pendingDirPath()
        + QStringLiteral("/pending-%1-%2.txt").arg(QDateTime::currentMSecsSinceEpoch()).arg(QCoreApplication::applicationPid());
    QFile file(path);
    if (!file.open(QIODevice::WriteOnly | QIODevice::Truncate)) {
        return false;
    }
    file.write(text.left(kMaxReportBytes).toUtf8());
    file.close();
    QFile::setPermissions(path, QFileDevice::ReadOwner | QFileDevice::WriteOwner);
    scanPending();
    return true;
}

QString CrashHandler::buildReport(int signalNumber) const
{
    if (!m_enabled) {
        return {};
    }
    QString report;
    report += QStringLiteral("PEERPOLIS MUSIC CRASH REPORT\n");
    report += QStringLiteral("crash_version=1\n");
    report += QStringLiteral("occurred_at=%1\n").arg(QDateTime::currentDateTimeUtc().toString(Qt::ISODate));
    report += QStringLiteral("signal=%1\n").arg(signalName(signalNumber));
    report += QStringLiteral("signal_number=%1\n").arg(signalNumber);
    report += QStringLiteral("app_version=%1\n").arg(QStringLiteral(PEERPOLIS_APP_VERSION));
    report += QStringLiteral("qt_version=%1\n").arg(QString::fromLatin1(qVersion()));
    report += QStringLiteral("os=%1\n").arg(QSysInfo::prettyProductName());
    report += QStringLiteral("--- log tail ---\n");
    const int count = g_lineCount.load(std::memory_order_acquire);
    for (int i = 0; i < count; ++i) {
        const int idx = (g_nextLine.load(std::memory_order_acquire) - count + i + kMaxLines * 2) % kMaxLines;
        report += QString::fromUtf8(g_lines[static_cast<std::size_t>(idx)].data()) + QLatin1Char('\n');
    }
    report += QStringLiteral("--- stack trace ---\n");
    report += QStringLiteral("(best-effort trace is captured when a fatal signal is raised)\n");
    return report;
}
