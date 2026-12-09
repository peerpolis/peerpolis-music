// UI Milestone 57 offscreen tests: playlist import in LibraryView.
//
// Hermetic: a deterministic stub bridge records every command and emits the
// replies; no core, no daemon, no network, no file is read by the UI.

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

QQuickItem* dialogContent(QObject* dialog)
{
    if (dialog == nullptr) return nullptr;
    return qvariant_cast<QQuickItem*>(dialog->property("contentItem"));
}

const StubCoreBridge::Call* lastImportCall(const StubCoreBridge& bridge, bool dryRun)
{
    const auto& calls = bridge.calls();
    for (int i = calls.size() - 1; i >= 0; --i) {
        if (calls.at(i).method != QStringLiteral("library.playlists.import")) continue;
        if (calls.at(i).params.value(QStringLiteral("dry_run")).toBool() == dryRun) return &calls.at(i);
    }
    return nullptr;
}

} // namespace

class TestM57Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void headerImportPreviewsAndCommits();
    void sectionImportCreatesNewPlaylist();
    void importErrorShowsGoCopy();
};

void TestM57Ui::initTestCase()
{
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM57Ui::headerImportPreviewsAndCommits()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    QTest::qWait(30);

    bridge.setCoreConnected(true);
    QTest::qWait(30);

    const QString listReq = bridge.lastRequestIdFor(QStringLiteral("library.playlists.list"));
    QVERIFY(!listReq.isEmpty());
    QVariantMap playlist;
    playlist.insert(QStringLiteral("id"), QStringLiteral("pl-1"));
    playlist.insert(QStringLiteral("name"), QStringLiteral("Road Trip"));
    playlist.insert(QStringLiteral("track_count"), 2);
    playlist.insert(QStringLiteral("total_duration_ms"), 240000);
    bridge.reply(listReq, QStringLiteral("library.playlists.list"),
                 QVariantMap{{QStringLiteral("playlists"), QVariantList{playlist}}});
    QTest::qWait(30);

    const QString tracksReq = bridge.lastRequestIdFor(QStringLiteral("library.playlists.tracks"));
    QVERIFY(!tracksReq.isEmpty());
    bridge.reply(tracksReq, QStringLiteral("library.playlists.tracks"),
                 QVariantMap{{QStringLiteral("playlist"), playlist}, {QStringLiteral("tracks"), QVariantList{}}});
    QTest::qWait(30);

    QQuickItem* headerBtn = findVisualByName(view, QStringLiteral("libraryPlaylistImportButton"));
    QVERIFY(headerBtn != nullptr);
    QVERIFY(headerBtn->isVisible());
    QVERIFY(headerBtn->property("enabled").toBool());

    QVERIFY(QMetaObject::invokeMethod(headerBtn, "clicked"));
    QTest::qWait(30);

    QObject* dialog = view->findChild<QObject*>(QStringLiteral("playlistImportDialog"));
    QVERIFY(dialog != nullptr);
    QVERIFY(dialog->property("visible").toBool());
    QQuickItem* content = dialogContent(dialog);
    QVERIFY(content != nullptr);

    QVERIFY(QMetaObject::invokeMethod(dialog, "onFileChosen",
                                      Q_ARG(QVariant, QStringLiteral("/tmp/road-trip.m3u8"))));
    QTest::qWait(20);

    const StubCoreBridge::Call* previewCall = lastImportCall(bridge, true);
    QVERIFY(previewCall != nullptr);
    QCOMPARE(previewCall->params.value(QStringLiteral("playlist_id")).toString(), QStringLiteral("pl-1"));
    QVERIFY(previewCall->params.value(QStringLiteral("name")).toString().isEmpty());
    QCOMPARE(previewCall->params.value(QStringLiteral("local_path")).toString(), QStringLiteral("/tmp/road-trip.m3u8"));

    QVariantList previewEntries;
    previewEntries.append(QVariantMap{{QStringLiteral("index"), 0}, {QStringLiteral("display"), QStringLiteral("Artist - Song")},
                                      {QStringLiteral("artist"), QStringLiteral("Artist")}, {QStringLiteral("title"), QStringLiteral("Song")},
                                      {QStringLiteral("action"), QStringLiteral("add")}, {QStringLiteral("match_tier"), QStringLiteral("library_metadata")}});
    previewEntries.append(QVariantMap{{QStringLiteral("index"), 1}, {QStringLiteral("display"), QStringLiteral("Artist - Song")},
                                      {QStringLiteral("action"), QStringLiteral("duplicate_in_file")}});
    QVariantList unmatchedEntries;
    unmatchedEntries.append(QVariantMap{{QStringLiteral("index"), 3}, {QStringLiteral("display"), QStringLiteral("Unknown - Nothing")},
                                        {QStringLiteral("reason"), QStringLiteral("no_local_match")}});
    bridge.reply(previewCall->requestId, QStringLiteral("library.playlists.import"), QVariantMap{
        {QStringLiteral("dry_run"), true},
        {QStringLiteral("format"), QStringLiteral("m3u")},
        {QStringLiteral("detected_entries"), 6},
        {QStringLiteral("would_add"), 2},
        {QStringLiteral("added"), 0},
        {QStringLiteral("duplicates"), 1},
        {QStringLiteral("unmatched"), 3},
        {QStringLiteral("entries"), previewEntries},
        {QStringLiteral("unmatched_entries"), unmatchedEntries},
        {QStringLiteral("suggested_name"), QStringLiteral("Road Trip")},
    });
    QTest::qWait(30);

    QQuickItem* summary = findVisualByName(content, QStringLiteral("playlistImportSummaryLabel"));
    QVERIFY(summary != nullptr);
    const QString previewText = summary->property("text").toString();
    QVERIFY2(previewText.contains(QStringLiteral("2 new")), qPrintable(previewText));
    QVERIFY2(previewText.contains(QStringLiteral("1 duplicate")), qPrintable(previewText));
    QVERIFY2(previewText.contains(QStringLiteral("3 unmatched")), qPrintable(previewText));

    QQuickItem* previewArea = findVisualByName(content, QStringLiteral("playlistImportPreviewArea"));
    QVERIFY(previewArea != nullptr);
    QVERIFY(previewArea->property("text").toString().contains(QStringLiteral("Artist - Song")));

    QQuickItem* commitBtn = findVisualByName(content, QStringLiteral("playlistImportCommitButton"));
    QVERIFY(commitBtn != nullptr);
    QVERIFY(commitBtn->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(commitBtn, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* commitCall = lastImportCall(bridge, false);
    QVERIFY(commitCall != nullptr);
    QCOMPARE(commitCall->params.value(QStringLiteral("playlist_id")).toString(), QStringLiteral("pl-1"));

    bridge.reply(commitCall->requestId, QStringLiteral("library.playlists.import"), QVariantMap{
        {QStringLiteral("dry_run"), false},
        {QStringLiteral("detected_entries"), 6},
        {QStringLiteral("added"), 2},
        {QStringLiteral("duplicates"), 1},
        {QStringLiteral("unmatched"), 3},
        {QStringLiteral("playlist_id"), QStringLiteral("pl-1")},
        {QStringLiteral("playlist_created"), false},
        {QStringLiteral("entries"), previewEntries},
        {QStringLiteral("unmatched_entries"), unmatchedEntries},
    });
    QTest::qWait(30);

    const QString doneText = summary->property("text").toString();
    QVERIFY2(doneText.contains(QStringLiteral("Imported 2 of 6")), qPrintable(doneText));

    QQuickItem* copyBtn = findVisualByName(content, QStringLiteral("playlistImportCopyUnmatchedButton"));
    QVERIFY(copyBtn != nullptr);
    QVERIFY(copyBtn->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(copyBtn, "clicked"));
    QTest::qWait(10);
    QVERIFY(!bridge.clipboardWrites.isEmpty());
    QVERIFY2(bridge.clipboardWrites.last().contains(QStringLiteral("Unknown - Nothing")),
             qPrintable(bridge.clipboardWrites.last()));

    QVERIFY2(harness.warnings.isEmpty(), qPrintable(harness.warnings.isEmpty()
        ? QString() : harness.warnings.first().toString()));
}

void TestM57Ui::sectionImportCreatesNewPlaylist()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    QTest::qWait(30);
    bridge.setCoreConnected(true);
    QTest::qWait(30);

    QQuickItem* sectionBtn = findVisualByName(view, QStringLiteral("libraryPlaylistsImportButton"));
    QVERIFY(sectionBtn != nullptr);
    QVERIFY(sectionBtn->isVisible());
    QVERIFY(sectionBtn->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(sectionBtn, "clicked"));
    QTest::qWait(20);

    QObject* dialog = view->findChild<QObject*>(QStringLiteral("playlistImportDialog"));
    QVERIFY(dialog != nullptr);
    QQuickItem* content = dialogContent(dialog);
    QVERIFY(content != nullptr);

    QVERIFY(QMetaObject::invokeMethod(dialog, "onFileChosen",
                                      Q_ARG(QVariant, QStringLiteral("/tmp/new-set.m3u8"))));
    QTest::qWait(20);
    const StubCoreBridge::Call* previewCall = lastImportCall(bridge, true);
    QVERIFY(previewCall != nullptr);
    QVERIFY(previewCall->params.value(QStringLiteral("playlist_id")).toString().isEmpty());

    bridge.reply(previewCall->requestId, QStringLiteral("library.playlists.import"), QVariantMap{
        {QStringLiteral("dry_run"), true},
        {QStringLiteral("format"), QStringLiteral("json")},
        {QStringLiteral("detected_entries"), 3},
        {QStringLiteral("would_add"), 3},
        {QStringLiteral("duplicates"), 0},
        {QStringLiteral("unmatched"), 0},
        {QStringLiteral("suggested_name"), QStringLiteral("New Set")},
        {QStringLiteral("entries"), QVariantList{}},
        {QStringLiteral("unmatched_entries"), QVariantList{}},
    });
    QTest::qWait(30);

    QQuickItem* nameField = findVisualByName(content, QStringLiteral("playlistImportNameField"));
    QVERIFY(nameField != nullptr);
    QVERIFY(nameField->isVisible());
    QCOMPARE(nameField->property("text").toString(), QStringLiteral("New Set"));

    QQuickItem* commitBtn = findVisualByName(content, QStringLiteral("playlistImportCommitButton"));
    QVERIFY(commitBtn != nullptr);
    QVERIFY(commitBtn->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(commitBtn, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* commitCall = lastImportCall(bridge, false);
    QVERIFY(commitCall != nullptr);
    QCOMPARE(commitCall->params.value(QStringLiteral("name")).toString(), QStringLiteral("New Set"));
    QVERIFY(commitCall->params.value(QStringLiteral("playlist_id")).toString().isEmpty());

    bridge.reply(commitCall->requestId, QStringLiteral("library.playlists.import"), QVariantMap{
        {QStringLiteral("dry_run"), false},
        {QStringLiteral("detected_entries"), 3},
        {QStringLiteral("added"), 3},
        {QStringLiteral("duplicates"), 0},
        {QStringLiteral("unmatched"), 0},
        {QStringLiteral("playlist_id"), QStringLiteral("pl-new")},
        {QStringLiteral("playlist_created"), true},
        {QStringLiteral("entries"), QVariantList{}},
        {QStringLiteral("unmatched_entries"), QVariantList{}},
    });
    QTest::qWait(30);

    QCOMPARE(view->property("selectedPlaylistId").toString(), QStringLiteral("pl-new"));
    QQuickItem* summary = findVisualByName(content, QStringLiteral("playlistImportSummaryLabel"));
    QVERIFY(summary != nullptr);
    QVERIFY2(summary->property("text").toString().contains(QStringLiteral("Imported 3 of 3")),
             qPrintable(summary->property("text").toString()));
}

void TestM57Ui::importErrorShowsGoCopy()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    QTest::qWait(30);
    bridge.setCoreConnected(true);
    QTest::qWait(30);

    QQuickItem* sectionBtn = findVisualByName(view, QStringLiteral("libraryPlaylistsImportButton"));
    QVERIFY(sectionBtn != nullptr);
    QVERIFY(QMetaObject::invokeMethod(sectionBtn, "clicked"));
    QTest::qWait(20);

    QObject* dialog = view->findChild<QObject*>(QStringLiteral("playlistImportDialog"));
    QVERIFY(dialog != nullptr);
    QQuickItem* content = dialogContent(dialog);
    QVERIFY(content != nullptr);

    QVERIFY(QMetaObject::invokeMethod(dialog, "onFileChosen",
                                      Q_ARG(QVariant, QStringLiteral("/tmp/missing.m3u8"))));
    QTest::qWait(20);
    const StubCoreBridge::Call* previewCall = lastImportCall(bridge, true);
    QVERIFY(previewCall != nullptr);

    const QString copy = QStringLiteral("We couldn't find that file. It may have been moved or deleted.");
    bridge.fail(previewCall->requestId, QStringLiteral("library.playlists.import"), copy);
    QTest::qWait(30);

    QQuickItem* summary = findVisualByName(content, QStringLiteral("playlistImportSummaryLabel"));
    QVERIFY(summary != nullptr);
    QCOMPARE(summary->property("text").toString(), copy);
    QVERIFY(view->property("statusIsError").toBool());
    QCOMPARE(view->property("statusMessage").toString(), copy);
}

QTEST_MAIN(TestM57Ui)
#include "test_m57_ui.moc"
