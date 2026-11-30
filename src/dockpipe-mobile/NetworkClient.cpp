#include "NetworkClient.h"
#include "SavedNetworkStore.h"
#include "dockpipe_mobile_transport.h"

#include <QByteArray>
#include <QClipboard>
#include <QGuiApplication>
#include <QJsonArray>
#include <QJsonDocument>
#include <QPointer>
#include <QSettings>
#include <QUrl>
#include <QUrlQuery>
#include <QtConcurrentRun>
#include <utility>

#ifdef Q_OS_IOS
void scanDockpipePairingCode(std::function<void(QString, QString)> completion);
#endif

#ifdef DOCKPIPE_MOBILE_APPROVAL_TEST
QString runFaceIdApprovalTest(const QString &hostPlatform, quint64 session);
#endif

namespace {
QJsonObject readResult(char *result)
{
    const QJsonDocument document = QJsonDocument::fromJson(QByteArray(result));
    DockpipeMobileFree(result);
    return document.object();
}

const QString revocationWarningsKey = QStringLiteral("pairing/unconfirmedRevocations");
const QString revocationHashesKey = QStringLiteral("pairing/unconfirmedRevocationHashes");

QJsonObject finishEnrollment(QJsonObject result, const QString &origin, const QString &saveError)
{
    if (saveError.isEmpty()) {
        const QString cleanupError = SavedNetworkStore::remove(origin, SavedNetworkStore::Record::PendingDevice);
        if (!cleanupError.isEmpty())
            result.insert(QStringLiteral("message"), cleanupError);

        return result;
    }

    result = readResult(DockpipeMobileSignOut());
    QString message = saveError;
    const QString signOutError = result.value(QStringLiteral("message")).toString();
    if (!signOutError.isEmpty()) {
        message += QLatin1Char(' ') + signOutError;
        result.insert(QStringLiteral("unconfirmedRevocationOrigin"), origin);
    }

    result.insert(QStringLiteral("message"), message);
    return result;
}
}

NetworkClient::NetworkClient(QObject *parent) : QObject(parent)
{
    loadNetworkLists();

    connect(&m_operation, &QFutureWatcher<QJsonObject>::finished, this, [this] {
        const QJsonObject view = m_operation.result();
        const bool signedIn = view.value("signedIn").toBool();
        const QString origin = view.value("networkOrigin").toString();
        if (m_signedIn != signedIn || m_networkOrigin != origin)
            clearApprovalTest();

        m_signedIn = signedIn;
        m_networkOrigin = origin;
        m_hostApprovalTestAvailable = view.value("hostApprovalTest").toBool();
        m_hostApprovalPlatform = view.value("hostApprovalPlatform").toString();
        m_approvalSession = view.value("approvalSession").toString().toULongLong();
        m_message = view.value("message").toString();
        const auto unconfirmedOrigin = view.value(QStringLiteral("unconfirmedRevocationOrigin")).toString();
        const auto confirmedOrigin = view.value(QStringLiteral("confirmedRevocationOrigin")).toString();
        if (!unconfirmedOrigin.isEmpty() || !confirmedOrigin.isEmpty()) {
            QSettings settings;
            auto origins = settings.value(revocationWarningsKey).toStringList();
            auto hashes = settings.value(revocationHashesKey).toMap();
            if (!unconfirmedOrigin.isEmpty()) {
                if (!origins.contains(unconfirmedOrigin))
                    origins.append(unconfirmedOrigin);
                const auto hash = view.value(QStringLiteral("unconfirmedRevocationHash")).toString();
                if (!hash.isEmpty())
                    hashes.insert(unconfirmedOrigin, hash);
            } else if (hashes.value(confirmedOrigin).toString()
                       == view.value(QStringLiteral("confirmedRevocationHash")).toString()) {
                origins.removeAll(confirmedOrigin);
                hashes.remove(confirmedOrigin);
            }

            settings.setValue(revocationWarningsKey, origins);
            settings.setValue(revocationHashesKey, hashes);
            settings.sync();
            if (settings.status() != QSettings::NoError)
                m_message += QLatin1Char(' ') + tr("Could not save the revocation warning on this device.");
        }
        m_devicePairing = view.value("devicePairing").toObject().toVariantMap();
        loadNetworkLists();

        m_environments = view.value("environments").toArray().toVariantList();
        m_busy = false;

        const bool lock = std::exchange(m_lockAfterOperation, false) && m_signedIn
            && (!m_savedNetworksKnown || currentNetworkSaved());
        if (lock) {
            signOut();
            return;
        }

        emit changed();
    });

    if (savedNetworksSupported()) {
        auto *application = qobject_cast<QGuiApplication *>(QGuiApplication::instance());
        connect(application, &QGuiApplication::applicationStateChanged, this, [this](Qt::ApplicationState state) {
            if (state != Qt::ApplicationHidden && state != Qt::ApplicationSuspended)
                return;

            if (m_busy) {
                m_lockAfterOperation = true;
            } else if (m_signedIn) {
                if (!currentNetworkSaved())
                    loadNetworkLists();
                if (!m_savedNetworksKnown || currentNetworkSaved())
                    signOut();
            }
        });
    }

    connect(&m_faceIdApprovalTest, &QFutureWatcher<QString>::finished, this, [this] {
        if (m_testGeneration == m_sessionGeneration)
            m_faceIdApprovalTestMessage = m_faceIdApprovalTest.result();
        m_faceIdApprovalTestBusy = false;
        emit faceIdApprovalTestChanged();
    });
}

void NetworkClient::acknowledgeRevocationWarning(const QString &origin)
{
    if (m_busy)
        return;

    QSettings settings;
    auto origins = settings.value(revocationWarningsKey).toStringList();
    if (!origins.removeAll(origin))
        return;

    settings.setValue(revocationWarningsKey, origins);
    auto hashes = settings.value(revocationHashesKey).toMap();
    hashes.remove(origin);
    settings.setValue(revocationHashesKey, hashes);
    settings.sync();
    loadNetworkLists();
    emit changed();
}

QStringList NetworkClient::revocationRetryOrigins() const
{
    QStringList origins;
    for (const auto &origin : m_revocationWarnings) {
        if (m_savedNetworks.contains(origin) && m_revocationHashes.contains(origin))
            origins.append(origin);
    }
    return origins;
}

void NetworkClient::retryRevocation(const QString &origin)
{
    if (m_busy || m_signedIn || m_scanningPairingCode || !revocationRetryOrigins().contains(origin))
        return;

    const QString hash = m_revocationHashes.value(origin).toString();
    start([origin, hash]() {
        QString error;
        QByteArray enrollment = SavedNetworkStore::unlock(origin, error);
        if (enrollment.isEmpty())
            return QJsonObject{{QStringLiteral("message"), error}};

        QByteArray address = origin.toUtf8();
        QByteArray digest = hash.toLatin1();
        auto result = readResult(DockpipeMobileRetryRevocation(
            address.data(), enrollment.data(), int(enrollment.size()), digest.data()));
        enrollment.fill('\0');
        const auto message = result.value(QStringLiteral("message"));
        if (message.isString() && message.toString().isEmpty()) {
            result.insert(QStringLiteral("confirmedRevocationOrigin"), origin);
            result.insert(QStringLiteral("confirmedRevocationHash"), hash);
        }
        return result;
    });
}

void NetworkClient::loadNetworkLists()
{
    const QSettings settings;
    m_revocationWarnings = settings.value(revocationWarningsKey).toStringList();
    m_revocationHashes = settings.value(revocationHashesKey).toMap();
    QString error;
    const auto saved = SavedNetworkStore::networks(error);
    m_savedNetworksKnown = error.isEmpty();
    if (m_savedNetworksKnown)
        m_savedNetworks = saved;
    else if (m_message.isEmpty())
        m_message = error;

    error.clear();
    auto pending = SavedNetworkStore::networks(error, SavedNetworkStore::Record::PendingDevice);
    if (error.isEmpty())
        m_pendingNetworks = pending;
    else if (m_message.isEmpty())
        m_message = error;
}

void NetworkClient::start(std::function<QJsonObject()> operation)
{
    if (m_busy)
        return;

    m_busy = true;
    m_message.clear();
    m_environments.clear();
    emit changed();
    m_operation.setFuture(QtConcurrent::run(std::move(operation)));
}

void NetworkClient::connectPairingLink(const QString &link)
{
    if (m_busy || m_signedIn)
        return;

    if (link.startsWith(QStringLiteral("dockpipe://pair?")) && link.size() <= 4096) {
        const QUrl address(link, QUrl::StrictMode);
        const QUrlQuery query(address);
        const QString origin = query.queryItemValue(QStringLiteral("origin"), QUrl::FullyDecoded);
        const QString node = query.queryItemValue(QStringLiteral("node"), QUrl::FullyDecoded);
        const QString brokerKey = query.queryItemValue(QStringLiteral("key"), QUrl::FullyDecoded);
        const int fields = node.isEmpty() ? 2 : 3;

        if (savedNetworksSupported() && address.isValid() && !address.hasFragment()
            && query.queryItems().size() == fields && !origin.isEmpty() && !brokerKey.isEmpty()
            && origin.size() <= 250 && node.size() <= 64 && brokerKey.size() <= 128) {
            m_message.clear();
            emit changed();
            emit deviceSetupReceived(origin, node, brokerKey);
        } else {
            m_message = tr("Could not open this setup link. Ask your network owner to check it.");
            emit changed();
        }

        return;
    }

    if (!link.startsWith(QStringLiteral("dockpipe://pair-test?")) || link.size() > 4096) {
        m_message = tr("Copy a Dockpipe pairing link or ask your network admin for a new one.");
        emit changed();
        return;
    }

    const bool remember = savedNetworksSupported();
    QString origin = QUrlQuery(QUrl(link)).queryItemValue(QStringLiteral("origin"), QUrl::FullyDecoded);
    const auto previewOrigin = QUrl(origin, QUrl::StrictMode);
    if (previewOrigin.isValid() && previewOrigin.path() == QStringLiteral("/") &&
        !previewOrigin.hasQuery() && !previewOrigin.hasFragment())
        origin.chop(1);

    if (remember && m_savedNetworks.contains(origin)) {
        m_message = tr("This network is already saved. Unlock it from the list.");
        emit changed();
        return;
    }
    if (remember && m_pendingNetworks.contains(origin)) {
        m_message = tr("This network has pending setup. Review or remove it before pairing again.");
        emit changed();
        return;
    }

    start([secret = link.toUtf8(), remember]() mutable {
        if (!remember) {
            const auto result = readResult(DockpipeMobileConnect(secret.data(), int(secret.size())));
            secret.fill('\0');
            return result;
        }

        const QString availabilityError = SavedNetworkStore::availabilityError();
        if (!availabilityError.isEmpty()) {
            secret.fill('\0');
            return QJsonObject{{QStringLiteral("message"), availabilityError}};
        }

        char *enrollment = nullptr;
        int enrollmentSize = 0;
        auto result = readResult(DockpipeMobilePair(secret.data(), int(secret.size()), &enrollment, &enrollmentSize));
        secret.fill('\0');

        if (enrollmentSize > 0) {
            const auto origin = result.value("networkOrigin").toString();
            const QString error = SavedNetworkStore::save(origin, enrollment, enrollmentSize);
            DockpipeMobileFreeEnrollment(enrollment, enrollmentSize);
            const QString saveError = error.isEmpty() ? QString{}
                : tr("%1 Request a fresh pairing code and pair again.").arg(error);
            result = finishEnrollment(result, origin, saveError);
        }

        return result;
    });
}

bool NetworkClient::savedNetworksSupported() const
{
    return SavedNetworkStore::supported();
}

void NetworkClient::unlockSavedNetwork(const QString &origin)
{
    if (m_busy || m_signedIn || m_scanningPairingCode || !m_savedNetworks.contains(origin))
        return;

    start([origin]() {
        QString error;
        QByteArray enrollment = SavedNetworkStore::unlock(origin, error);
        if (enrollment.isEmpty())
            return QJsonObject{{QStringLiteral("message"), error}};

        QByteArray address = origin.toUtf8();
        const auto result = readResult(DockpipeMobileUnlock(address.data(), enrollment.data(), int(enrollment.size())));
        enrollment.fill('\0');
        return result;
    });
}

void NetworkClient::removeSavedNetwork(const QString &origin)
{
    if (m_busy || m_signedIn || m_scanningPairingCode || !m_savedNetworks.contains(origin))
        return;

    start([origin]() {
        const auto error = SavedNetworkStore::remove(origin, SavedNetworkStore::Record::PendingDevice);
        if (!error.isEmpty())
            return QJsonObject{{QStringLiteral("message"), error}};

        return QJsonObject{{QStringLiteral("message"), SavedNetworkStore::remove(origin)}};
    });
}

void NetworkClient::startDevicePairing(const QString &origin, const QString &node, const QString &brokerKey)
{
    if (!savedNetworksSupported() || m_busy || m_signedIn || m_scanningPairingCode)
        return;

    const QString address = origin.trimmed();
    if (m_savedNetworks.contains(address) || m_pendingNetworks.contains(address)) {
        m_devicePairing.clear();
        m_message = tr("Open this network from Saved networks or Pending networks.");
        emit changed();
        return;
    }

    m_devicePairing.clear();
    start([address, name = node.trimmed(), key = brokerKey.trimmed()]() {
        const QString availability = SavedNetworkStore::availabilityError();
        if (!availability.isEmpty())
            return QJsonObject{{QStringLiteral("message"), availability}};

        QByteArray endpoint = address.toUtf8();
        QByteArray node = name.toUtf8();
        QByteArray brokerKey = key.toUtf8();
        char *pending = nullptr;
        int size = 0;
        auto result = readResult(DockpipeMobileNewDevice(endpoint.data(), node.data(), brokerKey.data(), &pending, &size));
        if (size <= 0)
            return result;

        const QString error = SavedNetworkStore::save(address, pending, size, SavedNetworkStore::Record::PendingDevice);
        if (error.isEmpty())
            result = readResult(DockpipeMobileRequestDevicePairing(endpoint.data(), pending, size));
        else
            result.insert(QStringLiteral("message"), error);

        DockpipeMobileFreeEnrollment(pending, size);
        return result;
    });
}

void NetworkClient::checkDevicePairing(const QString &origin)
{
    usePendingDevice(origin, false);
}

void NetworkClient::connectPendingDevice(const QString &origin)
{
    usePendingDevice(origin, true);
}

void NetworkClient::usePendingDevice(const QString &origin, bool activate)
{
    if (m_busy || m_signedIn || m_scanningPairingCode || !m_pendingNetworks.contains(origin))
        return;

    if (m_savedNetworks.contains(origin)) {
        m_devicePairing.clear();
        m_message = tr("This network is already saved. Remove the unfinished pairing from Pending networks.");
        emit changed();
        return;
    }

    m_devicePairing.clear();
    start([origin, activate]() {
        QString error;
        QByteArray pending = SavedNetworkStore::unlock(origin, error, SavedNetworkStore::Record::PendingDevice);
        if (pending.isEmpty())
            return QJsonObject{{QStringLiteral("message"), error}};

        QByteArray endpoint = origin.toUtf8();
        if (!activate) {
            const auto result = readResult(DockpipeMobileRequestDevicePairing(endpoint.data(), pending.data(), int(pending.size())));
            pending.fill('\0');
            return result;
        }

        char *credential = nullptr;
        int size = 0;
        auto result = readResult(DockpipeMobileActivateDevice(endpoint.data(), pending.data(), int(pending.size()), &credential, &size));
        pending.fill('\0');
        if (size <= 0)
            return result;

        error = SavedNetworkStore::save(origin, credential, size);
        DockpipeMobileFreeEnrollment(credential, size);
        return finishEnrollment(result, origin, error);
    });
}

void NetworkClient::removePendingDevice(const QString &origin)
{
    if (m_busy || m_signedIn || m_scanningPairingCode || !m_pendingNetworks.contains(origin))
        return;

    m_devicePairing.clear();
    start([origin]() {
        return QJsonObject{{QStringLiteral("message"), SavedNetworkStore::remove(origin, SavedNetworkStore::Record::PendingDevice)}};
    });
}

void NetworkClient::pastePairingLink()
{
    connectPairingLink(QGuiApplication::clipboard()->text().trimmed());
}

bool NetworkClient::pairingScannerAvailable() const
{
#ifdef Q_OS_IOS
    return true;
#else
    return false;
#endif
}

void NetworkClient::scanPairingCode()
{
#ifdef Q_OS_IOS
    if (m_busy || m_signedIn || m_scanningPairingCode)
        return;

    m_scanningPairingCode = true;
    m_message.clear();
    emit changed();

    scanDockpipePairingCode([client = QPointer<NetworkClient>(this)](QString payload, QString error) {
        if (!client)
            return;

        client->m_scanningPairingCode = false;
        if (payload.isEmpty()) {
            client->m_message = std::move(error);
            emit client->changed();
            return;
        }

        client->connectPairingLink(payload);
    });
#endif
}

void NetworkClient::refresh()
{
    if (m_signedIn)
        start([] { return readResult(DockpipeMobileRefresh()); });
}

void NetworkClient::signOut()
{
    if (!m_signedIn || m_busy)
        return;

    const QString origin = m_networkOrigin;
    clearApprovalTest();
    m_signedIn = false;
    m_networkOrigin.clear();
    m_hostApprovalTestAvailable = false;
    m_hostApprovalPlatform.clear();
    m_approvalSession = 0;
    start([origin] {
        auto view = readResult(DockpipeMobileSignOut());
        if (!view.value(QStringLiteral("message")).toString().isEmpty())
            view.insert(QStringLiteral("unconfirmedRevocationOrigin"), origin);
        return view;
    });
}

bool NetworkClient::faceIdApprovalTestAvailable() const
{
#ifdef DOCKPIPE_MOBILE_APPROVAL_TEST
    return true;
#else
    return false;
#endif
}

void NetworkClient::clearApprovalTest()
{
    ++m_sessionGeneration;
    m_faceIdApprovalTestMessage.clear();
    emit faceIdApprovalTestChanged();
}

void NetworkClient::testFaceIdApproval()
{
#ifdef DOCKPIPE_MOBILE_APPROVAL_TEST
    if (m_faceIdApprovalTestBusy || m_busy)
        return;

    m_testGeneration = m_sessionGeneration;
    m_faceIdApprovalTestBusy = true;
    m_faceIdApprovalTestMessage.clear();
    emit faceIdApprovalTestChanged();
    m_faceIdApprovalTest.setFuture(QtConcurrent::run(runFaceIdApprovalTest, m_hostApprovalPlatform, m_approvalSession));
#endif
}
