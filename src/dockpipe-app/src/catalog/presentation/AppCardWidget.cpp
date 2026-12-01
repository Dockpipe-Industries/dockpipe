#include "AppCardWidget.h"
#include "ResponsiveWidth.h"

#include <QHBoxLayout>
#include <QIcon>
#include <QLabel>
#include <QPushButton>
#include <QVBoxLayout>

AppCardWidget::AppCardWidget(const WorkflowMeta &app, const QIcon &icon, bool compact,
                             bool running, bool launching, QWidget *parent)
    : QFrame(parent)
{
    setObjectName(QStringLiteral("appCard"));
    m_root = new QVBoxLayout(this);
    m_root->setContentsMargins(18, 16, 18, 16);
    m_root->setSpacing(10);
    m_heading = new QHBoxLayout;
    m_heading->setSpacing(12);
    m_inlineActions = compact;
    auto *glyph = new QLabel;
    const int iconSize = compact ? 32 : 40;
    glyph->setPixmap(icon.pixmap(iconSize, iconSize));
    glyph->setFixedSize(iconSize, iconSize);
    m_heading->addWidget(glyph);
    auto *title = new QLabel(app.displayName.isEmpty() ? app.workflowId : app.displayName);
    title->setTextFormat(Qt::PlainText);
    title->setObjectName(QStringLiteral("cardTitle"));
    title->setWordWrap(true);
    auto *identity = new QVBoxLayout;
    identity->setSpacing(2);
    identity->addWidget(title);
    if (!app.sourceLabel().isEmpty()) {
        auto *provenance = new QLabel(app.sourceLabel());
        provenance->setObjectName("cardSource");
        provenance->setTextFormat(Qt::PlainText);
        provenance->setToolTip(app.sourcePath);
        provenance->setWordWrap(true);
        identity->addWidget(provenance);
    }
    m_heading->addLayout(identity, 1);
    if (running || launching) {
        auto *status = new QLabel(launching ? tr("Starting") : tr("Running"));
        status->setObjectName(QStringLiteral("cardStatus"));
        m_heading->addWidget(status, 0, Qt::AlignVCenter);
    }
    m_root->addLayout(m_heading);
    if (!compact) {
        auto *description = new QLabel(app.description.isEmpty() ? tr("Open this app in your workspace.") : app.description);
        description->setTextFormat(Qt::PlainText);
        description->setObjectName(QStringLiteral("cardDescription"));
        description->setWordWrap(true);
        description->setMaximumHeight(42);
        description->setToolTip(app.description);
        m_root->addWidget(description);
    }
    m_actionGroup = new QWidget;
    m_actions = new QHBoxLayout(m_actionGroup);
    m_actions->setContentsMargins(0, 0, 0, 0);
    auto *secondaryActions = new QHBoxLayout;
    m_actions->addLayout(secondaryActions);
    auto *configure = new QPushButton(tr("Configure"));
    configure->setObjectName(QStringLiteral("quietButton"));
    configure->setAccessibleName(tr("Configure %1").arg(app.displayName));
    auto *launch = new QPushButton(launching ? tr("Starting…") : tr("Open app"));
    launch->setObjectName(QStringLiteral("cardLaunchButton"));
    launch->setEnabled(!launching && app.supported);
    launch->setToolTip(app.catalogDescription());
    launch->setAccessibleName(tr("Open %1").arg(app.displayName));
    connect(configure, &QPushButton::clicked, this, &AppCardWidget::configureRequested);
    connect(launch, &QPushButton::clicked, this, &AppCardWidget::launchRequested);
    secondaryActions->addWidget(configure);
    if (app.cloneable) {
        auto *clone = new QPushButton(tr("Clone"));
        clone->setToolTip(tr("Clone to workflows"));
        clone->setAccessibleName(tr("Clone %1 to workflows").arg(app.displayName));
        clone->setObjectName("cloneAppWorkflow");
        connect(clone, &QPushButton::clicked, this, &AppCardWidget::cloneRequested);
        secondaryActions->addWidget(clone);
    }
    m_actions->addStretch();
    m_actions->addWidget(launch);
    if (m_inlineActions) {
        m_heading->addWidget(m_actionGroup);
    } else {
        m_root->addStretch();
        m_root->addWidget(m_actionGroup);
    }
}

void AppCardWidget::setTouchLayout(bool enabled)
{
    if (m_touchLayout == enabled)
        return;

    m_touchLayout = enabled;
    m_root->setContentsMargins(enabled ? 12 : 18, enabled ? 10 : 16, enabled ? 12 : 18, enabled ? 10 : 16);
    m_actions->setDirection(enabled ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    if (m_inlineActions) {
        auto *previous = enabled ? m_heading : m_root;
        auto *next = enabled ? m_root : m_heading;
        previous->removeWidget(m_actionGroup);
        next->addWidget(m_actionGroup);
    }

    m_actionGroup->setStyleSheet(enabled
        ? QStringLiteral("QPushButton { min-height: %1px; }").arg(dockpipe::ui::touchTarget)
        : QString());
}
