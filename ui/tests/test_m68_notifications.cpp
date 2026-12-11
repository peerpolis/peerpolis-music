// UI Milestone 68: actionable-only notification policy.
//
// Hermetic: a fake backend records every shown notification, and an injected
// clock makes dedupe/rate windows deterministic. No D-Bus, no tray, no network.

#include "notifier.h"

#include <QSignalSpy>
#include <QtTest/QtTest>

#include <memory>
#include <vector>

namespace {

struct Shown {
    QString summary;
    QString body;
    QString key;
};

class FakeBackend : public NotificationBackend {
public:
    QString name() const override { return QStringLiteral("fake"); }
    bool available() const override { return avail; }
    void show(const QString& summary, const QString& body, const QString& dedupeKey) override
    {
        shown.push_back({summary, body, dedupeKey});
    }

    bool avail{true};
    std::vector<Shown> shown;
};

QVariantMap settings(bool enabled = true, bool downloads = true, bool errors = true,
                     bool updates = true, bool titles = false)
{
    QVariantMap map;
    map.insert(QStringLiteral("notifications_enabled"), enabled);
    map.insert(QStringLiteral("notify_downloads"), downloads);
    map.insert(QStringLiteral("notify_playback_errors"), errors);
    map.insert(QStringLiteral("notify_update_available"), updates);
    map.insert(QStringLiteral("notifications_include_titles"), titles);
    return map;
}

QVariantMap scope(const QString& key, const QString& title = QString())
{
    QVariantMap map;
    map.insert(QStringLiteral("scope_key"), key);
    if (!title.isEmpty()) map.insert(QStringLiteral("title"), title);
    return map;
}

} // namespace

class TestM68NotificationsOnlyForActionableEvents : public QObject {
    Q_OBJECT

private slots:
    void burstCoalesces();
    void dedupeAndRateLimits();
    void playbackErrorRateLimits();
    void optOutMatrix();
    void titlesPrivacy();
    void activeWindowSuppresses();
    void backendFallback();
    void boundedState();
    void updateAndTrayHints();
};

void TestM68NotificationsOnlyForActionableEvents::burstCoalesces()
{
    auto backend = std::make_unique<FakeBackend>();
    FakeBackend* raw = backend.get();
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    notifier.applySettings(settings());
    qint64 now = 1000;
    notifier.setNowForTesting([&now]() { return now; });
    for (int i = 0; i < 10; ++i) {
        notifier.notifyDownloadFinished(scope(QStringLiteral("album-%1").arg(i)));
    }
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(1));
    QVERIFY(raw->shown[0].summary.contains(QStringLiteral("10 downloads finished")));
    QVERIFY(!raw->shown[0].body.contains(QStringLiteral("album")));
}

void TestM68NotificationsOnlyForActionableEvents::dedupeAndRateLimits()
{
    auto backend = std::make_unique<FakeBackend>();
    FakeBackend* raw = backend.get();
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    notifier.applySettings(settings());
    qint64 now = 1000;
    notifier.setNowForTesting([&now]() { return now; });

    notifier.notifyDownloadFinished(scope(QStringLiteral("a")));
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(1));
    notifier.notifyDownloadFinished(scope(QStringLiteral("a")));
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(1));

    now += 1000;
    notifier.notifyDownloadFinished(scope(QStringLiteral("b")));
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(1));

    now += 11000;
    notifier.notifyDownloadFinished(scope(QStringLiteral("c")));
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(2));

    notifier.notifyDownloadFailed(scope(QStringLiteral("fail-1")));
    QCOMPARE(raw->shown.size(), size_t(3));
    notifier.notifyDownloadFailed(scope(QStringLiteral("fail-2")));
    QCOMPARE(raw->shown.size(), size_t(3));
    now += 61000;
    notifier.notifyDownloadFailed(scope(QStringLiteral("fail-3")));
    QCOMPARE(raw->shown.size(), size_t(4));
    QCOMPARE(raw->shown.back().summary, QStringLiteral("Download failed"));
}

void TestM68NotificationsOnlyForActionableEvents::playbackErrorRateLimits()
{
    auto backend = std::make_unique<FakeBackend>();
    FakeBackend* raw = backend.get();
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    notifier.applySettings(settings());
    qint64 now = 10000;
    notifier.setNowForTesting([&now]() { return now; });
    for (int i = 0; i < 5; ++i) {
        notifier.notifyPlaybackError();
    }
    QCOMPARE(raw->shown.size(), size_t(1));
    now += 6 * 60 * 1000;
    notifier.notifyPlaybackError();
    QCOMPARE(raw->shown.size(), size_t(2));
    now += 6 * 60 * 1000;
    notifier.notifyPlaybackError();
    QCOMPARE(raw->shown.size(), size_t(3));
    now += 6 * 60 * 1000;
    notifier.notifyPlaybackError();
    QCOMPARE(raw->shown.size(), size_t(3));
}

void TestM68NotificationsOnlyForActionableEvents::optOutMatrix()
{
    auto backend = std::make_unique<FakeBackend>();
    FakeBackend* raw = backend.get();
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    notifier.applySettings(settings(false));
    notifier.notifyDownloadFinished(scope(QStringLiteral("a")));
    notifier.flushPendingDownloadsForTesting();
    notifier.notifyPlaybackError();
    notifier.notifyUpdateAvailable(QStringLiteral("0.99.0"), true);
    QCOMPARE(raw->shown.size(), size_t(0));

    notifier.applySettings(settings(true, false, true, true, false));
    notifier.notifyDownloadFinished(scope(QStringLiteral("b")));
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(0));
    notifier.notifyPlaybackError();
    QCOMPARE(raw->shown.size(), size_t(1));
}

void TestM68NotificationsOnlyForActionableEvents::titlesPrivacy()
{
    auto backend = std::make_unique<FakeBackend>();
    FakeBackend* raw = backend.get();
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    notifier.applySettings(settings(true, true, true, true, false));
    qint64 now = 1000;
    notifier.setNowForTesting([&now]() { return now; });
    notifier.notifyDownloadFinished(scope(QStringLiteral("a"), QStringLiteral("Secret Album")));
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(1));
    QVERIFY(!raw->shown[0].body.contains(QStringLiteral("Secret Album")));

    notifier.applySettings(settings(true, true, true, true, true));
    now += 11000;
    notifier.notifyDownloadFinished(scope(QStringLiteral("b"), QStringLiteral("Included Album")));
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(2));
    QVERIFY(raw->shown[1].body.contains(QStringLiteral("Included Album")));
    QVERIFY(!raw->shown[1].body.contains(QStringLiteral("/")));

    notifier.notifyDownloadFailed(scope(QStringLiteral("f"), QStringLiteral("Failed Album")));
    QCOMPARE(raw->shown.size(), size_t(3));
    QVERIFY(raw->shown[2].body.contains(QStringLiteral("Failed Album")));
}

void TestM68NotificationsOnlyForActionableEvents::activeWindowSuppresses()
{
    auto backend = std::make_unique<FakeBackend>();
    FakeBackend* raw = backend.get();
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    notifier.applySettings(settings());
    notifier.setWindowActive(true);
    notifier.notifyDownloadFinished(scope(QStringLiteral("a")));
    notifier.flushPendingDownloadsForTesting();
    notifier.notifyPlaybackError();
    notifier.notifyUpdateAvailable(QStringLiteral("0.99.0"), true);
    QCOMPARE(raw->shown.size(), size_t(0));
    notifier.setWindowActive(false);
    notifier.notifyPlaybackError();
    QCOMPARE(raw->shown.size(), size_t(1));
}

void TestM68NotificationsOnlyForActionableEvents::backendFallback()
{
    auto backend = std::make_unique<FakeBackend>();
    FakeBackend* raw = backend.get();
    raw->avail = false;
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    int fallbackCalls = 0;
    QString lastBody;
    notifier.setTrayFallback([&](const QString&, const QString& body) {
        ++fallbackCalls;
        lastBody = body;
    });
    notifier.applySettings(settings());
    notifier.notifyDownloadFinished(scope(QStringLiteral("a")));
    notifier.flushPendingDownloadsForTesting();
    QCOMPARE(raw->shown.size(), size_t(0));
    QCOMPARE(fallbackCalls, 1);
    QVERIFY(lastBody.contains(QStringLiteral("offline")));
    QCOMPARE(notifier.backendName(), QStringLiteral("tray"));

    notifier.setTrayFallback({});
    notifier.notifyPlaybackError();
    QCOMPARE(notifier.backendName(), QStringLiteral("none"));
    QVERIFY(!notifier.available());
}

void TestM68NotificationsOnlyForActionableEvents::boundedState()
{
    auto backend = std::make_unique<FakeBackend>();
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    notifier.applySettings(settings());
    qint64 now = 1000;
    notifier.setNowForTesting([&now]() { return now; });
    for (int i = 0; i < 1000; ++i) {
        notifier.notifyDownloadFinished(scope(QStringLiteral("scope-%1").arg(i)));
        notifier.flushPendingDownloadsForTesting();
        now += 11000;
    }
    QVERIFY(notifier.dedupeSizeForTesting() <= 256);
}

void TestM68NotificationsOnlyForActionableEvents::updateAndTrayHints()
{
    auto backend = std::make_unique<FakeBackend>();
    FakeBackend* raw = backend.get();
    Notifier notifier;
    notifier.setBackend(std::move(backend));
    notifier.applySettings(settings());
    qint64 now = 100000;
    notifier.setNowForTesting([&now]() { return now; });

    notifier.notifyUpdateAvailable(QStringLiteral("0.99.0"), false);
    QCOMPARE(raw->shown.size(), size_t(1));
    QVERIFY(raw->shown[0].body.contains(QStringLiteral("unverified")));
    notifier.notifyUpdateAvailable(QStringLiteral("0.99.0"), false);
    QCOMPARE(raw->shown.size(), size_t(1));
    now += 31 * 60 * 1000;
    notifier.notifyUpdateAvailable(QStringLiteral("0.100.0"), true);
    QCOMPARE(raw->shown.size(), size_t(2));
    QVERIFY(raw->shown[1].body.contains(QStringLiteral("0.100.0")));

    notifier.notifyCloseToTray();
    QCOMPARE(raw->shown.size(), size_t(3));
    notifier.notifyCloseToTray();
    QCOMPARE(raw->shown.size(), size_t(3));
}

QTEST_GUILESS_MAIN(TestM68NotificationsOnlyForActionableEvents)
#include "test_m68_notifications.moc"
