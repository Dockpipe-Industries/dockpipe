#pragma once

#include <QFutureWatcher>
#include <QImage>
#include <QMutex>
#include <QQuickPaintedItem>
#include <QTimer>
#include <QVariant>
#include <QtQmlIntegration/qqmlintegration.h>

class MobileDesktopClient : public QQuickPaintedItem
{
    Q_OBJECT
    QML_ELEMENT
    Q_PROPERTY(bool pageActive READ pageActive WRITE setPageActive NOTIFY pageActiveChanged)
    Q_PROPERTY(QVariantList targets READ targets NOTIFY catalogChanged)
    Q_PROPERTY(bool loadingTargets READ loadingTargets NOTIFY catalogChanged)
    Q_PROPERTY(QString state READ state NOTIFY sessionChanged)
    Q_PROPERTY(QString message READ message NOTIFY sessionChanged)
    Q_PROPERTY(bool frameAvailable READ frameAvailable NOTIFY frameChanged)
    Q_PROPERTY(bool control READ control NOTIFY sessionChanged)

public:
    explicit MobileDesktopClient(QQuickItem *parent = nullptr);
    ~MobileDesktopClient() override;

    bool pageActive() const { return m_pageActive; }
    void setPageActive(bool active);
    QVariantList targets() const { return m_targets; }
    bool loadingTargets() const { return m_loadingTargets; }
    QString state() const { return m_state; }
    QString message() const { return m_message; }
    bool control() const { return m_control; }
    bool frameAvailable() const;

    Q_INVOKABLE void loadTargets();
    Q_INVOKABLE void openDesktop(const QVariantMap &target, bool control);
    Q_INVOKABLE void disconnectDesktop();
    Q_INVOKABLE bool containsFramePoint(qreal x, qreal y) const;
    Q_INVOKABLE void clickAt(qreal x, qreal y, int button);
    Q_INVOKABLE void buttonAt(qreal x, qreal y, bool down);
    Q_INVOKABLE void moveAt(qreal x, qreal y);
    Q_INVOKABLE void scrollAt(qreal x, qreal y, int horizontal, int vertical);
    Q_INVOKABLE bool typeText(const QString &text);
    Q_INVOKABLE bool pressKey(int qtKey, int modifiers = 0);
    Q_INVOKABLE void releaseInput();
    Q_INVOKABLE void transformView(qreal factor, QPointF anchor, QPointF translation);
    Q_INVOKABLE void resetView();

    void paint(QPainter *painter) override;

signals:
    void pageActiveChanged();
    void catalogChanged();
    void sessionChanged();
    void frameChanged();

protected:
    void geometryChange(const QRectF &newGeometry, const QRectF &oldGeometry) override;

private:
    void poll();
    void setStatus(const QVariantMap &reply);
    void clearFrame();
    bool sendInput(const QVariantList &events);
    QRectF frameRect(const QSize &size) const;
    QPointF normalizedPoint(qreal x, qreal y) const;
    void clampPan(const QSize &size);

    QFutureWatcher<QVariantMap> m_catalogRequest;
    QVariantList m_targets;
    QTimer m_poll;
    QString m_state;
    QString m_message;
    quint64 m_handle = 0;
    quint64 m_sequence = 0;
    quint64 m_catalogGeneration = 0;
    quint64 m_requestedGeneration = 0;
    bool m_pageActive = false;
    bool m_loadingTargets = false;
    bool m_refreshPending = false;
    bool m_control = false;
    mutable QMutex m_frameLock;
    QImage m_frame;
    qreal m_zoom = 1;
    QPointF m_pan;
};
