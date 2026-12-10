// UI Milestone 59.1 offscreen tests: YouTube Music public playlist import.
//
// Hermetic: the stub bridge records every command and emits the replies; the
// UI never resolves, matches or downloads anything by itself.

#include "stub_core_bridge.h"

#include <QList>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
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

    void expose(QObject* bridge)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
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

QQuickItem* createView(Harness& harness, Host& host, const QString& typeName)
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

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

const StubCoreBridge::Call* lastCall(const StubCoreBridge& bridge, const QString& method)
{
    return bridge.lastCallFor(method);
}

QVariantMap previewData(const QString& page, const QString& cursor, int detected, int wouldAdd,
                        int duplicates, int unmatchedCount, int total)
{
    QVariantList entries;
    if (page == QStringLiteral("1")) {
        entries.append(QVariantMap{{QStringLiteral("index"), 0}, {QStringLiteral("display"), QStringLiteral("Known One — Artist A")},
                                   {QStringLiteral("action"), QStringLiteral("add")},
                                   {QStringLiteral("match_tier"), QStringLiteral("library_metadata")}});
        entries.append(QVariantMap{{QStringLiteral("index"), 1}, {QStringLiteral("display"), QStringLiteral("Known One — Artist A")},
                                   {QStringLiteral("action"), QStringLiteral("duplicate_in_file")}});
    } else {
        entries.append(QVariantMap{{QStringLiteral("index"), 0}, {QStringLiteral("display"), QStringLiteral("Known Two — Artist B")},
                                   {QStringLiteral("action"), QStringLiteral("add")},
                                   {QStringLiteral("match_tier"), QStringLiteral("library_metadata")}});
        entries.append(QVariantMap{{QStringLiteral("index"), 1}, {QStringLiteral("display"), QStringLiteral("Unknown — Nobody")},
                                   {QStringLiteral("action"), QStringLiteral("unmatched")},
                                   {QStringLiteral("reason"), QStringLiteral("no_local_match")}});
    }
    QVariantList unmatchedEntries;
    if (unmatchedCount > 0) {
        unmatchedEntries.append(QVariantMap{{QStringLiteral("index"), 1}, {QStringLiteral("display"), QStringLiteral("Unknown — Nobody")},
                                            {QStringLiteral("reason"), QStringLiteral("no_local_match")}});
    }
    QVariantMap data;
    data.insert(QStringLiteral("source_playlist_id"), QStringLiteral("PLtest"));
    data.insert(QStringLiteral("playlist_id"), QStringLiteral("PLtest"));
    data.insert(QStringLiteral("title"), QStringLiteral("Road Trip"));
    data.insert(QStringLiteral("channel"), QStringLiteral("Test Channel"));
    data.insert(QStringLiteral("total"), total);
    data.insert(QStringLiteral("next_cursor"), cursor);
    data.insert(QStringLiteral("detected_entries"), detected);
    data.insert(QStringLiteral("would_add"), wouldAdd);
    data.insert(QStringLiteral("duplicates"), duplicates);
    data.insert(QStringLiteral("duplicates_in_file"), duplicates);
    data.insert(QStringLiteral("duplicates_in_playlist"), 0);
    data.insert(QStringLiteral("unmatched"), unmatchedCount);
    data.insert(QStringLiteral("entries"), entries);
    data.insert(QStringLiteral("unmatched_entries"), unmatchedEntries);
    data.insert(QStringLiteral("suggested_name"), QStringLiteral("Road Trip"));
    data.insert(QStringLiteral("entries_truncated"), false);
    data.insert(QStringLiteral("warnings"), QVariantList{});
    return data;
}

} // namespace

class TestM59_1Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void libraryPreviewPagingAndCommit();
    void capabilityGateHidesActionAndShowsNotice();
    void stableErrorCopyUsesClientCode();
    void addonsEntryOpensYouTubeDialog();
};

void TestM59_1Ui::initTestCase()
{
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM59_1Ui::libraryPreviewPagingAndCommit()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    QTest::qWait(40);

    const QString capabilityReq = bridge.lastRequestIdFor(QStringLiteral("youtube.playlist.capability"));
    QVERIFY(!capabilityReq.isEmpty());
    bridge.reply(capabilityReq, QStringLiteral("youtube.playlist.capability"),
                 QVariantMap{{QStringLiteral("supported"), true}, {QStringLiteral("message"), QString()}});
    QTest::qWait(30);

    QQuickItem* openButton = findVisualByName(view, QStringLiteral("libraryYouTubeImportButton"));
    QVERIFY(openButton != nullptr);
    QVERIFY(openButton->isVisible());
    QVERIFY(QMetaObject::invokeMethod(openButton, "clicked"));
    QTest::qWait(30);

    QObject* dialog = view->findChild<QObject*>(QStringLiteral("playlistImportDialog"));
    QVERIFY(dialog != nullptr);
    QVERIFY(dialog->property("visible").toBool());
    QCOMPARE(dialog->property("sourceMode").toString(), QStringLiteral("youtube"));

    QQuickItem* sourceField = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportYouTubeSourceField"));
    QVERIFY(sourceField != nullptr);
    QVERIFY(sourceField->isVisible());
    sourceField->setProperty("text", QStringLiteral("https://music.youtube.com/playlist?list=PLtest"));
    QTest::qWait(20);

    QQuickItem* previewButton = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportYouTubePreviewButton"));
    QVERIFY(previewButton != nullptr);
    QVERIFY(previewButton->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(previewButton, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* previewCall = lastCall(bridge, QStringLiteral("youtube.playlist.resolve"));
    QVERIFY(previewCall != nullptr);
    QCOMPARE(previewCall->params.value(QStringLiteral("playlist_id")).toString(),
             QStringLiteral("https://music.youtube.com/playlist?list=PLtest"));
    QVERIFY(previewCall->params.value(QStringLiteral("cursor")).toString().isEmpty());
    QCOMPARE(previewCall->params.value(QStringLiteral("limit")).toInt(), 50);

    bridge.reply(previewCall->requestId, QStringLiteral("youtube.playlist.resolve"),
                 previewData(QStringLiteral("1"), QStringLiteral("2"), 2, 1, 1, 0, 4));
    QTest::qWait(30);

    QQuickItem* summary = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportSummaryLabel"));
    QVERIFY(summary != nullptr);
    const QString previewText = summary->property("text").toString();
    QVERIFY2(previewText.contains(QStringLiteral("page 1")), qPrintable(previewText));
    QVERIFY2(previewText.contains(QStringLiteral("1 new")), qPrintable(previewText));
    QVERIFY2(previewText.contains(QStringLiteral("1 duplicate")), qPrintable(previewText));

    QQuickItem* pageLabel = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportYouTubePageLabel"));
    QVERIFY(pageLabel != nullptr);
    QVERIFY2(pageLabel->property("text").toString().contains(QStringLiteral("Page 1")),
             qPrintable(pageLabel->property("text").toString()));
    QVERIFY2(pageLabel->property("text").toString().contains(QStringLiteral("4 in playlist")),
             qPrintable(pageLabel->property("text").toString()));

    QQuickItem* nextButton = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportYouTubeNextButton"));
    QVERIFY(nextButton != nullptr);
    QVERIFY(nextButton->isVisible());
    QVERIFY(QMetaObject::invokeMethod(nextButton, "clicked"));
    QTest::qWait(20);

    const auto& calls = bridge.calls();
    int resolveCount = 0;
    const StubCoreBridge::Call* secondPreview = nullptr;
    for (int i = calls.size() - 1; i >= 0; --i) {
        if (calls.at(i).method != QStringLiteral("youtube.playlist.resolve")) continue;
        ++resolveCount;
        if (secondPreview == nullptr) secondPreview = &calls.at(i);
    }
    QVERIFY(secondPreview != nullptr);
    QCOMPARE(resolveCount, 2);
    QCOMPARE(secondPreview->params.value(QStringLiteral("cursor")).toString(), QStringLiteral("2"));

    bridge.reply(secondPreview->requestId, QStringLiteral("youtube.playlist.resolve"),
                 previewData(QStringLiteral("2"), QString(), 2, 1, 0, 1, 4));
    QTest::qWait(30);
    QVERIFY2(pageLabel->property("text").toString().contains(QStringLiteral("Page 2")),
             qPrintable(pageLabel->property("text").toString()));
    QVERIFY2(summary->property("text").toString().contains(QStringLiteral("1 unmatched")),
             qPrintable(summary->property("text").toString()));

    QQuickItem* nameField = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportNameField"));
    QVERIFY(nameField != nullptr);
    QCOMPARE(nameField->property("text").toString(), QStringLiteral("Road Trip"));

    QQuickItem* commitButton = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportCommitButton"));
    QVERIFY(commitButton != nullptr);
    QVERIFY(commitButton->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(commitButton, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* commitCall = lastCall(bridge, QStringLiteral("youtube.playlist.import"));
    QVERIFY(commitCall != nullptr);
    QCOMPARE(commitCall->params.value(QStringLiteral("playlist_id")).toString(), QStringLiteral("PLtest"));
    QCOMPARE(commitCall->params.value(QStringLiteral("name")).toString(), QStringLiteral("Road Trip"));
    QCOMPARE(commitCall->params.value(QStringLiteral("dry_run")).toBool(), false);

    bridge.reply(commitCall->requestId, QStringLiteral("youtube.playlist.import"), QVariantMap{
        {QStringLiteral("playlist_id"), QStringLiteral("pl-new")},
        {QStringLiteral("source_playlist_id"), QStringLiteral("PLtest")},
        {QStringLiteral("title"), QStringLiteral("Road Trip")},
        {QStringLiteral("channel"), QStringLiteral("Test Channel")},
        {QStringLiteral("detected_entries"), 4},
        {QStringLiteral("added"), 2},
        {QStringLiteral("duplicates"), 1},
        {QStringLiteral("unmatched"), 1},
        {QStringLiteral("playlist_created"), true},
        {QStringLiteral("entries"), QVariantList{}},
        {QStringLiteral("unmatched_entries"), QVariantList{}},
    });
    QTest::qWait(30);

    const QString doneText = summary->property("text").toString();
    QVERIFY2(doneText.contains(QStringLiteral("Imported 2 of 4")), qPrintable(doneText));
    QCOMPARE(view->property("selectedPlaylistId").toString(), QStringLiteral("pl-new"));
    QVERIFY2(harness.warnings.isEmpty(), qPrintable(harness.warnings.isEmpty()
        ? QString() : harness.warnings.first().toString()));
}

void TestM59_1Ui::capabilityGateHidesActionAndShowsNotice()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    QTest::qWait(40);

    const QString capabilityReq = bridge.lastRequestIdFor(QStringLiteral("youtube.playlist.capability"));
    QVERIFY(!capabilityReq.isEmpty());
    const QString copy = QStringLiteral("Update PeerPolis Core to import YouTube Music playlists.");
    bridge.reply(capabilityReq, QStringLiteral("youtube.playlist.capability"),
                 QVariantMap{{QStringLiteral("supported"), false}, {QStringLiteral("message"), copy}});
    QTest::qWait(30);

    QQuickItem* button = findVisualByName(view, QStringLiteral("libraryYouTubeImportButton"));
    QVERIFY(button != nullptr);
    QVERIFY(!button->isVisible());

    QQuickItem* notice = findVisualByName(view, QStringLiteral("libraryYouTubeImportNotice"));
    QVERIFY(notice != nullptr);
    QVERIFY(notice->isVisible());
    QCOMPARE(notice->property("text").toString(), copy);
    QCOMPARE(bridge.requestCount(QStringLiteral("youtube.playlist.resolve")), 0);
}

void TestM59_1Ui::stableErrorCopyUsesClientCode()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    QTest::qWait(40);
    const QString capabilityReq = bridge.lastRequestIdFor(QStringLiteral("youtube.playlist.capability"));
    QVERIFY(!capabilityReq.isEmpty());
    bridge.reply(capabilityReq, QStringLiteral("youtube.playlist.capability"),
                 QVariantMap{{QStringLiteral("supported"), true}, {QStringLiteral("message"), QString()}});
    QTest::qWait(30);

    QQuickItem* openButton = findVisualByName(view, QStringLiteral("libraryYouTubeImportButton"));
    QVERIFY(openButton != nullptr);
    QVERIFY(QMetaObject::invokeMethod(openButton, "clicked"));
    QTest::qWait(20);

    QObject* dialog = view->findChild<QObject*>(QStringLiteral("playlistImportDialog"));
    QVERIFY(dialog != nullptr);
    QQuickItem* sourceField = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportYouTubeSourceField"));
    QVERIFY(sourceField != nullptr);
    sourceField->setProperty("text", QStringLiteral("PLprivate"));
    QTest::qWait(10);
    QQuickItem* previewButton = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportYouTubePreviewButton"));
    QVERIFY(previewButton != nullptr);
    QVERIFY(QMetaObject::invokeMethod(previewButton, "clicked"));
    QTest::qWait(10);

    const StubCoreBridge::Call* call = lastCall(bridge, QStringLiteral("youtube.playlist.resolve"));
    QVERIFY(call != nullptr);
    const QString copy = QStringLiteral("That playlist is private or no longer exists.");
    bridge.failWithCode(call->requestId, QStringLiteral("youtube.playlist.resolve"), copy,
                        QStringLiteral("playlist_unavailable"));
    QTest::qWait(30);

    QQuickItem* summary = dialog->findChild<QQuickItem*>(QStringLiteral("playlistImportSummaryLabel"));
    QVERIFY(summary != nullptr);
    QCOMPARE(summary->property("text").toString(), copy);
    QCOMPARE(view->property("statusMessage").toString(), copy);
    QVERIFY(view->property("statusIsError").toBool());
}

void TestM59_1Ui::addonsEntryOpensYouTubeDialog()
{
    StubCoreBridge bridge;
    bridge.setCapabilities(true, QVariantMap{{QStringLiteral("youtube"), true}}, QVariantMap{});
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("AddonsView"));
    QVERIFY(view != nullptr);
    QTest::qWait(50);

    const QString capabilityReq = bridge.lastRequestIdFor(QStringLiteral("youtube.playlist.capability"));
    QVERIFY(!capabilityReq.isEmpty());
    bridge.reply(capabilityReq, QStringLiteral("youtube.playlist.capability"),
                 QVariantMap{{QStringLiteral("supported"), true}, {QStringLiteral("message"), QString()}});
    QTest::qWait(30);

    QQuickItem* button = findVisualByName(view, QStringLiteral("addonsYouTubePlaylistImportButton"));
    QVERIFY(button != nullptr);
    QVERIFY(button->isVisible());
    QVERIFY(QMetaObject::invokeMethod(button, "clicked"));
    QTest::qWait(30);

    QObject* dialog = view->findChild<QObject*>(QStringLiteral("addonsPlaylistImportDialog"));
    QVERIFY(dialog != nullptr);
    QVERIFY(dialog->property("visible").toBool());
    QCOMPARE(dialog->property("sourceMode").toString(), QStringLiteral("youtube"));
    QVERIFY(bridge.requestCount(QStringLiteral("library.playlists.list")) > 0);
}

QTEST_MAIN(TestM59_1Ui)
#include "test_m59_1_ui.moc"
