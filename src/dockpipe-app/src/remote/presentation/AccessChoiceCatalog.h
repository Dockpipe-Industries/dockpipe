#pragma once

#include "DockpipeChoices.h"
#include "RemoteCommand.h"

#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <functional>

class AccessChoiceCatalog final : public QObject {
public:
    explicit AccessChoiceCatalog(QObject *parent) : QObject(parent), m_command(this)
    {
        reload();
    }

    void reload()
    {
        if (loading())
            return;

        const auto binary = DockpipeChoices::operatorDockpipeBinary();
        if (!binary.isEmpty()) {
            m_command.run(binary, {"remote", "access-choices", "--auth", "never"},
                          [this](bool ok, const QByteArray &output) {
                m_catalogs = ok ? QJsonDocument::fromJson(output).array() : QJsonArray{};
                if (onLoaded)
                    onLoaded();
            });
        }
    }

    std::function<void()> onLoaded;

    bool loading() const { return m_command.busy(); }

    QJsonObject machine(const QString &node, const QString &fingerprint) const
    {
        for (const auto &entry : m_catalogs) {
            const auto catalog = entry.toObject();
            const auto target = catalog.value("target").toObject();
            if (target.value("node").toString() == node && target.value("fingerprint").toString() == fingerprint)
                return catalog;
        }
        return {};
    }

private:
    RemoteCommand m_command;
    QJsonArray m_catalogs;
};
