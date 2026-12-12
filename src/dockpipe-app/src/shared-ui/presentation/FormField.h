#pragma once

#include "ResponsiveWidth.h"

#include <QAccessible>
#include <QBoxLayout>
#include <QCoreApplication>
#include <QFormLayout>
#include <QLabel>
#include <QPalette>
#include <QPushButton>
#include <QStringList>
#include <QWidget>

namespace dockpipe::ui {

class FormField final : public QWidget {
public:
    enum class Requirement { Unspecified, Optional, Required };

    FormField(QFormLayout &form, QWidget &editor, const QString &label, const QString &help = {},
              Requirement requirement = Requirement::Unspecified, QPushButton *browse = nullptr)
        : QWidget(form.parentWidget()), m_editor(editor), m_browse(browse), m_helpText(help),
          m_originalDescription(editor.accessibleDescription()), m_editorMinimumHeight(editor.minimumHeight()),
          m_browseMinimumHeight(browse ? browse->minimumHeight() : 0), m_required(requirement == Requirement::Required)
    {
        QString visibleLabel = label;
        if (requirement == Requirement::Required)
            visibleLabel = QCoreApplication::translate("FormField", "%1 (required)").arg(label);
        else if (requirement == Requirement::Optional)
            visibleLabel = QCoreApplication::translate("FormField", "%1 (optional)").arg(label);

        auto *fieldLabel = makeLabel(visibleLabel);
        fieldLabel->setBuddy(&editor);
        if (editor.accessibleName().isEmpty())
            editor.setAccessibleName(visibleLabel);

        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        layout->setSpacing(4);
        if (browse) {
            auto *row = new QWidget(this);
            m_editorLayout = new QHBoxLayout(row);
            m_editorLayout->setContentsMargins(0, 0, 0, 0);
            m_editorLayout->setSpacing(8);
            m_editorLayout->addWidget(&editor, 1);
            m_editorLayout->addWidget(browse);
            layout->addWidget(row);
        } else {
            layout->addWidget(&editor);
        }

        if (!help.isEmpty()) {
            auto *helpLabel = makeLabel(help);
            helpLabel->setObjectName(QStringLiteral("hintText"));
            layout->addWidget(helpLabel);
        }

        m_error = makeLabel({});
        m_error->setObjectName(QStringLiteral("formFieldError"));
        m_error->setForegroundRole(QPalette::BrightText);
        m_error->hide();
        layout->addWidget(m_error);
        form.addRow(fieldLabel, this);
        updateAccessibleDescription();
    }

    QWidget &editor() const { return m_editor; }
    bool isRequired() const { return m_required; }

    void setCompact(bool compact)
    {
        m_editor.setMinimumHeight(compact ? qMax(m_editorMinimumHeight, touchTarget) : m_editorMinimumHeight);
        if (m_editorLayout) {
            m_editorLayout->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
            m_browse->setMinimumHeight(compact ? qMax(m_browseMinimumHeight, touchTarget) : m_browseMinimumHeight);
        }
    }

    void setError(const QString &message)
    {
        m_error->setText(message.isEmpty() ? QString()
            : QCoreApplication::translate("FormField", "Error: %1").arg(message));
        m_error->setVisible(!message.isEmpty());
        updateAccessibleDescription();
    }

private:
    static QLabel *makeLabel(const QString &text)
    {
        auto *label = new QLabel(text);
        label->setWordWrap(true);
        label->setTextFormat(Qt::PlainText);
        return label;
    }

    void updateAccessibleDescription()
    {
        QStringList description;
        for (const auto &part : {m_error->text(), m_helpText, m_originalDescription}) {
            if (!part.isEmpty())
                description.append(part);
        }

        const QString text = description.join(QLatin1Char('\n'));
        if (m_editor.accessibleDescription() == text)
            return;

        m_editor.setAccessibleDescription(text);
        if (QAccessible::isActive()) {
            QAccessibleEvent changed(&m_editor, QAccessible::DescriptionChanged);
            QAccessible::updateAccessibility(&changed);
        }
    }

    QWidget &m_editor;
    QPushButton *m_browse;
    QBoxLayout *m_editorLayout = nullptr;
    QLabel *m_error;
    QString m_helpText;
    QString m_originalDescription;
    int m_editorMinimumHeight;
    int m_browseMinimumHeight;
    bool m_required;
};

} // namespace dockpipe::ui
