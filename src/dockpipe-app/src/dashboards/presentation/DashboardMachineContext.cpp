#include "DashboardWidgetFactory.h"
#include "DashboardFilesWidget.h"
#include "ProjectFilesWidget.h"
#include "RemoteGitContext.h"
#include "WorkspaceMachineMenu.h"
#include "TerminalWidget.h"
#include "RemoteBrowserWidget.h"
#include "SendInputWidget.h"

#include <QCoreApplication>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QProcess>
#include <QPushButton>
#include <QTimer>

namespace {
DashboardWidgetFactory *owningFactory(QWidget *widget)
{
    for (QObject *current = widget; current; current = current->parent()) {
        auto *factory = qobject_cast<DashboardWidgetFactory *>(current->property("dashboardMachineFactory").value<QObject *>());
        if (factory)
            return factory;
    }
    return widget->findChild<DashboardWidgetFactory *>();
}

QString guardedChangeMessage()
{
    return QCoreApplication::translate("DashboardWidgetFactory", "Save open drafts and wait for active operations before changing machines.");
}
}

QJsonObject DashboardWidgetFactory::machineTarget() const
{
    auto target = m_sharedMachine.value("target").toObject();
    if (!m_sharedMachine.isEmpty() && target.isEmpty())
        target.insert("node", "unavailable");
    return target;
}

bool DashboardWidgetFactory::canChangeWidgetMachineContext(QWidget *widget, QString *error)
{
    if (error)
        error->clear();
    // Owners with async continuations can be pending between child processes.
    // This presentation contract avoids linking private editor types into SDK UI.
    bool operationPending = widget->property("workspaceOperationPending").toBool();
    for (const auto *owner : widget->findChildren<QObject *>()) {
        if (owner->property("workspaceOperationPending").toBool()) {
            operationPending = true;
            break;
        }
    }
    if (operationPending) {
        if (error)
            *error = guardedChangeMessage();
        return false;
    }
    for (const auto *files : widget->findChildren<ProjectFilesWidget *>()) {
        if (files->hasUnsavedChanges() || files->filesOperationPending()) {
            if (error)
                *error = guardedChangeMessage();
            return false;
        }
    }
    if (const auto *input = widget->findChild<SendInputWidget *>(); input && input->hasPendingInput()) {
        if (error)
            *error = guardedChangeMessage();
        return false;
    }
    if (widget->property("dashboardKind").toString().isEmpty()) {
        for (const auto *client : widget->findChildren<ProjectGitClient *>()) {
            if (client->busy()) {
                if (error)
                    *error = guardedChangeMessage();
                return false;
            }
        }
        for (const auto *process : widget->findChildren<QProcess *>()) {
            if (process->state() != QProcess::NotRunning) {
                if (error)
                    *error = guardedChangeMessage();
                return false;
            }
        }
    }
    const auto *message = widget->findChild<QLineEdit *>("gitCommitMessage");
    if (message && !message->text().trimmed().isEmpty()) {
        if (error)
            *error = guardedChangeMessage();
        return false;
    }
    return true;
}

bool DashboardWidgetFactory::canChangeSharedMachineContext(QString *error) const
{
    if (error)
        error->clear();
    for (const auto &factory : m_scopedFactories) {
        if (factory && factory->m_followMain && !factory->canChangeSharedMachineContext(error))
            return false;
    }
    for (const auto &widget : m_widgets) {
        if (widget && widget->property("dashboardKind").toString() != "remote-desktop"
            && !canChangeWidgetMachineContext(widget, error))
            return false;
    }
    return true;
}

bool DashboardWidgetFactory::setSharedMachineContext(const QJsonObject &catalog, const QString &rootId, QString *error)
{
    if (error)
        error->clear();
    if (catalog == m_sharedMachine && rootId == m_sharedRoot)
        return true;
    if ((!catalog.isEmpty() && !RemoteGitContext::validTarget(catalog.value("target").toObject(),
            rootId.isEmpty() ? QStringLiteral("root") : rootId)) || !canChangeSharedMachineContext(error)) {
        if (error && error->isEmpty())
            *error = QCoreApplication::translate("DashboardFilesWidget", "This directory is missing or cannot be read.");
        return false;
    }
    ++m_generation;
    m_snapshotCommand.cancel();
    m_containerCommand.cancel();
    m_gitCommand.cancel();
    m_sharedMachine = catalog;
    m_sharedRoot = rootId;
    RemoteGitContext::bind(&m_gitCommand, !catalog.isEmpty(), machineTarget(), rootId);
    if (auto *call = findChild<QObject *>(QStringLiteral("dashboardRemoteContainerCall")))
        delete call;
    for (const auto &factory : m_scopedFactories) {
        if (factory && factory->m_followMain)
            factory->setSharedMachineContext(catalog, rootId, nullptr);
    }
    for (const auto &widget : m_widgets) {
        if (widget)
            applyMachineContext(widget);
    }
    emit gitChanged({}, tr("Waiting for this project's Git status…"));
    emit containersChanged({}, tr("Waiting for Docker…"));
    updateMachineMenus();
    QTimer::singleShot(0, this, &DashboardWidgetFactory::refresh);
    return true;
}

void DashboardWidgetFactory::setMachineCatalog(const QJsonArray &catalog)
{
    m_machineCatalog = {};
    for (qsizetype index = 0; index < catalog.size() && index < 64; ++index)
        m_machineCatalog.append(catalog.at(index));
    if (!m_sharedMachine.isEmpty()) {
        const auto capturedTarget = machineTarget();
        for (const auto &entry : m_machineCatalog) {
            if (entry.toObject().value("target").toObject() == capturedTarget) {
                m_sharedMachine = entry.toObject();
                break;
            }
        }
    }
    for (const auto &factory : m_scopedFactories) {
        if (factory)
            factory->setMachineCatalog(m_machineCatalog);
    }
    for (const auto &widget : m_widgets) {
        if (!widget)
            continue;
        if (auto *terminal = widget->findChild<TerminalWidget *>())
            terminal->updateMachineCatalog(m_sharedMachine);
    }
    updateMachineMenus();
    updateBrowserMachines();
}

void DashboardWidgetFactory::updateMachineMenus()
{
    for (const auto &widget : m_widgets) {
        if (!widget)
            continue;
        if (widget->property("dashboardKind").toString() == "browser")
            continue;
        for (auto *menu : widget->findChildren<WorkspaceMachineMenu *>()) {
            menu->setCatalog(m_machineCatalog);
            menu->setAccessUnlocked(true);
            menu->setCurrent(machineTarget(), m_sharedRoot, m_selectedGroup);
            menu->setWidgetMode(true, m_followMain);
        }
    }
}

QJsonObject DashboardWidgetFactory::widgetMachineContext(QWidget *widget) const
{
    if (auto *browser = widget->findChild<RemoteBrowserWidget *>()) {
        const auto machine = browser->machineContext();
        const auto target = machine.value("target").toObject();
        QJsonObject context{{"mode", target.isEmpty() ? "local" : "remote"}};
        if (!target.isEmpty()) {
            context.insert("target", target);
            if (!machine.value("root").toString().isEmpty())
                context.insert("rootId", machine.value("root"));
            if (!machine.value("group").toString().isEmpty())
                context.insert("group", machine.value("group"));
        }
        return context;
    }
    if (auto *factory = owningFactory(widget)) {
        QJsonObject context{{"mode", factory->m_followMain ? "follow" : (factory->m_sharedMachine.isEmpty() ? "local" : "remote")}};
        if (!factory->m_sharedMachine.isEmpty()) {
            context.insert("target", factory->machineTarget());
            context.insert("rootId", factory->m_sharedRoot);
            if (!factory->m_selectedGroup.isEmpty())
                context.insert("group", factory->m_selectedGroup);
        }
        return context;
    }
    return widget->property("dashboardMachineContext").toJsonObject();
}

bool DashboardWidgetFactory::setWidgetMachineContext(QWidget *widget, const QJsonObject &context, QString *error)
{
    if (auto *browser = widget->findChild<RemoteBrowserWidget *>()) {
        const auto mode = context.value("mode").toString("local");
        if (mode != "local" && mode != "remote")
            return false;
        if (mode == "remote") {
            browser->selectMachineContext(context.value("target").toObject(),
                context.value("rootId").toString(), context.value("group").toString());
        } else {
            browser->setMachineContext({});
        }
        emit widgetMachineContextChanged(widget);
        return true;
    }
    auto *factory = owningFactory(widget);
    if (!factory || !canChangeWidgetMachineContext(widget, error))
        return false;
    const QString mode = context.value("mode").toString("follow");
    QJsonObject selected;
    QString root;
    if (mode == "follow") {
        auto *upstream = factory->m_upstream.data();
        selected = upstream ? upstream->m_sharedMachine : m_sharedMachine;
        root = upstream ? upstream->m_sharedRoot : m_sharedRoot;
    } else if (mode == "remote") {
        const auto target = context.value("target").toObject();
        selected = {{"target", target}};
        for (const auto &entry : factory->m_machineCatalog) {
            if (entry.toObject().value("target").toObject() == target) {
                selected = entry.toObject();
                break;
            }
        }
        root = context.value("rootId").toString();
    } else if (mode != "local") {
        return false;
    }
    if (factory->m_followMain != (mode == "follow")) {
        ++factory->m_generation;
        factory->m_gitCommand.cancel();
        factory->m_containerCommand.cancel();
        if (auto *call = factory->findChild<QObject *>(QStringLiteral("dashboardRemoteContainerCall")))
            delete call;
    }
    if (!factory->setSharedMachineContext(selected, root, error))
        return false;
    factory->m_followMain = mode == "follow";
    factory->m_selectedGroup = mode == "remote" ? context.value("group").toString() : QString();
    if (factory->m_upstream) {
        auto *upstream = factory->m_upstream.data();
        if (!upstream->hasVisibleKind({"git"}))
            upstream->m_gitCommand.cancel();
        if (!upstream->hasVisibleKind({"containers"})) {
            upstream->m_containerCommand.cancel();
            if (auto *call = upstream->findChild<QObject *>(QStringLiteral("dashboardRemoteContainerCall")))
                delete call;
        }
    }
    factory->updateMachineMenus();
    widget->setProperty("dashboardMachineContext", factory->widgetMachineContext(widget));
    emit factory->widgetMachineContextChanged(widget);
    return true;
}

void DashboardWidgetFactory::applyMachineContext(QWidget *widget)
{
    // Remote Desktop owns an explicit paired-machine selector and session. Its
    // authority never follows the dashboard's file/workflow workspace choice.
    const auto kind = widget->property("dashboardKind").toString();
    if (kind == "remote-desktop" || kind == "browser")
        return;
    const auto target = machineTarget();
    const bool remote = !m_sharedMachine.isEmpty();
    widget->setProperty("dashboardMachineTarget", target);
    widget->setProperty("dashboardMachineRootId", remote ? m_sharedRoot : QString());
    widget->setProperty("dashboardMachineEpoch", QVariant::fromValue(m_generation));
    widget->setProperty("dashboardMachineContext", widgetMachineContext(widget));
    if (auto *files = widget->findChild<DashboardFilesWidget *>()) {
        files->setMachineContext(target, m_sharedRoot, m_workdir);
        if (auto *open = widget->findChild<QPushButton *>("dashboardOpenFullView"))
            open->setEnabled(!remote);
    }
    if (auto *terminal = widget->findChild<TerminalWidget *>())
        terminal->setMachineContext(m_sharedMachine, m_sharedRoot);
    if (auto *input = widget->findChild<SendInputWidget *>())
        input->setMachineContext(m_sharedMachine, m_sharedRoot);
}
