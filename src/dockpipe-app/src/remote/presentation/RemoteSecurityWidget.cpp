#include "RemoteSecurityWidget.h"
#include <QCoreApplication>

#include "DockpipeChoices.h"
#include "RemoteSignInDialogs.h"
#include "ResponsiveWidth.h"

#include <QApplication>
#include <QCheckBox>
#include <QClipboard>
#include <QDateTime>
#include <QFormLayout>
#include <QGroupBox>
#include <QHBoxLayout>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLocale>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QResizeEvent>
#include <QScrollArea>
#include <QSignalBlocker>
#include <QSettings>
#include <QSpinBox>
#include <QStyle>
#include <QStyleOptionButton>
#include <QTextLayout>
#include <QVBoxLayout>

#include <utility>

namespace {

QLabel *securityLabel(const QString &text, const QString &name)
{
    auto *label = new QLabel(text);
    label->setObjectName(name);
    label->setWordWrap(true);
    label->setTextFormat(Qt::PlainText);
    return label;
}

void wrapSecurityCheckbox(QCheckBox *checkbox, int availableWidth)
{
    const QString text = checkbox->accessibleName();
    checkbox->ensurePolished();
    auto *group = checkbox->parentWidget();
    group->ensurePolished();
    const auto frameMargins = group->contentsMargins();
    const auto layoutMargins = group->layout()->contentsMargins();
    QStyleOptionButton option;
    option.initFrom(checkbox);
    option.text = text;
    option.state |= checkbox->isChecked() ? QStyle::State_On : QStyle::State_Off;
    const int chromeWidth = checkbox->style()->sizeFromContents(
        QStyle::CT_CheckBox, &option, QSize(0, checkbox->fontMetrics().height()), checkbox).width();
    const int textWidth = qMax(1, availableWidth - frameMargins.left() - frameMargins.right()
        - layoutMargins.left() - layoutMargins.right() - chromeWidth);

    QTextOption options;
    options.setWrapMode(QTextOption::WrapAtWordBoundaryOrAnywhere);
    QTextLayout layout(text, checkbox->font());
    layout.setTextOption(options);
    layout.beginLayout();
    QStringList lines;
    for (auto line = layout.createLine(); line.isValid(); line = layout.createLine()) {
        line.setLineWidth(textWidth);
        lines.append(text.mid(line.textStart(), line.textLength()).trimmed());
    }
    layout.endLayout();
    checkbox->setText(lines.join(QLatin1Char('\n')));
}

QString capabilityText(const QString &name, bool available, const QString &state = {})
{
    if (!available)
        return QCoreApplication::translate("RemoteSecurityWidget", "%1: unavailable on this host").arg(name);
    if (state.isEmpty())
        return QCoreApplication::translate("RemoteSecurityWidget", "%1: available").arg(name);
    return QCoreApplication::translate("RemoteSecurityWidget", "%1: %2").arg(name, state);
}

} // namespace

RemoteSecurityWidget::RemoteSecurityWidget(QWidget *parent)
    : QWidget(parent), m_command(this)
{
    setObjectName(QStringLiteral("remoteSecurityWidget"));

    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);
    auto *scroll = new QScrollArea;
    scroll->setObjectName(QStringLiteral("remoteSecurityScroll"));
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setWidgetResizable(true);
    scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    auto *content = new QWidget;
    m_contentLayout = new QVBoxLayout(content);
    scroll->setWidget(content);
    outer->addWidget(scroll);

    auto *layout = m_contentLayout;
    layout->setContentsMargins(16, 16, 16, 16);
    layout->setSpacing(12);

    auto *launcher = new QGroupBox(tr("Dockpipe lock"));
    auto *launcherLayout = new QVBoxLayout(launcher);
    m_lockLauncherWhenIdle = new QCheckBox(tr("Lock Dockpipe after 15 minutes of inactivity"));
    m_lockLauncherWhenIdle->setObjectName(QStringLiteral("lockLauncherWhenIdle"));
    const auto idleLockHelp = tr("Lock and unlock Dockpipe once to verify operating-system authentication for this session.");
    m_lockLauncherWhenIdle->setToolTip(idleLockHelp);
    m_lockLauncherWhenIdle->setAccessibleDescription(idleLockHelp);
    m_lockLauncherWhenIdle->setChecked(QSettings().value("security/lockLauncherWhenIdle", true).toBool());
    connect(m_lockLauncherWhenIdle, &QCheckBox::toggled, this, [](bool enabled) {
        QSettings().setValue("security/lockLauncherWhenIdle", enabled);
    });
    m_lockRemoteWithLauncher = new QCheckBox(tr("Also lock remote access for the CLI"));
    m_lockRemoteWithLauncher->setObjectName(QStringLiteral("lockRemoteWithLauncher"));
    m_lockRemoteWithLauncher->setChecked(QSettings().value("security/lockRemoteWithLauncher", false).toBool());
    connect(m_lockRemoteWithLauncher, &QCheckBox::toggled, this, [](bool enabled) {
        QSettings().setValue("security/lockRemoteWithLauncher", enabled);
    });
    launcherLayout->addWidget(m_lockLauncherWhenIdle);
    launcherLayout->addWidget(m_lockRemoteWithLauncher);
    layout->addWidget(launcher);

    layout->addWidget(securityLabel(tr("Remote access"), QStringLiteral("remoteSecurityTitle")));
    m_status = securityLabel(tr("Checking remote access security…"), QStringLiteral("remoteSecurityStatus"));
    m_status->setProperty("securityState", QStringLiteral("unknown"));
    layout->addWidget(m_status);

    m_capabilities = securityLabel(QString(), QStringLiteral("remoteSecurityCapabilities"));
    layout->addWidget(m_capabilities);
    m_detail = securityLabel(QString(), QStringLiteral("remoteSecurityDetail"));
    m_detail->hide();
    layout->addWidget(m_detail);

    m_actions = new QHBoxLayout;
#ifdef Q_OS_WIN
    m_unlock = new QPushButton(tr("Unlock with Windows Hello…"));
#else
    m_unlock = new QPushButton(tr("Unlock remote access…"));
#endif
    m_unlock->setObjectName(QStringLiteral("remoteSecurityUnlock"));
    m_lock = new QPushButton(tr("Lock now"));
    m_lock->setObjectName(QStringLiteral("remoteSecurityLock"));
    m_refresh = new QPushButton(tr("Refresh"));
    m_refresh->setObjectName(QStringLiteral("remoteSecurityRefresh"));
    m_setupScoped = new QPushButton(tr("Set up scoped access…"));
    m_setupScoped->setObjectName(QStringLiteral("remoteSecuritySetupScoped"));
    m_actions->addWidget(m_setupScoped);
    m_actions->addWidget(m_unlock);
    m_actions->addWidget(m_lock);
    m_actions->addStretch();
    m_actions->addWidget(m_refresh);
    layout->addLayout(m_actions);

    m_policy = new QGroupBox(tr("Automatic remote access lock"));
    m_policy->setObjectName(QStringLiteral("remoteSecurityPolicy"));
    auto *policyLayout = new QVBoxLayout(m_policy);
    m_policyForm = new QFormLayout;
    m_idleSeconds = new QSpinBox;
    m_idleSeconds->setObjectName(QStringLiteral("remoteSecurityIdleSeconds"));
    m_idleSeconds->setRange(60, 43200);
    m_idleSeconds->setSuffix(tr(" seconds"));
    m_idleLabel = new QLabel(tr("Lock after idle"));
    m_idleLabel->setObjectName(QStringLiteral("remoteSecurityIdleLabel"));
    m_idleLabel->setBuddy(m_idleSeconds);
    m_policyForm->addRow(m_idleLabel, m_idleSeconds);
    m_absoluteSeconds = new QSpinBox;
    m_absoluteSeconds->setObjectName(QStringLiteral("remoteSecurityAbsoluteSeconds"));
    m_absoluteSeconds->setRange(60, 43200);
    m_absoluteSeconds->setSuffix(tr(" seconds"));
    m_policyForm->addRow(tr("Require authentication after"), m_absoluteSeconds);
    policyLayout->addLayout(m_policyForm);

    m_lockOnScreenLock = new QCheckBox(tr("Lock when the screen locks"));
    m_lockOnScreenLock->setObjectName(QStringLiteral("remoteSecurityLockOnScreenLock"));
    m_lockOnSleep = new QCheckBox(tr("Lock when the computer sleeps"));
    m_lockOnSleep->setObjectName(QStringLiteral("remoteSecurityLockOnSleep"));
    policyLayout->addWidget(m_lockOnScreenLock);
    policyLayout->addWidget(m_lockOnSleep);

    for (auto *checkbox : {m_lockLauncherWhenIdle, m_lockRemoteWithLauncher, m_lockOnScreenLock, m_lockOnSleep})
        checkbox->setAccessibleName(checkbox->text());

    m_savePolicy = new QPushButton(tr("Save security policy"));
    m_savePolicy->setObjectName(QStringLiteral("remoteSecuritySavePolicy"));
    policyLayout->addWidget(m_savePolicy, 0, Qt::AlignLeft);
    layout->addWidget(m_policy);

    m_detailsToggle = new QPushButton(tr("Technical details"));
    m_detailsToggle->setObjectName(QStringLiteral("remoteSecurityDetailsToggle"));
    m_detailsToggle->setCheckable(true);
    m_detailsToggle->hide();
    layout->addWidget(m_detailsToggle, 0, Qt::AlignLeft);
    m_details = new QPlainTextEdit;
    m_details->setObjectName(QStringLiteral("remoteSecurityDiagnostics"));
    m_details->setReadOnly(true);
    m_details->setMaximumHeight(132);
    m_details->hide();
    layout->addWidget(m_details);
    connect(m_detailsToggle, &QPushButton::toggled, m_details, &QWidget::setVisible);
    layout->addStretch();

    connect(m_refresh, &QPushButton::clicked, this, [this]() {
        clearOperationError();
        refresh();
    });
    connect(m_unlock, &QPushButton::clicked, this, [this]() {
        clearOperationError();
        QStringList arguments{QStringLiteral("unlock")};
        if (m_scoped || !m_hasStatus)
            arguments << QStringLiteral("--interaction") << QStringLiteral("gui");
        run(arguments, 150000, true, [this](bool succeeded, const QByteArray &output) {
            if (!succeeded) {
                m_operationError = tr("Remote access could not be unlocked. Check the details before trying again.");
                m_operationDiagnostics = QString::fromUtf8(
                    (output.isEmpty() ? m_commandDiagnostics : output).left(64 * 1024)).trimmed();
            }
            refresh();
        });
    });
    connect(m_lock, &QPushButton::clicked, this, [this]() {
        clearOperationError();
        run({QStringLiteral("lock")}, 30000, true, [this](bool succeeded, const QByteArray &output) {
            if (!succeeded) {
                m_operationError = tr("Remote access could not be locked. Check the details before trying again.");
                m_operationDiagnostics = QString::fromUtf8(
                    (output.isEmpty() ? m_commandDiagnostics : output).left(64 * 1024)).trimmed();
            }
            refresh();
        });
    });
    connect(m_setupScoped, &QPushButton::clicked, this, [this]() {
        clearOperationError();
        run({QStringLiteral("client-init")}, 30000, false, [this](bool succeeded, const QByteArray &output) {
            const auto registration = QJsonDocument::fromJson(output);
            if (!succeeded || !registration.isObject()) {
                m_operationError = tr("Could not prepare scoped access.");
                m_operationDiagnostics = QString::fromUtf8(m_commandDiagnostics).trimmed();
            } else {
                QMessageBox dialog(QMessageBox::Information, tr("Scoped access registration"),
                    tr("Give these registration details to the broker owner. Sign in after they approve your access policy."),
                    QMessageBox::Ok, this);
                const auto details = QString::fromUtf8(registration.toJson());
                dialog.setDetailedText(details);
                auto *copy = dialog.addButton(tr("Copy registration"), QMessageBox::ActionRole);
                dialog.exec();
                if (dialog.clickedButton() == copy)
                    QApplication::clipboard()->setText(details);
            }
            refresh();
        });
    });
    connect(m_savePolicy, &QPushButton::clicked, this, &RemoteSecurityWidget::savePolicy);
    bindRemoteSignInDialogs(m_command, this);
    connect(&m_command, &RemoteCommand::busyChanged, this, &RemoteSecurityWidget::setBusy);
    connect(&m_command, &RemoteCommand::output, this, [this](const QString &output) {
        constexpr qsizetype maximumDiagnostics = 64 * 1024;
        const QByteArray bytes = output.toUtf8();
        const qsizetype remaining = maximumDiagnostics - m_commandDiagnostics.size();
        if (remaining > 0)
            m_commandDiagnostics.append(bytes.left(remaining));
    });

    updateActions();
}

void RemoteSecurityWidget::resizeEvent(QResizeEvent *event)
{
    QWidget::resizeEvent(event);
    const bool compact = event->size().width() < dockpipe::ui::compactWidth;
    const int margin = compact ? 8 : 16;
    if (event->oldSize().width() != event->size().width()) {
        const int scrollBarWidth = style()->pixelMetric(QStyle::PM_ScrollBarExtent, nullptr, this);
        const int availableWidth = event->size().width() - 2 * margin - scrollBarWidth;
        for (auto *checkbox : {m_lockLauncherWhenIdle, m_lockRemoteWithLauncher, m_lockOnScreenLock, m_lockOnSleep}) {
            if (compact)
                wrapSecurityCheckbox(checkbox, availableWidth);
            else
                checkbox->setText(checkbox->accessibleName());
        }
    }

    if (event->oldSize().isValid() && compact == (event->oldSize().width() < dockpipe::ui::compactWidth))
        return;

    m_contentLayout->setContentsMargins(margin, margin, margin, margin);
    m_actions->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    m_policyForm->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);

    const int minimum = compact ? dockpipe::ui::touchTarget : 0;
    for (auto *button : findChildren<QPushButton *>())
        button->setMinimumHeight(minimum);
    for (auto *check : findChildren<QCheckBox *>())
        check->setMinimumHeight(minimum);
    for (auto *spin : {m_idleSeconds, m_absoluteSeconds})
        spin->setMinimumHeight(minimum);
}

void RemoteSecurityWidget::refresh()
{
    if (m_command.busy())
        return;

    run({QStringLiteral("security-status")}, 30000, false,
        [this](bool succeeded, const QByteArray &output) {
            if (!succeeded) {
                setUnavailable(tr("Dockpipe could not read the remote access security status."));
                return;
            }
            QJsonParseError parseError;
            const QJsonDocument document = QJsonDocument::fromJson(output, &parseError);
            if (parseError.error != QJsonParseError::NoError || !document.isObject()) {
                setUnavailable(tr("Dockpipe returned an invalid security status."));
                return;
            }
            applyStatus(document.object());
        });
}

void RemoteSecurityWidget::run(const QStringList &arguments, int timeoutMs, bool allowAuthentication,
                               RemoteCommand::Completion completion)
{
    if (m_command.busy())
        return;

    QString error;
    const QString program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        setUnavailable(error);
        if (completion)
            completion(false, error.toUtf8());
        return;
    }

    QStringList commandArguments{QStringLiteral("remote")};
    commandArguments.append(arguments);
    if (!arguments.contains(QStringLiteral("client-init"))) {
        commandArguments << QStringLiteral("--auth")
                         << (allowAuthentication ? QStringLiteral("auto") : QStringLiteral("never"));
    }
    m_commandDiagnostics.clear();
    m_command.run(program, commandArguments, std::move(completion), timeoutMs);
}

void RemoteSecurityWidget::applyStatus(const QJsonObject &status)
{
    m_hasStatus = status.value(QStringLiteral("supported")).isBool()
        && status.value(QStringLiteral("authority_available")).isBool()
        && status.value(QStringLiteral("locked")).isBool()
        && status.value(QStringLiteral("idle_seconds")).isDouble()
        && status.value(QStringLiteral("lock_on_screen_lock")).isBool()
        && status.value(QStringLiteral("lock_on_sleep")).isBool()
        && status.value(QStringLiteral("absolute_seconds")).isDouble()
        && status.value(QStringLiteral("expires_at")).isString()
        && status.value(QStringLiteral("capabilities")).isObject();
    if (!m_hasStatus) {
        setUnavailable(tr("Dockpipe returned an incomplete security status."));
        return;
    }

    const QJsonObject capabilities = status.value(QStringLiteral("capabilities")).toObject();
    m_hasStatus = capabilities.value(QStringLiteral("idle")).isBool()
        && capabilities.value(QStringLiteral("screen_lock")).isBool()
        && capabilities.value(QStringLiteral("sleep")).isBool();
    if (!m_hasStatus) {
        setUnavailable(tr("Dockpipe returned incomplete security capabilities."));
        return;
    }

    m_scoped = status.value(QStringLiteral("scoped_client")).toBool();
    m_canConfigureScoped = status.value(QStringLiteral("can_configure_scoped")).toBool();
    m_supported = status.value(QStringLiteral("supported")).toBool();
    m_authorityAvailable = status.value(QStringLiteral("authority_available")).toBool();
    m_locked = status.value(QStringLiteral("locked")).toBool();
    m_idleSupported = capabilities.value(QStringLiteral("idle")).toBool();
    m_screenLockSupported = capabilities.value(QStringLiteral("screen_lock")).toBool();
    m_sleepSupported = capabilities.value(QStringLiteral("sleep")).toBool();

    if (!m_authorityAvailable) {
        setUnavailable(status.value(QStringLiteral("detail")).toString());
        return;
    }

    const int idleSeconds = status.value(QStringLiteral("idle_seconds")).toInt();
    if (idleSeconds < 60 || idleSeconds > 43200
        || status.value(QStringLiteral("idle_seconds")).toDouble() != idleSeconds) {
        setUnavailable(tr("Dockpipe returned an out-of-range idle lock policy."));
        return;
    }

    const int absoluteSeconds = status.value(QStringLiteral("absolute_seconds")).toInt();
    if (absoluteSeconds < 60 || absoluteSeconds > 43200
        || status.value(QStringLiteral("absolute_seconds")).toDouble() != absoluteSeconds) {
        setUnavailable(tr("Dockpipe returned an out-of-range authorization duration policy."));
        return;
    }

    const QSignalBlocker idleBlocker(m_idleSeconds);
    const QSignalBlocker absoluteBlocker(m_absoluteSeconds);
    const QSignalBlocker screenBlocker(m_lockOnScreenLock);
    const QSignalBlocker sleepBlocker(m_lockOnSleep);
    m_idleSeconds->setValue(idleSeconds);
    m_absoluteSeconds->setValue(absoluteSeconds);
    m_lockOnScreenLock->setChecked(status.value(QStringLiteral("lock_on_screen_lock")).toBool());
    m_lockOnSleep->setChecked(status.value(QStringLiteral("lock_on_sleep")).toBool());

    m_status->setProperty("securityState", m_locked ? QStringLiteral("locked") : QStringLiteral("unlocked"));
    QString state = m_scoped
        ? (m_locked ? tr("Sign in with your broker-approved access.") : tr("Signed in with scoped access."))
        : (m_locked ? tr("Remote access is locked.") : tr("Remote access is unlocked."));
    if (!m_supported)
        state += tr(" Required native lock capabilities are unavailable; unlock will be refused.");
    if (!m_locked && status.value(QStringLiteral("expires_at")).isString()) {
        const QDateTime expiry = QDateTime::fromString(
            status.value(QStringLiteral("expires_at")).toString(), Qt::ISODate);
        if (expiry.isValid() && expiry.date().year() > 1)
            state += tr(" Current authorization expires at %1.")
                .arg(QLocale().toString(expiry.toLocalTime(), QLocale::ShortFormat));
    }
    m_status->setText(state);

    m_idleLabel->setText(m_idleSupported ? tr("Lock after idle") : tr("Lock after unlock"));
    const QString idleCapability = m_idleSupported
        ? capabilityText(tr("Idle lock"), true, tr("after %1 seconds").arg(idleSeconds))
        : tr("Remote access locks %1 seconds after you unlock it.").arg(idleSeconds);
    m_capabilities->setText(QStringList{
        idleCapability,
        tr("Authentication required after %1 seconds.").arg(absoluteSeconds),
        capabilityText(tr("Screen lock"), m_screenLockSupported,
                       m_screenLockSupported
                           ? (m_lockOnScreenLock->isChecked() ? tr("enabled") : tr("disabled"))
                           : QString()),
        capabilityText(tr("Sleep lock"), m_sleepSupported,
                       m_sleepSupported
                           ? (m_lockOnSleep->isChecked() ? tr("enabled") : tr("disabled"))
                           : QString())
    }.join(QStringLiteral("\n")));
    showDetail(m_scoped || !m_operationError.isEmpty() ? status.value(QStringLiteral("detail")).toString() : QString());

    // The authority owns policy validation and re-authenticates any weakening.
    // Keep policy editable when native event sources are missing so the shared
    // values can still be set; idle enforcement falls back to the duration cap.
    m_idleSeconds->setEnabled(m_authorityAvailable);
    m_absoluteSeconds->setEnabled(m_authorityAvailable);
    m_lockOnScreenLock->setEnabled(m_authorityAvailable);
    m_lockOnSleep->setEnabled(m_authorityAvailable);
    updateActions();
}

void RemoteSecurityWidget::setUnavailable(const QString &detail)
{
    m_hasStatus = false;
    m_supported = false;
    m_authorityAvailable = false;
    m_status->setProperty("securityState", QStringLiteral("unavailable"));
    m_status->setText(tr("Remote access status is unavailable. You can still try to lock or unlock remote access."));
    showDetail(detail);
    m_idleSeconds->setEnabled(false);
    m_absoluteSeconds->setEnabled(false);
    m_lockOnScreenLock->setEnabled(false);
    m_lockOnSleep->setEnabled(false);
    updateActions();
}

void RemoteSecurityWidget::showDetail(const QString &detail)
{
    QStringList messages;
    if (!detail.trimmed().isEmpty())
        messages.append(detail.trimmed());
    if (!m_operationDiagnostics.isEmpty())
        messages.append(m_operationDiagnostics);

    m_detail->setText(m_operationError);
    m_detail->setVisible(!m_operationError.isEmpty());
    m_details->setPlainText(messages.join(QLatin1Char('\n')));
    m_detailsToggle->setVisible(!messages.isEmpty());
    if (messages.isEmpty())
        m_detailsToggle->setChecked(false);
    m_details->setVisible(!messages.isEmpty() && m_detailsToggle->isChecked());
}

void RemoteSecurityWidget::clearOperationError()
{
    m_operationError.clear();
    m_operationDiagnostics.clear();
    showDetail({});
}

void RemoteSecurityWidget::setBusy(bool busy)
{
    m_busy = busy;
    if (!busy && m_policySavePending) {
        m_policySavePending = false;
        if (m_hasStatus && m_authorityAvailable) {
            savePolicy();
            return;
        }
    }
    updateActions();
}

void RemoteSecurityWidget::updateActions()
{
    const bool busy = m_busy || m_command.busy();
    m_refresh->setEnabled(!busy);
    const bool hasControls = m_hasStatus && m_authorityAvailable;
    m_setupScoped->setVisible(m_canConfigureScoped || m_scoped);
    m_setupScoped->setEnabled(!busy);
    m_setupScoped->setText(m_scoped ? tr("Registration details…") : tr("Set up scoped access…"));
#ifdef Q_OS_WIN
    m_unlock->setText(m_scoped ? tr("Sign in with Windows Hello…") : tr("Unlock with Windows Hello…"));
#else
    m_unlock->setText(m_scoped ? tr("Sign in…") : tr("Unlock remote access…"));
#endif
    m_lock->setText(m_scoped ? tr("Sign out") : tr("Lock now"));
    m_policy->setVisible(hasControls && !m_scoped);
    m_capabilities->setVisible(hasControls && !m_scoped);
    m_unlock->setEnabled(!busy && (!hasControls || (m_supported && (!m_scoped || m_locked))));
    m_lock->setEnabled(!busy && (!hasControls || !m_scoped || !m_locked));
    m_savePolicy->setEnabled(!busy && hasControls);
}

void RemoteSecurityWidget::savePolicy()
{
    if (!m_hasStatus || !m_authorityAvailable)
        return;
    clearOperationError();
    if (m_command.busy()) {
        m_policySavePending = true;
        return;
    }

    const auto booleanArgument = [](const QString &name, bool enabled) {
        return name + QLatin1Char('=') + (enabled ? QStringLiteral("true") : QStringLiteral("false"));
    };
    run({QStringLiteral("security-policy"),
         QStringLiteral("--idle-seconds"), QString::number(m_idleSeconds->value()),
         QStringLiteral("--absolute-seconds"), QString::number(m_absoluteSeconds->value()),
         booleanArgument(QStringLiteral("--lock-on-screen-lock"), m_lockOnScreenLock->isChecked()),
         booleanArgument(QStringLiteral("--lock-on-sleep"), m_lockOnSleep->isChecked())},
        150000, true, [this](bool succeeded, const QByteArray &output) {
            if (!succeeded) {
                m_operationError = tr("Dockpipe could not update the remote access policy.");
                m_operationDiagnostics = QString::fromUtf8(
                    (output.isEmpty() ? m_commandDiagnostics : output).left(64 * 1024)).trimmed();
                showDetail({});
                return;
            }
            refresh();
        });
}
