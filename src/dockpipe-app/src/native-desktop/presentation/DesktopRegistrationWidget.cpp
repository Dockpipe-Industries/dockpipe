#include "DesktopRegistrationWidget.h"
#include "DesktopPermissionAccess.h"

#include <QCoreApplication>
#include <QFutureWatcher>
#include <QLabel>
#include <QMessageBox>
#include <QPushButton>
#include <QVBoxLayout>
#include <QtConcurrent/QtConcurrentRun>

namespace {
QString consent()
{
    const auto permissions = createDesktopPermissionAccess();
    auto state = [&](DesktopPermission permission) {
        switch (permissions->state(permission)) {
        case DesktopPermissionState::Allowed:
            return DesktopRegistrationWidget::tr("allowed");
        case DesktopPermissionState::NotAllowed:
            return DesktopRegistrationWidget::tr("not allowed");
        default:
            return DesktopRegistrationWidget::tr("unknown");
        }
    };
    return DesktopRegistrationWidget::tr("macOS consent · Screen Recording %1 · Accessibility %2")
        .arg(state(DesktopPermission::ScreenCapture), state(DesktopPermission::Accessibility));
}

QString describe(const DesktopRegistration &row)
{
    QStringList lines{row.label + " · " + row.jobStatus, row.request};
    if (row.images) {
        const auto &images = *row.images;
        auto pin = [](bool matches) { return matches ? DesktopRegistrationWidget::tr("matches") : DesktopRegistrationWidget::tr("changed"); };
        const auto &descriptor = images.descriptor;
        if (!descriptor.package.isEmpty())
            lines << descriptor.package + " " + descriptor.packageVersion;
        lines << descriptor.modulePath << descriptor.stateDirectory << images.hostPath;
        lines << DesktopRegistrationWidget::tr("Native SDK 1.0 · ABI 1 · %1 host template references").arg(descriptor.templateKeys.size());
        if (row.distributionVerified)
            lines << DesktopRegistrationWidget::tr("Installation verified");
        const auto host = images.descriptor.trust == NativeWorkerHostDescriptor::Trust::Production
            ? DesktopRegistrationWidget::tr("team policy %1").arg(images.descriptor.teamIdentifier)
            : pin(images.hostMatches());
        lines << DesktopRegistrationWidget::tr("App %1 · bundled CLI %2 · module %3")
            .arg(host, pin(images.cliMatches()), pin(images.moduleMatches));
    }
    const auto &status = row.readiness;
    if (!status.isEmpty()) {
        auto flag = [&](const char *key) { return status.value(key).toBool() ? DesktopRegistrationWidget::tr("yes") : DesktopRegistrationWidget::tr("no"); };
        lines << status.value("node").toString() + " · " + status.value("endpoint").toString()
              << DesktopRegistrationWidget::tr("Worker %1").arg(status.value("worker_fingerprint").toString())
              << DesktopRegistrationWidget::tr("Broker %1").arg(status.value("broker_fingerprint").toString())
              << DesktopRegistrationWidget::tr("Saved grants · view %1 · input %2").arg(flag("view_granted"), flag("input_granted"))
              << DesktopRegistrationWidget::tr("Broker verified %1 · live view %2 · live input %3")
                     .arg(flag("verified"), flag("view_ready"), flag("input_ready"))
              << status.value("detail").toString();
    }
    if (!row.problem.isEmpty())
        lines << row.problem;
    return lines.join('\n');
}

template<class Result, class Task, class Callback>
void background(QWidget *owner, Task task, Callback done)
{
    auto *watcher = new QFutureWatcher<Result>(owner);
    QObject::connect(watcher, &QFutureWatcher<Result>::finished, owner, [watcher, done] {
        watcher->deleteLater();
        done(watcher->result());
    });
    watcher->setFuture(QtConcurrent::run(task));
}
} // namespace

DesktopRegistrationWidget::DesktopRegistrationWidget(QWidget *parent)
    : QWidget(parent)
{
    auto *layout = new QVBoxLayout(this);
    layout->setContentsMargins(0, 0, 0, 0);
    m_refresh = new QPushButton(tr("Refresh native registrations"), this);
    layout->addWidget(m_refresh, 0, Qt::AlignLeft);
    connect(m_refresh, &QPushButton::clicked, this, &DesktopRegistrationWidget::refresh);
    m_message = new QLabel(this);
    m_message->setTextFormat(Qt::PlainText);
    m_message->setWordWrap(true);
    layout->addWidget(m_message);
    m_entries = new QVBoxLayout;
    layout->addLayout(m_entries);
}

void DesktopRegistrationWidget::showEvent(QShowEvent *event)
{
    QWidget::showEvent(event);
    if (!m_busy) {
        m_message->clear();
        refresh();
    }
}

void DesktopRegistrationWidget::refresh()
{
    if (m_busy)
        return;
    const auto reports = QCoreApplication::instance()->property("nativeUpgradeReports").toStringList();
    if (!reports.isEmpty() && m_message->text().isEmpty())
        m_message->setText(tr("Startup upgrade results") + "\n" + reports.join('\n'));
    m_busy = true;
    setEnabled(false);
    background<QList<DesktopRegistration>>(this, discoverDesktopRegistrations,
        [this](const auto &entries) { render(entries); });
}

void DesktopRegistrationWidget::render(const QList<DesktopRegistration> &entries)
{
    while (auto *item = m_entries->takeAt(0)) {
        item->widget()->hide();
        item->widget()->deleteLater();
        delete item;
    }
    m_busy = false;
    setEnabled(true);
    if (entries.isEmpty()) {
        m_entries->addWidget(new QLabel(tr("No native package services found.")));
        return;
    }
    auto *permissions = new QLabel(consent());
    permissions->setWordWrap(true);
    m_entries->addWidget(permissions);
    for (const auto &entry : entries) {
        auto *summary = new QLabel(describe(entry));
        summary->setTextFormat(Qt::PlainText);
        summary->setTextInteractionFlags(Qt::TextSelectableByMouse);
        summary->setWordWrap(true);
        m_entries->addWidget(summary);
        if (!entry.problem.isEmpty() || !entry.images)
            continue;

        QString action = entry.desktopWorker() ? tr("Check desktop") : tr("Check native package");
        if (entry.hasVerifiedSelection())
            action = entry.desktopWorker() ? tr("Repair and restart desktop…") : tr("Upgrade and restart package…");
        auto *button = new QPushButton(action);
        m_entries->addWidget(button, 0, Qt::AlignLeft);
        connect(button, &QPushButton::clicked, this, [this, entry] {
            if (entry.hasVerifiedSelection())
                repair(entry);
            else
                check(entry);
        });
    }
}

void DesktopRegistrationWidget::check(DesktopRegistration selected)
{
    m_message->setText(tr("Verifying the selected native package and its installation…"));
    m_busy = true;
    setEnabled(false);
    background<DesktopRegistration>(this, [selected] {
            return checkDesktopRegistration(selected);
        },
        [this](const auto &result) {
            m_message->setText(tr("Selected registration only. Refresh to show all registrations."));
            render({result});
        });
}

void DesktopRegistrationWidget::repair(DesktopRegistration selected)
{
    QMessageBox confirm(QMessageBox::Warning, tr("Reactivate native package"),
        tr("Update the selected host and CLI pins and dependent templates if needed, then restart this package? Active sessions may disconnect. Pairing and grants stay unchanged.\n\n")
            + describe(selected) + tr("\nApp SHA-256 ") + selected.images->hostHash
            + tr("\nCLI SHA-256 ") + selected.images->cliHash + "\n" + consent(),
        QMessageBox::Yes | QMessageBox::No, this);
    confirm.setTextFormat(Qt::PlainText);
    confirm.setDefaultButton(QMessageBox::No);
    if (confirm.exec() != QMessageBox::Yes)
        return;

    m_busy = true;
    setEnabled(false);
    m_message->setText(tr("Verifying the registration, restarting and checking activation…"));
    background<QString>(this, [selected] { return reactivateDesktopRegistration(selected); },
        [this](const QString &result) {
            m_message->setText(result + "\n" + consent());
            m_busy = false;
            refresh();
        });
}
