#include "ContextRowWidget.h"

#include <QEvent>
#include <QFileInfo>
#include <QHBoxLayout>
#include <QLabel>
#include <QStringList>
#include <QVBoxLayout>

namespace {

class RowLabel final : public QLabel {
public:
    explicit RowLabel(const QString &text)
        : m_fullText(text)
    {
        setTextFormat(Qt::PlainText);
        setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
        setAccessibleName(text);
        setText(text);
    }

protected:
    void resizeEvent(QResizeEvent *event) override
    {
        QLabel::resizeEvent(event);
        updateText();
    }

    void changeEvent(QEvent *event) override
    {
        QLabel::changeEvent(event);
        if (event->type() == QEvent::FontChange || event->type() == QEvent::StyleChange)
            updateText();
    }

private:
    void updateText()
    {
        setText(fontMetrics().elidedText(m_fullText, Qt::ElideRight, contentsRect().width()));
    }

    const QString m_fullText;
};

QString workflowDetails(const Context &context, const QString &title)
{
    const QString file = QFileInfo(context.workflowFile).fileName();
    const QString workflow = context.workflow;
    QStringList details;
    if (!workflow.isEmpty() && workflow != title)
        details.append(workflow);
    if (!context.resolver.isEmpty())
        details.append(context.resolver);
    if (!file.isEmpty() && file != workflow && file != title)
        details.append(file);

    return details.join(QStringLiteral(" · "));
}

} // namespace

ContextRowWidget::ContextRowWidget(const Context &ctx, const QString &statusText, bool running, bool failed,
                                   QWidget *parent)
    : QWidget(parent)
{
    setObjectName(QStringLiteral("contextRow"));
    setMinimumHeight(52);

    const QString title = ctx.label.isEmpty() ? ctx.id.left(8) : ctx.label;
    setAccessibleName(title);
    const QString details = workflowDetails(ctx, title);
    QStringList description{statusText};
    if (!details.isEmpty())
        description.append(details);
    if (!ctx.workdir.isEmpty())
        description.append(ctx.workdir);
    setAccessibleDescription(description.join(QStringLiteral(" · ")));

    auto *titleLabel = new RowLabel(title);
    titleLabel->setObjectName(QStringLiteral("contextTitle"));
    titleLabel->setStyleSheet(QStringLiteral("font-weight: 500;"));
    auto *lines = new QVBoxLayout;
    lines->setSpacing(2);
    lines->addStretch();
    lines->addWidget(titleLabel);
    if (!details.isEmpty()) {
        auto *detailLabel = new RowLabel(details);
        detailLabel->setObjectName(QStringLiteral("contextMeta"));
        lines->addWidget(detailLabel);
    }
    lines->addStretch();

    auto *row = new QHBoxLayout(this);
    row->setContentsMargins(16, 8, 16, 8);
    row->setSpacing(8);
    row->addLayout(lines, 1);
    if (running || failed) {
        auto *badge = new QLabel(statusText);
        badge->setObjectName(QStringLiteral("statusBadge"));
        badge->setAlignment(Qt::AlignCenter);
        badge->setProperty("status", failed ? QStringLiteral("failed") : QStringLiteral("running"));
        row->addWidget(badge, 0, Qt::AlignRight | Qt::AlignVCenter);
    }
}
