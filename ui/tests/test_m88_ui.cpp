// UI Milestone 88 offscreen tests: subtle read-only temporary preview indicator
// on PlayerBar, no new interactive controls, no raw pictograms.
#include "test_keyboard_harness.h"

#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

namespace {

QQuickItem* findByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    for (QQuickItem* child : root->childItems()) {
        if (QQuickItem* hit = findByName(child, name)) return hit;
    }
    return nullptr;
}

QObject* accessibleAttached(QQuickItem* item)
{
    if (item == nullptr) return nullptr;
    for (QObject* child : item->children()) {
        if (QString::fromLatin1(child->metaObject()->className())
                .contains(QStringLiteral("AccessibleAttached"))) {
            return child;
        }
    }
    return nullptr;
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

} // namespace

class TestM88Ui : public QObject {
    Q_OBJECT

private slots:
    void temporaryPreviewIndicatorIsReadOnlyAndTruthful();
};

void TestM88Ui::temporaryPreviewIndicatorIsReadOnlyAndTruthful()
{
    m16::Harness harness;
    StubCoreBridge bridge;
    StubAudioController ctrl;
    harness.expose(&bridge, &ctrl);
    Host host;
    auto component = harness.comp(QStringLiteral("PlayerBar"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QQuickItem> bar(qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(bar != nullptr);
    bar->setParentItem(host.window.contentItem());
    bar->setSize(QSizeF(1280, 220));
    QVERIFY(host.ready());
    QTest::qWait(30);

    QQuickItem* label = findByName(bar.get(), QStringLiteral("playerTemporaryPreviewLabel"));
    QVERIFY(label != nullptr);
    QVERIFY(!label->isVisible());

    ctrl.temporaryPreview = true;
    ctrl.temporaryPreviewReason = QStringLiteral("slow_album_download");
    emit ctrl.propertyChanged();
    QTest::qWait(30);

    QVERIFY(label->isVisible());
    QCOMPARE(label->property("text").toString(),
             QStringLiteral("Temporary YouTube preview — album download continues"));
    // Strictly read-only text: no clickable/actionable control is introduced.
    QVERIFY(!label->inherits("QQuickAbstractButton"));
    QObject* accessible = accessibleAttached(label);
    QVERIFY(accessible != nullptr);
    QCOMPARE(accessible->property("role").toInt(), static_cast<int>(QAccessible::StaticText));
    QCOMPARE(accessible->property("name").toString(),
             QStringLiteral("Temporary YouTube preview — album download continues"));

    ctrl.temporaryPreview = false;
    ctrl.temporaryPreviewReason.clear();
    emit ctrl.propertyChanged();
    QTest::qWait(30);
    QVERIFY(!label->isVisible());

    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM88Ui)
#include "test_m88_ui.moc"
