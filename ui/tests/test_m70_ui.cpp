// UI Milestone 70 offscreen tests: the target-side consent dialog and the
// "controlled by" player chip.
//
// Deterministic stubs only: no core, no daemon, no network. The command contract,
// consent persistence and lease behaviour are covered by the Go suite; this suite
// locks the user-visible copy, the default scopes and the take-back action.
#include "stub_core_bridge.h"

#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QSignalSpy>
#include <QtTest/QtTest>

#include <memory>

namespace {

class Harness {
public:
    Harness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }
    void expose(QObject* bridge, QObject* controller) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), controller);
    }
    std::unique_ptr<QQmlComponent> comp(const QString& typeName) {
        auto component = std::make_unique<QQmlComponent>(&engine);
        component->loadFromModule(QStringLiteral("PeerPolis.Music"), typeName);
        return component;
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host(int width = 1180, int height = 760) {
        window.resize(width, height);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    QQuickWindow window;
};

QQuickItem* createItem(Harness& harness, Host& host, const QString& typeName,
                       int width = 1180, int height = 120) {
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(width, height));
    }
    return item;
}

QObject* createPopup(Harness& harness, Host& host, const QString& typeName) {
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    QObject* object = component->create(harness.engine.rootContext());
    if (object == nullptr) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    object->setProperty("parent", QVariant::fromValue(host.window.contentItem()));
    return object;
}

QQuickItem* popupContent(QObject* popup) {
    return popup != nullptr ? popup->property("contentItem").value<QQuickItem*>() : nullptr;
}

void collectItems(QQuickItem* root, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    out.append(root);
    for (QQuickItem* child : root->childItems()) collectItems(child, out);
}

QQuickItem* findVisualByName(QQuickItem* root, const QString& name) {
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

QStringList visibleTexts(QQuickItem* root) {
    QStringList texts;
    QList<QQuickItem*> items;
    collectItems(root, items);
    for (QQuickItem* item : items) {
        if (!item->isVisible()) continue;
        const QVariant text = item->property("text");
        if (text.isValid()) {
            const QString value = text.toString().trimmed();
            if (!value.isEmpty()) texts.append(value);
        }
    }
    return texts;
}

QString allVisibleText(QQuickItem* root) {
    return visibleTexts(root).join(QStringLiteral("\n"));
}

bool clickItem(QQuickItem* item) {
    if (item == nullptr || !item->isVisible() || !item->isEnabled()) return false;
    return QMetaObject::invokeMethod(item, "click");
}

QVariantMap consentRequest() {
    QVariantMap request;
    request.insert(QStringLiteral("request_id"), QStringLiteral("req-1"));
    request.insert(QStringLiteral("controller_token_id"), QStringLiteral("tok-1"));
    request.insert(QStringLiteral("controller_label"), QStringLiteral("Henrique's phone"));
    request.insert(QStringLiteral("scopes"), QVariantList{QStringLiteral("transport")});
    request.insert(QStringLiteral("expires_at_ms"), 0);
    return request;
}

} // namespace

class TestM70Ui : public QObject {
    Q_OBJECT

private slots:
    void consentDialogDefaultsToTransportOnly();
    void consentDialogVolumeIsOptIn();
    void consentDialogDeny();
    void playerChipShowsControllerAndTakesBack();
};

void TestM70Ui::consentDialogDefaultsToTransportOnly() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QObject* dialog = createPopup(harness, host, QStringLiteral("RemoteConsentDialog"));
    QVERIFY(dialog != nullptr);
    QSignalSpy allowSpy(dialog, SIGNAL(allowRequested(QVariant)));
    QVERIFY(QMetaObject::invokeMethod(dialog, "openFor", Q_ARG(QVariant, QVariant::fromValue(consentRequest()))));
    QTest::qWait(60);

    QQuickItem* content = popupContent(dialog);
    QVERIFY(content != nullptr);
    const QString text = allVisibleText(content);
    QVERIFY2(text.contains(QStringLiteral("Henrique's phone")), qPrintable(text));
    QVERIFY2(text.contains(QStringLiteral("Play, pause, next, previous and seek are always included")), qPrintable(text));

    QQuickItem* volume = findVisualByName(content, QStringLiteral("remoteConsentVolumeToggle"));
    QVERIFY(volume != nullptr);
    QCOMPARE(volume->property("checked").toBool(), false);

    QQuickItem* allow = findVisualByName(content, QStringLiteral("remoteConsentAllow"));
    QVERIFY(allow != nullptr);
    QVERIFY(clickItem(allow));
    QCOMPARE(allowSpy.count(), 1);
    const QStringList scopes = allowSpy.takeFirst().at(0).toStringList();
    QCOMPARE(scopes, QStringList{QStringLiteral("transport")});
}

void TestM70Ui::consentDialogVolumeIsOptIn() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QObject* dialog = createPopup(harness, host, QStringLiteral("RemoteConsentDialog"));
    QVERIFY(dialog != nullptr);
    QSignalSpy allowSpy(dialog, SIGNAL(allowRequested(QVariant)));
    QVERIFY(QMetaObject::invokeMethod(dialog, "openFor", Q_ARG(QVariant, QVariant::fromValue(consentRequest()))));
    QTest::qWait(60);

    QQuickItem* content = popupContent(dialog);
    QVERIFY(content != nullptr);
    QQuickItem* volume = findVisualByName(content, QStringLiteral("remoteConsentVolumeToggle"));
    QVERIFY(volume != nullptr);
    QVERIFY(QMetaObject::invokeMethod(volume, "toggle"));
    QTRY_COMPARE(volume->property("checked").toBool(), true);

    QQuickItem* allow = findVisualByName(content, QStringLiteral("remoteConsentAllow"));
    QVERIFY(clickItem(allow));
    QCOMPARE(allowSpy.count(), 1);
    const QStringList scopes = allowSpy.takeFirst().at(0).toStringList();
    QVERIFY2(scopes.contains(QStringLiteral("transport")) && scopes.contains(QStringLiteral("volume")),
             qPrintable(scopes.join(',')));
}

void TestM70Ui::consentDialogDeny() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QObject* dialog = createPopup(harness, host, QStringLiteral("RemoteConsentDialog"));
    QVERIFY(dialog != nullptr);
    QSignalSpy denySpy(dialog, SIGNAL(denyRequested()));
    QVERIFY(QMetaObject::invokeMethod(dialog, "openFor", Q_ARG(QVariant, QVariant::fromValue(consentRequest()))));
    QTest::qWait(60);

    QQuickItem* content = popupContent(dialog);
    QVERIFY(content != nullptr);
    QQuickItem* deny = findVisualByName(content, QStringLiteral("remoteConsentDeny"));
    QVERIFY(clickItem(deny));
    QCOMPARE(denySpy.count(), 1);
}

void TestM70Ui::playerChipShowsControllerAndTakesBack() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* bar = createItem(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(bar != nullptr);
    bar->setProperty("remoteControlled", true);
    bar->setProperty("remoteControllerLabel", QStringLiteral("Henrique's phone"));
    QTest::qWait(60);

    QQuickItem* chip = findVisualByName(bar, QStringLiteral("playerRemoteChip"));
    QVERIFY(chip != nullptr);
    QVERIFY(chip->isVisible());
    QVERIFY2(allVisibleText(bar).contains(QStringLiteral("Henrique's phone")), qPrintable(allVisibleText(bar)));

    QQuickItem* takeBack = findVisualByName(bar, QStringLiteral("playerRemoteTakeBack"));
    QVERIFY(takeBack != nullptr);
    QVERIFY(clickItem(takeBack));
    QCOMPARE(ctrl.takeBackCalls, 1);
}

QTEST_MAIN(TestM70Ui)
#include "test_m70_ui.moc"
