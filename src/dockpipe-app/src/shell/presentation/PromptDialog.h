#pragma once

#include "ContentDialog.h"
#include <QStringList>

class QLineEdit;
class QHBoxLayout;
class QPushButton;
class QVBoxLayout;
namespace dockpipe::ui { class OperationFeedback; }

class PromptDialog : public dockpipe::ui::ContentDialog {
    Q_OBJECT
public:
    struct Spec {
        QString type;
        QString title;
        QString message;
        QString defaultValue;
        QString intent;
        QString automationGroup;
        QString pathMode;
        QString fileFilter;
        QString baseDir;
        QString resourceMode;
        QString resourceSelection;
        QString resourceKind;
        QStringList filters;
        QStringList options;
        bool sensitive = false;
        bool mustExist = false;
    };

    explicit PromptDialog(const Spec &spec, QWidget *parent = nullptr);

    QString response() const;

private:
    QVBoxLayout *m_contentLayout = nullptr;
    QWidget *m_actions = nullptr;
    void buildChoiceUi();
    void buildInputUi();
    void buildConfirmUi();
    void buildFileUi();
    void buildResourceUi();
    QHBoxLayout *buildActionRow();
    void buildSubmitActions();
    void chooseFilePath();
    void validatePaths(const QStringList &paths, bool directory, const QString &response);
    QString resourceResponse() const;
    QStringList resourceEntries() const;

    QString m_type;
    QString m_defaultValue;
    QString m_response;
    QStringList m_options;
    QString m_pathMode;
    QString m_fileFilter;
    QString m_baseDir;
    QString m_resourceMode;
    QString m_resourceSelection;
    QString m_resourceKind;
    QStringList m_filters;
    bool m_sensitive = false;
    bool m_mustExist = false;
    QLineEdit *m_input = nullptr;
    QPushButton *m_submit = nullptr;
    dockpipe::ui::OperationFeedback *m_validation = nullptr;
    quint64 m_inputVersion = 0;
};
