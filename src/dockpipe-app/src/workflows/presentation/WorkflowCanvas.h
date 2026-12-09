#pragma once

#include <QGraphicsView>
#include <QJsonArray>
#include <QJsonObject>
#include <QMap>

class WorkflowCanvas : public QGraphicsView {
    Q_OBJECT
public:
    explicit WorkflowCanvas(QWidget *parent = nullptr);
    enum class PositionFormat { Authored, LegacySnapshot };

    void setDocument(const QJsonObject &document, int renamedRoot = -1);
    QJsonObject positions() const;
    QJsonObject savedPositions() const;
    void restorePositions(const QJsonObject &positions, PositionFormat format = PositionFormat::Authored);
    void setLayoutWidth(int width);
    void resetLayout();
    void fitDocument();
    void zoomBy(qreal factor);
    QJsonArray selectedPath() const;
    void selectPath(const QJsonArray &path);

signals:
    void zoomChanged(int percent);
    void nodeSelected(const QJsonArray &path);

protected:
    void drawBackground(QPainter *painter, const QRectF &rect) override;
    void drawForeground(QPainter *painter, const QRectF &rect) override;
    void wheelEvent(QWheelEvent *event) override;
    void resizeEvent(QResizeEvent *event) override;
    void changeEvent(QEvent *event) override;

private:
    void arrangeSteps();
    void showStart();
    void updateConnections();
    void refreshTheme();
    QVector<QGraphicsItem *> m_roots;
    QJsonArray m_steps;
    QMap<QString, QPointF> m_manualPositions;
    int m_layoutWidth = -1;
    bool m_arranging = false;
    QVector<QGraphicsPathItem *> m_connections;
};
