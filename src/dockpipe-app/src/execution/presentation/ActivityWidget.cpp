#include "ActivityWidget.h"
#include "InventoryListPresentation.h"
#include "DockpipeChoices.h"
#include "LogViewerDialog.h"
#include "CanvasIcons.h"
#include "ResponsiveWidth.h"

#include <QDir>
#include <QFileDialog>
#include <QGridLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QComboBox>
#include <QResizeEvent>
#include <QScrollBar>
#include <QStackedWidget>
#include <QTimer>
#include <QTableWidget>
#include <QVBoxLayout>
#include <QUuid>

namespace {
QTableWidget *makeTable(const QStringList &headers)
{
    auto *view = new QTableWidget(0, headers.size());
    dockpipe::ui::styleInventoryList(*view, dockpipe::ui::InventoryListStyle::Embedded);
    view->setHorizontalHeaderLabels(headers);
    view->horizontalHeader()->setSectionResizeMode(QHeaderView::Stretch);
    view->horizontalHeader()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    view->verticalHeader()->hide();
    view->verticalHeader()->setDefaultSectionSize(46);
    view->setShowGrid(false);
    view->setAlternatingRowColors(true);
    view->setEditTriggers(QAbstractItemView::NoEditTriggers);
    view->setSelectionBehavior(QAbstractItemView::SelectRows);
    view->setSelectionMode(QAbstractItemView::SingleSelection);
    return view;
}
}

ActivityWidget::ActivityWidget(SessionManager &sessions, ContextStore &store, QWidget *parent)
    : QWidget(parent), m_sessions(sessions), m_store(store), m_command(this), m_logCommand(this)
{
    setObjectName("runHistoryPage");
    setAttribute(Qt::WA_StyledBackground, true);
    auto *root = new QVBoxLayout(this);
    root->setContentsMargins(28, 24, 28, 24);
    root->setSpacing(20);
    auto *title = new QLabel(tr("Runs & logs"));
    title->setObjectName(QStringLiteral("appTitle"));
    root->addWidget(title);
    auto *subtitle = new QLabel(tr("Run history, output and results — across your machines."));
    subtitle->setObjectName("appSubtitle");
    subtitle->setWordWrap(true);
    root->addWidget(subtitle);
    m_status = new QLabel;
    m_status->setObjectName("runStatus");
    m_status->setWordWrap(true);
    auto *toolbar = new QHBoxLayout;
    m_runToolbar = toolbar;
    m_location = new QComboBox;
    m_location->setObjectName("runLocation");
    m_location->addItems({tr("This computer"), tr("Remote jobs")});
    m_location->setMinimumWidth(180);
    m_location->setAccessibleName(tr("Run location"));
    toolbar->addWidget(m_location);
    toolbar->addStretch();
    m_count = new QLabel;
    m_count->setObjectName("runCount");
    m_count->setWordWrap(true);
    toolbar->addWidget(m_count);
    root->addLayout(toolbar);
    const auto emptyState = [this](bool local) {
        auto *page = new QWidget;
        page->setObjectName(local ? "localRunsEmpty" : "remoteJobsEmpty");
        auto *layout = new QVBoxLayout(page);
        layout->setContentsMargins(24, 32, 24, 32);
        layout->setSpacing(14);
        layout->addStretch();
        auto *icon = new QLabel;
        icon->setPixmap(CanvasIcons::icon(local ? CanvasIcons::Symbol::Terminal : CanvasIcons::Symbol::Monitor).pixmap(48, 48));
        layout->addWidget(icon, 0, Qt::AlignHCenter);
        auto *heading = new QLabel(local ? tr("Your runs will appear here") : tr("No remote jobs to show"));
        heading->setObjectName("runEmptyTitle");
        heading->setAlignment(Qt::AlignCenter);
        heading->setWordWrap(true);
        layout->addWidget(heading);
        auto *description = new QLabel(local
            ? tr("Launch an app or workflow from this window to follow its progress,\nopen its logs and manage the run.")
            : tr("Jobs sent to your paired machines appear here.\nRefresh to check for updates, or manage connections in Machines."));
        description->setObjectName("appSubtitle");
        description->setAlignment(Qt::AlignCenter);
        description->setWordWrap(true);
        layout->addWidget(description);
        if (local) {
            auto *browse = new QPushButton(tr("Browse workflows"));
            m_browseWorkflows = browse;
            browse->setObjectName("browseRunWorkflows");
            browse->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Workflow));
            connect(browse, &QPushButton::clicked, this, &ActivityWidget::browseWorkflowsRequested);
            layout->addWidget(browse, 0, Qt::AlignHCenter);
        }
        layout->addStretch();
        return page;
    };
    auto *tabs = new QStackedWidget;
    tabs->setObjectName("runLocationTabs");
    tabs->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    auto *local = new QWidget;
    auto *localLayout = new QVBoxLayout(local);
    m_local = makeTable({tr("Workflow / app"), tr("Run on"), tr("Status")});
    m_local->setObjectName("localActivityRuns");
    localLayout->setContentsMargins(0, 0, 0, 0);
    m_localPages = new QStackedWidget;
    m_localPages->addWidget(emptyState(true));
    m_localPages->addWidget(m_local);
    localLayout->addWidget(m_localPages, 1);
    auto *localButtons = new QHBoxLayout;
    m_localActions = localButtons;
    m_openLogs = new QPushButton(tr("Open logs"));
    m_openLogs->setObjectName("openActivityRunLogs");
    m_stopRun = new QPushButton(tr("Stop selected run"));
    m_stopRun->setObjectName("stopActivityRun");
    auto *logs = m_openLogs;
    auto *stop = m_stopRun;
    logs->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Terminal));
    localButtons->addWidget(logs);
    localButtons->addWidget(stop);
    localButtons->addStretch();
    localLayout->insertLayout(0, localButtons);
    connect(stop, &QPushButton::clicked, this, [this]() {
        if (m_local->currentRow() >= 0)
            m_sessions.stop(m_local->item(m_local->currentRow(), 0)->data(Qt::UserRole).toString());
    });
    connect(logs, &QPushButton::clicked, this, [this]() {
        if (m_local->currentRow() < 0)
            return;
        const QString id = m_local->item(m_local->currentRow(), 0)->data(Qt::UserRole).toString();
        auto *dialog = new LogViewerDialog(tr("Run logs"), m_sessions.info(id).logPath, QString(), m_sessions.isRunning(id), this);
        dialog->setAttribute(Qt::WA_DeleteOnClose);
        dialog->show();
    });
    tabs->addWidget(local);
    auto *remote = new QWidget;
    auto *remoteLayout = new QVBoxLayout(remote);
    m_jobs = makeTable({tr("Job"), tr("Machine"), tr("State")});
    remoteLayout->setContentsMargins(0, 0, 0, 0);
    m_jobs->setObjectName("remoteJobs");
    m_remotePages = new QStackedWidget;
    m_remotePages->addWidget(emptyState(false));
    m_remotePages->addWidget(m_jobs);
    remoteLayout->addWidget(m_remotePages, 1);
    m_remoteLog = new QPlainTextEdit;
    m_remoteLog->setObjectName("remoteLiveLog");
    m_remoteLog->setAccessibleName(tr("Live workflow log"));
    m_remoteLog->setReadOnly(true);
    m_remoteLog->setMaximumHeight(180);
    m_remoteLog->hide();
    remoteLayout->addWidget(m_remoteLog);
    auto *remoteButtons = new QGridLayout;
    m_remoteActions = remoteButtons;
    auto *refresh = new QPushButton(tr("Refresh jobs"));
    m_refreshJobs = refresh;
    refresh->setObjectName("refreshActivityJobs");
    m_cancelJob = new QPushButton(tr("Cancel selected job"));
    m_cancelJob->setObjectName("cancelActivityJob");
    m_downloadResult = new QPushButton(tr("Download results"));
    m_downloadResult->setObjectName("downloadActivityResult");
    m_downloadResult->setToolTip(tr("Save result artifacts and workflow logs."));
    auto *cancel = m_cancelJob;
    auto *download = m_downloadResult;
    cancel->setEnabled(false);
    download->setEnabled(false);
    remoteButtons->addWidget(refresh, 0, 0);
    remoteButtons->setColumnStretch(1, 1);
    remoteButtons->addWidget(cancel, 0, 2);
    remoteButtons->addWidget(download, 0, 3);
    remoteLayout->insertLayout(0, remoteButtons);
    tabs->addWidget(remote);
    connect(m_location, qOverload<int>(&QComboBox::currentIndexChanged), tabs, &QStackedWidget::setCurrentIndex);
    connect(m_location, qOverload<int>(&QComboBox::currentIndexChanged), this, [this](int index) {
        m_output->hide();
        m_status->clear();
        clearRemoteLog();
        updateRunControls();
        if (index == 1)
            refreshRemote();
        else
            refreshLocal();
    });
    root->addWidget(tabs, 1);
    auto *refreshTimer = new QTimer(this);
    refreshTimer->setInterval(5000);
    connect(refreshTimer, &QTimer::timeout, this, [this, tabs]() {
        if (isVisible() && tabs->currentIndex() == 1 && m_remoteLoaded && !m_command.busy())
            refreshRemote();
    });
    refreshTimer->start();
    auto *logTimer = new QTimer(this);
    logTimer->setInterval(2000);
    connect(logTimer, &QTimer::timeout, this, &ActivityWidget::refreshRemoteLog);
    logTimer->start();
    m_output = new QPlainTextEdit;
    m_output->setObjectName("detailConsole");
    m_output->setReadOnly(true);
    m_output->setMaximumBlockCount(1000);
    m_output->setMaximumHeight(160);
    m_output->hide();
    root->addWidget(m_output);
    root->addWidget(m_status);
    connect(&m_command, &RemoteCommand::output, this, [this](const QString &text) {
        m_output->appendPlainText(text.trimmed());
    });
    connect(&m_command, &RemoteCommand::busyChanged, this, [this, refresh](bool busy) {
        refresh->setEnabled(!busy);
        updateRunControls();
    });
    connect(refresh, &QPushButton::clicked, this, [this]() { refreshRemote(true); });
    connect(cancel, &QPushButton::clicked, this, [this]() {
        if (!selectedJob().isEmpty()) {
            run({"cancel", "--id", selectedJob()}, [this](bool ok, const QByteArray &) {
                if (ok)
                    refreshRemote();
            }, true);
        }
    });
    connect(download, &QPushButton::clicked, this, [this]() {
        const QString job = selectedJob();
        if (job.isEmpty())
            return;
        const QString parent = QFileDialog::getExistingDirectory(this, tr("Save result inside folder"));
        if (parent.isEmpty())
            return;
        const QString destination = QDir(parent).filePath(QStringLiteral("dockpipe-result-") + QUuid::createUuid().toString(QUuid::WithoutBraces));
        run({"result", "--id", job, "--out", destination}, [this, destination](bool ok, const QByteArray &) {
            if (ok)
                m_status->setText(tr("Result and workflow.log saved to %1").arg(destination));
        }, true);
    });
    connect(m_local, &QTableWidget::itemSelectionChanged, this, &ActivityWidget::updateRunControls);
    connect(m_jobs, &QTableWidget::itemSelectionChanged, this, &ActivityWidget::updateRunControls);
    connect(m_jobs, &QTableWidget::itemSelectionChanged, this, &ActivityWidget::refreshRemoteLog);
    updateRunControls();
    connect(&sessions, &SessionManager::sessionStarted, this, &ActivityWidget::refreshLocal);
    connect(&sessions, &SessionManager::sessionStopped, this, &ActivityWidget::refreshLocal);
    connect(&sessions, &SessionManager::sessionFailed, this, &ActivityWidget::refreshLocal);
}

void ActivityWidget::resizeEvent(QResizeEvent *event)
{
    QWidget::resizeEvent(event);
    const bool compact = event->size().width() < dockpipe::ui::compactWidth;
    if (compact == m_compact)
        return;

    m_compact = compact;
    updateMargins();
    const auto direction = compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight;
    m_runToolbar->setDirection(direction);
    m_localActions->setDirection(direction);
    m_remoteActions->setColumnStretch(0, compact ? 1 : 0);
    m_remoteActions->addWidget(m_refreshJobs, 0, 0, 1, compact ? 2 : 1);
    m_remoteActions->addWidget(m_cancelJob, compact ? 1 : 0, compact ? 0 : 2);
    m_remoteActions->addWidget(m_downloadResult, compact ? 1 : 0, compact ? 1 : 3);
    const int target = compact ? dockpipe::ui::touchTarget : 0;
    const auto touchStyle = compact ? QStringLiteral("min-height: %1px;").arg(target) : QString();
    for (auto *control : QList<QWidget *>{m_location, m_openLogs, m_stopRun, m_refreshJobs,
            m_cancelJob, m_downloadResult, m_browseWorkflows}) {
        control->setStyleSheet(touchStyle);
        control->setMinimumHeight(target);
    }
    for (auto *table : {m_local, m_jobs})
        table->verticalHeader()->setDefaultSectionSize(compact ? dockpipe::ui::touchTarget : 46);
    m_local->setColumnHidden(1, compact);
}

void ActivityWidget::updateMargins()
{
    if (m_workspaceOnly)
        layout()->setContentsMargins(8, 8, 8, 8);
    else if (m_compact)
        layout()->setContentsMargins(16, 16, 16, 16);
    else
        layout()->setContentsMargins(28, 24, 28, 24);
}

void ActivityWidget::setWorkspaceFilter(bool enabled)
{
    m_workspaceOnly = enabled;
    findChild<QLabel *>("appTitle")->setVisible(!enabled);
    findChild<QLabel *>("appSubtitle")->setVisible(!enabled);
    m_browseWorkflows->setVisible(!enabled);
    updateMargins();
    m_output->hide();
}

void ActivityWidget::setWorkdir(const QString &workdir)
{
    m_workdir = workdir;
}

void ActivityWidget::showRemoteJob(const QString &jobId)
{
    m_requestedJob = jobId;
    showRemoteJobs();
}

void ActivityWidget::showRemoteJobs()
{
    if (m_location->currentIndex() == 1)
        refreshRemote();
    else
        m_location->setCurrentIndex(1);
}

void ActivityWidget::refreshLocal()
{
    QString selected;
    if (m_local->currentRow() >= 0)
        selected = m_local->item(m_local->currentRow(), 0)->data(Qt::UserRole).toString();
    m_local->blockSignals(true);
    m_local->setRowCount(0);
    for (const auto &context : m_store.contexts) {
        if (m_workspaceOnly && QDir::cleanPath(context.workdir) != QDir::cleanPath(m_workdir))
            continue;
        const auto info = m_sessions.info(context.id);
        if (info.logPath.isEmpty())
            continue;
        const int row = m_local->rowCount();
        m_local->insertRow(row);
        auto *name = new QTableWidgetItem(context.label);
        name->setData(Qt::UserRole, context.id);
        m_local->setItem(row, 0, name);
        m_local->setItem(row, 1, new QTableWidgetItem(tr("This computer")));
        QString status = tr("Finished / stopped");
        if (m_sessions.isRunning(context.id))
            status = tr("Running");
        else if (info.status == SessionStatus::Failed)
            status = tr("Failed");
        m_local->setItem(row, 2, new QTableWidgetItem(status));
        if (context.id == selected)
            m_local->selectRow(row);
    }
    m_local->blockSignals(false);
    updateRunControls();
}

void ActivityWidget::updateRunControls()
{
    const int row = m_local->currentRow();
    auto *item = row >= 0 ? m_local->item(row, 0) : nullptr;
    m_openLogs->setEnabled(item != nullptr);
    m_stopRun->setEnabled(item && m_sessions.isRunning(item->data(Qt::UserRole).toString()));
    const bool jobSelected = m_remoteLoaded && !m_command.busy() && !selectedJob().isEmpty();
    m_cancelJob->setEnabled(jobSelected);
    m_downloadResult->setEnabled(jobSelected);
    m_localPages->setCurrentIndex(m_local->rowCount() == 0 ? 0 : 1);
    m_remotePages->setCurrentIndex(m_jobs->rowCount() == 0 ? 0 : 1);
    if (m_location->currentIndex() == 0) {
        const int count = m_local->rowCount();
        m_count->setText(count == 1 ? tr("1 local run") : tr("%1 local runs").arg(count));
    } else {
        const int count = m_jobs->rowCount();
        m_count->setText(count == 1 ? tr("1 remote job") : tr("%1 remote jobs").arg(count));
    }
}

QString ActivityWidget::selectedJob() const
{
    const int row = m_jobs->currentRow();
    auto *item = row >= 0 ? m_jobs->item(row, 0) : nullptr;
    return item ? item->text() : QString();
}

QString ActivityWidget::selectedRunningJob() const
{
    if (!isVisible() || m_location->currentIndex() != 1)
        return {};

    const int row = m_jobs->currentRow();
    const auto *status = row >= 0 ? m_jobs->item(row, 2) : nullptr;
    if (!status || status->text() != QStringLiteral("running"))
        return {};

    return selectedJob();
}

void ActivityWidget::clearRemoteLog()
{
    m_displayedLogJob.clear();
    m_remoteLog->clear();
    m_remoteLog->hide();
}

void ActivityWidget::refreshRemoteLog()
{
    const QString job = selectedRunningJob();
    if (job != m_displayedLogJob || job.isEmpty())
        clearRemoteLog();

    if (job.isEmpty() || m_logCommand.busy())
        return;

    const QString program = DockpipeChoices::operatorDockpipeBinary();
    if (program.isEmpty())
        return;

    m_logCommand.run(program, {"remote", "job-log", "--id", job, "--auth", "never"},
                     [this, job](bool ok, const QByteArray &data) {
        if (selectedRunningJob() != job)
            return;

        const auto preview = QJsonDocument::fromJson(data).object();
        if (!ok || preview.value("id").toString() != job || preview.value("status").toString() != QStringLiteral("running")) {
            clearRemoteLog();
            return;
        }

        const auto log = preview.value("log").toObject();
        const auto decoded = QByteArray::fromBase64Encoding(log.value("data").toString().toLatin1(), QByteArray::AbortOnBase64DecodingErrors);
        if (!decoded || decoded.decoded.isEmpty() || decoded.decoded.size() > 64 * 1024) {
            clearRemoteLog();
            return;
        }

        QString text = QString::fromUtf8(decoded.decoded);
        if (log.value("truncated").toBool())
            text += tr("\nLive preview limit reached. Download the results for the full retained log.");

        if (m_remoteLog->toPlainText() != text) {
            auto *scroll = m_remoteLog->verticalScrollBar();
            const int previous = scroll->value();
            const bool follow = previous == scroll->maximum();
            m_remoteLog->setPlainText(text);
            scroll->setValue(follow ? scroll->maximum() : previous);
        }

        m_displayedLogJob = job;
        m_remoteLog->show();
    }, 5000);
}

void ActivityWidget::run(const QStringList &args, RemoteCommand::Completion completion, bool allowAuthentication)
{
    if (m_command.busy())
        return;
    m_output->clear();
    m_output->hide();
    QStringList command{"remote"};
    command.append(args);
    command << QStringLiteral("--auth")
            << (allowAuthentication ? QStringLiteral("auto") : QStringLiteral("never"));
    QString error;
    const QString program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        completion(false, error.toUtf8());
        m_status->setText(error);
        m_output->setPlainText(error);
        m_output->show();
        return;
    }
    m_command.run(program, command,
                  [this, completion](bool ok, const QByteArray &data) {
        m_status->setText(ok ? tr("Up to date with the broker.") : tr("Could not complete the operation. See details below."));
        m_output->setVisible(!ok && !m_output->toPlainText().isEmpty());
        completion(ok, data);
    }, allowAuthentication ? 150000 : 30000);
}

void ActivityWidget::refreshRemote(bool allowAuthentication)
{
    if (m_command.busy())
        return;
    m_remoteLoaded = false;
    run({"info"}, [this, allowAuthentication](bool ok, const QByteArray &data) {
        if (!ok)
            return;
        QJsonParseError error;
        const auto document = QJsonDocument::fromJson(data, &error);
        if (error.error != QJsonParseError::NoError || !document.isObject()) {
            m_status->setText(tr("Could not read remote connection information. Refresh to try again."));
            return;
        }
        const auto info = document.object();
        if (info.value("broker").toObject().isEmpty()) {
            m_jobs->setRowCount(0);
            updateRunControls();
            m_status->setText(info.value("worker").toObject().isEmpty()
                ? tr("No broker is managed from this computer. Set up remote access in Machines to manage jobs.")
                : tr("This computer is paired to receive workflows. Manage remote jobs from the computer that approved pairing. If worker setup was interrupted, use Start worker service in Machines to finish it."));
            return;
        }
        loadRemoteJobs(allowAuthentication);
    }, allowAuthentication);
}

void ActivityWidget::loadRemoteJobs(bool allowAuthentication)
{
    run({"jobs"}, [this](bool ok, const QByteArray &data) {
        m_remoteLoaded = ok;
        updateRunControls();
        if (!ok)
            return;
        const bool selectingRequestedJob = !m_requestedJob.isEmpty();
        const QString selected = selectingRequestedJob ? m_requestedJob : selectedJob();
        bool selectedFound = false;
        const auto jobs = QJsonDocument::fromJson(data).array();
        m_jobs->blockSignals(true);
        m_jobs->setRowCount(0);
        for (const auto &value : jobs) {
            const auto job = value.toObject();
            const int row = m_jobs->rowCount();
            m_jobs->insertRow(row);
            m_jobs->setItem(row, 0, new QTableWidgetItem(job.value("id").toString()));
            m_jobs->setItem(row, 1, new QTableWidgetItem(job.value("node").toString()));
            m_jobs->setItem(row, 2, new QTableWidgetItem(job.value("status").toString()));
            if (job.value("id").toString() == selected) {
                m_jobs->selectRow(row);
                selectedFound = true;
            }
        }
        m_requestedJob.clear();
        if (selectingRequestedJob && !selectedFound)
            m_status->setText(tr("This job is no longer available in the broker’s job list."));
        m_jobs->blockSignals(false);
        updateRunControls();
        refreshRemoteLog();
    }, allowAuthentication);
}
