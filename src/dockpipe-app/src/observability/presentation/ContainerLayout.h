#pragma once

#include "ResourceCanvas.h"

#include <QSet>

namespace dockpipe::ui {

// Attach infrastructure to a stack only when all its consumers agree.
// In particular, never merge projects by walking through a shared bridge.
inline void groupContainerResources(QVector<ResourceNode> &nodes,
                                    const QVector<ResourceEdge> &edges,
                                    const QMap<QString, QString> &projects)
{
    QMap<QString, QSet<QString>> consumers;
    for (const auto &edge : edges) {
        if (edge.dependency)
            continue;

        if (edge.from.startsWith("network:"))
            consumers[edge.from].insert(edge.to);
        else if (edge.to.startsWith("volume:"))
            consumers[edge.to].insert(edge.from);
    }

    auto groupFor = [&projects](const QString &container) {
        const QString project = projects.value(container);
        return project.isEmpty() ? container : "project:" + project;
    };

    QSet<QString> attached;
    for (auto &node : nodes) {
        node.layoutGroup.clear();
        const auto found = consumers.constFind(node.id);
        if (found == consumers.cend())
            continue;

        QSet<QString> owners;
        for (const auto &container : found.value())
            owners.insert(groupFor(container));

        if (owners.size() == 1) {
            node.layoutGroup = *owners.cbegin();
            attached.unite(found.value());
        } else {
            node.layoutGroup = "shared";
        }
    }

    // Leave isolated containers in the existing adaptive inventory grid.
    for (auto &node : nodes) {
        if (node.kind == "container" && (projects.contains(node.id) || attached.contains(node.id)))
            node.layoutGroup = groupFor(node.id);
    }
}

}
