// UI Milestone 23 offscreen tests: Follow state before/after metadata load,
// error feedback, local artists, and the Music Taste rename/navigation.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QGuiApplication>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlEngine>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace {

QQuickItem* createView(m16::Harness& harness, const QString& typeName, int width = 960, int height = 720) {
    auto* component = new QQmlComponent(&harness.engine);
    component->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        delete component;
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        component->setParent(item);
        item->setSize(QSizeF(width, height));
    } else {
        delete component;
    }
    return item;
}

void collect(QQuickItem* root, const QString& name, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collect(child, name, out);
}

QQuickItem* findItem(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collect(root, name, out);
    return out.isEmpty() ? nullptr : out.first();
}

QStringList renderedTexts(QQuickItem* root) {
    QStringList out;
    if (root == nullptr) return out;
    if (root->metaObject()->indexOfProperty("text") >= 0) {
        const QString text = root->property("text").toString();
        if (!text.isEmpty()) out.append(text);
    }
    for (QQuickItem* child : root->childItems()) out.append(renderedTexts(child));
    return out;
}

QVariantMap statusPayload(bool followed, const QString& name = QStringLiteral("@")) {
    return {
        {QStringLiteral("followed"), followed},
        {QStringLiteral("artist_key"), QStringLiteral("artist-at")},
        {QStringLiteral("name"), name},
    };
}

QVariantMap artistPayload(bool followed) {
    return {
        {QStringLiteral("mbid"), QStringLiteral("artist-at")},
        {QStringLiteral("name"), QStringLiteral("@")},
        {QStringLiteral("accent_hex"), QStringLiteral("#336699")},
        {QStringLiteral("popular_tracks"), QVariantList{}},
        {QStringLiteral("albums"), QVariantList{}},
        {QStringLiteral("is_followed"), followed},
    };
}

void loadArtist(QQuickItem* view, const QString& mbid, const QString& hintTitle) {
    QVariantMap hint;
    if (!hintTitle.isEmpty()) hint.insert(QStringLiteral("title"), hintTitle);
    QVERIFY(QMetaObject::invokeMethod(view, "loadArtist",
                                      Q_ARG(QVariant, mbid),
                                      Q_ARG(QVariant, QVariant::fromValue(hint))));
}

bool replyStatus(StubCoreBridge& bridge, bool followed, const QString& name = QStringLiteral("@")) {
    const QString id = bridge.lastRequestIdFor(QStringLiteral("library.followedArtists.status"));
    if (id.isEmpty()) return false;
    bridge.reply(id, QStringLiteral("library.followedArtists.status"), statusPayload(followed, name));
    return true;
}

QObject* toastService(m16::Harness& harness) {
    return harness.engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"),
                                                     QStringLiteral("ToastService"));
}

} // namespace

class TestM23Ui : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void followEnabledBeforeMetadataLoad();
    void followDisabledWithoutIdentity();
    void followDisabledWhenCoreDisconnected();
    void followToggleWhileMetadataLoading();
    void followToggleFailureShowsToast();
    void followMetadataFailureKeepsFollowEnabled();
    void followLateMetadataCannotOverwriteToggle();
    void followLocalArtistEnabled();
    void followStatusPendingDisables();
    void followReconnectDoesNotDuplicatePendingStatus();
    void followStatusFailureDisables();
    void followTooltipMatchesState();
    void sidebarMusicTasteLabelAndAccessibility();
    void mainRouteTaste();
    void mainHistoryStability();
    void legacyStatsRouteAlias();
    void searchQueryNoticeRenders();
    void musicTasteViewLoads();
};

void TestM23Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM23Ui::followEnabledBeforeMetadataLoad() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QVERIFY(replyStatus(bridge, false));
    QQuickItem* button = findItem(view, QStringLiteral("artistFollowButton"));
    QVERIFY(button != nullptr);
    QVERIFY2(button->property("enabled").toBool(), "Follow must be enabled while metadata loads");
    QVERIFY(!view->property("loaded").toBool());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followDisabledWithoutIdentity() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    QVERIFY(!view->property("canFollow").toBool());
    QQuickItem* button = findItem(view, QStringLiteral("artistFollowButton"));
    if (button != nullptr) QVERIFY(!button->property("enabled").toBool());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followDisabledWhenCoreDisconnected() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    bridge.setCoreConnected(false);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QCOMPARE(bridge.requestCount(QStringLiteral("library.followedArtists.status")), 0);
    QVERIFY(!view->property("canFollow").toBool());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followToggleWhileMetadataLoading() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QVERIFY(replyStatus(bridge, false));
    QVERIFY(QMetaObject::invokeMethod(view, "toggleFollow"));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("library.followedArtists.toggle"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("mbid")).toString(), QStringLiteral("artist-at"));
    QCOMPARE(call->params.value(QStringLiteral("name")).toString(), QStringLiteral("@"));
    bridge.reply(call->requestId, QStringLiteral("library.followedArtists.toggle"),
                 QVariantMap{{QStringLiteral("followed"), true},
                             {QStringLiteral("artist_key"), QStringLiteral("artist-at")}});
    QQuickItem* button = findItem(view, QStringLiteral("artistFollowButton"));
    QVERIFY(button != nullptr);
    // UI M87: the follow state glyph is an Icon next to the label.
    QQuickItem* followLabel = button->findChild<QQuickItem*>(QStringLiteral("artistFollowLabel"));
    QVERIFY(followLabel != nullptr);
    QCOMPARE(followLabel->property("text").toString(), QStringLiteral("Following"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followToggleFailureShowsToast() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QObject* toast = toastService(harness);
    QVERIFY(toast != nullptr);
    QMetaObject::invokeMethod(toast, "clear");
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QVERIFY(replyStatus(bridge, false));
    QVERIFY(QMetaObject::invokeMethod(view, "toggleFollow"));
    const QString id = bridge.lastRequestIdFor(QStringLiteral("library.followedArtists.toggle"));
    bridge.fail(id, QStringLiteral("library.followedArtists.toggle"), QStringLiteral("db locked"));
    QVERIFY(toast->property("toasts").toList().size() > 0);
    QVERIFY(view->property("canFollow").toBool());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followMetadataFailureKeepsFollowEnabled() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QVERIFY(replyStatus(bridge, true));
    const QString catalogId = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
    QVERIFY(!catalogId.isEmpty());
    bridge.fail(catalogId, QStringLiteral("catalog.artist"), QStringLiteral("provider down"));
    QVERIFY(view->property("canFollow").toBool());
    QVERIFY(QMetaObject::invokeMethod(view, "toggleFollow"));
    QVERIFY(bridge.lastCallFor(QStringLiteral("library.followedArtists.toggle")) != nullptr);
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followLateMetadataCannotOverwriteToggle() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QVERIFY(replyStatus(bridge, true));
    const QString catalogId = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
    QVERIFY(!catalogId.isEmpty());
    bridge.reply(catalogId, QStringLiteral("catalog.artist"), artistPayload(false));
    QQuickItem* button = findItem(view, QStringLiteral("artistFollowButton"));
    QVERIFY(button != nullptr);
    // UI M87: the follow state glyph is an Icon next to the label.
    QQuickItem* followLabel = button->findChild<QQuickItem*>(QStringLiteral("artistFollowLabel"));
    QVERIFY(followLabel != nullptr);
    QCOMPARE(followLabel->property("text").toString(), QStringLiteral("Following"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followLocalArtistEnabled() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("local:artist:sym-40"), QStringLiteral("@"));
    QVERIFY(replyStatus(bridge, false));
    QQuickItem* button = findItem(view, QStringLiteral("artistFollowButton"));
    QVERIFY(button != nullptr);
    QVERIFY(button->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(view, "toggleFollow"));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("library.followedArtists.toggle"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("mbid")).toString(), QStringLiteral("local:artist:sym-40"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followStatusPendingDisables() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QQuickItem* button = findItem(view, QStringLiteral("artistFollowButton"));
    QVERIFY(button != nullptr);
    QVERIFY(!button->property("enabled").toBool());
    QQuickItem* tooltip = findItem(view, QStringLiteral("artistFollowTooltip"));
    QVERIFY(tooltip != nullptr);
    QCOMPARE(tooltip->property("text").toString(), QStringLiteral("Checking follow state…"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followReconnectDoesNotDuplicatePendingStatus() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QCOMPARE(bridge.requestCount(QStringLiteral("library.followedArtists.status")), 1);
    bridge.setCoreConnected(false);
    bridge.setCoreConnected(true);
    QCOMPARE(bridge.requestCount(QStringLiteral("library.followedArtists.status")), 1);
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followStatusFailureDisables() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    const QString statusId = bridge.lastRequestIdFor(QStringLiteral("library.followedArtists.status"));
    bridge.fail(statusId, QStringLiteral("library.followedArtists.status"), QStringLiteral("db error"));
    const QString catalogId = bridge.lastRequestIdFor(QStringLiteral("catalog.artist"));
    bridge.fail(catalogId, QStringLiteral("catalog.artist"), QStringLiteral("provider down"));
    QVERIFY(!view->property("canFollow").toBool());
    QQuickItem* tooltip = findItem(view, QStringLiteral("artistFollowTooltip"));
    QVERIFY(tooltip != nullptr);
    QCOMPARE(tooltip->property("text").toString(),
             QStringLiteral("Follow state unavailable until the artist loads."));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::followTooltipMatchesState() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("ArtistView"));
    QVERIFY(view != nullptr);
    loadArtist(view, QStringLiteral("artist-at"), QStringLiteral("@"));
    QVERIFY(replyStatus(bridge, true));
    QQuickItem* tooltip = findItem(view, QStringLiteral("artistFollowTooltip"));
    QVERIFY(tooltip != nullptr);
    QCOMPARE(tooltip->property("text").toString(), QStringLiteral("Unfollow \"@\""));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::sidebarMusicTasteLabelAndAccessibility() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* sidebar = createView(harness, QStringLiteral("Sidebar"), 260, 720);
    QVERIFY(sidebar != nullptr);
    QQuickItem* nav = findItem(sidebar, QStringLiteral("sidebarNav_Taste"));
    QVERIFY(nav != nullptr);
    QCOMPARE(nav->property("navAccessibleName").toString(), QStringLiteral("Music Taste"));
    const QVariantMap modelData = nav->property("modelData").toMap();
    QCOMPARE(modelData.value(QStringLiteral("label")).toString(), QStringLiteral("Music Taste"));
    QCOMPARE(modelData.value(QStringLiteral("icon")).toString(), QStringLiteral("graphic_eq"));
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::mainRouteTaste() {
    m16::MainFixture fixture;
    QVERIFY(fixture.init());
    QVERIFY(fixture.navigateTo(QStringLiteral("Taste")));
    QObject* root = fixture.rootObj.get();
    QCOMPARE(root->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
             QStringLiteral("Taste"));
    QQuickItem* view = fixture.findItem(QStringLiteral("musicTasteView"));
    QVERIFY(view != nullptr);
    QVERIFY(view->property("visible").toBool());
    QQuickItem* title = fixture.findItem(QStringLiteral("tasteHeaderTitle"));
    QVERIFY(title != nullptr);
    QCOMPARE(title->property("text").toString(), QStringLiteral("Music Taste"));
    const QStringList texts = renderedTexts(fixture.window->contentItem());
    QVERIFY(!texts.contains(QStringLiteral("Retrospectiva • Listening Stats")));
    m16::verifyNoWarnings(fixture.harness.warnings);
}

void TestM23Ui::mainHistoryStability() {
    m16::MainFixture fixture;
    QVERIFY(fixture.init());
    QVERIFY(fixture.navigateTo(QStringLiteral("Home")));
    QVERIFY(fixture.navigateTo(QStringLiteral("Taste")));
    QVERIFY(fixture.navigateTo(QStringLiteral("Search")));
    QVERIFY(QMetaObject::invokeMethod(fixture.window, "goBack"));
    QCOMPARE(fixture.rootObj->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
             QStringLiteral("Taste"));
    QVERIFY(QMetaObject::invokeMethod(fixture.window, "goForward"));
    QCOMPARE(fixture.rootObj->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
             QStringLiteral("Search"));
    m16::verifyNoWarnings(fixture.harness.warnings);
}

void TestM23Ui::legacyStatsRouteAlias() {
    m16::MainFixture fixture;
    QVERIFY(fixture.init());
    QVERIFY(fixture.navigateTo(QStringLiteral("Stats")));
    QCOMPARE(fixture.rootObj->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
             QStringLiteral("Taste"));
    QQuickItem* view = fixture.findItem(QStringLiteral("musicTasteView"));
    QVERIFY(view != nullptr);
    QVERIFY(view->property("visible").toBool());
    m16::verifyNoWarnings(fixture.harness.warnings);
}

void TestM23Ui::searchQueryNoticeRenders() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("SearchView"));
    QVERIFY(view != nullptr);
    QVERIFY(QMetaObject::invokeMethod(view, "runSearchForced",
                                      Q_ARG(QVariant, QStringLiteral("@")),
                                      Q_ARG(QVariant, QStringLiteral("all"))));
    const QString requestId = bridge.lastRequestIdFor(QStringLiteral("catalog.search"));
    QVERIFY(!requestId.isEmpty());
    QVariantMap data;
    data.insert(QStringLiteral("query"), QStringLiteral("@"));
    data.insert(QStringLiteral("filter"), QStringLiteral("all"));
    data.insert(QStringLiteral("degraded"), false);
    data.insert(QStringLiteral("tracks"), QVariantList{});
    data.insert(QStringLiteral("artists"), QVariantList{});
    data.insert(QStringLiteral("albums"), QVariantList{});
    data.insert(QStringLiteral("warnings"),
                QStringList{QStringLiteral("Symbol-only names can't be matched in your local files; showing online catalog and saved-library matches.")});
    bridge.reply(requestId, QStringLiteral("catalog.search"), data);
    QQuickItem* notice = findItem(view, QStringLiteral("searchQueryNotice"));
    QVERIFY(notice != nullptr);
    QVERIFY(notice->property("visible").toBool());
    m16::verifyNoWarnings(harness.warnings);
}

void TestM23Ui::musicTasteViewLoads() {
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    QQuickItem* view = createView(harness, QStringLiteral("MusicTasteView"));
    QVERIFY(view != nullptr);
    QCOMPARE(view->objectName(), QStringLiteral("musicTasteView"));
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM23Ui)
#include "test_m23_ui.moc"
