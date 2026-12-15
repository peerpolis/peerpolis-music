// UI Milestone 24.1 offscreen tests: derived hint coverage, registry schema,
// state-hint contract, copy rules and touch safety.
#include "hint_inventory.h"
#include "stub_core_bridge.h"

#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QGuiApplication>
#include <QQmlApplicationEngine>
#include <QQmlComponent>
#include <QQmlContext>
#include <QQmlError>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QRegularExpression>
#include <QSet>
#include <QTextStream>
#include <QtTest/QtTest>

#include <memory>

using HintInventory::Decl;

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
    return item->property("text").toString();
}

bool isActionable(const QObject* object) {
    return object->inherits("QQuickAbstractButton") || object->inherits("QQuickTextField")
        || object->inherits("QQuickTextArea") || object->inherits("QQuickComboBox")
        || object->inherits("QQuickSpinBox") || object->inherits("QQuickSlider")
        || object->inherits("QQuickDial") || object->inherits("QQuickMenuItem");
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
    QVariantMap meta(const QString& objectName) {
        return call(QStringLiteral("HintRegistry"), QStringLiteral("meta"), objectName).toMap();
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

QStringList registryKeys(Harness& harness) {
    const QVariantList values = harness.call0(QStringLiteral("HintRegistry"),
                                              QStringLiteral("keys")).toList();
    QStringList out;
    for (const QVariant& value : values) out.append(value.toString());
    out.sort();
    return out;
}

QSet<QString> sourceObjectNames(const QString& root) {
    QSet<QString> out;
    QDirIterator it(root, {QStringLiteral("*.qml")}, QDir::Files, QDirIterator::Subdirectories);
    const QRegularExpression re(QStringLiteral("objectName\\s*:\\s*([^\\n]+)"));
    while (it.hasNext()) {
        QFile file(it.next());
        if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) continue;
        QTextStream stream(&file);
        const QString contents = stream.readAll();
        auto match = re.globalMatch(contents);
        while (match.hasNext()) {
            const QString expr = match.next().captured(1);
            const QRegularExpression quoted(QStringLiteral("\"([^\"]+)\""));
            auto q = quoted.globalMatch(expr);
            if (q.hasNext()) out.insert(q.next().captured(1));
        }
    }
    return out;
}

QSet<QString> dynamicPrefixes(const QString& root) {
    QSet<QString> out;
    QDirIterator it(root, {QStringLiteral("*.qml")}, QDir::Files, QDirIterator::Subdirectories);
    const QRegularExpression re(QStringLiteral("\"([^\"]+)\"\\s*\\+"));
    while (it.hasNext()) {
        QFile file(it.next());
        if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) continue;
        QTextStream stream(&file);
        while (!stream.atEnd()) {
            const QString line = stream.readLine();
            if (!line.contains(QStringLiteral("objectName"))) continue;
            auto match = re.globalMatch(line);
            while (match.hasNext()) out.insert(match.next().captured(1));
        }
    }
    return out;
}

} // namespace

class TestM24_1Ui : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void registrySchemaIsValid();
    void everyControlHasAnObjectName();
    void everyControlResolvesAndSatisfiesItsContract();
    void registryHasNoStaleEntries();
    void stateContractIsDeclared();
    void copyAddsInformation();
    void noRawToolTipOrAdHocShortcut();
    void surfaceManifestIsComplete();
    void runtimeSurfacesLoadAndResolve();
    void stateHintsFollowFixtures();
    void touchAndHoverAreSafe();
};

void TestM24_1Ui::initTestCase() {
    QQuickStyle::setStyle(QStringLiteral("Basic"));
}

void TestM24_1Ui::registrySchemaIsValid() {
    Harness harness;
    const QVariantList errors = harness.call0(QStringLiteral("HintRegistry"),
                                              QStringLiteral("validate")).toList();
    QStringList strings;
    for (const QVariant& error : errors) strings.append(error.toString());
    QVERIFY2(errors.isEmpty(), qPrintable(strings.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::everyControlHasAnObjectName() {
    const QVector<Decl> decls = HintInventory::scanTree(QStringLiteral(M24_SOURCE_DIR));
    QStringList failures;
    for (const Decl& d : decls) {
        if (!HintInventory::isControlType(d.type)) continue;
        if (d.objectName.trimmed().isEmpty()) {
            failures.append(QStringLiteral("%1:%2 %3 has no objectName (text=%4)")
                                .arg(d.file).arg(d.line).arg(d.type, d.text.left(40)));
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::everyControlResolvesAndSatisfiesItsContract() {
    Harness harness;
    const QVector<Decl> decls = HintInventory::scanTree(QStringLiteral(M24_SOURCE_DIR));
    QStringList failures;
    for (const Decl& d : decls) {
        if (!HintInventory::isControlType(d.type)) continue;
        if (d.objectName.trimmed().isEmpty()) continue;
        if (d.literalName.isEmpty()) continue;
        QString lookup = d.literalName;
        QVariantMap meta = harness.meta(lookup);
        if (meta.isEmpty() && !lookup.endsWith(QLatin1Char('_'))) {
            lookup += QLatin1Char('_');
            meta = harness.meta(lookup);
        }
        if (meta.isEmpty()) {
            failures.append(QStringLiteral("%1:%2 %3 %4 HINT001 unregistered actionable element")
                                .arg(d.file).arg(d.line).arg(d.type, lookup));
            continue;
        }
        const QString tooltip = meta.value(QStringLiteral("tooltip")).toString();
        const QString kind = meta.value(QStringLiteral("kind")).toString();
        const QString consequence = meta.value(QStringLiteral("consequence")).toString();
        if (tooltip == QStringLiteral("required") && !d.hasTooltip) {
            failures.append(QStringLiteral("%1:%2 %3 HINT003 tooltip required but missing")
                                .arg(d.file).arg(d.line).arg(lookup));
        }
        const QString tooltipLiteral = d.tooltipText.trimmed();
        if (tooltip == QStringLiteral("required") && d.hasTooltip
            && (tooltipLiteral.isEmpty() || tooltipLiteral == QStringLiteral("\"\"")
                || tooltipLiteral == QStringLiteral("''"))) {
            failures.append(QStringLiteral("%1:%2 %3 HINT003 empty tooltip text")
                                .arg(d.file).arg(d.line).arg(lookup));
        }
        if (kind == QStringLiteral("action") && tooltip == QStringLiteral("forbidden")
            && HintInventory::glyphLike(d.text)) {
            failures.append(QStringLiteral("%1:%2 %3 HINT005 icon action marked forbidden")
                                .arg(d.file).arg(d.line).arg(lookup));
        }
        if (consequence != QStringLiteral("none") && !d.hasAccessibleDescription) {
            failures.append(QStringLiteral("%1:%2 %3 HINT006 missing description for %4 action")
                                .arg(d.file).arg(d.line).arg(lookup, consequence));
        }
        if (HintInventory::glyphLike(d.text) && !d.hasAccessibleName
            && kind != QStringLiteral("decorative")) {
            failures.append(QStringLiteral("%1:%2 %3 HINT004 glyph control without accessible name")
                                .arg(d.file).arg(d.line).arg(lookup));
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::registryHasNoStaleEntries() {
    Harness harness;
    const QStringList keys = registryKeys(harness);
    const QSet<QString> names = sourceObjectNames(QStringLiteral(M24_SOURCE_DIR));
    const QSet<QString> prefixes = dynamicPrefixes(QStringLiteral(M24_SOURCE_DIR));
    QStringList failures;
    for (const QString& key : keys) {
        if (key.endsWith(QLatin1Char('_'))) {
            bool found = false;
            for (const QString& prefix : prefixes) {
                if (prefix == key) { found = true; break; }
            }
            if (!found) failures.append(QStringLiteral("%1: pattern has no dynamic control").arg(key));
            continue;
        }
        if (!names.contains(key)) {
            failures.append(QStringLiteral("%1: registry entry has no matching objectName").arg(key));
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::stateContractIsDeclared() {
    const QVector<Decl> decls = HintInventory::scanTree(QStringLiteral(M24_SOURCE_DIR));
    QStringList failures;
    int count = 0;
    for (const Decl& d : decls) {
        if (!d.stateBearing) continue;
        ++count;
        if (d.stateHint.isEmpty()) failures.append(QStringLiteral("%1:%2 %3 missing stateHint").arg(d.file).arg(d.line).arg(d.objectName));
        if (d.stateName.isEmpty()) failures.append(QStringLiteral("%1:%2 %3 missing stateName").arg(d.file).arg(d.line).arg(d.objectName));
        if (!d.hasTooltip) failures.append(QStringLiteral("%1:%2 %3 state has no tooltip").arg(d.file).arg(d.line).arg(d.objectName));
        if (!d.hasAccessibleName) failures.append(QStringLiteral("%1:%2 %3 state has no accessible name").arg(d.file).arg(d.line).arg(d.objectName));
        if (!d.hasAccessibleDescription) failures.append(QStringLiteral("%1:%2 %3 state has no accessible description").arg(d.file).arg(d.line).arg(d.objectName));
    }
    if (count < 20) failures.append(QStringLiteral("only %1 state elements marked; expected at least 20").arg(count));
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::copyAddsInformation() {
    const QVector<Decl> decls = HintInventory::scanTree(QStringLiteral(M24_SOURCE_DIR));
    QStringList failures;
    for (const Decl& d : decls) {
        if (!d.hasTooltip) continue;
        const QRegularExpression translated(QStringLiteral("qsTr\\(\"([^\"]*)\"\\)"));
        auto l = translated.match(d.text);
        auto t = translated.match(d.tooltipText);
        const QString label = l.hasMatch() ? l.captured(1) : HintInventory::firstQuoted(d.text);
        const QString tip = t.hasMatch() ? t.captured(1) : HintInventory::firstQuoted(d.tooltipText);
        if (label.isEmpty() || tip.isEmpty()) continue;
        if (HintInventory::normalized(label) == HintInventory::normalized(tip)) {
            failures.append(QStringLiteral("%1:%2 %3 tooltip repeats the label (%4)")
                                .arg(d.file).arg(d.line).arg(d.objectName, tip.left(50)));
        }
        if (tip.size() > 140) {
            failures.append(QStringLiteral("%1:%2 %3 tooltip too long (%4)")
                                .arg(d.file).arg(d.line).arg(d.objectName).arg(tip.size()));
        }
        if (tip.contains(QStringLiteral("button"), Qt::CaseInsensitive)
            || tip.contains(QStringLiteral("tooltip"), Qt::CaseInsensitive)
            || tip.contains(QStringLiteral("click here"), Qt::CaseInsensitive)) {
            failures.append(QStringLiteral("%1:%2 %3 tooltip describes the widget")
                                .arg(d.file).arg(d.line).arg(d.objectName));
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::noRawToolTipOrAdHocShortcut() {
    QDirIterator it(QStringLiteral(M24_SOURCE_DIR), {QStringLiteral("*.qml")},
                    QDir::Files, QDirIterator::Subdirectories);
    QStringList failures;
    const QRegularExpression shortcutLiteral(QStringLiteral("shortcut:\\s*\"(?:Ctrl|Alt|Shift|Meta|F[0-9])"));
    while (it.hasNext()) {
        const QString path = it.next();
        if (path.endsWith(QStringLiteral("HoverToolTip.qml"))) continue;
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly | QIODevice::Text)) continue;
        QTextStream stream(&file);
        int line = 0;
        while (!stream.atEnd()) {
            const QString text = stream.readLine();
            ++line;
            const QString trimmed = text.trimmed();
            if (trimmed.startsWith(QStringLiteral("//"))) continue;
            if (text.contains(QStringLiteral("ToolTip"))
                && !text.contains(QStringLiteral("HoverToolTip"))
                && !text.contains(QStringLiteral("//"))) {
                failures.append(QStringLiteral("%1:%2 raw ToolTip").arg(path).arg(line));
            }
            if (shortcutLiteral.match(text).hasMatch()) {
                failures.append(QStringLiteral("%1:%2 ad-hoc shortcut literal").arg(path).arg(line));
            }
        }
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::surfaceManifestIsComplete() {
    const QStringList expected = {
        QStringLiteral("HomeView"), QStringLiteral("SearchView"), QStringLiteral("ArtistView"),
        QStringLiteral("AlbumView"), QStringLiteral("LibraryView"),
        QStringLiteral("TransfersView"), QStringLiteral("MusicTasteView"), QStringLiteral("GroupsView"),
        QStringLiteral("PartyView"), QStringLiteral("ChannelsView"), QStringLiteral("AddonsView"),
        QStringLiteral("DiagnosticsView"),
        QStringLiteral("DebugView"), QStringLiteral("SettingsView"), QStringLiteral("PlayerBar"),
        QStringLiteral("TopBar"), QStringLiteral("Sidebar"), QStringLiteral("SettingsSubSidebar"), QStringLiteral("QueuePanel"),
        QStringLiteral("SourcesPanel"), QStringLiteral("AlbumSourcesDialog"), QStringLiteral("ArchiveDialog"),
        QStringLiteral("DebridSourceConfigDialog"), QStringLiteral("GroupDiscoveryDialog"),
        QStringLiteral("SourcePeerDialog"), QStringLiteral("PlaylistImportDialog"),
        QStringLiteral("MigrationWizard"), QStringLiteral("MigrationWizardHost"),
        QStringLiteral("PlaylistDialog"), QStringLiteral("RatingDialog"),
        QStringLiteral("TagEditDialog"), QStringLiteral("DuplicateReviewDialog"),
        QStringLiteral("TagView"), QStringLiteral("HashtagChip"), QStringLiteral("HashtagChipRow"),
        QStringLiteral("EqualizerDialog"), QStringLiteral("KeyboardShortcutsDialog"),
        QStringLiteral("PairingWizard"), QStringLiteral("RecoveryDialog"),
        QStringLiteral("NowPlayingSheet"), QStringLiteral("ContinuitySheet"),
        QStringLiteral("ContinuityPrompt"), QStringLiteral("ContinuityConfirmDialog"),
        QStringLiteral("RemoteConsentDialog"),
        QStringLiteral("TransferStatusPopover"),
        QStringLiteral("MiniPlayer"), QStringLiteral("DesktopSettingsSection"),
        QStringLiteral("UpdateCard"), QStringLiteral("DiagnosticsBundleDialog"),
        QStringLiteral("CrashReportDialog"), QStringLiteral("DesktopQuitDialog"),
        QStringLiteral("TransferDetailSheet"), QStringLiteral("TransferPeerRow"),
        QStringLiteral("FullscreenLyrics"),
        QStringLiteral("ToastHost"), QStringLiteral("TrackRow"), QStringLiteral("RadioActionButton"), QStringLiteral("MediaCard"),
        QStringLiteral("LibrarySectionCard"),
        QStringLiteral("VisibilityBadge"), QStringLiteral("AlbumCacheBadge"),
        QStringLiteral("WarmupStatePill"), QStringLiteral("NowPlayingIndicator"),
        QStringLiteral("GlobalShareStateChip"), QStringLiteral("PartyBanner"),
        QStringLiteral("CastPicker"), QStringLiteral("CastStatusChip"),
        QStringLiteral("OfflineInventoryPanel"), QStringLiteral("LocalFilesSheet"),
        QStringLiteral("OfflineDownloadProgress"), QStringLiteral("ConnectionTable"),
        QStringLiteral("TrackerTable"), QStringLiteral("PortMappingCard")
    };
    QSet<QString> present;
    QDirIterator it(QStringLiteral(M24_SOURCE_DIR), {QStringLiteral("*.qml")},
                    QDir::Files, QDirIterator::Subdirectories);
    while (it.hasNext()) present.insert(QFileInfo(it.next()).baseName());
    QStringList failures;
    for (const QString& name : expected) {
        if (!present.contains(name)) failures.append(QStringLiteral("%1: manifest entry has no QML file").arg(name));
    }
    for (const QString& name : present) {
        if (name == QStringLiteral("Main") || name == QStringLiteral("Theme")
            || name == QStringLiteral("HintRegistry") || name == QStringLiteral("HoverToolTip")
            || name == QStringLiteral("Icon") || name == QStringLiteral("IconFont")
            || name == QStringLiteral("MaterialCodepoints")
            || name == QStringLiteral("Shortcuts") || name == QStringLiteral("FocusRing")
            || name == QStringLiteral("FocusContext") || name == QStringLiteral("FocusIndicator")
            || name == QStringLiteral("HelpText") || name == QStringLiteral("SettingsHelp")
            || name == QStringLiteral("Skeleton") || name == QStringLiteral("ToastService")
            || name == QStringLiteral("NowPlayingScope") || name == QStringLiteral("AboutSection")
            || name == QStringLiteral("CapabilityNotice") || name == QStringLiteral("LyricsPanel")
            || name == QStringLiteral("MenuActions") || name == QStringLiteral("ContextMenuHelper")
            || name == QStringLiteral("OverlayPanel") || name == QStringLiteral("ArchiveSearchSection")
            || name == QStringLiteral("DebridCloudSettings") || name == QStringLiteral("StoragePathCard")
            || name == QStringLiteral("OfflineDirCard") || name == QStringLiteral("TrackerSettingsSection")
            || name == QStringLiteral("TrackerRow") || name == QStringLiteral("GlobalShareStateChip")
            || name == QStringLiteral("ResponsiveMediaGrid") || name == QStringLiteral("KeyboardList")
            || name == QStringLiteral("StatusPill")) {
            continue;
        }
        if (!expected.contains(name)) failures.append(QStringLiteral("%1: QML surface missing from manifest").arg(name));
    }
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::runtimeSurfacesLoadAndResolve() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    const QStringList surfaces = {
        QStringLiteral("HomeView"), QStringLiteral("SearchView"), QStringLiteral("ArtistView"),
        QStringLiteral("AlbumView"), QStringLiteral("LibraryView"),
        QStringLiteral("TransfersView"), QStringLiteral("MusicTasteView"), QStringLiteral("GroupsView"),
        QStringLiteral("PartyView"), QStringLiteral("ChannelsView"), QStringLiteral("AddonsView"),
        QStringLiteral("DiagnosticsView"), QStringLiteral("DebugView"), QStringLiteral("SettingsView"),
        QStringLiteral("PlayerBar"),
        QStringLiteral("TopBar"), QStringLiteral("Sidebar"), QStringLiteral("SettingsSubSidebar"), QStringLiteral("QueuePanel"),
        QStringLiteral("SourcesPanel")
    };
    QStringList failures;
    for (const QString& surface : surfaces) {
        QQuickItem* root = createItem(harness, host, surface);
        if (root == nullptr) {
            failures.append(QStringLiteral("%1: failed to load").arg(surface));
            continue;
        }
        QTest::qWait(25);
        for (QQuickItem* item : allItems(root)) {
            if (!isActionable(item)) continue;
            const QString name = item->objectName();
            if (name.isEmpty()) continue;
            const QVariantMap meta = harness.meta(name);
            if (meta.isEmpty()) {
                failures.append(QStringLiteral("%1: %2 unregistered actionable element").arg(surface, name));
                continue;
            }
            if (meta.value(QStringLiteral("tooltip")).toString() == QStringLiteral("required")) {
                QQuickItem* tip = item->findChild<QQuickItem*>(QStringLiteral("hoverToolTip"));
                if (tip == nullptr || tip->property("text").toString().trimmed().isEmpty()) {
                    failures.append(QStringLiteral("%1: %2 missing tooltip").arg(surface, name));
                }
            }
            if (HintInventory::glyphLike(item->property("text").toString())
                && accessibleName(item).trimmed().isEmpty()) {
                failures.append(QStringLiteral("%1: %2 missing accessible name").arg(surface, name));
            }
        }
    }
    verifyNoWarnings(harness.warnings);
    QVERIFY2(failures.isEmpty(), qPrintable(failures.join(QStringLiteral("\n"))));
}

void TestM24_1Ui::stateHintsFollowFixtures() {
    StubCoreBridge bridge;
    StubAudioController ctrl;
    Harness harness;
    harness.expose(&bridge, &ctrl);
    Host host;
    QVERIFY(host.ready());

    QQuickItem* indicator = createItem(harness, host, QStringLiteral("NowPlayingIndicator"));
    QVERIFY(indicator != nullptr);
    indicator->setProperty("active", true);
    indicator->setProperty("paused", false);
    QTest::qWait(10);
    const QString playing = indicator->property("stateHint").toString();
    indicator->setProperty("paused", true);
    QTest::qWait(10);
    const QString paused = indicator->property("stateHint").toString();
    indicator->setProperty("active", false);
    QTest::qWait(10);
    const QString idle = indicator->property("stateHint").toString();
    QVERIFY2(!playing.isEmpty() && !paused.isEmpty() && !idle.isEmpty(), "NowPlayingIndicator stateHint missing");
    QVERIFY2(playing != paused && paused != idle, "NowPlayingIndicator stateHint does not change with state");

    QQuickItem* badge = createItem(harness, host, QStringLiteral("AlbumCacheBadge"));
    QVERIFY(badge != nullptr);
    badge->setProperty("state", QStringLiteral("running"));
    badge->setProperty("completedTracks", 2);
    badge->setProperty("totalTracks", 5);
    QTest::qWait(10);
    QVERIFY2(!badge->property("stateHint").toString().isEmpty(), "AlbumCacheBadge stateHint missing");

    QQuickItem* pill = createItem(harness, host, QStringLiteral("WarmupStatePill"));
    QVERIFY(pill != nullptr);
    pill->setProperty("warmup", QVariantMap{{QStringLiteral("state"), QStringLiteral("ready")},
                                             {QStringLiteral("ready_tracks"), 3},
                                             {QStringLiteral("resolved_tracks"), 3},
                                             {QStringLiteral("target_tracks"), 3}});
    QTest::qWait(10);
    QVERIFY2(!pill->property("stateHint").toString().isEmpty(), "WarmupStatePill stateHint missing");
}

void TestM24_1Ui::touchAndHoverAreSafe() {
    Harness harness;
    auto component = harness.comp(QStringLiteral("HoverToolTip"));
    QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
    std::unique_ptr<QObject> object(component->create(harness.engine.rootContext()));
    QVERIFY(object != nullptr);
    QObject* handler = object->findChild<QObject*>(QStringLiteral("hoverArea"));
    QVERIFY(handler != nullptr);
    QVERIFY2(handler->property("hoverEnabled").toBool(), "mouse hover must remain enabled");
    QCOMPARE(handler->property("acceptedButtons").toInt(), 0);
    object->setProperty("text", QStringLiteral("Hint"));
    QTest::qWait(10);
    QVERIFY(!object->property("tooltipShown").toBool());
}

QTEST_MAIN(TestM24_1Ui)
#include "test_m24_1_ui.moc"
