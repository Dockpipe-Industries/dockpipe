#pragma once

#include "PairingMachine.h"
#include "ResponsiveDialog.h"
#include <QCoreApplication>
#include <QList>
#include <QJsonArray>
#include <functional>

class AccessChoiceCatalog;
class QBoxLayout;
class QComboBox;
class QLabel;
class QListWidget;
class QPushButton;
class QStackedWidget;

class PairingAccessDialog final : public dockpipe::ui::ResponsiveDialog {
    Q_DECLARE_TR_FUNCTIONS(RemoteWidget)

public:
    PairingAccessDialog(QWidget *parent, const QString &name, const QString &code,
                        const QList<PairingDestination> &targets, bool offerLocalSetup);

    std::function<void(const QJsonArray &)> submit;
    std::function<void()> cancelSubmission;
    void submissionFinished(bool success, const QString &error);
    void reject() override;

private:
    void resizeEvent(QResizeEvent *event) override;
    void updateLayout(int width);
    void updateSelection();
    enum Preset { Custom, ReadOnly, Full, Clear };
    void applyPreset(Preset choice);
    void copyPermissions();

    QList<PairingMachine> m_destinations;
    AccessChoiceCatalog *m_catalog;
    QWidget *m_editor;
    QListWidget *m_list;
    QComboBox *m_machines;
    QStackedWidget *m_pages;
    QBoxLayout *m_actions;
    QPushButton *m_copy;
    QPushButton *m_approve;
    QPushButton *m_nextIssue;
    QLabel *m_selection;
    QLabel *m_error;
    QJsonArray m_grants;
    bool m_batch = false;
    bool m_submitting = false;
};
