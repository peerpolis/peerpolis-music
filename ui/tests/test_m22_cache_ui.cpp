// UI Milestone 22 offscreen QML tests: progress-card phases, progress-card actions and
// the album auto-cache / warmup badge copy.
//
// Scope note (§8.3):
//   * Component-level rows live here: T-C1 (warmup copy), T-C3 (auto-cache live copy),
//     T-C5 (no job -> no badge) and the §4.2 phase/action contract of the progress card.
//   * T-C2 / T-C6 / T-C7 and the dialog badges (T-C4) are AlbumView / AlbumSourcesDialog
//     integration rows: they depend on wiring owned by `test_m22_ui` (album-dev) and
//     `test_m22_dialog_ui` (dialog-dev), so they are asserted there rather than by editing
//     files outside this task's write scope.
//
// The components are mounted directly in a headless QQuickWindow with the shared
// StubCoreBridge / StubAudioController doubles. No live core, no providers, zero QML
// warnings per slot.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QCoreApplication>
#include <QDir>
#include <QFileInfo>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QUrl>
#include <QtTest/QtTest>

#include <memory>

namespace {

// Recursively collect every item carrying `name` (the mounted root is included).
void collectItems(QQuickItem* root, const QString& name, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    const auto children = root->childItems();
    for (QQuickItem* child : children) collectItems(child, name, out);
}

QQuickItem* itemByName(QQuickItem* root, const QString& name)
{
    QList<QQuickItem*> items;
    collectItems(root, name, items);
    return items.isEmpty() ? nullptr : items.first();
}

bool visibleByName(QQuickItem* root, const QString& name)
{
    QQuickItem* item = itemByName(root, name);
    return item != nullptr && item->isVisible();
}

QString textByName(QQuickItem* root, const QString& name)
{
    QQuickItem* item = itemByName(root, name);
    return item != nullptr ? item->property("text").toString() : QString();
}

// Resolve the checked-in QML source directory so the test can mount a component even when the
// QML module was not rebuilt/finalized for the test target. Falls back to the built module.
QString qmlSourceDir()
{
    static const QString cached = [] {
        QStringList roots;
        QDir sourceDir = QFileInfo(QString::fromUtf8(__FILE__)).absoluteDir();
        if (sourceDir.cdUp()) roots.append(sourceDir.absoluteFilePath(QStringLiteral("qml")));
        QDir appDir(QCoreApplication::applicationDirPath());
        for (int i = 0; i < 6; ++i) {
            roots.append(appDir.absoluteFilePath(QStringLiteral("ui/qml")));
            if (!appDir.cdUp()) break;
        }
        for (const QString& root : roots) {
            if (QFileInfo::exists(root + QStringLiteral("/components/OfflineDownloadProgress.qml"))) {
                return root;
            }
        }
        return QString();
    }();
    return cached;
}

std::unique_ptr<QQmlComponent> loadComponent(m16::Harness& harness, const QString& typeName, QString* error)
{
    const QString sourceDir = qmlSourceDir();
    if (!sourceDir.isEmpty()) {
        auto component = std::make_unique<QQmlComponent>(&harness.engine);
        component->loadUrl(QUrl::fromLocalFile(sourceDir + QStringLiteral("/components/") + typeName
                                               + QStringLiteral(".qml")));
        if (component->status() == QQmlComponent::Ready) return component;
        if (error != nullptr) *error = component->errorString();
        return nullptr;
    }
    auto component = harness.comp(typeName);
    if (component->status() == QQmlComponent::Ready) return component;
    if (error != nullptr) *error = component->errorString();
    return nullptr;
}

class Host {
public:
    Host() {
        window.resize(900, 600);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    void attach(QQuickItem* item, qreal width, qreal height) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(width, height));
        item->setPosition(QPointF(20, 20));
    }
    QQuickWindow window;
};

struct Mounted {
    std::unique_ptr<QQmlComponent> component;
    std::unique_ptr<QQuickItem> item;
    QString error;
};

Mounted mountComponent(m16::Harness& harness, Host& host, const QString& typeName,
                       qreal width = 720, qreal height = 260)
{
    Mounted mounted;
    mounted.component = loadComponent(harness, typeName, &mounted.error);
    if (!mounted.component) return mounted;
    QObject* object = mounted.component->create(harness.engine.rootContext());
    mounted.item.reset(qobject_cast<QQuickItem*>(object));
    if (!mounted.item) {
        delete object;
        mounted.error = QStringLiteral("component root is not a QQuickItem");
        return mounted;
    }
    host.attach(mounted.item.get(), width, height);
    return mounted;
}

class Fixture {
public:
    bool init(const QString& typeName, qreal width = 720, qreal height = 260) {
        harness.expose(&bridge, &ctrl);
        if (!host.ready()) {
            error = QStringLiteral("headless host window was not exposed");
            return false;
        }
        mounted = mountComponent(harness, host, typeName, width, height);
        if (!mounted.item) {
            error = mounted.error.isEmpty()
                ? QStringLiteral("could not instantiate %1").arg(typeName) : mounted.error;
            return false;
        }
        QTest::qWait(30);
        return true;
    }

    StubCoreBridge bridge;
    StubAudioController ctrl;
    m16::Harness harness;
    Host host;
    Mounted mounted;
    QString error;
};

bool clickItem(Host& host, QQuickItem* item)
{
    if (item == nullptr || !item->isVisible()) return false;
    const QPointF center = item->mapToScene(QPointF(item->width() / 2.0, item->height() / 2.0));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, center.toPoint());
    QTest::qWait(10);
    return true;
}

QVariantMap makeSnapshot(const QString& state, int percent, int completed, int total,
                         const QString& progressText = QString(),
                         const QVariantList& tracks = QVariantList(),
                         const QString& errorText = QString())
{
    QVariantMap snapshot;
    snapshot.insert(QStringLiteral("scope_key"), QStringLiteral("album:alb-1"));
    snapshot.insert(QStringLiteral("scope_state"), state);
    snapshot.insert(QStringLiteral("percent"), percent);
    snapshot.insert(QStringLiteral("completed_tracks"), completed);
    snapshot.insert(QStringLiteral("total_tracks"), total);
    if (!progressText.isEmpty()) snapshot.insert(QStringLiteral("progress_text"), progressText);
    if (!tracks.isEmpty()) snapshot.insert(QStringLiteral("tracks"), tracks);
    if (!errorText.isEmpty()) snapshot.insert(QStringLiteral("error_text"), errorText);
    return snapshot;
}

QVariantMap makeTrackProgress(const QString& key, const QString& phase, int percent)
{
    QVariantMap track;
    track.insert(QStringLiteral("track_key"), key);
    track.insert(QStringLiteral("phase"), phase);
    track.insert(QStringLiteral("percent"), percent);
    return track;
}

void setProgress(QQuickItem* card, const QVariantMap& progress)
{
    card->setProperty("progress", progress);
    QTest::qWait(30);
}

} // namespace

class TestM22CacheUi : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();

    // OfflineDownloadProgress.qml — one slot per derived phase (§4.2).
    void progressStartingPhase();
    void progressResolvingPhase();
    void progressDownloadingPhase();
    void progressPausedPhase();
    void progressDoneCompactSummary();
    void progressPartialPhase();
    void progressCanceledPhase();
    void progressErrorPhase();
    void progressHiddenWithoutData();

    // OfflineDownloadProgress.qml — action visibility and intent signals (§7.4).
    void progressActiveActionsEmitSignals();
    void progressTerminalActionsEmitSignals();

    // AlbumCacheBadge.qml — T-C3/T-C5 (+ copy table §6.4).
    void albumCacheBadgeCopy();
    void albumCacheBadgeHiddenForTerminalStates();

    // WarmupStatePill.qml — T-C1 reword contract.
    void warmupPillCopy();
    void warmupPillVisibility();
};

void TestM22CacheUi::initTestCase()
{
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM22CacheUi::progressStartingPhase()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();
    QCOMPARE(card->objectName(), QStringLiteral("offlineDownloadProgress"));

    card->setProperty("starting", true);
    QTest::qWait(15);

    QCOMPARE(card->property("phase").toString(), QStringLiteral("starting"));
    QCOMPARE(card->property("visible").toBool(), true);
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressText")), QStringLiteral("Starting download…"));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressSpinner")),
             "starting state must show the indeterminate spinner");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressBar")),
             "starting state must not show a determinate bar");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressPercent")),
             "starting state must not show a percent label");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineCancelButton")),
             "starting state must offer Cancel");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlinePauseButton")),
             "starting state must not offer Pause");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineRetryButton")),
             "starting state must not offer Retry");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressDismiss")),
             "starting state must not offer dismiss");
    QVERIFY2(card->property("accessibleName").toString().contains(QStringLiteral("Starting download")),
             "accessible name must describe the starting state");

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressResolvingPhase()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    QVariantList tracks;
    tracks.append(makeTrackProgress(QStringLiteral("rec-1"), QStringLiteral("resolving"), -1));
    tracks.append(makeTrackProgress(QStringLiteral("rec-2"), QStringLiteral("queued"), -1));
    setProgress(card, makeSnapshot(QStringLiteral("downloading"), 0, 0, 12, QString(), tracks));

    QCOMPARE(card->property("phase").toString(), QStringLiteral("resolving"));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressText")), QStringLiteral("Preparing download…"));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressBar")),
             "resolving keeps a truthful determinate 0% bar");
    QCOMPARE(itemByName(card, QStringLiteral("offlineProgressBar"))->property("value").toInt(), 0);
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressSpinner")),
             "only the pre-snapshot starting phase may show a spinner");
    QVERIFY2(visibleByName(card, QStringLiteral("offlinePauseButton")), "resolving can be paused");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineCancelButton")), "resolving can be canceled");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressSourceDetails")),
             "resolving offers Source details");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressDismiss")),
             "resolving is not dismissible");

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressDownloadingPhase()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    QVariantList tracks;
    tracks.append(makeTrackProgress(QStringLiteral("rec-1"), QStringLiteral("downloading"), 42));
    tracks.append(makeTrackProgress(QStringLiteral("rec-2"), QStringLiteral("queued"), -1));
    setProgress(card, makeSnapshot(QStringLiteral("downloading"), 38, 4, 12,
                                   QStringLiteral("4/12 • 38%"), tracks));

    QCOMPARE(card->property("phase").toString(), QStringLiteral("downloading"));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressText")), QStringLiteral("4/12 • 38%"));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressPercent")), QStringLiteral("38%"));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressBar")), "downloading shows the bar");
    QCOMPARE(itemByName(card, QStringLiteral("offlineProgressBar"))->property("value").toInt(), 38);
    QVERIFY2(visibleByName(card, QStringLiteral("offlinePauseButton")), "downloading can be paused");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineCancelButton")), "downloading can be canceled");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressDismiss")),
             "downloading is not dismissible");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressDownloads")),
             "Downloads is a terminal action only");

    // Without progress_text the component composes the truthful count/percent line.
    setProgress(card, makeSnapshot(QStringLiteral("downloading"), 12, 1, 8));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressText")), QStringLiteral("1/8 • 12%"));

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressPausedPhase()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    setProgress(card, makeSnapshot(QStringLiteral("paused"), 38, 4, 12,
                                   QStringLiteral("Download paused: 4 of 12 tracks are available offline.")));

    QCOMPARE(card->property("phase").toString(), QStringLiteral("paused"));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressText")), QStringLiteral("Paused • 4/12"));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineResumeButton")), "paused offers Resume");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineCancelButton")), "paused offers Cancel");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlinePauseButton")), "paused hides Pause");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressDismiss")),
             "paused is not dismissible before resume/cancel");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressBar")), "paused keeps the last percent");
    QCOMPARE(itemByName(card, QStringLiteral("offlineProgressBar"))->property("value").toInt(), 38);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressDoneCompactSummary()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    setProgress(card, makeSnapshot(QStringLiteral("downloading"), 38, 4, 12,
                                   QStringLiteral("4/12 • 38%")));
    const qreal expandedHeight = card->implicitHeight();

    setProgress(card, makeSnapshot(QStringLiteral("done"), 100, 12, 12,
                                   QStringLiteral("Download complete: 12/12 tracks.")));

    QCOMPARE(card->property("phase").toString(), QStringLiteral("done"));
    QCOMPARE(card->property("compactDone").toBool(), true);
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressDoneSummary")),
             QStringLiteral("Downloaded • 12/12"));
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressText")),
             "done renders the compact summary, not the expanded text row");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressBar")),
             "done must not render the full-width bar");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressPercent")),
             "done summary carries the counts instead of a percent label");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressDismiss")),
             "done is dismissible");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressDownloads")),
             "done offers Downloads");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressSourceDetails")),
             "done offers Source details");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineRetryButton")),
             "done does not offer Retry Failed");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlinePauseButton")), "done hides Pause");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineResumeButton")), "done hides Resume");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineCancelButton")), "done hides Cancel");
    QVERIFY2(card->implicitHeight() < expandedHeight,
             "the done card collapses instead of keeping the expanded height");

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressPartialPhase()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    QVariantList tracks;
    tracks.append(makeTrackProgress(QStringLiteral("rec-1"), QStringLiteral("failed"), -1));
    tracks.append(makeTrackProgress(QStringLiteral("rec-2"), QStringLiteral("unmatched"), -1));
    setProgress(card, makeSnapshot(QStringLiteral("partial"), 83, 10, 12, QString(), tracks));

    QCOMPARE(card->property("phase").toString(), QStringLiteral("partial"));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressText")),
             QStringLiteral("Downloaded with gaps • 10/12"));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressDetail")),
             "partial renders the failed/unmatched detail line");
    const QString detail = textByName(card, QStringLiteral("offlineProgressDetail"));
    QVERIFY2(detail.contains(QStringLiteral("1 failed")), qPrintable(detail));
    QVERIFY2(detail.contains(QStringLiteral("1 not in release")), qPrintable(detail));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineRetryButton")), "partial offers Retry Failed");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressDismiss")), "partial is dismissible");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressDownloads")), "partial offers Downloads");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressBar")), "partial keeps the progress bar");
    QCOMPARE(itemByName(card, QStringLiteral("offlineProgressBar"))->property("value").toInt(), 83);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressCanceledPhase()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    setProgress(card, makeSnapshot(QStringLiteral("canceled"), 25, 3, 12,
                                   QStringLiteral("Download canceled: 3 tracks kept offline.")));

    QCOMPARE(card->property("phase").toString(), QStringLiteral("canceled"));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressText")), QStringLiteral("Download canceled"));
    QVERIFY2(textByName(card, QStringLiteral("offlineProgressDetail")).contains(QStringLiteral("3 of 12 tracks kept")),
             qPrintable(textByName(card, QStringLiteral("offlineProgressDetail"))));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineRetryButton")), "canceled offers Retry");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressDismiss")), "canceled is dismissible");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressDownloads")),
             "Downloads is limited to done/partial");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressBar")),
             "canceled shows the last known percent when Go reported one");

    // No percent reported -> no bar (never invent progress).
    setProgress(card, makeSnapshot(QStringLiteral("canceled"), -1, 3, 12));
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressBar")),
             "canceled without a percent must not render a bar");

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressErrorPhase()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    setProgress(card, makeSnapshot(QStringLiteral("error"), -1, 0, 12, QString(), QVariantList(),
                                   QStringLiteral("Offline scope is busy.")));

    QCOMPARE(card->property("phase").toString(), QStringLiteral("error"));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressText")), QStringLiteral("Download failed"));
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressError")), QStringLiteral("Offline scope is busy."));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineRetryButton")), "error offers Retry Failed");
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressDismiss")), "error is dismissible");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressBar")), "error without percent has no bar");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineProgressDownloads")),
             "Downloads is limited to done/partial");
    QVERIFY2(!visibleByName(card, QStringLiteral("offlineCancelButton")), "error hides Cancel");

    // Last known percent is still shown truthfully.
    setProgress(card, makeSnapshot(QStringLiteral("error"), 40, 4, 12, QString(), QVariantList(),
                                   QStringLiteral("Source expired.")));
    QVERIFY2(visibleByName(card, QStringLiteral("offlineProgressBar")),
             "error shows the last known percent when present");
    QCOMPARE(itemByName(card, QStringLiteral("offlineProgressBar"))->property("value").toInt(), 40);

    // The frozen `errorText` prop is the fallback for QML-only optimistic error entries.
    QVariantMap optimistic;
    optimistic.insert(QStringLiteral("scope_state"), QStringLiteral("error"));
    optimistic.insert(QStringLiteral("total_tracks"), 3);
    card->setProperty("progress", optimistic);
    card->setProperty("errorText", QStringLiteral("Download did not start. Retry."));
    QTest::qWait(15);
    QCOMPARE(textByName(card, QStringLiteral("offlineProgressError")),
             QStringLiteral("Download did not start. Retry."));

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressHiddenWithoutData()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    // A declared `property var ... : null` reads back as a valid-but-null
    // QVariant from C++; the contract that matters is the derived state.
    QVERIFY(card->property("progress").isNull());
    QCOMPARE(card->property("phase").toString(), QString());
    QCOMPARE(card->property("stateText").toString(), QString());
    QCOMPARE(card->property("visible").toBool(), false);
    QCOMPARE(card->property("showSpinner").toBool(), false);

    // A null-ish snapshot must not produce warnings or a phantom card.
    card->setProperty("progress", QVariantMap());
    QTest::qWait(15);
    QCOMPARE(card->property("phase").toString(), QString());
    QCOMPARE(card->property("visible").toBool(), false);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressActiveActionsEmitSignals()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    QSignalSpy cancelSpy(card, SIGNAL(cancelRequested()));
    QSignalSpy pauseSpy(card, SIGNAL(pauseRequested()));
    QSignalSpy resumeSpy(card, SIGNAL(resumeRequested()));

    setProgress(card, makeSnapshot(QStringLiteral("downloading"), 38, 4, 12,
                                   QStringLiteral("4/12 • 38%")));
    QVERIFY2(clickItem(f.host, itemByName(card, QStringLiteral("offlinePauseButton"))),
             "Pause button was not clickable");
    QCOMPARE(pauseSpy.count(), 1);
    QVERIFY2(clickItem(f.host, itemByName(card, QStringLiteral("offlineCancelButton"))),
             "Cancel button was not clickable");
    QCOMPARE(cancelSpy.count(), 1);

    setProgress(card, makeSnapshot(QStringLiteral("paused"), 38, 4, 12));
    QVERIFY2(clickItem(f.host, itemByName(card, QStringLiteral("offlineResumeButton"))),
             "Resume button was not clickable");
    QCOMPARE(resumeSpy.count(), 1);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::progressTerminalActionsEmitSignals()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("OfflineDownloadProgress")), qPrintable(f.error));
    QQuickItem* card = f.mounted.item.get();

    QSignalSpy dismissSpy(card, SIGNAL(dismissRequested()));
    QSignalSpy downloadsSpy(card, SIGNAL(openDownloadsRequested()));
    QSignalSpy sourceDetailsSpy(card, SIGNAL(sourceDetailsRequested()));
    QSignalSpy retrySpy(card, SIGNAL(retryRequested()));

    setProgress(card, makeSnapshot(QStringLiteral("done"), 100, 12, 12));
    QVERIFY2(clickItem(f.host, itemByName(card, QStringLiteral("offlineProgressDismiss"))),
             "dismiss button was not clickable on a done card");
    QCOMPARE(dismissSpy.count(), 1);
    QVERIFY2(clickItem(f.host, itemByName(card, QStringLiteral("offlineProgressDownloads"))),
             "Downloads button was not clickable");
    QCOMPARE(downloadsSpy.count(), 1);
    QVERIFY2(clickItem(f.host, itemByName(card, QStringLiteral("offlineProgressSourceDetails"))),
             "Source details button was not clickable");
    QCOMPARE(sourceDetailsSpy.count(), 1);

    setProgress(card, makeSnapshot(QStringLiteral("partial"), 83, 10, 12));
    QVERIFY2(clickItem(f.host, itemByName(card, QStringLiteral("offlineRetryButton"))),
             "Retry Failed button was not clickable on a partial card");
    QCOMPARE(retrySpy.count(), 1);

    setProgress(card, makeSnapshot(QStringLiteral("error"), -1, 0, 12, QString(), QVariantList(),
                                   QStringLiteral("Offline scope is busy.")));
    clickItem(f.host, itemByName(card, QStringLiteral("offlineProgressDismiss")));
    QCOMPARE(dismissSpy.count(), 2);

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::albumCacheBadgeCopy()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("AlbumCacheBadge"), 460.0, 60.0), qPrintable(f.error));
    QQuickItem* badge = f.mounted.item.get();
    QCOMPARE(badge->objectName(), QStringLiteral("albumCacheBadge"));

    // No job: hidden, no copy.
    QCOMPARE(badge->property("label").toString(), QString());
    QCOMPARE(badge->property("visible").toBool(), false);

    badge->setProperty("state", QStringLiteral("queued"));
    QTest::qWait(15);
    QCOMPARE(badge->property("visible").toBool(), true);
    QCOMPARE(badge->property("label").toString(), QStringLiteral("Album caching queued"));

    badge->setProperty("state", QStringLiteral("running"));
    badge->setProperty("completedTracks", 4);
    badge->setProperty("totalTracks", 12);
    badge->setProperty("origin", QStringLiteral("auto"));
    QTest::qWait(15);
    QCOMPARE(badge->property("label").toString(), QStringLiteral("Caching album in background • 4/12"));
    QCOMPARE(badge->property("accessibleName").toString(), badge->property("label").toString());

    // Live update from cache.album.updated (T-C3): 4/12 -> 8/12.
    badge->setProperty("completedTracks", 8);
    QTest::qWait(15);
    QCOMPARE(badge->property("label").toString(), QStringLiteral("Caching album in background • 8/12"));

    // Running without counts still renders truthful copy (no invented totals).
    badge->setProperty("completedTracks", 0);
    badge->setProperty("totalTracks", 0);
    QTest::qWait(15);
    QCOMPARE(badge->property("label").toString(), QStringLiteral("Caching album in background"));

    badge->setProperty("state", QStringLiteral("error"));
    QTest::qWait(15);
    QCOMPARE(badge->property("visible").toBool(), true);
    QCOMPARE(badge->property("label").toString(), QStringLiteral("Background caching failed"));
    QCOMPARE(badge->property("accessibleName").toString(), QStringLiteral("Background caching failed"));

    // Tooltip keeps one vocabulary with Settings: caching is not an offline download.
    QCOMPARE(badge->property("tooltipText").toString(),
             QStringLiteral("Fills peerpolisd's stream cache. This is not an offline download and can be evicted by the daemon."));

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::albumCacheBadgeHiddenForTerminalStates()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("AlbumCacheBadge"), 460.0, 60.0), qPrintable(f.error));
    QQuickItem* badge = f.mounted.item.get();

    // T-C5: no job -> no badge.
    QCOMPARE(badge->property("visible").toBool(), false);

    const QStringList hiddenStates = {QStringLiteral("done"), QStringLiteral("canceled"),
                                      QStringLiteral(""), QStringLiteral("unknown")};
    for (const QString& state : hiddenStates) {
        badge->setProperty("state", state);
        badge->setProperty("completedTracks", 12);
        badge->setProperty("totalTracks", 12);
        QTest::qWait(10);
        QCOMPARE(badge->property("visible").toBool(), false);
        QCOMPARE(badge->property("label").toString(), QString());
    }

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::warmupPillCopy()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("WarmupStatePill"), 420.0, 40.0), qPrintable(f.error));
    QQuickItem* pill = f.mounted.item.get();
    QCOMPARE(pill->objectName(), QStringLiteral("warmupStatePill"));

    QVariantMap warming;
    warming.insert(QStringLiteral("state"), QStringLiteral("warming"));
    warming.insert(QStringLiteral("target_tracks"), 3);
    warming.insert(QStringLiteral("resolved_tracks"), 1);
    warming.insert(QStringLiteral("ready_tracks"), 1);
    pill->setProperty("warmup", warming);
    QTest::qWait(15);
    QCOMPARE(pill->property("label").toString(), QStringLiteral("Checking album sources… 1/3"));
    QVERIFY2(!pill->property("label").toString().contains(QStringLiteral("buffered")),
             "warmup copy must not claim buffered bytes");

    QVariantMap ready;
    ready.insert(QStringLiteral("state"), QStringLiteral("ready"));
    ready.insert(QStringLiteral("target_tracks"), 3);
    ready.insert(QStringLiteral("resolved_tracks"), 3);
    ready.insert(QStringLiteral("ready_tracks"), 3);
    pill->setProperty("warmup", ready);
    QTest::qWait(15);
    QCOMPARE(pill->property("label").toString(), QStringLiteral("Album sources ready"));

    QVariantMap partial;
    partial.insert(QStringLiteral("state"), QStringLiteral("partial"));
    partial.insert(QStringLiteral("target_tracks"), 3);
    partial.insert(QStringLiteral("resolved_tracks"), 2);
    partial.insert(QStringLiteral("ready_tracks"), 1);
    pill->setProperty("warmup", partial);
    QTest::qWait(15);
    QCOMPARE(pill->property("label").toString(), QStringLiteral("2/3 tracks covered"));
    QVERIFY2(!pill->property("label").toString().contains(QStringLiteral("buffered")),
             "partial warmup copy must not claim buffered bytes");

    QVariantMap failed;
    failed.insert(QStringLiteral("state"), QStringLiteral("failed"));
    failed.insert(QStringLiteral("target_tracks"), 3);
    pill->setProperty("warmup", failed);
    QTest::qWait(15);
    QCOMPARE(pill->property("label").toString(), QStringLiteral("Album source check unavailable"));

    m16::verifyNoWarnings(f.harness.warnings);
}

void TestM22CacheUi::warmupPillVisibility()
{
    Fixture f;
    QVERIFY2(f.init(QStringLiteral("WarmupStatePill"), 420.0, 40.0), qPrintable(f.error));
    QQuickItem* pill = f.mounted.item.get();

    // Idle stays hidden.
    QVariantMap idle;
    idle.insert(QStringLiteral("state"), QStringLiteral("idle"));
    pill->setProperty("warmup", idle);
    QTest::qWait(10);
    QCOMPARE(pill->property("visible").toBool(), false);

    // Warming with no target is hidden (unchanged visibility rule).
    QVariantMap warmingEmpty;
    warmingEmpty.insert(QStringLiteral("state"), QStringLiteral("warming"));
    warmingEmpty.insert(QStringLiteral("target_tracks"), 0);
    pill->setProperty("warmup", warmingEmpty);
    QTest::qWait(10);
    QCOMPARE(pill->property("visible").toBool(), false);

    QVariantMap warming;
    warming.insert(QStringLiteral("state"), QStringLiteral("warming"));
    warming.insert(QStringLiteral("target_tracks"), 3);
    warming.insert(QStringLiteral("resolved_tracks"), 1);
    pill->setProperty("warmup", warming);
    QTest::qWait(10);
    QCOMPARE(pill->property("visible").toBool(), true);

    m16::verifyNoWarnings(f.harness.warnings);
}

QTEST_MAIN(TestM22CacheUi)
#include "test_m22_cache_ui.moc"
