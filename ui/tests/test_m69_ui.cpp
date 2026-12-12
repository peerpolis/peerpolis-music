// UI Milestone 69 offscreen tests: the six-step migration wizard.
//
// Hermetic: a deterministic stub bridge records every command and emits the
// replies. The UI never reads a fixture file and never contacts a network; the
// paths below only prove the wizard forwards them verbatim.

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
        window.resize(1100, 780);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QQuickItem* createHost(Harness& harness, Host& host)
{
    auto component = harness.comp(QStringLiteral("MigrationWizardHost"));
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(1100, 780));
    }
    return item;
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

QQuickItem* dialogContent(QObject* dialog)
{
    if (dialog == nullptr) return nullptr;
    return qvariant_cast<QQuickItem*>(dialog->property("contentItem"));
}

const StubCoreBridge::Call* lastCall(const StubCoreBridge& bridge, const QString& method)
{
    const auto& calls = bridge.calls();
    for (int i = calls.size() - 1; i >= 0; --i) {
        if (calls.at(i).method == method) return &calls.at(i);
    }
    return nullptr;
}

QVariantMap previewData(quint64 fingerprint)
{
    QVariantMap first;
    first.insert(QStringLiteral("index"), 0);
    first.insert(QStringLiteral("external_id"), QStringLiteral("spotify:name:abc"));
    first.insert(QStringLiteral("name"), QStringLiteral("RR"));
    first.insert(QStringLiteral("detected"), 2);
    first.insert(QStringLiteral("matched"), 2);
    first.insert(QStringLiteral("would_add"), 2);
    first.insert(QStringLiteral("duplicates_in_file"), 0);
    first.insert(QStringLiteral("duplicates_in_playlist"), 0);
    first.insert(QStringLiteral("unmatched"), 0);
    first.insert(QStringLiteral("identity_only"), 0);
    first.insert(QStringLiteral("matching_limited"), false);
    first.insert(QStringLiteral("fingerprint"), QStringLiteral("sha256:playlist"));
    first.insert(QStringLiteral("warnings"), QVariantList());
    first.insert(QStringLiteral("entries"), QVariantList());

    QVariantMap liked;
    liked.insert(QStringLiteral("detected"), 3);
    liked.insert(QStringLiteral("matched"), 2);
    liked.insert(QStringLiteral("new"), 1);
    liked.insert(QStringLiteral("duplicates"), 1);
    liked.insert(QStringLiteral("identity_only"), 1);
    liked.insert(QStringLiteral("skipped"), QVariantList());

    QVariantMap totals;
    totals.insert(QStringLiteral("detected"), 5);
    totals.insert(QStringLiteral("matched"), 4);
    totals.insert(QStringLiteral("would_add"), 3);
    totals.insert(QStringLiteral("duplicates_in_file"), 0);
    totals.insert(QStringLiteral("duplicates_in_playlist"), 0);
    totals.insert(QStringLiteral("unmatched"), 2);
    totals.insert(QStringLiteral("identity_only"), 1);
    totals.insert(QStringLiteral("skipped"), 0);

    QVariantMap data;
    data.insert(QStringLiteral("source"), QStringLiteral("spotify"));
    data.insert(QStringLiteral("format"), QStringLiteral("spotify"));
    data.insert(QStringLiteral("files"), QVariantList{QVariantMap{
        {QStringLiteral("name"), QStringLiteral("Playlist1.json")},
        {QStringLiteral("role"), QStringLiteral("playlists")},
        {QStringLiteral("playlists"), 1}}});
    data.insert(QStringLiteral("liked"), liked);
    data.insert(QStringLiteral("playlists"), QVariantList{first});
    data.insert(QStringLiteral("totals"), totals);
    data.insert(QStringLiteral("source_fingerprint"),
                QStringLiteral("sha256:%1").arg(fingerprint));
    data.insert(QStringLiteral("warnings"), QVariantList());
    return data;
}

QVariantMap reviewData()
{
    QVariantMap unmatched;
    unmatched.insert(QStringLiteral("index"), 5);
    unmatched.insert(QStringLiteral("display"), QStringLiteral("Unknown - Nothing"));
    unmatched.insert(QStringLiteral("reason"), QStringLiteral("no_local_match"));
    QVariantMap playlist;
    playlist.insert(QStringLiteral("index"), 0);
    playlist.insert(QStringLiteral("name"), QStringLiteral("RR"));
    playlist.insert(QStringLiteral("warnings"), QVariantList());
    QVariantMap data;
    data.insert(QStringLiteral("source"), QStringLiteral("spotify"));
    data.insert(QStringLiteral("playlists"), QVariantList{playlist});
    data.insert(QStringLiteral("unmatched"), 1);
    data.insert(QStringLiteral("unmatched_entries"), QVariantList{unmatched});
    data.insert(QStringLiteral("warnings"), QVariantList());
    return data;
}

} // namespace

class TestM69Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void wizardPreviewApplyAndExport();
    void emptyLibraryGuidance();
    void unsupportedFileCopy();
};

void TestM69Ui::initTestCase()
{
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM69Ui::wizardPreviewApplyAndExport()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* hostItem = createHost(harness, host);
    QVERIFY(hostItem != nullptr);
    QTest::qWait(30);
    bridge.setCoreConnected(true);
    QTest::qWait(30);

    QVERIFY(QMetaObject::invokeMethod(hostItem, "openWizard"));
    QTest::qWait(30);

    const QString listReq = bridge.lastRequestIdFor(QStringLiteral("library.playlists.list"));
    QVERIFY(!listReq.isEmpty());
    QVariantMap saved;
    saved.insert(QStringLiteral("id"), QStringLiteral("pl-saved"));
    saved.insert(QStringLiteral("name"), QStringLiteral("Saved Mix"));
    bridge.reply(listReq, QStringLiteral("library.playlists.list"),
                 QVariantMap{{QStringLiteral("playlists"), QVariantList{saved}}});
    QTest::qWait(20);

    QObject* dialog = hostItem->findChild<QObject*>(QStringLiteral("migrationWizard"));
    QVERIFY(dialog != nullptr);
    QVERIFY(dialog->property("visible").toBool());
    QQuickItem* content = dialogContent(dialog);
    QVERIFY(content != nullptr);

    const QString fixture = QStringLiteral("/tmp/m69-fixtures/Playlist1.json");
    QVERIFY(QMetaObject::invokeMethod(hostItem, "setFiles", Q_ARG(QVariant, QVariantList{fixture})));
    QVERIFY(QMetaObject::invokeMethod(hostItem, "startPreview"));
    QTest::qWait(20);

    const StubCoreBridge::Call* previewCall = lastCall(bridge, QStringLiteral("library.import.preview"));
    QVERIFY(previewCall != nullptr);
    QCOMPARE(previewCall->params.value(QStringLiteral("local_path")).toString(), fixture);
    QCOMPARE(previewCall->params.value(QStringLiteral("entity")).toString(), QStringLiteral("auto"));
    QCOMPARE(previewCall->params.value(QStringLiteral("all")).toBool(), true);
    bridge.reply(previewCall->requestId, QStringLiteral("library.import.preview"), previewData(1));
    QTest::qWait(30);

    QCOMPARE(hostItem->property("step").toInt(), 2);
    QQuickItem* previewArea = findVisualByName(content, QStringLiteral("migrationPreviewArea"));
    QVERIFY(previewArea != nullptr);
    const QString previewText = previewArea->property("text").toString();
    QVERIFY2(previewText.contains(QStringLiteral("RR")), qPrintable(previewText));
    QVERIFY2(previewText.contains(QStringLiteral("Liked songs")), qPrintable(previewText));

    QQuickItem* next = findVisualByName(content, QStringLiteral("migrationNextButton"));
    QVERIFY(next != nullptr);
    QVERIFY(next->property("enabled").toBool());
    QVERIFY(QMetaObject::invokeMethod(next, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* reviewCall = lastCall(bridge, QStringLiteral("library.import.preview"));
    QVERIFY(reviewCall != nullptr);
    QCOMPARE(reviewCall->params.value(QStringLiteral("all")).toBool(), false);
    QCOMPARE(reviewCall->params.value(QStringLiteral("playlist_index")).toInt(), 0);
    bridge.reply(reviewCall->requestId, QStringLiteral("library.import.preview"), reviewData());
    QTest::qWait(30);

    QQuickItem* unmatchedArea = findVisualByName(content, QStringLiteral("migrationUnmatchedArea"));
    QVERIFY(unmatchedArea != nullptr);
    QVERIFY2(unmatchedArea->property("text").toString().contains(QStringLiteral("Unknown - Nothing")),
             qPrintable(unmatchedArea->property("text").toString()));
    QQuickItem* copy = findVisualByName(content, QStringLiteral("migrationCopyUnmatchedButton"));
    QVERIFY(copy != nullptr);
    QVERIFY(QMetaObject::invokeMethod(copy, "clicked"));
    QTest::qWait(10);
    QVERIFY(!bridge.clipboardWrites.isEmpty());
    QVERIFY2(bridge.clipboardWrites.last().contains(QStringLiteral("Unknown - Nothing")),
             qPrintable(bridge.clipboardWrites.last()));

    QVERIFY(QMetaObject::invokeMethod(next, "clicked"));
    QTest::qWait(10);
    QVERIFY(QMetaObject::invokeMethod(next, "clicked"));
    QTest::qWait(20);

    const StubCoreBridge::Call* likedApply = lastCall(bridge, QStringLiteral("library.import.apply"));
    QVERIFY(likedApply != nullptr);
    QCOMPARE(likedApply->params.value(QStringLiteral("entity")).toString(), QStringLiteral("liked"));
    bridge.reply(likedApply->requestId, QStringLiteral("library.import.apply"), QVariantMap{
        {QStringLiteral("entity"), QStringLiteral("liked")},
        {QStringLiteral("liked"), QVariantMap{
             {QStringLiteral("detected"), 3}, {QStringLiteral("matched"), 2},
             {QStringLiteral("added"), 1}, {QStringLiteral("duplicates"), 1},
             {QStringLiteral("identity_only"), 1}, {QStringLiteral("skipped"), QVariantList()}}},
        {QStringLiteral("results"), QVariantList()},
        {QStringLiteral("failed"), QVariantList()},
    });
    QTest::qWait(30);

    const StubCoreBridge::Call* playlistApply = lastCall(bridge, QStringLiteral("library.import.apply"));
    QVERIFY(playlistApply != nullptr);
    QCOMPARE(playlistApply->params.value(QStringLiteral("entity")).toString(), QStringLiteral("playlists"));
    QVERIFY(playlistApply->params.value(QStringLiteral("playlist_indices")).toList().contains(0));
    bridge.reply(playlistApply->requestId, QStringLiteral("library.import.apply"), QVariantMap{
        {QStringLiteral("entity"), QStringLiteral("playlists")},
        {QStringLiteral("results"), QVariantList{QVariantMap{
             {QStringLiteral("index"), 0}, {QStringLiteral("name"), QStringLiteral("RR")},
             {QStringLiteral("playlist_id"), QStringLiteral("pl-new")},
             {QStringLiteral("playlist_created"), true},
             {QStringLiteral("already_mapped"), false},
             {QStringLiteral("detected"), 2}, {QStringLiteral("added"), 2},
             {QStringLiteral("duplicates_in_playlist"), 0},
             {QStringLiteral("duplicates_in_file"), 0},
             {QStringLiteral("unmatched"), 0}, {QStringLiteral("identity_only"), 0},
             {QStringLiteral("status"), QStringLiteral("ok")}}}},
        {QStringLiteral("failed"), QVariantList()},
    });
    QTest::qWait(40);

    QCOMPARE(hostItem->property("step").toInt(), 5);
    int playlistListCalls = 0;
    for (const auto& call : bridge.calls()) {
        if (call.method == QStringLiteral("library.playlists.list")) ++playlistListCalls;
    }
    QVERIFY2(playlistListCalls >= 2, "the report step must refresh the playlist list after importing");
    QQuickItem* report = findVisualByName(content, QStringLiteral("migrationReportArea"));
    QVERIFY(report != nullptr);
    const QString reportText = report->property("text").toString();
    QVERIFY2(reportText.contains(QStringLiteral("Imported 1 playlists (2 tracks)")), qPrintable(reportText));
    QVERIFY2(reportText.contains(QStringLiteral("1 liked songs")), qPrintable(reportText));

    const QString exportPath = QStringLiteral("/tmp/m69-fixtures/Saved_Mix.m3u8");
    QVERIFY(QMetaObject::invokeMethod(hostItem, "saveExport", Q_ARG(QVariant, exportPath)));
    QTest::qWait(20);
    const StubCoreBridge::Call* exportCall = lastCall(bridge, QStringLiteral("library.playlists.exportSave"));
    QVERIFY(exportCall != nullptr);
    QCOMPARE(exportCall->params.value(QStringLiteral("playlist_id")).toString(), QStringLiteral("pl-saved"));
    QCOMPARE(exportCall->params.value(QStringLiteral("format")).toString(), QStringLiteral("m3u"));
    QCOMPARE(exportCall->params.value(QStringLiteral("path")).toString(), exportPath);
    bridge.reply(exportCall->requestId, QStringLiteral("library.playlists.exportSave"), QVariantMap{
        {QStringLiteral("playlist_id"), QStringLiteral("pl-saved")},
        {QStringLiteral("format"), QStringLiteral("m3u")},
        {QStringLiteral("filename"), QStringLiteral("Saved_Mix.m3u8")},
        {QStringLiteral("bytes"), 42},
    });
    QTest::qWait(30);
    QQuickItem* status = findVisualByName(content, QStringLiteral("migrationExportStatusLabel"));
    QVERIFY(status != nullptr);
    QVERIFY2(status->property("text").toString().contains(QStringLiteral("Saved Saved_Mix.m3u8")),
             qPrintable(status->property("text").toString()));

    QVERIFY2(harness.warnings.isEmpty(), qPrintable(harness.warnings.isEmpty()
        ? QString() : harness.warnings.first().toString()));
}

void TestM69Ui::emptyLibraryGuidance()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* hostItem = createHost(harness, host);
    QVERIFY(hostItem != nullptr);
    QTest::qWait(30);
    bridge.setCoreConnected(true);
    QTest::qWait(30);
    QVERIFY(QMetaObject::invokeMethod(hostItem, "openWizard"));
    QTest::qWait(20);

    const QString listReq = bridge.lastRequestIdFor(QStringLiteral("library.playlists.list"));
    QVERIFY(!listReq.isEmpty());
    bridge.reply(listReq, QStringLiteral("library.playlists.list"),
                 QVariantMap{{QStringLiteral("playlists"), QVariantList()}});
    QTest::qWait(20);

    QVERIFY(QMetaObject::invokeMethod(hostItem, "setFiles",
                                      Q_ARG(QVariant, QVariantList{QStringLiteral("/tmp/m69-fixtures/empty.json")})));
    QVERIFY(QMetaObject::invokeMethod(hostItem, "startPreview"));
    QTest::qWait(20);
    const StubCoreBridge::Call* previewCall = lastCall(bridge, QStringLiteral("library.import.preview"));
    QVERIFY(previewCall != nullptr);

    QVariantMap data = previewData(2);
    data.insert(QStringLiteral("liked"), QVariantMap{});
    QVariantMap totals = data.value(QStringLiteral("totals")).toMap();
    totals.insert(QStringLiteral("matched"), 0);
    totals.insert(QStringLiteral("would_add"), 0);
    totals.insert(QStringLiteral("unmatched"), 2);
    data.insert(QStringLiteral("totals"), totals);
    QVariantMap first = data.value(QStringLiteral("playlists")).toList().first().toMap();
    first.insert(QStringLiteral("matched"), 0);
    first.insert(QStringLiteral("would_add"), 0);
    first.insert(QStringLiteral("unmatched"), 2);
    data.insert(QStringLiteral("playlists"), QVariantList{first});
    bridge.reply(previewCall->requestId, QStringLiteral("library.import.preview"), data);
    QTest::qWait(30);

    QObject* dialog = hostItem->findChild<QObject*>(QStringLiteral("migrationWizard"));
    QVERIFY(dialog != nullptr);
    QQuickItem* content = dialogContent(dialog);
    QVERIFY(content != nullptr);
    QQuickItem* notice = findVisualByName(content, QStringLiteral("migrationEmptyLibraryNotice"));
    QVERIFY(notice != nullptr);
    QVERIFY(notice->isVisible());
    QVERIFY2(notice->property("text").toString().contains(QStringLiteral("None of these entries match")),
             qPrintable(notice->property("text").toString()));
}

void TestM69Ui::unsupportedFileCopy()
{
    StubCoreBridge bridge;
    Harness harness;
    harness.expose(&bridge);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* hostItem = createHost(harness, host);
    QVERIFY(hostItem != nullptr);
    QTest::qWait(30);
    bridge.setCoreConnected(true);
    QTest::qWait(30);
    QVERIFY(QMetaObject::invokeMethod(hostItem, "openWizard"));
    QTest::qWait(20);

    const QString listReq = bridge.lastRequestIdFor(QStringLiteral("library.playlists.list"));
    QVERIFY(!listReq.isEmpty());
    bridge.reply(listReq, QStringLiteral("library.playlists.list"),
                 QVariantMap{{QStringLiteral("playlists"), QVariantList()}});
    QTest::qWait(20);

    QVERIFY(QMetaObject::invokeMethod(hostItem, "setFiles",
                                      Q_ARG(QVariant, QVariantList{QStringLiteral("/tmp/m69-fixtures/unknown.bin")})));
    QVERIFY(QMetaObject::invokeMethod(hostItem, "startPreview"));
    QTest::qWait(20);
    const StubCoreBridge::Call* previewCall = lastCall(bridge, QStringLiteral("library.import.preview"));
    QVERIFY(previewCall != nullptr);

    const QString copy = QStringLiteral("We couldn't find a Spotify or YouTube Music library in that file.");
    bridge.fail(previewCall->requestId, QStringLiteral("library.import.preview"), copy);
    QTest::qWait(30);

    QObject* dialog = hostItem->findChild<QObject*>(QStringLiteral("migrationWizard"));
    QVERIFY(dialog != nullptr);
    QQuickItem* content = dialogContent(dialog);
    QVERIFY(content != nullptr);
    QQuickItem* error = findVisualByName(content, QStringLiteral("migrationErrorLabel"));
    QVERIFY(error != nullptr);
    QVERIFY(error->isVisible());
    QCOMPARE(error->property("text").toString(), copy);
}

QTEST_MAIN(TestM69Ui)
#include "test_m69_ui.moc"
