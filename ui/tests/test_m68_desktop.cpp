// UI Milestone 68: tray actions, single instance and update-check presentation.
//
// Hermetic: a real AudioController with MockAudioBackend and a fake tray
// presenter; no QSystemTrayIcon, no D-Bus, no network and no real settings.

#include "audio_controller.h"
#include "cast_controller.h"
#include "desktop_integration.h"
#include "fake_cast_backend.h"
#include "single_instance.h"
#include "test_audio_backend.h"
#include "tray_controller.h"
#include "update_checker.h"

#include <QDir>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QtTest/QtTest>

#include <memory>
#include <vector>

namespace {

QVariantMap makeTrack(const QString& id, const QString& title, const QString& artist)
{
    QVariantMap track;
    track.insert(QStringLiteral("recording_mbid"), id);
    track.insert(QStringLiteral("title"), title);
    track.insert(QStringLiteral("artist_name"), artist);
    track.insert(QStringLiteral("duration_ms"), 180000);
    return track;
}

QVariantMap makeCandidate(const QString& id)
{
    QVariantMap candidate;
    candidate.insert(QStringLiteral("candidate_id"), id);
    candidate.insert(QStringLiteral("tier"), 1);
    candidate.insert(QStringLiteral("source_label"), QStringLiteral("Local"));
    candidate.insert(QStringLiteral("visibility"), QStringLiteral("ISOLATED"));
    candidate.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    candidate.insert(QStringLiteral("stream_url"), QStringLiteral("file:///tmp/m68-test.flac"));
    return candidate;
}

class FakeTrayPresenter : public TrayPresenter {
public:
    bool available() const override { return avail; }
    void setIcon(TrayIconState state) override { icon = state; }
    void setTooltip(const QString& value) override { tooltip = value; }
    void setMenu(const QVector<TrayMenuAction>& actions) override { menu = actions; }
    void setActionHandler(std::function<void(const QString&)> handler) override { actionHandler = std::move(handler); }
    void showMessage(const QString& title, const QString& body) override
    {
        messages.append(title + QStringLiteral("|") + body);
    }

    bool trigger(const QString& id)
    {
        if (!actionHandler) return false;
        actionHandler(id);
        return true;
    }

    bool avail{true};
    TrayIconState icon{TrayIconState::Idle};
    QString tooltip;
    QVector<TrayMenuAction> menu;
    QStringList messages;
    std::function<void(const QString&)> actionHandler;
};

QString labelFor(const QVector<TrayMenuAction>& actions, const QString& id)
{
    for (const TrayMenuAction& action : actions) {
        if (action.id == id) return action.label;
    }
    return {};
}

bool enabledFor(const QVector<TrayMenuAction>& actions, const QString& id)
{
    for (const TrayMenuAction& action : actions) {
        if (action.id == id) return action.enabled;
    }
    return false;
}

} // namespace

class TestM68TrayActionsAndMiniPlayer : public QObject {
    Q_OBJECT

private slots:
    void trayActionsCallControllerSlots();
    void trayIconAndTooltipFollowPlayback();
    void trayMenuRebuildsOnStateChange();
    void trayQuitAsksQml();
    void desktopIntegrationRequestQuitEmitsSignal();
    void noTrayDisablesControls();
    void singleInstanceRaisesFirst();
    void updateCheckerStates();
    void updateCheckerFailureAndUnverified();
    void downloadPageUrlPolicy();
    void TestM66_11TrayRoutesToCastWhenCasting();
};

void TestM68TrayActionsAndMiniPlayer::trayActionsCallControllerSlots()
{
    AudioController audio(std::make_unique<MockAudioBackend>());
    audio.playTrackList({makeTrack(QStringLiteral("t1"), QStringLiteral("One"), QStringLiteral("Artist")),
                         makeTrack(QStringLiteral("t2"), QStringLiteral("Two"), QStringLiteral("Artist"))},
                        0);
    audio.applyResolvedStream(makeCandidate(QStringLiteral("c1")));
    QTRY_VERIFY(audio.playing());
    QCOMPARE(audio.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("One"));

    FakeTrayPresenter presenter;
    TrayController tray(&audio);
    tray.setPresenter(&presenter);
    QVERIFY(tray.available());

    QVERIFY(presenter.trigger(QStringLiteral("play_pause")));
    QTRY_VERIFY(audio.paused());
    QCOMPARE(presenter.icon, TrayIconState::Paused);

    QVERIFY(presenter.trigger(QStringLiteral("play_pause")));
    QTRY_VERIFY(audio.playing());

    QVERIFY(enabledFor(presenter.menu, QStringLiteral("next")));
    QVERIFY(presenter.trigger(QStringLiteral("next")));
    QTRY_COMPARE(audio.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Two"));
    QVERIFY(presenter.trigger(QStringLiteral("previous")));
    QTRY_COMPARE(audio.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("One"));
}

void TestM68TrayActionsAndMiniPlayer::trayIconAndTooltipFollowPlayback()
{
    AudioController audio(std::make_unique<MockAudioBackend>());
    FakeTrayPresenter presenter;
    TrayController tray(&audio);
    tray.setTooltipMaxLengthForTesting(80);
    tray.setPresenter(&presenter);
    QCOMPARE(presenter.icon, TrayIconState::Idle);
    QVERIFY(presenter.tooltip.contains(QStringLiteral("Idle")));

    QVariantMap track = makeTrack(QStringLiteral("t1"), QStringLiteral("Line\nOne"), QStringLiteral("Artist\rName"));
    audio.playTrack(track);
    audio.applyResolvedStream(makeCandidate(QStringLiteral("c1")));
    QTRY_VERIFY(audio.playing());
    QCOMPARE(presenter.icon, TrayIconState::Playing);
    QVERIFY(presenter.tooltip.contains(QStringLiteral("Playing")));
    QVERIFY(presenter.tooltip.contains(QStringLiteral("Line One")));
    QVERIFY(presenter.tooltip.contains(QStringLiteral("Artist Name")));
    QVERIFY(!presenter.tooltip.contains(QStringLiteral("Line\nOne")));
    QCOMPARE(presenter.tooltip.count(QLatin1Char('\n')), 1);
    QVERIFY(presenter.tooltip.size() <= 80);

    audio.pause();
    QTRY_VERIFY(audio.paused());
    QCOMPARE(presenter.icon, TrayIconState::Paused);
    QVERIFY(presenter.tooltip.contains(QStringLiteral("Paused")));
}

void TestM68TrayActionsAndMiniPlayer::trayMenuRebuildsOnStateChange()
{
    AudioController audio(std::make_unique<MockAudioBackend>());
    FakeTrayPresenter presenter;
    TrayController tray(&audio);
    tray.setPresenter(&presenter);
    QCOMPARE(labelFor(presenter.menu, QStringLiteral("play_pause")), QStringLiteral("&Play"));
    QVERIFY(!enabledFor(presenter.menu, QStringLiteral("play_pause")));
    QVERIFY(enabledFor(presenter.menu, QStringLiteral("show_main")));
    QVERIFY(enabledFor(presenter.menu, QStringLiteral("toggle_mini")));

    audio.playTrack(makeTrack(QStringLiteral("t1"), QStringLiteral("One"), QStringLiteral("Artist")));
    audio.applyResolvedStream(makeCandidate(QStringLiteral("c1")));
    QTRY_VERIFY(audio.playing());
    QCOMPARE(labelFor(presenter.menu, QStringLiteral("play_pause")), QStringLiteral("&Pause"));
    QVERIFY(enabledFor(presenter.menu, QStringLiteral("play_pause")));
}

void TestM68TrayActionsAndMiniPlayer::trayQuitAsksQml()
{
    AudioController audio(std::make_unique<MockAudioBackend>());
    FakeTrayPresenter presenter;
    TrayController tray(&audio);
    tray.setPresenter(&presenter);
    QSignalSpy quitSpy(&tray, &TrayController::quitRequested);
    QVERIFY(presenter.trigger(QStringLiteral("quit")));
    QCOMPARE(quitSpy.count(), 1);
}

void TestM68TrayActionsAndMiniPlayer::desktopIntegrationRequestQuitEmitsSignal()
{
    AudioController audio(std::make_unique<MockAudioBackend>());
    DesktopIntegration desktop(nullptr, &audio);
    QSignalSpy quitSpy(&desktop, &DesktopIntegration::quitRequested);
    desktop.requestQuit();
    QCOMPARE(quitSpy.count(), 1);
}

void TestM68TrayActionsAndMiniPlayer::noTrayDisablesControls()
{
    AudioController audio(std::make_unique<MockAudioBackend>());
    FakeTrayPresenter presenter;
    presenter.avail = false;
    TrayController tray(&audio);
    tray.setPresenter(&presenter);
    QVERIFY(!tray.available());
}

void TestM68TrayActionsAndMiniPlayer::singleInstanceRaisesFirst()
{
    QTemporaryDir dir;
    QVERIFY(dir.isValid());
    const QString lockPath = QDir(dir.path()).filePath(QStringLiteral("instance.lock"));

    SingleInstance first;
    first.setLockPathForTesting(lockPath);
    QVERIFY(first.acquire());

    SingleInstance second;
    second.setLockPathForTesting(lockPath);
    second.setServiceNameForTesting(QStringLiteral("org.peerpolis.M68TestNonexistent"));
    QVERIFY(!second.acquire());
    // No such MPRIS service exists; notifying must fail cleanly.
    QVERIFY(!second.notifyExistingInstance());
}

void TestM68TrayActionsAndMiniPlayer::updateCheckerStates()
{
    UpdateChecker checker;
    QString capturedMethod;
    QVariantMap capturedParams;
    checker.setRpc([&](const QString& method, const QVariantMap& params) {
        capturedMethod = method;
        capturedParams = params;
        return QStringLiteral("req-1");
    });
    checker.setChannel(QStringLiteral("beta"));
    QSignalSpy changedSpy(&checker, &UpdateChecker::changed);
    QSignalSpy availableSpy(&checker, &UpdateChecker::updateAvailable);

    checker.check(true);
    QCOMPARE(checker.state(), QStringLiteral("checking"));
    QCOMPARE(capturedMethod, QStringLiteral("update.check"));
    QCOMPARE(capturedParams.value(QStringLiteral("channel")).toString(), QStringLiteral("beta"));
    QCOMPARE(capturedParams.value(QStringLiteral("force")).toBool(), true);

    checker.handleReply(QStringLiteral("req-1"), QStringLiteral("update.check"), true, QVariantMap{
        {QStringLiteral("state"), QStringLiteral("update_available")},
        {QStringLiteral("reason"), QStringLiteral("verified")},
        {QStringLiteral("current_version"), QStringLiteral("0.78.0")},
        {QStringLiteral("latest_version"), QStringLiteral("0.99.0")},
        {QStringLiteral("signature_status"), QStringLiteral("verified")},
        {QStringLiteral("download_page_url"), QStringLiteral("https://github.com/peerpolis/peerpolis-music/releases/tag/v0.99.0")},
        {QStringLiteral("channel"), QStringLiteral("stable")},
    }, QString());
    QCOMPARE(checker.state(), QStringLiteral("update_available"));
    QCOMPARE(checker.signatureStatus(), QStringLiteral("verified"));
    QCOMPARE(checker.latestVersion(), QStringLiteral("0.99.0"));
    QCOMPARE(checker.downloadUrl(), QStringLiteral("https://github.com/peerpolis/peerpolis-music/releases/tag/v0.99.0"));
    QCOMPARE(availableSpy.count(), 1);
    QCOMPARE(availableSpy.at(0).at(0).toString(), QStringLiteral("0.99.0"));
    QCOMPARE(availableSpy.at(0).at(1).toBool(), true);
    QVERIFY(changedSpy.count() >= 2);
}

void TestM68TrayActionsAndMiniPlayer::updateCheckerFailureAndUnverified()
{
    UpdateChecker checker;
    checker.setRpc([](const QString&, const QVariantMap&) { return QStringLiteral("req-2"); });
    QSignalSpy availableSpy(&checker, &UpdateChecker::updateAvailable);

    checker.check(false);
    checker.handleReply(QStringLiteral("req-2"), QStringLiteral("update.check"), true, QVariantMap{
        {QStringLiteral("state"), QStringLiteral("unverified")},
        {QStringLiteral("latest_version"), QStringLiteral("0.99.0")},
        {QStringLiteral("signature_status"), QStringLiteral("unverified")},
        {QStringLiteral("download_page_url"), QStringLiteral("https://github.com/peerpolis/peerpolis-music/releases/tag/v0.99.0")},
    }, QString());
    QCOMPARE(checker.state(), QStringLiteral("unverified"));
    QCOMPARE(availableSpy.count(), 1);
    QCOMPARE(availableSpy.at(0).at(1).toBool(), false);

    checker.setRpc([](const QString&, const QVariantMap&) { return QStringLiteral("req-3"); });
    checker.check(true);
    checker.handleReply(QStringLiteral("req-3"), QStringLiteral("update.check"), false, QVariant(), QStringLiteral("offline"));
    QCOMPARE(checker.state(), QStringLiteral("check_failed"));
    QCOMPARE(checker.reason(), QStringLiteral("offline"));
    QVERIFY(checker.downloadUrl().isEmpty());

    checker.check(true);
    checker.handleReply(QStringLiteral("req-3"), QStringLiteral("update.check"), true, QVariantMap{
        {QStringLiteral("state"), QStringLiteral("update_available")},
        {QStringLiteral("latest_version"), QStringLiteral("1.0.0")},
        {QStringLiteral("signature_status"), QStringLiteral("verified")},
        {QStringLiteral("download_page_url"), QStringLiteral("https://evil.example/v1.0.0")},
    }, QString());
    QCOMPARE(availableSpy.count(), 2);
}

void TestM68TrayActionsAndMiniPlayer::downloadPageUrlPolicy()
{
    QVERIFY(UpdateChecker::isAllowedDownloadUrl(
        QStringLiteral("https://github.com/peerpolis/peerpolis-music/releases/tag/v0.99.0")));
    QVERIFY(!UpdateChecker::isAllowedDownloadUrl(
        QStringLiteral("http://github.com/peerpolis/peerpolis-music/releases/tag/v0.99.0")));
    QVERIFY(!UpdateChecker::isAllowedDownloadUrl(
        QStringLiteral("https://evil.example/peerpolis/peerpolis-music/releases/tag/v0.99.0")));
    QVERIFY(!UpdateChecker::isAllowedDownloadUrl(
        QStringLiteral("https://github.com/other/repo/releases/tag/v0.99.0")));
    QVERIFY(!UpdateChecker::isAllowedDownloadUrl(QString()));
}

void TestM68TrayActionsAndMiniPlayer::TestM66_11TrayRoutesToCastWhenCasting()
{
    auto mockBackend = std::make_unique<MockAudioBackend>();
    MockAudioBackend* rawBackend = mockBackend.get();
    AudioController audio(std::move(mockBackend));
    audio.playTrackList({makeTrack(QStringLiteral("t1"), QStringLiteral("One"), QStringLiteral("Artist")),
                         makeTrack(QStringLiteral("t2"), QStringLiteral("Two"), QStringLiteral("Artist"))},
                        0);
    audio.applyResolvedStream(makeCandidate(QStringLiteral("c1")));
    QTRY_VERIFY(audio.playing());
    const int playsBeforeCast = rawBackend->playCalls;

    FakeCastBackend castBackend;
    CastController cast(nullptr, &audio);
    cast.setBackendForTest(&castBackend);

    FakeTrayPresenter presenter;
    TrayController tray(&audio);
    tray.setCastController(&cast);
    tray.setPresenter(&presenter);

    cast.startCast(QStringLiteral("abcdef0123456789abcdef0123456789"));
    QTRY_VERIFY_WITH_TIMEOUT(cast.casting(), 3000);
    castBackend.calls.clear();

    QCOMPARE(tray.iconState(), TrayIconState::Playing);
    QCOMPARE(labelFor(presenter.menu, QStringLiteral("play_pause")), QStringLiteral("&Pause"));

    // Play/Pause routes to CastController, updating tray icon/menu to Paused.
    QVERIFY(presenter.trigger(QStringLiteral("play_pause")));
    QVERIFY(castBackend.calls.contains(QStringLiteral("transport:pause")));
    QCOMPARE(tray.iconState(), TrayIconState::Paused);
    QCOMPARE(labelFor(presenter.menu, QStringLiteral("play_pause")), QStringLiteral("&Play"));
    QCOMPARE(rawBackend->playCalls, playsBeforeCast);

    // Resume via tray routes to CastController.
    QVERIFY(presenter.trigger(QStringLiteral("play_pause")));
    QVERIFY(castBackend.calls.contains(QStringLiteral("transport:play")));
    QCOMPARE(tray.iconState(), TrayIconState::Playing);
    QCOMPARE(rawBackend->playCalls, playsBeforeCast);

    // Next routes to CastController without starting local playback.
    QVERIFY(presenter.trigger(QStringLiteral("next")));
    QCOMPARE(audio.currentTrack().value(QStringLiteral("title")).toString(), QStringLiteral("Two"));
    QCOMPARE(rawBackend->playCalls, playsBeforeCast);
}

QTEST_MAIN(TestM68TrayActionsAndMiniPlayer)
#include "test_m68_desktop.moc"
