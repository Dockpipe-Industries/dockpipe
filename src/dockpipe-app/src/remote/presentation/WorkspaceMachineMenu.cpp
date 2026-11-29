#include "WorkspaceMachineMenu.h"

#include <QAction>
#include <QMenu>
#include <QSet>
#include <QStyleOptionToolButton>
#include <QStylePainter>

WorkspaceMachineMenu::WorkspaceMachineMenu(QWidget *parent) : QToolButton(parent)
{
    setObjectName(QStringLiteral("workspaceMachineMenu"));
    setPopupMode(QToolButton::InstantPopup);
    setToolButtonStyle(Qt::ToolButtonTextOnly);
    auto *choices = new QMenu(this);
    setMenu(choices);
    connect(choices, &QMenu::aboutToShow, this, &WorkspaceMachineMenu::rebuildMenu);
    updateLabel();
}

void WorkspaceMachineMenu::paintEvent(QPaintEvent *)
{
    QStyleOptionToolButton option;
    initStyleOption(&option);
    const int textWidth = option.fontMetrics.horizontalAdvance(option.text);
    const int available = width() - qMax(0, sizeHint().width() - textWidth);
    option.text = option.fontMetrics.elidedText(option.text, Qt::ElideRight, available);

    QStylePainter painter(this);
    painter.drawComplexControl(QStyle::CC_ToolButton, option);
}

void WorkspaceMachineMenu::setNodeOnlyMode(bool enabled)
{
    m_nodeOnly = enabled;
}

void WorkspaceMachineMenu::setCatalog(const QJsonArray &catalog)
{
    // Core validates catalogs. Bound the presentation independently so a broken
    // local client cannot construct an unbounded menu.
    m_catalog = {};
    for (qsizetype index = 0; index < catalog.size() && index < 64; ++index)
        m_catalog.append(catalog.at(index));
    updateLabel();
}

void WorkspaceMachineMenu::setPairedNodes(const QStringList &nodes)
{
    m_pairedNodes = nodes.mid(0, 64);
    m_pairedNodes.removeDuplicates();
}

void WorkspaceMachineMenu::setConnectionGroups(const QJsonArray &groups)
{
    m_connectionGroups = groups;
}

void WorkspaceMachineMenu::setCurrent(const QJsonObject &target, const QString &root, const QString &group)
{
    m_target = target;
    m_root = root;
    m_group = group;
    updateLabel();
}

void WorkspaceMachineMenu::setAccessUnlocked(bool unlocked)
{
    m_unlocked = unlocked;
    updateLabel();
}

void WorkspaceMachineMenu::setWidgetMode(bool enabled, bool followsMain)
{
    m_widgetMode = enabled;
    m_followsMain = enabled && followsMain;
    updateLabel();
}

void WorkspaceMachineMenu::updateLabel()
{
    if (m_widgetMode && m_followsMain) {
        setText(tr("Follow main machine"));
        setToolTip(tr("Shared machine selection. Dashboard widgets can choose their own machine."));
        return;
    }
    if (m_target.isEmpty()) {
        setText(tr("This computer"));
        setToolTip(tr("Choose the machine for Containers, Files, Git, Terminal and the dashboard."));
        return;
    }
    bool available = false;
    QString rootName = m_root;
    for (const auto &value : m_catalog) {
        const auto catalog = value.toObject();
        if (catalog.value(QStringLiteral("target")).toObject() != m_target)
            continue;
        const auto roots = catalog.value(QStringLiteral("roots")).toArray();
        if (m_root.isEmpty())
            available = !m_nodeOnly || catalog.value("enabled").toBool();
        for (const auto &rootValue : roots) {
            const auto root = rootValue.toObject();
            if (root.value(QStringLiteral("id")).toString() == m_root) {
                available = true;
                rootName = root.value(QStringLiteral("name")).toString();
                break;
            }
        }
    }
    QString label = m_group.isEmpty() ? m_target.value(QStringLiteral("node")).toString() : m_group;
    if (!rootName.isEmpty())
        label += QStringLiteral(" · ") + rootName;
    if (!m_unlocked)
        label += tr(" · Locked");
    else if (!available)
        label += tr(" · Unavailable");
    setText(label);
    const auto help = m_group.isEmpty()
        ? tr("Shared machine selection. Dashboard widgets can choose their own machine.")
        : tr("Open workspace on %1").arg(m_target.value("node").toString());
    setToolTip(label + QLatin1Char('\n') + help);
}

void WorkspaceMachineMenu::addConnectionGroupMenus()
{
    for (const auto &item : m_connectionGroups) {
        const auto group = item.toObject();
        const auto name = group.value("name").toString();
        const auto online = group.value("online").toArray();
        auto *choice = menu()->addMenu(QString(name).replace('&', "&&"));
        for (const auto &entry : online) {
            const auto target = entry.toObject();
            if (m_nodeOnly) {
                for (const auto &value : m_catalog) {
                    const auto catalog = value.toObject();
                    const auto candidate = catalog.value("target").toObject();
                    if (!catalog.value("enabled").toBool()
                        || candidate.value("node") != target.value("node")
                        || candidate.value("fingerprint") != target.value("fingerprint")) {
                        continue;
                    }
                    const auto label = online.size() == 1 ? name : target.value("node").toString();
                    auto *action = choice->addAction(QString(label).replace('&', "&&"));
                    action->setCheckable(true);
                    action->setChecked(m_group == name && m_target == candidate);
                    connect(action, &QAction::triggered, this, [this, candidate, name] {
                        emit groupContextRequested(candidate, {}, name);
                    });
                    break;
                }
                continue;
            }
            auto *memberMenu = online.size() == 1 ? choice
                : choice->addMenu(target.value("node").toString().replace('&', "&&"));
            for (const auto &value : m_catalog) {
                const auto catalog = value.toObject();
                if (catalog.value("target").toObject() != target)
                    continue;

                const auto roots = catalog.value("roots").toArray();
                for (const auto &entry : roots) {
                    const auto root = entry.toObject();
                    const auto id = root.value("id").toString();
                    if (id.isEmpty())
                        continue;

                    auto *action = memberMenu->addAction(root.value("name").toString().replace('&', "&&"));
                    action->setCheckable(true);
                    action->setChecked(m_group == name && m_target == target && m_root == id);
                    connect(action, &QAction::triggered, this, [this, target, id, name] {
                        emit groupContextRequested(target, id, name);
                    });
                }
                if (roots.isEmpty() && catalog.value("docker_read").toBool()) {
                    auto *action = memberMenu->addAction(tr("Containers"));
                    connect(action, &QAction::triggered, this, [this, target, name] {
                        emit groupContextRequested(target, {}, name);
                    });
                }
            }
            if (memberMenu->isEmpty())
                memberMenu->addAction(tr("No shared workspace available"))->setEnabled(false);
        }
        if (choice->isEmpty()) {
            const auto reason = online.isEmpty() ? tr("No machines online") : tr("No available access");
            choice->addAction(reason)->setEnabled(false);
        }
    }
}

void WorkspaceMachineMenu::rebuildMenu()
{
    menu()->clear();
    if (m_widgetMode) {
        auto *follow = menu()->addAction(tr("Follow main machine"));
        follow->setCheckable(true);
        follow->setChecked(m_followsMain);
        connect(follow, &QAction::triggered, this, &WorkspaceMachineMenu::followMainRequested);
    }
    auto *local = menu()->addAction(tr("This computer"));
    local->setCheckable(true);
    local->setChecked(m_target.isEmpty() && !m_followsMain);
    connect(local, &QAction::triggered, this, [this] { emit contextRequested({}, {}); });
    menu()->addSeparator();
    QSet<QString> shown;
    if (!m_unlocked) {
        auto *unlock = menu()->addAction(tr("Unlock remote access…"));
        connect(unlock, &QAction::triggered, this, &WorkspaceMachineMenu::unlockRequested);
    } else if (m_catalog.isEmpty() && m_pairedNodes.isEmpty() && m_connectionGroups.isEmpty()) {
        menu()->addAction(tr("No remote workspaces available"))->setEnabled(false);
    } else {
        addConnectionGroupMenus();
        for (const auto &value : m_catalog) {
            const auto catalog = value.toObject();
            if (catalog.value("workflow_only").toBool())
                continue;
            const auto target = catalog.value(QStringLiteral("target")).toObject();
            QString node = target.value(QStringLiteral("node")).toString();
            if (node.isEmpty())
                continue;
            if (m_nodeOnly) {
                shown.insert(node);
                auto *action = menu()->addAction(node.replace('&', "&&"));
                action->setCheckable(true);
                action->setChecked(target == m_target);
                if (!catalog.value("enabled").toBool())
                    action->setText(action->text() + tr(" · Unavailable"));
                connect(action, &QAction::triggered, this, [this, target] { emit contextRequested(target, {}); });
                continue;
            }
            shown.insert(node);
            auto *machine = menu()->addMenu(node);
            const auto roots = catalog.value(QStringLiteral("roots")).toArray();
            for (qsizetype index = 0; index < roots.size() && index < 32; ++index) {
                const auto root = roots.at(index).toObject();
                const QString id = root.value(QStringLiteral("id")).toString();
                if (id.isEmpty())
                    continue;
                auto *action = machine->addAction(root.value(QStringLiteral("name")).toString().replace('&', "&&"));
                action->setCheckable(true);
                action->setChecked(target == m_target && id == m_root);
                connect(action, &QAction::triggered, this, [this, target, id] { emit contextRequested(target, id); });
            }
            if (roots.isEmpty() && catalog.value(QStringLiteral("docker_read")).toBool()) {
                auto *action = machine->addAction(tr("Containers"));
                connect(action, &QAction::triggered, this, [this, target] { emit contextRequested(target, {}); });
            }
            if (machine->actions().isEmpty()) {
                machine->setTitle(machine->title() + tr(" · Unavailable"));
                machine->setEnabled(false);
            }
        }
    }
    for (const auto &node : m_pairedNodes) {
        if (node.isEmpty() || shown.contains(node))
            continue;
        const auto label = m_unlocked ? tr("%1 · Unavailable") : tr("%1 · Locked");
        menu()->addAction(label.arg(QString(node).replace('&', "&&")))->setEnabled(false);
    }
    menu()->addSeparator();
    auto *refresh = menu()->addAction(tr("Refresh machines"));
    connect(refresh, &QAction::triggered, this, &WorkspaceMachineMenu::refreshRequested);
}
