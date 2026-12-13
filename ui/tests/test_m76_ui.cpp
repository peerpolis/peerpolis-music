// UI Milestone 76 offscreen tests: icon-only actions carry a hover hint, the
// hint also appears for keyboard focus, and the inventory has no uncovered
// glyph controls.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QDirIterator>
#include <QFile>
#include <QQuickItem>
#include <QQuickWindow>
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

    void expose(QObject* bridge, QObject* audio)
    {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), audio);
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


bool isGlyphText(const QString& text)
{
    const QString t = text.trimmed();
    if (t.isEmpty()) return false;
    if (t.size() > 3) return false;
    for (const QChar c : t) {
        if (c.isLetterOrNumber()) return false;
    }
    return true;
}

} // namespace

class TestM76Ui : public QObject {
    Q_OBJECT

private slots:
    void hintCoverageInventory();
    void hoverHintsOnIconActions();
    void mouseOverShowsHintWithoutPress();
    void focusShowsTheSameHint();
};

void TestM76Ui::hintCoverageInventory()
{
    const QString root = QStringLiteral(QT_TESTCASE_SOURCEDIR "/../qml");
    QStringList failures;
    QDirIterator it(root, {QStringLiteral("*.qml")}, QDir::Files, QDirIterator::Subdirectories);
    while (it.hasNext()) {
        const QString path = it.next();
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) continue;
        const QString source = QString::fromUtf8(file.readAll());
        for (const QString& type : {QStringLiteral("Button"), QStringLiteral("ToolButton"), QStringLiteral("ItemDelegate")}) {
            int from = 0;
            while ((from = source.indexOf(type + QStringLiteral(" {"), from)) >= 0) {
                const int open = source.indexOf(QLatin1Char('{'), from);
                int depth = 0;
                int end = open;
                for (; end < source.size(); ++end) {
                    if (source.at(end) == QLatin1Char('{')) ++depth;
                    else if (source.at(end) == QLatin1Char('}')) {
                        --depth;
                        if (depth == 0) break;
                    }
                }
                const QString block = source.mid(open, end - open + 1);
                from = end + 1;
                const QRegularExpression textRe(QStringLiteral("text:\\s*\\\"([^\\\"]*)\\\""));
                const auto match = textRe.match(block);
                if (!match.hasMatch() || !isGlyphText(match.captured(1))) continue;
                if (block.contains(QStringLiteral("HoverToolTip"))) continue;
                const QRegularExpression nameRe(QStringLiteral("objectName:\\s*\\\"([^\\\"]+)\\\""));
                const auto name = nameRe.match(block);
                failures.append(QStringLiteral("%1: %2 glyph action without HoverToolTip")
                                    .arg(QFileInfo(path).fileName(),
                                         name.hasMatch() ? name.captured(1) : QStringLiteral("<unnamed>")));
            }
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM76Ui::hoverHintsOnIconActions()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    auto component = harness.comp(QStringLiteral("NowPlayingSheet"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> sheet(component->create(harness.engine.rootContext()));
    QVERIFY(sheet != nullptr);
    QQuickItem* close = sheet->findChild<QQuickItem*>(QStringLiteral("sheetCloseButton"));
    QVERIFY(close != nullptr);
    QQuickItem* tip = close->findChild<QQuickItem*>(QStringLiteral("hoverToolTip"));
    QVERIFY(tip != nullptr);
    QVERIFY(!tip->property("text").toString().trimmed().isEmpty());
}

void TestM76Ui::mouseOverShowsHintWithoutPress()
{
    Harness harness;
    Host host;
    QVERIFY(host.ready());

    QQmlComponent component(&harness.engine);
    component.setData(
        "import QtQuick\n"
        "import QtQuick.Controls\n"
        "import PeerPolis.Music\n"
        "Button { objectName: 'm76HoverTarget'; text: 'Hover'; width: 140; height: 40\n"
        "  HoverToolTip { text: 'Hover hint body'; delay: 10 } }",
        QUrl());
    QVERIFY2(component.status() == QQmlComponent::Ready, qPrintable(component.errorString()));
    std::unique_ptr<QQuickItem> button(qobject_cast<QQuickItem*>(component.create(harness.engine.rootContext())));
    QVERIFY(button != nullptr);
    button->setParentItem(host.window.contentItem());
    button->setPosition(QPointF(20, 20));
    button->setSize(QSizeF(140, 40));
    QQuickItem* tip = button->findChild<QQuickItem*>(QStringLiteral("hoverToolTip"));
    QVERIFY(tip != nullptr);

    QTest::mouseMove(&host.window, QPoint(90, 40));
    QTRY_VERIFY(tip->property("tooltipShown").toBool());
    QTest::mouseMove(&host.window, QPoint(400, 300));
    QTRY_VERIFY(!tip->property("tooltipShown").toBool());
}

void TestM76Ui::focusShowsTheSameHint()
{
    Harness harness;
    Host host;
    QVERIFY(host.ready());
    host.window.requestActivate();
    QVERIFY(QTest::qWaitForWindowActive(&host.window));

    QQmlComponent component(&harness.engine);
    component.setData(
        "import QtQuick\n"
        "import QtQuick.Controls\n"
        "import PeerPolis.Music\n"
        "Button { objectName: 'm76FocusTarget'; text: 'Target'; width: 120; height: 40\n"
        "  HoverToolTip { text: 'Focused hint body' } }",
        QUrl());
    QVERIFY2(component.status() == QQmlComponent::Ready, qPrintable(component.errorString()));
    std::unique_ptr<QQuickItem> button(qobject_cast<QQuickItem*>(component.create(harness.engine.rootContext())));
    QVERIFY(button != nullptr);
    button->setParentItem(host.window.contentItem());
    button->setSize(QSizeF(120, 40));
    button->forceActiveFocus();
    QQuickItem* tip = button->findChild<QQuickItem*>(QStringLiteral("hoverToolTip"));
    QVERIFY(tip != nullptr);
    QTRY_VERIFY(tip->property("tooltipShown").toBool());
    button->setFocus(false);
    host.window.contentItem()->forceActiveFocus();
    QTRY_VERIFY(!tip->property("tooltipShown").toBool());
}

QTEST_MAIN(TestM76Ui)
#include "test_m76_ui.moc"
