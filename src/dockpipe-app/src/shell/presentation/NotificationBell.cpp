#include "NotificationBell.h"

#include "AccessibleAnnouncement.h"
#include "CanvasIcons.h"
#include "ContentDialog.h"
#include "RemoteAccessMonitor.h"

#include <QAction>
#include <algorithm>
#include <QCheckBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFrame>
#include <QFontMetrics>
#include <QHBoxLayout>
#include <QLabel>
#include <QMenu>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QScreen>
#include <QStyle>
#include <QTimer>
#include <QVBoxLayout>
#include <QWidgetAction>

namespace {
void addHeading(QMenu &menu, const QString &text)
{
    auto *label = new QLabel(text);
    label->setObjectName("notificationSection");
    auto *action = new QWidgetAction(&menu);
    action->setDefaultWidget(label);
    menu.addAction(action);
}

QString readableStatus(const RemoteAccessMonitor &monitor)
{
    const QString detail = monitor.detail();
    if (detail.size() <= 600)
        return detail;
    return detail.left(600) + QChar(0x2026);
}
}

NotificationBell::NotificationBell(RemoteAccessMonitor &monitor, QWidget *parent)
    : QToolButton(parent), m_monitor(monitor)
{
    setObjectName("notificationBell");
    setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Bell));
    setIconSize(QSize(18, 18));
    setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    setPopupMode(QToolButton::InstantPopup);
    setCursor(Qt::ArrowCursor);
    auto *notifications = new QMenu(this);
    notifications->setObjectName("applicationNotifications");
    setMenu(notifications);
    connect(notifications, &QMenu::aboutToShow, this, [this, notifications]() {
        notifications->clear();
        const auto now = QDateTime::currentDateTimeUtc();
        if (pendingActionCount() > 0)
            addHeading(*notifications, tr("ACTION REQUIRED"));
        for (auto source = m_pendingActions.cbegin(); source != m_pendingActions.cend(); ++source) {
            for (const auto &notice : source.value()) {
                if (notice.expiresAt.isValid() && notice.expiresAt <= now)
                    continue;

                const auto title = fontMetrics().elidedText(notice.title, Qt::ElideRight, 200);
                auto *action = notifications->addAction(
                    tr("%1 · %2").arg(notice.actionLabel, title).replace("&", "&&"));
                action->setObjectName("pendingNotificationAction");
                action->setToolTip(notice.title);
                connect(action, &QAction::triggered, this, [this, sourceId = source.key(), id = notice.id]() {
                    const auto actions = m_pendingActions.constFind(sourceId);
                    if (actions == m_pendingActions.cend())
                        return;

                    const auto now = QDateTime::currentDateTimeUtc();
                    const auto pending = std::find_if(actions->cbegin(), actions->cend(), [&](const auto &notice) {
                        return notice.id == id && (!notice.expiresAt.isValid() || notice.expiresAt > now);
                    });
                    if (pending == actions->cend())
                        return;

                    if (pending->details.isEmpty()) {
                        emit pendingActionRequested(sourceId, id);
                        return;
                    }

                    auto *dialog = new dockpipe::ui::ContentDialog(this, pending->title);
                    dialog->setObjectName(QStringLiteral("operationFailureDetails"));
                    auto *body = new QWidget;
                    auto *layout = new QVBoxLayout(body);
                    layout->setContentsMargins(0, 0, 0, 0);
                    auto *details = new QPlainTextEdit(pending->details, body);
                    details->setObjectName(QStringLiteral("operationFailureLog"));
                    details->setReadOnly(true);
                    details->setAccessibleName(pending->title);
                    layout->addWidget(details);

                    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Close);
                    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
                    dialog->setContent(body, buttons, 560);
                    dialog->openFor(this, buttons->button(QDialogButtonBox::Close));
                });
            }
        }
        addHeading(*notifications, tr("REMOTE ACCESS"));
        auto *description = new QLabel(readableStatus(m_monitor));
        description->setObjectName("remoteNotificationDetail");
        m_notificationDetail = description;
        description->setTextFormat(Qt::PlainText);
        description->setWordWrap(true);
        description->setFixedWidth(300);
        auto *content = new QWidgetAction(notifications);
        content->setDefaultWidget(description);
        notifications->addAction(content);
        notifications->addSeparator();
        m_unlockAction = notifications->addAction(tr("Unlock remote access…"), this, &NotificationBell::showUnlockPrompt);
        m_unlockAction->setVisible(m_monitor.state() == RemoteAccessMonitor::State::Locked);
        m_unlockAction->setEnabled(!m_monitor.busy());
        notifications->addAction(tr("Security settings…"), this, &NotificationBell::securitySettingsRequested);
        notifications->addAction(tr("Check again"), &m_monitor, &RemoteAccessMonitor::refresh);
        if (!m_desktopCodecId.isEmpty()) {
            addHeading(*notifications, tr("REMOTE DESKTOP"));
            const auto codecId = m_desktopCodecId;
            auto *tip = new QWidget(notifications);
            auto *layout = new QVBoxLayout(tip);
            auto *description = new QLabel(m_desktopCodecReason, tip);
            description->setTextFormat(Qt::PlainText);
            description->setWordWrap(true);
            description->setFixedWidth(300);
            layout->addWidget(description);

            auto *install = new QPushButton(tr("Install %1").arg(m_desktopCodecTitle), tip);
            install->setObjectName(QStringLiteral("desktopCodecTipInstall"));
            layout->addWidget(install);
            connect(install, &QPushButton::clicked, this, [this, notifications, codecId] {
                notifications->hide();
                m_desktopCodecUnread = false;
                updateState();
                emit desktopCodecInstallRequested(codecId);
            });

            auto *dismiss = new QCheckBox(tr("Don’t show this again"), tip);
            dismiss->setObjectName(QStringLiteral("desktopCodecTipDismiss"));
            layout->addWidget(dismiss);
            connect(dismiss, &QCheckBox::toggled, this, [this, notifications, codecId](bool checked) {
                if (checked) {
                    notifications->hide();
                    emit desktopCodecTipDismissed(codecId);
                }
            });
            auto *action = new QWidgetAction(notifications);
            action->setDefaultWidget(tip);
            notifications->addAction(action);
        }
        addHeading(*notifications, tr("WORKFLOW ACTIVITY"));
        if (m_workflows.isEmpty()) {
            auto *empty = notifications->addAction(tr("No completed workflows in this app session"));
            empty->setEnabled(false);
        }
        const int shown = qMin(8, int(m_workflows.size()));
        for (int index = 0; index < shown; ++index) {
            const WorkflowNotice notice = m_workflows[index];
            QString outcome = tr("Completed");
            if (notice.outcome == WorkflowOutcome::Failed)
                outcome = tr("Failed");
            else if (notice.outcome == WorkflowOutcome::Stopped)
                outcome = tr("Stopped");
            const QString title = fontMetrics().elidedText(notice.title, Qt::ElideRight, 240).replace("&", "&&");
            auto *action = notifications->addAction(
                (notice.unread ? QString::fromUtf8("● ") : QString())
                + title + tr(" — %1 · %2").arg(outcome, notice.time.toLocalTime().toString("HH:mm")));
            action->setObjectName("workflowNotification");
            action->setToolTip(notice.title + " · " + outcome);
            connect(action, &QAction::triggered, this, [this, notice]() {
                for (auto &stored : m_workflows) {
                    if (stored.id == notice.id)
                        stored.unread = false;
                }
                updateState();
                if (notice.remoteJob.isEmpty())
                    emit workflowLogsRequested(notice.title, notice.logPath);
                else
                    emit remoteJobRequested(notice.remoteJob);
            });
        }
        notifications->addAction(tr("Workflow history…"), this, &NotificationBell::workflowHistoryRequested);
        addHeading(*notifications, tr("PIPELANG EDITOR"));
        if (!m_pipeLangProblem.isEmpty()) {
            auto *detail = new QLabel(m_pipeLangProblem);
            detail->setObjectName("pipeLangNotificationDetail");
            detail->setTextFormat(Qt::PlainText);
            detail->setWordWrap(true);
            detail->setFixedWidth(300);
            auto *problem = new QWidgetAction(notifications);
            problem->setDefaultWidget(detail);
            notifications->addAction(problem);
        }
        notifications->addAction(tr("Configure PipeLang server…"), this, &NotificationBell::configurePipeLangRequested);
        notifications->addAction(tr("Stop PipeLang server"), this, &NotificationBell::stopPipeLangRequested);

        if (unreadCount() > 0) {
            notifications->addAction(tr("Mark all as read"), this, [this]() {
                for (auto &notice : m_workflows)
                    notice.unread = false;
                m_pipeLangUnread = false;
                m_desktopCodecUnread = false;
                updateState();
            });
        }
    });
    connect(&m_monitor, &RemoteAccessMonitor::changed, this, &NotificationBell::updateState);
    connect(&m_monitor, &RemoteAccessMonitor::unlockFinished, this, [this](bool unlocked) {
        m_unlockRequested = false;
        if (unlocked && m_prompt)
            m_prompt->accept();
        updateState();
    });
    updateState();
}

void NotificationBell::setPendingActions(const QString &source, const QVector<PendingAction> &actions)
{
    if (actions.isEmpty())
        m_pendingActions.remove(source);
    else
        m_pendingActions.insert(source, actions);
    updateState();
}

void NotificationBell::setOperationFailure(const QString &source, const QString &id, const QString &title,
                                           const QString &actionLabel, const QString &details)
{
    auto actions = m_pendingActions.value(source);
    auto existing = std::find_if(actions.begin(), actions.end(), [&id](const auto &item) {
        return item.id == id;
    });
    const bool announceNewCondition = !details.isEmpty() && (existing == actions.end() || existing->title != title);

    if (details.isEmpty()) {
        if (existing == actions.end())
            return;
        actions.erase(existing);
    } else {
        const auto bounded = details.right(4096);
        if (existing == actions.end()) {
            actions.append({id, title, actionLabel, {}, bounded});
        } else if (existing->details != bounded || existing->title != title || existing->actionLabel != actionLabel) {
            *existing = {id, title, actionLabel, {}, bounded};
        } else {
            return;
        }
    }

    setPendingActions(source, actions);
    if (announceNewCondition && window()->isActiveWindow())
        dockpipe::ui::announceForAccessibility(*this, title);
}

int NotificationBell::pendingActionCount() const
{
    const auto now = QDateTime::currentDateTimeUtc();
    int count = 0;
    for (const auto &actions : m_pendingActions) {
        count += std::count_if(actions.cbegin(), actions.cend(), [&](const auto &notice) {
            return !notice.expiresAt.isValid() || notice.expiresAt > now;
        });
    }
    return count;
}

int NotificationBell::unreadCount() const
{
    int count = (m_pipeLangUnread ? 1 : 0) + (m_desktopCodecUnread ? 1 : 0);
    for (const auto &notice : m_workflows) {
        if (notice.unread)
            ++count;
    }
    return count;
}

void NotificationBell::setDesktopCodecTip(const QString &codecId, const QString &title, const QString &reason)
{
    if (codecId == m_desktopCodecId && title == m_desktopCodecTitle && reason == m_desktopCodecReason)
        return;
    m_desktopCodecId = codecId;
    m_desktopCodecTitle = title;
    m_desktopCodecReason = reason;
    m_desktopCodecUnread = !codecId.isEmpty();
    updateState();
}

void NotificationBell::setPipeLangProblem(const QString &message)
{
    const QString bounded = message.size() > 600 ? message.left(600) + QChar(0x2026) : message;
    if (m_pipeLangProblem == bounded)
        return;

    m_pipeLangProblem = bounded;
    m_pipeLangUnread = !bounded.isEmpty();
    updateState();
}

void NotificationBell::notifyRemoteWorkflow(const QString &title, const QString &jobId, WorkflowOutcome outcome)
{
    notifyWorkflow(title, QString(), outcome);
    m_workflows.first().remoteJob = jobId;
}

void NotificationBell::notifyWorkflow(const QString &title, const QString &logPath, WorkflowOutcome outcome)
{
    m_workflows.prepend({++m_nextId, title, logPath, outcome, QDateTime::currentDateTimeUtc(), true});
    // The bell is a bounded activity inbox; retained run history remains canonical.
    if (m_workflows.size() > 50)
        m_workflows.removeLast();
    updateState();
}

QWidget *NotificationBell::createMachinesNotice(QWidget *parent)
{
    auto *notice = new QFrame(parent);
    notice->setObjectName("remoteAccessNotice");
    auto *row = new QHBoxLayout(notice);
    row->setContentsMargins(20, 12, 20, 12);
    row->setSpacing(16);
    m_noticeText = new QLabel(notice);
    m_noticeText->setTextFormat(Qt::PlainText);
    m_noticeText->setWordWrap(true);
    row->addWidget(m_noticeText, 1);
    m_noticeAction = new QPushButton(notice);
    m_noticeAction->setObjectName("remoteNoticeAction");
    row->addWidget(m_noticeAction);
    connect(m_noticeAction, &QPushButton::clicked, this, [this]() {
        if (m_monitor.state() == RemoteAccessMonitor::State::Locked)
            showUnlockPrompt();
        else
            emit securitySettingsRequested();
    });
    m_notice = notice;
    updateState();
    return notice;
}

void NotificationBell::machinesEntered()
{
    m_machinesActive = true;
    m_visitPending = true;
    m_monitor.refresh();
}

void NotificationBell::machinesLeft()
{
    m_machinesActive = false;
    m_visitPending = false;
}

void NotificationBell::updateState()
{
    using State = RemoteAccessMonitor::State;
    const State state = m_monitor.state();
    const bool locked = state == State::Locked;
    const bool unavailable = state == State::Unavailable;
    QString label = tr("Notifications");
    if (locked)
        label = tr("Remote locked");
    else if (unavailable)
        label = tr("Remote unavailable");
    const int pending = pendingActionCount();
    const int unread = unreadCount();
    if (pending > 0 && !locked && !unavailable)
        label = tr("Action required");
    if (pending + unread > 0)
        label += QStringLiteral(" · %1").arg(pending + unread);
    setText(label);
    setAccessibleName(label + ". " + readableStatus(m_monitor));
    setToolTip(readableStatus(m_monitor));
    setProperty("needsAttention", locked || unavailable || pending + unread > 0);
    style()->unpolish(this);
    style()->polish(this);
    if (m_notificationDetail)
        m_notificationDetail->setText(readableStatus(m_monitor));
    if (m_unlockAction) {
        m_unlockAction->setVisible(locked);
        m_unlockAction->setEnabled(!m_monitor.busy());
    }
    if (m_notice) {
        m_notice->setVisible(locked || unavailable);
        m_noticeText->setText(locked
            ? tr("Remote access is locked. Unlock to manage your machines and use remote workflows.")
            : readableStatus(m_monitor));
        m_noticeAction->setText(locked ? tr("Unlock…") : tr("Security settings…"));
        m_noticeAction->setEnabled(!m_monitor.busy());
    }
    if (m_prompt) {
        const QString explanation = tr("Authenticate with your computer to manage machines and run workflows remotely.")
            + QStringLiteral("\n\n") + m_monitor.detail();
        if (m_promptDetail->toPlainText() != explanation)
            m_promptDetail->setPlainText(explanation);
        m_promptUnlock->setEnabled(locked && !m_monitor.busy());
        m_promptUnlock->setText(m_unlockRequested ? tr("Authenticating…") : tr("Unlock remote access"));
        if (state == State::Unlocked || state == State::Inactive)
            m_prompt->accept();
    }
    // Consume one visit only after the fresh, non-interactive status check ends.
    if (m_visitPending && !m_monitor.busy() && state != State::Checking) {
        m_visitPending = false;
        if (locked)
            QTimer::singleShot(0, this, [this]() {
                if (m_machinesActive)
                    showUnlockPrompt();
            });
    }
}

void NotificationBell::showUnlockPrompt()
{
    if (m_monitor.state() != RemoteAccessMonitor::State::Locked)
        return;
    if (m_prompt) {
        m_prompt->raise();
        return;
    }
    auto *dialog = new QDialog(window());
    dialog->setObjectName("remoteUnlockDialog");
    dialog->setWindowTitle(tr("Unlock remote access"));
    dialog->setWindowModality(Qt::WindowModal);
    dialog->setAttribute(Qt::WA_DeleteOnClose);
    dialog->setFixedWidth(460);
    auto *column = new QVBoxLayout(dialog);
    column->setContentsMargins(24, 24, 24, 24);
    column->setSpacing(16);

    m_promptDetail = new QPlainTextEdit(dialog);
    m_promptDetail->setObjectName("remoteUnlockDetail");
    m_promptDetail->setReadOnly(true);
    m_promptDetail->setFrameShape(QFrame::NoFrame);
    m_promptDetail->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    m_promptDetail->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Ignored);
    const int availableHeight = window()->screen()->availableGeometry().height();
    const int preferredHeight = m_promptDetail->fontMetrics().lineSpacing() * 7;
    m_promptDetail->setMinimumHeight(qMin(preferredHeight, availableHeight / 2));
    column->addWidget(m_promptDetail, 1);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    m_promptUnlock = buttons->addButton(tr("Unlock remote access"), QDialogButtonBox::AcceptRole);
    m_promptUnlock->setObjectName("remoteUnlockConfirm");
    connect(m_promptUnlock, &QPushButton::clicked, this, [this]() {
        if (m_monitor.busy())
            return;
        m_unlockRequested = true;
        m_monitor.unlock();
        updateState();
    });
    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    connect(dialog, &QDialog::rejected, this, [this]() {
        if (m_unlockRequested)
            m_monitor.cancelUnlock();
    });
    connect(dialog, &QDialog::finished, this, [this]() {
        m_prompt.clear();
        m_unlockRequested = false;
    });
    column->addWidget(buttons);
    m_prompt = dialog;
    updateState();
    dialog->open();
}
