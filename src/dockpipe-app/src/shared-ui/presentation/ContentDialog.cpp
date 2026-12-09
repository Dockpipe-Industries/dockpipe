#include "ContentDialog.h"

#include "ResponsiveWidth.h"

#include <QApplication>
#include <QResizeEvent>
#include <QScopedValueRollback>
#include <QScreen>
#include <QScrollArea>
#include <QScroller>
#include <QStyle>
#include <QTimer>
#include <QVBoxLayout>
#include <QWindow>

#include <utility>

namespace dockpipe::ui {

ContentDialog::ContentDialog(QWidget *owner, const QString &title)
    : QDialog(owner), m_layout(new QVBoxLayout(this)), m_scroll(new QScrollArea(this))
{
    setWindowTitle(title);
    setAccessibleName(title);
    connect(this, &QWidget::windowTitleChanged, this, &QWidget::setAccessibleName);
    connect(this, &QDialog::finished, this, &ContentDialog::restoreOpenerFocus);

    m_scroll->setObjectName(QStringLiteral("dialogContentScroll"));
    m_scroll->setFrameShape(QFrame::NoFrame);
    m_scroll->setWidgetResizable(true);
    m_scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    m_scroll->setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Ignored);
    m_scroll->setFocusPolicy(Qt::NoFocus);
    m_scroll->viewport()->setAutoFillBackground(false);
    QScroller::grabGesture(m_scroll->viewport(), QScroller::TouchGesture);

    m_layout->setSizeConstraint(QLayout::SetNoConstraint);
    m_layout->addWidget(m_scroll, 1);
}

void ContentDialog::setContent(QWidget *body, QWidget *actions, int preferredWidth)
{
    Q_ASSERT(body && !m_body);
    if (!body || m_body)
        return;

    m_body = body;
    m_originalBodyMinimumHeight = body->minimumHeight();
    m_preferredWidth = preferredWidth;
    m_scroll->setWidget(body);
    m_body->setAutoFillBackground(false);
    m_body->installEventFilter(this);

    if (actions && actions != m_actions) {
        if (m_actions) {
            m_actions->removeEventFilter(this);
            m_layout->removeWidget(m_actions);
            m_actions->hide();
        }

        m_actions = actions;
        m_layout->addWidget(actions);
        actions->installEventFilter(this);
    }

    scheduleFit();
}

QWidget *ContentDialog::takeBody()
{
    if (!m_body)
        return nullptr;

    m_body->removeEventFilter(this);
    m_body->setMinimumHeight(m_originalBodyMinimumHeight);
    m_body = nullptr;
    return m_scroll->takeWidget();
}

void ContentDialog::setCompactLayout(std::function<void(bool)> relayout)
{
    m_relayout = std::move(relayout);
    m_compact = widthClass(width()) == WidthClass::Compact;
    if (m_relayout)
        m_relayout(m_compact);

    scheduleFit();
}

void ContentDialog::openFor(QWidget *opener, QWidget *initialFocus, Lifetime lifetime)
{
    m_opener = opener;
    setAttribute(Qt::WA_DeleteOnClose, lifetime == Lifetime::DeleteOnClose);
    fitContent();
    open();

    if (initialFocus && isAncestorOf(initialFocus) && initialFocus->isVisible()
        && initialFocus->isEnabled()) {
        initialFocus->setFocus(Qt::OtherFocusReason);
    }
}

bool ContentDialog::event(QEvent *event)
{
    if (event->type() == QEvent::LayoutRequest || event->type() == QEvent::FontChange
        || event->type() == QEvent::StyleChange) {
        scheduleFit();
    }

    return QDialog::event(event);
}

bool ContentDialog::eventFilter(QObject *watched, QEvent *event)
{
    if ((watched == m_body || watched == m_actions) && event->type() == QEvent::LayoutRequest)
        scheduleFit();

    return QDialog::eventFilter(watched, event);
}

void ContentDialog::resizeEvent(QResizeEvent *event)
{
    QDialog::resizeEvent(event);
    if (m_hasShown && isVisible() && !m_fittingGeometry
        && event->oldSize().width() > 0 && event->oldSize().width() != event->size().width()) {
        m_requestedWidth = event->size().width();
    }

    updateCompactLayout(event->size().width());
}

void ContentDialog::showEvent(QShowEvent *event)
{
    const QScopedValueRollback initialGeometry(m_fittingGeometry, true);
    QDialog::showEvent(event);
    bindScreen(screen());

    if (auto *window = windowHandle()) {
        connect(window, &QWindow::screenChanged, this, &ContentDialog::bindScreen,
                Qt::UniqueConnection);
    }

    fitContent();
    m_hasShown = true;
}

void ContentDialog::bindScreen(QScreen *screen)
{
    disconnect(m_availableGeometryConnection);
    if (screen) {
        m_availableGeometryConnection = connect(screen, &QScreen::availableGeometryChanged,
                                               this, &ContentDialog::scheduleFit);
    }
    scheduleFit();
}

void ContentDialog::scheduleFit()
{
    if (!m_body || !isVisible() || m_fitQueued)
        return;

    m_fitQueued = true;
    QTimer::singleShot(0, this, [this] {
        m_fitQueued = false;
        if (isVisible())
            fitContent();
    });
}

void ContentDialog::fitContent()
{
    if (!m_body)
        return;

    const QScopedValueRollback fittingGeometry(m_fittingGeometry, true);
    const auto frame = frameGeometry().size() - size();
    const QRect screenArea = screen()->availableGeometry();
    QSize availableSize = screenArea.size();
    if (parentWidget() && parentWidget()->window()->width() < expandedWidth)
        availableSize = availableSize.boundedTo(parentWidget()->window()->size());

    const QSize available = (availableSize - frame - QSize(16, 16))
        .boundedTo(maximumSize()).expandedTo(QSize(1, 1));
    const QMargins margins = m_layout->contentsMargins();
    const int horizontalMargins = margins.left() + margins.right();
    const int verticalMargins = margins.top() + margins.bottom();
    const int preferredWidth = m_requestedWidth > 0 ? m_requestedWidth
        : qMax(m_preferredWidth, m_body->sizeHint().width() + horizontalMargins);
    const int dialogWidth = qBound(1, preferredWidth, available.width());

    updateCompactLayout(dialogWidth);

    const int actionHeight = m_actions && !m_actions->isHidden()
        ? m_actions->sizeHint().height() + m_layout->spacing() : 0;
    const int bodyWidth = qMax(1, dialogWidth - horizontalMargins);
    int bodyHeight = bodyHeightForWidth(bodyWidth);
    const int chromeHeight = verticalMargins + actionHeight;

    if (bodyHeight + chromeHeight > available.height()) {
        const int scrollbarWidth = m_scroll->style()->pixelMetric(QStyle::PM_ScrollBarExtent, nullptr, m_scroll);
        bodyHeight = bodyHeightForWidth(qMax(1, bodyWidth - scrollbarWidth));
    }

    bodyHeight = qMax(m_originalBodyMinimumHeight, bodyHeight);
    if (bodyHeight != m_body->minimumHeight())
        m_body->setMinimumHeight(bodyHeight);

    const int dialogHeight = qBound(1, bodyHeight + chromeHeight, available.height());
    const QSize preferred(dialogWidth, dialogHeight);
    if (size() != preferred)
        resize(preferred);

    if (!isVisible())
        return;

    const QRect outer = frameGeometry();
    const QPoint bounded(
        qBound(screenArea.left(), outer.left(), qMax(screenArea.left(), screenArea.right() - outer.width() + 1)),
        qBound(screenArea.top(), outer.top(), qMax(screenArea.top(), screenArea.bottom() - outer.height() + 1)));
    if (bounded != outer.topLeft())
        move(pos() + bounded - outer.topLeft());
}

int ContentDialog::bodyHeightForWidth(int width) const
{
    const auto *layout = m_body->layout();
    if (layout && layout->hasHeightForWidth())
        return qMax(0, layout->totalHeightForWidth(width));

    return qMax(0, m_body->sizeHint().height());
}

void ContentDialog::updateCompactLayout(int width)
{
    const bool compact = widthClass(width) == WidthClass::Compact;
    if (!m_relayout || compact == m_compact)
        return;

    m_compact = compact;
    m_relayout(compact);
}

void ContentDialog::restoreOpenerFocus()
{
    QPointer<QWidget> owner = parentWidget();
    QPointer<QWidget> opener = m_opener;
    if (!owner)
        return;

    QTimer::singleShot(0, owner, [owner, opener] {
        auto *activeWindow = QApplication::activeWindow();
        auto *activeModal = QApplication::activeModalWidget();
        auto *ownerWindow = owner->window();
        if ((activeModal && activeModal != ownerWindow) || !owner->isVisible()
            || (activeWindow && activeWindow != ownerWindow)) {
            return;
        }

        if (!activeWindow && QApplication::applicationState() == Qt::ApplicationActive)
            owner->window()->activateWindow();

        QWidget *target = opener && opener->isVisible() && opener->isEnabled()
            ? opener.data() : owner->focusWidget();
        if (target && target->isVisible() && target->isEnabled())
            target->setFocus(Qt::OtherFocusReason);
    });
}

}
