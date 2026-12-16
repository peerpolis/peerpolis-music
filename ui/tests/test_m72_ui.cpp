// UI Milestone 72 offscreen tests: the Settings screen exposes a searchable
// section index and deep links jump to the matching section. Hermetic: stubs
// only, no daemon and no network.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQmlExpression>
#include <QQuickItem>
#include <QQuickWindow>
#include <QSet>
#include <QtTest/QtTest>

#include <algorithm>
#include <memory>

class SectionForwarder : public QObject {
    Q_OBJECT
public:
    explicit SectionForwarder(QObject* view, QObject* parent = nullptr)
        : QObject(parent), m_view(view) {}

public slots:
    void forward(const QString& sectionId)
    {
        QMetaObject::invokeMethod(m_view, "openSectionForced",
                                  Q_ARG(QVariant, QVariant(sectionId)));
    }

private:
    QObject* m_view = nullptr;
};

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

QQuickItem* createItem(Harness& harness, Host& host, const QString& typeName)
{
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << typeName << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) {
        item->setParentItem(host.window.contentItem());
        item->setSize(QSizeF(1180, 760));
    }
    return item;
}

QQuickItem* findByName(QObject* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    const auto items = root->findChildren<QQuickItem*>();
    for (QQuickItem* item : items) {
        if (item->objectName() == name) return item;
    }
    return nullptr;
}

void collectVisualItems(QQuickItem* root, QList<QQuickItem*>& out)
{
    if (root == nullptr) return;
    out.append(root);
    const auto children = root->childItems();
    for (QQuickItem* child : children) collectVisualItems(child, out);
}

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    QList<QQuickItem*> items;
    collectVisualItems(root, items);
    for (QQuickItem* item : items) {
        if (item->objectName() == name) return item;
    }
    return nullptr;
}

QQuickItem* findNamedItemWithText(QQuickItem* root, const QString& name, const QString& text)
{
    QList<QQuickItem*> items;
    collectVisualItems(root, items);
    for (QQuickItem* item : items) {
        if (item->objectName() == name && item->property("text").toString() == text) return item;
    }
    return nullptr;
}

QPoint windowCenter(QQuickItem* item)
{
    return item->mapToScene(QPointF(item->width() / 2.0, item->height() / 2.0)).toPoint();
}

QStringList warningStrings(const QList<QQmlError>& warnings)
{
    QStringList out;
    for (const QQmlError& error : warnings) out.append(error.toString());
    return out;
}

} // namespace

class TestM72Ui : public QObject {
    Q_OBJECT

private slots:
    void settingsIndexAndDeepLinks();
    void openSectionUpdatesActiveSection();
    void settingsSearchFilters();
    void searchFieldDrivesTheFilter();
    void sidebarSubmenuOnlyWhileSettingsOpen();
    void backToTopButtonAndScrollReset();
    void jumpToScrollsAndStaysAtSectionAfterLayoutSettle();
    void subSidebarClickNavigatesSettingsView();
    void searchResultClickScrollsToMatchedControl();
    void settingsSearchFindsComponentText();
    void rapidSectionClicksKeepLastTarget();
    void desktopIntegrationIsUnderSystem();
    void settingsBodyOrderMatchesSubmenuOrder();
};

void TestM72Ui::settingsIndexAndDeepLinks()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QTest::qWait(100);
    const QVariantList sections = settings->property("settingsSections").toList();
    QCOMPARE(sections.size(), 16);
    const QVariantMap first = sections.first().toMap();
    QVERIFY(!first.value(QStringLiteral("id")).toString().isEmpty());
    QVERIFY(!first.value(QStringLiteral("label")).toString().isEmpty());
    QVERIFY(findByName(settings, QStringLiteral("settingsIndexSearch")) != nullptr);
    QVERIFY(findByName(settings, QStringLiteral("settingsIndexSectionPicker")) != nullptr);
}

void TestM72Ui::openSectionUpdatesActiveSection()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QCOMPARE(settings->property("activeSection").toString(), QStringLiteral("daemon"));

    QVERIFY(QMetaObject::invokeMethod(settings, "openSection",
                                      Q_ARG(QVariant, QVariant(QStringLiteral("scrobbling")))));
    QCOMPARE(settings->property("activeSection").toString(), QStringLiteral("scrobbling"));
    QTRY_COMPARE(settings->property("requestedSection").toString(), QString());
}

void TestM72Ui::settingsSearchFilters()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QCOMPARE(settings->property("filteredSettingsSections").toList().size(), 16);

    settings->setProperty("sectionQuery", QStringLiteral("scrobble"));
    const QVariantList filtered = settings->property("filteredSettingsSections").toList();
    QCOMPARE(filtered.size(), 1);
    QCOMPARE(filtered.first().toMap().value(QStringLiteral("id")).toString(), QStringLiteral("scrobbling"));

    settings->setProperty("sectionQuery", QStringLiteral("not-a-setting"));
    QCOMPARE(settings->property("filteredSettingsSections").toList().size(), 0);

    settings->setProperty("sectionQuery", QString());
    QCOMPARE(settings->property("filteredSettingsSections").toList().size(), 16);
}

void TestM72Ui::searchFieldDrivesTheFilter()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QQuickItem* field = findByName(settings, QStringLiteral("settingsIndexSearch"));
    QVERIFY(field != nullptr);
    field->setProperty("text", QStringLiteral("storage"));
    QTRY_COMPARE(settings->property("sectionQuery").toString(), QStringLiteral("storage"));
    QTRY_COMPARE(settings->property("filteredSettingsSections").toList().size(), 1);
}

void TestM72Ui::sidebarSubmenuOnlyWhileSettingsOpen()
{
    Harness harness;
    Host host;
    QVERIFY(host.ready());
    QQuickItem* sub = createItem(harness, host, QStringLiteral("SettingsSubSidebar"));
    QVERIFY(sub != nullptr);

    QQmlExpression setup(harness.engine.rootContext(), sub,
        "sections = [{ id: 'daemon', category: 'Connection', label: 'Daemon' }, { id: 'desktop', category: 'Desktop', label: 'Desktop Integration' }, { id: 'playback', category: 'Playback', label: 'Playback' }]");
    QVERIFY2(!setup.hasError(), qPrintable(setup.error().toString()));
    setup.evaluate();
    sub->setProperty("activeSection", QStringLiteral("desktop"));
    QTest::qWait(30);

    QObject* rep = sub->findChild<QObject*>(QStringLiteral("settingsSubSidebarSections"));
    QVERIFY(rep != nullptr);
    QCOMPARE(rep->property("count").toInt(), 6); // 3 category headers + 3 sections
    int visibleButtons = 0;
    for (int i = 0; i < rep->property("count").toInt(); ++i) {
        QQuickItem* item = nullptr;
        QMetaObject::invokeMethod(rep, "itemAt", Q_RETURN_ARG(QQuickItem*, item), Q_ARG(int, i));
        if (item != nullptr && item->isVisible() && item->isEnabled()) ++visibleButtons;
    }
    QCOMPARE(visibleButtons, 3);
}

void TestM72Ui::backToTopButtonAndScrollReset()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QQuickItem* button = settings->findChild<QQuickItem*>(QStringLiteral("settingsBackToTopButton"));
    QVERIFY(button != nullptr);
    QQuickItem* content = qvariant_cast<QQuickItem*>(settings->property("contentItem"));
    QVERIFY(content != nullptr);

    content->setProperty("contentY", 600);
    QTest::qWait(40);
    QVERIFY(settings->property("scrollOffset").toReal() > 300);
    QVERIFY(button->isVisible());
    QVERIFY(button->property("y").toReal() > 500);

    // Re-applying the active route must not reset a user who is reading lower.
    QVERIFY(QMetaObject::invokeMethod(settings, "openSection", Q_ARG(QVariant, QVariant(QStringLiteral("scrobbling")))));
    QTest::qWait(80);
    const qreal scrolled = settings->property("scrollOffset").toReal();
    QVERIFY2(scrolled > 1000,
             qPrintable(QStringLiteral("expected scrobbling scroll > 1000, got %1").arg(scrolled)));
    QVERIFY(QMetaObject::invokeMethod(settings, "openSection", Q_ARG(QVariant, QVariant(QStringLiteral("scrobbling")))));
    QTest::qWait(80);
    QCOMPARE(settings->property("scrollOffset").toReal(), scrolled);

    QVERIFY(QMetaObject::invokeMethod(settings, "scrollToTop"));
    QCOMPARE(settings->property("scrollOffset").toReal(), 0.0);
}

void TestM72Ui::jumpToScrollsAndStaysAtSectionAfterLayoutSettle()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QTest::qWait(60);
    QCOMPARE(settings->property("scrollOffset").toReal(), 0.0);

    QVERIFY(QMetaObject::invokeMethod(settings, "openSectionForced",
                                      Q_ARG(QVariant, QVariant(QStringLiteral("scrobbling")))));
    QTest::qWait(100);
    const qreal scrobblingOffset = settings->property("scrollOffset").toReal();
    QVERIFY2(scrobblingOffset > 1000,
             qPrintable(QStringLiteral("expected scrobbling scroll > 1000, got %1").arg(scrobblingOffset)));
    QQuickItem* scrobbling = findByName(settings, QStringLiteral("settingsSection_scrobbling"));
    QVERIFY(scrobbling != nullptr);
    const qreal scrobblingY = scrobbling->mapToItem(settings, QPointF(0, 0)).y();
    QVERIFY2(scrobblingY >= 0 && scrobblingY <= 80,
             qPrintable(QStringLiteral("scrobbling viewport y=%1").arg(scrobblingY)));

    // Jump upward while already scrolled.
    QVERIFY(QMetaObject::invokeMethod(settings, "openSectionForced",
                                      Q_ARG(QVariant, QVariant(QStringLiteral("audiophile")))));
    QTest::qWait(100);
    const qreal audiophileOffset = settings->property("scrollOffset").toReal();
    QVERIFY(audiophileOffset < scrobblingOffset);
    QVERIFY2(audiophileOffset > 200,
             qPrintable(QStringLiteral("expected audiophile scroll > 200, got %1").arg(audiophileOffset)));
    QQuickItem* audiophile = findByName(settings, QStringLiteral("settingsSection_audiophile"));
    QVERIFY(audiophile != nullptr);
    const qreal audiophileY = audiophile->mapToItem(settings, QPointF(0, 0)).y();
    QVERIFY2(audiophileY >= 0 && audiophileY <= 80,
             qPrintable(QStringLiteral("audiophile viewport y=%1").arg(audiophileY)));

    // Jump downward to a bottom section; the offset must clamp to maxY.
    QQuickItem* content = qvariant_cast<QQuickItem*>(settings->property("contentItem"));
    QVERIFY(content != nullptr);
    QVERIFY(QMetaObject::invokeMethod(settings, "openSectionForced",
                                      Q_ARG(QVariant, QVariant(QStringLiteral("desktop")))));
    QTest::qWait(100);
    const qreal maxY = qMax<qreal>(0.0, content->property("contentHeight").toReal()
                                            - content->property("height").toReal());
    const qreal desktopOffset = settings->property("scrollOffset").toReal();
    QVERIFY(desktopOffset > scrobblingOffset);
    QVERIFY2(desktopOffset <= maxY + 1.0,
             qPrintable(QStringLiteral("desktop offset %1 exceeds maxY %2").arg(desktopOffset, maxY)));
    QQuickItem* desktop = findByName(settings, QStringLiteral("settingsSection_desktop"));
    QVERIFY(desktop != nullptr);
    const qreal desktopY = desktop->mapToItem(settings, QPointF(0, 0)).y();
    QVERIFY2(desktopY >= 0 && desktopY <= settings->height(),
             qPrintable(QStringLiteral("desktop viewport y=%1").arg(desktopY)));

    QVERIFY2(harness.warnings.isEmpty(), qPrintable(warningStrings(harness.warnings).join(QStringLiteral("\n"))));
}

void TestM72Ui::subSidebarClickNavigatesSettingsView()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* sub = createItem(harness, host, QStringLiteral("SettingsSubSidebar"));
    QVERIFY(sub != nullptr);
    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    sub->setPosition(QPointF(0, 0));
    sub->setSize(QSizeF(220, 760));
    settings->setPosition(QPointF(220, 0));
    settings->setSize(QSizeF(960, 760));
    sub->setProperty("sections", settings->property("settingsSections"));

    SectionForwarder forwarder(settings);
    QObject::connect(sub, SIGNAL(sectionSelected(QString)), &forwarder, SLOT(forward(QString)));
    QTest::qWait(60);

    QQuickItem* menuFlick = nullptr;
    for (QQuickItem* item : sub->findChildren<QQuickItem*>()) {
        if (item->property("contentY").isValid() && item->property("flickableDirection").isValid()) {
            menuFlick = item;
            break;
        }
    }
    QVERIFY(menuFlick != nullptr);

    auto ensureSidebarButtonVisible = [&](QQuickItem* button) {
        if (button == nullptr || menuFlick == nullptr) return false;
        QQuickItem* canvas = qvariant_cast<QQuickItem*>(menuFlick->property("contentItem"));
        if (canvas == nullptr) canvas = menuFlick;
        const qreal yInContent = button->mapToItem(canvas, QPointF(0, 0)).y();
        const qreal viewHeight = menuFlick->property("height").toReal();
        const qreal contentY = menuFlick->property("contentY").toReal();
        if (yInContent < contentY + 4.0 || yInContent + button->height() > contentY + viewHeight - 4.0) {
            const qreal maxY = qMax<qreal>(0.0, menuFlick->property("contentHeight").toReal() - viewHeight);
            menuFlick->setProperty("contentY", qBound<qreal>(0.0, yInContent - 80.0, maxY));
            QTest::qWait(40);
        }
        const QPointF p = button->mapToItem(sub, QPointF(0, 0));
        return p.y() >= 0 && p.y() + button->height() <= sub->height();
    };

    QQuickItem* scrobblingButton = findNamedItemWithText(sub, QStringLiteral("settingsSubSidebarButton"),
                                                          QStringLiteral("Scrobbling"));
    QVERIFY(scrobblingButton != nullptr);
    QVERIFY(scrobblingButton->isVisible());
    QVERIFY(ensureSidebarButtonVisible(scrobblingButton));
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, windowCenter(scrobblingButton));
    QTest::qWait(100);
    QCOMPARE(settings->property("activeSection").toString(), QStringLiteral("scrobbling"));
    const qreal scrobblingOffset = settings->property("scrollOffset").toReal();
    QVERIFY2(scrobblingOffset > 1000,
             qPrintable(QStringLiteral("expected scrobbling scroll > 1000, got %1").arg(scrobblingOffset)));
    QQuickItem* scrobbling = findByName(settings, QStringLiteral("settingsSection_scrobbling"));
    QVERIFY(scrobbling != nullptr);
    const qreal scrobblingY = scrobbling->mapToItem(settings, QPointF(0, 0)).y();
    QVERIFY2(scrobblingY >= 0 && scrobblingY <= 80,
             qPrintable(QStringLiteral("scrobbling viewport y=%1").arg(scrobblingY)));

    QQuickItem* desktopButton = findNamedItemWithText(sub, QStringLiteral("settingsSubSidebarButton"),
                                                       QStringLiteral("Desktop Integration"));
    QVERIFY(desktopButton != nullptr);
    QVERIFY(ensureSidebarButtonVisible(desktopButton));
    QVERIFY(desktopButton->isVisible());
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, windowCenter(desktopButton));
    QTest::qWait(100);
    QCOMPARE(settings->property("activeSection").toString(), QStringLiteral("desktop"));
    const qreal desktopOffset = settings->property("scrollOffset").toReal();
    QVERIFY(desktopOffset > scrobblingOffset);
    QQuickItem* desktop = findByName(settings, QStringLiteral("settingsSection_desktop"));
    QVERIFY(desktop != nullptr);
    const qreal desktopY = desktop->mapToItem(settings, QPointF(0, 0)).y();
    QVERIFY2(desktopY >= 0 && desktopY <= settings->height(),
             qPrintable(QStringLiteral("desktop viewport y=%1").arg(desktopY)));

    QVERIFY2(harness.warnings.isEmpty(), qPrintable(warningStrings(harness.warnings).join(QStringLiteral("\n"))));
}

void TestM72Ui::searchResultClickScrollsToMatchedControl()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QTest::qWait(60);

    QQuickItem* field = findByName(settings, QStringLiteral("settingsIndexSearch"));
    QVERIFY(field != nullptr);
    field->setProperty("text", QStringLiteral("crossfade"));
    QTRY_COMPARE(settings->property("sectionQuery").toString(), QStringLiteral("crossfade"));
    QVERIFY(QMetaObject::invokeMethod(settings, "updateSettingSearch"));
    QTRY_VERIFY(settings->property("settingSearchResults").toList().size() > 0);

    QQuickItem* resultItem = nullptr;
    QTRY_VERIFY((resultItem = findVisualByName(settings, QStringLiteral("settingsSearchResult"))) != nullptr
                && resultItem->isVisible() && resultItem->width() > 0 && resultItem->height() > 0);
    QTest::qWait(60);
    QTest::mouseClick(&host.window, Qt::LeftButton, Qt::NoModifier, windowCenter(resultItem));
    QTest::qWait(100);

    QCOMPARE(settings->property("activeSection").toString(), QStringLiteral("audiophile"));
    const qreal offset = settings->property("scrollOffset").toReal();
    QVERIFY2(offset > 500,
             qPrintable(QStringLiteral("expected search result scroll > 500, got %1").arg(offset)));
    QQuickItem* crossfadeSlider = findByName(settings, QStringLiteral("settingsAudiophileCrossfadeSlider"));
    QVERIFY(crossfadeSlider != nullptr);
    QQuickItem* audiophile = findByName(settings, QStringLiteral("settingsSection_audiophile"));
    QVERIFY(audiophile != nullptr);
    if (crossfadeSlider->isVisible()) {
        const qreal sliderY = crossfadeSlider->mapToItem(settings, QPointF(0, 0)).y();
        QVERIFY2(sliderY >= 0 && sliderY <= settings->height(),
                 qPrintable(QStringLiteral("crossfade slider viewport y=%1").arg(sliderY)));
    } else {
        const qreal audiophileY = audiophile->mapToItem(settings, QPointF(0, 0)).y();
        QVERIFY2(audiophileY >= 0 && audiophileY <= settings->height(),
                 qPrintable(QStringLiteral("audiophile viewport y=%1").arg(audiophileY)));
    }

    QVERIFY2(harness.warnings.isEmpty(), qPrintable(warningStrings(harness.warnings).join(QStringLiteral("\n"))));
}

void TestM72Ui::rapidSectionClicksKeepLastTarget()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QVERIFY(QMetaObject::invokeMethod(settings, "openSection", Q_ARG(QVariant, QVariant(QStringLiteral("scrobbling")))));
    QVERIFY(QMetaObject::invokeMethod(settings, "openSection", Q_ARG(QVariant, QVariant(QStringLiteral("daemon")))));
    QTest::qWait(80);
    QCOMPARE(settings->property("activeSection").toString(), QStringLiteral("daemon"));
    // The queued jump for "scrobbling" must not win after the second click.
    QQuickItem* content = qvariant_cast<QQuickItem*>(settings->property("contentItem"));
    QVERIFY(content != nullptr);
    QVERIFY(content->property("contentY").toReal() < 500);
}

void TestM72Ui::desktopIntegrationIsUnderSystem()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    const QVariantList sections = settings->property("settingsSections").toList();
    bool found = false;
    for (const QVariant& value : sections) {
        const QVariantMap section = value.toMap();
        if (section.value(QStringLiteral("id")).toString() == QStringLiteral("desktop")) {
            QCOMPARE(section.value(QStringLiteral("category")).toString(), QStringLiteral("System"));
            found = true;
        }
    }
    QVERIFY(found);
}

void TestM72Ui::settingsBodyOrderMatchesSubmenuOrder()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    QTRY_VERIFY(settings->height() > 0);
    QTest::qWait(80);

    QStringList expected;
    const QVariantList sections = settings->property("settingsSections").toList();
    for (const QVariant& value : sections) {
        expected.append(value.toMap().value(QStringLiteral("id")).toString());
    }
    QCOMPARE(expected.size(), 16);

    QList<QQuickItem*> items;
    collectVisualItems(settings, items);
    QList<QPair<QString, qreal>> measured;
    for (QQuickItem* item : items) {
        const QString name = item->objectName();
        if (!name.startsWith(QStringLiteral("settingsSection_"))) continue;
        const QString id = name.mid(QStringLiteral("settingsSection_").length());
        measured.append({id, item->mapToItem(settings, QPointF(0, 0)).y()});
    }
    QCOMPARE(measured.size(), expected.size());

    QSet<QString> seen;
    for (const auto& entry : measured) {
        QVERIFY2(!seen.contains(entry.first),
                 qPrintable(QStringLiteral("duplicate settingsSection_ anchor for %1").arg(entry.first)));
        seen.insert(entry.first);
    }

    std::sort(measured.begin(), measured.end(),
              [](const QPair<QString, qreal>& a, const QPair<QString, qreal>& b) {
                  return a.second < b.second;
              });
    QStringList actual;
    for (const auto& entry : measured) actual.append(entry.first);
    QVERIFY2(actual == expected,
             qPrintable(QStringLiteral("body order [%1] != submenu order [%2]")
                            .arg(actual.join(QStringLiteral(", ")), expected.join(QStringLiteral(", ")))));
}

void TestM72Ui::settingsSearchFindsComponentText()
{
    StubCoreBridge bridge;
    StubAudioController audio;
    Harness harness;
    harness.expose(&bridge, &audio);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* settings = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(settings != nullptr);
    settings->setProperty("sectionQuery", QStringLiteral("crossfade"));
    QVERIFY(QMetaObject::invokeMethod(settings, "updateSettingSearch"));
    QTRY_VERIFY(settings->property("settingSearchResults").toList().size() > 0);
    const QVariantList hits = settings->property("settingSearchResults").toList();
    bool found = false;
    for (const QVariant& hit : hits) {
        const QVariantMap m = hit.toMap();
        if (m.value(QStringLiteral("section")).toString() == QStringLiteral("audiophile")) found = true;
    }
    QVERIFY2(found, "component-text search should find the audiophile crossfade label");
}

QTEST_MAIN(TestM72Ui)
#include "test_m72_ui.moc"
