#pragma once

#include <QFutureWatcher>
#include <QObject>
#include <QStringDecoder>
#include <QVariantMap>
#include <QtQml/qqmlregistration.h>

class ResourceViewClient : public QObject {
    Q_OBJECT
    QML_ELEMENT
    Q_PROPERTY(bool busy READ busy NOTIFY changed)
    Q_PROPERTY(QVariantMap result READ result NOTIFY changed)

public:
    explicit ResourceViewClient(QObject *parent = nullptr);

    bool busy() const { return m_busy; }
    QVariantMap result() const { return m_result; }

    Q_INVOKABLE void request(const QVariantMap &intent);
    Q_INVOKABLE void requestTerminal(const QVariantMap &intent);
    Q_INVOKABLE void requestApp(const QVariantMap &intent);
    Q_INVOKABLE bool alertsSupported() const;
    Q_INVOKABLE void enableAlerts();
    Q_INVOKABLE QString takeAlert();
    Q_INVOKABLE bool registerAlerts();
    Q_INVOKABLE void requestWorkflow(const QVariantMap &intent);
    Q_INVOKABLE void reset();
    Q_INVOKABLE bool presentHostedReview();
    Q_INVOKABLE bool openHostedReviewVerification();
    Q_INVOKABLE void dismissHostedReviewPresentation();

signals:
    void changed();
    void completed();

private:
    using RequestFunction = char *(*)(char *, int);
    void start(const QVariantMap &intent, RequestFunction invoke);
    QString terminalText(const QByteArray &bytes);

    bool m_busy = false;
    quint64 m_generation = 0;
    quint64 m_requestedGeneration = 0;
    QVariantMap m_result;
    QString m_terminalOwner;
    QStringDecoder m_terminalDecoder{QStringDecoder::Utf8};
    enum class Escape { None, Prefix, Intermediate, Sequence, String, StringEnd };
    Escape m_escape = Escape::None;
    bool m_terminalStringIsOsc = false;
    QFutureWatcher<QVariantMap> m_operation;
};
