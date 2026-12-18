#pragma once

#include "RemoteCommand.h"
#include "ResponsiveDialog.h"
#include <QCoreApplication>

class QLabel;
class QLineEdit;
class QPushButton;

class LocalWorkerDialog final : public dockpipe::ui::ResponsiveDialog {
    Q_DECLARE_TR_FUNCTIONS(LocalWorkerDialog)

public:
    LocalWorkerDialog(QWidget *parent, QString binary, QString address, QString node, bool paired);

private:
    using Action = void (LocalWorkerDialog::*)();
    void startPairing();
    void finishPairing(bool approved);
    void reviewRequest();
    void approveRequest();
    void enableWorker();
    void installService();
    void showAction(const QString &message, const QString &label, Action action);
    void run(QStringList arguments, const QString &progress, std::function<void(const QByteArray &)> success);

    QString m_binary;
    QString m_address;
    QLineEdit *m_node;
    QLabel *m_status;
    QPushButton *m_action;
    Action m_next = nullptr;
    enum class PairingResult { Waiting, Approved, Failed };
    PairingResult m_pairingResult = PairingResult::Waiting;
    QString m_code;
    QString m_diagnostic;
    RemoteCommand m_broker;
    RemoteCommand m_request;
};
