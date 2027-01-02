#include "ApplicationPicker.h"
#include "PipeViewWorkspace.h"
#include "Collection.h"
#include <PipeViewCard.h>
#include <QLabel>
#include <QPointer>
#include <QFutureWatcher>
#include <QtConcurrent/QtConcurrentRun>
#include <QVBoxLayout>
#include <LauncherDisplayPackage.h>

namespace pipeview {
class PipeViewSurface final : public LauncherDisplaySurface {
public:
    PipeViewSurface(const QJsonObject &context, QWidget *parent) : LauncherDisplaySurface(parent)
    {
        const auto root = context.value("root").toString();
        const auto program = context.value("cli").toString();
        const auto id = context.value("id").toString();
        auto layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        if (!context.value("archive").toString().isEmpty()) {
            layout->addWidget(new ApplicationPicker(context, this));
            return;
        }

        if (id == PipeViewWorkspace::contract()["action"].toString()) {
            auto *status = new QLabel(tr("Looking for a configured project…"), this);
            layout->addWidget(status);
            locate(root, context.value("selected").toString(), status,
                   [this, layout, program, status](const PipeViewWorkspace &workspace) {
                if (workspace.file.isEmpty() || program.isEmpty()) {
                    status->setText(tr("Choose a configured local project and a trusted Dockpipe CLI."));
                    return;
                }

                QPointer<QLabel> guard(status);
                const bool approved = workspace.confirmLaunch(this);
                if (!guard)
                    return;
                if (!approved) {
                    status->setText(tr("Launch cancelled."));
                    return;
                }

                auto *dialog = new PipeViewSession(program, QFileInfo(workspace.file).absolutePath(),
                                                   workspace.arguments(), workspace.filter, this);

                dialog->setWindowFlags(Qt::Widget);
                layout->removeWidget(status);
                layout->addWidget(dialog);
                status->deleteLater();
            });
        } else {
            const auto& widgets = projection().widgets;

            auto action = widgets.find(id.toStdString());
            if (action == widgets.end())
                return;

            auto summary = new PipeViewCard([root] {
                return PipeViewWorkspace::locate(root, root).file;
            }, action->second, this);
            summary->setToolTip(tr("Open %1").arg(PipeViewWorkspace::contract()["title"].toString()));
            connect(summary, &QAbstractButton::clicked, this, [root, program, summary] {
                if (summary->property("locating").toBool())
                    return;

                summary->setProperty("locating", true);
                locate(root, root, summary, [program, summary](const PipeViewWorkspace &workspace) {
                    QPointer<PipeViewCard> card(summary);
                    workspace.open(program, summary);
                    if (card) {
                        card->setProperty("locating", false);
                        card->refresh();
                    }
                });
            });

            layout->addWidget(summary);
        }
    }

    void setActive(bool active) override
    {
        setEnabled(active);
    }

    void closeDisplay() override
    {
        setActive(false);

        const auto children = findChildren<QWidget *>(QString(), Qt::FindDirectChildrenOnly);
        for (auto child : children)
            delete child;
    }

private:
    // The receiving widget owns the watcher. Closing a display discards the
    // reply without waiting for filesystem IO or retaining any GUI pointers.
    static void locate(const QString &root, const QString &selection, QWidget *receiver,
                       std::function<void(const PipeViewWorkspace &)> ready)
    {
        auto *watcher = new QFutureWatcher<PipeViewWorkspace>(receiver);
        connect(watcher, &QFutureWatcherBase::finished, receiver, [watcher, ready = std::move(ready)] {
            const auto workspace = watcher->result();
            watcher->deleteLater();
            ready(workspace);
        });

        watcher->setFuture(QtConcurrent::run([root, selection] {
            try {
                return PipeViewWorkspace::locate(root, selection);
            } catch (const std::exception &) {
                return PipeViewWorkspace{};
            }
        }));
    }
};

class PipeViewDisplay final : public QObject, public LauncherDisplayPackage {
    Q_OBJECT
    Q_PLUGIN_METADATA(IID LauncherDisplayPackage_iid FILE "plugin.json")
    Q_INTERFACES(LauncherDisplayPackage)
public:
    void initialize(const QString &) override {}
    LauncherDisplaySurface *createDisplay(const QJsonObject &options, QWidget *parent) override
    {
        return new PipeViewSurface(options, parent);
    }
};
}

#include "PipeViewDisplay.moc"
