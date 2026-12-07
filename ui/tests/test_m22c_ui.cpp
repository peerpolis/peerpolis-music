// UI M22c — Choose Source dialog polish regressions:
// checkbox/label overlap, close-glyph sizing, centered loading spinner, and
// visible Debrid instant-cache information per source.
#include "stub_core_bridge.h"
#include "test_keyboard_harness.h"

#include <QFile>
#include <QFont>
#include <QJsonDocument>
#include <QJsonObject>
#include <QQuickItem>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QtTest/QtTest>

namespace {

const QString kAlbumMbid = QStringLiteral("alb-ready");
const QString kAlbumTitle = QStringLiteral("Discovery");

QQuickItem* findVisualByName(QQuickItem* root, const QString& name)
{
    if (root == nullptr) return nullptr;
    if (root->objectName() == name) return root;
    const auto children = root->childItems();
    for (QQuickItem* child : children) {
        if (QQuickItem* hit = findVisualByName(child, name)) return hit;
    }
    return nullptr;
}

QVariantMap loadFixtureData(const QString& fileName)
{
    const QString path = QStringLiteral(M22B_FIXTURE_DIR) + QLatin1Char('/') + fileName;
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly)) {
        qWarning("fixture missing: %s", qPrintable(path));
        return {};
    }
    return QJsonDocument::fromJson(file.readAll()).object().value(QStringLiteral("data")).toObject().toVariantMap();
}

bool openAlbum(m16::MainFixture& f)
{
    if (!f.init()) return false;
    if (!f.loadAlbum(kAlbumMbid, kAlbumTitle, 3)) return false;
    f.waitSettled(40);
    return f.findObject(QStringLiteral("albumSourcesDialog")) != nullptr;
}

bool openDialog(const m16::MainFixture& f)
{
    QObject* albumView = f.findObject(QStringLiteral("albumView"));
    if (albumView == nullptr) return false;
    if (!QMetaObject::invokeMethod(albumView, "chooseSource")) return false;
    f.waitSettled(40);
    QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
    return dialog != nullptr && dialog->property("opened").toBool();
}

bool replyWithFixture(m16::MainFixture& f, const QString& fixture, QVariantMap* out = nullptr)
{
    const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
    if (request.isEmpty()) return false;
    const QVariantMap data = loadFixtureData(fixture);
    if (data.isEmpty()) return false;
    if (out != nullptr) *out = data;
    f.bridge.reply(request, QStringLiteral("album.sources.resolve"), data);
    f.waitSettled(50);
    return true;
}

QQuickItem* visibleItem(QQuickWindow* window, const QString& name)
{
    QQuickItem* item = findVisualByName(window ? window->contentItem() : nullptr, name);
    return (item != nullptr && item->isVisible()) ? item : nullptr;
}

QString labelText(QQuickItem* item)
{
    return item != nullptr ? item->property("text").toString() : QString();
}

} // namespace

class TestM22cUi : public QObject {
    Q_OBJECT

private slots:
    void initTestCase()
    {
        QQuickStyle::setStyle(QStringLiteral("Basic"));
    }

    // The label must start after the indicator; a fixed small leftPadding drew
    // the text on top of the checkbox.
    void checkboxLabelsClearTheIndicator()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QVERIFY(replyWithFixture(f, QStringLiteral("resolve_ready_mixed.json")));

        auto assertClear = [&](const QString& name) {
            QQuickItem* check = visibleItem(f.window, name);
            QVERIFY2(check != nullptr, qPrintable(name + QStringLiteral(" not visible")));
            QQuickItem* indicator = check->property("indicator").value<QQuickItem*>();
            QQuickItem* content = check->property("contentItem").value<QQuickItem*>();
            QVERIFY2(indicator != nullptr, qPrintable(name + QStringLiteral(" indicator missing")));
            QVERIFY2(content != nullptr, qPrintable(name + QStringLiteral(" contentItem missing")));
            const qreal leftPadding = content->property("leftPadding").toReal();
            QVERIFY2(leftPadding >= indicator->width() - 0.5,
                     qPrintable(QStringLiteral("%1 label leftPadding=%2 indicator width=%3")
                                    .arg(name).arg(leftPadding).arg(indicator->width())));
            const QPointF origin = content->mapToItem(check, QPointF(0, 0));
            QVERIFY2(origin.x() + leftPadding >= indicator->width() - 0.5,
                     qPrintable(QStringLiteral("%1 text origin overlaps indicator").arg(name)));
        };
        assertClear(QStringLiteral("albumSourcesExternal"));

        // The fill-unmatched box only appears for a release with gaps.
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "selectSource", Q_ARG(QVariant, QStringLiteral("src_group"))));
        f.waitSettled(30);
        assertClear(QStringLiteral("albumSourcesFillUnmatched"));

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    // The × glyph should fill its button instead of being a tiny 15 px glyph in
    // the middle of a default-size ToolButton.
    void closeGlyphFillsButton()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QQuickItem* button = visibleItem(f.window, QStringLiteral("albumSourcesDismiss"));
        QVERIFY(button != nullptr);
        QVERIFY2(button->width() <= 40, "close button unexpectedly large");
        QVERIFY2(button->height() <= 40, "close button unexpectedly tall");
        QQuickItem* glyph = button->property("contentItem").value<QQuickItem*>();
        QVERIFY(glyph != nullptr);
        const QFont font = glyph->property("font").value<QFont>();
        QVERIFY2(font.pixelSize() >= 18,
                 qPrintable(QStringLiteral("close glyph pixelSize=%1").arg(font.pixelSize())));
        const QPointF glyphCenter = glyph->mapToItem(button, QPointF(glyph->width() / 2.0, glyph->height() / 2.0));
        QVERIFY2(qAbs(glyphCenter.x() - button->width() / 2.0) <= 4.0,
                 "close glyph is not horizontally centered in its button");
        QVERIFY2(qAbs(glyphCenter.y() - button->height() / 2.0) <= 4.0,
                 "close glyph is not vertically centered in its button");
        m16::verifyNoWarnings(f.harness.warnings);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    // Loading must show a large spinner centered in the popup body, and it must
    // be running (the previous 24 px spinner sat at the right of a text row).
    void loadingSpinnerCenteredAndRunning()
    {
        m16::MainFixture f;
        QObject* dialog = nullptr;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(dialog != nullptr);
        QCOMPARE(dialog->property("dialogState").toString(), QStringLiteral("loading"));

        QQuickItem* spinner = visibleItem(f.window, QStringLiteral("albumSourcesSpinner"));
        QVERIFY2(spinner != nullptr, "albumSourcesSpinner not visible while loading");
        QVERIFY2(spinner->width() >= 48 && spinner->height() >= 48,
                 qPrintable(QStringLiteral("spinner size=%1x%2").arg(spinner->width()).arg(spinner->height())));
        QCOMPARE(spinner->property("running").toBool(), true);

        const qreal dialogX = dialog->property("x").toReal();
        const qreal dialogWidth = dialog->property("width").toReal();
        const qreal dialogY = dialog->property("y").toReal();
        const QPointF center = spinner->mapToItem(f.window->contentItem(),
                                                 QPointF(spinner->width() / 2.0, spinner->height() / 2.0));
        QVERIFY2(qAbs(center.x() - (dialogX + dialogWidth / 2.0)) <= 12.0,
                 qPrintable(QStringLiteral("spinner not horizontally centered: %1 vs dialog center %2")
                                .arg(center.x()).arg(dialogX + dialogWidth / 2.0)));
        QVERIFY2(center.y() >= dialogY + 80.0,
                 qPrintable(QStringLiteral("spinner sits in the header: y=%1 dialogY=%2")
                                .arg(center.y()).arg(dialogY)));

        // The loading text is part of the centered block too.
        QQuickItem* loadingText = visibleItem(f.window, QStringLiteral("albumSourcesLoadingText"));
        QVERIFY(loadingText != nullptr);

        m16::verifyNoWarnings(f.harness.warnings);
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    // Every external source shows Debrid instant-cache status/provider info.
    void debridInfoVisiblePerSource()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));
        QVariantMap data;
        QVERIFY(replyWithFixture(f, QStringLiteral("resolve_ready_mixed.json"), &data));
        QVERIFY2(data.value(QStringLiteral("debrid_enabled")).toBool(),
                 "ready fixture must be generated with Debrid enabled");
        QVERIFY(data.value(QStringLiteral("debrid_providers_available")).toInt() >= 1);

        QQuickItem* debrid = visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_ext"));
        QVERIFY2(debrid != nullptr, "external source is missing its Debrid line");
        const QString text = labelText(debrid);
        QVERIFY2(text.contains(QStringLiteral("Debrid"), Qt::CaseInsensitive), qPrintable(text));
        QVERIFY2(text.contains(QStringLiteral("cached"), Qt::CaseInsensitive), qPrintable(text));
        QVERIFY2(text.contains(QStringLiteral("Real-Debrid")), qPrintable(text));
        QVERIFY2(debrid->height() > 0, "Debrid line collapsed to zero height");

        // Local/group sources do not get a Debrid line.
        QVERIFY(visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_local")) == nullptr);

        m16::verifyNoWarnings(f.harness.warnings);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    // When Debrid is off or unconfigured, the line explains it instead of
    // silently disappearing for every source.
    void debridUnavailableIsExplained()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));

        QVariantMap data = loadFixtureData(QStringLiteral("resolve_ready_mixed.json"));
        QVariantList sources = data.value(QStringLiteral("sources")).toList();
        for (int i = 0; i < sources.size(); ++i) {
            QVariantMap source = sources[i].toMap();
            if (source.value(QStringLiteral("source_id")).toString() == QStringLiteral("src_ext")) {
                // UI M33: the server states why a row cannot be checked; the dialog never
                // infers "disabled" from its own settings snapshot.
                source.insert(QStringLiteral("debrid_status"), QStringLiteral("unavailable"));
                source.insert(QStringLiteral("debrid_check_reason"), QStringLiteral("disabled"));
                source.remove(QStringLiteral("debrid_provider_name"));
                sources[i] = source;
            }
        }
        data.insert(QStringLiteral("sources"), sources);
        data.insert(QStringLiteral("debrid_enabled"), false);
        data.insert(QStringLiteral("debrid_providers_available"), 0);
        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVERIFY(!request.isEmpty());
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"), data);
        f.waitSettled(50);

        QQuickItem* debrid = visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_ext"));
        QVERIFY(debrid != nullptr);
        QVERIFY2(labelText(debrid).contains(QStringLiteral("unavailable"), Qt::CaseInsensitive),
                 qPrintable(labelText(debrid)));

        m16::verifyNoWarnings(f.harness.warnings);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }

    // UI M33: an empty or legacy status is unknown, never "not checked" or "not cached".
    void debridUnknownIsNeverNotChecked()
    {
        m16::MainFixture f;
        QVERIFY(openAlbum(f));
        QVERIFY(openDialog(f));

        QVariantMap data = loadFixtureData(QStringLiteral("resolve_ready_mixed.json"));
        QVariantList sources = data.value(QStringLiteral("sources")).toList();
        for (int i = 0; i < sources.size(); ++i) {
            QVariantMap source = sources[i].toMap();
            if (source.value(QStringLiteral("source_id")).toString() == QStringLiteral("src_ext")) {
                source.remove(QStringLiteral("debrid_status"));
                source.remove(QStringLiteral("debrid_provider_name"));
                source.remove(QStringLiteral("debrid_cloud_status"));
                source.remove(QStringLiteral("requires_debrid_cache"));
                sources[i] = source;
            }
        }
        data.insert(QStringLiteral("sources"), sources);
        const QString request = f.bridge.lastRequestIdFor(QStringLiteral("album.sources.resolve"));
        QVERIFY(!request.isEmpty());
        f.bridge.reply(request, QStringLiteral("album.sources.resolve"), data);
        f.waitSettled(50);

        QQuickItem* debrid = visibleItem(f.window, QStringLiteral("albumSourceDebrid_src_ext"));
        QVERIFY(debrid != nullptr);
        const QString text = labelText(debrid);
        QVERIFY2(text.contains(QStringLiteral("unknown"), Qt::CaseInsensitive), qPrintable(text));
        QVERIFY2(!text.contains(QStringLiteral("not checked"), Qt::CaseInsensitive), qPrintable(text));
        QVERIFY2(!text.contains(QStringLiteral("not cached"), Qt::CaseInsensitive), qPrintable(text));

        m16::verifyNoWarnings(f.harness.warnings);
        QObject* dialog = f.findObject(QStringLiteral("albumSourcesDialog"));
        QVERIFY(QMetaObject::invokeMethod(dialog, "close"));
        f.waitSettled(20);
    }
};

QTEST_MAIN(TestM22cUi)
#include "test_m22c_ui.moc"
