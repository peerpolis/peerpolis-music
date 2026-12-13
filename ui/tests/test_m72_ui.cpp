// UI Milestone 72 offscreen tests: the Settings screen exposes a searchable
// section index and deep links jump to the matching section. Hermetic: stubs
// only, no daemon and no network.

#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QQmlExpression>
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
    void settingsSearchFindsComponentText();
    void rapidSectionClicksKeepLastTarget();
    void desktopIntegrationIsUnderSystem();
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
    QTest::qWait(40);
    const qreal scrolled = settings->property("scrollOffset").toReal();
    QVERIFY(QMetaObject::invokeMethod(settings, "openSection", Q_ARG(QVariant, QVariant(QStringLiteral("scrobbling")))));
    QTest::qWait(40);
    QCOMPARE(settings->property("scrollOffset").toReal(), scrolled);

    QVERIFY(QMetaObject::invokeMethod(settings, "scrollToTop"));
    QCOMPARE(settings->property("scrollOffset").toReal(), 0.0);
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
