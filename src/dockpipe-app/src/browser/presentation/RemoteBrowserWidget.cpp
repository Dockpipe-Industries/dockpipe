#include "RemoteBrowserWidget.h"
#include "BrowserNetworkContext.h"
#include "BrowserNetworkTrust.h"
#include "BrowserWidget.h"
#include "DockpipeChoices.h"
#include "RemoteCommand.h"
#include "ResponsiveWidth.h"
#include "WorkspaceMachineMenu.h"

#include <QCryptographicHash>
#include <QDir>
#include <QJsonDocument>
#include <QHBoxLayout>
#include <QLabel>
#include <QResizeEvent>
#include <QSettings>
#include <QSet>
#include <QStackedWidget>
#include <QTimer>
#include <QStandardPaths>
#include <QStyle>
#include <QToolButton>
#include <QVBoxLayout>
#include <QWebEngineView>
#include <algorithm>

namespace {
bool advertisesOtherServices(const QJsonObject &catalog)
{
    if (catalog.value("docker_read").toBool() || !catalog.value("apps").toArray().isEmpty())
        return true;

    for (const auto &value : catalog.value("roots").toArray()) {
        const auto root = value.toObject();
        if (root.value("files_read").toBool() || root.value("git_read").toBool()
            || root.value("terminal").toBool() || root.value("restricted_terminal").toBool())
            return true;
    }

    return false;
}
}

RemoteBrowserWidget::RemoteBrowserWidget(const QString &contextId, QWidget *parent)
    : QWidget(parent), m_contextId(contextId), m_machine(new WorkspaceMachineMenu(this)),
      m_refresh(new QToolButton(this)),
      m_stack(new QStackedWidget(this)), m_catalogCommand(new RemoteCommand(this))
{
    setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Expanding);
    // The worker can rotate its network generation without changing the
    // machine catalog. Only observe the selected remote view while in use.
    auto *catalogTimer = new QTimer(this);
    connect(catalogTimer, &QTimer::timeout, this, [this] {
        if (isVisible() && !m_backgroundSuspended && !m_target.isEmpty())
            refreshNetworkCatalog(true);
    });
    catalogTimer->start(5000);

    auto *layout = new QVBoxLayout(this);
    layout->setContentsMargins(0, 0, 0, 0);
    layout->setSizeConstraint(QLayout::SetNoConstraint);
    m_machine->setNodeOnlyMode(true);
    auto *toolbar = new QHBoxLayout;
    toolbar->setObjectName(QStringLiteral("browserNetworkToolbar"));
    toolbar->addWidget(m_machine, 0, Qt::AlignLeft);
    m_refresh->setMinimumSize(dockpipe::ui::touchTarget, dockpipe::ui::touchTarget);
    m_refresh->setIcon(style()->standardIcon(QStyle::SP_BrowserReload));
    m_refresh->setToolTip(tr("Refresh machines"));
    m_refresh->setAccessibleName(m_refresh->toolTip());
    toolbar->addWidget(m_refresh, 0, Qt::AlignLeft);
    toolbar->setStretch(1, 1);
    layout->addLayout(toolbar);
    m_stack->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Expanding);
    layout->addWidget(m_stack, 1);
    connect(m_machine, &WorkspaceMachineMenu::contextRequested, this, &RemoteBrowserWidget::setMachineContext);
    connect(m_machine, &WorkspaceMachineMenu::groupContextRequested, this, &RemoteBrowserWidget::selectMachineContext);
    connect(m_machine, &WorkspaceMachineMenu::refreshRequested, this, &RemoteBrowserWidget::requestRefresh);
    connect(m_refresh, &QToolButton::clicked, this, &RemoteBrowserWidget::requestRefresh);
    connect(m_catalogCommand, &RemoteCommand::busyChanged, m_refresh, &QToolButton::setDisabled);
    connect(m_machine, &WorkspaceMachineMenu::unlockRequested, this, &RemoteBrowserWidget::unlockRequested);
    const auto saved = QJsonDocument::fromJson(QSettings().value(
        QStringLiteral("browserMachines/") + m_contextId).toByteArray()).object();
    m_target = saved.value("target").toObject();
    m_root = saved.value("root").toString();
    m_group = saved.value("group").toString();
    activateContext();
}

RemoteBrowserWidget::~RemoteBrowserWidget()
{
    // The local browser clears its active view during child destruction, when
    // the launcher's focus actions may already have been destroyed.
    if (m_local)
        disconnect(m_local, &BrowserWidget::activeViewChanged, this, &RemoteBrowserWidget::activeViewChanged);
}

void RemoteBrowserWidget::resizeEvent(QResizeEvent *event)
{
    QWidget::resizeEvent(event);
    const bool compact = dockpipe::ui::widthClass(event->size().width()) == dockpipe::ui::WidthClass::Compact;
    auto *toolbar = findChild<QHBoxLayout *>(QStringLiteral("browserNetworkToolbar"));
    toolbar->setAlignment(m_machine, compact ? Qt::Alignment{} : Qt::AlignLeft);
    m_machine->setSizePolicy(compact ? QSizePolicy::Ignored : QSizePolicy::Preferred, QSizePolicy::Fixed);
    m_machine->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
    m_machine->setMaximumWidth(event->size().width());
}

QString RemoteBrowserWidget::contextKey(const QJsonObject &target) const
{
    const auto identity = m_contextId.toUtf8() + '\0' + target.value("node").toString().toUtf8()
        + '\0' + target.value("fingerprint").toString().toUtf8();
    return QString::fromLatin1(QCryptographicHash::hash(identity, QCryptographicHash::Sha256).toHex());
}

QJsonObject RemoteBrowserWidget::machineContext() const
{
    return {{"target", m_target}, {"root", m_root}, {"group", m_group}};
}

void RemoteBrowserWidget::setScopedAccess(bool scoped)
{
    if (m_scopedAccess == scoped)
        return;
    m_scopedAccess = scoped;
    updateMachineMenu();
}

void RemoteBrowserWidget::setMachineCatalog(const QJsonArray &catalog, bool unlocked)
{
    m_catalog = catalog;
    m_unlocked = unlocked;
    if (!unlocked) {
        m_catalogCommand->cancel();
        m_networkCatalog = {};
        m_networkCatalogKnown = false;
        for (auto *context : m_contexts)
            context->stop(tr("Remote access is locked."));
    }
    updateMachineMenu();
    activateContext();
    if (unlocked)
        refreshNetworkCatalog();
}

void RemoteBrowserWidget::requestRefresh()
{
    refreshNetworkCatalog();
    emit refreshRequested();
}

void RemoteBrowserWidget::applyNetworkCatalog(bool success, const QByteArray &bytes)
{
    const auto document = success && bytes.size() <= 256 * 1024
        ? QJsonDocument::fromJson(bytes) : QJsonDocument{};
    m_networkCatalogKnown = document.isArray() && document.array().size() <= 64;
    m_networkCatalog = m_networkCatalogKnown ? document.array() : QJsonArray{};
    updateMachineMenu();

    // Inactive contexts whose permission disappeared must also stop.
    for (auto it = m_contexts.begin(); it != m_contexts.end(); ++it) {
        bool available = false;
        for (const auto &entry : m_networkCatalog) {
            const auto catalog = entry.toObject();
            const auto target = catalog.value("target").toObject();
            if (catalog.value("enabled").toBool() && browserNetworkTrustAvailable(catalog)
                && contextKey(target) == it.key()) {
                available = true;
                it.value()->setTarget(target);
            }
        }
        if (!available)
            it.value()->stop(tr("Remote browser access is unavailable."));
    }
    activateContext();
}

QString RemoteBrowserWidget::unavailableMessage() const
{
    if (!m_unlocked)
        return tr("Remote access is locked.");

    if (!m_networkCatalogKnown)
        return tr("Could not confirm remote browser availability. Check the connection and refresh machines.");

    for (const auto &entry : m_catalog) {
        const auto catalog = entry.toObject();
        const auto target = catalog.value("target").toObject();
        if (contextKey(target) == contextKey(m_target) && advertisesOtherServices(catalog))
            return tr("Other services are visible, but Network is unavailable. Check browser access on the remote machine. "
                      "If Network is already enabled, verify the connection, turn Network off and wait at least one second for the worker to detect the change. "
                      "Turn Network back on, then refresh machines.");
    }

    return tr("Remote browser access is unavailable. Check that the machine is online and Network is enabled, then refresh machines.");
}

void RemoteBrowserWidget::refreshNetworkCatalog(bool poll)
{
    if (!m_unlocked || m_catalogCommand->busy())
        return;
    QString error;
    const auto binary = DockpipeChoices::operatorDockpipeBinary(&error);
    if (binary.isEmpty()) {
        applyNetworkCatalog(false, {});
        return;
    }

    m_catalogCommand->run(binary, {"remote", "network-catalog", "--auth", "never"}, [this, poll](bool success, const QByteArray &bytes) {
        if (!m_unlocked)
            return;

        // A periodic check must not restart an unchanged browser or issue
        // another nodes request. Failed discovery still clears stale routes.
        if (poll && success && bytes.size() <= 256 * 1024) {
            const auto document = QJsonDocument::fromJson(bytes);
            if (document.isArray() && document.array() == m_networkCatalog)
                return;
        }

        applyNetworkCatalog(success, bytes);
        if (poll)
            return;

        QString binaryError;
        const auto binary = DockpipeChoices::operatorDockpipeBinary(&binaryError);
        if (binary.isEmpty() || !m_unlocked)
            return;
        m_catalogCommand->run(binary, {"remote", "nodes", "--auth", "never"}, [this](bool ok, const QByteArray &data) {
            m_pairedCatalog = {};
            const auto nodes = QJsonDocument::fromJson(data).array();
            if (ok && data.size() <= 256 * 1024 && nodes.size() <= 64) {
                for (const auto &value : nodes) {
                    const auto node = value.toObject();
                    if (node.value("status") == "paired" &&
                        (!node.contains("access") || node.value("access").toObject().value("browser").toBool()))
                        m_pairedCatalog.append(QJsonObject{{"target", QJsonObject{
                            {"node", node.value("node")}, {"fingerprint", node.value("fingerprint")}}}, {"enabled", false}});
                }
            }
            updateMachineMenu();
        });
    });
}

void RemoteBrowserWidget::updateMachineMenu()
{
    QJsonArray choices;
    QSet<QString> seen;
    bool networkSource = true;
    for (const auto &source : {m_networkCatalog, m_pairedCatalog, m_scopedAccess ? QJsonArray{} : m_catalog}) {
        for (const auto &value : source) {
            auto entry = value.toObject();
            const auto target = entry.value("target").toObject();
            const auto key = contextKey(target);
            if (target.isEmpty() || seen.contains(key) || choices.size() >= 64)
                continue;
            seen.insert(key);
            if (!networkSource || !browserNetworkTrustAvailable(entry))
                entry["enabled"] = false;
            choices.append(entry);
        }
        networkSource = false;
    }
    QJsonObject displayTarget = m_target;
    for (const auto &value : choices) {
        const auto candidate = value.toObject().value("target").toObject();
        if (contextKey(candidate) == contextKey(m_target))
            displayTarget = candidate;
    }
    m_machine->setCatalog(choices);
    m_machine->setAccessUnlocked(m_unlocked);
    m_machine->setCurrent(displayTarget, m_root, m_group);
}

void RemoteBrowserWidget::setMachineContext(const QJsonObject &target, const QString &root)
{
    selectMachineContext(target, root, {});
}

void RemoteBrowserWidget::selectMachineContext(const QJsonObject &target, const QString &root, const QString &group)
{
    m_target = target;
    m_root = root;
    m_group = group;
    QSettings().setValue(QStringLiteral("browserMachines/") + m_contextId,
        QJsonDocument(machineContext()).toJson(QJsonDocument::Compact));
    updateMachineMenu();
    activateContext();
    emit machineContextChanged(target, root);
}

void RemoteBrowserWidget::activateContext()
{
    m_waitingForDrain = false;
    const auto selectedKey = m_target.isEmpty() ? QString() : contextKey(m_target);
    // One network browser process per panel. Inactive machines retain their
    // private persistent sessions and reopen them when selected again.
    for (auto it = m_contexts.begin(); it != m_contexts.end(); ++it) {
        if (it.key() != selectedKey)
            it.value()->stop(tr("Browser context saved. Select this machine to reconnect."));
    }
    if (m_target.isEmpty()) {
        m_refresh->hide();
        if (!m_local) {
            m_local = new BrowserWidget(m_stack);
            m_stack->addWidget(m_local);
            m_local->setChromeVisible(m_chromeVisible);
            m_local->setCanvasPresentationEnabled(m_canvasPresentation);
            m_local->setCanvasViewportMode(m_canvasViewport);
            m_local->setBackgroundSuspended(m_backgroundSuspended);
            connect(m_local, &BrowserWidget::tabTearOutRequested, this, &RemoteBrowserWidget::tabTearOutRequested);
            connect(m_local, &BrowserWidget::activeViewChanged, this, &RemoteBrowserWidget::activeViewChanged);
        }
        m_stack->setCurrentWidget(m_local);
        emit activeViewChanged(m_local->activeView());
        return;
    }
    const auto key = contextKey(m_target);
    QJsonObject networkTarget;
    bool trustUnavailable = false;
    for (const auto &value : m_networkCatalog) {
        const auto entry = value.toObject();
        if (!entry.value("enabled").toBool() || contextKey(entry.value("target").toObject()) != key)
            continue;

        trustUnavailable = !browserNetworkTrustAvailable(entry);
        if (!trustUnavailable)
            networkTarget = entry.value("target").toObject();
        break;
    }
    auto *context = m_contexts.value(key);
    if (!context) {
        // A panel retains at most the 64-machine catalog's browser contexts.
        if (m_contexts.size() >= 64) {
            auto old = std::find_if(m_contexts.begin(), m_contexts.end(),
                [](const BrowserNetworkContext *entry) { return !entry->draining(); });
            if (old == m_contexts.end()) {
                m_waitingForDrain = true;
                return;
            }
            delete old.value();
            m_contexts.erase(old);
        }
        context = new BrowserNetworkContext(networkTarget.isEmpty() ? m_target : networkTarget,
            QStandardPaths::writableLocation(QStandardPaths::AppDataLocation)
                + QStringLiteral("/browser-contexts/") + key, m_stack);
        m_contexts.insert(key, context);
        m_stack->addWidget(context);
        connect(context, &BrowserNetworkContext::drained, this, [this] {
            if (m_waitingForDrain)
                activateContext();
        }, Qt::QueuedConnection);
    }
    context->setPresentation(m_chromeVisible, m_canvasPresentation, m_canvasViewport, m_backgroundSuspended);
    m_stack->setCurrentWidget(context);
    m_refresh->setVisible(m_unlocked && networkTarget.isEmpty());
    if (m_unlocked && trustUnavailable) {
        context->stop(tr("TLS trust sharing is unavailable. Ask the worker owner to check network-trust.json or the native TLS provider."));
    } else if (!m_unlocked || networkTarget.isEmpty()) {
        context->stop(unavailableMessage());
    } else {
        context->setTarget(networkTarget);
        m_waitingForDrain = std::any_of(m_contexts.cbegin(), m_contexts.cend(),
            [](const BrowserNetworkContext *entry) { return entry->draining(); });
        if (m_waitingForDrain)
            context->stop(tr("Closing the previous browser session…"));
        else
            context->start();
    }
    emit activeViewChanged(nullptr);
}

BrowserWidget *RemoteBrowserWidget::localBrowser() const
{
    return m_target.isEmpty() ? m_local : nullptr;
}

QWebEngineView *RemoteBrowserWidget::activeView() const
{
    return localBrowser() ? m_local->activeView() : nullptr;
}

void RemoteBrowserWidget::navigate(const QUrl &url)
{
    if (auto *browser = localBrowser()) {
        if (browser->activeView())
            browser->navigate(url);
    }
    else if (auto *context = m_contexts.value(contextKey(m_target)))
        context->navigate(url);
}

void RemoteBrowserWidget::setChromeVisible(bool visible)
{
    m_chromeVisible = visible;
    if (m_local)
        m_local->setChromeVisible(visible);
    if (auto *context = m_contexts.value(contextKey(m_target)))
        context->setPresentation(m_chromeVisible, m_canvasPresentation, m_canvasViewport, m_backgroundSuspended);
}

void RemoteBrowserWidget::setCanvasPresentationEnabled(bool enabled)
{
    m_canvasPresentation = enabled;
    if (m_local)
        m_local->setCanvasPresentationEnabled(enabled);
    if (auto *context = m_contexts.value(contextKey(m_target)))
        context->setPresentation(m_chromeVisible, m_canvasPresentation, m_canvasViewport, m_backgroundSuspended);
}

void RemoteBrowserWidget::setCanvasViewportMode(bool enabled)
{
    m_canvasViewport = enabled;
    if (m_local)
        m_local->setCanvasViewportMode(enabled);
    if (auto *context = m_contexts.value(contextKey(m_target)))
        context->setPresentation(m_chromeVisible, m_canvasPresentation, m_canvasViewport, m_backgroundSuspended);
}

void RemoteBrowserWidget::setBackgroundSuspended(bool suspended)
{
    m_backgroundSuspended = suspended;
    if (m_local)
        m_local->setBackgroundSuspended(suspended);
    if (auto *context = m_contexts.value(contextKey(m_target)))
        context->setPresentation(m_chromeVisible, m_canvasPresentation, m_canvasViewport, m_backgroundSuspended);
}
