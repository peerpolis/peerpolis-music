// UI Milestone 68 offscreen suite: mini player, desktop settings, update card,
// diagnostics bundle dialog, crash banner and quit confirmation.
//
// Hermetic: stub core/audio context properties and a fake DesktopIntegration;
// no core, no daemon, no tray, no network and no real settings file.

#include "fake_desktop_integration.h"
#include "stub_core_bridge.h"

#include <QGuiApplication>
#include <QList>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QTest>
#include <QtTest/QtTest>

#include <memory>

namespace {

class Harness {
public:
    Harness()
    {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }

    void expose(QObject* bridge, QObject* audio, QObject* desktop)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), audio);
        engine.rootContext()->setContextProperty(QStringLiteral("desktopIntegration"), desktop);
    }

    std::unique_ptr<QQmlComponent> comp(const QString& typeName)
    {
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return component;
    }

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host()
    {
        window.resize(1180, 760);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QQuickItem* createItem(Harness& harness, Host& host, const QString& typeName)
{
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(1180, 760));
    }
    return item;
}

QObject* createPopup(Harness& harness, Host& host, const QString& typeName)
{
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    QObject* object = component->create(harness.engine.rootContext());
    if (object != nullptr) {
        object->setProperty("parent", QVariant::fromValue(host.window.contentItem()));
    }
    return object;
}

QQuickItem* findControl(QObject* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    const auto items = root->findChildren<QQuickItem*>();
    for (QQuickItem* item : items) {
        if (item->objectName() == name) return item;
    }
    return nullptr;
}

QQuickItem* findByName(QObject* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (auto* item = qobject_cast<QQuickItem*>(root)) {
        if (item->objectName() == name) return item;
        for (QQuickItem* child : item->childItems()) {
            if (QQuickItem* hit = findByName(child, name)) return hit;
        }
    }
    const auto children = root->findChildren<QQuickItem*>();
    for (QQuickItem* child : children) {
        if (child->objectName() == name) return child;
    }
    return nullptr;
}

bool click(QQuickItem* item)
{
    return item != nullptr && QMetaObject::invokeMethod(item, "clicked");
}

QStringList visibleTexts(QQuickItem* root)
{
    QStringList texts;
    const auto labels = root->findChildren<QQuickItem*>();
    for (QQuickItem* item : labels) {
        const QVariant text = item->property("text");
        if (text.isValid()) texts.append(text.toString());
    }
    return texts;
}

} // namespace

class TestM68Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void miniPlayerUsesSharedController();
    void miniPlayerReflectsState();
    void closeToTrayHidesInsteadOfQuitting();
    void trayUnavailableHidesControls();
    void settingsDesktopSectionPersists();
    void crashOptInRequiresExplanation();
    void crashBannerPreviewsAndDeletes();
    void updateCardStates();
    void updateOffersOnlyDownloadPage();
    void bundlePreviewBeforeSave();
    void bundleShowsRedactionNotice();
    void quitConfirmationWithActivePlayback();
    void trayQuitWithPlaybackShowsConfirmationOnHiddenWindow();
    void hiddenWindowMiniPlayerAndFullscreenClosedBeforeQuitDialog();
    void accessibilityAndHints();
};

void TestM68Ui::initTestCase()
{
    QQuickStyle::setStyle(QStringLiteral("Basic"));
    QGuiApplication::setQuitOnLastWindowClosed(false);
}

void TestM68Ui::miniPlayerUsesSharedController()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    audio.hasCurrentTrack = true;
    audio.playing = true;
    audio.canGoNext = true;
    audio.canGoPrevious = true;
    QQuickItem* player = createItem(harness, host, QStringLiteral("MiniPlayer"));
    QVERIFY(player != nullptr);

    QVERIFY(click(findByName(player, QStringLiteral("miniPlayerPlayPause"))));
    QCOMPARE(audio.togglePlayPauseCalls, 1);
    QVERIFY(click(findByName(player, QStringLiteral("miniPlayerNext"))));
    QCOMPARE(audio.nextCalls, 1);
    QVERIFY(click(findByName(player, QStringLiteral("miniPlayerPrevious"))));
    QCOMPARE(audio.previousCalls, 1);
    QCOMPARE(audio.togglePlayPauseCalls, 1);
}

void TestM68Ui::miniPlayerReflectsState()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    audio.hasCurrentTrack = true;
    audio.playing = true;
    audio.canGoNext = false;
    QQuickItem* player = createItem(harness, host, QStringLiteral("MiniPlayer"));
    QVERIFY(player != nullptr);
    QQuickItem* playButton = findByName(player, QStringLiteral("miniPlayerPlayPause"));
    QVERIFY(playButton != nullptr);
    // UI M87: the transport pictogram is the contentItem Icon's name.
    QQuickItem* playIcon = qvariant_cast<QQuickItem*>(playButton->property("contentItem"));
    QVERIFY(playIcon != nullptr);
    QCOMPARE(playIcon->property("name").toString(), QStringLiteral("pause"));
    QVERIFY(!findByName(player, QStringLiteral("miniPlayerNext"))->property("enabled").toBool());

    audio.playing = false;
    audio.paused = true;
    emit audio.propertyChanged();
    QTest::qWait(10);
    QCOMPARE(playIcon->property("name").toString(), QStringLiteral("play_arrow"));
}

void TestM68Ui::closeToTrayHidesInsteadOfQuitting()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    desktop.trayAvailable = true;
    desktop.closeToTray = true;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);

    auto component = harness.comp(QStringLiteral("Main"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> root(component->create(harness.engine.rootContext()));
    QVERIFY(root != nullptr);
    auto* window = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(window != nullptr);
    window->show();
    QVERIFY(QTest::qWaitForWindowExposed(window));

    window->close();
    QTRY_VERIFY(!window->isVisible());
    QVERIFY(window->property("lastCloseHidToTray").toBool());

    desktop.closeToTray = false;
    emit desktop.settingsChanged();
    QTRY_VERIFY(!window->property("closeToTrayEffective").toBool());
}

void TestM68Ui::trayUnavailableHidesControls()
{
    FakeDesktopIntegration desktop;
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* section = createItem(harness, host, QStringLiteral("DesktopSettingsSection"));
    QVERIFY(section != nullptr);
    QTest::qWait(10);
    QQuickItem* traySwitch = findByName(section, QStringLiteral("desktopTraySwitch"));
    QVERIFY(traySwitch != nullptr);
    QVERIFY(!traySwitch->property("enabled").toBool());
    QVERIFY(!findByName(section, QStringLiteral("desktopCloseToTraySwitch"))->property("enabled").toBool());
}

void TestM68Ui::settingsDesktopSectionPersists()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QVERIFY(QMetaObject::invokeMethod(settings, "loadAll"));
    const QString settingsReq = bridge.lastRequestIdFor(QStringLiteral("settings.get"));
    QVERIFY(!settingsReq.isEmpty());
    bridge.reply(settingsReq, QStringLiteral("settings.get"), QVariantMap{
        {QStringLiteral("desktop"), QVariantMap{
            {QStringLiteral("tray_enabled"), false},
            {QStringLiteral("close_to_tray"), false},
            {QStringLiteral("notifications_enabled"), false},
            {QStringLiteral("update_channel"), QStringLiteral("beta")},
            {QStringLiteral("crash_reports_enabled"), false},
        }},
    });
    QTest::qWait(20);
    QCOMPARE(settings->property("desktopTrayEnabled").toBool(), false);
    QCOMPARE(settings->property("desktopUpdateChannel").toString(), QStringLiteral("beta"));

    QVERIFY(QMetaObject::invokeMethod(settings, "saveSettings"));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("settings.update"));
    QVERIFY(call != nullptr);
    const QVariantMap desktopPayload = call->params.value(QStringLiteral("desktop")).toMap();
    QCOMPARE(desktopPayload.value(QStringLiteral("tray_enabled")).toBool(), false);
    QCOMPARE(desktopPayload.value(QStringLiteral("update_channel")).toString(), QStringLiteral("beta"));
    QVERIFY(desktopPayload.contains(QStringLiteral("crash_reports_enabled")));
}

void TestM68Ui::crashOptInRequiresExplanation()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* section = createItem(harness, host, QStringLiteral("DesktopSettingsSection"));
    QVERIFY(section != nullptr);
    QSignalSpy changed(section, SIGNAL(settingChanged(QString, bool)));
    QVERIFY(QMetaObject::invokeMethod(section, "requestCrashToggle", Q_ARG(QVariant, QVariant(true))));
    QTest::qWait(20);
    QObject* consent = section->findChild<QObject*>(QStringLiteral("crashConsentDialog"));
    QVERIFY(consent != nullptr);
    QTRY_VERIFY(consent->property("opened").toBool());
    QCOMPARE(changed.count(), 0);

    QQuickItem* enable = findControl(section, QStringLiteral("desktopCrashConsentEnable"));
    QVERIFY(click(enable));
    QTRY_COMPARE(changed.count(), 1);
    QCOMPARE(changed.at(0).at(0).toString(), QStringLiteral("crash_reports_enabled"));
    QCOMPARE(changed.at(0).at(1).toBool(), true);
}

void TestM68Ui::crashBannerPreviewsAndDeletes()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* section = createItem(harness, host, QStringLiteral("DesktopSettingsSection"));
    QVERIFY(section != nullptr);
    section->setProperty("crashReportAvailable", true);
    section->setProperty("crashReportSummary", QStringLiteral("A crash report from 2026-12-11 is available."));
    QTest::qWait(20);
    QSignalSpy previewSpy(section, SIGNAL(crashPreviewRequested()));
    QSignalSpy deleteSpy(section, SIGNAL(crashDeleteRequested()));
    QVERIFY(click(findByName(section, QStringLiteral("desktopCrashPreviewButton"))));
    QCOMPARE(previewSpy.count(), 1);
    QVERIFY(click(findByName(section, QStringLiteral("desktopCrashDeleteButton"))));
    QCOMPARE(deleteSpy.count(), 1);
}

void TestM68Ui::updateCardStates()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* card = createItem(harness, host, QStringLiteral("UpdateCard"));
    QVERIFY(card != nullptr);
    QQuickItem* status = findByName(card, QStringLiteral("updateStatusLabel"));
    QVERIFY(status != nullptr);

    card->setProperty("state", QStringLiteral("up_to_date"));
    card->setProperty("currentVersion", QStringLiteral("0.78.0"));
    QTest::qWait(10);
    QVERIFY(status->property("text").toString().contains(QStringLiteral("latest version")));

    card->setProperty("state", QStringLiteral("update_available"));
    card->setProperty("latestVersion", QStringLiteral("0.99.0"));
    card->setProperty("signatureStatus", QStringLiteral("verified"));
    QTest::qWait(10);
    QVERIFY(status->property("text").toString().contains(QStringLiteral("0.99.0")));
    QVERIFY(findByName(card, QStringLiteral("updateDownloadPageButton"))->property("visible").toBool());
    QVERIFY(findByName(card, QStringLiteral("updateDismissButton"))->property("visible").toBool());

    card->setProperty("state", QStringLiteral("unverified"));
    card->setProperty("signatureStatus", QStringLiteral("unverified"));
    QTest::qWait(10);
    QVERIFY(status->property("text").toString().contains(QStringLiteral("cannot verify")));

    card->setProperty("state", QStringLiteral("check_failed"));
    card->setProperty("reason", QStringLiteral("invalid_signature"));
    QTest::qWait(10);
    QVERIFY(status->property("text").toString().contains(QStringLiteral("signature verification")));
    QVERIFY(!findByName(card, QStringLiteral("updateDownloadPageButton"))->property("visible").toBool());

    const QStringList texts = visibleTexts(card);
    for (const QString& text : texts) {
        QVERIFY(!text.contains(QStringLiteral("Install")));
        QVERIFY(!text.contains(QStringLiteral("update now"), Qt::CaseInsensitive));
        QVERIFY(!text.contains(QStringLiteral("Download and")));
    }
}

void TestM68Ui::updateOffersOnlyDownloadPage()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* card = createItem(harness, host, QStringLiteral("UpdateCard"));
    QVERIFY(card != nullptr);
    card->setProperty("state", QStringLiteral("update_available"));
    card->setProperty("latestVersion", QStringLiteral("0.99.0"));
    card->setProperty("signatureStatus", QStringLiteral("verified"));
    QTest::qWait(10);
    QSignalSpy downloadSpy(card, SIGNAL(downloadRequested()));
    QSignalSpy checkSpy(card, SIGNAL(checkRequested(bool)));
    QVERIFY(click(findByName(card, QStringLiteral("updateDownloadPageButton"))));
    QCOMPARE(downloadSpy.count(), 1);
    QCOMPARE(checkSpy.count(), 0);
    const auto calls = bridge.calls();
    for (const StubCoreBridge::Call& call : calls) {
        QVERIFY(!call.method.contains(QStringLiteral("install")));
        QVERIFY(!call.method.contains(QStringLiteral("update.download")));
    }
}

void TestM68Ui::bundlePreviewBeforeSave()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QObject* dialog = createPopup(harness, host, QStringLiteral("DiagnosticsBundleDialog"));
    QVERIFY(dialog != nullptr);
    QSignalSpy previewSpy(dialog, SIGNAL(previewRequested()));
    QSignalSpy saveSpy(dialog, SIGNAL(saveRequested(QString)));
    QQuickItem* saveButton = findControl(dialog, QStringLiteral("bundleSaveButton"));
    QVERIFY(saveButton != nullptr);
    QVERIFY(!saveButton->property("enabled").toBool());

    QVERIFY(QMetaObject::invokeMethod(dialog, "open"));
    QTRY_COMPARE(previewSpy.count(), 1);
    dialog->setProperty("bundleText", QStringLiteral("{\"bundle_version\":1}"));
    dialog->setProperty("bundleDigest", QStringLiteral("abc123"));
    QTest::qWait(10);
    QVERIFY(saveButton->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(dialog, "saveTo", Q_ARG(QVariant, QVariant(QStringLiteral("/tmp/bundle.json")))));
    QCOMPARE(saveSpy.count(), 1);
    QCOMPARE(saveSpy.at(0).at(0).toString(), QStringLiteral("/tmp/bundle.json"));
}

void TestM68Ui::bundleShowsRedactionNotice()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());
    QObject* dialog = createPopup(harness, host, QStringLiteral("DiagnosticsBundleDialog"));
    QVERIFY(dialog != nullptr);
    QStringList texts;
    const auto controls = dialog->findChildren<QQuickItem*>();
    for (QQuickItem* control : controls) {
        const QVariant text = control->property("text");
        if (text.isValid()) texts.append(text.toString());
    }
    bool found = false;
    for (const QString& text : texts) {
        if (text.contains(QStringLiteral("No API keys"))) found = true;
        QVERIFY(!text.contains(QStringLiteral("SECRET")));
    }
    QVERIFY(found);
}

void TestM68Ui::quitConfirmationWithActivePlayback()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QObject* dialog = createPopup(harness, host, QStringLiteral("DesktopQuitDialog"));
    QVERIFY(dialog != nullptr);
    dialog->setProperty("playing", true);
    dialog->setProperty("activeDownloads", 2);
    QSignalSpy cancelSpy(dialog, SIGNAL(cancelled()));
    QSignalSpy confirmSpy(dialog, SIGNAL(confirmed()));
    QVERIFY(QMetaObject::invokeMethod(dialog, "open"));
    QTest::qWait(10);
    QVERIFY(click(findControl(dialog, QStringLiteral("desktopQuitCancelButton"))));
    QTRY_COMPARE(cancelSpy.count(), 1);
    QCOMPARE(confirmSpy.count(), 0);

    QVERIFY(QMetaObject::invokeMethod(dialog, "open"));
    QTest::qWait(10);
    QVERIFY(click(findControl(dialog, QStringLiteral("desktopQuitConfirmButton"))));
    QTRY_COMPARE(confirmSpy.count(), 1);
}

void TestM68Ui::trayQuitWithPlaybackShowsConfirmationOnHiddenWindow()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);

    audio.playing = true;
    auto component = harness.comp(QStringLiteral("Main"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> root(component->create(harness.engine.rootContext()));
    QVERIFY(root != nullptr);
    auto* window = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(window != nullptr);
    window->show();
    QVERIFY(QTest::qWaitForWindowExposed(window));

    // Tray Quit while playing and hidden to the tray must surface the window
    // so the confirmation dialog is actually visible.
    window->hide();
    QTRY_VERIFY(!window->isVisible());
    emit desktop.quitRequested();
    QTRY_VERIFY(window->isVisible());

    QObject* dialog = window->findChild<QObject*>(QStringLiteral("desktopQuitDialog"));
    QVERIFY(dialog != nullptr);
    QTRY_VERIFY(dialog->property("opened").toBool());
    QVERIFY(dialog->property("visible").toBool());

    QSignalSpy cancelSpy(dialog, SIGNAL(cancelled()));
    QVERIFY(click(findControl(dialog, QStringLiteral("desktopQuitCancelButton"))));
    QTRY_COMPARE(cancelSpy.count(), 1);
    QTRY_VERIFY(!dialog->property("opened").toBool());
    QVERIFY(audio.playing);
    QVERIFY(window->isVisible());
}

void TestM68Ui::hiddenWindowMiniPlayerAndFullscreenClosedBeforeQuitDialog()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);

    audio.playing = true;
    auto component = harness.comp(QStringLiteral("Main"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> root(component->create(harness.engine.rootContext()));
    QVERIFY(root != nullptr);
    auto* window = qobject_cast<QQuickWindow*>(root.get());
    QVERIFY(window != nullptr);
    window->show();
    QVERIFY(QTest::qWaitForWindowExposed(window));

    QObject* dialog = window->findChild<QObject*>(QStringLiteral("desktopQuitDialog"));
    QVERIFY(dialog != nullptr);
    auto* mini = window->findChild<QQuickWindow*>(QStringLiteral("miniPlayerWindow"));
    QVERIFY(mini != nullptr);
    auto* lyrics = window->findChild<QQuickWindow*>(QStringLiteral("fullscreenLyricsWindow"));
    QVERIFY(lyrics != nullptr);

    // Mini player visible, main window hidden: tray Quit surfaces the main
    // window, hides the mini player and shows the confirmation dialog.
    mini->setProperty("visible", true);
    if (!mini->isVisible()) mini->show();
    QTRY_VERIFY(mini->isVisible());
    window->hide();
    QTRY_VERIFY(!window->isVisible());
    emit desktop.quitRequested();
    QTRY_VERIFY(window->isVisible());
    QVERIFY(!mini->isVisible());
    QTRY_VERIFY(dialog->property("opened").toBool());
    QVERIFY(dialog->property("visible").toBool());
    QVERIFY(click(findControl(dialog, QStringLiteral("desktopQuitCancelButton"))));
    QTRY_VERIFY(!dialog->property("opened").toBool());
    QVERIFY(audio.playing);
    QVERIFY(window->isVisible());

    // Fullscreen lyrics open, main window hidden: tray Quit closes the lyrics
    // window, surfaces the main window and shows the confirmation dialog.
    QVERIFY(QMetaObject::invokeMethod(lyrics, "requestOpen"));
    QTRY_VERIFY(lyrics->isVisible());
    window->hide();
    QTRY_VERIFY(!window->isVisible());
    emit desktop.quitRequested();
    QTRY_VERIFY(window->isVisible());
    QTRY_VERIFY(!lyrics->isVisible());
    QTRY_VERIFY(dialog->property("opened").toBool());
    QVERIFY(dialog->property("visible").toBool());
    QVERIFY(click(findControl(dialog, QStringLiteral("desktopQuitCancelButton"))));
    QTRY_VERIFY(!dialog->property("opened").toBool());
    QVERIFY(audio.playing);
    QVERIFY(window->isVisible());
}

void TestM68Ui::accessibilityAndHints()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    FakeDesktopIntegration desktop;
    Harness harness;
    harness.expose(&bridge, &audio, &desktop);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* player = createItem(harness, host, QStringLiteral("MiniPlayer"));
    QVERIFY(player != nullptr);
    for (const QString& name : {QStringLiteral("miniPlayerPlayPause"), QStringLiteral("miniPlayerPrevious"),
                                QStringLiteral("miniPlayerNext"), QStringLiteral("miniPlayerOpenMain"),
                                QStringLiteral("miniPlayerClose")}) {
        QQuickItem* item = findByName(player, name);
        QVERIFY2(item != nullptr, qPrintable(name));
        // UI M87: the transport pictogram is the contentItem Icon's name;
        // the glyph itself comes from the bundled Material Symbols font.
        QQuickItem* icon = qvariant_cast<QQuickItem*>(item->property("contentItem"));
        QVERIFY2(icon != nullptr, qPrintable(name));
        QVERIFY2(!icon->property("name").toString().isEmpty(), qPrintable(name));
        QVERIFY2(!icon->property("text").toString().isEmpty(), qPrintable(name));
    }
}

QTEST_MAIN(TestM68Ui)
#include "test_m68_ui.moc"
