// UI Milestone 68: opt-in, local-only crash reports.
//
// Deterministic: the handler's formatted-write seam is used instead of a real
// signal, and consent is driven by the same marker file the Go settings
// handler writes.

#include "crash_handler.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QTemporaryDir>
#include <QtTest/QtTest>

#include <csignal>

namespace {

QString writeConsent(const QString& configDir)
{
    QDir().mkpath(configDir);
    const QString path = configDir + QStringLiteral("/crash-reporting.enabled");
    QFile file(path);
    if (!file.open(QIODevice::WriteOnly | QIODevice::Truncate)) return {};
    file.write("1\n");
    file.close();
    return path;
}

} // namespace

class TestM68CrashReportLocalOnly : public QObject {
    Q_OBJECT

private slots:
    void consentOffCapturesNothing();
    void consentOnWritesBoundedReport();
    void noEnvironmentOrArgv();
    void corruptReportDiscarded();
    void previewSaveDelete();
};

void TestM68CrashReportLocalOnly::consentOffCapturesNothing()
{
    QTemporaryDir dir;
    const QString configDir = dir.filePath(QStringLiteral("config"));
    const QString dataDir = dir.filePath(QStringLiteral("data/crash"));
    CrashHandler handler;
    handler.setPathsForTesting(configDir, dataDir);
    handler.installIfConsented();
    QVERIFY(!handler.enabled());
    QVERIFY(!handler.writeReportForTesting(SIGSEGV));
    QVERIFY(!handler.reportAvailable());
    QVERIFY(!QDir(dataDir).exists());
}

void TestM68CrashReportLocalOnly::consentOnWritesBoundedReport()
{
    QTemporaryDir dir;
    const QString configDir = dir.filePath(QStringLiteral("config"));
    const QString dataDir = dir.filePath(QStringLiteral("data/crash"));
    QVERIFY(!writeConsent(configDir).isEmpty());
    CrashHandler handler;
    handler.setPathsForTesting(configDir, dataDir);
    handler.installIfConsented();
    QVERIFY(handler.enabled());

    CrashHandler::appendLogLine(QStringLiteral("2026-12-11T15:00:00Z [WARN] [qml/QML/Qt] failed /home/alice/Music/private.flac token=SECRET-LOG https://tracker.example/announce?passkey=SECRET-URL"));
    QVERIFY(handler.writeReportForTesting(SIGSEGV));
    QVERIFY(handler.reportAvailable());
    const QString preview = handler.previewReport();
    QVERIFY(preview.contains(QStringLiteral("PEERPOLIS MUSIC CRASH REPORT")));
    QVERIFY(preview.contains(QStringLiteral("SIGSEGV")));
    QVERIFY(preview.contains(QStringLiteral("app_version=")));
    QVERIFY(preview.contains(QStringLiteral("qt_version=")));
    QVERIFY(preview.contains(QStringLiteral("[redacted-path]")));
    QVERIFY(!preview.contains(QStringLiteral("SECRET-LOG")));
    QVERIFY(!preview.contains(QStringLiteral("SECRET-URL")));
    QVERIFY(!preview.contains(QStringLiteral("/home/alice")));
    QVERIFY(!preview.contains(QStringLiteral("tracker.example")));
    QVERIFY(preview.toUtf8().size() <= 64 * 1024);

    const QString first = QDir(dataDir).entryList({QStringLiteral("pending-*")}, QDir::Files).value(0);
    QVERIFY(!first.isEmpty());
    const QFileInfo info(QDir(dataDir).filePath(first));
    QCOMPARE(info.size() <= 64 * 1024, true);
    QVERIFY((info.permissions() & QFileDevice::ReadOwner) != 0);
}

void TestM68CrashReportLocalOnly::noEnvironmentOrArgv()
{
    qputenv("SECRET_TOKEN", "ENV-SECRET");
    QTemporaryDir dir;
    const QString configDir = dir.filePath(QStringLiteral("config"));
    QVERIFY(!writeConsent(configDir).isEmpty());
    CrashHandler handler;
    handler.setPathsForTesting(configDir, dir.filePath(QStringLiteral("data/crash")));
    handler.installIfConsented();
    CrashHandler::appendLogLine(QStringLiteral("ordinary line"));
    QVERIFY(handler.writeReportForTesting(SIGABRT));
    const QString preview = handler.previewReport();
    QVERIFY(!preview.contains(QStringLiteral("ENV-SECRET")));
    QVERIFY(!preview.contains(QStringLiteral("SECRET_TOKEN")));
    qunsetenv("SECRET_TOKEN");
}

void TestM68CrashReportLocalOnly::corruptReportDiscarded()
{
    QTemporaryDir dir;
    const QString configDir = dir.filePath(QStringLiteral("config"));
    const QString dataDir = dir.filePath(QStringLiteral("data/crash"));
    QVERIFY(!writeConsent(configDir).isEmpty());
    QDir().mkpath(dataDir);
    QFile corrupt(dataDir + QStringLiteral("/pending-1-1.txt"));
    QVERIFY(corrupt.open(QIODevice::WriteOnly));
    corrupt.write("not a crash report");
    corrupt.close();

    CrashHandler handler;
    handler.setPathsForTesting(configDir, dataDir);
    handler.installIfConsented();
    QVERIFY(!handler.reportAvailable());
    QVERIFY(!QFile::exists(dataDir + QStringLiteral("/pending-1-1.txt")));
}

void TestM68CrashReportLocalOnly::previewSaveDelete()
{
    QTemporaryDir dir;
    const QString configDir = dir.filePath(QStringLiteral("config"));
    const QString dataDir = dir.filePath(QStringLiteral("data/crash"));
    QVERIFY(!writeConsent(configDir).isEmpty());
    CrashHandler handler;
    handler.setPathsForTesting(configDir, dataDir);
    handler.installIfConsented();
    CrashHandler::appendLogLine(QStringLiteral("line one"));
    QVERIFY(handler.writeReportForTesting(SIGFPE));
    const QString preview = handler.previewReport();
    QVERIFY(!preview.isEmpty());

    const QString saved = dir.filePath(QStringLiteral("saved-report.txt"));
    QVERIFY(handler.saveReport(saved));
    QFile savedFile(saved);
    QVERIFY(savedFile.open(QIODevice::ReadOnly));
    QCOMPARE(QString::fromUtf8(savedFile.readAll()), preview);
    savedFile.close();
    QVERIFY((QFileInfo(saved).permissions() & QFileDevice::ReadOwner) != 0);

    handler.discardReport();
    QVERIFY(!handler.reportAvailable());
    QVERIFY(handler.previewReport().isEmpty());
}

QTEST_GUILESS_MAIN(TestM68CrashReportLocalOnly)
#include "test_m68_crash.moc"
