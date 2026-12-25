#pragma once

#include "SavedNetworkStore.h"

#include <QFutureWatcher>
#include <QJsonObject>
#include <QMap>
#include <QObject>
#include <QSet>
#include <QString>
#include <QStringList>
#include <QVariantList>
#include <QVariantMap>
#include <functional>
#include <QtQml/qqmlregistration.h>

class NetworkClient : public QObject {
    Q_OBJECT
    QML_ELEMENT
    Q_PROPERTY(bool busy READ busy NOTIFY changed)
    Q_PROPERTY(bool pairingScannerAvailable READ pairingScannerAvailable CONSTANT)
    Q_PROPERTY(bool scanningPairingCode READ scanningPairingCode NOTIFY changed)
    Q_PROPERTY(bool signedIn READ signedIn NOTIFY changed)
    Q_PROPERTY(QString networkOrigin READ networkOrigin NOTIFY changed)
    Q_PROPERTY(bool savedNetworksSupported READ savedNetworksSupported CONSTANT)
    Q_PROPERTY(bool currentNetworkSaved READ currentNetworkSaved NOTIFY changed)
    Q_PROPERTY(QStringList savedNetworks READ savedNetworks NOTIFY changed)
    Q_PROPERTY(QStringList pendingNetworks READ pendingNetworks NOTIFY changed)
    Q_PROPERTY(QVariantMap devicePairing READ devicePairing NOTIFY changed)
    Q_PROPERTY(QVariantList revocationWarnings READ revocationWarnings NOTIFY changed)
    Q_PROPERTY(QString message READ message NOTIFY changed)
    Q_PROPERTY(QVariantList environments READ environments NOTIFY changed)
    Q_PROPERTY(bool faceIdApprovalTestAvailable READ faceIdApprovalTestAvailable CONSTANT)
    Q_PROPERTY(QString hostApprovalPlatform READ hostApprovalPlatform NOTIFY changed)
    Q_PROPERTY(bool hostApprovalTestAvailable READ hostApprovalTestAvailable NOTIFY changed)
    Q_PROPERTY(bool faceIdApprovalTestBusy READ faceIdApprovalTestBusy NOTIFY faceIdApprovalTestChanged)
    Q_PROPERTY(QString faceIdApprovalTestMessage READ faceIdApprovalTestMessage NOTIFY faceIdApprovalTestChanged)

public:
    explicit NetworkClient(QObject *parent = nullptr);

    bool busy() const { return m_busy; }
    bool pairingScannerAvailable() const;
    bool scanningPairingCode() const { return m_scanningPairingCode; }
    bool signedIn() const { return m_signedIn; }
    QString networkOrigin() const { return m_networkOrigin; }
    bool savedNetworksSupported() const;
    bool currentNetworkSaved() const { return m_savedNetworks.contains(m_networkOrigin); }
    QStringList savedNetworks() const { return m_savedNetworks; }
    QStringList pendingNetworks() const { return m_pendingNetworks; }
    QVariantMap devicePairing() const { return m_devicePairing; }
    QVariantList revocationWarnings() const;
    QString message() const { return m_message; }
    QVariantList environments() const { return m_environments; }
    bool faceIdApprovalTestAvailable() const;
    QString hostApprovalPlatform() const { return m_hostApprovalPlatform; }
    bool hostApprovalTestAvailable() const { return m_hostApprovalTestAvailable; }
    bool faceIdApprovalTestBusy() const { return m_faceIdApprovalTestBusy; }
    QString faceIdApprovalTestMessage() const { return m_faceIdApprovalTestMessage; }

    Q_INVOKABLE void pastePairingLink();
    Q_INVOKABLE void scanPairingCode();
    Q_INVOKABLE void unlockSavedNetwork(const QString &origin);
    Q_INVOKABLE void removeSavedNetwork(const QString &origin);
    Q_INVOKABLE QString canonicalDeviceOrigin(const QString &origin) const;
    Q_INVOKABLE void startDevicePairing(const QString &origin, const QString &node, const QString &brokerKey);
    Q_INVOKABLE void checkDevicePairing(const QString &origin);
    Q_INVOKABLE void connectPendingDevice(const QString &origin);
    Q_INVOKABLE void removePendingDevice(const QString &origin);
    Q_INVOKABLE void acknowledgeRevocationWarning(const QString &warningId);
    Q_INVOKABLE void retryRevocation(const QString &warningId);
    Q_INVOKABLE void removeUnreadableRevocation(const QString &warningId);
    Q_INVOKABLE void refresh();
    Q_INVOKABLE void signOut();
    Q_INVOKABLE void unlockForAlert();
    Q_INVOKABLE void testFaceIdApproval();

signals:
    void changed();
    void faceIdApprovalTestChanged();
    void deviceSetupReceived(const QString &origin, const QString &node, const QString &brokerKey);

private:
    QString m_alertOrigin;
    void endSession(bool background);
    void clearApprovalTest();
    void loadNetworkLists();
    bool canRetryRevocation(const QString &warningId, const QVariantMap &warning) const;
    void usePendingDevice(const QString &origin, bool activate);
    void connectPairingLink(const QString &link);
    void start(std::function<QJsonObject()> operation);

    bool m_busy = false;
    bool m_lockAfterOperation = false;
    bool m_savedNetworksKnown = false;
    bool m_pendingRevocationsKnown = false;
    bool m_scanningPairingCode = false;
    bool m_signedIn = false;
    QString m_networkOrigin;
    QVariantMap m_revocationWarnings;
    QMap<QString, SavedNetworkStore::PendingRevocation> m_pendingRevocations;
    QSet<QString> m_unreadablePendingRevocations;
    QMap<QString, QString> m_savedEnrollmentFingerprints;
    QStringList m_savedNetworks;
    QStringList m_pendingNetworks;
    QVariantMap m_devicePairing;
    QString m_message;
    QVariantList m_environments;
    QFutureWatcher<QJsonObject> m_operation;
    quint64 m_sessionGeneration = 0;
    quint64 m_approvalSession = 0;
    quint64 m_testGeneration = 0;
    bool m_faceIdApprovalTestBusy = false;
    bool m_hostApprovalTestAvailable = false;
    QString m_hostApprovalPlatform;
    QString m_faceIdApprovalTestMessage;
    QFutureWatcher<QString> m_faceIdApprovalTest;
};
