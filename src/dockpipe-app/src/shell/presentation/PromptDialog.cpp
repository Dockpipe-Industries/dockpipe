#include "PromptDialog.h"
#include "OperationFeedback.h"
#include "ResponsiveWidth.h"

#include <QDir>
#include <QFileDialog>
#include <QFileInfo>
#include <QFrame>
#include <QFutureWatcher>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QVBoxLayout>
#include <QtConcurrentRun>

namespace {

QString actionButtonObjectName(const QString &option)
{
    const QString folded = option.trimmed().toCaseFolded();
    if (folded.contains(QStringLiteral("cancel")))
        return QStringLiteral("dangerButton");
    if (folded.contains(QStringLiteral("enable")) || folded.contains(QStringLiteral("allow")) ||
        folded.contains(QStringLiteral("continue")) || folded.contains(QStringLiteral("ok")) ||
        folded.contains(QStringLiteral("yes")))
        return QStringLiteral("primaryButton");
    return QStringLiteral("secondaryButton");
}

QPushButton *makeActionButton(const QString &label, QWidget *parent)
{
    auto *button = new QPushButton(label, parent);
    button->setObjectName(actionButtonObjectName(label));
    button->setCursor(Qt::PointingHandCursor);
    button->setAutoDefault(false);
    button->setMinimumHeight(42);
    return button;
}

} // namespace

PromptDialog::PromptDialog(const Spec &spec, QWidget *parent)
    : ContentDialog(parent, spec.title.isEmpty() ? tr("Dockpipe Prompt") : spec.title),
      m_type(spec.type), m_defaultValue(spec.defaultValue), m_response(spec.defaultValue),
      m_options(spec.options), m_pathMode(spec.pathMode), m_fileFilter(spec.fileFilter), m_baseDir(spec.baseDir),
      m_resourceMode(spec.resourceMode), m_resourceSelection(spec.resourceSelection),
      m_resourceKind(spec.resourceKind), m_filters(spec.filters), m_sensitive(spec.sensitive),
      m_mustExist(spec.mustExist)
{
    setModal(true);
    auto *content = new QWidget;
    m_contentLayout = new QVBoxLayout(content);
    m_contentLayout->setContentsMargins(0, 0, 0, 0);
    m_contentLayout->setSpacing(14);

    auto *card = new QFrame(content);
    card->setObjectName(QStringLiteral("promptDialogCard"));
    auto *cardLay = new QVBoxLayout(card);
    cardLay->setContentsMargins(20, 20, 20, 20);
    cardLay->setSpacing(12);

    QString eyebrowText = tr("Action Required");
    QString hintText;
    if (spec.intent == QStringLiteral("host-mutation")) {
        eyebrowText = tr("System Change");
        hintText = tr("This action may install software, change local configuration, or restart services.");
    } else if (spec.intent == QStringLiteral("destructive")) {
        eyebrowText = tr("Review Carefully");
        hintText = tr("This action may overwrite or remove existing state.");
    } else if (spec.intent == QStringLiteral("credential-use")) {
        eyebrowText = tr("Credential Use");
        hintText = tr("This action will use configured credentials to access an external service.");
    }

    auto *eyebrow = new QLabel(eyebrowText, card);
    eyebrow->setObjectName(QStringLiteral("promptEyebrow"));

    auto *body = new QLabel(spec.message, card);
    body->setObjectName(QStringLiteral("promptBody"));
    body->setWordWrap(true);

    cardLay->addWidget(eyebrow);
    cardLay->addWidget(body);
    if (!hintText.isEmpty()) {
        auto *hint = new QLabel(hintText, card);
        hint->setObjectName(QStringLiteral("promptHint"));
        hint->setWordWrap(true);
        cardLay->addWidget(hint);
    }

    m_contentLayout->addWidget(card);

    if (m_type == QStringLiteral("choice")) {
        buildChoiceUi();
    } else if (m_type == QStringLiteral("resource")) {
        buildResourceUi();
    } else if (m_type == QStringLiteral("file")) {
        buildFileUi();
    } else if (m_type == QStringLiteral("input")) {
        buildInputUi();
    } else {
        buildConfirmUi();
    }

    if (m_input) {
        m_input->setAccessibleName(windowTitle());
        if (m_mustExist && (m_type == QStringLiteral("file") || m_type == QStringLiteral("resource"))) {
            m_validation = new dockpipe::ui::OperationFeedback;
            m_validation->setObjectName(QStringLiteral("promptPathFeedback"));
            m_validation->hide();
            m_contentLayout->addWidget(m_validation);
            connect(m_input, &QLineEdit::textChanged, this, [this] {
                ++m_inputVersion;
                m_input->setAccessibleDescription({});
                if (m_validation->outcome() == dockpipe::ui::OperationFeedback::Outcome::Failed) {
                    m_validation->reset();
                    m_validation->hide();
                }
            });
        }
    }

    auto rows = content->findChildren<QHBoxLayout *>();
    auto actions = content->findChildren<QPushButton *>();
    rows.append(m_actions->findChildren<QHBoxLayout *>());
    actions.append(m_actions->findChildren<QPushButton *>());
    setContent(content, m_actions, 640);
    setCompactLayout([cardLay, rows, actions](bool compact) {
        const int inset = compact ? 10 : 20;
        cardLay->setContentsMargins(inset, inset, inset, inset);
        for (auto *row : rows)
            row->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);

        const QString style = compact ? QStringLiteral("QPushButton { min-height: %1px; }").arg(dockpipe::ui::touchTarget) : QString();
        for (auto *button : actions)
            button->setStyleSheet(style);
    });
    if (m_input)
        m_input->setFocus(Qt::OtherFocusReason);
}

QString PromptDialog::response() const
{
    return m_response;
}

void PromptDialog::chooseFilePath()
{
    QString current = m_input ? m_input->text() : m_defaultValue;
    if (current.isEmpty())
        current = m_baseDir;
    const bool resource = m_type == QStringLiteral("resource");
    const bool directory = resource ? m_resourceKind == QStringLiteral("directory")
                                    : m_pathMode == QStringLiteral("open-dir");
    const bool multiple = resource && m_resourceSelection == QStringLiteral("multi") && !directory;
    const bool save = resource ? m_resourceMode == QStringLiteral("new") && !multiple && !directory
                               : m_pathMode == QStringLiteral("save-file");
    const QString effectiveFilter = !m_filters.isEmpty() ? m_filters.join(QStringLiteral(";;")) : m_fileFilter;
    auto *picker = new QFileDialog(this, windowTitle(), current, resource ? effectiveFilter : m_fileFilter);
    picker->setAttribute(Qt::WA_DeleteOnClose);
    picker->setAcceptMode(save ? QFileDialog::AcceptSave : QFileDialog::AcceptOpen);
    if (directory) {
        picker->setFileMode(QFileDialog::Directory);
        picker->setOption(QFileDialog::ShowDirsOnly);
    } else if (multiple) {
        picker->setFileMode(QFileDialog::ExistingFiles);
    } else {
        picker->setFileMode(save ? QFileDialog::AnyFile : QFileDialog::ExistingFile);
    }
    connect(picker, &QFileDialog::filesSelected, this, [this, multiple](const QStringList &paths) {
        if (!paths.isEmpty() && m_input)
            m_input->setText(multiple ? paths.join(QStringLiteral("; ")) : paths.first());
    });
    picker->QDialog::open();
}

void PromptDialog::validatePaths(const QStringList &paths, bool directory, const QString &response)
{
    if (!m_mustExist || paths.isEmpty()) {
        m_response = response;
        accept();
        return;
    }

    using Feedback = dockpipe::ui::OperationFeedback;
    const auto ticket = m_validation->begin(tr("Checking selected paths…"));
    m_validation->show();
    m_submit->setEnabled(false);
    const auto inputVersion = m_inputVersion;
    auto *checked = new QFutureWatcher<bool>(this);
    connect(checked, &QFutureWatcher<bool>::finished, this, [this, checked, ticket, directory, response, inputVersion] {
        const bool valid = checked->result();
        checked->deleteLater();
        m_submit->setEnabled(true);
        if (inputVersion != m_inputVersion) {
            m_validation->reset();
            m_validation->hide();
            return;
        }
        if (valid) {
            m_validation->finish(ticket, Feedback::Outcome::Succeeded);
            m_response = response;
            accept();
            return;
        }

        const QString error = directory ? tr("Choose an existing directory before continuing.")
                                        : tr("Choose an existing file before continuing.");
        m_validation->finish(ticket, Feedback::Outcome::Failed, error);
        m_input->setAccessibleDescription(error);
        m_input->setFocus(Qt::OtherFocusReason);
    });
    checked->setFuture(QtConcurrent::run([paths, directory, base = m_baseDir] {
        for (const auto &path : paths) {
            QFileInfo info(path);
            if (info.isRelative() && !base.isEmpty())
                info = QFileInfo(QDir(base).filePath(path));
            if (!info.exists() || (directory && !info.isDir()))
                return false;
        }

        return true;
    }));
}

QStringList PromptDialog::resourceEntries() const
{
    const QString raw = m_input ? m_input->text() : m_defaultValue;
    QStringList out;
    const QStringList parts = raw.split(QLatin1Char(';'), Qt::SkipEmptyParts);
    for (QString part : parts) {
        part = part.trimmed();
        if (part.size() >= 2 && ((part.startsWith(QLatin1Char('"')) && part.endsWith(QLatin1Char('"'))) ||
                                 (part.startsWith(QLatin1Char('\'')) && part.endsWith(QLatin1Char('\''))))) {
            part = part.mid(1, part.size() - 2).trimmed();
        }
        if (!part.isEmpty())
            out.append(part);
    }
    return out;
}

QString PromptDialog::resourceResponse() const
{
    const QStringList entries = resourceEntries();
    if (m_resourceSelection == QStringLiteral("multi")) {
        QJsonArray values;
        for (const QString &entry : entries)
            values.append(entry);
        return QString::fromUtf8(QJsonDocument(values).toJson(QJsonDocument::Compact));
    }
    if (entries.isEmpty())
        return QString();
    return entries.first();
}

QHBoxLayout *PromptDialog::buildActionRow()
{
    m_actions = new QFrame(this);
    m_actions->setObjectName(QStringLiteral("promptActionPanel"));
    auto *row = new QHBoxLayout(m_actions);
    row->setContentsMargins(16, 12, 16, 12);
    row->setSpacing(10);
    row->addStretch();
    return row;
}

void PromptDialog::buildSubmitActions()
{
    auto *row = buildActionRow();
    auto *cancel = makeActionButton(tr("Cancel"), m_actions);
    cancel->setObjectName(QStringLiteral("secondaryButton"));
    m_submit = makeActionButton(tr("Continue"), m_actions);
    m_submit->setObjectName(QStringLiteral("primaryButton"));
    m_submit->setDefault(true);
    row->addWidget(cancel);
    row->addWidget(m_submit);
    connect(cancel, &QPushButton::clicked, this, &QDialog::reject);
}

void PromptDialog::buildChoiceUi()
{
    auto *outer = m_contentLayout;
    auto *actionsFrame = new QFrame(this);
    actionsFrame->setObjectName(QStringLiteral("promptActionPanel"));
    auto *actionsLay = new QVBoxLayout(actionsFrame);
    actionsLay->setContentsMargins(16, 16, 16, 16);
    actionsLay->setSpacing(10);

    auto *hint = new QLabel(tr("Choose how Dockpipe should continue."), actionsFrame);
    hint->setObjectName(QStringLiteral("promptHint"));
    actionsLay->addWidget(hint);

    for (const QString &option : m_options) {
        auto *button = makeActionButton(option, actionsFrame);
        actionsLay->addWidget(button);
        connect(button, &QPushButton::clicked, this, [this, option]() {
            m_response = option;
            accept();
        });
    }

    outer->addWidget(actionsFrame);
    auto *row = buildActionRow();
    auto *cancel = makeActionButton(tr("Cancel"), m_actions);
    cancel->setObjectName(QStringLiteral("secondaryButton"));
    row->addWidget(cancel);
    connect(cancel, &QPushButton::clicked, this, &QDialog::reject);
}

void PromptDialog::buildInputUi()
{
    auto *outer = m_contentLayout;
    auto *inputFrame = new QFrame(this);
    inputFrame->setObjectName(QStringLiteral("promptActionPanel"));
    auto *inputLay = new QVBoxLayout(inputFrame);
    inputLay->setContentsMargins(16, 16, 16, 16);
    inputLay->setSpacing(12);

    m_input = new QLineEdit(inputFrame);
    m_input->setObjectName(QStringLiteral("promptInput"));
    m_input->setText(m_defaultValue);
    if (m_sensitive)
        m_input->setEchoMode(QLineEdit::Password);
    inputLay->addWidget(m_input);

    buildSubmitActions();
    connect(m_submit, &QPushButton::clicked, this, [this] {
        m_response = m_input ? m_input->text() : m_defaultValue;
        accept();
    });

    outer->addWidget(inputFrame);
}

void PromptDialog::buildFileUi()
{
    auto *outer = m_contentLayout;
    auto *inputFrame = new QFrame(this);
    inputFrame->setObjectName(QStringLiteral("promptActionPanel"));
    auto *inputLay = new QVBoxLayout(inputFrame);
    inputLay->setContentsMargins(16, 16, 16, 16);
    inputLay->setSpacing(12);

    if (!m_fileFilter.isEmpty()) {
        auto *hint = new QLabel(tr("Allowed files: %1").arg(m_fileFilter), inputFrame);
        hint->setObjectName(QStringLiteral("promptHint"));
        hint->setWordWrap(true);
        inputLay->addWidget(hint);
    }

    auto *row = new QHBoxLayout;
    row->setSpacing(10);
    m_input = new QLineEdit(inputFrame);
    m_input->setObjectName(QStringLiteral("promptInput"));
    m_input->setText(m_defaultValue);
    row->addWidget(m_input, 1);
    auto *browse = makeActionButton(tr("Browse…"), inputFrame);
    browse->setObjectName(QStringLiteral("secondaryButton"));
    row->addWidget(browse);
    inputLay->addLayout(row);

    buildSubmitActions();
    connect(browse, &QPushButton::clicked, this, [this]() { chooseFilePath(); });
    connect(m_submit, &QPushButton::clicked, this, [this] {
        const QString selected = m_input ? m_input->text().trimmed() : m_defaultValue;
        const QStringList paths = selected.isEmpty() ? QStringList{} : QStringList{selected};
        validatePaths(paths, m_pathMode == QStringLiteral("open-dir"), selected);
    });

    outer->addWidget(inputFrame);
}

void PromptDialog::buildResourceUi()
{
    auto *outer = m_contentLayout;
    auto *inputFrame = new QFrame(this);
    inputFrame->setObjectName(QStringLiteral("promptActionPanel"));
    auto *inputLay = new QVBoxLayout(inputFrame);
    inputLay->setContentsMargins(16, 16, 16, 16);
    inputLay->setSpacing(12);

    QStringList hints;
    if (!m_filters.isEmpty())
        hints.append(tr("Allowed files: %1").arg(m_filters.join(QStringLiteral(";;"))));
    if (m_resourceSelection == QStringLiteral("multi"))
        hints.append(tr("Separate multiple paths with ';' or use Browse…"));
    if (!hints.isEmpty()) {
        auto *hint = new QLabel(hints.join(QStringLiteral("\n")), inputFrame);
        hint->setObjectName(QStringLiteral("promptHint"));
        hint->setWordWrap(true);
        inputLay->addWidget(hint);
    }

    auto *row = new QHBoxLayout;
    row->setSpacing(10);
    m_input = new QLineEdit(inputFrame);
    m_input->setObjectName(QStringLiteral("promptInput"));
    m_input->setText(m_defaultValue);
    row->addWidget(m_input, 1);
    auto *browse = makeActionButton(tr("Browse…"), inputFrame);
    browse->setObjectName(QStringLiteral("secondaryButton"));
    row->addWidget(browse);
    inputLay->addLayout(row);

    buildSubmitActions();
    connect(browse, &QPushButton::clicked, this, [this]() { chooseFilePath(); });
    connect(m_submit, &QPushButton::clicked, this, [this] {
        validatePaths(resourceEntries(), m_resourceKind == QStringLiteral("directory"), resourceResponse());
    });

    outer->addWidget(inputFrame);
}

void PromptDialog::buildConfirmUi()
{
    auto *actionsLay = buildActionRow();

    const QString yesLabel = tr("Yes");
    const QString noLabel = tr("No");

    auto *negative = makeActionButton(noLabel, m_actions);
    auto *positive = makeActionButton(yesLabel, m_actions);
    negative->setObjectName(QStringLiteral("secondaryButton"));
    positive->setObjectName(QStringLiteral("primaryButton"));
    actionsLay->addWidget(negative);
    actionsLay->addWidget(positive);
    negative->setDefault(true);
    negative->setFocus();

    connect(negative, &QPushButton::clicked, this, [this, noLabel]() {
        m_response = noLabel.toCaseFolded() == m_defaultValue.toCaseFolded() ? m_defaultValue : QStringLiteral("no");
        reject();
    });
    connect(positive, &QPushButton::clicked, this, [this]() {
        m_response = QStringLiteral("yes");
        accept();
    });
}
