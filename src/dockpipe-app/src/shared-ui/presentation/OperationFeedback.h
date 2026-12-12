#pragma once

#include <QHBoxLayout>
#include <QLabel>
#include <QProgressBar>
#include <QTimer>
#include <QWidget>

namespace dockpipe::ui {

// The caller owns the asynchronous work. A replaced or invalidated ticket
// cannot update the feedback for a newer operation.
class OperationFeedback final : public QWidget {
public:
    using Ticket = quint64;
    enum class Outcome { Idle, Running, Succeeded, Cancelled, Failed };

    explicit OperationFeedback(QWidget *parent = nullptr)
        : QWidget(parent), m_message(new QLabel(this)), m_progress(new QProgressBar(this))
    {
        auto *layout = new QHBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        m_message->setTextFormat(Qt::PlainText);
        m_message->setWordWrap(true);
        m_message->hide();
        layout->addWidget(m_message, 1);

        m_progress->setObjectName(QStringLiteral("operationProgress"));
        m_progress->setTextVisible(false);
        m_progress->setMaximumWidth(128);
        m_progress->hide();
        layout->addWidget(m_progress);

        m_reveal.setSingleShot(true);
        m_reveal.setInterval(150);
        connect(&m_reveal, &QTimer::timeout, m_progress, &QWidget::show);
    }

    Ticket begin(const QString &status)
    {
        m_active = ++m_next;
        m_outcome = Outcome::Running;
        m_progress->setRange(0, 0);
        m_progress->setAccessibleName(status);
        showMessage(status);
        if (m_progress->isHidden())
            m_reveal.start();

        return m_active;
    }

    void setProgress(Ticket ticket, int completed, int total)
    {
        if (!ticket || ticket != m_active || total <= 0)
            return;

        m_progress->setRange(0, total);
        m_progress->setValue(qBound(0, completed, total));
    }

    void finish(Ticket ticket, Outcome outcome, const QString &status = {})
    {
        if (!ticket || ticket != m_active)
            return;

        reset();
        m_outcome = outcome;
        showMessage(status);
    }

    void reset()
    {
        m_active = 0;
        m_outcome = Outcome::Idle;
        m_reveal.stop();
        m_progress->hide();
        showMessage({});
    }

    Outcome outcome() const { return m_outcome; }
    QLabel *messageLabel() const { return m_message; }

private:
    void showMessage(const QString &message)
    {
        m_message->setText(message);
        m_message->setAccessibleName(message);
        m_message->setVisible(!message.isEmpty());
    }

    QLabel *m_message;
    QProgressBar *m_progress;
    QTimer m_reveal;
    Ticket m_next = 0;
    Ticket m_active = 0;
    Outcome m_outcome = Outcome::Idle;
};

}
