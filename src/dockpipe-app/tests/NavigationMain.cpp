#include "LauncherSettings.h"
#include "MainWindow.h"
#include "Theme.h"

#include <QApplication>
#include <QDir>
#include <QSettings>
#include <QStandardPaths>
#include <QTemporaryDir>
#include <cstdio>

int testPackageNavigation(MainWindow &window, const QString &route);

namespace {
int respondToLauncher(int argc, char **argv)
{
    if (argc >= 3 && QByteArray(argv[1]) == "catalog" && QByteArray(argv[2]) == "list") {
        std::puts(R"JSON(
{
    "workflows": [{"workflow_id":"example-notes","display_name":"Notes","config_path":"/notes.yml"}],
    "resolver_details": [{
        "name":"example.provider",
        "title":"Notes provider",
        "surface":{
            "schema":1,
            "id":"example.notes",
            "title":"Example Notes",
            "snapshot":"/inventory.yml",
            "actions":[{
                "id":"open-on-navigation.notes",
                "title":"Open notes",
                "scope":"surface",
                "workflow_id":"example-notes"
            }]
        }
    }]
}
)JSON");
    } else if (argc >= 3 && QByteArray(argv[1]) == "--workflow-file") {
        if (QDir::fromNativeSeparators(QString::fromLocal8Bit(argv[2])) != "/inventory.yml")
            return 1;
        std::puts(R"(::dockpipe-surface::{"schema":1,"kind":"snapshot","resources":[]})");
    } else {
        std::puts("{}");
    }
    return 0;
}
}

int main(int argc, char **argv)
{
    if (argc != 2 || !QByteArray(argv[1]).startsWith("--package-route="))
        return respondToLauncher(argc, argv);

    QTemporaryDir project;
    if (!project.isValid()) {
        std::fprintf(stderr, "Navigation fixture directory failed: %s\n", qPrintable(project.errorString()));
        return 1;
    }
    QStandardPaths::setTestModeEnabled(true);
    qputenv("XDG_CONFIG_HOME", project.filePath("settings").toUtf8());
    qputenv("DOCKPIPE_GLOBAL_ROOT", project.filePath("global").toUtf8());

    QApplication app(argc, argv);
    app.setOrganizationName("DockpipeNavigationTest");
    app.setApplicationName(QDir(project.path()).dirName());
    QSettings::setDefaultFormat(QSettings::IniFormat);
    QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, project.filePath("preferences"));
    if (!qputenv("DOCKPIPE_BIN", app.applicationFilePath().toUtf8())) {
        std::fputs("Cannot select the navigation fixture executable\n", stderr);
        return 1;
    }
    applyDockpipeLauncherTheme(app);

    LauncherSettings settings;
    settings.projectFolder = project.path();
    settings.uiMode = "advanced";
    settings.thirdPartyDisclaimerDismissed = true;
    if (!settings.save()) {
        std::fprintf(stderr, "Navigation settings save failed: %s\n", qPrintable(LauncherSettings::filePath()));
        return 1;
    }

    MainWindow window;
    window.resize(1380, 900);
    window.show();
    return testPackageNavigation(window, app.arguments().at(1).section('=', 1));
}
