// UI Milestone 61.2 offscreen tests: the one-release Transfers compatibility
// aliases introduced by UI M61 are retired. The surface is reachable only through
// the canonical "Transfers" route, component and shortcut id.
#include "test_keyboard_harness.h"

#include <QFileInfo>
#include <QQmlComponent>
#include <QQuickItem>
#include <QtTest/QtTest>

namespace {

bool componentResolves(const QString& typeName, QString* error = nullptr)
{
    m16::Harness harness;
    auto component = harness.comp(typeName);
    if (component->status() != QQmlComponent::Ready) {
        if (error != nullptr) *error = component->errorString();
        return false;
    }
    return true;
}

} // namespace

class TestM61_2Ui : public QObject {
    Q_OBJECT

private slots:
    void initTestCase() { QQuickStyle::setStyle(QStringLiteral("Basic")); }

    void downloadsViewSurfaceIsRetired();
    void canonicalShortcutAndRouteReachTheSurface();
    void shortcutRegistryIdRenamed();
};

void TestM61_2Ui::downloadsViewSurfaceIsRetired()
{
    QFileInfo alias(QStringLiteral(M24_SOURCE_DIR "/views/DownloadsView.qml"));
    QVERIFY2(!alias.exists(), "DownloadsView.qml must be deleted after UI M61.2");

    QString aliasError;
    QVERIFY2(!componentResolves(QStringLiteral("DownloadsView"), &aliasError),
             qPrintable(QStringLiteral("DownloadsView must no longer resolve: %1").arg(aliasError)));

    QString surfaceError;
    QVERIFY2(componentResolves(QStringLiteral("TransfersView"), &surfaceError),
             qPrintable(QStringLiteral("TransfersView must load: %1").arg(surfaceError)));
}

void TestM61_2Ui::canonicalShortcutAndRouteReachTheSurface()
{
    m16::MainFixture fixture;
    QVERIFY(fixture.init());

    fixture.press(Qt::Key_J, Qt::ControlModifier);
    QTRY_COMPARE(fixture.window->property("currentRoute").toMap()
                     .value(QStringLiteral("view")).toString(),
                 QStringLiteral("Transfers"));

    QQuickItem* surface = fixture.findItem(QStringLiteral("transfersView"));
    QVERIFY2(surface != nullptr, "the Transfers surface must exist under the canonical object name");
    QVERIFY2(surface->isVisible(), "Ctrl+J must show the Transfers surface");
    QVERIFY2(fixture.findObject(QStringLiteral("downloadsView")) == nullptr,
             "the retired downloadsView object name must not exist");

    QVERIFY2(fixture.findObject(QStringLiteral("shortcut_openTransfers")) != nullptr,
             "the Ctrl+J binding must use shortcut_openTransfers");
    QVERIFY2(fixture.findObject(QStringLiteral("shortcut_openDownloads")) == nullptr,
             "the retired shortcut_openDownloads binding must be gone");

    // A stale deep link redirects to Transfers instead of dead-ending.
    QVERIFY(fixture.navigateTo(QStringLiteral("Downloads")));
    QTRY_COMPARE(fixture.window->property("currentRoute").toMap()
                     .value(QStringLiteral("view")).toString(),
                 QStringLiteral("Transfers"));
    QVERIFY2(surface->isVisible(), "an old Downloads deep link must still show the surface");

    // The whole retired command namespace is unreachable from QML.
    for (const StubCoreBridge::Call& call : fixture.bridge.calls()) {
        QVERIFY2(!call.method.startsWith(QStringLiteral("downloads.")),
                 qPrintable(QStringLiteral("QML still calls the retired command %1").arg(call.method)));
    }
    m16::verifyNoWarnings(fixture.harness.warnings);
}

void TestM61_2Ui::shortcutRegistryIdRenamed()
{
    m16::Harness harness;
    QObject* shortcuts = harness.singleton(QStringLiteral("Shortcuts"));
    QVERIFY(shortcuts != nullptr);

    const QVariantList live = harness.call(QStringLiteral("Shortcuts"), QStringLiteral("sequences"),
                                           QVariant(QStringLiteral("openTransfers"))).toList();
    QVERIFY2(!live.isEmpty(), "openTransfers must keep a Ctrl+J sequence");
    QVERIFY2(live.first().toString().contains(QLatin1Char('J')),
             qPrintable(QStringLiteral("openTransfers sequence = %1").arg(live.first().toString())));

    const QVariantList gone = harness.call(QStringLiteral("Shortcuts"), QStringLiteral("sequences"),
                                           QVariant(QStringLiteral("openDownloads"))).toList();
    QVERIFY2(gone.isEmpty(), "the retired openDownloads shortcut id must not resolve");
    m16::verifyNoWarnings(harness.warnings);
}

QTEST_MAIN(TestM61_2Ui)
#include "test_m61_2_ui.moc"
