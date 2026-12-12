#include "PackageManagerDialog.h"
#include "LauncherSettings.h"
#include "PrivateTestSettings.h"

#include <QApplication>
#include <QDir>
#include <QComboBox>
#include <QDialogButtonBox>
#include <QKeyEvent>
#include <QLineEdit>
#include <QElapsedTimer>
#include <QFile>
#include <QLabel>
#include <QPushButton>
#include <QPointer>
#include <QTabBar>
#include <QTabWidget>
#include <QTableWidget>
#include <QTemporaryDir>
#include <QTextBrowser>
#include <QThread>
#include <cstdio>
#include <functional>

static bool waitUntil(const std::function<bool()> &predicate)
{
    QElapsedTimer elapsed;
    elapsed.start();
    while (!predicate() && elapsed.elapsed() < 5000) {
        QCoreApplication::processEvents();
        QThread::msleep(5);
    }
    return predicate();
}

static void pressEscape(QWidget &widget)
{
    QKeyEvent escape(QEvent::KeyPress, Qt::Key_Escape, Qt::NoModifier);
    QApplication::sendEvent(&widget, &escape);
}

static bool dismissCancelledInstallReconciliation(const QTemporaryDir &directory, bool useEscape)
{
    PackageManagerDialog dialog(directory.path());
    dialog.show();
    auto *tabs = dialog.findChild<QTabWidget *>();
    auto *install = dialog.findChild<QPushButton *>(QStringLiteral("installPackage"));
    auto *cancel = dialog.findChild<QPushButton *>(QStringLiteral("cancelPackageOperation"));
    auto *close = dialog.findChild<QPushButton *>(QStringLiteral("closePackageManager"));
    if (!tabs || !install || !cancel || !close)
        return false;

    tabs->setCurrentIndex(1);
    if (!waitUntil([&]() { return install->isEnabled(); }))
        return false;

    const auto holdInstall = directory.filePath(QStringLiteral("hold-install"));
    const auto holdReconciliation = directory.filePath(QStringLiteral("hold-reconciliation"));
    for (const auto &path : {holdInstall, holdReconciliation}) {
        QFile marker(path);
        if (!marker.open(QIODevice::WriteOnly))
            return false;
    }

    const auto installed = directory.filePath(QStringLiteral("installed-marker"));
    const auto reconciling = directory.filePath(QStringLiteral("reconciliation-started"));
    install->click();
    if (!waitUntil([&]() { return QFile::exists(installed) && cancel->isEnabled(); }))
        return false;

    cancel->click();
    if (!waitUntil([&]() { return QFile::exists(reconciling); }))
        return false;

    if (useEscape)
        pressEscape(dialog);
    else
        close->click();

    if (!waitUntil([&]() { return !dialog.isVisible(); }) || dialog.result() != QDialog::Rejected)
        return false;

    return QFile::remove(holdInstall) && QFile::remove(holdReconciliation)
        && QFile::remove(installed) && QFile::remove(reconciling);
}

int main(int argc, char **argv)
{
    QTemporaryDir directory;
    if (!directory.isValid()) {
        std::fprintf(stderr, "Could not create the package manager fixture directory\n");
        return 1;
    }

    const QByteArray fixtureHome = QFile::encodeName(directory.path());
    qputenv("HOME", fixtureHome);
    configurePrivateTestSettings(directory);
    QApplication app(argc, argv);
    QCoreApplication::setApplicationName(QStringLiteral("package-manager-test"));

    if (!hasPrivateAppConfig(directory)) {
        std::fprintf(stderr, "Package manager settings did not resolve inside the fixture directory\n");
        return 1;
    }

    const QString script = directory.filePath(QStringLiteral("dockpipe"));
    QFile file(script);
    if (!file.open(QIODevice::WriteOnly))
        return 1;
    file.write(R"SCRIPT(#!/bin/sh
case "$2" in
list)
    if [ -f hold-reconciliation ]; then
        touch reconciliation-started
        exec sleep 15
    fi
    if [ -f installed-marker ]; then
        echo '{"packages":[{"name":"installed-tool","kind":"workflow","version":"1.0.0","source":"System","removable":false},{"name":"remote-tool","title":"Example desktop workspace","catalog_type":"app","categories":["development"],"kind":"workflow","version":"1.2.3","size_bytes":2048,"source":"User","path":"/user/packages/workflows/dockpipe-workflow-remote-tool-1.2.3.tar.gz","removable":true}],"install_root":"/user/packages","warnings":[]}'
    else
        echo '{"packages":[{"name":"installed-tool","kind":"workflow","version":"1.0.0","source":"System","removable":false}],"install_root":"/user/packages","warnings":[]}'
    fi
    ;;
catalog)
    if [ -f slow-catalog ]; then
        exec sleep 10
    fi
    if [ -f provider-catalog ]; then
        echo '{"manifest":"https://example.com/pinned/store.json","platform":"test-platform","packages":[{"name":"example.tunnel","kind":"resolver","capability":"remote.edge","version":"1.0.0","sha256":"provider-digest","size_bytes":1073741824},{"name":"example.hosted","kind":"resolver","capability":"remote.broker","version":"1.0.0","sha256":"hosted-digest","size_bytes":-1},{"name":"unrelated","kind":"resolver","capability":"editor"},{"name":"misleading-workflow","kind":"workflow","capability":"remote.edge"}]}'
        exit 0
    fi
    echo '{"manifest":"https://example.com/pinned/store.json","platform":"test-platform","packages":[{"name":"remote-tool","title":"Example desktop workspace","catalog_type":"app","categories":["development"],"kind":"workflow","version":"1.2.3","sha256":"selection-digest","size_bytes":1572864}]}'
    ;;
install)
    printf '%s\n' "$@" > install-args
    touch installed-marker
    if [ -f hold-install ]; then
        exec sleep 15
    fi
    echo '{"path":"/user/packages/workflows/dockpipe-workflow-remote-tool-1.2.3.tar.gz"}'
    ;;
uninstall)
    printf '%s\n' "$@" > uninstall-args
    rm installed-marker
    echo '{"path":"/user/packages/workflows/dockpipe-workflow-remote-tool-1.2.3.tar.gz"}'
    ;;
esac
)SCRIPT");
    file.close();
    file.setPermissions(QFileDevice::ReadOwner | QFileDevice::WriteOwner | QFileDevice::ExeOwner);
    qputenv("DOCKPIPE_BIN", script.toUtf8());
    LauncherSettings settings;
    if (!settings.load() || settings.packageRemotes != QStringList{QStringLiteral("https://packages.dockpipe.com")}) {
        std::fprintf(stderr, "Package manager fixture did not start with default package remotes\n");
        return 1;
    }
    settings.packageRemotes = {QStringLiteral("https://example.com")};
    if (!settings.save()) {
        std::fprintf(stderr, "Could not save the package manager fixture settings\n");
        return 1;
    }
    PackageManagerDialog dialog(directory.path());
    dialog.show();
    auto *installed = dialog.findChild<QTableWidget *>(QStringLiteral("installedPackages"));
    auto *marketplace = dialog.findChild<QTableWidget *>(QStringLiteral("marketplacePackages"));
    auto *tabs = dialog.findChild<QTabWidget *>();
    auto *install = dialog.findChild<QPushButton *>(QStringLiteral("installPackage"));
    auto *status = dialog.findChild<QLabel *>(QStringLiteral("packageStatus"));
    auto *uninstall = dialog.findChild<QPushButton *>(QStringLiteral("uninstallPackage"));
    auto *cancel = dialog.findChild<QPushButton *>(QStringLiteral("cancelPackageOperation"));
    auto *refresh = dialog.findChild<QPushButton *>(QStringLiteral("refreshPackages"));
    auto *close = dialog.findChild<QPushButton *>(QStringLiteral("closePackageManager"));
    if (!waitUntil([&]() { return installed->rowCount() == 1 && marketplace->rowCount() == 1; })) {
        std::fprintf(stderr, "Package tables did not load\n");
        return 1;
    }
    auto *typeFilter = dialog.findChild<QComboBox *>(QStringLiteral("packageTypeFilter"));
    if (!typeFilter || marketplace->item(0, 0)->text() != QStringLiteral("Example desktop workspace")
        || marketplace->item(0, 2)->text() != QStringLiteral("App")) {
        std::fprintf(stderr, "Marketplace app title or display label is incorrect\n");
        return 1;
    }
    auto *paneTabs = dialog.findChild<QTabBar *>(QStringLiteral("packagePaneTabs"));
    auto *details = dialog.findChild<QTextBrowser *>(QStringLiteral("packageDetails"));
    dialog.resize(320, 620);
    QApplication::processEvents();
    if (dialog.width() != 320 || !paneTabs || !paneTabs->isVisible() || !details
        || !close || close->height() < 48 || refresh->height() < 48 || !installed->isColumnHidden(2)) {
        std::fprintf(stderr, "Compact Packages did not fit or reflow its catalog\n");
        return 1;
    }
    tabs->setCurrentIndex(1);
    paneTabs->setCurrentIndex(1);
    status->setText(QStringLiteral("The catalog is available. Use the details pane to review this package."));
    QApplication::processEvents();
    if (dialog.width() != 320 || !details->isVisible() || marketplace->isVisible()
        || !details->toPlainText().contains(QStringLiteral("Example desktop workspace"))) {
        std::fprintf(stderr, "Compact Packages did not retain access to the selected package details\n");
        return 1;
    }
    dialog.resize(1060, 680);
    QApplication::processEvents();
    if (paneTabs->isVisible() || !details->isVisible() || !marketplace->isVisible()
        || marketplace->isColumnHidden(2) || marketplace->currentRow() != 0)
        return 1;
    tabs->setCurrentIndex(0);

    typeFilter->setCurrentIndex(typeFilter->findData(QStringLiteral("app")));
    if (installed->rowCount() != 0 || marketplace->rowCount() != 1)
        return 1;
    typeFilter->setCurrentIndex(typeFilter->findData(QStringLiteral("integration")));
    if (marketplace->rowCount() != 0)
        return 1;
    typeFilter->setCurrentIndex(0);
    if (install->isVisible() || !uninstall->isVisible() || uninstall->isEnabled() || cancel->isVisible()) {
        std::fprintf(stderr, "Idle installed actions are misleading\n");
        return 1;
    }
    tabs->setCurrentIndex(1);
    if (marketplace->item(0, 4)->text() != QStringLiteral("1.5 MiB")
        || installed->item(0, 4)->text() != QStringLiteral("Not available")) {
        std::fprintf(stderr, "Package download size or missing-size fallback is incorrect\n");
        return 1;
    }
    if (!install->isEnabled())
        return 1;
    install->click();
    if (!waitUntil([&]() { return status->text().startsWith(QStringLiteral("Installed:")); }))
        return 1;
    QFile arguments(directory.filePath(QStringLiteral("install-args")));
    if (!arguments.open(QIODevice::ReadOnly))
        return 1;
    const QByteArray expected = "package\ninstall\n--remote\nhttps://example.com/pinned/store.json\n--kind\nworkflow\n--name\nremote-tool\n--sha256\nselection-digest\n";
    if (arguments.readAll() != expected) {
        std::fprintf(stderr, "Install did not pin the displayed selection\n");
        return 1;
    }
    if (!waitUntil([&]() { return installed->rowCount() == 2 && !cancel->isVisible(); }))
        return 1;
    if (installed->item(1, 4)->text() != QStringLiteral("2.0 KiB"))
        return 1;
    if (install->isEnabled() || install->text() != QStringLiteral("Installed")) {
        std::fprintf(stderr, "Marketplace still offers duplicate installation\n");
        return 1;
    }
    tabs->setCurrentIndex(0);
    installed->selectRow(1);
    if (!uninstall->isEnabled() || install->isVisible())
        return 1;
    uninstall->click();
    QPointer<QDialog> confirmation = qobject_cast<QDialog *>(QApplication::activeModalWidget());
    if (!confirmation || confirmation == &dialog)
        return 1;
    auto *dismissing = confirmation->findChild<QDialogButtonBox *>();
    if (!dismissing || !waitUntil([&]() { return dismissing->button(QDialogButtonBox::Cancel)->hasFocus(); }))
        return 1;
    pressEscape(*confirmation);
    if (!waitUntil([&]() { return confirmation.isNull(); })
        || QFile::exists(directory.filePath(QStringLiteral("uninstall-args"))) || installed->rowCount() != 2) {
        std::fprintf(stderr, "Dismissing uninstall confirmation changed installed packages\n");
        return 1;
    }
    uninstall->click();
    confirmation = qobject_cast<QDialog *>(QApplication::activeModalWidget());
    auto *confirmed = confirmation ? confirmation->findChild<QPushButton *>(QStringLiteral("dangerButton")) : nullptr;
    if (!confirmed)
        return 1;
    confirmed->click();
    if (!waitUntil([&]() { return installed->rowCount() == 1 && !cancel->isVisible(); }))
        return 1;
    QFile removedArguments(directory.filePath(QStringLiteral("uninstall-args")));
    if (!removedArguments.open(QIODevice::ReadOnly)
        || removedArguments.readAll() != "package\nuninstall\n--path\n/user/packages/workflows/dockpipe-workflow-remote-tool-1.2.3.tar.gz\n")
        return 1;
    tabs->setCurrentIndex(1);
    if (!install->isEnabled())
        return 1;
    QFile slowCatalog(directory.filePath(QStringLiteral("slow-catalog")));
    if (!slowCatalog.open(QIODevice::WriteOnly))
        return 1;
    slowCatalog.close();
    refresh->click();
    if (!cancel->isVisible() || !cancel->isEnabled())
        return 1;
    cancel->click();
    if (!waitUntil([&]() { return !cancel->isVisible() && status->text().contains(QStringLiteral("cancelled")); })) {
        std::fprintf(stderr, "Cancel failed to stop the operation and restore idle controls\n");
        return 1;
    }
    slowCatalog.remove();
    refresh->click();
    if (!waitUntil([&]() { return !cancel->isVisible() && marketplace->rowCount() == 1; }))
        return 1;
    const QString screenshot = qEnvironmentVariable("DOCKPIPE_PACKAGE_TEST_SCREENSHOT");
    if (!screenshot.isEmpty())
        dialog.grab().save(screenshot);
    QFile providerCatalog(directory.filePath(QStringLiteral("provider-catalog")));
    if (!providerCatalog.open(QIODevice::WriteOnly))
        return 1;
    providerCatalog.close();
    dialog.showRemoteProviders();
    refresh->click();
    if (!waitUntil([&]() { return marketplace->rowCount() == 2 && install->isEnabled(); })) {
        std::fprintf(stderr, "Provider catalog must include only remote resolver capabilities\n");
        return 1;
    }
    if (tabs->currentIndex() != 1)
        return 1;
    if (marketplace->item(0, 4)->text() != QStringLiteral("1.0 GiB")
        || marketplace->item(1, 4)->text() != QStringLiteral("Not available"))
        return 1;
    QString installedProvider;
    QObject::connect(&dialog, &PackageManagerDialog::packageInstalled, &dialog, [&](const QString &name) {
        installedProvider = name;
    });
    if (!screenshot.isEmpty())
        dialog.grab().save(screenshot + QStringLiteral("-providers.png"));
    install->click();
    if (!waitUntil([&]() { return installedProvider == QStringLiteral("example.tunnel"); }))
        return 1;
    arguments.close();
    if (!arguments.open(QIODevice::ReadOnly)
        || arguments.readAll() != "package\ninstall\n--remote\nhttps://example.com/pinned/store.json\n--kind\nresolver\n--name\nexample.tunnel\n--sha256\nprovider-digest\n") {
        std::fprintf(stderr, "Provider installation did not use the pinned package selection\n");
        return 1;
    }
    settings.packageRemotes.clear();
    if (!settings.save() || !LauncherSettings::current().packageRemotes.isEmpty())
        return 1;
    if (!waitUntil([&]() { return !cancel->isVisible(); }) || !slowCatalog.open(QIODevice::WriteOnly))
        return 1;
    slowCatalog.close();
    refresh->click();
    pressEscape(dialog);
    if (!dialog.isVisible() || !waitUntil([&]() { return !dialog.isVisible(); })
        || dialog.result() != QDialog::Rejected) {
        std::fprintf(stderr, "Dismissal did not wait for the active catalog command to cancel\n");
        return 1;
    }

    PackageManagerDialog providerAccepted(directory.path());
    providerAccepted.show();
    providerAccepted.accept();
    if (!waitUntil([&]() { return !providerAccepted.isVisible(); })
        || providerAccepted.result() != QDialog::Accepted) {
        std::fprintf(stderr, "Provider acceptance lost its result after stopping inventory refresh\n");
        return 1;
    }

    settings.packageRemotes = {QStringLiteral("https://example.com")};
    if (!settings.save() || !slowCatalog.remove() || !providerCatalog.remove()
        || !QFile::remove(directory.filePath(QStringLiteral("installed-marker"))))
        return 1;
    for (const bool useEscape : {false, true}) {
        if (!dismissCancelledInstallReconciliation(directory, useEscape)) {
            std::fprintf(stderr, "%s did not cancel inventory reconciliation after a partially applied install\n",
                         useEscape ? "Escape" : "Close");
            return 1;
        }
    }
    return 0;
}
