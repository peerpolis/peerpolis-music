// UI Milestone 24 offscreen tests: hint inventory, Settings help coverage,
// tooltip behavior and accessibility names for glyph-only controls.
#include "stub_core_bridge.h"

#include <QDir>
#include <QDirIterator>
#include <QFile>
#include <QGuiApplication>
#include <QAccessible>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQmlExpression>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QRegularExpression>
#include <QSignalSpy>
#include <QTextStream>
#include <QtTest/QtTest>

#include <memory>

namespace {

void collectItems(QQuickItem* root, QList<QQuickItem*>& out) {
    if (root == nullptr) return;
    out.append(root);
    for (QQuickItem* child : root->childItems()) collectItems(child, out);
}

QList<QQuickItem*> allItems(QQuickItem* root) {
    QList<QQuickItem*> out;
    collectItems(root, out);
    return out;
}

QQuickItem* findItem(QQuickItem* root, const QString& name) {
    if (root == nullptr) return nullptr;
    for (QQuickItem* item : allItems(root)) {
        if (item->objectName() == name) return item;
    }
    return nullptr;
}

QObject* accessibleAttached(QQuickItem* item) {
    if (item == nullptr) return nullptr;
    for (QObject* child : item->children()) {
        if (QString::fromLatin1(child->metaObject()->className())
                .contains(QStringLiteral("AccessibleAttached"))) {
            return child;
        }
    }
    return nullptr;
}

QString accessibleName(QQuickItem* item) {
    QObject* attached = accessibleAttached(item);
    if (attached != nullptr) {
        const QString name = attached->property("name").toString();
        if (!name.isEmpty()) return name;
        auto* labelled = attached->property("labelledBy").value<QQuickItem*>();
        if (labelled != nullptr) {
            const QString text = labelled->property("text").toString();
            if (!text.isEmpty()) return text;
        }
    }
    const QString fallback = item->property("accessibleName").toString();
    if (!fallback.isEmpty()) return fallback;
    if (QAccessibleInterface* iface = QAccessible::queryAccessibleInterface(item)) {
        return iface->text(QAccessible::Name);
    }
    return {};
}

QString accessibleDescription(QQuickItem* item) {
    QObject* attached = accessibleAttached(item);
    if (attached != nullptr) return attached->property("description").toString();
    if (QAccessibleInterface* iface = QAccessible::queryAccessibleInterface(item)) {
        return iface->text(QAccessible::Description);
    }
    return {};
}

bool isGlyphLike(const QString& raw) {
    const QString text = raw.trimmed();
    if (text.isEmpty()) return true;
    if (text == QStringLiteral("S") || text == QStringLiteral("L")
        || text == QStringLiteral("Q") || text == QStringLiteral("EQ")) {
        return true;
    }
    int lettersOrDigits = 0;
    for (const QChar c : text) {
        if (c.isLetterOrNumber()) ++lettersOrDigits;
    }
    return lettersOrDigits == 0;
}

bool isButtonLike(const QObject* object) {
    return object->inherits("QQuickButton") || object->inherits("QQuickToolButton")
        || object->inherits("QQuickRoundButton") || object->inherits("QQuickDelayButton");
}

bool isSettingControl(const QObject* object) {
    return object->inherits("QQuickAbstractButton") || object->inherits("QQuickTextField")
        || object->inherits("QQuickTextArea") || object->inherits("QQuickComboBox")
        || object->inherits("QQuickSpinBox") || object->inherits("QQuickSlider");
}

void verifyNoWarnings(const QList<QQmlError>& warnings) {
    QStringList strings;
    for (const QQmlError& error : warnings) strings.append(error.toString());
    QVERIFY2(warnings.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

class Harness {
public:
    Harness() {
        QObject::connect(&engine, &QQmlEngine::warnings, &engine,
                         [this](const QList<QQmlError>& errors) { warnings.append(errors); });
    }
    void expose(QObject* bridge, QObject* ctrl) {
        engine.rootContext()->setContextProperty(QStringLiteral("coreBridge"), bridge);
        engine.rootContext()->setContextProperty(QStringLiteral("audioController"), ctrl);
    }
    std::unique_ptr<QQmlComponent> comp(const QString& name) {
        auto c = std::make_unique<QQmlComponent>(&engine);
        c->loadFromModule(QStringLiteral("PeerPolis.Music"), name);
        return c;
    }
    QObject* singleton(const QString& typeName) {
        return engine.singletonInstance<QObject*>(QStringLiteral("PeerPolis.Music"), typeName);
    }
    QVariant call0(const QString& typeName, const QString& method) {
        QObject* target = singleton(typeName);
        if (!target) return {};
        QVariant result;
        QMetaObject::invokeMethod(target, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, result));
        return result;
    }
    QVariant call(const QString& typeName, const QString& method, const QVariant& argument) {
        QObject* target = singleton(typeName);
        if (!target) return {};
        QVariant result;
        QMetaObject::invokeMethod(target, method.toUtf8().constData(), Q_RETURN_ARG(QVariant, result),
                                  Q_ARG(QVariant, argument));
        return result;
    }
    QQmlApplicationEngine engine;
    QList<QQmlError> warnings;
};

class Host {
public:
    Host(int w = 960, int h = 720) {
        window.resize(w, h);
        window.show();
    }
    bool ready() { return QTest::qWaitForWindowExposed(&window); }
    void attach(QQuickItem* item, int w = 0, int h = 0) {
        item->setParentItem(window.contentItem());
        item->setSize(QSizeF(w > 0 ? w : window.width(), h > 0 ? h : window.height()));
    }
    QQuickWindow window;
};

QQuickItem* createItem(Harness& harness, Host& host, const QString& name,
                       int width = 0, int height = 0) {
    auto component = harness.comp(name);
    if (component->status() != QQmlComponent::Ready) {
        qWarning() << name << component->errorString();
        return nullptr;
    }
    auto* item = qobject_cast<QQuickItem*>(component->create(harness.engine.rootContext()));
    if (item != nullptr) host.attach(item, width, height);
    return item;
}

QStringList settingsHelpKeys(Harness& harness) {
    const QVariantList values = harness.call0(QStringLiteral("SettingsHelp"),
                                              QStringLiteral("keys")).toList();
    QStringList out;
    for (const QVariant& value : values) out.append(value.toString());
    out.sort();
    return out;
}

QStringList captionKeys(QQuickItem* view) {
    QStringList out;
    for (QQuickItem* item : allItems(view)) {
        const QString name = item->objectName();
        if (name != QStringLiteral("settingsHelpText")
            && name != QStringLiteral("settingsHelpMissing")) {
            continue;
        }
        out.append(item->property("helpKey").toString());
    }
    out.removeAll(QString());
    out.sort();
    return out;
}

} // namespace

class TestM24Ui : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void hoverTooltipIsMouseOnly();
    void hintRegistryEntriesResolve();
    void missingSettingsKeyFallsBack();
    void settingsCatalogHasNoOrphans();
    void settingsControlsHaveHelpAndNames();
    void settingsHelpWrapsOnNarrow();
    void glyphControlsHaveTooltipsAndNames();
    void tooltipLimitsAndShortcuts();
    void rowNamesAndRoles();
    void noRawTooltipUsage();
    void allComponentsLoad();
    void homeDiscoverControlsPersistPreferences();
};

void TestM24Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM24Ui::hoverTooltipIsMouseOnly() {
    Harness harness;
    auto component = harness.comp(QStringLiteral("HoverToolTip"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> object(component->create(harness.engine.rootContext()));
    QVERIFY(object != nullptr);
    QCOMPARE(object->objectName(), QStringLiteral("hoverToolTip"));
    QObject* handler = object->findChild<QObject*>(QStringLiteral("hoverHandler"));
    QVERIFY2(handler != nullptr, "hoverHandler missing");
    const int devices = handler->property("acceptedDevices").toInt();
    QVERIFY2((devices & 0x02) == 0, "touch devices must not trigger hover hints");
    QVERIFY2(devices != 0, "mouse hover must remain enabled");

    object->setProperty("text", QStringLiteral("A long tooltip body that must clamp to the configured width."));
    object->setProperty("shortcut", QStringLiteral("Ctrl + L"));
    object->setProperty("maxWidth", 120);
    QTest::qWait(10);
    QVERIFY(object->property("contentWidth").toInt() <= 120);
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::hintRegistryEntriesResolve() {
    Harness harness;
    const QVariantList names = harness.call0(QStringLiteral("HintRegistry"),
                                            QStringLiteral("keys")).toList();
    QVERIFY2(names.size() >= 200, qPrintable(QStringLiteral("registry entries: %1").arg(names.size())));
    QStringList failures;
    for (const QVariant& value : names) {
        const QString name = value.toString();
        const QVariantMap entry = harness.call(QStringLiteral("HintRegistry"),
                                               QStringLiteral("entry"), name).toMap();
        if (entry.isEmpty()) {
            failures.append(QStringLiteral("%1: missing entry").arg(name));
            continue;
        }
        if (entry.value(QStringLiteral("screen")).toString().isEmpty()) {
            failures.append(QStringLiteral("%1: screen missing").arg(name));
        }
        const QString helpKey = entry.value(QStringLiteral("helpKey")).toString();
        if (!helpKey.isEmpty()
            && !harness.call(QStringLiteral("SettingsHelp"), QStringLiteral("has"), helpKey).toBool()) {
            failures.append(QStringLiteral("%1: unknown helpKey %2").arg(name, helpKey));
        }
        const QString shortcutId = entry.value(QStringLiteral("shortcutId")).toString();
        if (!shortcutId.isEmpty()) {
            const QVariantMap shortcut = harness.call(QStringLiteral("Shortcuts"),
                                                      QStringLiteral("entry"), shortcutId).toMap();
            if (shortcut.isEmpty()) {
                failures.append(QStringLiteral("%1: unknown shortcut %2").arg(name, shortcutId));
            }
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24Ui::missingSettingsKeyFallsBack() {
    Harness harness;
    Host host;
    QVERIFY(host.ready());
    QQuickItem* help = createItem(harness, host, QStringLiteral("HelpText"), 400, 80);
    QVERIFY(help != nullptr);
    help->setProperty("helpKey", QStringLiteral("test.missing"));
    QTest::qWait(10);
    QCOMPARE(help->objectName(), QStringLiteral("settingsHelpMissing"));
    QVERIFY(help->isVisible());
    QVERIFY(!help->property("description").toString().isEmpty());
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::settingsCatalogHasNoOrphans() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* view = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(view != nullptr);
    QTest::qWait(80);

    const QStringList catalog = settingsHelpKeys(harness);
    // UI M72/M78 settings controls, UI M70 remote_control.*, UI M84 playback.pause_on_mute,
    // UI M69 migration.actions, UI M79 scrobbling authorization actions.
    QCOMPARE(catalog.size(), 156);
    const QStringList captions = captionKeys(view);
    for (const QString& key : catalog) {
        QVERIFY2(captions.contains(key), qPrintable(QStringLiteral("HelpText missing for %1").arg(key)));
    }
    for (const QString& key : captions) {
        QVERIFY2(catalog.contains(key), qPrintable(QStringLiteral("orphan HelpText %1").arg(key)));
    }
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::settingsControlsHaveHelpAndNames() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* view = createItem(harness, host, QStringLiteral("SettingsView"));
    QVERIFY(view != nullptr);
    QTest::qWait(80);

    const QList<QQuickItem*> items = allItems(view);
    int checked = 0;
    QStringList failures;
    for (QQuickItem* item : items) {
        if (!isSettingControl(item)) continue;
        auto* parentItem = qobject_cast<QQuickItem*>(item->parent());
        if (parentItem != nullptr
            && (parentItem->inherits("QQuickSpinBox") || parentItem->inherits("QQuickComboBox"))) {
            continue;
        }
        const QString name = item->objectName();
        if (name.isEmpty()) {
            failures.append(QStringLiteral("control without objectName: %1")
                                .arg(QString::fromLatin1(item->metaObject()->className())));
            continue;
        }
        if (name.contains(QStringLiteral("StorageApplyConfirm"))) continue;
        const QString helpKey = item->property("helpKey").toString();
        if (helpKey.isEmpty()) {
            failures.append(QStringLiteral("%1: helpKey missing").arg(name));
            continue;
        }
        if (!harness.call(QStringLiteral("SettingsHelp"), QStringLiteral("has"),
                          helpKey).toBool()) {
            failures.append(QStringLiteral("%1: unknown helpKey %2").arg(name, helpKey));
        }
        const QString resolved = accessibleName(item).isEmpty()
            ? item->property("text").toString() : accessibleName(item);
        if (resolved.trimmed().isEmpty()) {
            failures.append(QStringLiteral("%1: name missing").arg(name));
        }
        const QString description = accessibleDescription(item);
        if (description.isEmpty()) {
            failures.append(QStringLiteral("%1: description missing (helpKey=%2)").arg(name, helpKey));
        }
        ++checked;
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
    QVERIFY2(checked >= 90, qPrintable(QStringLiteral("only %1 settings controls checked").arg(checked)));

    for (QQuickItem* item : items) {
        if (item->objectName() == QStringLiteral("settingsHelpMissing")) {
            QFAIL("missing SettingsHelp key rendered in the real Settings tree");
        }
    }
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::settingsHelpWrapsOnNarrow() {
    Harness harness;
    Host host(360, 640);
    QVERIFY(host.ready());
    QQuickItem* help = createItem(harness, host, QStringLiteral("HelpText"), 340, 100);
    QVERIFY(help != nullptr);
    help->setProperty("helpKey", QStringLiteral("playback.warm_on_album_view"));
    QTest::qWait(20);
    QQuickItem* description = findItem(help, QStringLiteral("settingsHelpDescription"));
    QVERIFY(description != nullptr);
    QCOMPARE(description->property("maximumLineCount").toInt(), 4);
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::glyphControlsHaveTooltipsAndNames() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    const QStringList surfaces = {
        QStringLiteral("PlayerBar"), QStringLiteral("TopBar"), QStringLiteral("Sidebar"),
        QStringLiteral("QueuePanel"), QStringLiteral("SourcesPanel"), QStringLiteral("TrackRow"),
        QStringLiteral("MediaCard"), QStringLiteral("HomeView"), QStringLiteral("SearchView"),
        QStringLiteral("AlbumView"), QStringLiteral("ArtistView"), QStringLiteral("LibraryView"),
        QStringLiteral("TransfersView"), QStringLiteral("MusicTasteView"),
        QStringLiteral("GroupsView"), QStringLiteral("PartyView"), QStringLiteral("ChannelsView"),
        QStringLiteral("AddonsView"), QStringLiteral("DiagnosticsView"), QStringLiteral("DebugView"),
        QStringLiteral("PartyBanner"), QStringLiteral("OfflineDownloadProgress"),
        QStringLiteral("WarmupStatePill"),
    };
    QStringList failures;
    for (const QString& surface : surfaces) {
        QQuickItem* view = createItem(harness, host, surface);
        if (view == nullptr) {
            failures.append(QStringLiteral("%1: failed to load").arg(surface));
            continue;
        }
        QTest::qWait(25);
        for (QQuickItem* item : allItems(view)) {
            if (!isButtonLike(item)) continue;
            const QString text = item->property("text").toString();
            if (!isGlyphLike(text)) continue;
            const QString name = item->objectName();
            if (name.isEmpty()) {
                failures.append(QStringLiteral("%1: glyph control without objectName").arg(surface));
                continue;
            }
            QQuickItem* tip = item->findChild<QQuickItem*>(QStringLiteral("hoverToolTip"));
            if (tip == nullptr || tip->property("text").toString().trimmed().isEmpty()) {
                failures.append(QStringLiteral("%1: %2 has no tooltip").arg(surface, name));
            }
            const QString accessible = accessibleName(item);
            if (accessible.trimmed().isEmpty() || isGlyphLike(accessible)) {
                failures.append(QStringLiteral("%1: %2 has no usable accessible name").arg(surface, name));
            }
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::tooltipLimitsAndShortcuts() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());
    QQuickItem* player = createItem(harness, host, QStringLiteral("PlayerBar"));
    QVERIFY(player != nullptr);
    QTest::qWait(40);

    struct Expected { const char* control; const char* id; };
    const Expected expected[] = {
        {"playerPrevButton", "prevTrack"},
        {"playerPlayPauseButton", "playPause"},
        {"playerNextButton", "nextTrack"},
        {"playerMuteButton", "mute"},
        {"playerEqButton", "openEqualizer"},
    };
    for (const Expected& e : expected) {
        QQuickItem* control = findItem(player, QString::fromLatin1(e.control));
        QVERIFY2(control != nullptr, e.control);
        QQuickItem* tip = control->findChild<QQuickItem*>(QStringLiteral("hoverToolTip"));
        QVERIFY2(tip != nullptr, qPrintable(QStringLiteral("%1 tooltip missing").arg(e.control)));
        const QString expectedCap = harness.call(QStringLiteral("Shortcuts"), QStringLiteral("label"),
                                                QString::fromLatin1(e.id)).toString();
        QCOMPARE(tip->property("shortcut").toString(), expectedCap);
        const QString body = tip->property("text").toString();
        QVERIFY2(body.length() <= 80, qPrintable(QStringLiteral("%1 tooltip too long").arg(e.control)));
        QVERIFY2(!body.trimmed().endsWith(QLatin1Char('.')), e.control);
    }

    QQuickItem* volume = findItem(player, QStringLiteral("volumeSlider"));
    QVERIFY(volume != nullptr);
    QVERIFY(!accessibleName(volume).isEmpty());
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::rowNamesAndRoles() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* row = createItem(harness, host, QStringLiteral("TrackRow"));
    QVERIFY(row != nullptr);
    row->setProperty("title", QStringLiteral("Track"));
    row->setProperty("artistName", QStringLiteral("Artist"));
    QTest::qWait(20);
    QVERIFY2(accessibleName(row).contains(QStringLiteral("Track")), "TrackRow name missing");

    QQuickItem* card = createItem(harness, host, QStringLiteral("MediaCard"));
    QVERIFY(card != nullptr);
    card->setProperty("title", QStringLiteral("Album"));
    card->setProperty("subtitle", QStringLiteral("Artist"));
    QTest::qWait(20);
    QVERIFY2(accessibleName(card).contains(QStringLiteral("Album")), "MediaCard name missing");
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::noRawTooltipUsage() {
    const QString root = QStringLiteral(M24_SOURCE_DIR);
    QVERIFY2(QDir(root).exists(), qPrintable(root));
    QStringList offenders;
    QDirIterator it(root, {QStringLiteral("*.qml")}, QDir::Files, QDirIterator::Subdirectories);
    while (it.hasNext()) {
        const QString path = it.next();
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) continue;
        QTextStream stream(&file);
        int lineNo = 0;
        while (!stream.atEnd()) {
            const QString line = stream.readLine();
            ++lineNo;
            const QString trimmed = line.trimmed();
            if (trimmed.startsWith(QStringLiteral("//"))) continue;
            if (line.contains(QStringLiteral("ToolTip."))
                && !line.contains(QStringLiteral("HoverToolTip"))) {
                offenders.append(QStringLiteral("%1:%2").arg(path, QString::number(lineNo)));
            }
        }
    }
    QVERIFY2(offenders.isEmpty(), qPrintable(offenders.join(QStringLiteral("\n"))));
}

void TestM24Ui::allComponentsLoad() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    const QStringList components = {
        QStringLiteral("ContextMenuHelper"), QStringLiteral("HoverToolTip"),
        QStringLiteral("MediaCard"), QStringLiteral("TrackRow"), QStringLiteral("QueuePanel"),
        QStringLiteral("SourcesPanel"), QStringLiteral("PlayerBar"), QStringLiteral("AlbumView"),
        QStringLiteral("ArtistView"), QStringLiteral("SearchView"), QStringLiteral("SettingsView"),
        QStringLiteral("OfflineDirCard"), QStringLiteral("HelpText"),
        QStringLiteral("KeyboardShortcutsDialog"), QStringLiteral("HomeView"),
        QStringLiteral("LibraryView"), QStringLiteral("TransfersView"), QStringLiteral("MusicTasteView"),
        QStringLiteral("GroupsView"), QStringLiteral("PartyView"), QStringLiteral("ChannelsView"),
        QStringLiteral("AddonsView"), QStringLiteral("DiagnosticsView"), QStringLiteral("DebugView"),
        QStringLiteral("PairingWizard"), QStringLiteral("RecoveryDialog"),
        QStringLiteral("AlbumSourcesDialog"), QStringLiteral("EqualizerDialog"),
        QStringLiteral("NowPlayingSheet"), QStringLiteral("TransferStatusPopover"),
        QStringLiteral("ToastHost"), QStringLiteral("OfflineDownloadProgress"),
        QStringLiteral("AlbumCacheBadge"), QStringLiteral("VisibilityBadge"),
        QStringLiteral("WarmupStatePill"), QStringLiteral("Main"),
    };
    for (const QString& name : components) {
        auto component = harness.comp(name);
        QVERIFY2(component->status() == QQmlComponent::Ready,
                 qPrintable(QStringLiteral("%1: %2").arg(name, component->errorString())));
        QObject* object = component->create(harness.engine.rootContext());
        QVERIFY2(object != nullptr, qPrintable(name));
        if (auto* item = qobject_cast<QQuickItem*>(object)) host.attach(item);
        QScopedPointer<QObject> guard(object);
        QTest::qWait(5);
    }
    verifyNoWarnings(harness.warnings);
}

void TestM24Ui::homeDiscoverControlsPersistPreferences() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    auto comp = harness.comp(QStringLiteral("HomeView"));
    QVERIFY2(comp->status() == QQmlComponent::Ready, qPrintable(comp->errorString()));
    QScopedPointer<QQuickItem> view(qobject_cast<QQuickItem*>(comp->create(harness.engine.rootContext())));
    QVERIFY(view != nullptr);
    view->setSize(QSizeF(960, 720));
    host.attach(view.data());
    QTest::qWait(30);

    // Reply with catalog.home config payload (Fresh disabled by default).
    const QString homeReq = bridge.lastRequestIdFor(QStringLiteral("catalog.home"));
    QVERIFY(!homeReq.isEmpty());
    QVariantMap cfg;
    cfg.insert(QStringLiteral("fresh_releases_enabled"), false);
    cfg.insert(QStringLiteral("popular_all_time_enabled"), true);
    cfg.insert(QStringLiteral("popular_month_enabled"), true);
    cfg.insert(QStringLiteral("popular_by_genre_enabled"), true);
    cfg.insert(QStringLiteral("selected_genre"), QStringLiteral("rock"));
    cfg.insert(QStringLiteral("popular_by_decade_enabled"), true);
    cfg.insert(QStringLiteral("selected_decade"), 1990);
    bridge.reply(homeReq, QStringLiteral("catalog.home"), QVariantMap{
        {QStringLiteral("shelves"), QVariantList()},
        {QStringLiteral("config"), cfg},
    });
    QTest::qWait(30);

    QCOMPARE(view->property("freshReleasesEnabled").toBool(), false);
    QCOMPARE(view->property("popularAllTimeEnabled").toBool(), true);

    // Toggle "Fresh Releases" on and verify settings.update payload + refresh trigger.
    QVERIFY(QMetaObject::invokeMethod(view.data(), "toggleShelfPref", Q_ARG(QVariant, QStringLiteral("fresh"))));
    QTest::qWait(20);
    const StubCoreBridge::Call* upd = bridge.lastCallFor(QStringLiteral("settings.update"));
    QVERIFY(upd != nullptr);
    const QVariantMap hd = upd->params.value(QStringLiteral("home_discover")).toMap();
    QCOMPARE(hd.value(QStringLiteral("fresh_releases_enabled")).toBool(), true);
    QCOMPARE(hd.value(QStringLiteral("popular_all_time_enabled")).toBool(), true);
    QCOMPARE(hd.value(QStringLiteral("selected_genre")).toString(), QStringLiteral("rock"));
    QCOMPARE(hd.value(QStringLiteral("selected_decade")).toInt(), 1990);

    verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM24Ui)
#include "test_m24_ui.moc"
