#pragma once

#include "stub_core_bridge.h"

#include <QCoreApplication>
#include <QGuiApplication>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

#include <memory>

namespace m16 {

inline void verifyNoWarnings(const QList<QQmlError>& warnings) {
    QStringList strings;
    for (const QQmlError& error : warnings) {
        strings.append(error.toString());
    }
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

class Harness {
public:
    Harness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }

    void expose(StubCoreBridge* bridge, StubAudioController* ctrl) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), ctrl);
    }

    std::unique_ptr<QQmlComponent> comp(const QString& typeName) {
        auto c = std::make_unique<QQmlComponent>(&engine);
        c->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return c;
    }

    QObject* singleton(const QString& typeName) {
        return engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"), typeName);
    }

    QVariant call0(const QString& typeName, const QString& method) {
        QObject* obj = singleton(typeName);
        if (!obj) return {};
        QVariant ret;
        QMetaObject::invokeMethod(obj, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, ret));
        return ret;
    }

    QVariant call(const QString& typeName, const QString& method, const QVariant& arg) {
        QObject* obj = singleton(typeName);
        if (!obj) return {};
        QVariant ret;
        QMetaObject::invokeMethod(obj, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, ret),
                                  Q_ARG(QVariant, arg));
        return ret;
    }

    QVariant call2(const QString& typeName, const QString& method, const QVariant& a, const QVariant& b) {
        QObject* obj = singleton(typeName);
        if (!obj) return {};
        QVariant ret;
        QMetaObject::invokeMethod(obj, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, ret),
                                  Q_ARG(QVariant, a), Q_ARG(QVariant, b));
        return ret;
    }

    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

inline QVariantMap makeTrack(int idx, const QString& albumMbid = QStringLiteral("alb-1"),
                             const QString& albumTitle = QStringLiteral("Discovery"),
                             const QString& artistName = QStringLiteral("Daft Punk")) {
    QVariantMap t;
    const QString key = QStringLiteral("rec-%1").arg(idx);
    t.insert(QStringLiteral("recording_mbid"), key);
    t.insert(QStringLiteral("track_key"), key);
    t.insert(QStringLiteral("title"), QStringLiteral("Track %1").arg(idx));
    t.insert(QStringLiteral("artist_name"), artistName);
    t.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-1"));
    t.insert(QStringLiteral("album_mbid"), albumMbid);
    t.insert(QStringLiteral("album_title"), albumTitle);
    t.insert(QStringLiteral("track_number"), idx);
    t.insert(QStringLiteral("duration_ms"), 180000 + idx * 1000);
    t.insert(QStringLiteral("duration_text"), QStringLiteral("3:0%1").arg(idx % 10));
    t.insert(QStringLiteral("availability_tier"), QStringLiteral("local"));
    return t;
}

inline QVariantMap makeAlbumPayload(const QString& mbid, const QString& title, int trackCount) {
    QVariantList tracks;
    for (int i = 1; i <= trackCount; ++i) {
        tracks.append(makeTrack(i, mbid, title));
    }
    QVariantMap data;
    data.insert(QStringLiteral("release_group_mbid"), mbid);
    data.insert(QStringLiteral("title"), title);
    data.insert(QStringLiteral("artist_name"), QStringLiteral("Daft Punk"));
    data.insert(QStringLiteral("artist_mbid"), QStringLiteral("art-1"));
    data.insert(QStringLiteral("release_type"), QStringLiteral("Album"));
    data.insert(QStringLiteral("release_date"), QStringLiteral("2001-03-12"));
    data.insert(QStringLiteral("track_count"), trackCount);
    data.insert(QStringLiteral("accent_hex"), QStringLiteral("#336699"));
    data.insert(QStringLiteral("tracks"), tracks);
    return data;
}

class MainFixture {
public:
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    std::unique_ptr<QObject> rootObj;
    QQuickWindow* window = nullptr;

    bool init() {
        harness.expose(&bridge, &ctrl);
        auto component = harness.comp(QStringLiteral("Main"));
        if (component->status() != QQmlComponent::Ready) {
            qWarning("Main.qml load error: %s", qPrintable(component->errorString()));
            return false;
        }
        rootObj.reset(component->create(harness.engine.rootContext()));
        window = qobject_cast<QQuickWindow*>(rootObj.get());
        if (!window) return false;
        window->show();
        window->requestActivate();
        if (!QTest::qWaitForWindowActive(window, 2000)) {
            qWarning("Main window did not activate offscreen");
            return false;
        }
        // Reset singleton state cleanly per test.
        if (QObject* fc = harness.singleton(QStringLiteral("FocusContext"))) {
            QMetaObject::invokeMethod(fc, "clearList");
            QMetaObject::invokeMethod(fc, "clearEscapeBlockers");
        }
        // Place resting focus on contentFocusScope.
        if (QQuickItem* scope = findItem(QStringLiteral("contentFocusScope"))) {
            scope->forceActiveFocus();
        }
        waitSettled(20);
        return true;
    }

    ~MainFixture() {
        if (window) {
            window->close();
        }
        rootObj.reset();
    }

    void waitSettled(int ms = 15) const {
        QTest::qWait(ms);
    }

    void press(Qt::Key key, Qt::KeyboardModifiers mods = Qt::NoModifier, int settleMs = 15) const {
        QTest::keyClick(window, key, mods);
        if (settleMs > 0) QTest::qWait(settleMs);
    }

    void type(const QString& text, int settleMs = 15) const {
        for (const QChar ch : text) {
            if (ch == QLatin1Char('?')) {
                QTest::keyClick(window, Qt::Key_Question, Qt::ShiftModifier);
            } else {
                QTest::keyClick(window, ch.toLatin1());
            }
        }
        if (settleMs > 0) QTest::qWait(settleMs);
    }

    QQuickItem* findItem(const QString& objectName) const {
        return window ? window->findChild<QQuickItem*>(objectName) : nullptr;
    }

    QObject* findObject(const QString& objectName) const {
        return window ? window->findChild<QObject*>(objectName) : nullptr;
    }

    QQuickItem* activeFocusItem() const {
        return window ? window->activeFocusItem() : nullptr;
    }

    QString activeFocusName() const {
        QQuickItem* item = activeFocusItem();
        return item ? item->objectName() : QString();
    }

    bool navigateTo(const QString& view, const QVariantMap& params = {}) const {
        const bool ok = QMetaObject::invokeMethod(window, "navigateTo",
                                                  Q_ARG(QVariant, view), Q_ARG(QVariant, params));
        waitSettled(20);
        return ok;
    }

    bool loadAlbum(const QString& mbid, const QString& title, int trackCount) {
        QVariantMap params;
        params.insert(QStringLiteral("id"), mbid);
        if (!navigateTo(QStringLiteral("Album"), params)) return false;
        const QString reqId = bridge.lastRequestIdFor(QStringLiteral("catalog.album"));
        if (reqId.isEmpty()) return false;
        bridge.reply(reqId, QStringLiteral("catalog.album"), makeAlbumPayload(mbid, title, trackCount));
        waitSettled(25);
        return true;
    }

    QQuickItem* focusList(const QString& listId) const {
        QQuickItem* list = findItem(QStringLiteral("keyboardList_") + listId);
        if (!list) return nullptr;
        QVariant ok;
        QMetaObject::invokeMethod(list, "focusFirst", Q_RETURN_ARG(QVariant, ok));
        waitSettled(15);
        return list;
    }
};

} // namespace m16
