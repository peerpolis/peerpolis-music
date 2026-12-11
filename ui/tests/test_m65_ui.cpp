// UI Milestone 65 offscreen tests: the smart-playlist dialog, the rating
// dialog, the queue save/drag path and the library folder tree exist, are
// wired to the bridge/controller and publish the expected calls.

#include "test_keyboard_harness.h"

#include <QQmlComponent>
#include <QQmlEngine>
#include <QQuickItem>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QtTest/QtTest>
#include <memory>

namespace {

QQuickItem* findByName(QObject* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    return root->findChild<QQuickItem*>(name);
}

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

void collectVisualByName(QQuickItem* root, const QString& name, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collectVisualByName(child, name, out);
}

QVariantMap queueTrack(const QString& key, const QString& title)
{
    QVariantMap track;
    track.insert(QStringLiteral("track_key"), key);
    track.insert(QStringLiteral("title"), title);
    track.insert(QStringLiteral("artist_name"), QStringLiteral("Artist"));
    return track;
}

class Host {
public:
    Host()
    {
        window.resize(1280, 760);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QObject* createSurface(m16::Harness& harness, Host& host, const QString& name)
{
    auto component = harness.comp(name);
    if (component->status() != QQmlComponent::Ready) {
        return nullptr;
    }
    QObject* object = component->create(harness.engine.rootContext());
    if (object != nullptr) {
        object->setProperty("parent", QVariant::fromValue(host.window.contentItem()));
    }
    return object;
}

} // namespace

class TestM65Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void smartPlaylistDialogPreviewsAndSaves();
    void ratingDialogReadsAndWritesStars();
    void queuePanelReordersAndSavesSnapshot();
    void libraryViewRendersFoldersAndSmartBadge();
};

void TestM65Ui::smartPlaylistDialogPreviewsAndSaves()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    std::unique_ptr<QObject> dialog(createSurface(harness, host, QStringLiteral("PlaylistDialog")));
    QVERIFY(dialog != nullptr);
    QVERIFY(findByName(dialog.get(), QStringLiteral("playlistDialogNameField")) != nullptr);
    QVERIFY(findByName(dialog.get(), QStringLiteral("playlistDialogSmartSwitch")) != nullptr);

    QVERIFY(QMetaObject::invokeMethod(dialog.get(), "openCreate", Q_ARG(QVariant, QVariant(true))));
    QTest::qWait(380);

    const QString previewId = bridge.lastRequestIdFor(QStringLiteral("library.playlists.smart.preview"));
    QVERIFY(!previewId.isEmpty());

    QVariantMap preview;
    preview.insert(QStringLiteral("total"), 10);
    preview.insert(QStringLiteral("matched"), 3);
    preview.insert(QStringLiteral("limit"), 50);
    preview.insert(QStringLiteral("truncated"), false);
    preview.insert(QStringLiteral("missing_offline"), 0);
    QVariantList explanations;
    QVariantMap rule;
    rule.insert(QStringLiteral("index"), 0);
    rule.insert(QStringLiteral("field"), QStringLiteral("genre"));
    rule.insert(QStringLiteral("op"), QStringLiteral("eq"));
    rule.insert(QStringLiteral("label"), QStringLiteral("Genre is \"jazz\""));
    rule.insert(QStringLiteral("matched"), 4);
    rule.insert(QStringLiteral("unknown"), 1);
    rule.insert(QStringLiteral("unknown_label"), QStringLiteral("without genre data"));
    explanations.append(rule);
    preview.insert(QStringLiteral("rules"), explanations);
    bridge.reply(previewId, QStringLiteral("library.playlists.smart.preview"), preview);
    QTest::qWait(30);

    QQuickItem* previewLabel = findByName(dialog.get(), QStringLiteral("playlistDialogPreview"));
    QVERIFY(previewLabel != nullptr);
    QVERIFY2(previewLabel->property("text").toString().contains(QStringLiteral("3")),
             qPrintable(previewLabel->property("text").toString()));

    QQuickItem* nameField = findByName(dialog.get(), QStringLiteral("playlistDialogNameField"));
    nameField->setProperty("text", QStringLiteral("Late-night jazz"));
    QVERIFY(QMetaObject::invokeMethod(dialog.get(), "save"));

    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("library.playlists.smart.create"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("name")).toString(), QStringLiteral("Late-night jazz"));
    const QVariantMap rules = call->params.value(QStringLiteral("rules")).toMap();
    QCOMPARE(rules.value(QStringLiteral("match")).toString(), QStringLiteral("all"));
    QCOMPARE(rules.value(QStringLiteral("rules")).toList().size(), 1);
}

void TestM65Ui::ratingDialogReadsAndWritesStars()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    std::unique_ptr<QObject> dialog(createSurface(harness, host, QStringLiteral("RatingDialog")));
    QVERIFY(dialog != nullptr);

    QVariantMap track = queueTrack(QStringLiteral("k1"), QStringLiteral("Blue in Green"));
    QVERIFY(QMetaObject::invokeMethod(dialog.get(), "openFor", Q_ARG(QVariant, QVariant(track))));
    QTest::qWait(20);

    const QString getCall = bridge.lastRequestIdFor(QStringLiteral("library.ratings.get"));
    QVERIFY(!getCall.isEmpty());
    QVariantMap ratingData;
    ratingData.insert(QStringLiteral("track_key"), QStringLiteral("k1"));
    ratingData.insert(QStringLiteral("rating"), 3);
    bridge.reply(getCall, QStringLiteral("library.ratings.get"), ratingData);
    QTest::qWait(20);

    QCOMPARE(dialog->property("selectedRating").toInt(), 3);
    QQuickItem* content = dialog->property("contentItem").value<QQuickItem*>();
    QVERIFY(content != nullptr);
    QVERIFY(findVisualByName(content, QStringLiteral("trackRatingStar_4")) != nullptr);
    QVERIFY(findByName(content, QStringLiteral("trackRatingClearButton")) != nullptr);

    dialog->setProperty("selectedRating", 5);
    QVERIFY(QMetaObject::invokeMethod(dialog.get(), "save"));
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("library.ratings.set"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("track_key")).toString(), QStringLiteral("k1"));
    QCOMPARE(call->params.value(QStringLiteral("rating")).toInt(), 5);
}

void TestM65Ui::queuePanelReordersAndSavesSnapshot()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    std::unique_ptr<QObject> panel(createSurface(harness, host, QStringLiteral("QueuePanel")));
    QVERIFY(panel != nullptr);

    ctrl.setManualQueue(QVariantList{queueTrack(QStringLiteral("t1"), QStringLiteral("One")),
                                     queueTrack(QStringLiteral("t2"), QStringLiteral("Two"))});
    QTest::qWait(20);
    QCOMPARE(ctrl.manualQueueCount(), 2);

    QVERIFY(QMetaObject::invokeMethod(panel.get(), "reorderManualQueue", Q_ARG(QVariant, 0), Q_ARG(QVariant, 1)));
    QCOMPARE(ctrl.manualQueueModel()->property("count").toInt(), 2);
    StubTrackListModel* model = qobject_cast<StubTrackListModel*>(ctrl.manualQueueModel());
    QVERIFY(model != nullptr);
    QCOMPARE(model->get(0).value(QStringLiteral("track_key")).toString(), QStringLiteral("t2"));

    QVERIFY(QMetaObject::invokeMethod(panel.get(), "openSaveQueueDialog"));
    const QString foldersCall = bridge.lastRequestIdFor(QStringLiteral("library.folders.list"));
    QVERIFY(!foldersCall.isEmpty());
    QVariantMap foldersData;
    foldersData.insert(QStringLiteral("folders"), QVariantList{
        QVariantMap{{QStringLiteral("id"), QStringLiteral("f1")}, {QStringLiteral("name"), QStringLiteral("Late night")}}
    });
    bridge.reply(foldersCall, QStringLiteral("library.folders.list"), foldersData);
    QTest::qWait(20);

    QQuickItem* nameField = findByName(panel.get(), QStringLiteral("queueSaveDialogNameField"));
    QVERIFY(nameField != nullptr);
    panel->setProperty("saveName", QStringLiteral("Saved queue"));
    QVERIFY(QMetaObject::invokeMethod(panel.get(), "confirmSaveQueue"));

    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("playback.queue.saveAsPlaylist"));
    QVERIFY(call != nullptr);
    QCOMPARE(call->params.value(QStringLiteral("name")).toString(), QStringLiteral("Saved queue"));
    const QVariantList tracks = call->params.value(QStringLiteral("tracks")).toList();
    QCOMPARE(tracks.size(), 2);
    QCOMPARE(tracks.at(0).toMap().value(QStringLiteral("track_key")).toString(), QStringLiteral("t2"));
}

void TestM65Ui::libraryViewRendersFoldersAndSmartBadge()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    std::unique_ptr<QObject> view(createSurface(harness, host, QStringLiteral("LibraryView")));
    QVERIFY(view != nullptr);
    QTest::qWait(30);

    const QString playlistsCall = bridge.lastRequestIdFor(QStringLiteral("library.playlists.list"));
    const QString foldersCall = bridge.lastRequestIdFor(QStringLiteral("library.folders.list"));
    QVERIFY(!playlistsCall.isEmpty());
    QVERIFY(!foldersCall.isEmpty());

    bridge.reply(foldersCall, QStringLiteral("library.folders.list"), QVariantMap{
        {QStringLiteral("folders"), QVariantList{
            QVariantMap{{QStringLiteral("id"), QStringLiteral("f1")}, {QStringLiteral("name"), QStringLiteral("Late night")},
                        {QStringLiteral("parent_id"), QString()}, {QStringLiteral("position"), 0}}
        }}
    });
    bridge.reply(playlistsCall, QStringLiteral("library.playlists.list"), QVariantMap{
        {QStringLiteral("playlists"), QVariantList{
            QVariantMap{{QStringLiteral("id"), QStringLiteral("p1")}, {QStringLiteral("name"), QStringLiteral("Late-night jazz")},
                        {QStringLiteral("kind"), QStringLiteral("smart")}, {QStringLiteral("folder_id"), QStringLiteral("f1")}},
            QVariantMap{{QStringLiteral("id"), QStringLiteral("p2")}, {QStringLiteral("name"), QStringLiteral("Chill mix")},
                        {QStringLiteral("kind"), QStringLiteral("static")}, {QStringLiteral("track_count"), 8}}
        }}
    });
    QTest::qWait(40);

    QCOMPARE(view->property("folderRows").toList().size(), 2);
    const QVariantList rows = view->property("folderRows").toList();
    QCOMPARE(rows.at(0).toMap().value(QStringLiteral("kind")).toString(), QStringLiteral("folder"));
    QCOMPARE(rows.at(0).toMap().value(QStringLiteral("id")).toString(), QStringLiteral("f1"));
    QVERIFY(findByName(view.get(), QStringLiteral("libraryNewFolderButton")) != nullptr);
    QVERIFY(findByName(view.get(), QStringLiteral("libraryNewSmartPlaylistButton")) != nullptr);

    QVERIFY(QMetaObject::invokeMethod(view.get(), "toggleFolder", Q_ARG(QVariant, QStringLiteral("f1"))));
    QTest::qWait(200);
    const QVariantList expanded = view->property("folderRows").toList();
    QCOMPARE(expanded.size(), 3);
    QCOMPARE(expanded.at(1).toMap().value(QStringLiteral("kind")).toString(), QStringLiteral("playlist"));
    QCOMPARE(expanded.at(1).toMap().value(QStringLiteral("smart")).toBool(), true);
    QQuickItem* rootItem = qobject_cast<QQuickItem*>(view.get());
    QVERIFY(rootItem != nullptr);
    QVERIFY(findVisualByName(rootItem, QStringLiteral("libraryFolderRow_f1")) != nullptr);
    bool sawSmart = false;
    QList<QQuickItem*> pills;
    collectVisualByName(rootItem, QStringLiteral("libraryPlaylistPillButton"), pills);
    for (QQuickItem* pill : pills) {
        if (pill->property("text").toString().contains(QStringLiteral("Smart"))) sawSmart = true;
    }
    QVERIFY2(sawSmart, "smart playlist badge missing");
}

QTEST_MAIN(TestM65Ui)
#include "test_m65_ui.moc"
