#include "AccessMatrixDialog.h"
#include "InventoryListPresentation.h"
#include "AccessScopePicker.h"
#include "EnvironmentDialog.h"

#include <QApplication>
#include <QCheckBox>
#include <QClipboard>
#include <QComboBox>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QGroupBox>
#include <QHeaderView>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPushButton>
#include <QRegularExpression>
#include <QScrollArea>
#include <QSet>
#include <QSignalBlocker>
#include <QTabBar>
#include <QTabWidget>
#include <QTreeWidget>
#include <QVBoxLayout>
#include <algorithm>
#include <array>
#include <utility>

namespace {

constexpr int maxRules = 128;

QString label(const char *text)
{
    return QCoreApplication::translate("AccessMatrixDialog", text);
}

struct ScopeField {
    const char *key;
    const char *caption;
};

constexpr ScopeField folders{"roots", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Folder grant IDs")};
constexpr ScopeField permissions{"profiles", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Host permission IDs")};
constexpr ScopeField profiles{"profiles", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Workflow profile names")};
constexpr ScopeField bundles{"bundles", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Workflow bundle SHA-256 values")};
constexpr ScopeField containers{"containers", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Full container IDs")};
constexpr ScopeField addresses{"addresses", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Addresses and ports")};

struct Feature {
    const char *key;
    const char *caption;
    int tab;
    std::array<ScopeField, 3> scopes{};
};

constexpr Feature features[]{
    {"files.read", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Read files"), 0, {folders}},
    {"files.write", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Write files"), 0, {folders}},
    {"git.read", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Read Git repositories"), 0, {folders}},
    {"git.write", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Modify Git repositories"), 0, {folders}},
    {"git.publish", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Publish Git changes"), 0, {folders}},
    {"desktop.view", QT_TRANSLATE_NOOP("AccessMatrixDialog", "View Remote Desktop"), 1},
    {"desktop.control", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Control Remote Desktop"), 1},
    {"desktop.administrator-input", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Request administrator control"), 1},
    {"containers.read", QT_TRANSLATE_NOOP("AccessMatrixDialog", "View containers"), 2, {containers}},
    {"containers.control", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Manage containers"), 2, {containers}},
    {"terminal.host", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Full terminal access"), 2, {folders}},
    {"terminal.restricted", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Open a restricted terminal"), 2, {folders}},
    {"terminal.container", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Open a container terminal"), 2, {containers}},
    {"approvals.host", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Review host permissions"), 5, {permissions}},
    {"approvals.bindings", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Approve workflow secret access"), 5, {bundles}},
    {"workflows.run", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Run workflows"), 3, {profiles, bundles, folders}},
    {"browser.connect", QT_TRANSLATE_NOOP("AccessMatrixDialog", "Connect to a browser service"), 4, {addresses}},
    {"monitoring.system", QT_TRANSLATE_NOOP("AccessMatrixDialog", "View system monitoring"), 4},
    {"monitoring.containers", QT_TRANSLATE_NOOP("AccessMatrixDialog", "View container monitoring"), 4},
};

constexpr const char *tabNames[]{
    QT_TRANSLATE_NOOP("AccessMatrixDialog", "Files & Git"), QT_TRANSLATE_NOOP("AccessMatrixDialog", "Desktop"),
    QT_TRANSLATE_NOOP("AccessMatrixDialog", "Containers & Terminal"), QT_TRANSLATE_NOOP("AccessMatrixDialog", "Workflows"),
    QT_TRANSLATE_NOOP("AccessMatrixDialog", "Browser & Monitoring"),
    QT_TRANSLATE_NOOP("AccessMatrixDialog", "Approvals"),
};

QString scopeText(const QJsonArray &values)
{
    QStringList text;
    for (const auto &value : values)
        text.append(value.toString());
    return text.join(QStringLiteral(", "));
}

class AccessRuleDialog final : public dockpipe::ui::ContentDialog {
public:
    AccessRuleDialog(const QJsonObject &rule, const QJsonArray &machines, const QJsonArray &rules, QWidget *parent)
        : ContentDialog(parent, rule.isEmpty() ? label("Add access rule") : label("Edit access rule")),
          m_originalGrants(rule.value("grants").toArray()), m_user(rule.value("user").toObject())
    {
        setObjectName(QStringLiteral("accessRuleDialog"));
        auto *body = new QWidget;
        auto *layout = new QVBoxLayout(body);
        layout->setContentsMargins(0, 0, 0, 0);
        auto *category = new QComboBox(this);
        category->setObjectName(QStringLiteral("accessRuleCategory"));
        category->setAccessibleName(label("Permission category"));
        layout->addWidget(category);
        auto *tabs = new QTabWidget(this);
        layout->addWidget(tabs, 1);

        auto *identities = new QWidget(tabs);
        auto *identityForm = new QFormLayout(identities);
        tabs->addTab(EnvironmentDialog::scrollContent(identities), label("Computers"));
        auto *paste = new QPushButton(label("Paste scoped access registration"), identities);
        paste->setObjectName(QStringLiteral("accessRulePasteRegistration"));
        identityForm->addRow(paste);
        auto *registrationHelp = new QLabel(label("On the source computer, copy its registration from Settings → Security → Set up scoped access."), identities);
        registrationHelp->setWordWrap(true);
        identityForm->addRow(registrationHelp);
        const auto source = rule.value("source").toObject();
        m_source = field(identityForm, label("From computer"), source.value("node").toString(), "accessRuleSource");
        m_sourceFingerprint = field(identityForm, label("Source fingerprint"), source.value("fingerprint").toString(), "accessRuleSourceFingerprint");
        m_clientKey = field(identityForm, label("Client public key"), rule.value("client_key").toString(), "accessRuleClientKey");
        m_tokenHash = field(identityForm, label("Client token hash"), rule.value("client_token_hash").toString(), "accessRuleTokenHash");
        auto *registered = new QComboBox(identities);
        registered->addItem(label("Choose an existing device…"));
        QSet<QString> clients;
        for (const auto &entry : rules) {
            const auto existing = entry.toObject();
            const auto client = existing.value("client_key").toString();
            if (client.isEmpty() || clients.contains(client))
                continue;
            clients.insert(client);

            const auto device = existing.value("source").toObject().value("node").toString();
            registered->addItem(label("%1 · %2").arg(device, client.left(8)), existing.toVariantMap());
        }
        identityForm->insertRow(0, label("Registered device"), registered);
        registered->setEnabled(!clients.isEmpty());
        auto *account = new QLabel(identities);
        account->setTextFormat(Qt::PlainText);
        account->setWordWrap(true);
        identityForm->insertRow(1, account);
        const auto updateAccount = [this, account] {
            account->setVisible(!m_user.isEmpty());
            account->setText(label("Required network account: %1").arg(m_user.value("subject").toString()));
        };
        m_accountClientKey = m_clientKey->text();
        updateAccount();
        connect(registered, &QComboBox::activated, this, [this, registered, updateAccount](int index) {
            if (index == 0)
                return;
            const auto existing = QJsonObject::fromVariantMap(registered->currentData().toMap());
            const auto source = existing.value("source").toObject();
            const auto key = existing.value("client_key").toString();
            if (m_accountClientKey != key) {
                m_user = existing.value("user").toObject();
                m_accountClientKey = key;
            }
            m_source->setText(source.value("node").toString());
            m_sourceFingerprint->setText(source.value("fingerprint").toString());
            m_clientKey->setText(key);
            m_tokenHash->setText(existing.value("client_token_hash").toString());
            updateAccount();
        });
        const auto destination = rule.value("destination").toObject();
        m_destination = field(identityForm, label("To computer"), destination.value("node").toString(), "accessRuleDestination");
        m_destinationFingerprint = field(identityForm, label("Destination fingerprint"), destination.value("fingerprint").toString(), "accessRuleDestinationFingerprint");
        if (!machines.isEmpty()) {
            auto *paired = new QComboBox(identities);
            paired->setObjectName(QStringLiteral("accessRulePairedDestination"));
            paired->addItem(label("Choose a paired computer…"));
            for (const auto &entry : machines) {
                const auto machine = entry.toObject();
                if (!machine.value("node").toString().isEmpty() && !machine.value("fingerprint").toString().isEmpty())
                    paired->addItem(machine.value("node").toString(), machine.toVariantMap());
            }
            identityForm->addRow(label("Paired destination"), paired);
            connect(paired, &QComboBox::activated, this, [this, paired](int index) {
                if (index == 0)
                    return;
                const auto machine = paired->currentData().toMap();
                m_destination->setText(machine.value("node").toString());
                m_destinationFingerprint->setText(machine.value("fingerprint").toString());
            });
        }

        QHash<QString, QJsonObject> saved;
        for (const auto &entry : m_originalGrants) {
            const auto grant = entry.toObject();
            saved.insert(grant.value("feature").toString(), grant);
        }
        std::array<QVBoxLayout *, std::size(tabNames)> groups{};
        for (size_t index = 0; index < groups.size(); ++index) {
            auto *content = new QWidget;
            groups[index] = new QVBoxLayout(content);
            tabs->addTab(EnvironmentDialog::scrollContent(content), label(tabNames[index]));
        }
        QVector<QFormLayout *> forms{identityForm};
        auto *catalog = new AccessChoiceCatalog(this);
        for (const auto &feature : features) {
            auto *group = new QGroupBox(label(feature.caption));
            group->setCheckable(true);
            const auto key = QString::fromLatin1(feature.key);
            group->setObjectName(QStringLiteral("accessGrant-") + key);
            group->setChecked(saved.contains(key));
            auto *scopeForm = new QFormLayout(group);
            forms.append(scopeForm);
            FeatureControls controls{key, group, nullptr, {}};
            for (const auto &scope : feature.scopes) {
                if (!scope.key)
                    break;
                const auto scopeKey = QString::fromLatin1(scope.key);
                if (!controls.picker && key != QStringLiteral("terminal.host") && !key.startsWith("approvals.")) {
                    controls.picker = new AccessScopePicker(key, scopeKey, saved.value(key), catalog, [this] {
                        return qMakePair(m_destination->text().trimmed(), m_destinationFingerprint->text().trimmed());
                    }, group);
                    scopeForm->addRow(controls.picker);
                    for (auto *destinationField : {m_destination, m_destinationFingerprint}) {
                        connect(destinationField, &QLineEdit::textChanged, controls.picker,
                                &AccessScopePicker::refreshDestination);
                    }
                    continue;
                }
                auto *text = field(scopeForm, label(scope.caption),
                                   scopeText(saved.value(key).value(scopeKey).toArray()), scope.key, 32 * 264);
                text->setPlaceholderText(label("Separate values with commas"));
                controls.scopes.append({scopeKey, text});
            }
            if (controls.picker && !controls.scopes.isEmpty()) {
                const auto updateScopeFields = [picker = controls.picker, fields = controls.scopes] {
                    for (const auto &field : fields)
                        field.second->setEnabled(picker->isLimited());
                };
                controls.picker->setSelectionChanged(updateScopeFields);
                updateScopeFields();
            }
            if (key.startsWith("approvals.")) {
                const auto message = key == "approvals.host"
                    ? label("Use only the required IDs. Linux supports pam and polkit. macOS supports macos-auth, macos-screen, macos-files, macos-accessibility and macos-automation. Windows supports windows-hello and windows-uac. Privacy and UAC prompts stay on the machine.")
                    : label("This device can approve access to secret values for the listed workflow bundles. Grant only to a trusted reviewer.");
                auto *notice = new QLabel(message, group);
                notice->setWordWrap(true);
                scopeForm->addRow(notice);
            }
            if (key == QStringLiteral("desktop.administrator-input")) {
                auto *notice = new QLabel(label("Requires desktop view and control. The Windows computer still approves each request."), group);
                notice->setWordWrap(true);
                scopeForm->addRow(notice);
            }
            if (key == QStringLiteral("terminal.host")) {
                auto *notice = new QLabel(label("Folder grants set the starting folder. The shell uses the worker account’s filesystem permissions."), group);
                notice->setWordWrap(true);
                scopeForm->addRow(notice);
            }
            groups[feature.tab]->addWidget(group);
            m_features.append(controls);
        }
        for (auto *group : groups)
            group->addStretch();

        m_error = new QLabel(this);
        m_error->setWordWrap(true);
        m_error->setTextFormat(Qt::PlainText);
        m_error->hide();
        layout->addWidget(m_error);
        connect(paste, &QPushButton::clicked, this, [this] { pasteRegistration(); });
        auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel, this);
        connect(buttons, &QDialogButtonBox::accepted, this, [this] { validateRule(); });
        connect(buttons, &QDialogButtonBox::rejected, this, &QDialog::reject);
        setContent(body, buttons, 790);

        for (int index = 0; index < tabs->count(); ++index)
            category->addItem(tabs->tabText(index));
        connect(category, &QComboBox::currentIndexChanged, tabs, &QTabWidget::setCurrentIndex);
        connect(tabs, &QTabWidget::currentChanged, category, &QComboBox::setCurrentIndex);
        setCompactLayout([category, tabs, forms, buttons, paste](bool compact) {
            category->setVisible(compact);
            category->setMinimumHeight(dockpipe::ui::touchTarget);
            tabs->tabBar()->setVisible(!compact);
            paste->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
            for (auto *form : forms) {
                form->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);
                const auto fields = form->parentWidget()->findChildren<QLineEdit *>(QString{}, Qt::FindDirectChildrenOnly);
                for (auto *field : fields)
                    field->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
            }
            EnvironmentDialog::arrangeButtons(buttons, compact);
        });
    }

    QJsonObject rule() const { return m_rule; }

private:
    struct FeatureControls {
        QString key;
        QGroupBox *group;
        AccessScopePicker *picker;
        QVector<QPair<QString, QLineEdit *>> scopes;
    };

    static QLineEdit *field(QFormLayout *form, const QString &caption, const QString &value,
                            const char *name, int maximumLength = 1024)
    {
        auto *text = new QLineEdit;
        text->setObjectName(QString::fromLatin1(name));
        text->setMaxLength(maximumLength);
        text->setText(value);
        form->addRow(caption, text);
        return text;
    }

    void showError(const QString &error)
    {
        m_error->setText(error);
        m_error->show();
    }

    void pasteRegistration()
    {
        const auto text = QApplication::clipboard()->text();
        const auto registration = text.size() <= 4096 ? QJsonDocument::fromJson(text.toUtf8()).object() : QJsonObject{};
        const auto source = registration.value("source").toObject();
        if (source.value("node").toString().isEmpty() || source.value("fingerprint").toString().isEmpty()
            || registration.value("client_key").toString().isEmpty() || registration.value("client_token_hash").toString().isEmpty()) {
            showError(label("Copy the scoped access registration from the source computer’s Security settings."));
            return;
        }
        m_source->setText(source.value("node").toString());
        m_sourceFingerprint->setText(source.value("fingerprint").toString());
        m_clientKey->setText(registration.value("client_key").toString());
        m_tokenHash->setText(registration.value("client_token_hash").toString());
        m_error->hide();
    }

    void validateRule()
    {
        static const QRegularExpression identifier(QStringLiteral("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$"));
        static const QRegularExpression digest(QStringLiteral("^[a-f0-9]{64}$"));
        static const QRegularExpression key(QStringLiteral("^[A-Za-z0-9_-]{43}$"));
        const QString source = m_source->text().trimmed();
        const QString destination = m_destination->text().trimmed();
        if (!identifier.match(source).hasMatch() || !identifier.match(destination).hasMatch() || source == destination
            || !digest.match(m_sourceFingerprint->text().trimmed()).hasMatch()
            || !digest.match(m_destinationFingerprint->text().trimmed()).hasMatch()
            || !digest.match(m_tokenHash->text().trimmed()).hasMatch() || !key.match(m_clientKey->text().trimmed()).hasMatch()) {
            showError(label("Enter two different computer names, their fingerprints, and the source’s scoped registration."));
            return;
        }

        QVector<QJsonObject> grants;
        QSet<QString> selectedFeatures;
        for (const auto &feature : m_features) {
            if (!feature.group->isChecked())
                continue;
            QJsonObject grant{{"feature", feature.key}};
            for (const auto &scope : feature.scopes) {
                QJsonArray values;
                for (const auto &item : scope.second->text().split(QLatin1Char(','), Qt::SkipEmptyParts)) {
                    if (!item.trimmed().isEmpty())
                        values.append(item.trimmed());
                }
                if (!values.isEmpty())
                    grant.insert(scope.first, values);
            }
            if (feature.picker) {
                if (!feature.picker->write(grant, grant.contains("bundles"))) {
                    showError(label("Choose an allowed scope for %1.").arg(feature.group->title()));
                    return;
                }
                if (grant.value("scope").toString() == "all") {
                    grant.remove("bundles");
                    grant.remove("roots");
                }
            } else if (!feature.scopes.isEmpty() && grant.size() == 1) {
                showError(label("Enter the required scope for %1.").arg(feature.group->title()));
                return;
            }
            grants.append(grant);
            selectedFeatures.insert(feature.key);
        }
        if (grants.isEmpty()) {
            showError(label("Choose at least one permission or remove this rule from the matrix."));
            return;
        }
        if (selectedFeatures.contains(QStringLiteral("desktop.administrator-input")) &&
            (!selectedFeatures.contains(QStringLiteral("desktop.view")) || !selectedFeatures.contains(QStringLiteral("desktop.control")))) {
            showError(label("Administrator input requires both desktop view and desktop control."));
            return;
        }
        QJsonArray ordered;
        for (const auto &original : m_originalGrants) {
            const auto existingFeature = original.toObject().value("feature");
            const auto found = std::find_if(grants.begin(), grants.end(), [&existingFeature](const QJsonObject &grant) {
                return grant.value("feature") == existingFeature;
            });
            if (found == grants.end())
                continue;

            ordered.append(*found);
            grants.erase(found);
        }
        for (const auto &grant : grants)
            ordered.append(grant);

        const auto clientKey = m_clientKey->text().trimmed();
        if (!m_user.isEmpty() && m_accountClientKey != clientKey) {
            QMessageBox confirm(QMessageBox::Question, label("Keep the required network account?"),
                label("This rule uses a different registration. Keep the account requirement for %1?")
                    .arg(m_user.value("subject").toString()),
                QMessageBox::Yes | QMessageBox::Cancel, this);
            confirm.setTextFormat(Qt::PlainText);
            confirm.setDefaultButton(QMessageBox::Cancel);
            if (confirm.exec() != QMessageBox::Yes)
                return;
        }

        m_rule = {{"source", QJsonObject{{"node", source}, {"fingerprint", m_sourceFingerprint->text().trimmed()}}},
                  {"destination", QJsonObject{{"node", destination}, {"fingerprint", m_destinationFingerprint->text().trimmed()}}},
                  {"client_key", m_clientKey->text().trimmed()}, {"client_token_hash", m_tokenHash->text().trimmed()}, {"grants", ordered}};
        if (!m_user.isEmpty())
            m_rule.insert("user", m_user);
        accept();
    }

    QLineEdit *m_source = nullptr;
    QLineEdit *m_sourceFingerprint = nullptr;
    QLineEdit *m_destination = nullptr;
    QLineEdit *m_destinationFingerprint = nullptr;
    QLineEdit *m_clientKey = nullptr;
    QLineEdit *m_tokenHash = nullptr;
    QLabel *m_error = nullptr;
    QVector<FeatureControls> m_features;
    QJsonArray m_originalGrants;
    QJsonObject m_user;
    QString m_accountClientKey;
    QJsonObject m_rule;
};

} // namespace

AccessMatrixDialog::AccessMatrixDialog(QJsonArray rules, const QJsonArray &machines, QWidget *parent,
                                       const QJsonArray &groups, const QJsonArray &links)
    : ContentDialog(parent, label("Access policy")), m_rules(std::move(rules)),
      m_machines(machines), m_groups(groups), m_links(links)
{
    auto *body = new QWidget;
    auto *layout = new QVBoxLayout(body);
    layout->setContentsMargins(0, 0, 0, 0);
    auto *notice = new QLabel(label("Each rule grants access in one direction. Saving updates your YAML. Preview and apply it to change the broker policy."), this);
    notice->setWordWrap(true);
    layout->addWidget(notice);
    m_tabs = new QTabWidget(this);
    m_tabs->setObjectName(QStringLiteral("accessPolicyTabs"));
    layout->addWidget(m_tabs, 1);
    auto *rulePage = new QWidget(m_tabs);
    auto *ruleLayout = new QVBoxLayout(rulePage);
    m_tabs->addTab(rulePage, label("Access rules"));
    m_tree = new QTreeWidget(rulePage);
    dockpipe::ui::styleInventoryList(*m_tree, dockpipe::ui::InventoryListStyle::Embedded);
    m_tree->setObjectName(QStringLiteral("accessMatrixRules"));
    m_tree->setRootIsDecorated(false);
    m_tree->setHeaderLabels({label("From computer"), label("To computer"), label("Permissions")});
    ruleLayout->addWidget(m_tree, 1);
    QScroller::grabGesture(m_tree->viewport(), QScroller::TouchGesture);

    auto *actions = new QHBoxLayout;
    m_add = new QPushButton(label("Add rule…"), this);
    m_edit = new QPushButton(label("Edit rule…"), this);
    m_remove = new QPushButton(label("Remove rule"), this);
    m_add->setObjectName(QStringLiteral("accessMatrixAddRule"));
    m_edit->setObjectName(QStringLiteral("accessMatrixEditRule"));
    m_remove->setObjectName(QStringLiteral("accessMatrixRemoveRule"));
    actions->addWidget(m_add);
    actions->addWidget(m_edit);
    actions->addWidget(m_remove);
    actions->addStretch();
    ruleLayout->addLayout(actions);
    connect(m_add, &QPushButton::clicked, this, [this] { editRule(-1); });
    connect(m_edit, &QPushButton::clicked, this, [this] { editRule(m_tree->indexOfTopLevelItem(m_tree->currentItem())); });
    connect(m_remove, &QPushButton::clicked, this, [this] {
        const int row = m_tree->indexOfTopLevelItem(m_tree->currentItem());
        if (row < 0)
            return;
        m_rules.removeAt(row);
        refreshRules(qMin(row, int(m_rules.size()) - 1));
    });
    connect(m_tree, &QTreeWidget::itemDoubleClicked, this, [this](QTreeWidgetItem *item) {
        editRule(m_tree->indexOfTopLevelItem(item));
    });
    connect(m_tree, &QTreeWidget::currentItemChanged, this, [this](QTreeWidgetItem *item) {
        m_edit->setEnabled(item != nullptr);
        m_remove->setEnabled(item != nullptr);
    });
    m_tabs->addTab(buildGroupPage(false), label("Access groups"));
    m_tabs->addTab(buildGroupPage(true), label("Group links"));
    refreshGroups();
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Save | QDialogButtonBox::Cancel, this);
    buttons->setObjectName(QStringLiteral("accessMatrixButtons"));
    m_save = buttons->button(QDialogButtonBox::Save);
    m_save->setDefault(true);
    m_saveAs = buttons->addButton(label("Save As…"), QDialogButtonBox::ActionRole);
    m_saveAs->setObjectName(QStringLiteral("accessMatrixSaveAs"));
    m_saveAs->setAutoDefault(false);
    m_cancel = buttons->button(QDialogButtonBox::Cancel);
    m_error = new QLabel(this);
    m_error->setWordWrap(true);
    m_error->setTextFormat(Qt::PlainText);
    m_error->hide();
    layout->addWidget(m_error);
    connect(buttons, &QDialogButtonBox::accepted, this, [this] { emit saveRequested(false); });
    connect(m_saveAs, &QPushButton::clicked, this, [this] { emit saveRequested(true); });
    connect(buttons, &QDialogButtonBox::rejected, this, &QDialog::reject);
    setContent(body, buttons, 780);
    refreshRules(m_rules.isEmpty() ? -1 : 0);
    setCompactLayout([this, actions, buttons](bool compact) {
        actions->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
        for (auto *action : {m_add, m_edit, m_remove})
            action->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        m_tree->setUniformRowHeights(compact);
        m_tree->setStyleSheet(compact
            ? QStringLiteral("QTreeWidget::item { min-height: %1px; }").arg(dockpipe::ui::touchTarget)
            : QString());
        for (const int column : {0, 1, 2}) {
            const auto mode = compact ? QHeaderView::Stretch
                : (column == 2 ? QHeaderView::Interactive : QHeaderView::ResizeToContents);
            m_tree->header()->setSectionResizeMode(column, mode);
        }
        EnvironmentDialog::arrangeButtons(buttons, compact);
    });
}

void AccessMatrixDialog::setSaving(bool saving, const QString &error)
{
    m_saving = saving;
    const bool selected = m_tree->currentItem() != nullptr;
    m_tabs->setEnabled(!saving);
    m_add->setEnabled(!saving && m_rules.size() < maxRules);
    m_edit->setEnabled(!saving && selected);
    m_remove->setEnabled(!saving && selected);
    m_save->setEnabled(!saving);
    m_saveAs->setEnabled(!saving);
    m_cancel->setEnabled(!saving);
    m_error->setText(error);
    m_error->setVisible(!error.isEmpty());
}

void AccessMatrixDialog::reject()
{
    if (!m_saving)
        ContentDialog::reject();
}

void AccessMatrixDialog::refreshRules(int selectedRow)
{
    m_tree->clear();
    for (const auto &value : m_rules) {
        const auto rule = value.toObject();
        const auto source = rule.value("source").toObject().value("node").toString();
        const auto destination = rule.value("destination").toObject().value("node").toString();
        QStringList permissions;
        for (const auto &value : rule.value("grants").toArray()) {
            const auto key = value.toObject().value("feature").toString();
            const auto *feature = std::find_if(std::begin(features), std::end(features), [&key](const Feature &feature) {
                return key == QString::fromLatin1(feature.key);
            });
            permissions.append(feature == std::end(features) ? key : label(feature->caption));
        }
        const auto grants = permissions.join(QStringLiteral(", "));
        auto *item = new QTreeWidgetItem(m_tree, {source, destination, grants});
        item->setToolTip(0, rule.value("client_key").toString());
        item->setToolTip(2, grants);
    }
    m_tree->setCurrentItem(m_tree->topLevelItem(selectedRow));
    m_add->setEnabled(m_rules.size() < maxRules);
    m_edit->setEnabled(selectedRow >= 0);
    m_remove->setEnabled(selectedRow >= 0);
}

void AccessMatrixDialog::editRule(int row)
{
    auto *dialog = new AccessRuleDialog(row < 0 ? QJsonObject{} : m_rules.at(row).toObject(), m_machines, m_rules, this);
    connect(dialog, &QDialog::finished, this, [this, dialog, row](int result) {
        if (result != QDialog::Accepted)
            return;

        const int selectedRow = row < 0 ? int(m_rules.size()) : row;
        if (row < 0)
            m_rules.append(dialog->rule());
        else
            m_rules.replace(row, dialog->rule());
        refreshRules(selectedRow);
    });
    dialog->openFor(focusWidget());
}

QJsonObject AccessMatrixDialog::draft() const
{
    return {{"rules", m_rules}, {"access_groups", m_groups}, {"access_group_links", m_links}};
}

QWidget *AccessMatrixDialog::buildGroupPage(bool links)
{
    auto *page = new QWidget(m_tabs);
    auto *layout = new QVBoxLayout(page);
    auto *hint = new QLabel(links
        ? label("A link lets existing access rules cross between groups in one direction.")
        : label("Computers in different groups cannot discover or access each other without a group link."), page);
    hint->setWordWrap(true);
    layout->addWidget(hint);
    auto *tree = new QTreeWidget(page);
    dockpipe::ui::styleInventoryList(*tree, dockpipe::ui::InventoryListStyle::Embedded);
    tree->setObjectName(links ? QStringLiteral("accessGroupLinks") : QStringLiteral("accessGroups"));
    tree->setRootIsDecorated(false);
    tree->setHeaderLabels(links ? QStringList{label("From group"), label("To group")}
                                : QStringList{label("Group"), label("Computers")});
    layout->addWidget(tree, 1);
    QScroller::grabGesture(tree->viewport(), QScroller::TouchGesture);
    auto *actions = new QHBoxLayout;
    auto *add = new QPushButton(links ? label("Add link…") : label("Add group…"), page);
    add->setObjectName(links ? QStringLiteral("accessGroupAddLink") : QStringLiteral("accessGroupAdd"));
    auto *edit = new QPushButton(label("Edit…"), page);
    auto *remove = new QPushButton(label("Remove"), page);
    for (auto *button : {add, edit, remove}) {
        button->setMinimumHeight(dockpipe::ui::touchTarget);
        actions->addWidget(button);
    }
    layout->addLayout(actions);
    if (links) {
        m_linkTree = tree;
        m_addLink = add;
    } else {
        m_groupTree = tree;
        m_addGroup = add;
    }
    const auto open = [this, links](int row) { links ? editLink(row) : editGroup(row); };
    connect(add, &QPushButton::clicked, this, [open] { open(-1); });
    connect(edit, &QPushButton::clicked, this, [tree, open] { open(tree->indexOfTopLevelItem(tree->currentItem())); });
    connect(tree, &QTreeWidget::itemDoubleClicked, this, [tree, open](QTreeWidgetItem *item) {
        open(tree->indexOfTopLevelItem(item));
    });
    connect(tree, &QTreeWidget::currentItemChanged, this, [edit, remove](QTreeWidgetItem *item) {
        edit->setEnabled(item != nullptr);
        remove->setEnabled(item != nullptr);
    });
    edit->setEnabled(false);
    remove->setEnabled(false);
    connect(remove, &QPushButton::clicked, this, [this, tree, links] {
        const int row = tree->indexOfTopLevelItem(tree->currentItem());
        if (row < 0)
            return;
        if (links) {
            m_links.removeAt(row);
        } else {
            const QString name = m_groups.at(row).toObject().value("name").toString();
            if (QMessageBox::question(this, label("Remove access group?"),
                    label("Its computers will become ungrouped and its links will be removed from the draft."),
                    QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
                return;
            m_groups.removeAt(row);
            for (int index = int(m_links.size()) - 1; index >= 0; --index) {
                const auto link = m_links.at(index).toObject();
                if (link.value("from") == name || link.value("to") == name)
                    m_links.removeAt(index);
            }
        }
        refreshGroups();
    });
    return page;
}

void AccessMatrixDialog::refreshGroups()
{
    m_groupTree->clear();
    for (const auto &entry : m_groups) {
        const auto group = entry.toObject();
        QStringList members;
        for (const auto &member : group.value("members").toArray())
            members.append(member.toObject().value("node").toString());
        auto *item = new QTreeWidgetItem(m_groupTree, {group.value("name").toString(), members.join(", ")});
        item->setToolTip(1, members.join(QLatin1Char('\n')));
    }
    m_linkTree->clear();
    for (const auto &entry : m_links) {
        const auto link = entry.toObject();
        new QTreeWidgetItem(m_linkTree, {link.value("from").toString(), link.value("to").toString()});
    }
    m_addGroup->setEnabled(!m_machines.isEmpty() && m_groups.size() < 64);
    m_addLink->setEnabled(!m_groups.isEmpty() && m_links.size() < 128);
}

void AccessMatrixDialog::editGroup(int row)
{
    const auto existing = row < 0 ? QJsonObject{} : m_groups.at(row).toObject();
    const auto previousName = existing.value("name").toString();
    const auto previousMembers = existing.value("members").toArray();
    auto *dialog = new dockpipe::ui::ContentDialog(this,
        row < 0 ? label("Add access group") : label("Edit access group"));
    dialog->setObjectName(QStringLiteral("accessGroupDialog"));
    auto *body = new QWidget;
    auto *layout = new QVBoxLayout(body);
    layout->setContentsMargins(0, 0, 0, 0);
    auto *form = new QFormLayout;
    auto *name = new QLineEdit(previousName, body);
    name->setObjectName(QStringLiteral("accessGroupName"));
    name->setMaxLength(64);
    form->addRow(label("Group name"), name);
    layout->addLayout(form);

    auto *members = new QTreeWidget(body);
    dockpipe::ui::styleInventoryList(*members, dockpipe::ui::InventoryListStyle::Embedded);
    members->setObjectName(QStringLiteral("accessGroupMembers"));
    members->setRootIsDecorated(false);
    members->setHeaderLabels({label("Paired computers")});
    layout->addWidget(members, 1);
    QScroller::grabGesture(members->viewport(), QScroller::TouchGesture);
    QSet<QString> unavailable;
    for (const auto &entry : m_groups) {
        const auto group = entry.toObject();
        if (group.value("name") == previousName)
            continue;
        for (const auto &member : group.value("members").toArray())
            unavailable.insert(member.toObject().value("node").toString());
    }
    QJsonArray candidates = previousMembers;
    for (const auto &entry : m_machines) {
        const auto machine = entry.toObject();
        const QJsonObject identity{{"node", machine.value("node")}, {"fingerprint", machine.value("fingerprint")}};
        if (!identity.value("node").toString().isEmpty() && !identity.value("fingerprint").toString().isEmpty()
            && !candidates.contains(identity) && !unavailable.contains(identity.value("node").toString()))
            candidates.append(identity);
    }
    for (const auto &entry : candidates) {
        const auto identity = entry.toObject();
        auto *item = new QTreeWidgetItem(members, {identity.value("node").toString()});
        item->setData(0, Qt::UserRole, identity);
        item->setToolTip(0, identity.value("fingerprint").toString());
        item->setCheckState(0, previousMembers.contains(identity) ? Qt::Checked : Qt::Unchecked);
    }

    connect(members, &QTreeWidget::itemChanged, dialog, [members](QTreeWidgetItem *checked, int column) {
        if (column != 0 || checked->checkState(0) != Qt::Checked)
            return;

        const QSignalBlocker blocker(members);
        for (int row = 0; row < members->topLevelItemCount(); ++row) {
            auto *other = members->topLevelItem(row);
            if (other != checked && other->text(0) == checked->text(0))
                other->setCheckState(0, Qt::Unchecked);
        }
    });

    auto *error = new QLabel(body);
    error->setWordWrap(true);
    layout->addWidget(error);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel);
    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    connect(buttons, &QDialogButtonBox::accepted, dialog, [this, dialog, row, previousName, name, members, error] {
        static const QRegularExpression groupName(QStringLiteral("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$"));
        const auto value = name->text().trimmed();
        const bool duplicate = std::any_of(m_groups.begin(), m_groups.end(), [&](const QJsonValue &entry) {
            return value != previousName && entry.toObject().value("name") == value;
        });
        if (!groupName.match(value).hasMatch() || value == "ungrouped" || duplicate) {
            error->setText(label("Choose a unique group name using letters, numbers, hyphens, or underscores."));
            return;
        }
        QJsonArray selected;
        for (int index = 0; index < members->topLevelItemCount(); ++index) {
            const auto *item = members->topLevelItem(index);
            if (item->checkState(0) == Qt::Checked)
                selected.append(item->data(0, Qt::UserRole).toJsonObject());
        }
        if (selected.isEmpty()) {
            error->setText(label("Choose at least one paired computer."));
            return;
        }

        const QJsonObject group{{"name", value}, {"members", selected}};
        if (row < 0) {
            m_groups.append(group);
        } else {
            m_groups.replace(row, group);
            for (int index = 0; index < m_links.size(); ++index) {
                auto link = m_links.at(index).toObject();
                for (const auto *key : {"from", "to"}) {
                    if (link.value(key) == previousName)
                        link.insert(key, value);
                }
                m_links.replace(index, link);
            }
        }
        refreshGroups();
        dialog->accept();
    });
    dialog->setContent(body, buttons, 480);
    dialog->setCompactLayout([form, name, buttons](bool compact) {
        form->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);
        name->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        EnvironmentDialog::arrangeButtons(buttons, compact);
    });
    dialog->openFor(focusWidget(), name);
}

void AccessMatrixDialog::editLink(int row)
{
    const auto existing = row < 0 ? QJsonObject{} : m_links.at(row).toObject();
    auto *dialog = new dockpipe::ui::ContentDialog(this,
        row < 0 ? label("Add group link") : label("Edit group link"));
    dialog->setObjectName(QStringLiteral("accessGroupLinkDialog"));
    auto *body = new QWidget;
    auto *form = new QFormLayout(body);
    form->setContentsMargins(0, 0, 0, 0);
    auto *from = new QComboBox(body);
    auto *to = new QComboBox(body);
    from->setObjectName(QStringLiteral("accessGroupLinkFrom"));
    to->setObjectName(QStringLiteral("accessGroupLinkTo"));
    for (auto *choice : {from, to}) {
        choice->addItem(label("Ungrouped computers"), QStringLiteral("ungrouped"));
        for (const auto &entry : m_groups) {
            const auto name = entry.toObject().value("name").toString();
            choice->addItem(name, name);
        }
    }
    from->setCurrentIndex(row < 0 ? 0 : from->findData(existing.value("from").toString()));
    to->setCurrentIndex(row < 0 ? 1 : to->findData(existing.value("to").toString()));
    form->addRow(label("From group"), from);
    form->addRow(label("To group"), to);
    auto *error = new QLabel(body);
    error->setWordWrap(true);
    form->addRow(error);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel);
    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    connect(buttons, &QDialogButtonBox::accepted, dialog, [this, dialog, row, existing, from, to, error] {
        const QJsonObject link{{"from", from->currentData().toString()}, {"to", to->currentData().toString()}};
        if (from->currentIndex() < 0 || to->currentIndex() < 0 || from->currentData() == to->currentData()
            || (link != existing && m_links.contains(link))) {
            error->setText(label("Choose two different groups with no existing link in this direction."));
            return;
        }
        if (row < 0)
            m_links.append(link);
        else
            m_links.replace(row, link);
        refreshGroups();
        dialog->accept();
    });
    dialog->setContent(body, buttons, 440);
    dialog->setCompactLayout([form, from, to, buttons](bool compact) {
        form->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);
        for (auto *choice : {from, to})
            choice->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        EnvironmentDialog::arrangeButtons(buttons, compact);
    });
    dialog->openFor(focusWidget(), from);
}
