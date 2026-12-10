// UI Milestone 63 offscreen tests: one unified external-search action (no
// dedicated YouTube button, no duplicate pass), honest disabled states, the
// direct-YouTube fallback banner and the no-audio reason supplied by Go.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

QString itemText(QQuickItem* root, const QString& name)
{
    QQuickItem* item = findVisualByName(root, name);
    return item != nullptr ? item->property("text").toString() : QString();
}

QVariantMap m63Track()
{
    QVariantMap track;
    track.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-m63-ui"));
    track.insert(QStringLiteral("title"), QStringLiteral("Nightcall"));
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Kavinsky"));
    track.insert(QStringLiteral("album_title"), QStringLiteral("OutRun"));
    track.insert(QStringLiteral("duration_ms"), 258000);
    return track;
}

} // namespace

class TestM63Ui : public QObject {
    Q_OBJECT

private slots:
    void oneUnifiedAction();
    void searchingStateHidesTheAction();
    void offlineDisablesWithReason();
    void noProvidersDisablesWithReason();
    void fallbackBannerAndNoAudioReason();
};

void TestM63Ui::oneUnifiedAction()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(480, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());

    bridge.setCapabilities(true, QVariantMap{{QStringLiteral("youtube"), true}}, QVariantMap{});
    controller.inspectedTrack = m63Track();
    controller.currentTrack = m63Track();
    controller.externalAvailable = true;
    emit controller.propertyChanged();
    QTest::qWait(40);

    QVERIFY2(findVisualByName(view.get(), QStringLiteral("sourcesSearchYouTubeButton")) == nullptr,
             "the dedicated YouTube button must be gone");
    QVERIFY2(findVisualByName(view.get(), QStringLiteral("sourcesSearchExternalButton")) == nullptr,
             "the generic addon button must be replaced by the unified action");

    QQuickItem* action = findVisualByName(view.get(), QStringLiteral("sourcesSearchAllButton"));
    QVERIFY(action != nullptr);
    QVERIFY(action->isVisible());
    QVERIFY(action->property("enabled").toBool());
    QCOMPARE(action->property("text").toString(), QStringLiteral("Search all sources"));
    QVERIFY(QMetaObject::invokeMethod(action, "clicked"));
    QCOMPARE(controller.searchAllCalls, 1);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM63Ui::searchingStateHidesTheAction()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(480, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());

    bridge.setCapabilities(true, QVariantMap{{QStringLiteral("youtube"), true}}, QVariantMap{});
    controller.inspectedTrack = m63Track();
    controller.currentTrack = m63Track();
    controller.externalAvailable = true;
    controller.sourcesLoading = true;
    controller.sourcesSearching = true;
    controller.sourcesPhase = QStringLiteral("provider");
    emit controller.propertyChanged();
    QTest::qWait(40);

    QQuickItem* hiddenAction = findVisualByName(view.get(), QStringLiteral("sourcesSearchAllButton"));
    QVERIFY(hiddenAction == nullptr || !hiddenAction->isVisible());
    QVERIFY(findVisualByName(view.get(), QStringLiteral("sourcesStopSearchButton")) != nullptr);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM63Ui::offlineDisablesWithReason()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(480, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());

    bridge.setCoreConnected(false);
    controller.inspectedTrack = m63Track();
    controller.currentTrack = m63Track();
    controller.externalAvailable = true;
    emit controller.propertyChanged();
    QTest::qWait(40);

    QQuickItem* action = findVisualByName(view.get(), QStringLiteral("sourcesSearchAllButton"));
    QVERIFY(action != nullptr);
    QVERIFY(!action->property("enabled").toBool());
    const QString reason = itemText(view.get(), QStringLiteral("sourcesSearchAllReason"));
    QVERIFY2(reason.contains(QStringLiteral("offline")), qPrintable(reason));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM63Ui::noProvidersDisablesWithReason()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(480, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());

    bridge.setCapabilities(true, QVariantMap{{QStringLiteral("youtube"), false}}, QVariantMap{});
    controller.inspectedTrack = m63Track();
    controller.currentTrack = m63Track();
    controller.externalAvailable = false;
    emit controller.propertyChanged();
    QTest::qWait(40);

    QQuickItem* action = findVisualByName(view.get(), QStringLiteral("sourcesSearchAllButton"));
    QVERIFY(action != nullptr);
    QVERIFY(!action->property("enabled").toBool());
    const QString reason = itemText(view.get(), QStringLiteral("sourcesSearchAllReason"));
    QVERIFY2(reason.contains(QStringLiteral("No external sources")), qPrintable(reason));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM63Ui::fallbackBannerAndNoAudioReason()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(480, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SourcesPanel"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());

    bridge.setCapabilities(true, QVariantMap{{QStringLiteral("youtube"), true}}, QVariantMap{});
    controller.inspectedTrack = m63Track();
    controller.currentTrack = m63Track();
    controller.externalAvailable = true;
    controller.playFallbackNotice = QStringLiteral("Playing from YouTube Music — still searching other sources.");
    controller.noAudioReason = QStringLiteral("No source could start within the playback deadline. Check your addons in Settings.");
    emit controller.propertyChanged();
    QTest::qWait(40);

    QCOMPARE(itemText(view.get(), QStringLiteral("sourcesFallbackBanner")),
             QStringLiteral("Playing from YouTube Music — still searching other sources."));
    QVERIFY(itemText(view.get(), QStringLiteral("sourcesNoAudioReason"))
                .contains(QStringLiteral("No source could start")));

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM63Ui)
#include "test_m63_ui.moc"
