// UI Milestone 60 offscreen tests: configurable source budgets, a timeout that
// is never rendered as "no sources", late-provider appends and refresh that
// keeps the rows already on screen.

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

bool itemVisible(QQuickWindow* window, const QString& name)
{
    if (window == nullptr) return false;
    QQuickItem* item = findVisualByName(window->contentItem(), name);
    return item != nullptr && item->isVisible();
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

QVariantMap m60Source(const QString& sourceKey, const QString& sourceId, const QString& title)
{
    QVariantMap source;
    source.insert(QStringLiteral("source_key"), sourceKey);
    source.insert(QStringLiteral("source_id"), sourceId);
    source.insert(QStringLiteral("release_title"), title);
    source.insert(QStringLiteral("tier"), 4);
    source.insert(QStringLiteral("provider_name"), QStringLiteral("M60 Addon"));
    source.insert(QStringLiteral("info_hash"), sourceKey.right(40));
    source.insert(QStringLiteral("seeders"), 7);
    source.insert(QStringLiteral("codec"), QStringLiteral("FLAC"));
    source.insert(QStringLiteral("inspect_state"), QStringLiteral("inspected"));
    source.insert(QStringLiteral("downloadable"), true);
    QVariantMap coverage;
    coverage.insert(QStringLiteral("matched_tracks"), 2);
    coverage.insert(QStringLiteral("total_tracks"), 2);
    coverage.insert(QStringLiteral("percent"), 100);
    coverage.insert(QStringLiteral("complete"), true);
    source.insert(QStringLiteral("coverage"), coverage);
    return source;
}

QVariantMap m60PartialReply(const QVariantList& sources, bool timedOut)
{
    QVariantMap data;
    data.insert(QStringLiteral("session_id"), QStringLiteral("sess-m60"));
    data.insert(QStringLiteral("expires_in_ms"), 1800000);
    data.insert(QStringLiteral("sources"), sources);
    data.insert(QStringLiteral("complete"), !timedOut);
    data.insert(QStringLiteral("partial"), timedOut);
    data.insert(QStringLiteral("timed_out"), timedOut);
    data.insert(QStringLiteral("state"), timedOut ? QStringLiteral("timed_out") : QStringLiteral("ready"));
    data.insert(QStringLiteral("deadline_ms"), 45000);
    data.insert(QStringLiteral("late_window_ms"), timedOut ? 20000 : 0);
    data.insert(QStringLiteral("providers_answered"), 1);
    data.insert(QStringLiteral("providers_pending"), timedOut ? QVariantList{QStringLiteral("m60-slow")} : QVariantList{});
    data.insert(QStringLiteral("inspect_done"), sources.size());
    data.insert(QStringLiteral("inspect_total"), sources.size());
    data.insert(QStringLiteral("daemon_connected"), true);
    data.insert(QStringLiteral("external_providers_available"), 2);
    data.insert(QStringLiteral("external_included"), true);
    if (timedOut) {
        data.insert(QStringLiteral("empty_reason"), QStringLiteral("search_timeout"));
        data.insert(QStringLiteral("empty_explanation"),
                    QStringLiteral("The source search reached its time budget before any provider answered."));
    }
    return data;
}

QVariantMap m60SettingsData(int albumSeconds, int trackSeconds)
{
    QVariantMap playback;
    playback.insert(QStringLiteral("quality_profile"), QStringLiteral("lossless"));
    playback.insert(QStringLiteral("prefer_peerpolis_groups"), true);
    playback.insert(QStringLiteral("prefer_debrid_over_swarm"), true);
    playback.insert(QStringLiteral("external_fallback_mode"), QStringLiteral("auto"));
    playback.insert(QStringLiteral("source_order"),
                    QStringList{QStringLiteral("archive"), QStringLiteral("debrid_cached"),
                                QStringLiteral("peerpolis_groups"), QStringLiteral("public_swarm")});
    playback.insert(QStringLiteral("album_source_budget_sec"), albumSeconds);
    playback.insert(QStringLiteral("track_source_budget_sec"), trackSeconds);
    QVariantMap data;
    data.insert(QStringLiteral("playback"), playback);
    return data;
}

void emitProgress(StubCoreBridge* bridge, const QVariantMap& payload)
{
    const QString json = QString::fromUtf8(
        QJsonDocument(QJsonObject::fromVariantMap(payload)).toJson(QJsonDocument::Compact));
    bridge->emitCoreEvent(QStringLiteral("album.sources.progress"), json);
}

} // namespace

class TestM60Ui : public QObject {
    Q_OBJECT

private slots:
    void settingsSourceBudgetsEditClampAndReset();
    void timeoutStateNeverSaysNoSources();
    void lateProviderAppendsAndRefreshKeepsRows();
};

void TestM60Ui::settingsSourceBudgetsEditClampAndReset()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1024, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("SettingsView"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> view(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setParentItem(window.contentItem());
    view->setWidth(window.width());
    view->setHeight(window.height());
    QTest::qWait(40);

    const QString settingsReq = bridge.lastRequestIdFor(QStringLiteral("settings.get"));
    QVERIFY(!settingsReq.isEmpty());
    bridge.reply(settingsReq, QStringLiteral("settings.get"), m60SettingsData(45, 10));
    QTest::qWait(40);

    QQuickItem* albumSpin = findVisualByName(view.get(), QStringLiteral("settingsAlbumSourceBudgetSpin"));
    QQuickItem* trackSpin = findVisualByName(view.get(), QStringLiteral("settingsTrackSourceBudgetSpin"));
    QQuickItem* summary = findVisualByName(view.get(), QStringLiteral("settingsSourceBudgetSummary"));
    QVERIFY(albumSpin != nullptr);
    QVERIFY(trackSpin != nullptr);
    QVERIFY(summary != nullptr);
    QCOMPARE(albumSpin->property("value").toInt(), 45);
    QCOMPARE(trackSpin->property("value").toInt(), 10);
    QVERIFY(summary->property("text").toString().contains(QStringLiteral("defaults")));

    albumSpin->setProperty("value", 60);
    QVERIFY(QMetaObject::invokeMethod(albumSpin, "valueModified"));
    QTest::qWait(30);
    const auto editCall = bridge.calls().last();
    QCOMPARE(editCall.method, QStringLiteral("settings.update"));
    QCOMPARE(editCall.params.value(QStringLiteral("playback")).toMap()
                 .value(QStringLiteral("album_source_budget_sec")).toInt(), 60);
    QCOMPARE(editCall.params.value(QStringLiteral("playback")).toMap()
                 .value(QStringLiteral("track_source_budget_sec")).toInt(), 10);

    QQuickItem* reset = findVisualByName(view.get(), QStringLiteral("settingsSourceBudgetsResetButton"));
    QVERIFY(reset != nullptr);
    QVERIFY(QMetaObject::invokeMethod(reset, "clicked"));
    QTest::qWait(30);
    const auto resetCall = bridge.calls().last();
    QCOMPARE(resetCall.method, QStringLiteral("settings.update"));
    QCOMPARE(resetCall.params.value(QStringLiteral("playback")).toMap()
                 .value(QStringLiteral("album_source_budget_sec")).toInt(), 45);
    QCOMPARE(resetCall.params.value(QStringLiteral("playback")).toMap()
                 .value(QStringLiteral("track_source_budget_sec")).toInt(), 10);

    // A server-side clamp is reflected back into the controls.
    QVERIFY(QMetaObject::invokeMethod(view.get(), "applySettingsData",
                                      Q_ARG(QVariant, QVariant::fromValue(m60SettingsData(120, 3)))));
    QTest::qWait(30);
    QCOMPARE(albumSpin->property("value").toInt(), 120);
    QCOMPARE(trackSpin->property("value").toInt(), 3);
    QVERIFY(summary->property("text").toString().contains(QStringLiteral("custom")));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM60Ui::timeoutStateNeverSaysNoSources()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1000, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("AlbumSourcesDialog"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> dialog(component->create(harness.engine.rootContext()));
    QVERIFY(dialog != nullptr);
    dialog->setProperty("parent", QVariant::fromValue<QQuickItem*>(window.contentItem()));

    QVariantList tracks;
    for (int i = 1; i <= 2; ++i) {
        tracks.append(m16::makeTrack(i, QStringLiteral("alb-m60"), QStringLiteral("M60 Album")));
    }
    QVERIFY(QMetaObject::invokeMethod(dialog.get(), "openFor",
                                      Q_ARG(QVariant, QStringLiteral("alb-m60")),
                                      Q_ARG(QVariant, QStringLiteral("M60 Album")),
                                      Q_ARG(QVariant, QStringLiteral("M60 Artist")),
                                      Q_ARG(QVariant, tracks)));
    QTest::qWait(50);

    const QString requestId = bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    QVERIFY(!requestId.isEmpty());
    bridge.reply(requestId, QStringLiteral("album.sources.resolve"), m60PartialReply({}, true));
    QTest::qWait(60);

    QCOMPARE(dialog->property("dialogState").toString(), QStringLiteral("timed_out"));
    QCOMPARE(dialog->property("timedOut").toBool(), true);
    QCOMPARE(dialog->property("emptyReason").toString(), QStringLiteral("search_timeout"));
    const QString title = itemText(window.contentItem(), QStringLiteral("albumSourcesTitle"));
    QVERIFY2(title.contains(QStringLiteral("timed out")), qPrintable(title));
    const QString body = allText(window.contentItem());
    QVERIFY2(!body.contains(QStringLiteral("No sources found")), qPrintable(body));
    QVERIFY(itemVisible(&window, QStringLiteral("albumSourcesPartialBanner")));

    QVariantMap done;
    done.insert(QStringLiteral("client_token"), dialog->property("clientToken").toString());
    done.insert(QStringLiteral("phase"), QStringLiteral("late_done"));
    done.insert(QStringLiteral("late_done"), true);
    emitProgress(&bridge, done);
    QTest::qWait(30);
    QCOMPARE(dialog->property("lateRunning").toBool(), false);
    QCOMPARE(dialog->property("lateDone").toBool(), true);

    m16::verifyNoWarnings(harness.warnings);
}

void TestM60Ui::lateProviderAppendsAndRefreshKeepsRows()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController controller;
    harness.expose(&bridge, &controller);

    QQuickWindow window;
    window.resize(1000, 760);
    window.show();
    QVERIFY(QTest::qWaitForWindowActive(&window, 2000));

    std::unique_ptr<QQmlComponent> component = harness.comp(QStringLiteral("AlbumSourcesDialog"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> dialog(component->create(harness.engine.rootContext()));
    QVERIFY(dialog != nullptr);
    dialog->setProperty("parent", QVariant::fromValue<QQuickItem*>(window.contentItem()));

    QVariantList tracks;
    for (int i = 1; i <= 2; ++i) {
        tracks.append(m16::makeTrack(i, QStringLiteral("alb-m60"), QStringLiteral("M60 Album")));
    }
    QVERIFY(QMetaObject::invokeMethod(dialog.get(), "openFor",
                                      Q_ARG(QVariant, QStringLiteral("alb-m60")),
                                      Q_ARG(QVariant, QStringLiteral("M60 Album")),
                                      Q_ARG(QVariant, QStringLiteral("M60 Artist")),
                                      Q_ARG(QVariant, tracks)));
    QTest::qWait(50);

    const QString requestId = bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    QVERIFY(!requestId.isEmpty());
    const QVariantMap first = m60Source(QStringLiteral("external:hash:") + QString(40, QChar('a')),
                                        QStringLiteral("src_1"), QStringLiteral("M60 Album"));
    bridge.reply(requestId, QStringLiteral("album.sources.resolve"), m60PartialReply({first}, true));
    QTest::qWait(60);

    QCOMPARE(dialog->property("dialogState").toString(), QStringLiteral("ready"));
    QCOMPARE(dialog->property("sources").toList().size(), 1);
    QCOMPARE(dialog->property("lateRunning").toBool(), true);

    QVariantMap lateRow = m60Source(QStringLiteral("external:hash:") + QString(40, QChar('b')),
                                    QStringLiteral("src_2"), QStringLiteral("M60 Late Album"));
    QVariantMap late;
    late.insert(QStringLiteral("client_token"), dialog->property("clientToken").toString());
    late.insert(QStringLiteral("phase"), QStringLiteral("late"));
    late.insert(QStringLiteral("sources"), QVariantList{lateRow});
    late.insert(QStringLiteral("deadline_ms"), 45000);
    late.insert(QStringLiteral("late_window_ms"), 20000);
    late.insert(QStringLiteral("providers_pending"), QVariantList{QStringLiteral("m60-slow")});
    emitProgress(&bridge, late);
    QTest::qWait(40);

    QCOMPARE(dialog->property("sources").toList().size(), 2);
    QQuickItem* lateDownload = findVisualByName(window.contentItem(), QStringLiteral("albumSourceDownload_src_2"));
    QVERIFY2(lateDownload != nullptr, "late row was not rendered");
    dialog->setProperty("selectedSourceId", QStringLiteral("src_2"));
    QTest::qWait(20);
    QVERIFY(lateDownload->property("enabled").toBool());

    QVariantMap done;
    done.insert(QStringLiteral("client_token"), dialog->property("clientToken").toString());
    done.insert(QStringLiteral("phase"), QStringLiteral("late_done"));
    done.insert(QStringLiteral("late_done"), true);
    emitProgress(&bridge, done);
    QTest::qWait(30);
    QCOMPARE(dialog->property("lateDone").toBool(), true);

    // A manual refresh keeps the visible rows while it recomputes.
    QVERIFY(QMetaObject::invokeMethod(dialog.get(), "refresh"));
    QTest::qWait(30);
    QCOMPARE(dialog->property("sources").toList().size(), 2);
    QCOMPARE(dialog->property("dialogState").toString(), QStringLiteral("loading"));

    const QString refreshRequest = bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    QVERIFY(!refreshRequest.isEmpty());
    QVERIFY(refreshRequest != requestId);
    QVariantMap refreshedFirst = first;
    QVariantMap refreshedSecond = lateRow;
    bridge.reply(refreshRequest, QStringLiteral("album.sources.resolve"),
                 m60PartialReply({refreshedFirst, refreshedSecond}, false));
    QTest::qWait(60);
    QCOMPARE(dialog->property("sources").toList().size(), 2);
    QCOMPARE(dialog->property("dialogState").toString(), QStringLiteral("ready"));
    QCOMPARE(dialog->property("refreshing").toBool(), false);

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM60Ui)
#include "test_m60_ui.moc"
