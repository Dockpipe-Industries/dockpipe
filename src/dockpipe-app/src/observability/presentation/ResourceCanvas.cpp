#include "ResourceCanvas.h"
#include <QJsonArray>
#include "CanvasFlowLayout.h"
#include "CanvasView.h"
#include "ResourceLinkItem.h"
#include "CanvasPanel.h"
#include "CanvasIcons.h"
#include "ResponsiveWidth.h"

#include <QApplication>
#include <QAccessible>
#include <QFrame>
#include <QGridLayout>
#include <QSettings>
#include <QTimer>
#include <QSignalBlocker>
#include <QGraphicsObject>
#include <QGraphicsPathItem>
#include <QGraphicsScene>
#include <QGraphicsSceneHoverEvent>
#include <QGraphicsSceneMouseEvent>
#include <QHBoxLayout>
#include <QKeyEvent>
#include <QLabel>
#include <QLineEdit>
#include <QPainter>
#include <QPushButton>
#include <QScrollArea>
#include <QScroller>
#include <QVBoxLayout>
#include <QWheelEvent>
#include <algorithm>
#include <cmath>
#include <functional>
#include <limits>
#include <tuple>
#include <utility>

namespace {
constexpr int accessGroupRole = 7;
constexpr int layoutGroupRole = 8;
constexpr qreal cardWidth = 260;
constexpr qreal cardHeight = 126;
constexpr qreal laneSpacing = 20;
constexpr qreal minimumReadableZoom = 0.9;
constexpr int viewportInset = 20;

QPainterPath outsideRoute(const QRectF &source, const QRectF &destination, const QPointF &side,
                          const QRectF &blockers = {})
{
    const bool horizontal = side.y() != 0;
    const QPointF offset = side * (horizontal ? cardHeight / 2 : cardWidth / 2);
    const QPointF from = source.center() + offset;
    const QPointF to = destination.center() + offset;

    QPainterPath path(from);
    if (horizontal) {
        qreal top = qMin(from.y(), to.y());
        qreal bottom = qMax(from.y(), to.y());
        if (!blockers.isEmpty()) {
            top = qMin(top, blockers.top());
            bottom = qMax(bottom, blockers.bottom());
        }
        const qreal lane = side.y() < 0 ? top - laneSpacing : bottom + laneSpacing;
        path.lineTo(from.x(), lane);
        path.lineTo(to.x(), lane);
    } else {
        qreal left = qMin(from.x(), to.x());
        qreal right = qMax(from.x(), to.x());
        if (!blockers.isEmpty()) {
            left = qMin(left, blockers.left());
            right = qMax(right, blockers.right());
        }
        const qreal lane = side.x() < 0 ? left - laneSpacing : right + laneSpacing;
        path.lineTo(lane, from.y());
        path.lineTo(lane, to.y());
    }
    path.lineTo(to);
    return path;
}

class AccessGroupOutline final : public QGraphicsObject {
public:
    explicit AccessGroupOutline(const QString &name) : m_name(name)
    {
        setZValue(-2);
        setCursor(Qt::PointingHandCursor);
        setAcceptedMouseButtons(Qt::LeftButton);
        setData(0, name);
        setToolTip(name);
    }

    void setBounds(const QRectF &bounds)
    {
        if (m_bounds == bounds)
            return;
        prepareGeometryChange();
        m_bounds = bounds;
        update();
    }

    QRectF boundingRect() const override { return m_bounds.adjusted(-1, -1, 1, 1); }

    QPainterPath shape() const override
    {
        QPainterPath path;
        path.addRect(QRectF(m_bounds.topLeft(), QSizeF(m_bounds.width(), 38)));
        return path;
    }

    std::function<void()> selected;

protected:
    void mousePressEvent(QGraphicsSceneMouseEvent *event) override
    {
        event->accept();
        if (selected)
            selected();
    }

    void paint(QPainter *painter, const QStyleOptionGraphicsItem *, QWidget *) override
    {
        const bool dark = scene()->views().first()->palette().color(QPalette::Base).lightness() < 128;
        const QColor accent(dark ? "#ad9ade" : "#7153a7");
        QColor fill = accent;
        fill.setAlpha(22);
        painter->setRenderHint(QPainter::Antialiasing);
        painter->setPen(QPen(accent, 1.4));
        painter->setBrush(fill);
        painter->drawRoundedRect(m_bounds, 14, 14);
        const auto label = m_bounds.adjusted(16, 6, -16, -m_bounds.height() + 33);
        painter->drawText(label, Qt::AlignLeft | Qt::AlignVCenter,
            painter->fontMetrics().elidedText(m_name, Qt::ElideRight, int(label.width())));
    }

private:
    QString m_name;
    QRectF m_bounds;
};

class ResourceCard final : public QGraphicsObject {
public:
    explicit ResourceCard(const ResourceNode &node)
    {
        setFlags(ItemIsMovable | ItemIsSelectable | ItemSendsGeometryChanges);
        setCursor(Qt::OpenHandCursor);
        setNode(node);
    }

    void setNode(const ResourceNode &node)
    {
        m_node = node;
        setData(0, node.id);
        setData(1, node.title + " " + node.detail + " " + node.state + " " + node.kind + " " + node.accessGroup);
        setData(2, node.column);
        setData(3, node.kind);
        setData(4, node.inactive);
        setData(5, static_cast<int>(node.status));
        setData(6, node.motionEligible);
        setData(accessGroupRole, node.accessGroup);
        setData(layoutGroupRole, node.layoutGroup);
        setToolTip(node.title + "\n" + node.detail + "\n" + node.state);
        update();
    }

    QRectF boundingRect() const override { return QRectF(-3, -3, cardWidth + 6, cardHeight + 6); }
    std::function<void()> moved;
    std::function<void()> afterUngrab;

protected:
    bool sceneEvent(QEvent *event) override
    {
        // Qt still owns the mouse grab while delivering UngrabMouse. Queue
        // against the card so a graph refresh cancels the pending update.
        if (event->type() == QEvent::UngrabMouse && afterUngrab)
            QMetaObject::invokeMethod(this, std::exchange(afterUngrab, {}), Qt::QueuedConnection);

        return QGraphicsObject::sceneEvent(event);
    }

    QVariant itemChange(GraphicsItemChange change, const QVariant &value) override
    {
        if (change == ItemPositionHasChanged && moved)
            moved();
        return QGraphicsObject::itemChange(change, value);
    }
    void paint(QPainter *painter, const QStyleOptionGraphicsItem *, QWidget *) override
    {
        const bool dark = scene()->views().first()->palette().color(QPalette::Base).lightness() < 128;
        QColor accent(dark ? "#89b7ed" : "#346da9");
        if (m_node.kind == "network")
            accent = QColor("#a58bda");
        else if (m_node.kind == "volume" || m_node.kind == "mount")
            accent = QColor("#b7935e");
        const QString state = m_node.state.toLower();
        if (state.contains("failed") || state.contains("unhealthy") || state.contains("revoked"))
            accent = QColor("#df7685");
        switch (m_node.status) {
        case ResourceStatus::Running:
            accent = QColor(dark ? "#70c8a6" : "#217757");
            break;
        case ResourceStatus::Inactive:
            accent = QColor(dark ? "#8b97a8" : "#647184");
            break;
        case ResourceStatus::Warning:
            accent = QColor(dark ? "#e3b66d" : "#946017");
            break;
        case ResourceStatus::Error:
            accent = QColor(dark ? "#ee8290" : "#b33148");
            break;
        case ResourceStatus::Neutral:
            break;
        }
        painter->setRenderHint(QPainter::Antialiasing);
        painter->setPen(QPen(isSelected() ? accent : QColor(dark ? "#364252" : "#cfd9e7"), isSelected() ? 2 : 1));
        QColor surface(dark ? "#1c2430" : "#ffffff");
        if (m_node.inactive)
            surface = QColor(dark ? "#171d26" : "#edf0f5");
        painter->setBrush(surface);
        painter->drawRoundedRect(QRectF(0, 0, cardWidth, cardHeight), 12, 12);
        painter->setPen(accent);
        QFont small = painter->font();
        small.setPointSizeF(8.5);
        painter->setFont(small);
        painter->drawText(QRectF(18, 12, 224, 18), m_node.kind.toUpper());
        QFont title = small;
        title.setPointSizeF(11);
        title.setWeight(QFont::DemiBold);
        painter->setFont(title);
        QColor titleColor(dark ? "#ebeff6" : "#25374d");
        if (m_node.inactive)
            titleColor = QColor(dark ? "#99a5b5" : "#667487");
        painter->setPen(titleColor);
        painter->drawText(QRectF(18, 35, 224, 24), painter->fontMetrics().elidedText(m_node.title, Qt::ElideRight, 224));
        painter->setFont(small);
        painter->setPen(QColor(dark ? "#a8b6c9" : "#677b92"));
        painter->drawText(QRectF(18, 67, 224, 20), painter->fontMetrics().elidedText(m_node.detail.simplified(), Qt::ElideRight, 224));
        painter->setPen(accent);
        painter->setBrush(accent);
        painter->setPen(Qt::NoPen);
        if (m_node.inactive)
            painter->drawRoundedRect(QRectF(18, 103, 7, 7), 1, 1);
        else
            painter->drawEllipse(QRectF(18, 103, 7, 7));
        painter->setPen(accent);
        painter->drawText(QRectF(33, 96, 209, 20), painter->fontMetrics().elidedText(m_node.state, Qt::ElideRight, 209));
    }
private:
    ResourceNode m_node;
};
}

ResourceCanvas::ResourceCanvas(const QString &identity, const QString &title, const QString &description,
                               QWidget *details, QWidget *parent, bool scrollDetails) : QWidget(parent)
{
    m_identity = identity;
    m_animationTimer = new QTimer(this);
    m_animationTimer->setObjectName("dependencyAnimationTimer");
    m_animationTimer->setInterval(50);
    m_animationClock.start();
    connect(m_animationTimer, &QTimer::timeout, this, &ResourceCanvas::advanceAnimation);
    m_filters = new QFrame(this);
    m_filters->setObjectName("resourceCanvasOverlay");
    m_filterLayout = new QGridLayout(m_filters);
    m_filterLayout->setContentsMargins(6, 6, 6, 6);
    m_filterLayout->setSpacing(4);
    m_filters->hide();
    m_view = new CanvasView(this);
    m_view->lower();
    m_view->setObjectName(identity + "Graph");
    m_view->setAccessibleName(title);
    m_view->viewport()->installEventFilter(this);
    m_view->installEventFilter(this);
    m_heading = new QFrame(this);
    m_heading->setObjectName("resourceCanvasOverlay");
    auto *headingLayout = new QVBoxLayout(m_heading);
    headingLayout->setContentsMargins(16, 12, 16, 12);
    auto *heading = new QLabel(title);
    heading->setObjectName("sectionTitle");
    headingLayout->addWidget(heading);
    auto *subtitle = new QLabel(description);
    subtitle->setWordWrap(true);
    subtitle->setMaximumWidth(440);
    headingLayout->addWidget(subtitle);
    m_controls = new QFrame(this);
    m_controls->setObjectName("resourceCanvasOverlay");
    m_controlsLayout = new QGridLayout(m_controls);
    m_controlsLayout->setContentsMargins(6, 6, 6, 6);
    m_search = new QLineEdit;
    m_search->setAccessibleName(tr("Filter resources"));
    m_search->setPlaceholderText(tr("Filter resources…"));
    connect(m_search, &QLineEdit::textChanged, this, &ResourceCanvas::setFilter);
    m_fitButton = new QPushButton;
    m_fitButton->setObjectName(identity + "FitGraph");
    m_fitButton->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Fit));
    m_fitButton->setToolTip(tr("Fit graph"));
    m_fitButton->setAccessibleName(tr("Fit graph"));
    connect(m_fitButton, &QPushButton::clicked, this, &ResourceCanvas::fitGraph);
    auto *inspect = new QPushButton(tr("Details & actions"));
    m_detailsButton = inspect;
    inspect->setObjectName(identity + "DetailsButton");
    connect(inspect, &QPushButton::clicked, this, [this] { openDetailsFrom(m_detailsButton); });
    m_resetButton = new QPushButton(tr("Reset layout"));
    m_resetButton->setObjectName(identity + "ResetLayout");
    arrangeControls(false);
    connect(m_resetButton, &QPushButton::clicked, this, [this]() {
        m_manualPositions.clear();
        m_userAdjusted = false;
        m_details->resetPlacement();
        arrange();
        if (reflowGraph())
            updateEdges();
        presentGraph(false);
    });
    m_notice = new QLabel(this);
    m_notice->setObjectName("resourceCanvasOverlay");
    m_notice->setWordWrap(true);
    m_notice->setMargin(12);
    m_details = new CanvasPanel(identity + "Details", this);
    m_details->setObjectName(identity + "DetailsPanel");
    m_details->installEventFilter(this);
    connect(m_details, &CanvasPanel::placementChanged, this, &ResourceCanvas::arrange);
    auto *panelLayout = new QVBoxLayout(m_details);
    panelLayout->setContentsMargins(12, 10, 12, 12);
    auto *header = new QWidget;
    auto *headerLayout = new QHBoxLayout(header);
    headerLayout->setContentsMargins(0, 0, 0, 0);
    m_detailsTitle = new QLabel(title + tr(" · Details & actions"));
    m_details->setAccessibleName(m_detailsTitle->text());
    headerLayout->addWidget(m_detailsTitle, 1);
    m_closeDetails = new QPushButton;
    m_closeDetails->setObjectName(identity + "CloseDetails");
    m_closeDetails->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Close));
    m_closeDetails->setAccessibleName(tr("Close details"));
    headerLayout->addWidget(m_closeDetails);
    connect(m_closeDetails, &QPushButton::clicked, this, &ResourceCanvas::closeDetails);
    m_details->setDragHandle(header);
    panelLayout->addWidget(header);
    details->setObjectName("resourceDetailContent");
    if (scrollDetails) {
        m_detailsScroll = new QScrollArea;
        m_detailsScroll->setWidgetResizable(true);
        m_detailsScroll->setFrameShape(QFrame::NoFrame);
        m_detailsScroll->setWidget(details);
        panelLayout->addWidget(m_detailsScroll, 1);
    } else {
        panelLayout->addWidget(details, 1);
    }
    m_details->hide();
    connect(m_view->scene(), &QGraphicsScene::selectionChanged, this, [this]() {
        const auto selected = m_view->scene()->selectedItems();
        if (selected.isEmpty()) {
            m_selectedResource.clear();
            updateAccessibleSelection();
            updateEdges();
            return;
        }

        auto *card = selected.first();
        m_selectedResource = card->data(0).toString();
        updateAccessibleSelection();
        showDetails();
        keepSelectionVisible(card);
        updateEdges();
        emit resourceSelected(m_selectedResource);
    });
    updateAccessibleSelection();
}

ResourceCanvas::~ResourceCanvas()
{
    disconnect(m_view->scene(), nullptr, this, nullptr);
    disconnect(m_details, nullptr, this, nullptr);
    m_view->removeEventFilter(this);
    m_view->viewport()->removeEventFilter(this);
    m_details->removeEventFilter(this);
    window()->removeEventFilter(this);
}

void ResourceCanvas::setResponsiveControls(bool responsive)
{
    m_responsiveControls = responsive;
    if (m_detailsScroll) {
        if (responsive)
            QScroller::grabGesture(m_detailsScroll->viewport(), QScroller::TouchGesture);
        else
            QScroller::ungrabGesture(m_detailsScroll->viewport());
    }
    arrange();
}

void ResourceCanvas::arrangeControls(bool compact)
{
    using dockpipe::ui::touchTarget;
    const int minimumSize = compact ? touchTarget : 0;
    const QString buttonStyle = compact
        ? QStringLiteral("min-width: %1px; min-height: %1px;").arg(touchTarget) : QString();
    m_search->setMaximumWidth(compact ? QWIDGETSIZE_MAX : 180);
    m_search->setStyleSheet(compact ? QStringLiteral("min-height: %1px;").arg(touchTarget) : QString());
    m_search->setMinimumHeight(minimumSize);
    for (auto *button : {m_fitButton, m_detailsButton, m_resetButton}) {
        button->setStyleSheet(buttonStyle);
        button->setMinimumSize(minimumSize, minimumSize);
    }
    if (compact) {
        m_controlsLayout->addWidget(m_search, 0, 0, 1, 3);
        m_controlsLayout->addWidget(m_fitButton, 1, 0);
        m_controlsLayout->addWidget(m_detailsButton, 1, 1);
        m_controlsLayout->addWidget(m_resetButton, 1, 2);
    } else {
        m_controlsLayout->addWidget(m_search, 0, 0);
        m_controlsLayout->addWidget(m_fitButton, 0, 1);
        m_controlsLayout->addWidget(m_detailsButton, 0, 2);
        m_controlsLayout->addWidget(m_resetButton, 0, 3);
    }
}

void ResourceCanvas::setGraph(const QVector<ResourceNode> &nodes, const QVector<ResourceEdge> &edges, const QString &notice)
{
    QJsonArray snapshotNodes;
    QJsonArray snapshotEdges;
    const QSignalBlocker blocker(m_view->scene());
    m_view->scene()->clear();
    m_nodes.clear();
    m_accessGroups.clear();
    m_paths.clear();
    m_edges.clear();

    // Rendering is bounded; original inventory remains in Details & actions.
    constexpr int maximumNodes = 1024;
    constexpr int maximumEdges = 4096;
    for (const auto &node : nodes) {
        if (m_nodes.size() >= maximumNodes)
            break;
        if (m_nodes.contains(node.id))
            continue;

        auto *card = new ResourceCard(node);
        m_view->scene()->addItem(card);
        card->moved = [this, card, id = node.id]() {
            if (m_placingNodes)
                return;

            m_manualPositions.insert(id, card->pos());
            m_userAdjusted = true;
            updateEdges();
        };
        m_nodes.insert(node.id, card);

        QJsonObject snapshotNode{{"id", node.id}, {"kind", node.kind},
            {"title", node.title.left(512)}, {"detail", node.detail.left(2048)},
            {"state", node.state.left(512)}, {"status", int(node.status)},
            {"active", node.motionEligible && node.status == ResourceStatus::Running}};
        if (!node.accessGroup.isEmpty()) {
            snapshotNode.insert("access_group", node.accessGroup);
            if (!m_accessGroups.contains(node.accessGroup)) {
                auto *outline = new AccessGroupOutline(node.accessGroup);
                outline->selected = [this, name = node.accessGroup] {
                    focusAccessGroup(name);
                    emit accessGroupSelected(name);
                };
                m_view->scene()->addItem(outline);
                m_accessGroups.insert(node.accessGroup, outline);
            }
        }
        snapshotNodes.append(snapshotNode);
    }
    for (auto it = m_manualPositions.begin(); it != m_manualPositions.end();) {
        if (m_nodes.contains(it.key()))
            ++it;
        else
            it = m_manualPositions.erase(it);
    }
    if (!m_nodes.contains(m_selectedResource))
        m_selectedResource.clear();

    for (const auto &edge : edges) {
        if (m_edges.size() >= maximumEdges)
            break;
        if (!m_nodes.contains(edge.from) || !m_nodes.contains(edge.to))
            continue;
        m_edges.append(edge);
        snapshotEdges.append(QJsonObject{{"from", edge.from}, {"to", edge.to},
            {"label", edge.label.left(512)}, {"dependency", edge.dependency}});
        auto *path = new ResourceLinkItem;
        path->setFlowColor(QColor(edge.dependency ? "#a0e4ce" : "#a4c7f2"));
        m_view->scene()->addItem(path);
        path->setZValue(-1);
        path->setToolTip(edge.label);
        m_paths.append(path);
    }
    QString message = notice;
    if (nodes.size() > maximumNodes || edges.size() > maximumEdges)
        message += tr(" Graph limited to 1,024 objects and 4,096 links; the full inventory remains in Details & actions.");
    if (nodes.isEmpty() && message.isEmpty())
        message = tr("No resources to display. Open Details & actions to refresh or get started.");
    m_notice->setText(message);
    m_snapshot = QJsonObject{{"nodes", snapshotNodes}, {"edges", snapshotEdges}, {"notice", message.left(2048)}};
    m_notice->setVisible(!message.isEmpty());
    updateVisibility();
    if (!m_userAdjusted)
        presentGraph(false);
}

bool ResourceCanvas::reflowGraph()
{
    using namespace dockpipe::ui;
    enum class Section { Cluster, Inventory, Access };
    using Group = std::tuple<Section, int, QString>;
    QMap<Group, QVector<QGraphicsItem *>> grouped;
    for (auto *node : m_nodes) {
        if (!node->isVisible())
            continue;

        const QString accessGroup = node->data(accessGroupRole).toString();
        const QString cluster = node->data(layoutGroupRole).toString();
        if (!accessGroup.isEmpty())
            grouped[{Section::Access, 0, accessGroup}].append(node);
        else if (!cluster.isEmpty())
            grouped[{Section::Cluster, 0, cluster}].append(node);
        else
            grouped[{Section::Inventory, node->data(2).toInt(), node->data(3).toString()}].append(node);
    }

    QVector<CanvasFlowGroup> groups;
    groups.reserve(grouped.size());
    for (auto it = grouped.begin(); it != grouped.end(); ++it) {
        CanvasFlowGroup group;
        const auto section = std::get<0>(it.key());
        if (section == Section::Access) {
            group.margins = QMarginsF(20, 44, 20, 20);
        } else if (section == Section::Cluster) {
            group.margins = QMarginsF(16, 0, 16, 0);
            group.preferredRows = 4;
            // Sort by column, preserving the QMap ID order within each column.
            std::stable_sort(it.value().begin(), it.value().end(), [](const auto *a, const auto *b) {
                return a->data(2).toInt() < b->data(2).toInt();
            });
        }

        for (const auto *card : it.value()) {
            const auto fixed = m_manualPositions.constFind(card->data(0).toString());
            CanvasFlowCard input{card->boundingRect().size(), std::nullopt};
            if (fixed != m_manualPositions.cend())
                input.fixedPosition = fixed.value() + card->boundingRect().topLeft();
            group.cards.append(input);
        }
        groups.append(std::move(group));
    }

    const auto positions = arrangeCanvasFlow(groups, graphViewport().width(), QSizeF(42, 46));
    bool changed = false;
    m_placingNodes = true;
    qsizetype groupIndex = 0;
    for (const auto &cards : std::as_const(grouped)) {
        const auto &groupPositions = positions.at(groupIndex++);
        for (qsizetype index = 0; index < cards.size(); ++index) {
            auto *card = cards.at(index);
            const QPointF next = groupPositions.at(index) - card->boundingRect().topLeft();
            if (card->pos() != next) {
                card->setPos(next);
                changed = true;
            }
        }
    }
    m_placingNodes = false;
    return changed;
}

void ResourceCanvas::updateEdges()
{
    const QPointF center = m_view->mapToScene(m_view->viewport()->rect().center());
    const auto *selected = m_nodes.value(m_selectedResource);
    const bool emphasize = selected && selected->isVisible();

    // Shelves can have different margins, even before a card is moved.
    QVector<QRectF> obstacles;
    obstacles.reserve(m_nodes.size());
    for (const auto *card : std::as_const(m_nodes)) {
        if (card->isVisible())
            obstacles.append(card->sceneBoundingRect());
    }

    for (int i = 0; i < m_edges.size(); ++i) {
        const auto &edge = m_edges[i];
        const bool related = edge.from == m_selectedResource || edge.to == m_selectedResource;
        const QRectF source = m_nodes.value(edge.from)->sceneBoundingRect();
        const QRectF destination = m_nodes.value(edge.to)->sceneBoundingRect();
        const QPointF delta = destination.center() - source.center();
        QPointF normal;
        QPointF offset;
        qreal distance;
        if (qAbs(delta.x()) >= source.width()) {
            normal = QPointF(delta.x() > 0 ? 1 : -1, 0);
            offset = normal * (cardWidth / 2);
            distance = qAbs(delta.x()) - cardWidth;
        } else {
            normal = QPointF(0, delta.y() > 0 ? 1 : -1);
            offset = normal * (cardHeight / 2);
            distance = qAbs(delta.y()) - cardHeight;
        }

        const bool clustered = !m_nodes.value(edge.from)->data(layoutGroupRole).toString().isEmpty()
            || !m_nodes.value(edge.to)->data(layoutGroupRole).toString().isEmpty();
        const QPointF directNormal = normal;
        QPointF to = destination.center() - offset;
        QPainterPath path;
        if (clustered && (qAbs(delta.x()) > 2 * cardWidth || qAbs(delta.y()) > 2 * cardHeight)) {
            // Follow the gaps between cards instead of cutting through intervening rows.
            const qreal side = delta.x() < 0 ? -1 : 1;
            const QPointF from = source.center() + QPointF(side * cardWidth / 2, 0);
            const qreal lane = from.x() + side * laneSpacing;
            path.moveTo(from);
            path.lineTo(lane, from.y());
            if (qFuzzyIsNull(delta.x())) {
                normal = QPointF(-side, 0);
                to = destination.center() - normal * (cardWidth / 2);
                path.lineTo(lane, to.y());
            } else {
                normal = QPointF(0, delta.y() < 0 ? -1 : 1);
                to = destination.center() - normal * (cardHeight / 2);
                const qreal row = to.y() - normal.y() * laneSpacing;
                path.lineTo(lane, row);
                path.lineTo(to.x(), row);
            }
            path.lineTo(to);
        }

        const auto blocked = [&](const QPainterPath &route, QRectF *blockers = nullptr) {
            if (obstacles.isEmpty())
                return false;

            QPainterPathStroker stroker;
            stroker.setWidth(related ? 2.5 : 1.6);
            const auto stroke = stroker.createStroke(route);
            const auto bounds = stroke.controlPointRect();
            for (const auto &rect : std::as_const(obstacles)) {
                if (!bounds.intersects(rect) || rect == source || rect == destination || !stroke.intersects(rect))
                    continue;

                if (!blockers)
                    return true;

                *blockers = blockers->united(rect);
            }
            return blockers && !blockers->isEmpty();
        };

        const bool needsDetour = !path.isEmpty() && blocked(path);
        if (path.isEmpty() || needsDetour) {
            // Keep the original curve as the fallback if every lane is obstructed.
            const QPointF from = source.center() + offset;
            normal = directNormal;
            to = destination.center() - offset;
            const QPointF bend = normal * qMax(12.0, distance / 2);
            path = QPainterPath(from);
            path.cubicTo(from + bend, to - bend, to);
        }

        if (needsDetour && blocked(path)) {
            // Try each side once nearby and once beyond the cards blocking that lane.
            const QPointF firstSide = qAbs(delta.x()) >= qAbs(delta.y()) ? QPointF(0, -1) : QPointF(-1, 0);
            const QPointF secondSide(firstSide.y(), firstSide.x());
            for (const QPointF &side : {firstSide, -firstSide, secondSide, -secondSide}) {
                // A lane along the separation axis would double back through an endpoint.
                if ((side.x() && qAbs(delta.y()) < cardHeight) || (side.y() && qAbs(delta.x()) < cardWidth))
                    continue;

                QRectF blockers;
                auto candidate = outsideRoute(source, destination, side);
                if (blocked(candidate, &blockers)) {
                    candidate = outsideRoute(source, destination, side, blockers);
                    if (blocked(candidate))
                        continue;
                }

                path = candidate;
                normal = -side;
                to = path.currentPosition();
                break;
            }
        }

        static_cast<ResourceLinkItem *>(m_paths[i])->setFlowPath(path);
        if (edge.dependency) {
            const QPointF arrowBase = to - normal * 8;
            const QPointF wing(-normal.y() * 5, normal.x() * 5);
            path.moveTo(arrowBase + wing);
            path.lineTo(to);
            path.lineTo(arrowBase - wing);
        }
        const QColor color(edge.dependency ? "#75bda9" : "#798ba8");
        m_paths[i]->setPen(QPen(color, related ? 2.5 : 1.6, edge.dependency ? Qt::SolidLine : Qt::DashLine));
        m_paths[i]->setOpacity(emphasize && !related ? 0.35 : 1.0);
        m_paths[i]->setPath(path);
    }
    updateAccessGroups();
    if (deferViewportUpdateDuringDrag())
        return;

    const QRectF bounds = graphBounds();
    const QRectF extent = bounds.isEmpty() ? QRectF(-150, -150, 300, 300)
                                           : bounds.adjusted(-180, -160, 180, 160);
    m_view->scene()->setSceneRect(extent);
    m_view->setSceneRect(extent);
    if (m_userAdjusted)
        centerGraph(center, m_view->viewport()->rect());
}

void ResourceCanvas::updateAccessGroups()
{
    if (m_accessGroups.isEmpty())
        return;

    QMap<QString, QRectF> bounds;
    for (const auto *card : m_nodes) {
        const auto group = card->data(accessGroupRole).toString();
        if (!group.isEmpty() && card->isVisible())
            bounds[group] = bounds.value(group).united(card->sceneBoundingRect());
    }
    for (auto it = m_accessGroups.cbegin(); it != m_accessGroups.cend(); ++it) {
        auto *outline = static_cast<AccessGroupOutline *>(it.value());
        const auto area = bounds.value(it.key());
        outline->setVisible(!area.isEmpty());
        if (!area.isEmpty())
            outline->setBounds(area.adjusted(-18, -42, 18, 18));
    }
}

QPushButton *ResourceCanvas::addFilterButton(const QString &key, const QString &label)
{
    auto *button = new QPushButton(label, m_filters);
    button->setObjectName(m_identity + "Filter_" + key);
    button->setCheckable(true);
    button->setProperty("canvasLayerFilter", true);
    const QString setting = "resourceCanvas/" + m_identity + "/show/" + key;
    button->setChecked(QSettings().value(setting, true).toBool());
    button->setToolTip(tr("Show or hide %1 on the canvas. Inventory and controls remain available.").arg(label.toLower()));
    m_filterLayout->addWidget(button, m_filterCount / 3, m_filterCount % 3);
    ++m_filterCount;
    connect(button, &QPushButton::toggled, this, [this, setting](bool checked) {
        QSettings().setValue(setting, checked);
        updateVisibility();
    });
    m_filters->show();
    arrange();
    return button;
}

void ResourceCanvas::addKindFilter(const QString &kind, const QString &label)
{
    m_kindFilters.insert(kind, addFilterButton(kind, label));
    updateVisibility();
}

void ResourceCanvas::addInactiveFilter(const QString &label)
{
    m_inactiveFilter = addFilterButton("inactive", label.isEmpty() ? tr("Stopped") : label);
    updateVisibility();
}

void ResourceCanvas::addDependencyFilter()
{
    m_dependencyFilter = addFilterButton("dependencies", tr("Dependencies"));
    m_motionFilter = addFilterButton("motion", tr("Motion"));
    m_motionFilter->setToolTip(tr("Animate graph connections. Decorative only; this does not indicate traffic or execution."));
    updateVisibility();
}

void ResourceCanvas::setFilter(const QString &filter)
{
    m_filter = filter.trimmed();
    if (m_search->text() != filter) {
        const QSignalBlocker blocker(m_search);
        m_search->setText(filter);
    }
    updateVisibility();
}

void ResourceCanvas::updateVisibility()
{
    const QSignalBlocker blocker(m_view->scene());
    bool visibleNodesChanged = false;
    for (auto *node : m_nodes) {
        const auto *kindFilter = m_kindFilters.value(node->data(3).toString(), nullptr);
        const bool kindVisible = !kindFilter || kindFilter->isChecked();
        const bool inactiveVisible = !m_inactiveFilter || m_inactiveFilter->isChecked() || !node->data(4).toBool();
        const bool matches = m_filter.isEmpty() || node->data(1).toString().contains(m_filter, Qt::CaseInsensitive);
        const bool visible = kindVisible && inactiveVisible && matches;
        visibleNodesChanged = visibleNodesChanged || node->isVisible() != visible;
        node->setVisible(visible);
    }

    if (auto *selected = m_nodes.value(m_selectedResource); selected && selected->isVisible())
        selected->setSelected(true);
    updateAccessibleSelection();

    for (int i = 0; i < m_edges.size(); ++i) {
        const auto &edge = m_edges[i];
        const auto *from = m_nodes.value(edge.from);
        const auto *to = m_nodes.value(edge.to);
        const bool dependencyVisible = !edge.dependency || !m_dependencyFilter || m_dependencyFilter->isChecked();
        m_paths[i]->setVisible(from->isVisible() && to->isVisible() && dependencyVisible);
    }

    const bool moved = reflowGraph();
    updateEdges();
    updateAnimationState();
    if (!m_userAdjusted && (moved || visibleNodesChanged || !m_fitted))
        presentGraph(false);
    else if (moved && isVisible()) {
        if (auto *selected = m_nodes.value(m_selectedResource); selected && selected->isVisible())
            keepSelectionVisible(selected);
    }
}

void ResourceCanvas::updateAnimationState()
{
    const bool enabled = m_motionFilter && m_motionFilter->isChecked();
    bool hasVisibleLink = false;
    for (int i = 0; i < m_edges.size(); ++i) {
        auto *path = static_cast<ResourceLinkItem *>(m_paths[i]);
        const auto &edge = m_edges[i];
        const bool endpointsActive = m_nodes.value(edge.from)->data(6).toBool()
            && m_nodes.value(edge.to)->data(6).toBool();
        path->setMotionEnabled(enabled && endpointsActive);
        hasVisibleLink = hasVisibleLink || (path->motionEnabled() && path->isVisible());
    }
    if (enabled && hasVisibleLink && isVisible() && !window()->isMinimized())
        m_animationTimer->start();
    else
        m_animationTimer->stop();
}

void ResourceCanvas::advanceAnimation()
{
    // The painter fades motion completely at overview scale; skip repaints there.
    if (m_view->transform().m11() <= 0.35)
        return;
    const qreal phase = std::fmod(m_animationClock.elapsed() / 90.0, 18.0);
    const QRectF visible = m_view->mapToScene(m_view->viewport()->rect()).boundingRect();
    for (int i = 0; i < m_edges.size(); ++i) {
        auto *path = static_cast<ResourceLinkItem *>(m_paths[i]);
        if (path->motionEnabled() && path->isVisible()
            && path->sceneBoundingRect().intersects(visible))
            path->setPhase(phase);
    }
}

void ResourceCanvas::setDetailsLabel(const QString &label)
{
    m_detailsTitle->setText(label);
    m_detailsButton->setText(label);
    m_details->setAccessibleName(label);
}

void ResourceCanvas::setCompactDetails(bool compact, int minimumHeight)
{
    m_compactDetails = compact;
    m_compactDetailsMinimumHeight = minimumHeight;
    if (!compact) {
        m_details->setMinimumSize(0, 0);
        m_details->setMaximumSize(QWIDGETSIZE_MAX, QWIDGETSIZE_MAX);
    }
    arrange();
}

bool ResourceCanvas::focusResource(const QString &id)
{
    auto *node = m_nodes.value(id, nullptr);
    if (!node)
        return false;
    if (auto *filter = m_kindFilters.value(node->data(3).toString(), nullptr))
        filter->setChecked(true);
    if (node->data(4).toBool() && m_inactiveFilter)
        m_inactiveFilter->setChecked(true);
    if (!m_filter.isEmpty() && !node->data(1).toString().contains(m_filter, Qt::CaseInsensitive))
        m_search->clear();
    if (!node->isSelected()) {
        m_view->scene()->clearSelection();
        node->setSelected(true);
    }
    keepSelectionVisible(node);
    m_userAdjusted = true;
    return true;
}

void ResourceCanvas::focusAccessGroup(const QString &name)
{
    m_selectedResource.clear();
    m_view->scene()->clearSelection();
    showDetails();
    updateEdges();
    auto *outline = m_accessGroups.value(name, nullptr);
    if (outline && outline->isVisible())
        keepSelectionVisible(outline);
}

void ResourceCanvas::keepSelectionVisible(QGraphicsItem *node)
{
    if (deferViewportUpdateDuringDrag())
        return;

    const QRect available = graphViewport();
    const QRect selected = m_view->mapFromScene(node->sceneBoundingRect()).boundingRect();
    if (!available.contains(selected))
        centerGraph(node->sceneBoundingRect().center(), available);
}

bool ResourceCanvas::moveSelection(const QPoint &direction)
{
    const auto *selected = m_nodes.value(m_selectedResource);
    const bool haveVisibleSelection = selected && selected->isVisible();
    const QPointF origin = haveVisibleSelection ? selected->sceneBoundingRect().center() : QPointF();
    QGraphicsItem *next = nullptr;
    qreal minDistance = std::numeric_limits<qreal>::infinity();
    for (auto *node : m_nodes) {
        if (!node->isVisible() || node == selected)
            continue;

        const QPointF delta = node->sceneBoundingRect().center() - origin;
        const qreal forward = QPointF::dotProduct(delta, direction);
        if (haveVisibleSelection && forward <= 0)
            continue;

        const qreal across = delta.x() * direction.y() - delta.y() * direction.x();
        const qreal distance = haveVisibleSelection ? forward + 2 * qAbs(across) : std::hypot(delta.x(), delta.y());
        if (distance < minDistance) {
            next = node;
            minDistance = distance;
        }
    }

    if (next)
        return focusResource(next->data(0).toString());
    return haveVisibleSelection;
}

void ResourceCanvas::showDetails()
{
    m_details->show();
    arrange();
    m_details->raise();
}

void ResourceCanvas::openDetailsFrom(QWidget *opener)
{
    m_detailsOpener = opener;
    showDetails();
    m_closeDetails->setFocus(Qt::OtherFocusReason);
}

void ResourceCanvas::closeDetails()
{
    QWidget *opener = std::exchange(m_detailsOpener, nullptr);
    m_details->hide();
    arrange();
    if (!opener || !opener->isVisible() || !opener->isEnabled())
        opener = m_detailsButton;
    opener->setFocus(Qt::OtherFocusReason);
}

void ResourceCanvas::updateAccessibleSelection()
{
    const auto *node = m_nodes.value(m_selectedResource);
    const QString instructions = tr("Use the arrow keys to select a resource, then press Enter to open its details.");
    const QString selection = node && node->isVisible() ? node->toolTip().simplified() : QString();
    const QString description = selection.isEmpty() ? instructions : tr("%1. %2").arg(selection, instructions);
    if (description == m_view->accessibleDescription())
        return;

    m_view->setAccessibleDescription(description);
#if QT_VERSION >= QT_VERSION_CHECK(6, 8, 0)
    if (!selection.isEmpty() && m_view->hasFocus() && QAccessible::isActive()) {
        QAccessibleAnnouncementEvent announcement(m_view, selection);
        QAccessible::updateAccessibility(&announcement);
    }
#endif
}

void ResourceCanvas::fitGraph()
{
    m_userAdjusted = true;
    presentGraph(true);
}

QRectF ResourceCanvas::graphBounds() const
{
    QRectF bounds;
    for (auto *node : m_nodes) {
        if (node->isVisible())
            bounds = bounds.united(node->sceneBoundingRect());
    }
    for (auto *group : m_accessGroups) {
        if (group->isVisible())
            bounds = bounds.united(group->sceneBoundingRect());
    }
    return bounds;
}

QRect ResourceCanvas::graphViewport() const
{
    const QRect viewport = m_view->viewport()->rect();
    QRect available = viewport.adjusted(viewportInset, viewportInset, -viewportInset, -viewportInset);
    if (available.isEmpty())
        return viewport;

    const auto inViewport = [this](const QWidget *overlay) {
        return QRect(m_view->viewport()->mapFrom(this, overlay->pos()), overlay->size());
    };
    int top = inViewport(m_heading).bottom();
    if (!m_filters->isHidden())
        top = qMax(top, inViewport(m_filters).bottom());
    int bottom = inViewport(m_controls).top();
    if (!m_notice->isHidden())
        bottom = qMin(bottom, inViewport(m_notice).top());
    // In a short viewport the overlay positions may leave less than one card
    // between them. The graph can still be panned across the full viewport.
    if (bottom - top > cardHeight + 16) {
        available.setTop(top + 8);
        available.setBottom(bottom - 8);
    }

    if (!m_details->isHidden()) {
        const auto panel = inViewport(m_details);
        if (panel.intersects(available)) {
            const int leftSpace = panel.left() - available.left() - 8;
            const int rightSpace = available.right() - panel.right() - 8;
            if (leftSpace >= rightSpace && leftSpace >= cardWidth)
                available.setRight(panel.left() - 8);
            else if (rightSpace >= cardWidth)
                available.setLeft(panel.right() + 8);
        }
    }
    return available;
}

void ResourceCanvas::centerGraph(const QPointF &point, const QRect &available)
{
    const QRect viewport = m_view->viewport()->rect();
    const QPointF offset = (viewport.center() - available.center()) / m_view->transform().m11();
    const QPointF target = point + offset;
    const QSizeF visible = QSizeF(viewport.size()) / m_view->transform().m11();
    const QRectF required(target - QPointF(visible.width() / 2, visible.height() / 2), visible);
    m_view->setSceneRect(m_view->scene()->sceneRect().united(required));
    m_view->centerOn(target);
}

void ResourceCanvas::presentGraph(bool fitAll)
{
    if (!isVisible())
        return;

    const QRect available = graphViewport();
    if (available.isEmpty())
        return;

    const QRectF bounds = graphBounds();
    if (bounds.isEmpty()) {
        m_view->resetTransform();
        centerGraph(QPointF(), available);
        m_fitted = false;
        return;
    }

    const qreal widthScale = qMin(1.0, available.width() / bounds.width());
    const qreal heightScale = available.height() / bounds.height();
    // Initial or automatic reflow starts at a readable scale, with room to
    // pan through long inventories. Fit graph remains a full overview.
    qreal zoom = qMin(widthScale, heightScale);
    if (!fitAll)
        zoom = qMin(widthScale, qMax(minimumReadableZoom, zoom));
    m_view->setTransform(QTransform::fromScale(zoom, zoom));
    QPointF center = bounds.center();
    if (!fitAll && bounds.height() * zoom > available.height())
        center.setY(bounds.top() + available.height() / (2 * zoom));
    centerGraph(center, available);
    m_fitted = true;
}

bool ResourceCanvas::deferViewportUpdateDuringDrag()
{
    auto *card = dynamic_cast<ResourceCard *>(m_view->scene()->mouseGrabberItem());
    if (!card)
        return false;

    // Scrolling replays the last mouse move. Moving a grabbed card in that
    // replay updates its edges and can recursively scroll the view again.
    if (!card->afterUngrab)
        card->afterUngrab = [this]() { updateGraphViewport(true); };

    return true;
}

void ResourceCanvas::updateGraphViewport(bool refreshEdges)
{
    if (deferViewportUpdateDuringDrag())
        return;

    const QRect available = graphViewport();
    const bool viewportChanged = available != m_layoutViewport;
    if (!viewportChanged && !refreshEdges)
        return;

    m_layoutViewport = available;
    const bool moved = viewportChanged && reflowGraph();
    if (moved || refreshEdges)
        updateEdges();

    if (!m_userAdjusted)
        presentGraph(false);
    else if (isVisible()) {
        if (auto *selected = m_nodes.value(m_selectedResource); selected && selected->isVisible())
            keepSelectionVisible(selected);
    }
}

bool ResourceCanvas::eventFilter(QObject *watched, QEvent *event)
{
    if (watched == m_details) {
        if (event->type() == QEvent::LayoutRequest && m_compactDetails)
            arrange();
        if (event->type() == QEvent::Hide || event->type() == QEvent::Show)
            QMetaObject::invokeMethod(this, &ResourceCanvas::arrange, Qt::QueuedConnection);
    }
    if (watched == m_view && event->type() == QEvent::KeyPress) {
        const auto *key = static_cast<QKeyEvent *>(event);
        if (key->modifiers() == Qt::NoModifier) {
            switch (key->key()) {
            case Qt::Key_Left: return moveSelection(QPoint(-1, 0));
            case Qt::Key_Right: return moveSelection(QPoint(1, 0));
            case Qt::Key_Up: return moveSelection(QPoint(0, -1));
            case Qt::Key_Down: return moveSelection(QPoint(0, 1));
            case Qt::Key_Enter:
            case Qt::Key_Return:
                openDetailsFrom(m_view);
                return true;
            default: break;
            }
        }
    }
    if (watched == m_view->viewport()
        && (event->type() == QEvent::MouseButtonPress || event->type() == QEvent::Wheel))
        m_userAdjusted = true;
    if (watched == window() && event->type() == QEvent::WindowStateChange)
        updateAnimationState();
    return QWidget::eventFilter(watched, event);
}

void ResourceCanvas::resizeEvent(QResizeEvent *event)
{
    QWidget::resizeEvent(event);
    arrange();
}

void ResourceCanvas::showEvent(QShowEvent *event)
{
    QWidget::showEvent(event);
    window()->installEventFilter(this);
    updateAnimationState();
    arrange();
    if (!m_fitted && !m_userAdjusted)
        presentGraph(false);
}

void ResourceCanvas::hideEvent(QHideEvent *event)
{
    m_animationTimer->stop();
    QWidget::hideEvent(event);
}

void ResourceCanvas::arrange()
{
    m_view->setGeometry(rect());
    const bool compact = m_responsiveControls && width() < dockpipe::ui::compactWidth;
    if (compact != m_controlsCompact) {
        m_controlsCompact = compact;
        arrangeControls(compact);
        const int minimumSize = compact ? dockpipe::ui::touchTarget : 0;
        const QString buttonStyle = compact
            ? QStringLiteral("min-height: %1px;").arg(minimumSize) : QString();
        m_closeDetails->setStyleSheet(buttonStyle);
        m_closeDetails->setMinimumSize(minimumSize, minimumSize);
        m_detailsTitle->setWordWrap(compact);
        m_details->setInteractionEnabled(!compact);
        if (!compact && !m_compactDetails) {
            m_details->setMinimumSize(0, 0);
            m_details->setMaximumSize(QWIDGETSIZE_MAX, QWIDGETSIZE_MAX);
        }
        for (auto *button : m_filters->findChildren<QPushButton *>()) {
            button->setStyleSheet(buttonStyle);
            button->setMinimumHeight(minimumSize);
        }
        if (m_detailsScroll) {
            m_detailsScroll->setHorizontalScrollBarPolicy(compact ? Qt::ScrollBarAlwaysOff : Qt::ScrollBarAsNeeded);
        }
    }
    m_heading->adjustSize();
    m_heading->move(16, 16);
    m_filters->adjustSize();
    m_filters->move(qMax(16, width() - m_filters->width() - 16), 16);
    if (compact) {
        constexpr int inset = 12;
        const int controlsWidth = qMax(0, width() - 2 * inset);
        const int controlsHeight = m_controls->sizeHint().height();
        const int controlsTop = height() - controlsHeight - inset;
        const int headingWidth = qMin(controlsWidth, m_heading->width());
        const int headingHeight = m_heading->layout()->totalHeightForWidth(headingWidth);
        m_heading->setGeometry(inset, inset, headingWidth, qMax(m_heading->height(), headingHeight));
        m_filters->setGeometry(inset, m_heading->geometry().bottom() + 5, controlsWidth, m_filters->sizeHint().height());
        m_controls->setGeometry(inset, controlsTop, controlsWidth, controlsHeight);
        m_notice->setGeometry(inset, controlsTop - 80, controlsWidth, 80);

        const auto panel = rect().adjusted(inset, inset, -inset, -inset);
        if (!panel.isEmpty()) {
            m_details->setFixedSize(panel.size());
            m_details->move(panel.topLeft());
        }
        updateGraphViewport();
        return;
    }

    m_controls->adjustSize();
    m_controls->move(qMax(16, width() - m_controls->width() - 16), height() - m_controls->height() - 16);
    m_notice->setGeometry(16, height() - 150, qMax(200, qMin(700, width() - 32)), 80);
    if (m_compactDetails) {
        const int panelWidth = qMin(520, qMax(280, width() - 32));
        int contentHeight = m_details->layout()->totalHeightForWidth(panelWidth);
        if (contentHeight < 0)
            contentHeight = m_details->sizeHint().height();
        const int panelHeight = qMin(qMax(m_compactDetailsMinimumHeight, contentHeight), qMax(180, height() - 120));
        const QSize panelSize(panelWidth, panelHeight);
        if (m_details->size() != panelSize || m_details->maximumSize() != panelSize)
            m_details->setFixedSize(panelSize);
        m_details->placeDefault(QRect(qMax(16, width() - panelWidth - 16), 80, panelWidth, panelHeight));
    } else {
        m_details->placeDefault(QRect(qMax(16, width() - 760), 100, 730, qMax(300, height() - 180)));
    }
    updateGraphViewport();
}
