#pragma once

#include "PipeViewSession.h"
#include "SurfaceHost.h"
#include <QComboBox>
#include <QFileDialog>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QMessageBox>
#include <QPushButton>
#include <QTimer>
#include <QVBoxLayout>

void registerPipeView();

class ApplicationPicker final : public QWidget {
public:
    ApplicationPicker(const QJsonObject &options, QWidget *parent)
        : QWidget(parent), program(options["cli"].toString()), root(options["root"].toString()),
          package(options["package"].toString()), archive(options["archive"].toString())
    {
        static const bool registered = [] {
            registerPipeView();
            return true;
        }();
        Q_UNUSED(registered);

        auto layout = new QVBoxLayout(this);
        layout->addStretch();

        auto panel = new QWidget(this);
        panel->setMaximumWidth(560);
        layout->addWidget(panel, 0, Qt::AlignHCenter);
        layout->addStretch();

        auto form = new QVBoxLayout(panel);
        auto status = new QLabel(tr("Reading installed package…"), panel);
        status->setTextFormat(Qt::PlainText);

        entries = new QComboBox(panel);
        entries->setSizeAdjustPolicy(QComboBox::AdjustToContents);
        entries->setMinimumContentsLength(32);

        auto launch = new QPushButton(tr("Choose configuration and open…"), panel);
        launch->setEnabled(false);

        form->addWidget(status);
        form->addWidget(entries);
        form->addWidget(launch);

        connect(launch, &QPushButton::clicked, this, [this] {
            openEntry();
        });

        if (program.isEmpty() || archive.isEmpty()) {
            status->setText(tr("Choose a trusted CLI and an installed archive."));
            return;
        }

        inspect = new QProcess(this);
        inspect->setWorkingDirectory(root);
        connect(inspect, &QProcess::errorOccurred, this, [status](QProcess::ProcessError) {
            status->setText(tr("Unable to inspect this package."));
        });

        connect(inspect, &QProcess::finished, this, [this, status, launch](int code, QProcess::ExitStatus state) {
            if (code || state != QProcess::NormalExit) {
                status->setText(tr("Unable to verify the selected archive."));
                return;
            }

            const auto manifest = QJsonDocument::fromJson(inspect->readAllStandardOutput()).object();
            if (manifest["name"].toString() != package) {
                status->setText(tr("Unexpected package identity."));
                return;
            }

            const auto available = manifest["entries"].toObject();
            for (const auto &name : available.keys()) {
                auto entry = available.value(name).toObject();
                const auto provider = resolve(entry);
                if (!provider)
                    continue;

                entry.insert("name", name);
                entries->addItem(QString::fromStdString(provider->title) + " · " + name, entry);
            }

            status->setText(entries->count() ? tr("Open %1").arg(package) : tr("No compatible native entry."));
            launch->setEnabled(entries->count() > 0);
        });

        QTimer::singleShot(10000, inspect, [inspect = inspect] {
            if (inspect->state() != QProcess::NotRunning)
                inspect->kill();
        });

        inspect->start(program, {"package", "launch", "--describe", "--expected-archive", archive, package});
    }

    ~ApplicationPicker() override
    {
        pipeview::shutdownProcess(inspect, this);
    }

private:
    QProcess *inspect = nullptr;

    const dockpipe::native::Provider *resolve(const QJsonObject &entry) const
    {
        const auto args = entry["args"].toArray();
        if (args.size() != 1)
            return nullptr;

        return dockpipe::native::applications().resolve(package.toStdString(),
            entry["surface"].toString().toStdString(), args.first().toString().toStdString());
    }

    QStringList approve(const QJsonObject &entry, const QString &config)
    {
        QStringList grants;

        for (const auto &permission : entry["permissions"].toArray())
            grants.append(permission.toString());

        const auto name = entry["name"].toString();

        QMessageBox prompt(QMessageBox::Question, tr("Authorize one launch"),
            tr("Run %1 / %2 with your user privileges?\n\nArchive: %3\nConfiguration: %4\nPermissions: %5")
                .arg(package, name, archive, config, grants.join(", ")),
            QMessageBox::Yes | QMessageBox::No, this);

        prompt.setTextFormat(Qt::PlainText);
        prompt.setDefaultButton(QMessageBox::No);
        if (prompt.exec() != QMessageBox::Yes)
            return {};

        return {"package", "launch", "--expected-archive", archive, "--config", config,
                "--allow", grants.join(","), package, name};
    }

    void openEntry()
    {
        const auto entry = entries->currentData().toJsonObject();
        const auto provider = resolve(entry);
        if (!provider)
            return;

        const auto file = QFileDialog::getOpenFileName(this, tr("Project configuration"), root);
        if (file.isEmpty())
            return;

        auto arguments = approve(entry, file);
        if (arguments.isEmpty())
            return;

        if (provider->streaming) {
            PipeViewSession dialog(program, root, arguments, {}, this);
            dialog.setWindowTitle(QString::fromStdString(provider->title));
            dialog.exec();
            return;
        }

        auto authorize = [this, file, provider](const QString &action) -> std::optional<QStringList> {
            for (int index = 0; index < entries->count(); ++index) {
                const auto candidate = entries->itemData(index).toJsonObject();
                if (resolve(candidate) != provider || candidate["args"].toArray() != QJsonArray{action})
                    continue;

                auto args = approve(candidate, file);
                if (!args.isEmpty())
                    args.insert(2, "--watch-stdin");

                return args;
            }

            return std::nullopt;
        };
        SurfaceHost host(*provider, this, file, program, root, authorize);
        arguments.insert(2, "--watch-stdin");
        host.start(arguments);
        host.exec();
    }

    QString program;
    QString root;
    QString package;
    QString archive;
    QComboBox *entries;
};
