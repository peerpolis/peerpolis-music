#pragma once

#include <QObject>
#include <QString>
#include <QStringList>

// UI Milestone 68: opt-in, local-only crash reports.
//
// "Off" means nothing is captured: the signal handlers are installed only when
// the consent marker written by the Go settings handler exists. A fatal signal
// writes a bounded text report (signal, versions, redacted log tail and a
// best-effort stack trace) and re-raises so the OS core-dump policy still
// applies. Nothing is uploaded; the next launch offers Preview / Save / Delete.

class CrashHandler : public QObject {
    Q_OBJECT
    Q_PROPERTY(bool enabled READ enabled NOTIFY reportStateChanged)
    Q_PROPERTY(bool reportAvailable READ reportAvailable NOTIFY reportStateChanged)
    Q_PROPERTY(QString reportSummary READ reportSummary NOTIFY reportStateChanged)

public:
    explicit CrashHandler(QObject* parent = nullptr);
    ~CrashHandler() override;

    // Called from the Qt message handler on every line. Thread-safe and
    // bounded; redacts credentials, URLs and absolute paths before storing.
    static void appendLogLine(const QString& line);

    void installIfConsented();
    void refresh();

    bool enabled() const { return m_enabled; }
    bool reportAvailable() const { return !m_pendingFiles.isEmpty(); }
    QString reportSummary() const;

    Q_INVOKABLE QString previewReport() const;
    Q_INVOKABLE bool saveReport(const QString& path);
    Q_INVOKABLE void discardReport();

    // Deterministic seam used by m68_crash: formats and writes a report
    // without raising a signal.
    bool writeReportForTesting(int signalNumber);

    void setPathsForTesting(const QString& configDir, const QString& dataDir);

signals:
    void reportStateChanged();

private:
    QString consentMarkerPath() const;
    QString pendingDirPath() const;
    QString firstPendingFile() const;
    void scanPending();
    QString buildReport(int signalNumber) const;
    static QString signalName(int signalNumber);

    QString m_configDir;
    QString m_dataDir;
    bool m_enabled{false};
    bool m_installed{false};
    QStringList m_pendingFiles;
};
