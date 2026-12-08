// UI Milestone 29 offscreen availability suite (plan §3.6).
//
// Proves the truthful two-state local badge and the live event projection that
// marks a fully buffered track without reloading the list.

#include "test_keyboard_harness.h"

#include <QtTest/QtTest>

using namespace m16;

namespace {

QQuickItem* findBadge(QQuickItem* root) {
    return root ? root->findChild<QQuickItem*>(QStringLiteral("trackLocalBadge")) : nullptr;
}

void collectItems(QQuickItem* root, const QString& name, QList<QQuickItem*>& out) {
    if (!root) return;
    if (root->objectName() == name) out.append(root);
    for (QQuickItem* child : root->childItems()) collectItems(child, name, out);
}

QList<QQuickItem*> findItems(QQuickItem* root, const QString& name) {
    QList<QQuickItem*> out;
    collectItems(root, name, out);
    return out;
}

QVariant projectedState(MainFixture& f, const QString& key) {
    QVariant state;
    const QVariantMap item{{QStringLiteral("track_key"), key}};
    QMetaObject::invokeMethod(f.window, "localStateFor", Q_RETURN_ARG(QVariant, state),
                              Q_ARG(QVariant, item));
    return state;
}

} // namespace

class TestM29Availability : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    // Solid vs hollow distinction and the accessibility wording contract: only a
    // deliberate download may be called "Downloaded".
    void trackRowRendersDownloadedAndCachedDifferently() {
        MainFixture f;
        QVERIFY(f.init());

        auto component = f.harness.comp(QStringLiteral("TrackRow"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QQuickItem> row(qobject_cast<QQuickItem*>(component->create(f.harness.engine.rootContext())));
        QVERIFY(row != nullptr);
        row->setParentItem(f.window->contentItem());
        row->setWidth(480);
        row->setHeight(64);
        row->setProperty("title", QStringLiteral("One More Time"));
        row->setProperty("artistName", QStringLiteral("Daft Punk"));
        QTest::qWait(20);

        QQuickItem* badge = findBadge(row.get());
        QVERIFY(badge != nullptr);

        // No local truth -> no badge.
        row->setProperty("localState", QString());
        QTest::qWait(10);
        QCOMPARE(badge->property("visible").toBool(), false);

        // Deliberate download -> solid badge + "Downloaded".
        row->setProperty("localState", QStringLiteral("downloaded"));
        QTest::qWait(10);
        QCOMPARE(badge->property("visible").toBool(), true);
        QCOMPARE(badge->property("permanent").toBool(), true);
        const QString downloadedName = row->property("accessibleName").toString();
        QVERIFY2(downloadedName.contains(QStringLiteral("Downloaded to this device")), qPrintable(downloadedName));

        // Evictable cache -> hollow badge, never the word "Downloaded".
        row->setProperty("localState", QStringLiteral("cached"));
        QTest::qWait(10);
        QCOMPARE(badge->property("visible").toBool(), true);
        QCOMPARE(badge->property("permanent").toBool(), false);
        const QString cachedName = row->property("accessibleName").toString();
        QVERIFY2(cachedName.contains(QStringLiteral("cached")), qPrintable(cachedName));
        QVERIFY2(!cachedName.contains(QStringLiteral("Downloaded")), qPrintable(cachedName));

        verifyNoWarnings(f.harness.warnings);
    }

    // A library.availability.updated delta must update the visible rows in place
    // (no list reload) when the daemon reports a completed whole-track buffer.
    void availabilityEventUpdatesRowsWithoutReload() {
        MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.loadAlbum(QStringLiteral("alb-avail"), QStringLiteral("Avail Album"), 3));

        const int before = f.bridge.requestCount(QStringLiteral("catalog.album"));
        QList<QQuickItem*> rows = findItems(f.window->contentItem(), QStringLiteral("albumTrackRow"));
        QVERIFY2(rows.size() >= 3, "album rows were not created");
        QQuickItem* row = rows.first();
        QQuickItem* badge = findBadge(row);
        QVERIFY(badge != nullptr);
        QCOMPARE(badge->property("visible").toBool(), false);

        // Rows use recording_mbid "rec-N"; the delta carries both identities.
        f.bridge.emitCoreEvent(
            QStringLiteral("library.availability.updated"),
            QStringLiteral(R"({"upserts":[{"state":"cached","reason":"media_buffer_full","track_key":"rec-1","recording_mbid":"rec-1","title":"Track 1","artist":"Daft Punk"}],"removes":[],"reason":"media_buffer_full","revision":1})"));
        QTest::qWait(20);

        QCOMPARE(row->property("localState").toString(), QStringLiteral("cached"));
        QCOMPARE(badge->property("visible").toBool(), true);
        QCOMPARE(projectedState(f, QStringLiteral("rec-1")).toString(), QStringLiteral("cached"));
        QCOMPARE(f.bridge.requestCount(QStringLiteral("catalog.album")), before);

        // A removal delta clears the badge again (e.g. daemon disconnect).
        f.bridge.emitCoreEvent(
            QStringLiteral("library.availability.updated"),
            QStringLiteral(R"({"upserts":[],"removes":["rec-1"],"reason":"daemon_disconnected","revision":2})"));
        QTest::qWait(20);
        QCOMPARE(row->property("localState").toString(), QString());
        QCOMPARE(badge->property("visible").toBool(), false);

        verifyNoWarnings(f.harness.warnings);
    }

    // The list projection marks a deliberate pin as downloaded and keeps cached
    // entries truthful (stub replies with both states).
    void availabilityListProjectsBothStates() {
        MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.loadAlbum(QStringLiteral("alb-local"), QStringLiteral("Local Album"), 2));

        const QString reqId = f.bridge.lastRequestIdFor(QStringLiteral("library.availability"));
        QVERIFY2(!reqId.isEmpty(), "Main must request library.availability at startup");
        QVariantMap downloaded;
        downloaded.insert(QStringLiteral("state"), QStringLiteral("downloaded"));
        downloaded.insert(QStringLiteral("track_key"), QStringLiteral("rec-1"));
        downloaded.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-1"));
        QVariantMap cached;
        cached.insert(QStringLiteral("state"), QStringLiteral("cached"));
        cached.insert(QStringLiteral("track_key"), QStringLiteral("rec-2"));
        cached.insert(QStringLiteral("recording_mbid"), QStringLiteral("rec-2"));
        QVariantMap reply;
        reply.insert(QStringLiteral("entries"), QVariantList{downloaded, cached});
        f.bridge.reply(reqId, QStringLiteral("library.availability"), reply);
        QTest::qWait(20);

        QCOMPARE(projectedState(f, QStringLiteral("rec-1")).toString(), QStringLiteral("downloaded"));
        QCOMPARE(projectedState(f, QStringLiteral("rec-2")).toString(), QStringLiteral("cached"));

        verifyNoWarnings(f.harness.warnings);
    }

    // UI M45: empty skeleton placeholder rows must disappear completely once the
    // album finishes loading so the tracklist has no trailing empty rows.
    void albumTracklistHasZeroSkeletonRowsAfterLoad() {
        MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.loadAlbum(QStringLiteral("alb-m45"), QStringLiteral("Discovery"), 4));

        const QList<QQuickItem*> rows = findItems(f.window->contentItem(), QStringLiteral("albumTrackRow"));
        QCOMPARE(rows.size(), 4);

        const QList<QQuickItem*> skeletons = findItems(f.window->contentItem(), QStringLiteral("albumTrackRowSkeleton"));
        int visibleSkeletons = 0;
        for (QQuickItem* sk : skeletons) {
            if (sk != nullptr && sk->isVisible()) {
                ++visibleSkeletons;
            }
        }
        QCOMPARE(skeletons.size(), 0);
        QCOMPARE(visibleSkeletons, 0);

        verifyNoWarnings(f.harness.warnings);
    }
};

QTEST_MAIN(TestM29Availability)
#include "test_m29_availability_ui.moc"
