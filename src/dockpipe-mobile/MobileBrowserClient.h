#pragma once

#include <QFutureWatcher>
#include <QObject>
#include <QTimer>
#include <QUrl>
#include <QVariantMap>
#include <QtQml/qqmlregistration.h>

class MobileBrowserClient : public QObject {
    Q_OBJECT
    QML_ELEMENT
    Q_PROPERTY(bool busy READ busy NOTIFY busyChanged)
    Q_PROPERTY(bool interactiveAvailable READ interactiveAvailable CONSTANT)

public:
    explicit MobileBrowserClient(QObject *parent = nullptr);
    ~MobileBrowserClient() override;

    bool busy() const { return m_busy; }
    bool interactiveAvailable() const;

    Q_INVOKABLE void request(const QVariantMap &intent);
    Q_INVOKABLE void cancel();
    Q_INVOKABLE void closeRendered();

signals:
    void busyChanged();
    void completed(const QVariantMap &result);
    void routeNotice(const QString &message);

private:
    void showInteractiveRoute(unsigned long long request, const QVariantMap &route);
    void closeInteractiveRoute();

    bool m_busy = false;
    unsigned long long m_request = 0;
    unsigned long long m_route = 0;
    QUrl m_interactiveAddress;
    QTimer m_routeCheck;
    QFutureWatcher<QVariantMap> m_operation;
};
