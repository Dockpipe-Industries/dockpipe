#pragma once

#include "DockpipeChoices.h"
#include "FileExplorerView.h"
#include "LauncherDisplayPackage.h"
#include "PackageDisplayWidget.h"
#include <QCoreApplication>
#include <QElapsedTimer>
#include <QFutureWatcher>
#include <QFileInfo>
#include <QtConcurrent/QtConcurrentRun>
#include <QSet>
#include <QDialog>
#include <QDir>
#include <QJsonArray>
#include <QListView>
#include <QMenu>
#include <QPersistentModelIndex>
#include <QPointer>
#include <QMessageBox>
#include <QPluginLoader>
#include <QRegularExpression>
#include <QTreeView>
#include <QUuid>
#include <QVBoxLayout>

namespace packagewidgets {
struct Contribution {
    QString id;
    QString title;
    QString description;
    QString library;
    QStringList patterns;
    bool directories;
    QString package;

    PackageDisplayMeta display(const QString &root, const QString &selected = {}) const
    {
        PackageDisplayMeta meta;
        meta.id = id;
        meta.title = title;
        meta.nativePackage.interfaceVersion = 1;
        meta.nativePackage.packageRoot = QFileInfo(library).absolutePath();
        meta.nativePackage.libraries.insert(PackageDisplayWidget::platformName(), library);
        meta.leaseId = QUuid::createUuid().toString();
        meta.options = {{"id", id}, {"root", root}, {"selected", selected},
                        {"cli", DockpipeChoices::operatorDockpipeBinary()}};

        return meta;
    }
};

// Trusted operator installation only. Never search project directories for native code.
inline QList<Contribution> discover(const QString &section)
{
    const auto path = qEnvironmentVariable("DOCKPIPE_WIDGET_DIRECTORY",
        QDir(QCoreApplication::applicationDirPath()).absoluteFilePath("../lib/dockpipe/widgets"));

    QList<Contribution> entries;
    if (!QDir::isAbsolutePath(path) || !QFileInfo(path).isDir())
        return entries;

    const QDir directory(path);
    const QRegularExpression validId("^[a-z][a-z0-9-]{0,30}\\.[a-z][a-z0-9-]{0,30}$");
    QSet<QString> seen;

    for (const auto &file : directory.entryInfoList(QDir::Files | QDir::NoSymLinks)) {
        if (!QLibrary::isLibrary(file.fileName()))
            continue;

        const auto metadata = QPluginLoader(file.absoluteFilePath()).metaData();
        const auto descriptor = metadata.value("MetaData").toObject();
        if (metadata.value("IID") != LauncherDisplayPackage_iid ||
            descriptor.value("widget_contract").toInt() != 1 || descriptor.value("display_abi").toInt() != 1)
            continue;

        for (const auto &item : descriptor.value(section).toArray()) {
            const auto spec = item.toObject();
            const auto id = spec.value("id").toString();
            const auto title = spec.value("title").toString();
            if (!validId.match(id).hasMatch() || seen.contains(id) || title.isEmpty() || title.size() > 80)
                continue;

            seen.insert(id);
            QStringList patterns;

            for (const auto &pattern : spec.value("patterns").toArray())
                patterns.append(pattern.toString());

            entries.append({id, title, spec.value("description").toString().left(240),
                            file.absoluteFilePath(), patterns, spec.value("directories").toBool(),
                            spec.value("package").toString()});
        }
    }

    return entries;
}

// A single in-flight scan per section serves every view. Only the GUI thread
// reads the snapshot. Workers have no references to widgets or their owners.
class Catalog final : public QObject {
public:
    explicit Catalog(QString section)
        : QObject(QCoreApplication::instance()), section(std::move(section))
    {
        connect(&scan, &QFutureWatcher<QList<Contribution>>::finished, this, [this] {
            entries = scan.result();
            age.start();
            pending = false;
        });

        refresh();
    }

    void refresh()
    {
        if (pending || (age.isValid() && age.elapsed() < 5000))
            return;

        pending = true;
        scan.setFuture(QtConcurrent::run([name = section] {
            return discover(name);
        }));
    }

    QString section;
    QList<Contribution> entries;
    QFutureWatcher<QList<Contribution>> scan;
    QElapsedTimer age;
    bool pending = false;
};

inline Catalog &catalogFor(const QString &section)
{
    static QHash<QString, Catalog *> catalogs;

    auto &entry = catalogs[section];
    if (!entry)
        entry = new Catalog(section);

    return *entry;
}

inline QList<Contribution> catalog(const QString &section)
{
    auto &snapshot = catalogFor(section);
    snapshot.refresh();
    return snapshot.entries;
}

inline Contribution application(const QJsonObject &record)
{
    const auto name = record.value("name").toString();
    if (name.isEmpty() || !record.value("standalone").toBool())
        return {};

    for (const auto &entry : catalog("applications"))
        if (entry.package == name)
            return entry;

    return {};
}

inline void openApplication(QWidget *parent, const QJsonObject &record, const QString &root)
{
    const auto entry = application(record);
    const auto archive = record.value("path").toString();
    if (entry.id.isEmpty() || archive.isEmpty())
        return;

    QDialog dialog(parent);
    dialog.setWindowTitle(entry.title);
    dialog.resize(1180, 740);

    auto layout = new QVBoxLayout(&dialog);
    layout->setContentsMargins(0, 0, 0, 0);

    auto display = new PackageDisplayWidget(&dialog);
    auto meta = entry.display(root);
    meta.options.insert("package", entry.package);
    meta.options.insert("archive", archive);
    display->setDisplay(meta);
    layout->addWidget(display);
    dialog.exec();
}

struct Selection {
    QString root;
    QString path;
};

struct FileActionTarget {
    QString root;
    QString path;
    QString name;
    bool directory = false;
};

inline FileActionTarget resolveFileAction(const Selection &selection)
{
    const auto root = QFileInfo(selection.root).canonicalFilePath();
    const auto path = QFileInfo(selection.path).canonicalFilePath();
    if (root.isEmpty() || path.isEmpty())
        return {};

    const auto relative = QDir(root).relativeFilePath(path);
    if (relative == ".." || relative.startsWith("../") || QDir::isAbsolutePath(relative))
        return {};

    const QFileInfo file(path);
    return {root, path, file.fileName(), file.isDir()};
}

template<typename Current>
void showFileActions(QAbstractItemView *view, const FileActionTarget &target, const QPoint &position, Current current)
{
    QMenu menu(view);
    const auto root = target.root;
    const auto selected = target.path;

    for (const auto &entry : catalog("file_actions")) {
        if (target.directory ? !entry.directories : !QDir::match(entry.patterns, target.name))
            continue;

        auto action = menu.addAction(entry.title);
        QObject::connect(action, &QAction::triggered, view, [view, root, selected, entry, current] {
            if (!current())
                return;

            QMessageBox prompt(QMessageBox::Question, entry.title,
                QObject::tr("Open %1 with the installed native package %2?\n%3")
                    .arg(selected, entry.id, entry.library), QMessageBox::Yes | QMessageBox::No, view);

            prompt.setTextFormat(Qt::PlainText);
            prompt.setDefaultButton(QMessageBox::No);
            if (prompt.exec() != QMessageBox::Yes || !current())
                return;

            QDialog dialog(view);
            dialog.setWindowTitle(entry.title);
            dialog.resize(1160, 720);

            auto layout = new QVBoxLayout(&dialog);
            layout->setContentsMargins(0, 0, 0, 0);

            auto display = new PackageDisplayWidget(&dialog);
            display->setDisplay(entry.display(root, selected));
            layout->addWidget(display);
            dialog.exec();
        });
    }

    if (!menu.isEmpty())
        menu.exec(position);
}

template<typename Resolve>
void attach(FileExplorerView *explorer, Resolve resolve)
{
    catalogFor("file_actions").refresh();

    auto attachView = [resolve](QAbstractItemView *view) {
        view->setContextMenuPolicy(Qt::CustomContextMenu);
        QObject::connect(view, &QWidget::customContextMenuRequested, view, [view, resolve](const QPoint &point) {
            const auto request = QUuid::createUuid();
            view->setProperty("packageMenuRequest", request);
            const QPersistentModelIndex index(view->indexAt(point));
            const auto selection = resolve(index);
            if (selection.root.isEmpty() || selection.path.isEmpty())
                return;

            const auto position = view->viewport()->mapToGlobal(point);
            const auto current = [guard = QPointer<QAbstractItemView>(view), request, point, index, selection, resolve] {
                if (!guard || !guard->isVisible() || guard->property("packageMenuRequest").toUuid() != request)
                    return false;

                const auto active = guard->indexAt(point);
                if (index != active)
                    return false;

                const auto context = resolve(active);
                return context.root == selection.root && context.path == selection.path;
            };

            auto *watcher = new QFutureWatcher<FileActionTarget>(view);
            QObject::connect(watcher, &QFutureWatcherBase::finished, view, [view, watcher, current, position] {
                watcher->deleteLater();
                if (!current())
                    return;

                const auto target = watcher->result();
                if (!target.path.isEmpty())
                    showFileActions(view, target, position, current);
            });
            watcher->setFuture(QtConcurrent::run([selection] {
                return resolveFileAction(selection);
            }));
        });
    };
    attachView(explorer->treeView());
    attachView(explorer->iconView());
}
}
