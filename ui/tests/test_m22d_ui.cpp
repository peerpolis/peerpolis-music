// UI M22d — shared modal shell geometry, modality and focus regressions.
//
// Every audited popup must be overlay-parented, centered on the window,
// inside the window, and at least its responsive minimum. These assertions
// fail on the pre-M22d dialogs (parent-sized / parent-centered popups).
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QFile>
#include <QJsonDocument>
#include <QJsonObject>

#include <QFont>
#include <QQuickItem>
#include <QQuickWindow>
#include <QtTest/QtTest>

namespace {

QString activeFocusName(QQuickWindow* window)
{
    QQuickItem* item = window ? window->activeFocusItem() : nullptr;
    while (item && item->objectName().isEmpty()) item = item->parentItem();
    return item ? item->objectName() : QString();
}

struct Geometry {
    qreal x = 0;
    qreal y = 0;
    qreal width = 0;
    qreal height = 0;
};

QQuickItem* itemIn(QObject* popup, const QString& name)
{
    return popup ? popup->findChild<QQuickItem*>(name) : nullptr;
}

Geometry popupGeometry(QObject* popup)
{
    Geometry g;
    if (popup == nullptr) return g;
    g.x = popup->property("x").toReal();
    g.y = popup->property("y").toReal();
    g.width = popup->property("width").toReal();
    g.height = popup->property("height").toReal();
    return g;
}

void verifyOverlayGeometry(const m16::MainFixture& f, QObject* popup, const QString& name,
                           qreal minWidth, qreal minHeight)
{
    QVERIFY2(popup != nullptr, qPrintable(name + QStringLiteral(" not found")));
    QCOMPARE(popup->property("opened").toBool(), true);

    // The popup must be parented to the window overlay, not to a view/delegate.
    QQuickItem* parentItem = popup->property("parent").value<QQuickItem*>();
    QVERIFY2(parentItem != nullptr, qPrintable(name + QStringLiteral(" has no overlay parent")));
    QVERIFY2(qAbs(parentItem->width() - f.window->width()) <= 2.0,
             qPrintable(QStringLiteral("%1 parent width %2 != window %3")
                            .arg(name).arg(parentItem->width()).arg(f.window->width())));
    QVERIFY2(qAbs(parentItem->height() - f.window->height()) <= 2.0,
             qPrintable(QStringLiteral("%1 parent height %2 != window %3")
                            .arg(name).arg(parentItem->height()).arg(f.window->height())));

    const Geometry g = popupGeometry(popup);
    const qreal winW = f.window->width();
    const qreal winH = f.window->height();
    const qreal allowedW = qMax(240.0, winW - 2 * 24);
    const qreal allowedH = qMax(240.0, winH - 2 * 24);
    const qreal wantedW = qMin(minWidth, allowedW);
    const qreal wantedH = qMin(minHeight, allowedH);

    QVERIFY2(g.width >= wantedW - 0.5,
             qPrintable(QStringLiteral("%1 width %2 < minimum %3")
                            .arg(name).arg(g.width).arg(wantedW)));
    QVERIFY2(g.height >= wantedH - 0.5,
             qPrintable(QStringLiteral("%1 height %2 < minimum %3")
                            .arg(name).arg(g.height).arg(wantedH)));
    QVERIFY2(g.x >= -1.0 && g.y >= -1.0,
             qPrintable(QStringLiteral("%1 starts outside window x=%2 y=%3")
                            .arg(name).arg(g.x).arg(g.y)));
    QVERIFY2(g.x + g.width <= winW + 1.5,
             qPrintable(QStringLiteral("%1 right edge %2 > window %3")
                            .arg(name).arg(g.x + g.width).arg(winW)));
    QVERIFY2(g.y + g.height <= winH + 1.5,
             qPrintable(QStringLiteral("%1 bottom edge %2 > window %3")
                            .arg(name).arg(g.y + g.height).arg(winH)));
    QVERIFY2(qAbs((g.x + g.width / 2) - winW / 2) <= 24.0,
             qPrintable(QStringLiteral("%1 horizontally off-center: %2 vs %3")
                            .arg(name).arg(g.x + g.width / 2).arg(winW / 2)));
    QVERIFY2(qAbs((g.y + g.height / 2) - winH / 2) <= 24.0,
             qPrintable(QStringLiteral("%1 vertically off-center: %2 vs %3")
                            .arg(name).arg(g.y + g.height / 2).arg(winH / 2)));
}

} // namespace

class TestM22dUi : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    // The named failing-first regression: every audited popup is overlay-correct
    // at narrow, medium and large window sizes.
    void m22d_popups_use_overlay_geometry()
    {
        m16::MainFixture f;
        QVERIFY(f.init());

        struct WindowSize { int width; int height; };
        const WindowSize sizes[] = { { 480, 800 }, { 1024, 768 }, { 1920, 1080 } };
        for (const WindowSize& size : sizes) {
            f.window->resize(size.width, size.height);
            f.waitSettled(80);

            // Archive (Addons instance).
            QObject* archive = f.findObject(QStringLiteral("addonsArchiveDialog"));
            QVERIFY2(archive != nullptr, "addonsArchiveDialog missing");
            QVERIFY(QMetaObject::invokeMethod(archive, "openDialog"));
            f.waitSettled(60);
            verifyOverlayGeometry(f, archive, QStringLiteral("addonsArchiveDialog"), 360, 480);
            QQuickItem* archiveBody = itemIn(archive, QStringLiteral("archiveDialogBody"));
            QQuickItem* shellBody = f.findItem(QStringLiteral("overlayPanelBodyHost"));
            QVERIFY(archiveBody != nullptr && archiveBody->isVisible() && archiveBody->height() > 0);
            QQuickItem* archiveClose = itemIn(archive, QStringLiteral("archiveDialogClose"));
            QVERIFY(archiveClose != nullptr && archiveClose->isVisible());
            QVERIFY(QMetaObject::invokeMethod(archive, "close"));
            f.waitSettled(30);

            // Debrid source config.
            QObject* debrid = f.findObject(QStringLiteral("debridSourceConfigDialog"));
            QVERIFY2(debrid != nullptr, "debridSourceConfigDialog missing");
            QVERIFY(QMetaObject::invokeMethod(debrid, "openWith", Q_ARG(QVariant, QVariantMap {})));
            f.waitSettled(60);
            verifyOverlayGeometry(f, debrid, QStringLiteral("debridSourceConfigDialog"), 360, 420);
            QQuickItem* debridBody = itemIn(debrid, QStringLiteral("debridSourceConfigBody"));
            QVERIFY(debridBody != nullptr && debridBody->isVisible() && debridBody->height() > 0);
            QVERIFY(itemIn(debrid, QStringLiteral("debridSourceConfigDialogClose")) != nullptr);
            QVERIFY(QMetaObject::invokeMethod(debrid, "close"));
            f.waitSettled(30);

            // Source peer (declared inside the Sources drawer).
            QObject* sourcesPanel = f.findObject(QStringLiteral("sourcesPanel"));
            QVERIFY(sourcesPanel != nullptr);
            QObject* sourcePeer = sourcesPanel->findChild<QObject*>(QStringLiteral("sourcePeerDialog"));
            QVERIFY2(sourcePeer != nullptr, "sourcePeerDialog missing");
            QVERIFY(QMetaObject::invokeMethod(sourcePeer, "open"));
            f.waitSettled(60);
            verifyOverlayGeometry(f, sourcePeer, QStringLiteral("sourcePeerDialog"), 360, 460);
            QQuickItem* sourcePeerBody = itemIn(sourcePeer, QStringLiteral("sourcePeerDialogBody"));
            QVERIFY(sourcePeerBody != nullptr && sourcePeerBody->isVisible());
            QVERIFY2(sourcePeerBody->height() > 120,
                     qPrintable(QStringLiteral("source peer body height %1").arg(sourcePeerBody->height())));
            QVERIFY(itemIn(sourcePeer, QStringLiteral("sourcePeerDialogClose")) != nullptr);
            QVERIFY(QMetaObject::invokeMethod(sourcePeer, "close"));
            f.waitSettled(30);

            // Downloads confirmations.
            QObject* removeConfirm = f.findObject(QStringLiteral("downloadRemoveConfirm"));
            QVERIFY2(removeConfirm != nullptr, "downloadRemoveConfirm missing");
            QVERIFY(QMetaObject::invokeMethod(removeConfirm, "open"));
            verifyOverlayGeometry(f, removeConfirm, QStringLiteral("downloadRemoveConfirm"), 320, 0);
            QVERIFY(itemIn(removeConfirm, QStringLiteral("downloadRemoveConfirmClose")) != nullptr);
            QVERIFY(QMetaObject::invokeMethod(removeConfirm, "close"));
            f.waitSettled(30);

            QObject* clearConfirm = f.findObject(QStringLiteral("downloadsClearConfirm"));
            QVERIFY2(clearConfirm != nullptr, "downloadsClearConfirm missing");
            QVERIFY(QMetaObject::invokeMethod(clearConfirm, "open"));
            f.waitSettled(50);
            verifyOverlayGeometry(f, clearConfirm, QStringLiteral("downloadsClearConfirm"), 320, 0);
            QVERIFY(QMetaObject::invokeMethod(clearConfirm, "close"));
            f.waitSettled(30);

            // Nested auto-cache prompt: it is a child of the archive dialog and
            // must open over the window overlay after the archive is visible.
            QVERIFY(QMetaObject::invokeMethod(archive, "openDialog"));
            f.waitSettled(60);
            QObject* prompt = archive->findChild<QObject*>(QStringLiteral("archiveAutoCachePrompt"));
            QVERIFY2(prompt != nullptr, "archiveAutoCachePrompt missing");
            QVERIFY(QMetaObject::invokeMethod(archive, "openAutoCachePrompt"));
            f.waitSettled(50);
            verifyOverlayGeometry(f, prompt, QStringLiteral("archiveAutoCachePrompt"), 320, 0);
            QVERIFY(itemIn(prompt, QStringLiteral("archiveAutoCacheCancel")) != nullptr);
            QVERIFY(QMetaObject::invokeMethod(prompt, "close"));
            f.waitSettled(30);
            QVERIFY(QMetaObject::invokeMethod(archive, "close"));
            f.waitSettled(30);
        }
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // Real call site: the source peer dialog used to be centered on the 268 px
    // drawer and clipped; it must use the window width and scroll its body.
    void sourcePeerDialogFromDrawerHasUsableWidth()
    {
        m16::MainFixture f;
        QVERIFY(f.init());
        f.window->resize(1024, 768);
        f.waitSettled(80);
        QObject* sourcePanel = f.findObject(QStringLiteral("sourcesPanel"));
        QVERIFY(sourcePanel != nullptr);
        QObject* dialog = sourcePanel->findChild<QObject*>(QStringLiteral("sourcePeerDialog"));
        QVERIFY(dialog != nullptr);
        QVERIFY(QMetaObject::invokeMethod(dialog, "open"));
        f.waitSettled(80);
        verifyOverlayGeometry(f, dialog, QStringLiteral("sourcePeerDialog"), 360, 460);
        QVERIFY(dialog->property("width").toReal() >= 360.0);
        QQuickItem* body = itemIn(dialog, QStringLiteral("sourcePeerDialogBody"));
        QVERIFY(body != nullptr && body->height() > 120);
        QQuickItem* ask = itemIn(dialog, QStringLiteral("sourcePeerDialogAsk"));
        QVERIFY(ask != nullptr && ask->isVisible());
        QCOMPARE(activeFocusName(f.window), QStringLiteral("sourcePeerDialogPeerIdField"));
        const QPointF askCenter = ask->mapToItem(f.window->contentItem(),
                                                 QPointF(ask->width() / 2, ask->height() / 2));
        const Geometry g = popupGeometry(dialog);
        QVERIFY2(askCenter.x() >= g.x && askCenter.x() <= g.x + g.width,
                 "Ask action is outside the popup width");
        QVERIFY2(askCenter.y() >= g.y && askCenter.y() <= g.y + g.height,
                 "Ask action is outside the popup height");
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // Archive uses a split at desktop widths and stacks below 760 px so the
    // detail pane never collapses to zero.
    void archiveDialogResponsiveSplit()
    {
        m16::MainFixture f;
        QVERIFY(f.init());
        QObject* archive = f.findObject(QStringLiteral("addonsArchiveDialog"));
        QVERIFY(archive != nullptr);

        f.window->resize(1024, 768);
        f.waitSettled(80);
        QVERIFY(QMetaObject::invokeMethod(archive, "openDialog"));
        f.waitSettled(80);
        QQuickItem* itemPane = itemIn(archive, QStringLiteral("archiveDialogItemPane"));
        QQuickItem* detailPane = itemIn(archive, QStringLiteral("archiveDialogDetailPane"));
        QVERIFY(itemPane != nullptr && detailPane != nullptr);
        QVERIFY2(itemPane->width() > 0 && itemPane->height() > 0, "archive item pane collapsed");
        QVERIFY2(detailPane->width() > 0 && detailPane->height() > 0, "archive detail pane collapsed");
        QVERIFY(QMetaObject::invokeMethod(archive, "close"));
        f.waitSettled(30);

        f.window->resize(480, 800);
        f.waitSettled(80);
        QVERIFY(QMetaObject::invokeMethod(archive, "openDialog"));
        f.waitSettled(80);
        itemPane = itemIn(archive, QStringLiteral("archiveDialogItemPane"));
        detailPane = itemIn(archive, QStringLiteral("archiveDialogDetailPane"));
        QVERIFY(itemPane != nullptr && detailPane != nullptr);
        QVERIFY2(itemPane->width() > 0 && itemPane->height() > 0, "stacked archive item pane collapsed");
        QVERIFY2(detailPane->width() > 0 && detailPane->height() > 0, "stacked archive detail pane collapsed");
        QVERIFY(QMetaObject::invokeMethod(archive, "close"));
        f.waitSettled(30);
        m16::verifyNoWarnings(f.harness.warnings);
    }

    // Modality, initial focus and Escape are shared by the shell.
    void m22d_popups_shareModalityModel()
    {
        m16::MainFixture f;
        QVERIFY(f.init());
        f.window->resize(1024, 768);
        f.waitSettled(80);

        QObject* archive = f.findObject(QStringLiteral("addonsArchiveDialog"));
        QVERIFY(archive != nullptr);
        QVERIFY(archive->property("modal").toBool());
        QVERIFY(QMetaObject::invokeMethod(archive, "openDialog"));
        f.waitSettled(100);
        QCOMPARE(activeFocusName(f.window), QStringLiteral("archiveSearchField"));
        QTest::keyClick(f.window, Qt::Key_Escape);
        f.waitSettled(60);
        QCOMPARE(archive->property("opened").toBool(), false);

        QObject* debrid = f.findObject(QStringLiteral("debridSourceConfigDialog"));
        QVERIFY(debrid != nullptr);
        QVERIFY(QMetaObject::invokeMethod(debrid, "openWith", Q_ARG(QVariant, QVariantMap {})));
        f.waitSettled(100);
        QCOMPARE(activeFocusName(f.window), QStringLiteral("debridSourceConfigEnabled"));
        QTest::keyClick(f.window, Qt::Key_Escape);
        f.waitSettled(60);
        QCOMPARE(debrid->property("opened").toBool(), false);

        QVERIFY(QMetaObject::invokeMethod(archive, "openDialog"));
        f.waitSettled(60);
        QObject* prompt = archive->findChild<QObject*>(QStringLiteral("archiveAutoCachePrompt"));
        QVERIFY(prompt != nullptr);
        QVERIFY(QMetaObject::invokeMethod(archive, "openAutoCachePrompt"));
        f.waitSettled(100);
        QCOMPARE(activeFocusName(f.window), QStringLiteral("archiveAutoCacheCancel"));
        QTest::keyClick(f.window, Qt::Key_Escape);
        f.waitSettled(60);
        QCOMPARE(prompt->property("opened").toBool(), false);

        m16::verifyNoWarnings(f.harness.warnings);
    }

    // The repaired Choose Source dialog keeps its M22b geometry through the
    // shell migration.
    void albumSourcesDialogKeepsOverlayGeometry()
    {
        m16::MainFixture f;
        QVERIFY(f.init());
        QVERIFY(f.loadAlbum(QStringLiteral("alb-ready"), QStringLiteral("Discovery"), 3));
        f.window->resize(1024, 768);
        f.waitSettled(80);
        QObject* albumView = f.findObject(QStringLiteral("albumView"));
        QVERIFY(albumView != nullptr);
        QVERIFY(QMetaObject::invokeMethod(albumView, "chooseSource"));
        f.waitSettled(80);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY2(dialog != nullptr, "albumSourcesDialog missing");
        QVERIFY(dialog->property("opened").toBool());
        verifyOverlayGeometry(f, dialog, QStringLiteral("albumSourcesDialog"), 320, 360);
        // UI M39: Overlay.modal backdrop must render dark translucent scrim, never green fallback.
        {
            QQmlComponent probeComp(&f.harness.engine);
            probeComp.setData("import QtQuick\nimport PeerPolis.Music\nRectangle { color: Theme.tintColor(Theme.bgCanvas, 0.55) }", QUrl());
            std::unique_ptr<QObject> probeObj(probeComp.create());
            QVERIFY(probeObj != nullptr);
            const QColor scrim = probeObj->property("color").value<QColor>();
            QCOMPARE(scrim.red(), scrim.green());
            QCOMPARE(scrim.green(), scrim.blue());
            QVERIFY(scrim.red() < 30 && scrim.alphaF() > 0.4);
        }
        const QString resolveRequest = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVERIFY(!resolveRequest.isEmpty());
        QFile fixture(QStringLiteral(M22B_FIXTURE_DIR "/resolve_ready_mixed.json"));
        QVERIFY2(fixture.open(QIODevice::ReadOnly), "resolve fixture missing");
        const QVariantMap envelope = QJsonDocument::fromJson(fixture.readAll()).object().toVariantMap();
        f.bridge.reply(resolveRequest, QStringLiteral("album.sources.resolve"),
                       envelope.value(QStringLiteral("data")).toMap());
        f.waitSettled(80);
        QQuickItem* list = f.findItem(QStringLiteral("albumSourcesList"));
        QVERIFY(list != nullptr && list->width() > 0 && list->height() >= 160);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(30);
        m16::verifyNoWarnings(f.harness.warnings);
    }
};

QTEST_MAIN(TestM22dUi)
#include "test_m22d_ui.moc"
