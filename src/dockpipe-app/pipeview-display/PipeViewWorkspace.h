#pragma once

#include <pipelang/native_document.hpp>
#include <PipeViewSession.h>
#include <QDir>
#include <QFile>
#include <QJsonDocument>
#include <QJsonObject>
#include <QJsonArray>
#include <QMessageBox>

extern "C" unsigned long FormOwner();
extern "C" int app_Workspace(unsigned long, pipelang::native::JsonDocument*, int, int, int, int) noexcept;

namespace pipeview {
class WorkspaceRequest final : public pipelang::native::JsonDocument {
public:
    QJsonObject resolve(int config = 0, const QString &relative = {}, const QString &filename = {})
    {
        const int output = Object();
        const int path = put(relative.toStdString());
        const int leaf = put(filename.toStdString());
        if (app_Workspace(FormOwner(), this, config, path, leaf, output))
            return {};

        values.at(output)["accepted"] = true;
        return QJsonDocument::fromJson(QByteArray::fromStdString(values.at(output).dump())).object();
    }
};

struct PipeViewWorkspace {
    QString file;
    QString filter;

    static const QJsonObject &contract()
    {
        static const QJsonObject metadata = WorkspaceRequest().resolve();
        return metadata;
    }

    QStringList arguments() const
    {
        const auto &metadata = contract();
        return {"package", "launch", "--config", file, "--allow", metadata["allow"].toString(),
                metadata["package"].toString(), metadata["entry"].toString()};
    }

    static PipeViewWorkspace locate(const QString &root, const QString &selected)
    {
        if (root.isEmpty() || selected.isEmpty())
            return {};

        const QString base = QFileInfo(root).canonicalFilePath();
        const QString path = QFileInfo(selected).canonicalFilePath();
        if (base.isEmpty() || path.isEmpty() || !QFileInfo(base).isDir())
            return {};

        const auto relative = QDir(base).relativeFilePath(path);
        if (relative == ".." || relative.startsWith("../") || QDir::isAbsolutePath(relative))
            return {};

        const QFileInfo item(path);
        QDir folder = item.isDir() ? QDir(path) : item.absoluteDir();

        for (;;) {
            QStringList names;
            if (item.suffix() == "json" && item.absoluteDir() == folder)
                names.append(item.fileName());

            for (const auto &entry : contract()["names"].toArray()) {
                const auto name = entry.toString();
                if (!name.isEmpty() && QFileInfo(name).fileName() == name && !names.contains(name))
                    names.append(name);
            }

            for (const auto &name : names) {
                const auto config = folder.filePath(name);
                const QFileInfo info(config);
                QFile input(config);
                constexpr int limit = 32 * 1024 * 1024;
                if (!info.isFile() || info.isSymLink() || info.size() > limit || !input.open(QIODevice::ReadOnly))
                    continue;

                const auto bytes = input.read(limit + 1);
                if (bytes.size() > limit || input.error() != QFileDevice::NoError)
                    continue;

                const auto parsed = QJsonDocument::fromJson(bytes);
                if (!parsed.isObject())
                    continue;

                WorkspaceRequest request;
                const int document = request.put(nlohmann::json::parse(parsed.toJson().toStdString()));
                QString inside;
                if (path != config && folder.absolutePath() != path)
                    inside = folder.relativeFilePath(path);

                const auto response = request.resolve(document, inside, item.fileName());
                if (response["accepted"].toBool())
                    return {config, response["filter"].toString()};
            }

            if (folder == QDir(base) || !folder.cdUp())
                return {};
        }
    }

    bool confirmLaunch(QWidget *parent) const
    {
        QMessageBox prompt(QMessageBox::Question, QObject::tr("Open %1").arg(contract()["title"].toString()),
            QObject::tr("Launch the installed %1 package for %2?\nPermissions requested: %3")
                .arg(contract()["package"].toString(), file, contract()["allow"].toString()),
            QMessageBox::Yes | QMessageBox::No, parent);

        prompt.setDefaultButton(QMessageBox::No);
        prompt.setTextFormat(Qt::PlainText);
        return prompt.exec() == QMessageBox::Yes;
    }

    void open(const QString &program, QWidget *parent) const
    {
        const auto title = contract()["title"].toString();
        if (file.isEmpty() || program.isEmpty()) {
            QMessageBox::information(parent, title, QObject::tr("Choose a configured project and a trusted Dockpipe CLI."));
            return;
        }

        if (!confirmLaunch(parent))
            return;

        PipeViewSession dialog(program, QFileInfo(file).absolutePath(), arguments(), filter, parent);
        dialog.setWindowTitle(title);
        dialog.exec();
    }
};
}
