// UI Milestone 67 offscreen tests: library curation (tag preview/commit, duplicate
// review/merge, capability gate).
//
// Hermetic: a deterministic stub bridge records every command and emits the replies;
// no core, no daemon, no network and no file is read by the UI.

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
    const auto& calls = bridge.calls();
    for (int i = calls.size() - 1; i >= 0; --i) {
        if (calls.at(i).method == method) return &calls.at(i);
    }
    return nullptr;
}

bool replyStatus(StubCoreBridge& bridge, bool supported, const QString& message = QString())
{
    const QString requestId = bridge.lastRequestIdFor(QStringLiteral("library.curation.status"));
    if (requestId.isEmpty()) return false;
    QVariantMap data;
    data.insert(QStringLiteral("supported"), supported);
    data.insert(QStringLiteral("daemon_version"), QStringLiteral("0.56.0"));
    if (!message.isEmpty()) data.insert(QStringLiteral("message"), message);
    bridge.reply(requestId, QStringLiteral("library.curation.status"), data);
    return true;
}

} // namespace

class TestM67Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void tagEditPreviewsThenCommits();
    void capabilityGateDisablesCuration();
    void duplicateReviewRequiresConfirmation();
};

void TestM67Ui::initTestCase()
{
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM67Ui::tagEditPreviewsThenCommits()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    bridge.setCoreConnected(true);
    bridge.setDaemonConnected(true);
    QTest::qWait(50);

    QObject* dialog = view->findChild<QObject*>(QStringLiteral("tagEditDialog"));
    QVERIFY(dialog != nullptr);
    QVERIFY(QMetaObject::invokeMethod(dialog, "openFor", Q_ARG(QVariant, QVariant())));
    QTest::qWait(30);
    QVERIFY(replyStatus(bridge, true));
    QTest::qWait(30);

    const QString itemsReq = bridge.lastRequestIdFor(QStringLiteral("library.curation.items"));
    QVERIFY(!itemsReq.isEmpty());
    QVariantMap item;
    item.insert(QStringLiteral("content_id"),
                QStringLiteral("sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"));
    item.insert(QStringLiteral("title"), QStringLiteral("Old Title"));
    item.insert(QStringLiteral("artist"), QStringLiteral("Old Artist"));
    item.insert(QStringLiteral("album"), QStringLiteral("Old Album"));
    item.insert(QStringLiteral("rel_path"), QStringLiteral("Artist/Album/01 - Old Title.flac"));
    bridge.reply(itemsReq, QStringLiteral("library.curation.items"),
                 QVariantMap{{QStringLiteral("items"), QVariantList{item}},
                             {QStringLiteral("scanned"), 1},
                             {QStringLiteral("total"), 1}});
    QTest::qWait(30);

    QCOMPARE(dialog->property("items").toList().size(), 1);
    // Delegates are virtualized offscreen; drive the selection function directly.
    QVERIFY(QMetaObject::invokeMethod(dialog, "selectItem", Q_ARG(QVariant, item)));
    QTest::qWait(20);
    QCOMPARE(dialog->property("contentId").toString(), item.value(QStringLiteral("content_id")).toString());

    QQuickItem* titleField = dialog->findChild<QQuickItem*>(QStringLiteral("m67TitleField"));
    QVERIFY(titleField != nullptr);
    titleField->setProperty("text", QStringLiteral("New Title"));
    QTest::qWait(20);

    QQuickItem* previewButton = dialog->findChild<QQuickItem*>(QStringLiteral("m67PreviewButton"));
    QVERIFY(previewButton != nullptr);
    QVERIFY(previewButton->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(previewButton, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* previewCall = lastCall(bridge, QStringLiteral("library.curation.edit"));
    QVERIFY(previewCall != nullptr);
    QCOMPARE(previewCall->params.value(QStringLiteral("apply")).toBool(), false);
    const QVariantMap fields = previewCall->params.value(QStringLiteral("fields")).toMap();
    QCOMPARE(fields.value(QStringLiteral("title")).toString(), QStringLiteral("New Title"));

    bridge.reply(previewCall->requestId, QStringLiteral("library.curation.edit"), QVariantMap{
        {QStringLiteral("applied"), false},
        {QStringLiteral("changes"), QVariantList{QVariantMap{
             {QStringLiteral("field"), QStringLiteral("title")},
             {QStringLiteral("old_value"), QStringLiteral("Old Title")},
             {QStringLiteral("new_value"), QStringLiteral("New Title")}}}},
        {QStringLiteral("sidecar_status"), QStringLiteral("skipped")},
        {QStringLiteral("item"), item},
    });
    QTest::qWait(30);

    const QVariant changes = dialog->property("changes");
    QVERIFY(changes.toList().size() == 1);
    QQuickItem* saveButton = dialog->findChild<QQuickItem*>(QStringLiteral("m67SaveButton"));
    QVERIFY(saveButton != nullptr);
    QVERIFY(saveButton->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(saveButton, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* saveCall = lastCall(bridge, QStringLiteral("library.curation.edit"));
    QVERIFY(saveCall != nullptr);
    QCOMPARE(saveCall->params.value(QStringLiteral("apply")).toBool(), true);
    bridge.reply(saveCall->requestId, QStringLiteral("library.curation.edit"), QVariantMap{
        {QStringLiteral("applied"), true},
        {QStringLiteral("changes"), QVariantList{}},
        {QStringLiteral("sidecar_status"), QStringLiteral("written")},
        {QStringLiteral("item"), item},
    });
    QTest::qWait(30);
    QCOMPARE(dialog->property("phase").toString(), QStringLiteral("saved"));
}

void TestM67Ui::capabilityGateDisablesCuration()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    QTest::qWait(30);
    QObject* dialog = view->findChild<QObject*>(QStringLiteral("tagEditDialog"));
    QVERIFY(dialog != nullptr);
    QVERIFY(QMetaObject::invokeMethod(dialog, "openFor", Q_ARG(QVariant, QVariant())));
    QTest::qWait(20);
    QVERIFY(replyStatus(bridge, false, QStringLiteral("Library curation requires peerpolisd 0.56.0 or newer.")));
    QTest::qWait(20);

    QCOMPARE(dialog->property("supported").toBool(), false);
    QVERIFY(dialog->property("gateMessage").toString().contains(QStringLiteral("0.56.0")));
    QQuickItem* previewButton = dialog->findChild<QQuickItem*>(QStringLiteral("m67PreviewButton"));
    QVERIFY(previewButton != nullptr);
    QCOMPARE(previewButton->property("enabled").toBool(), false);
}

void TestM67Ui::duplicateReviewRequiresConfirmation()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* view = createView(harness, host, QStringLiteral("LibraryView"));
    QVERIFY(view != nullptr);
    QTest::qWait(30);

    QObject* dialog = view->findChild<QObject*>(QStringLiteral("duplicateReviewDialog"));
    QVERIFY(dialog != nullptr);
    QVERIFY(QMetaObject::invokeMethod(dialog, "openDialog"));
    QTest::qWait(30);
    QVERIFY(replyStatus(bridge, true));
    QTest::qWait(30);

    const QString scanRequest = bridge.lastRequestIdFor(QStringLiteral("library.curation.duplicates"));
    QVERIFY(!scanRequest.isEmpty());
    const StubCoreBridge::Call* scanCall = lastCall(bridge, QStringLiteral("library.curation.duplicates"));
    QVERIFY(scanCall != nullptr);
    QCOMPARE(scanCall->params.value(QStringLiteral("apply")).toBool(), false);

    QVariantMap canonical;
    canonical.insert(QStringLiteral("content_id"),
                     QStringLiteral("sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"));
    canonical.insert(QStringLiteral("rel_path"), QStringLiteral("Artist/Album/01 - Track.flac"));
    canonical.insert(QStringLiteral("canonical"), true);
    canonical.insert(QStringLiteral("indexed"), true);
    canonical.insert(QStringLiteral("quality"), QStringLiteral("FLAC 16bit 44100Hz"));
    QVariantMap duplicate;
    duplicate.insert(QStringLiteral("content_id"),
                     QStringLiteral("sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"));
    duplicate.insert(QStringLiteral("rel_path"), QStringLiteral("Other/Album/01 - Track.mp3"));
    duplicate.insert(QStringLiteral("canonical"), false);
    duplicate.insert(QStringLiteral("indexed"), true);
    duplicate.insert(QStringLiteral("quality"), QStringLiteral("MP3 320kbps"));
    bridge.reply(scanCall->requestId, QStringLiteral("library.curation.duplicates"), QVariantMap{
        {QStringLiteral("groups_found"), 1},
        {QStringLiteral("merged"), 0},
        {QStringLiteral("bytes_reclaimed"), 0},
        {QStringLiteral("groups"), QVariantList{QVariantMap{
             {QStringLiteral("group_id"), QStringLiteral("dup_1")},
             {QStringLiteral("kind"), QStringLiteral("encoding_duplicate")},
             {QStringLiteral("canonical_content_id"), canonical.value(QStringLiteral("content_id"))},
             {QStringLiteral("deletable"), true},
             {QStringLiteral("reclaimable_bytes"), 2048},
             {QStringLiteral("members"), QVariantList{canonical, duplicate}}}}},
    });
    QTest::qWait(30);

    QCOMPARE(dialog->property("groups").toList().size(), 1);
    QQuickItem* mergeButton = dialog->findChild<QQuickItem*>(QStringLiteral("m67MergeButton"));
    QVERIFY(mergeButton != nullptr);
    QVERIFY2(!mergeButton->property("enabled").toBool(), "merge must be disabled before a selection");

    QCOMPARE(dialog->property("groups").toList().size(), 1);
    // Delegates are virtualized offscreen; toggle the group directly.
    QVERIFY(QMetaObject::invokeMethod(dialog, "toggleGroup", Q_ARG(QVariant, QStringLiteral("dup_1"))));
    QTest::qWait(20);
    QCOMPARE(dialog->property("selectedCount").toInt(), 1);
    QVERIFY(mergeButton->property("enabled").toBool());

    const int callsBefore = bridge.calls().size();
    QVERIFY(QMetaObject::invokeMethod(mergeButton, "clicked"));
    QTest::qWait(20);
    // No mutation is sent before the confirmation.
    QCOMPARE(bridge.calls().size(), callsBefore);

    QQuickItem* confirmButton = dialog->findChild<QQuickItem*>(QStringLiteral("m67ConfirmMergeButton"));
    QVERIFY(confirmButton != nullptr);
    QVERIFY(QMetaObject::invokeMethod(confirmButton, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* mergeCall = lastCall(bridge, QStringLiteral("library.curation.duplicates"));
    QVERIFY(mergeCall != nullptr);
    QCOMPARE(mergeCall->params.value(QStringLiteral("apply")).toBool(), true);
    const QVariantList groupIds = mergeCall->params.value(QStringLiteral("group_ids")).toList();
    QCOMPARE(groupIds.size(), 1);
    QCOMPARE(groupIds.first().toString(), QStringLiteral("dup_1"));

    bridge.reply(mergeCall->requestId, QStringLiteral("library.curation.duplicates"), QVariantMap{
        {QStringLiteral("groups_found"), 1},
        {QStringLiteral("merged"), 1},
        {QStringLiteral("bytes_reclaimed"), 2048},
        {QStringLiteral("groups"), QVariantList{}},
    });
    QTest::qWait(30);
    QCOMPARE(dialog->property("phase").toString(), QStringLiteral("done"));
}

QTEST_MAIN(TestM67Ui)
#include "test_m67_ui.moc"
