#include <QtTest/QtTest>
#include <QVariantMap>

#include "offline_scope_store.h"

namespace {

QVariantMap progress(const QString& key, const QString& state, qint64 updatedAtMS, int percent = 0)
{
    QVariantMap ev;
    ev.insert(QStringLiteral("scope_key"), key);
    ev.insert(QStringLiteral("scope_state"), state);
    ev.insert(QStringLiteral("percent"), percent);
    ev.insert(QStringLiteral("updated_at_ms"), updatedAtMS);
    return ev;
}

QVariantMap updated(const QString& key, const QString& action, const QString& message = QString())
{
    QVariantMap ev;
    ev.insert(QStringLiteral("scope_key"), key);
    ev.insert(QStringLiteral("action"), action);
    if (!message.isEmpty()) ev.insert(QStringLiteral("message"), message);
    return ev;
}

} // namespace

class TestOfflineScopeStore : public QObject {
    Q_OBJECT

private slots:
    void progressInsertUpdateAndStaleDrop()
    {
        QVariantMap scopes;
        QVERIFY(OfflineScopeStore::applyProgress(scopes, progress(QStringLiteral("album:a"), QStringLiteral("downloading"), 100, 10)));
        QCOMPARE(scopes.size(), 1);

        QVERIFY(OfflineScopeStore::applyProgress(scopes, progress(QStringLiteral("album:a"), QStringLiteral("downloading"), 200, 25)));
        QCOMPARE(scopes.value(QStringLiteral("album:a")).toMap().value(QStringLiteral("percent")).toInt(), 25);

        // Older snapshot must not regress the retained one.
        QVERIFY(!OfflineScopeStore::applyProgress(scopes, progress(QStringLiteral("album:a"), QStringLiteral("downloading"), 150, 15)));
        QCOMPARE(scopes.value(QStringLiteral("album:a")).toMap().value(QStringLiteral("percent")).toInt(), 25);

        // Missing scope_key is ignored.
        QVariantMap noKey;
        noKey.insert(QStringLiteral("percent"), 1);
        QVERIFY(!OfflineScopeStore::applyProgress(scopes, noKey));
        QCOMPARE(scopes.size(), 1);
    }

    void updatedRemovalActions()
    {
        QVariantMap scopes;
        for (const QString& key : {QStringLiteral("album:a"), QStringLiteral("album:b"), QStringLiteral("album:c")}) {
            OfflineScopeStore::applyProgress(scopes, progress(key, QStringLiteral("done"), 100));
        }
        QVERIFY(OfflineScopeStore::applyUpdated(scopes, updated(QStringLiteral("album:a"), QStringLiteral("dismiss"))));
        QVERIFY(!scopes.contains(QStringLiteral("album:a")));

        QVERIFY(OfflineScopeStore::applyUpdated(scopes, updated(QStringLiteral("album:b"), QStringLiteral("unpin"))));
        QVERIFY(!scopes.contains(QStringLiteral("album:b")));

        // Unknown keys and non-removal actions do not create entries or remove them.
        QVERIFY(!OfflineScopeStore::applyUpdated(scopes, updated(QStringLiteral("album:missing"), QStringLiteral("dismiss"))));
        QVERIFY(!OfflineScopeStore::applyUpdated(scopes, updated(QStringLiteral("album:c"), QStringLiteral("pause"))));
        QVERIFY(scopes.contains(QStringLiteral("album:c")));
    }

    void updatedMergesMessage()
    {
        QVariantMap scopes;
        OfflineScopeStore::applyProgress(scopes, progress(QStringLiteral("album:a"), QStringLiteral("downloading"), 100));
        QVERIFY(OfflineScopeStore::applyUpdated(scopes, updated(QStringLiteral("album:a"), QStringLiteral("pin"), QStringLiteral("Download complete."))));
        QCOMPARE(scopes.value(QStringLiteral("album:a")).toMap().value(QStringLiteral("message")).toString(),
                 QStringLiteral("Download complete."));
        // Repeating the same message does not dirty the map.
        QVERIFY(!OfflineScopeStore::applyUpdated(scopes, updated(QStringLiteral("album:a"), QStringLiteral("pin"), QStringLiteral("Download complete."))));
    }

    void capEvictsOldestTerminalOnly()
    {
        QVariantMap scopes;
        // One active entry plus 31 terminal entries exceeds the 32 cap.
        OfflineScopeStore::applyProgress(scopes, progress(QStringLiteral("album:active"), QStringLiteral("downloading"), 1000));
        for (int i = 0; i < 31; ++i) {
            OfflineScopeStore::applyProgress(scopes, progress(QStringLiteral("album:done-") + QString::number(i),
                                                              QStringLiteral("done"), 100 + i));
        }
        QCOMPARE(scopes.size(), 32);
        QVERIFY(OfflineScopeStore::applyProgress(scopes, progress(QStringLiteral("album:new"), QStringLiteral("downloading"), 5000)));
        QCOMPARE(scopes.size(), 32);
        QVERIFY2(scopes.contains(QStringLiteral("album:active")), "active scope must never be evicted");
        QVERIFY2(!scopes.contains(QStringLiteral("album:done-0")), "oldest terminal scope should be evicted");
        QVERIFY(scopes.contains(QStringLiteral("album:new")));
        QVERIFY(scopes.contains(QStringLiteral("album:done-30")));
    }
};

QTEST_GUILESS_MAIN(TestOfflineScopeStore)
#include "test_offline_scope_store.moc"
