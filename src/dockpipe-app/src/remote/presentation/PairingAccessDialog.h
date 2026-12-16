#pragma once

#include "ResponsiveDialog.h"
#include <QCoreApplication>
#include <QBoxLayout>
#include <QJsonArray>
#include <functional>

class AccessChoiceCatalog;
class AccessScopePicker;
class QCheckBox;
class QComboBox;
class QLabel;
class QListWidget;
class QPushButton;
class QScrollArea;
class QStackedWidget;

class PairingAccessDialog final : public dockpipe::ui::ResponsiveDialog {
    Q_DECLARE_TR_FUNCTIONS(RemoteWidget)

public:
    struct Destination {
        QString name;
        QString fingerprint;
        bool local = false;
    };

    PairingAccessDialog(QWidget *parent, const QString &name, const QString &code,
                        const QList<Destination> &targets, bool offerLocalSetup);

    std::function<void(const QJsonArray &)> submit;
    std::function<void()> cancelSubmission;
    void submissionFinished(bool success, const QString &error);
    void reject() override;

private:
    struct Permission {
        QString id;
        QCheckBox *check;
        AccessScopePicker *scope;
        QBoxLayout *row;
        QLabel *issue;
    };
    struct Machine {
        Destination target;
        QScrollArea *scroll;
        QList<Permission> permissions;
    };

    void resizeEvent(QResizeEvent *event) override;
    void updateLayout(int width);
    void updateSelection();
    enum Preset { Custom, ReadOnly, Full, Clear };
    void applyPreset(Preset choice);
    void copyPermissions();

    QList<Machine> m_destinations;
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
