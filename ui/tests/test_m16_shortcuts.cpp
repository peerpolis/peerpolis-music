// UI Milestone 16 offscreen shortcut suite: registry schema, enablement matrix,
// every global binding via QTest::keyClick, typing/IME/dialog guards, dialog
// content, and static no-ad-hoc-shortcut-string scan.

#include "test_keyboard_harness.h"

#include <QDirIterator>
#include <QFile>
#include <QInputMethodEvent>
#include <QRegularExpression>
#include <QSet>
#include <QTextStream>

using namespace m16;

namespace {

QStringList variantToStringList(const QVariant& v) {
    QStringList out;
    const QVariantList list = v.toList();
    for (const QVariant& item : list) {
        out.append(item.toString());
    }
    return out;
}

QQuickItem* findFirstTextInput(QObject* root) {
    if (!root) return nullptr;
    const auto items = root->findChildren<QQuickItem*>();
    for (QQuickItem* item : items) {
        if (item->isVisible() && item->property("cursorPosition").isValid() && item->property("text").isValid()) {
            return item;
        }
    }
    return nullptr;
}

} // namespace

class TestM16Shortcuts : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    // #1 Registry table
    void registryTable() {
        Harness h;
        QObject* shortcuts = h.singleton(QStringLiteral("Shortcuts"));
        QVERIFY(shortcuts != nullptr);

        const QVariantList bindings = shortcuts->property("bindings").toList();
        QCOMPARE(bindings.size(), 37);

        const QSet<QString> allowedSections = {
            QStringLiteral("Playback"),
            QStringLiteral("Navigation"),
            QStringLiteral("Drawers"),
            QStringLiteral("Library & Downloads"),
            QStringLiteral("Help"),
        };
        QSet<QString> ids;
        int globalCount = 0;
        int listCount = 0;
        for (const QVariant& entryVar : bindings) {
            const QVariantMap e = entryVar.toMap();
            const QString id = e.value(QStringLiteral("id")).toString();
            const QString section = e.value(QStringLiteral("section")).toString();
            const QString label = e.value(QStringLiteral("label")).toString();
            const QString scope = e.value(QStringLiteral("scope")).toString();
            QVERIFY2(!id.isEmpty(), "binding id empty");
            QVERIFY2(!ids.contains(id), qPrintable(QStringLiteral("duplicate id: ") + id));
            ids.insert(id);
            QVERIFY2(allowedSections.contains(section), qPrintable(QStringLiteral("bad section: ") + section));
            QVERIFY2(!label.isEmpty(), qPrintable(QStringLiteral("empty label for: ") + id));
            if (scope == QStringLiteral("list")) ++listCount;
            else ++globalCount;
        }
        QCOMPARE(globalCount, 27);
        QCOMPARE(listCount, 10);

        const QVariantList sections = h.call0(QStringLiteral("Shortcuts"), QStringLiteral("sections")).toList();
        QCOMPARE(sections.size(), 5);
        QCOMPARE(sections.at(0).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Playback"));
        QCOMPARE(sections.at(1).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Navigation"));
        QCOMPARE(sections.at(2).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Drawers"));
        QCOMPARE(sections.at(3).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Library & Downloads"));
        QCOMPARE(sections.at(4).toMap().value(QStringLiteral("title")).toString(), QStringLiteral("Help"));

        verifyNoWarnings(h.warnings);
    }

    // #2 Platform formatting
    void platformFormatting() {
        Harness h;
        QCOMPARE(h.call(QStringLiteral("Shortcuts"), QStringLiteral("pretty"),
                        QStringLiteral("Ctrl+L")).toString(), QStringLiteral("Ctrl + L"));
        QCOMPARE(h.call2(QStringLiteral("Shortcuts"), QStringLiteral("prettyPlatform"),
                         QStringLiteral("Ctrl+L"), QStringLiteral("linux")).toString(),
                 QStringLiteral("Ctrl + L"));
        QCOMPARE(h.call2(QStringLiteral("Shortcuts"), QStringLiteral("prettyPlatform"),
                         QStringLiteral("Ctrl+Shift+D"), QStringLiteral("osx")).toString(),
                 QStringLiteral("⇧⌘D"));
        QCOMPARE(h.call2(QStringLiteral("Shortcuts"), QStringLiteral("platformSequence"),
                         QStringLiteral("toggleQueue"), QStringLiteral("osx")).toString(),
                 QStringLiteral("Ctrl+Alt+Q"));
        QCOMPARE(h.call2(QStringLiteral("Shortcuts"), QStringLiteral("platformSequence"),
                         QStringLiteral("toggleQueue"), QStringLiteral("linux")).toString(),
                 QStringLiteral("Ctrl+Q"));
        QCOMPARE(h.call2(QStringLiteral("Shortcuts"), QStringLiteral("platformSequence"),
                         QStringLiteral("quitApp"), QStringLiteral("linux")).toString(),
                 QStringLiteral("Ctrl+Shift+Q"));
        QCOMPARE(h.call2(QStringLiteral("Shortcuts"), QStringLiteral("platformSequence"),
                         QStringLiteral("quitApp"), QStringLiteral("osx")).toString(),
                 QStringLiteral("Ctrl+Shift+Q"));
#ifndef Q_OS_MACOS
        QCOMPARE(h.call(QStringLiteral("Shortcuts"), QStringLiteral("label"),
                        QStringLiteral("toggleLyrics")).toString(), QStringLiteral("Ctrl + L"));
#endif
        QVERIFY(h.call(QStringLiteral("Shortcuts"), QStringLiteral("entry"),
                       QStringLiteral("escape")).toMap().value(QStringLiteral("label")).toString()
                    .contains(QStringLiteral("fullscreen lyrics"), Qt::CaseInsensitive));
        verifyNoWarnings(h.warnings);
    }

    // #3 Main derives from registry
    void mainDerivesFromRegistry() {
        MainFixture f;
        QVERIFY(f.init());

        QObject* shortcuts = f.harness.singleton(QStringLiteral("Shortcuts"));
        QVERIFY(shortcuts != nullptr);
        const QVariantList bindings = shortcuts->property("bindings").toList();

        QSet<QString> allIds;
        for (const QVariant& entryVar : bindings) {
            const QVariantMap e = entryVar.toMap();
            const QString id = e.value(QStringLiteral("id")).toString();
            allIds.insert(id);
            if (e.value(QStringLiteral("scope")).toString() != QStringLiteral("global")) continue;

            QObject* sc = f.findObject(QStringLiteral("shortcut_") + id);
            QVERIFY2(sc != nullptr, qPrintable(QStringLiteral("missing global shortcut_") + id));

            const QStringList expected = variantToStringList(
                f.harness.call(QStringLiteral("Shortcuts"), QStringLiteral("sequences"), id));
            const QStringList actual = variantToStringList(sc->property("sequences"));
            QCOMPARE(actual, expected);
        }

        // Every QQuickShortcut in the window must carry a valid registry id.
        const auto allObjs = f.window->findChildren<QObject*>();
        for (QObject* obj : allObjs) {
            if (QString::fromLatin1(obj->metaObject()->className()).startsWith(QStringLiteral("QQuickShortcut"))) {
                const QString name = obj->objectName();
                QVERIFY2(name.startsWith(QStringLiteral("shortcut_")),
                         qPrintable(QStringLiteral("Shortcut missing shortcut_<id> objectName: ") + name));
                const QString id = name.mid(QStringLiteral("shortcut_").size());
                QVERIFY2(allIds.contains(id),
                         qPrintable(QStringLiteral("Shortcut id not in registry: ") + id));
            }
        }

        verifyNoWarnings(f.harness.warnings);
    }

    // #4 Enablement: typing (including read-only text fields)
    void enablementTyping() {
        MainFixture f;
        QVERIFY(f.init());

        QQuickItem* search = f.findItem(QStringLiteral("topBarSearchField"));
        QVERIFY(search != nullptr);
        search->forceActiveFocus();
        f.waitSettled();

        QVERIFY(f.window->property("textInputFocused").toBool());
        QCOMPARE(f.findObject(QStringLiteral("shortcut_mute"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_focusSearchSlash"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_playPause"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_focusSearch"))->property("enabled").toBool(), true);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_escape"))->property("enabled").toBool(), true);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_cycleFocusNext"))->property("enabled").toBool(), true);

        // Read-only text fields must ALSO count as text inputs (G5).
        search->setProperty("readOnly", true);
        f.waitSettled();
        QVERIFY(f.window->property("textInputFocused").toBool());
        QCOMPARE(f.findObject(QStringLiteral("shortcut_mute"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_focusSearchSlash"))->property("enabled").toBool(), false);
        search->setProperty("readOnly", false);

        verifyNoWarnings(f.harness.warnings);
    }

    // #5 Enablement: modal
    void enablementModal() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(QMetaObject::invokeMethod(f.window, "openEqualizerDialog"));
        f.waitSettled(25);
        QVERIFY(f.window->property("equalizerDialogOpen").toBool());
        QCOMPARE(f.findObject(QStringLiteral("shortcut_playPause"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_downloadTrack"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_cycleFocusNext"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_showShortcuts"))->property("enabled").toBool(), true);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_escape"))->property("enabled").toBool(), true);

        verifyNoWarnings(f.harness.warnings);
    }

    // #6 Enablement: control focus
    void enablementControlFocus() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.navigateTo(QStringLiteral("Settings")));
        QQuickItem* dbgSwitch = f.findItem(QStringLiteral("settingsDebugModeSwitch"));
        QVERIFY(dbgSwitch != nullptr);
        dbgSwitch->forceActiveFocus();
        f.waitSettled();

        QVERIFY(f.window->property("controlFocused").toBool());
        QCOMPARE(f.findObject(QStringLiteral("shortcut_playPause"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_mute"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_focusSearchSlash"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_openEqualizer"))->property("enabled").toBool(), true);

        verifyNoWarnings(f.harness.warnings);
    }

    // #7 Enablement: context (albumRoute / focusedTrack)
    void enablementContext() {
        MainFixture f;
        QVERIFY(f.init());

        QCOMPARE(f.findObject(QStringLiteral("shortcut_downloadAlbum"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_downloadTrack"))->property("enabled").toBool(), false);

        QVERIFY(f.loadAlbum(QStringLiteral("alb-ctx"), QStringLiteral("Context Album"), 3));
        QCOMPARE(f.findObject(QStringLiteral("shortcut_downloadAlbum"))->property("enabled").toBool(), true);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_downloadTrack"))->property("enabled").toBool(), false);

        QVERIFY(f.focusList(QStringLiteral("albumTracks")) != nullptr);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_downloadTrack"))->property("enabled").toBool(), true);

        verifyNoWarnings(f.harness.warnings);
    }

    // #8 Space (content vs search vs button)
    void spaceShortcut() {
        MainFixture f;
        QVERIFY(f.init());

        f.press(Qt::Key_Space);
        QCOMPARE(f.ctrl.togglePlayPauseCalls, 1);

        QQuickItem* search = f.findItem(QStringLiteral("topBarSearchField"));
        QVERIFY(search != nullptr);
        search->forceActiveFocus();
        f.waitSettled();
        f.press(Qt::Key_Space);
        QCOMPARE(f.ctrl.togglePlayPauseCalls, 1);
        QCOMPARE(search->property("text").toString(), QStringLiteral(" "));

        // Focused play/pause button handles Space natively once (not twice via shortcut).
        f.ctrl.hasCurrentTrack = true;
        emit f.ctrl.propertyChanged();
        f.waitSettled();
        QQuickItem* playBtn = f.findItem(QStringLiteral("playerPlayPauseButton"));
        QVERIFY(playBtn != nullptr);
        playBtn->forceActiveFocus();
        f.waitSettled();
        f.press(Qt::Key_Space);
        QCOMPARE(f.ctrl.togglePlayPauseCalls, 2);

        verifyNoWarnings(f.harness.warnings);
    }

    // #9 Transport arrows & M
    void transportArrowsAndMute() {
        MainFixture f;
        QVERIFY(f.init());

        f.press(Qt::Key_Left, Qt::ControlModifier);
        QCOMPARE(f.ctrl.previousCalls, 1);
        f.press(Qt::Key_Right, Qt::ControlModifier);
        QCOMPARE(f.ctrl.nextCalls, 1);

        f.press(Qt::Key_Left, Qt::ShiftModifier);
        QCOMPARE(f.ctrl.seekRelativeCalls, 1);
        QCOMPARE(f.ctrl.lastSeekDeltaMs, -10000);
        f.press(Qt::Key_Right, Qt::ShiftModifier);
        QCOMPARE(f.ctrl.seekRelativeCalls, 2);
        QCOMPARE(f.ctrl.lastSeekDeltaMs, 10000);

        const qreal initialVol = f.ctrl.volume;
        f.press(Qt::Key_Up, Qt::ControlModifier);
        QVERIFY(f.ctrl.volume > initialVol);
        f.press(Qt::Key_Down, Qt::ControlModifier);
        QVERIFY(qAbs(f.ctrl.volume - initialVol) < 0.001);

        f.press(Qt::Key_M);
        QCOMPARE(f.ctrl.toggleMuteCalls, 1);

        verifyNoWarnings(f.harness.warnings);
    }

    // #10 Search focus (Ctrl+K and /)
    void searchFocusShortcuts() {
        MainFixture f;
        QVERIFY(f.init());

        f.press(Qt::Key_K, Qt::ControlModifier);
        QCOMPARE(f.activeFocusName(), QStringLiteral("topBarSearchField"));

        // While typing, "/" inserts a literal slash.
        f.press(Qt::Key_Slash);
        QQuickItem* search = f.findItem(QStringLiteral("topBarSearchField"));
        QCOMPARE(search->property("text").toString(), QStringLiteral("/"));

        // Blur via Escape, then "/" re-focuses search without inserting another slash.
        f.press(Qt::Key_Escape);
        QVERIFY(f.activeFocusName() != QStringLiteral("topBarSearchField"));
        f.press(Qt::Key_Slash);
        QCOMPARE(f.activeFocusName(), QStringLiteral("topBarSearchField"));
        QCOMPARE(search->property("text").toString(), QStringLiteral("/"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #11 History (Alt+Left / Alt+Right)
    void historyShortcuts() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.navigateTo(QStringLiteral("Album"), {{QStringLiteral("id"), QStringLiteral("alb-h")}}));
        QVERIFY(f.navigateTo(QStringLiteral("Artist"), {{QStringLiteral("id"), QStringLiteral("art-h")}}));
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
                 QStringLiteral("Artist"));

        f.press(Qt::Key_Left, Qt::AltModifier);
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
                 QStringLiteral("Album"));

        f.press(Qt::Key_Right, Qt::AltModifier);
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
                 QStringLiteral("Artist"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #12 Drawers (Ctrl+L, Ctrl+Q, Ctrl+Shift+S)
    void drawerShortcuts() {
        MainFixture f;
        QVERIFY(f.init());

        f.press(Qt::Key_L, Qt::ControlModifier);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);
        QCOMPARE(f.window->property("activeDrawerTab").toString(), QStringLiteral("Lyrics"));

        f.press(Qt::Key_Q, Qt::ControlModifier);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);
        QCOMPARE(f.window->property("activeDrawerTab").toString(), QStringLiteral("Queue"));

        f.press(Qt::Key_S, Qt::ControlModifier | Qt::ShiftModifier);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);
        QCOMPARE(f.window->property("activeDrawerTab").toString(), QStringLiteral("Sources"));

        // Pressing the active drawer shortcut again closes the drawer.
        f.press(Qt::Key_S, Qt::ControlModifier | Qt::ShiftModifier);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), false);

        verifyNoWarnings(f.harness.warnings);
    }

    // #13 EQ / Settings / Party
    void eqSettingsPartyShortcuts() {
        MainFixture f;
        QVERIFY(f.init());

        f.press(Qt::Key_E, Qt::ControlModifier);
        QCOMPARE(f.window->property("equalizerDialogOpen").toBool(), true);
        f.press(Qt::Key_Escape);
        QCOMPARE(f.window->property("equalizerDialogOpen").toBool(), false);

        f.press(Qt::Key_Comma, Qt::ControlModifier);
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
                 QStringLiteral("Settings"));

        f.press(Qt::Key_P, Qt::ControlModifier | Qt::ShiftModifier);
        QCOMPARE(f.window->property("currentRoute").toMap().value(QStringLiteral("view")).toString(),
                 QStringLiteral("Party"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #14 Download displayed album (Ctrl+Shift+D)
    void downloadAlbumShortcut() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-dl"), QStringLiteral("Offline Album"), 3));
        const int before = f.bridge.requestCount(QStringLiteral("offline.pin"));

        f.press(Qt::Key_D, Qt::ControlModifier | Qt::ShiftModifier);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), before + 1);
        const StubCoreBridge::Call* call = f.bridge.lastCallFor(QStringLiteral("offline.pin"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("scope_type")).toString(), QStringLiteral("album"));
        QCOMPARE(call->params.value(QStringLiteral("scope_id")).toString(), QStringLiteral("alb-dl"));
        QCOMPARE(call->params.value(QStringLiteral("tracks")).toList().size(), 3);

        // While already starting/downloading: no second RPC, explanatory toast shown.
        f.press(Qt::Key_D, Qt::ControlModifier | Qt::ShiftModifier);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), before + 1);

        // Finish download and mark album pinned; Ctrl+Shift+D must not trigger a new RPC.
        f.bridge.reply(call->requestId, QStringLiteral("offline.pin"), {{QStringLiteral("message"), QStringLiteral("Done")}});
        f.waitSettled();
        QVariantMap scopeTracks;
        scopeTracks.insert(QStringLiteral("album:alb-dl"),
                           QVariantList{QStringLiteral("rec-1"), QStringLiteral("rec-2"), QStringLiteral("rec-3")});
        f.window->setProperty("pinnedScopeTracks", scopeTracks);
        f.waitSettled();

        f.press(Qt::Key_D, Qt::ControlModifier | Qt::ShiftModifier);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), before + 1);

        verifyNoWarnings(f.harness.warnings);
    }

    // #15 Download focused track (Ctrl+D)
    void downloadTrackShortcut() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-dl2"), QStringLiteral("Track Album"), 4));
        const int before = f.bridge.requestCount(QStringLiteral("offline.pin"));

        // No list focused -> no call.
        f.press(Qt::Key_D, Qt::ControlModifier);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), before);

        // Focus album list, move down twice (index 2 = rec-3), press Ctrl+D.
        QQuickItem* list = f.focusList(QStringLiteral("albumTracks"));
        QVERIFY(list != nullptr);
        f.press(Qt::Key_Down);
        f.press(Qt::Key_Down);
        QCOMPARE(list->property("currentIndex").toInt(), 2);

        f.press(Qt::Key_D, Qt::ControlModifier);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), before + 1);
        const StubCoreBridge::Call* call = f.bridge.lastCallFor(QStringLiteral("offline.pin"));
        QVERIFY(call != nullptr);
        QCOMPARE(call->params.value(QStringLiteral("scope_type")).toString(), QStringLiteral("track"));
        QCOMPARE(call->params.value(QStringLiteral("scope_id")).toString(), QStringLiteral("rec-3"));
        QCOMPARE(call->params.value(QStringLiteral("tracks")).toList().size(), 1);

        // Already pinned -> no new RPC.
        f.bridge.reply(call->requestId, QStringLiteral("offline.pin"), {});
        f.waitSettled();
        f.window->setProperty("pinnedTrackKeys", QVariantMap{{QStringLiteral("rec-3"), true}});
        f.waitSettled();
        f.press(Qt::Key_D, Qt::ControlModifier);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), before + 1);

        // Search focused -> no call.
        f.press(Qt::Key_K, Qt::ControlModifier);
        f.press(Qt::Key_D, Qt::ControlModifier);
        QCOMPARE(f.bridge.requestCount(QStringLiteral("offline.pin")), before + 1);

        verifyNoWarnings(f.harness.warnings);
    }

    // #16 Help (?)
    void helpShortcut() {
        MainFixture f;
        QVERIFY(f.init());

        f.press(Qt::Key_Question);
        QCOMPARE(f.window->property("shortcutsDialogOpen").toBool(), true);
        f.press(Qt::Key_Slash, Qt::ShiftModifier);
        QCOMPARE(f.window->property("shortcutsDialogOpen").toBool(), false);

        // While typing, "?" inserts text and does not open dialog.
        f.press(Qt::Key_K, Qt::ControlModifier);
        f.type(QStringLiteral("?"));
        QCOMPARE(f.window->property("shortcutsDialogOpen").toBool(), false);
        QCOMPARE(f.findItem(QStringLiteral("topBarSearchField"))->property("text").toString(),
                 QStringLiteral("?"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #16b Quit application shortcut (Ctrl+Shift+Q) and registry entry (UI M68.1)
    void quitShortcutRegistryAndHelpSection() {
        Harness h;
        QObject* shortcuts = h.singleton(QStringLiteral("Shortcuts"));
        QVERIFY(shortcuts != nullptr);

        const QVariantMap entry = h.call(QStringLiteral("Shortcuts"), QStringLiteral("entry"),
                                         QStringLiteral("quitApp")).toMap();
        QVERIFY(!entry.isEmpty());
        QCOMPARE(entry.value(QStringLiteral("sequence")).toString(), QStringLiteral("Ctrl+Shift+Q"));
        QCOMPARE(entry.value(QStringLiteral("scope")).toString(), QStringLiteral("global"));
        QCOMPARE(entry.value(QStringLiteral("allowWhileTyping")).toBool(), true);
        QCOMPARE(entry.value(QStringLiteral("allowInDialog")).toBool(), true);
        QCOMPARE(entry.value(QStringLiteral("allowOnControl")).toBool(), true);
        QCOMPARE(h.call(QStringLiteral("Shortcuts"), QStringLiteral("sequences"),
                         QStringLiteral("quitApp")).toStringList(),
                 QStringList{QStringLiteral("Ctrl+Shift+Q")});

        const QVariantList sections = h.call0(QStringLiteral("Shortcuts"), QStringLiteral("sections")).toList();
        QCOMPARE(sections.size(), 5);
        const QStringList expectedOrder = {
            QStringLiteral("Playback"),
            QStringLiteral("Navigation"),
            QStringLiteral("Drawers"),
            QStringLiteral("Library & Downloads"),
            QStringLiteral("Help"),
        };
        for (int i = 0; i < expectedOrder.size(); ++i) {
            QCOMPARE(sections.at(i).toMap().value(QStringLiteral("title")).toString(), expectedOrder.at(i));
        }
        const QVariantList helpRows = sections.at(4).toMap().value(QStringLiteral("rows")).toList();
        bool foundQuit = false;
        for (const QVariant& rowVar : helpRows) {
            const QVariantMap row = rowVar.toMap();
            if (row.value(QStringLiteral("id")).toString() == QStringLiteral("quitApp")) {
                foundQuit = true;
                QCOMPARE(row.value(QStringLiteral("keys")).toString(), QStringLiteral("Ctrl + Shift + Q"));
            }
        }
        QVERIFY(foundQuit);
        QVERIFY(helpRows.size() >= 3);

        verifyNoWarnings(h.warnings);
    }

    void quitShortcutQuitsThroughFlow() {
        MainFixture f;
        QVERIFY(f.init());
        f.ctrl.playing = true;
        emit f.ctrl.propertyChanged();
        f.waitSettled();

        f.press(Qt::Key_Q, Qt::ControlModifier | Qt::ShiftModifier);
        QObject* dialog = f.window->findChild<QObject*>(QStringLiteral("desktopQuitDialog"));
        QVERIFY(dialog != nullptr);
        QTRY_VERIFY(dialog->property("opened").toBool());
        QVERIFY(f.window->isVisible());
        QVERIFY(dialog->property("visible").toBool());

        verifyNoWarnings(f.harness.warnings);
    }

    // #17 F6 / Shift+F6 region cycling
    void f6RegionCycling() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(f.loadAlbum(QStringLiteral("alb-f6"), QStringLiteral("F6 Album"), 2));
        f.ctrl.setManualQueue({makeTrack(1), makeTrack(2)});
        f.ctrl.hasCurrentTrack = true;
        emit f.ctrl.propertyChanged();
        f.window->setProperty("rightDrawerOpen", true);
        f.window->setProperty("activeDrawerTab", QStringLiteral("Queue"));
        f.waitSettled(25);

        // Start in content -> F6 -> drawer -> F6 -> player -> F6 -> topBar -> F6 -> content.
        QVERIFY(f.focusList(QStringLiteral("albumTracks")) != nullptr);
        f.press(Qt::Key_F6);
        QCOMPARE(f.activeFocusName(), QStringLiteral("keyboardList_queueManual"));

        f.press(Qt::Key_F6);
        QCOMPARE(f.activeFocusName(), QStringLiteral("playerPlayPauseButton"));

        f.press(Qt::Key_F6);
        QCOMPARE(f.activeFocusName(), QStringLiteral("topBarSearchField"));

        f.press(Qt::Key_F6);
        QCOMPARE(f.activeFocusName(), QStringLiteral("keyboardList_albumTracks"));

        // Shift+F6 reverses back to topBar -> player -> drawer.
        f.press(Qt::Key_F6, Qt::ShiftModifier);
        QCOMPARE(f.activeFocusName(), QStringLiteral("topBarSearchField"));
        f.press(Qt::Key_F6, Qt::ShiftModifier);
        QCOMPARE(f.activeFocusName(), QStringLiteral("playerPlayPauseButton"));

        // With drawer closed, drawer region is skipped: content -> player -> topBar -> content.
        f.window->setProperty("rightDrawerOpen", false);
        f.waitSettled();
        QVERIFY(f.focusList(QStringLiteral("albumTracks")) != nullptr);
        f.press(Qt::Key_F6);
        QCOMPARE(f.activeFocusName(), QStringLiteral("playerPlayPauseButton"));
        f.press(Qt::Key_F6);
        QCOMPARE(f.activeFocusName(), QStringLiteral("topBarSearchField"));
        f.press(Qt::Key_F6);
        QCOMPARE(f.activeFocusName(), QStringLiteral("keyboardList_albumTracks"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #18 Typing guard
    void typingGuard() {
        MainFixture f;
        QVERIFY(f.init());

        QQuickItem* search = f.findItem(QStringLiteral("topBarSearchField"));
        QVERIFY(search != nullptr);
        search->forceActiveFocus();
        f.waitSettled();

        f.type(QStringLiteral("m/?"));
        QCOMPARE(f.ctrl.toggleMuteCalls, 0);
        QCOMPARE(f.window->property("shortcutsDialogOpen").toBool(), false);
        QCOMPARE(search->property("text").toString(), QStringLiteral("m/?"));

        verifyNoWarnings(f.harness.warnings);
    }

    // #19 IME preedit disables every global shortcut including Escape
    void imePreeditBlocksAllGlobalShortcuts() {
        MainFixture f;
        QVERIFY(f.init());

        f.window->setProperty("rightDrawerOpen", true);
        QQuickItem* search = f.findItem(QStringLiteral("topBarSearchField"));
        QVERIFY(search != nullptr);
        search->forceActiveFocus();
        f.waitSettled();

        QInputMethodEvent preeditEv(QStringLiteral("ni"), {});
        QCoreApplication::sendEvent(f.window, &preeditEv);
        f.waitSettled();

        QVERIFY(f.window->property("textInputFocused").toBool());
        QVERIFY(f.window->property("inputMethodComposing").toBool());
        QCOMPARE(f.findObject(QStringLiteral("shortcut_escape"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_mute"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_focusSearch"))->property("enabled").toBool(), false);
        QCOMPARE(f.findObject(QStringLiteral("shortcut_cycleFocusNext"))->property("enabled").toBool(), false);

        // Escape must not blur search or close the drawer while composing.
        f.press(Qt::Key_Escape);
        QCOMPARE(f.activeFocusName(), QStringLiteral("topBarSearchField"));
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);
        QCOMPARE(f.ctrl.toggleMuteCalls, 0);

        // Ending composition re-enables Escape.
        QInputMethodEvent endEv;
        QCoreApplication::sendEvent(f.window, &endEv);
        f.waitSettled();
        QVERIFY(!f.window->property("inputMethodComposing").toBool());
        QCOMPARE(f.findObject(QStringLiteral("shortcut_escape"))->property("enabled").toBool(), true);

        verifyNoWarnings(f.harness.warnings);
    }

    // #20 Dialog text field typing & Escape
    void dialogTextFieldTyping() {
        MainFixture f;
        QVERIFY(f.init());

        QVERIFY(QMetaObject::invokeMethod(f.window, "openPairingWizard"));
        f.waitSettled(25);
        QObject* wizard = f.findObject(QStringLiteral("pairingWizard"));
        QVERIFY(wizard != nullptr);
        QCOMPARE(wizard->property("opened").toBool(), true);

        QQuickItem* field = findFirstTextInput(wizard);
        QVERIFY2(field != nullptr, "no visible TextField in PairingWizard");
        field->forceActiveFocus();
        f.waitSettled();

        QVERIFY(f.window->property("textInputFocused").toBool());
        f.type(QStringLiteral("m"));
        QCOMPARE(field->property("text").toString(), QStringLiteral("m"));
        QCOMPARE(f.ctrl.toggleMuteCalls, 0);

        // Escape closes the wizard (one layer), leaving the desktop drawer open.
        f.window->setProperty("rightDrawerOpen", true);
        f.press(Qt::Key_Escape);
        QCOMPARE(wizard->property("opened").toBool(), false);
        QCOMPARE(f.window->property("rightDrawerOpen").toBool(), true);

        verifyNoWarnings(f.harness.warnings);
    }

    // #21 Static scan: no ad-hoc shortcut strings outside Shortcuts.qml
    void noAdHocShortcutStrings() {
        const QString qmlDir = QStringLiteral(PEERPOLIS_QML_DIR);
        QVERIFY2(QDir(qmlDir).exists(), qPrintable(qmlDir));

        const QRegularExpression adHocRe(QStringLiteral("\\b(Ctrl|Alt|Shift|Meta)\\+[A-Za-z0-9/?,.]"));
        QStringList violations;

        QDirIterator it(qmlDir, QStringList{QStringLiteral("*.qml")}, QDir::Files, QDirIterator::Subdirectories);
        while (it.hasNext()) {
            const QString path = it.next();
            if (path.endsWith(QStringLiteral("/Shortcuts.qml"))) continue;
            QFile file(path);
            QVERIFY(file.open(QIODevice::ReadOnly | QIODevice::Text));
            QTextStream in(&file);
            int lineNo = 0;
            while (!in.atEnd()) {
                ++lineNo;
                const QString line = in.readLine();
                const QRegularExpressionMatch m = adHocRe.match(line);
                if (m.hasMatch()) {
                    violations.append(QStringLiteral("%1:%2: %3").arg(path).arg(lineNo).arg(m.captured(0)));
                }
            }
        }
        QVERIFY2(violations.isEmpty(), qPrintable(violations.join(QStringLiteral("\n"))));
    }

    // #22 Dialog content
    void dialogContentMatchesRegistry() {
        Harness h;
        auto component = h.comp(QStringLiteral("KeyboardShortcutsDialog"));
        QVERIFY2(component->status() == QQmlComponent::Ready, qPrintable(component->errorString()));
        std::unique_ptr<QObject> dialog(component->create(h.engine.rootContext()));
        QVERIFY(dialog != nullptr);

        const QVariantList sections = dialog->property("shortcutSections").toList();
        QCOMPARE(sections.size(), 5);

        int totalRows = 0;
        bool downloadAlbumHasNote = false;
        bool downloadTrackHasNote = false;
        for (const QVariant& sVar : sections) {
            const QVariantMap sec = sVar.toMap();
            const QVariantList rows = sec.value(QStringLiteral("rows")).toList();
            totalRows += rows.size();
            for (const QVariant& rVar : rows) {
                const QVariantMap row = rVar.toMap();
                const QString id = row.value(QStringLiteral("id")).toString();
                const QString note = row.value(QStringLiteral("note")).toString();
                if (id == QStringLiteral("downloadAlbum") && !note.isEmpty()) downloadAlbumHasNote = true;
                if (id == QStringLiteral("downloadTrack") && !note.isEmpty()) downloadTrackHasNote = true;
            }
        }
        QCOMPARE(totalRows, 37);
        QVERIFY(downloadAlbumHasNote);
        QVERIFY(downloadTrackHasNote);
        QCOMPARE(dialog->property("accessibleName").toString(), dialog->property("title").toString());

        const QString footer = dialog->property("footerRuleText").toString();
        QVERIFY(footer.contains(QStringLiteral("Typing"), Qt::CaseInsensitive));
        QVERIFY(footer.contains(QStringLiteral("modal"), Qt::CaseInsensitive));
        QVERIFY(footer.contains(QStringLiteral("Escape"), Qt::CaseInsensitive));

        verifyNoWarnings(h.warnings);
    }
};

QTEST_MAIN(TestM16Shortcuts)
#include "test_m16_shortcuts.moc"
