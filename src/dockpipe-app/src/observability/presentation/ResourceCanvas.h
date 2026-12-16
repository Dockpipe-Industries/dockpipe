#pragma once

#include <QGraphicsView>
#include <QElapsedTimer>
#include <QMap>
#include <QJsonObject>
#include <QVector>
#include <QWidget>

class CanvasPanel;
class QLabel;
class QFrame;
class QPushButton;
class QGridLayout;
class QLineEdit;
class QScrollArea;
class QTimer;

enum class ResourceStatus { Neutral, Running, Inactive, Warning, Error };

struct ResourceNode {
    QString id;
    QString kind;
    QString title;
    QString detail;
    QString state;
    int column = 0;
    ResourceStatus status = ResourceStatus::Neutral;
    bool inactive = false;
    bool motionEligible = true;
    QString accessGroup;
    QString layoutGroup;
};

struct ResourceEdge {
    QString from;
    QString to;
    QString label;
    bool dependency = false;
};

class ResourceCanvas : public QWidget {
    Q_OBJECT
public:
    ResourceCanvas(const QString &identity, const QString &title, const QString &description,
                   QWidget *details, QWidget *parent = nullptr, bool scrollDetails = true);
    ~ResourceCanvas() override;
    void setGraph(const QVector<ResourceNode> &nodes, const QVector<ResourceEdge> &edges,
                  const QString &notice = QString());
    void showDetails();
    void setDetailsLabel(const QString &label);
    void setCompactDetails(bool compact, int minimumHeight = 180);
    void setResponsiveControls(bool responsive);
    bool focusResource(const QString &id);
    void focusAccessGroup(const QString &name);
    void setFilter(const QString &filter);
    void addKindFilter(const QString &kind, const QString &label);
    void addInactiveFilter(const QString &label = QString());
    void addDependencyFilter();
    QJsonObject snapshot() const { return m_snapshot; }

signals:
    void resourceSelected(const QString &id);
    void accessGroupSelected(const QString &name);

protected:
    bool eventFilter(QObject *watched, QEvent *event) override;
    void showEvent(QShowEvent *event) override;
    void hideEvent(QHideEvent *event) override;
    void resizeEvent(QResizeEvent *event) override;

private:
    QPushButton *addFilterButton(const QString &key, const QString &label);
    void updateVisibility();
    void updateAnimationState();
    void advanceAnimation();
    void updateEdges();
    void updateAccessGroups();
    void fitGraph();
    void presentGraph(bool fitAll);
    void centerGraph(const QPointF &point, const QRect &available);
    QRect graphViewport() const;
    QRectF graphBounds() const;
    bool reflowGraph();
    bool deferViewportUpdateDuringDrag();
    void updateGraphViewport(bool refreshEdges = false);
    void updateAccessibleSelection();
    void openDetailsFrom(QWidget *opener);
    void closeDetails();
    void keepSelectionVisible(QGraphicsItem *node);
    bool moveSelection(const QPoint &direction);
    void arrange();
    void arrangeControls(bool compact);
    QGraphicsView *m_view;
    QFrame *m_heading;
    QFrame *m_controls;
    QGridLayout *m_controlsLayout;
    QLineEdit *m_search;
    QPushButton *m_fitButton;
    QPushButton *m_resetButton;
    QLabel *m_notice;
    QLabel *m_detailsTitle;
    QPushButton *m_detailsButton;
    QPushButton *m_closeDetails;
    CanvasPanel *m_details;
    QWidget *m_detailsOpener = nullptr;
    QScrollArea *m_detailsScroll = nullptr;
    bool m_compactDetails = false;
    bool m_responsiveControls = false;
    bool m_controlsCompact = false;
    int m_compactDetailsMinimumHeight = 180;
    QMap<QString, QGraphicsItem *> m_nodes;
    QMap<QString, QGraphicsItem *> m_accessGroups;
    QMap<QString, QPointF> m_manualPositions;
    QString m_selectedResource;
    QRect m_layoutViewport;
    bool m_placingNodes = false;
    QVector<ResourceEdge> m_edges;
    QVector<QGraphicsPathItem *> m_paths;
    QString m_filter;
    QString m_identity;
    QFrame *m_filters;
    QGridLayout *m_filterLayout;
    QMap<QString, QPushButton *> m_kindFilters;
    QPushButton *m_inactiveFilter = nullptr;
    QPushButton *m_dependencyFilter = nullptr;
    QPushButton *m_motionFilter = nullptr;
    QTimer *m_animationTimer;
    QElapsedTimer m_animationClock;
    int m_filterCount = 0;
    bool m_fitted = false;
    bool m_userAdjusted = false;
    QJsonObject m_snapshot;
};
