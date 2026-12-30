#include "ApplicationPicker.h"
#include "PipeViewWorkspace.h"
#include "Collection.h"
#include <PipeViewCard.h>
#include <QLabel>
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
            const auto workspace = PipeViewWorkspace::locate(root, context.value("selected").toString());
            if (workspace.file.isEmpty() || program.isEmpty()) {
                layout->addWidget(new QLabel(tr("Choose a configured local project and a trusted Dockpipe CLI.")));
                return;
            }
            auto dialog = new PipeViewSession(program, QFileInfo(workspace.file).absolutePath(), workspace.arguments(), workspace.filter, this);
            dialog->setWindowFlags(Qt::Widget);
            layout->addWidget(dialog);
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
                PipeViewWorkspace::locate(root, root).open(program, summary);
                summary->refresh();
            });
            layout->addWidget(summary);
        }
    }

    void setActive(bool active) override { setEnabled(active); }
    void closeDisplay() override
    {
        setActive(false);
        const auto children = findChildren<QWidget *>(QString(), Qt::FindDirectChildrenOnly);
        for (auto child : children)
            delete child;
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
