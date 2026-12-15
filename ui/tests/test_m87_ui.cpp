// UI Milestone 87 offscreen tests: the bundled Material Symbols Rounded font
// is registered through the module qrc, the frozen codepoint map resolves,
// and the map and the font binary can never drift apart silently.
#include "test_keyboard_harness.h"

#include <QFile>
#include <QFont>
#include <QFontDatabase>
#include <QQmlComponent>
#include <QQuickItem>
#include <QRawFont>
#include <QtTest/QtTest>
#include <memory>

class TestM87Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }
    void fontReadyAndFamilyExposed();
    void mapAndFontStayInLockstep();
    void iconRendersGlyphAndFallsBackToName();
};

void TestM87Ui::fontReadyAndFamilyExposed()
{
    m16::Harness harness;

    // Touching the singleton instantiates its FontLoader; a missing qrc
    // entry or an unreadable font leaves `ready` false and fails here.
    QObject* iconFont = harness.singleton(QStringLiteral("IconFont"));
    QVERIFY2(iconFont != nullptr, "IconFont singleton missing from the module");
    QTRY_COMPARE(iconFont->property("ready").toBool(), true);
    const QString family = iconFont->property("family").toString();
    QVERIFY2(!family.isEmpty(), "FontLoader ready but family name is empty");
    QVERIFY(QFontDatabase::families().contains(family));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM87Ui::mapAndFontStayInLockstep()
{
    m16::Harness harness;
    QObject* iconFont = harness.singleton(QStringLiteral("IconFont"));
    QVERIFY(iconFont != nullptr);
    QTRY_COMPARE(iconFont->property("ready").toBool(), true);

    QObject* codepoints = harness.singleton(QStringLiteral("MaterialCodepoints"));
    QVERIFY(codepoints != nullptr);
    const QVariantMap map = codepoints->property("map").toMap();
    QVERIFY2(map.size() >= 40, qPrintable(QStringLiteral("map entries: %1").arg(map.size())));

    // The bundled font is a subset generated from this map
    // (scripts/regen-icon-font.sh). A name without a glyph means someone
    // edited the map without regenerating the font.
    QFile fontFile(QStringLiteral(":/qt/qml/PeerPolis/Music/ui/qml/theme/fonts/MaterialSymbolsRounded.ttf"));
    QVERIFY2(fontFile.open(QIODevice::ReadOnly),
             qPrintable(QStringLiteral("bundled font missing from the module qrc: %1").arg(fontFile.errorString())));
    QRawFont raw(fontFile.readAll(), 20.0);
    QVERIFY(raw.isValid());
    QStringList missing;
    for (auto it = map.constBegin(); it != map.constEnd(); ++it) {
        const QString glyph = it.value().toString();
        const QVector<quint32> indexes = raw.glyphIndexesForString(glyph);
        if (indexes.isEmpty() || indexes.first() == 0) {
            missing.append(QStringLiteral("%1 (U+%2)")
                               .arg(it.key(),
                                    QString::number(glyph.isEmpty() ? 0 : glyph.at(0).unicode(), 16)));
        }
    }
    QVERIFY2(missing.isEmpty(),
             qPrintable(QStringLiteral("mapped names without a bundled glyph (regenerate the font "
                                       "via scripts/regen-icon-font.sh):\n%1")
                            .arg(missing.join(QStringLiteral("\n")))));

    m16::verifyNoWarnings(harness.warnings);
}

void TestM87Ui::iconRendersGlyphAndFallsBackToName()
{
    m16::Harness harness;
    QObject* iconFont = harness.singleton(QStringLiteral("IconFont"));
    QVERIFY(iconFont != nullptr);
    QTRY_COMPARE(iconFont->property("ready").toBool(), true);
    QObject* codepoints = harness.singleton(QStringLiteral("MaterialCodepoints"));
    QVERIFY(codepoints != nullptr);
    const QVariantMap map = codepoints->property("map").toMap();

    auto component = harness.comp(QStringLiteral("Icon"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));

    // A known name renders the mapped codepoint glyph, never the name.
    std::unique_ptr<QQuickItem> icon(
        qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext())));
    QVERIFY(icon != nullptr);
    icon->setProperty("name", QStringLiteral("play_arrow"));
    icon->setProperty("size", 20);
    QTest::qWait(30);
    QCOMPARE(icon->property("text").toString(), map.value(QStringLiteral("play_arrow")).toString());

    // Unknown name: the readable name string renders (honest fallback) and
    // IconFont records it once so the warning never floods the log.
    icon->setProperty("name", QStringLiteral("not_a_real_icon"));
    QTest::qWait(30);
    QCOMPARE(icon->property("text").toString(), QStringLiteral("not_a_real_icon"));
    const QVariantMap warned = iconFont->property("warnedNames").toMap();
    QVERIFY2(warned.contains(QStringLiteral("not_a_real_icon")),
             "unknown icon name must be reported once via IconFont.warnOnce");
}

QTEST_MAIN(TestM87Ui)
#include "test_m87_ui.moc"
