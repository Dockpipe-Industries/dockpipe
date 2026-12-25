#include "ApprovalInbox.h"

#include "DockpipeChoices.h"
#include "NotificationBell.h"
#include "RemoteAccessMonitor.h"
#include "RemoteCommand.h"

#include <QCoreApplication>
#include <QJsonArray>
#include <QJsonDocument>
#include <QMessageBox>
#include <QPushButton>
#include <QRegularExpression>

namespace {
const QString source = QStringLiteral("network-approvals");

class ApprovalInbox final : public QObject {
    Q_DECLARE_TR_FUNCTIONS(ApprovalInbox)

public:
    ApprovalInbox(NotificationBell &bell, RemoteAccessMonitor &monitor)
        : QObject(&bell), m_bell(bell), m_monitor(monitor)
    {
        connect(&m_timer, &QTimer::timeout, this, [this] { refresh(); });
        connect(&monitor, &RemoteAccessMonitor::changed, this, [this] { updateAccess(); });
        connect(&bell, &NotificationBell::pendingActionRequested, this,
                [this](const QString &category, const QString &digest) {
            if (category == source && eligible() && !m_command.busy() && !m_dialog)
                review(digest);
        });
        updateAccess();
    }

private:
    bool eligible() const
    {
        return m_monitor.scopedClient() && m_monitor.state() == RemoteAccessMonitor::State::Unlocked;
    }

    void updateAccess()
    {
        if (!eligible()) {
            m_timer.stop();
            m_command.cancel();
            m_poll.cancel();
            if (m_dialog)
                m_dialog->reject();
            m_bell.setPendingActions(source, {});
        } else if (!m_timer.isActive()) {
            m_timer.start(10000);
            refresh();
        }
    }

    void run(const QStringList &arguments, RemoteCommand::Completion done, int timeout = 8000)
    {
        QString error;
        const auto program = DockpipeChoices::operatorDockpipeBinary(&error);
        if (program.isEmpty()) {
            done(false, {});
            return;
        }

        auto &command = arguments.first() == "approval-inbox" ? m_poll : m_command;
        command.runBounded(program, QStringList{"remote"} + arguments, std::move(done), timeout, 65536);
    }

    void refresh()
    {
        if (!eligible() || m_command.busy() || m_poll.busy())
            return;

        run({"approval-inbox"}, [this](bool ok, const QByteArray &data) {
            const auto hint = QJsonDocument::fromJson(data).object();
            const auto digest = hint.value("digest").toString();
            const auto expires = QDateTime::fromString(hint.value("expires_at").toString(), Qt::ISODate);
            static const QRegularExpression validDigest(QStringLiteral("^[0-9a-f]{64}$"));
            QVector<NotificationBell::PendingAction> actions;
            if (ok && eligible() && validDigest.match(digest).hasMatch() && expires > QDateTime::currentDateTimeUtc())
                actions.append({digest, tr("Access request"), tr("Review access"), expires, {}});

            if (m_dialog && (actions.isEmpty() || digest != m_openDigest))
                m_dialog->reject();
            m_bell.setPendingActions(source, actions);
        });
    }

    void review(const QString &digest)
    {
        run({"forward-review"}, [this, digest](bool ok, const QByteArray &data) {
            const auto entry = QJsonDocument::fromJson(data).object();
            if (!eligible())
                return;
            if (!ok || digest != entry.value("review_digest").toString()) {
                m_bell.setPendingActions(source, {});
                QMessageBox::information(&m_bell, tr("Access request"), tr("Request unavailable or changed."));
                return;
            }

            const auto job = entry.value("job").toObject();
            const auto selection = entry.value("selection").toObject();
            QStringList names;
            for (const auto &name : selection.value("bindings").toArray())
                names.append(name.toString());

            const auto expires = QDateTime::fromString(entry.value("expires_at").toString(), Qt::ISODate);
            auto *box = new QMessageBox(&m_bell);
            box->setAttribute(Qt::WA_DeleteOnClose);
            box->setWindowTitle(tr("Review access"));
            box->setTextFormat(Qt::PlainText);
            box->setText(tr("Allow workflow %1 on %2 to read %3 from %4 once?\nExpires %5")
                .arg(job.value("id").toString(), job.value("node").toString(), names.join(", "),
                     selection.value("environment").toString(), expires.toLocalTime().toString()));
            box->setDetailedText(tr("Bundle %1\nSender scope %2\nBroker %3")
                .arg(job.value("bundle_hash").toString(), entry.value("sender_scope").toString(),
                     entry.value("broker_fingerprint").toString()));
            const auto host = entry.value("host_request").toObject();
            const bool localOnly = host.value("local_only").toBool();
            if (!host.isEmpty()) {
                const auto machine = host.value("host").toObject();
                box->setText(tr("%1 (PID %2) on %3 requests %4.\n%5\nExpires %6")
                    .arg(host.value("requester").toString(), QString::number(host.value("pid").toInt()),
                         machine.value("node").toString(),
                         host.value("permission").toString(), host.value("instructions").toString(),
                         expires.toLocalTime().toString()));
                box->setDetailedText(machine.value("fingerprint").toString());
            }

            auto *approve = box->addButton(tr("Approve once"), QMessageBox::AcceptRole);
            auto *deny = box->addButton(localOnly ? tr("Dismiss instructions") : tr("Deny"), QMessageBox::DestructiveRole);
            box->setDefaultButton(box->addButton(QMessageBox::Cancel));
            if (localOnly) {
                approve->hide();
            } else if (!entry.value("biometric_key").toString().isEmpty()) {
                approve->setEnabled(false);
                box->setInformativeText(tr("Approval requires the enrolled biometric device."));
            } else if (entry.value("require_pam").toBool()) {
                box->setInformativeText(tr("The host must also complete PAM authentication."));
            }

            m_dialog = box;
            m_openDigest = digest;
            connect(box, &QDialog::finished, this, [this, box, approve, deny, expires, digest] {
                m_dialog.clear();
                const auto clicked = box->clickedButton();
                if (!eligible() || (clicked != approve && clicked != deny) || expires <= QDateTime::currentDateTimeUtc())
                    return;

                m_timer.stop();
                m_poll.cancel();
                const QString action = clicked == approve ? "forward-approve" : "forward-deny";
                run({action, "--review-digest", digest}, [this](bool recorded, const QByteArray &) {
                    if (!eligible())
                        return;
                    updateAccess();
                    if (!recorded)
                        QMessageBox::warning(&m_bell, tr("Access request"), tr("Decision unconfirmed. Refresh before retrying."));
                }, 120000);
            });
            box->open();
        });
    }

    NotificationBell &m_bell;
    RemoteAccessMonitor &m_monitor;
    RemoteCommand m_command;
    RemoteCommand m_poll;
    QTimer m_timer;
    QPointer<QMessageBox> m_dialog;
    QString m_openDigest;
};
}

void attachApprovalInbox(NotificationBell &bell, RemoteAccessMonitor &monitor)
{
    new ApprovalInbox(bell, monitor);
}
