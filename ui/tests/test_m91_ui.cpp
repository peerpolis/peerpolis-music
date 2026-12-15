// UI Milestone 91 offscreen tests: truthful inspection copy, on-demand
// "Inspect Files" / "Retry Inspect" action, single-file image identification,
// expired-session messaging and in-place row updates.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QJsonDocument>
#include <QJsonObject>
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

void collectText(QQuickItem* root, QString* out)
{
    if (root == nullptr || out == nullptr) return;
    const QString text = root->property("text").toString();
    if (!text.isEmpty()) out->append(text + QLatin1Char('\n'));
    for (QQuickItem* child : root->childItems()) collectText(child, out);
}

QString allText(QQuickItem* root)
{
    QString out;
    collectText(root, &out);
    return out;
}

QVariantMap m91Source(const QString& id, const QString& state, bool downloadable,
                      const QString& reason, int matched, int total, int unmatched,
                      bool singleFileImage = false)
{
    QVariantMap source;
    source.insert(QStringLiteral("source_id"), id);
    source.insert(QStringLiteral("source_key"), QStringLiteral("external:hash:") + QString(40, QChar('a')));
    source.insert(QStringLiteral("release_title"), QStringLiteral("M91 Album [FLAC]"));
    source.insert(QStringLiteral("tier"), 4);
    source.insert(QStringLiteral("visibility"), QStringLiteral("PUBLIC_OPEN"));
    source.insert(QStringLiteral("provider_name"), QStringLiteral("Indexer"));
    source.insert(QStringLiteral("info_hash"), QString(40, QChar('a')));
    source.insert(QStringLiteral("seeders"), 12);
    source.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    source.insert(QStringLiteral("quality"), QStringLiteral("lossless"));
    source.insert(QStringLiteral("inspect_state"), state);
    source.insert(QStringLiteral("single_file_image"), singleFileImage);
    source.insert(QStringLiteral("downloadable"), downloadable);
    source.insert(QStringLiteral("requires_debrid_cache"), false);
    source.insert(QStringLiteral("download_disabled_reason"), reason);
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), matched);
    coverage.insert(QStringLiteral("total_tracks"), total);
    coverage.insert(QStringLiteral("percent"), total > 0 ? matched * 100 / total : 0);
    coverage.insert(QStringLiteral("complete"), matched == total && total > 0);
    coverage.insert(QStringLiteral("provisional"), state == QStringLiteral("pending"));
    source.insert(QStringLiteral("coverage"), coverage);
    source.insert(QStringLiteral("unmatched_count"), unmatched);
    return source;
}

QVariantMap m91ResolveReply(const QVariantList& sources)
{
    QVariantMap data;
    data.insert(QStringLiteral("session_id"), QStringLiteral("sess-m91"));
    data.insert(QStringLiteral("album_key"), QStringLiteral("mbid:alb-m91"));
    data.insert(QStringLiteral("state"), QStringLiteral("ready"));
    data.insert(QStringLiteral("complete"), true);
    data.insert(QStringLiteral("partial"), false);
    data.insert(QStringLiteral("timed_out"), false);
    data.insert(QStringLiteral("total_tracks"), 3);
    data.insert(QStringLiteral("expires_in_ms"), 1800000);
    data.insert(QStringLiteral("daemon_connected"), true);
    data.insert(QStringLiteral("external_providers_available"), 1);
    data.insert(QStringLiteral("external_included"), true);
    data.insert(QStringLiteral("sources"), sources);
    return data;
}

bool openM91Dialog(m16::Harness& harness, StubCoreBridge& bridge,
                   StubAudioController& controller, QQuickWindow& window,
                   std::unique_ptr<QObject>& dialog, const QVariantList& sources)
{
    harness.expose(&bridge, &controller);
    window.resize(1000, 760);
    window.show();
    if (!QTest::qWaitForWindowActive(&window, 2000)) return false;

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("AlbumSourcesDialog"));
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << component->errorString();
        return false;
    }
    dialog.reset(component->create(harness.engine.rootContext()));
    if (!dialog) return false;
    dialog->setProperty("parent", QVariant::fromValue<QQuickItem*>(window.contentItem()));

    QVariantList tracks;
    for (int i = 1; i <= 3; ++i) {
        tracks.append(m16::makeTrack(i, QStringLiteral("alb-m91"), QStringLiteral("M91 Album")));
    }
    if (!QMetaObject::invokeMethod(dialog.get(), "openFor",
                                   Q_ARG(QVariant, QStringLiteral("alb-m91")),
                                   Q_ARG(QVariant, QStringLiteral("M91 Album")),
                                   Q_ARG(QVariant, QStringLiteral("Artist")),
                                   Q_ARG(QVariant, tracks))) {
        return false;
    }
    QTest::qWait(50);
    const QString requestId = bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    if (requestId.isEmpty()) return false;
    bridge.reply(requestId, QStringLiteral("album.sources.resolve"), m91ResolveReply(sources));
    QTest::qWait(60);
    return true;
}

} // namespace

class TestM91Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void uninspectedRowShowsTruthfulCopyAndInspectFilesUpdatesInPlace();
    void failedRowOffersRetryInspectAndInlineErrorKeepsRetryable();
    void singleFileImageRowIsClearlyIdentified();
    void expiredSessionPromptKeepsRefreshEnabled();
};

void TestM91Ui::uninspectedRowShowsTruthfulCopyAndInspectFilesUpdatesInPlace()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    QQuickWindow window;
    std::unique_ptr<QObject> dialog;

    const QVariantMap uninspected = m91Source(
        QStringLiteral("src_u"), QStringLiteral("uninspected"), false,
        QStringLiteral("File list not inspected yet. Click Inspect Files to check tracks."),
        1, 15, 14);
    QVERIFY(openM91Dialog(harness, bridge, controller, window, dialog, QVariantList{uninspected}));
    QCOMPARE(dialog->property("dialogState").toString(), QStringLiteral("ready"));

    QQuickItem* row = findVisualByName(window.contentItem(), QStringLiteral("sourceRow_src_u"));
    QVERIFY2(row != nullptr, "uninspected row not rendered");
    QQuickItem* range = findVisualByName(window.contentItem(), QStringLiteral("albumSourceRange_src_u"));
    QVERIFY(range != nullptr);
    QCOMPARE(range->property("text").toString(), QStringLiteral("Track list not inspected yet"));
    QQuickItem* missing = findVisualByName(window.contentItem(), QStringLiteral("albumSourceMissing_src_u"));
    QVERIFY(missing != nullptr);
    QVERIFY(!missing->isVisible());
    const QString rowText = allText(row);
    QVERIFY2(!rowText.contains(QStringLiteral("14 missing")), qPrintable(rowText));
    QVERIFY2(!rowText.contains(QStringLiteral("at least 1/15")), qPrintable(rowText));
    QVERIFY2(!rowText.contains(QStringLiteral("This release cannot be downloaded.")), qPrintable(rowText));

    QQuickItem* inspect = findVisualByName(window.contentItem(), QStringLiteral("albumSourceInspect_src_u"));
    QVERIFY2(inspect != nullptr, "Inspect Files button missing on uninspected row");
    QVERIFY(inspect->isVisible());
    QVERIFY(inspect->property("enabled").toBool());
    QCOMPARE(inspect->property("text").toString(), QStringLiteral("Inspect Files"));

    const QVariantMap meta = harness.call(QStringLiteral("HintRegistry"), QStringLiteral("meta"),
                                          QVariant(QStringLiteral("albumSourceInspect_src_u"))).toMap();
    QVERIFY2(!meta.isEmpty(), "albumSourceInspect_ missing from HintRegistry");
    QCOMPARE(meta.value(QStringLiteral("tooltip")).toString(), QStringLiteral("required"));
    QCOMPARE(meta.value(QStringLiteral("consequence")).toString(), QStringLiteral("network"));

    QVERIFY(QMetaObject::invokeMethod(inspect, "clicked"));
    QTest::qWait(30);
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("album.sources.inspect"));
    QVERIFY2(call != nullptr, "Inspect Files did not call album.sources.inspect");
    QCOMPARE(call->params.value(QStringLiteral("session_id")).toString(), QStringLiteral("sess-m91"));
    QCOMPARE(call->params.value(QStringLiteral("source_id")).toString(), QStringLiteral("src_u"));
    QCOMPARE(dialog->property("inspectBusy").toBool(), true);

    QVariantMap updated = uninspected;
    updated.insert(QStringLiteral("inspect_state"), QStringLiteral("inspected"));
    updated.insert(QStringLiteral("downloadable"), true);
    updated.insert(QStringLiteral("download_disabled_reason"), QString());
    updated.insert(QStringLiteral("unmatched_count"), 0);
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), 15);
    coverage.insert(QStringLiteral("total_tracks"), 15);
    coverage.insert(QStringLiteral("percent"), 100);
    coverage.insert(QStringLiteral("complete"), true);
    coverage.insert(QStringLiteral("provisional"), false);
    updated.insert(QStringLiteral("coverage"), coverage);
    QVariantMap inspectReply;
    inspectReply.insert(QStringLiteral("session_id"), QStringLiteral("sess-m91"));
    inspectReply.insert(QStringLiteral("source"), updated);
    bridge.reply(call->requestId, QStringLiteral("album.sources.inspect"), inspectReply);
    QTest::qWait(50);

    QCOMPARE(dialog->property("inspectBusy").toBool(), false);
    const QVariantList rows = dialog->property("sources").toList();
    QCOMPARE(rows.size(), 1);
    QCOMPARE(rows.first().toMap().value(QStringLiteral("inspect_state")).toString(),
             QStringLiteral("inspected"));
    QCOMPARE(itemText(window.contentItem(), QStringLiteral("albumSourceRange_src_u")),
             QStringLiteral("15/15 tracks"));
    QQuickItem* inspectAfter = findVisualByName(window.contentItem(), QStringLiteral("albumSourceInspect_src_u"));
    QVERIFY(inspectAfter != nullptr);
    QVERIFY(!inspectAfter->isVisible());
    QQuickItem* download = findVisualByName(window.contentItem(), QStringLiteral("albumSourceDownload_src_u"));
    QVERIFY(download != nullptr);
    QVERIFY(download->property("enabled").toBool());

    m16::verifyNoWarnings(harness.warnings);
}

void TestM91Ui::failedRowOffersRetryInspectAndInlineErrorKeepsRetryable()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    QQuickWindow window;
    std::unique_ptr<QObject> dialog;

    const QVariantMap failed = m91Source(
        QStringLiteral("src_f"), QStringLiteral("failed"), false,
        QStringLiteral("Could not read torrent file list (no peers responded). Retry Inspect Files."),
        1, 15, 14);
    QVERIFY(openM91Dialog(harness, bridge, controller, window, dialog, QVariantList{failed}));

    QQuickItem* range = findVisualByName(window.contentItem(), QStringLiteral("albumSourceRange_src_f"));
    QVERIFY(range != nullptr);
    QCOMPARE(range->property("text").toString(), QStringLiteral("Could not read track list"));
    QQuickItem* missing = findVisualByName(window.contentItem(), QStringLiteral("albumSourceMissing_src_f"));
    QVERIFY(missing != nullptr);
    QVERIFY(!missing->isVisible());
    QQuickItem* row = findVisualByName(window.contentItem(), QStringLiteral("sourceRow_src_f"));
    QVERIFY(row != nullptr);
    QVERIFY2(!allText(row).contains(QStringLiteral("14 missing")), qPrintable(allText(row)));

    QQuickItem* retry = findVisualByName(window.contentItem(), QStringLiteral("albumSourceInspect_src_f"));
    QVERIFY(retry != nullptr);
    QVERIFY(retry->isVisible());
    QVERIFY(retry->property("enabled").toBool());
    QCOMPARE(retry->property("text").toString(), QStringLiteral("Retry Inspect"));

    QVERIFY(QMetaObject::invokeMethod(retry, "clicked"));
    QTest::qWait(30);
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("album.sources.inspect"));
    QVERIFY(call != nullptr);
    bridge.fail(call->requestId, QStringLiteral("album.sources.inspect"), QStringLiteral("inspection failed"));
    QTest::qWait(50);

    QCOMPARE(dialog->property("inspectBusy").toBool(), false);
    const QVariantList rows = dialog->property("sources").toList();
    QCOMPARE(rows.size(), 1);
    QCOMPARE(rows.first().toMap().value(QStringLiteral("inspect_state")).toString(),
             QStringLiteral("failed"));
    QQuickItem* retryAfter = findVisualByName(window.contentItem(), QStringLiteral("albumSourceInspect_src_f"));
    QVERIFY(retryAfter != nullptr);
    QVERIFY(retryAfter->isVisible());
    QVERIFY(retryAfter->property("enabled").toBool());
    QCOMPARE(retryAfter->property("text").toString(), QStringLiteral("Retry Inspect"));
    QCOMPARE(itemText(window.contentItem(), QStringLiteral("albumSourceRange_src_f")),
             QStringLiteral("Could not read track list"));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM91Ui::singleFileImageRowIsClearlyIdentified()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    QQuickWindow window;
    std::unique_ptr<QObject> dialog;

    const QVariantMap single = m91Source(
        QStringLiteral("src_s"), QStringLiteral("inspected"), false,
        QStringLiteral("Single-file album image (CUE/FLAC); individual tracks are not split."),
        0, 15, 15, true);
    QVERIFY(openM91Dialog(harness, bridge, controller, window, dialog, QVariantList{single}));

    QQuickItem* row = findVisualByName(window.contentItem(), QStringLiteral("sourceRow_src_s"));
    QVERIFY(row != nullptr);
    QQuickItem* range = findVisualByName(window.contentItem(), QStringLiteral("albumSourceRange_src_s"));
    QVERIFY(range != nullptr);
    QCOMPARE(range->property("text").toString(), QStringLiteral("Single-file album image (FLAC+CUE)"));
    QQuickItem* missing = findVisualByName(window.contentItem(), QStringLiteral("albumSourceMissing_src_s"));
    QVERIFY(missing != nullptr);
    QVERIFY(!missing->isVisible());
    const QString rowText = allText(row);
    QVERIFY2(!rowText.contains(QStringLiteral("15 missing")), qPrintable(rowText));
    QVERIFY2(!rowText.contains(QStringLiteral("This release cannot be downloaded.")), qPrintable(rowText));
    QVERIFY2(rowText.contains(QStringLiteral("Single-file album image")), qPrintable(rowText));

    QQuickItem* download = findVisualByName(window.contentItem(), QStringLiteral("albumSourceDownload_src_s"));
    QVERIFY(download != nullptr);
    QVERIFY(!download->property("enabled").toBool());
    QQuickItem* inspect = findVisualByName(window.contentItem(), QStringLiteral("albumSourceInspect_src_s"));
    if (inspect != nullptr) {
        QVERIFY(!inspect->isVisible());
    }

    m16::verifyNoWarnings(harness.warnings);
}

void TestM91Ui::expiredSessionPromptKeepsRefreshEnabled()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    QQuickWindow window;
    std::unique_ptr<QObject> dialog;

    const QVariantMap uninspected = m91Source(
        QStringLiteral("src_e"), QStringLiteral("uninspected"), false,
        QStringLiteral("File list not inspected yet. Click Inspect Files to check tracks."),
        1, 15, 14);
    QVERIFY(openM91Dialog(harness, bridge, controller, window, dialog, QVariantList{uninspected}));

    QQuickItem* inspect = findVisualByName(window.contentItem(), QStringLiteral("albumSourceInspect_src_e"));
    QVERIFY(inspect != nullptr);
    QVERIFY(QMetaObject::invokeMethod(inspect, "clicked"));
    QTest::qWait(30);
    const StubCoreBridge::Call* call = bridge.lastCallFor(QStringLiteral("album.sources.inspect"));
    QVERIFY(call != nullptr);
    bridge.failWithCode(call->requestId, QStringLiteral("album.sources.inspect"),
                        QStringLiteral("Sources expired. Refresh before inspecting."),
                        QStringLiteral("session_expired"));
    QTest::qWait(50);

    QCOMPARE(dialog->property("sourcesExpired").toBool(), true);
    QVERIFY(dialog->property("statusText").toString().contains(
        QStringLiteral("Sources expired. Refresh before inspecting.")));
    QCOMPARE(itemText(window.contentItem(), QStringLiteral("albumSourcesStatus")),
             QStringLiteral("Sources expired. Refresh before inspecting."));
    QQuickItem* refresh = findVisualByName(window.contentItem(), QStringLiteral("albumSourcesRefresh"));
    QVERIFY(refresh != nullptr);
    QVERIFY(refresh->property("enabled").toBool());
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM91Ui)
#include "test_m91_ui.moc"
