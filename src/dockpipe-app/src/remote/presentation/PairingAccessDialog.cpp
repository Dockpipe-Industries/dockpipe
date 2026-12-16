#include "PairingAccessDialog.h"
#include "AccessScopePicker.h"
#include "MachineSelectionComboBox.h"

#include <QCheckBox>
#include <QDialogButtonBox>
#include <QJsonObject>
#include <QLabel>
#include <QListWidget>
#include <QPushButton>
#include <QScrollArea>
#include <QStackedWidget>

namespace {

QLabel *textLabel(const QString &text, const char *style = "appSubtitle")
{
    auto *label = new QLabel(text);
    label->setTextFormat(Qt::PlainText);
    label->setWordWrap(true);
    label->setObjectName(QString::fromUtf8(style));
    label->setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Maximum);
    return label;
}

QList<int> choosePermissionDestinations(QWidget *parent, const QStringList &names, int sourceIndex)
{
    dockpipe::ui::ResponsiveDialog dialog(parent);
    dialog.setObjectName("pairingBulkMachinesDialog");
    dialog.setWindowTitle(QObject::tr("Apply permissions to machines"));
    auto *layout = new QVBoxLayout(&dialog);
    layout->addWidget(textLabel(QObject::tr("Copy selected permissions from %1. Other permissions on the selected machines stay as they are.")
                                    .arg(names.at(sourceIndex)), "hintText"));
    layout->addWidget(textLabel(QObject::tr("Choose specific folders, containers, and workflows on each machine."), "hintText"));

    auto *selectAll = new QPushButton(QObject::tr("Select all"));
    layout->addWidget(selectAll, 0, Qt::AlignLeft);
    auto *scroll = new QScrollArea;
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setObjectName("pairingPermissionScroll");
    scroll->viewport()->setObjectName("pairingPermissionViewport");
    auto *page = new QWidget;
    page->setObjectName("pairingPermissionPage");
    auto *list = new QVBoxLayout(page);
    scroll->setWidget(page);
    layout->addWidget(scroll, 1);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    auto *apply = buttons->addButton(QObject::tr("Apply permissions"), QDialogButtonBox::AcceptRole);
    apply->setEnabled(false);
    QObject::connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
    QObject::connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    layout->addWidget(buttons);

    QList<QPair<int, QCheckBox *>> targets;
    const auto updateApply = [&] {
        apply->setEnabled(std::any_of(targets.cbegin(), targets.cend(), [](const auto &target) {
            return target.second->isChecked();
        }));
    };
    for (int index = 0; index < names.size(); ++index) {
        if (index == sourceIndex)
            continue;

        auto machineName = names.at(index);
        machineName.replace('&', "&&");
        auto *check = new QCheckBox(machineName);
        check->setMinimumHeight(30);
        targets.append({index, check});
        list->addWidget(check);
        QObject::connect(check, &QCheckBox::toggled, &dialog, updateApply);
    }
    list->addStretch();
    QObject::connect(selectAll, &QPushButton::clicked, &dialog, [&] {
        for (const auto &target : std::as_const(targets))
            target.second->setChecked(true);
    });

    QList<int> selected;
    dialog.setResponsiveLayout(QSize(420, 390), [](bool) {});
    if (dialog.exec() == QDialog::Accepted) {
        for (const auto &target : std::as_const(targets)) {
            if (target.second->isChecked())
                selected.append(target.first);
        }
    }

    return selected;
}

} // namespace

PairingAccessDialog::PairingAccessDialog(QWidget *parent, const QString &name, const QString &code,
                                         const QList<Destination> &targets, bool offerLocalSetup)
    : ResponsiveDialog(parent)
{
    struct Feature {
        const char *id;
        const char *label;
        const char *scope;
        const char *section = nullptr;
    };
    const Feature features[] = {
        {"monitoring.system", QT_TR_NOOP("System monitoring"), nullptr, QT_TR_NOOP("Monitoring")},
        {"monitoring.containers", QT_TR_NOOP("Container monitoring"), nullptr},
        {"desktop.view", QT_TR_NOOP("View desktop"), nullptr, QT_TR_NOOP("Remote desktop")},
        {"desktop.control", QT_TR_NOOP("Control desktop"), nullptr},
        {"desktop.administrator-input", QT_TR_NOOP("Windows administrator input"), nullptr},
        {"files.read", QT_TR_NOOP("Read files"), "roots", QT_TR_NOOP("Files")},
        {"files.write", QT_TR_NOOP("Edit files"), "roots"},
        {"git.read", QT_TR_NOOP("Read Git"), "roots", QT_TR_NOOP("Git")},
        {"git.write", QT_TR_NOOP("Change Git"), "roots"},
        {"git.publish", QT_TR_NOOP("Publish Git changes"), "roots"},
        {"terminal.host", QT_TR_NOOP("Full terminal access"), "roots", QT_TR_NOOP("Terminal")},
        {"terminal.restricted", QT_TR_NOOP("Restricted terminal"), "roots"},
        {"terminal.container", QT_TR_NOOP("Container shell"), "containers"},
        {"containers.read", QT_TR_NOOP("Read containers"), "containers", QT_TR_NOOP("Containers")},
        {"containers.control", QT_TR_NOOP("Manage containers"), "containers"},
        {"browser.connect", QT_TR_NOOP("Browser"), "addresses", QT_TR_NOOP("Browser and workflows")},
        {"workflows.run", QT_TR_NOOP("Run workflows"), "profiles"},
    };
    setObjectName("pairingAccessDialog");
    // Let a resize cross the breakpoint even when the wide toolbar is visible.
    setMinimumWidth(380);
    setWindowTitle(tr("Review access for %1").arg(name));
    auto *layout = new QVBoxLayout(this);
    auto *verification = textLabel(tr("Match this code on %1    %2").arg(name, code), "sectionTitle");
    verification->setTextInteractionFlags(Qt::TextSelectableByMouse);
    layout->addWidget(verification);

    m_editor = new QWidget;
    auto *body = new QHBoxLayout(m_editor);
    body->setContentsMargins(0, 0, 0, 0);
    layout->addWidget(m_editor, 1);
    m_list = new QListWidget;
    m_list->setObjectName("pairingMachineList");
    m_list->setAccessibleName(tr("Machines"));
    m_list->setMinimumWidth(180);
    m_list->setMaximumWidth(300);
    m_list->setWordWrap(true);
    dockpipe::ui::styleInventoryList(*m_list, dockpipe::ui::InventoryListStyle::Embedded);
    body->addWidget(m_list, 1);

    auto *details = new QVBoxLayout;
    body->addLayout(details, 3);
    m_machines = new dockpipe::ui::MachineSelectionComboBox(tr("Machine"));
    m_machines->setObjectName("pairingAccessMachine");
    m_machines->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
    details->addWidget(m_machines);


    m_catalog = new AccessChoiceCatalog(this);
    m_actions = new QBoxLayout(QBoxLayout::LeftToRight);
    auto *preset = new QComboBox;
    preset->setAccessibleName(tr("Permission preset for current machine"));
    preset->setObjectName("pairingPreset");
    preset->addItems({tr("Apply preset…"), tr("Read-only"), tr("Full access"), tr("Clear selection")});
    m_actions->addWidget(preset, 1);
    m_copy = new QPushButton(tr("Apply to machines…"));
    m_copy->setObjectName("applyPairingPermissionsToMachines");
    m_copy->setVisible(targets.size() > 1);
    m_actions->addWidget(m_copy);
    auto *reload = new QPushButton(tr("Refresh choices"));
    m_actions->addWidget(reload);
    connect(reload, &QPushButton::clicked, m_catalog, &AccessChoiceCatalog::reload);
    details->addLayout(m_actions);
    details->addWidget(textLabel(tr("Presets replace this machine’s selection. All includes future resources the worker makes available."), "hintText"));

    m_pages = new QStackedWidget;
    m_pages->setObjectName("pairingAccessFeatures");
    details->addWidget(m_pages, 1);
    for (const auto &target : targets) {
        auto *scroll = new QScrollArea;
        scroll->setObjectName("pairingPermissionScroll");
        scroll->viewport()->setObjectName("pairingPermissionViewport");
        scroll->setWidgetResizable(true);
        scroll->setFrameShape(QFrame::NoFrame);
        auto *page = new QWidget;
        page->setObjectName("pairingPermissionPage");
        auto *permissions = new QVBoxLayout(page);
        permissions->setContentsMargins(14, 10, 14, 10);
        permissions->setSpacing(6);
        scroll->setWidget(page);
        m_pages->addWidget(scroll);
        m_machines->addItem(target.name);
        m_list->addItem(target.name);

        Machine machine{target, scroll, {}};
        for (const auto &feature : features) {
            if (feature.section) {
                permissions->addSpacing(6);
                permissions->addWidget(textLabel(tr(feature.section), "sectionTitle"));
            }

            auto *row = new QBoxLayout(QBoxLayout::LeftToRight);
            auto *check = new QCheckBox(tr(feature.label));
            const auto id = QString::fromLatin1(feature.id);
            check->setObjectName("permission-" + id);
            check->setMinimumHeight(30);
            row->addWidget(check, 2);
            permissions->addLayout(row);
            AccessScopePicker *scope = nullptr;
            if (feature.scope) {
                scope = new AccessScopePicker(id, QString::fromLatin1(feature.scope), {}, m_catalog, [target] {
                    return qMakePair(target.name, target.fingerprint);
                });
                scope->setAccessibleName(tr("%1 access on %2").arg(check->text(), target.name));
                row->addWidget(scope, 3);
                scope->hide();
                connect(check, &QCheckBox::toggled, scope, &QWidget::setVisible);
                scope->setSelectionChanged([this] { updateSelection(); });
            }

            if (id == "terminal.host") {
                auto *notice = textLabel(tr("The shell runs with the worker account’s permissions. Starting folders do not restrict it."), "hintText");
                notice->hide();
                permissions->addWidget(notice);
                connect(check, &QCheckBox::toggled, notice, &QWidget::setVisible);
            }

            auto *issue = textLabel({}, "hintText");
            issue->hide();
            permissions->addWidget(issue);
            machine.permissions.append({id, check, scope, row, issue});
            connect(check, &QCheckBox::toggled, this, [this] { updateSelection(); });
        }
        permissions->addStretch();
        m_destinations.append(machine);
    }

    if (offerLocalSetup)
        layout->addWidget(textLabel(tr("Missing this computer? Open Network settings → Enable this computer as a worker, then reopen this review."), "hintText"));

    m_selection = textLabel({}, "hintText");
    layout->addWidget(m_selection);
    m_error = textLabel({}, "hintText");
    m_error->hide();
    layout->addWidget(m_error);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    m_nextIssue = buttons->addButton(tr("Fix next"), QDialogButtonBox::ActionRole);
    m_approve = buttons->addButton(tr("Approve with security key"), QDialogButtonBox::AcceptRole);
    m_approve->setObjectName("approvePairingAccess");
    layout->addWidget(buttons);

    connect(buttons, &QDialogButtonBox::rejected, this, &PairingAccessDialog::reject);
    connect(m_machines, &QComboBox::currentIndexChanged, m_pages, &QStackedWidget::setCurrentIndex);
    connect(m_machines, &QComboBox::currentIndexChanged, m_list, qOverload<int>(&QListWidget::setCurrentRow));
    connect(m_list, &QListWidget::currentRowChanged, m_machines, &QComboBox::setCurrentIndex);
    connect(m_machines, &QComboBox::currentIndexChanged, this, [this] { updateSelection(); });
    connect(m_copy, &QPushButton::clicked, this, &PairingAccessDialog::copyPermissions);
    connect(preset, &QComboBox::activated, this, [this, preset](int choice) {
        preset->setCurrentIndex(Custom);
        if (choice != Custom)
            applyPreset(static_cast<Preset>(choice));
    });
    connect(m_nextIssue, &QPushButton::clicked, this, [this] {
        for (int index = 0; index < m_destinations.size(); ++index) {
            const auto &machine = m_destinations.at(index);
            for (const auto &permission : machine.permissions) {
                if (permission.issue->isHidden())
                    continue;

                m_machines->setCurrentIndex(index);
                permission.check->setFocus();
                machine.scroll->ensureWidgetVisible(permission.issue);
                return;
            }
        }
    });
    connect(m_approve, &QPushButton::clicked, this, [this] {
        if (!submit || m_submitting || m_grants.isEmpty())
            return;

        m_submitting = true;
        m_editor->setEnabled(false);
        m_approve->setEnabled(false);
        m_error->setText(tr("Waiting for security key approval…"));
        m_error->show();
        submit(m_grants);
    });
    m_catalog->onLoaded = [this] { updateSelection(); };
    m_list->setCurrentRow(0);
    updateSelection();
    setResponsiveLayout(QSize(1180, 820), [](bool) {});
    updateLayout(width());
}

void PairingAccessDialog::resizeEvent(QResizeEvent *event)
{
    ResponsiveDialog::resizeEvent(event);
    updateLayout(event->size().width());
}

void PairingAccessDialog::updateLayout(int width)
{
    const bool wide = width >= dockpipe::ui::expandedWidth;
    m_list->setVisible(wide);
    m_machines->setVisible(!wide);
    m_actions->setDirection(width < dockpipe::ui::compactWidth ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    for (const auto &machine : std::as_const(m_destinations)) {
        for (const auto &permission : machine.permissions)
            permission.row->setDirection(wide ? QBoxLayout::LeftToRight : QBoxLayout::TopToBottom);
    }
}

void PairingAccessDialog::applyPreset(Preset choice)
{
    const int index = m_machines->currentIndex();
    if (index < 0)
        return;

    m_batch = true;
    for (const auto &permission : m_destinations.at(index).permissions) {
        const auto &id = permission.id;
        const bool readOnly = id.startsWith("monitoring.") || id.endsWith(".read") || id == "desktop.view";
        const bool enabled = choice == Full || (choice == ReadOnly && readOnly);
        permission.check->setChecked(enabled);
        if (enabled && permission.scope)
            permission.scope->selectAllResources();
    }
    m_batch = false;
    updateSelection();
}

void PairingAccessDialog::copyPermissions()
{
    const int sourceIndex = m_machines->currentIndex();
    QStringList names;
    for (const auto &machine : std::as_const(m_destinations))
        names.append(machine.target.name);

    if (sourceIndex < 0)
        return;

    const auto targets = choosePermissionDestinations(this, names, sourceIndex);
    const auto &source = m_destinations.at(sourceIndex);
    m_batch = true;
    for (const int targetIndex : targets) {
        const auto &target = m_destinations.at(targetIndex);
        for (int index = 0; index < source.permissions.size(); ++index) {
            const auto &permission = source.permissions.at(index);
            if (!permission.check->isChecked())
                continue;

            const auto &copy = target.permissions.at(index);
            if (copy.scope)
                copy.scope->copyForDestination(*permission.scope);
            copy.check->setChecked(true);
        }
    }
    m_batch = false;
    updateSelection();
}

void PairingAccessDialog::updateSelection()
{
    if (m_batch || m_submitting)
        return;

    int total = 0;
    int issues = 0;
    QJsonArray candidate;
    for (int index = 0; index < m_destinations.size(); ++index) {
        const auto &machine = m_destinations.at(index);
        QSet<QString> selected;
        for (const auto &permission : machine.permissions) {
            if (permission.check->isChecked())
                selected.insert(permission.id);
        }

        int missing = 0;
        QJsonArray permissions;
        for (const auto &permission : machine.permissions) {
            if (!permission.check->isChecked()) {
                permission.issue->hide();
                continue;
            }

            QJsonObject grant{{"feature", permission.id}};
            QString issue;
            if (permission.scope && !permission.scope->write(grant)) {
                if (permission.scope->exceedsLimit())
                    issue = tr("Select at most 32 resources for this permission.");
                else if (permission.id == "terminal.host" && m_catalog->loading())
                    issue = tr("Loading starting folders…");
                else if (permission.id == "terminal.host" && !permission.scope->hasPublishedChoices())
                    issue = tr("No starting folders available. Bring this worker online, enable Terminal and refresh choices, or clear Full terminal access.");
                else if (permission.id == "terminal.host")
                    issue = tr("Choose at least one starting folder.");
                else
                    issue = tr("Choose resources for %1, select All, or clear this permission.").arg(permission.check->text());
            }
            if (permission.id == "desktop.administrator-input"
                && (!selected.contains("desktop.view") || !selected.contains("desktop.control")))
                issue = tr("Windows administrator input requires View desktop and Control desktop.");

            permission.issue->setText(issue);
            permission.issue->setVisible(!issue.isEmpty());
            if (!issue.isEmpty())
                ++missing;
            permissions.append(grant);
        }

        const int count = permissions.size();
        total += count;
        issues += missing;
        QString title = machine.target.name;
        if (machine.target.local)
            title = tr("%1 · This computer").arg(title);
        if (count > 0)
            title += tr(" (%1)").arg(count);
        if (missing > 0)
            title += tr(" · %1 to fix").arg(missing);
        m_machines->setItemText(index, title);
        m_list->item(index)->setText(title);
        if (index == m_machines->currentIndex())
            m_copy->setEnabled(count > 0);

        if (!permissions.isEmpty()) {
            const QJsonObject target{{"node", machine.target.name}, {"fingerprint", machine.target.fingerprint}};
            candidate.append(QJsonObject{{"destination", target}, {"grants", permissions}});
        }
    }

    QString summary = tr("Permissions selected: %1 · Machines: %2").arg(total).arg(candidate.size());
    if (issues)
        summary += tr(" · %1 to fix").arg(issues);
    if (candidate.size() > 64)
        summary += tr(" · Select at most 64 machines.");
    m_selection->setText(summary);
    m_nextIssue->setVisible(issues > 0);
    m_approve->setVisible(issues == 0);
    m_grants = {};
    if (issues == 0 && candidate.size() <= 64)
        m_grants = candidate;
    m_approve->setEnabled(!m_grants.isEmpty());
}

void PairingAccessDialog::submissionFinished(bool success, const QString &error)
{
    m_submitting = false;
    if (success) {
        accept();
        return;
    }

    m_editor->setEnabled(true);
    updateSelection();
    m_error->setText(error);
    m_error->show();
}

void PairingAccessDialog::reject()
{
    if (m_submitting) {
        if (cancelSubmission)
            cancelSubmission();
        return;
    }

    ResponsiveDialog::reject();
}
