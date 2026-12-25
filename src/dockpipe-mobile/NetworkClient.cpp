#include "NetworkClient.h"
#include "SavedNetworkStore.h"
#include "dockpipe_mobile_transport.h"

#include <QByteArray>
#include <QClipboard>
#include <QCoreApplication>
#include <QGuiApplication>
#include <QJsonArray>
#include <QJsonDocument>
#include <QPointer>
#include <QSettings>
#include <QUrl>
#include <QUrlQuery>
#include <QtConcurrentRun>
#include <algorithm>
#include <utility>

#if defined(Q_OS_IOS) || defined(DOCKPIPE_ANDROID_SCANNER)
void scanDockpipePairingCode(std::function<void(QString, QString)> completion);
#endif

#ifdef DOCKPIPE_MOBILE_APPROVAL_TEST
QString runFaceIdApprovalTest(const QString &hostPlatform, quint64 session);
#endif

namespace {
#ifdef DOCKPIPE_MOBILE_PREVIEW_PAIRING
constexpr int previewRevocationAllowed = 1;
#else
constexpr int previewRevocationAllowed = 0;
#endif

QJsonObject readResult(char *result)
{
    const QJsonDocument document = QJsonDocument::fromJson(QByteArray(result));
    DockpipeMobileFree(result);
    return document.object();
}

const QString revocationRecordsKey = QStringLiteral("pairing/revocationWarnings");
const QString legacyRevocationWarningsKey = QStringLiteral("pairing/unconfirmedRevocations");
const QString legacyRevocationHashesKey = QStringLiteral("pairing/unconfirmedRevocationHashes");

void rememberRevocation(QVariantMap &records, const QString &origin, const QString &fingerprint, const QString &digest)
{
    if (origin.isEmpty())
        return;

    const SavedNetworkStore::PendingRevocation identity{origin, fingerprint, digest};
    records.insert(identity.key(), QVariantMap{
        {QStringLiteral("origin"), origin},
        {QStringLiteral("fingerprint"), fingerprint},
        {QStringLiteral("digest"), digest}
    });
}

SavedNetworkStore::PendingRevocation pendingRevocationIdentity(const QJsonObject &result)
{
    return {
        result.value(QStringLiteral("unconfirmedRevocationOrigin")).toString(),
        result.value(QStringLiteral("unconfirmedEnrollmentFingerprint")).toString(),
        result.value(QStringLiteral("unconfirmedRevocationHash")).toString()
    };
}

void protectPairingRecovery(QJsonObject &result, char *recovery, int size)
{
    if (!recovery)
        return;

    const auto identity = pendingRevocationIdentity(result);
    const QString error = SavedNetworkStore::savePendingRevocation(identity, recovery, size);
    DockpipeMobileFreeEnrollment(recovery, size);
    if (!error.isEmpty()) {
        const auto pairError = result.value(QStringLiteral("message")).toString();
        result.insert(QStringLiteral("message"),
            QCoreApplication::translate("NetworkClient", "%1 %2 Ask the network owner to revoke the device’s access.")
                .arg(pairError, error));
    }
}

QVariantMap readRevocationRecords(const QSettings &settings)
{
    auto records = settings.value(revocationRecordsKey).toMap();
    const auto legacyHashes = settings.value(legacyRevocationHashesKey).toMap();
    const auto legacyOrigins = settings.value(legacyRevocationWarningsKey).toStringList();
    // Legacy origins never established which enrollment issued the session.
    for (const auto &origin : legacyOrigins)
        rememberRevocation(records, origin, {}, legacyHashes.value(origin).toString());
    for (auto entry = legacyHashes.cbegin(); entry != legacyHashes.cend(); ++entry)
        rememberRevocation(records, entry.key(), {}, entry.value().toString());
    return records;
}

bool saveRevocationRecords(QSettings &settings, const QVariantMap &records)
{
    settings.setValue(revocationRecordsKey, records);
    settings.sync();
    if (settings.status() != QSettings::NoError)
        return false;

    settings.remove(legacyRevocationWarningsKey);
    settings.remove(legacyRevocationHashesKey);
    settings.sync();
    return settings.status() == QSettings::NoError;
}

QJsonObject finishEnrollment(QJsonObject result, const QString &origin, char *enrollment, int enrollmentSize)
{
    const QString saveError = SavedNetworkStore::save(origin, enrollment, enrollmentSize);
    if (saveError.isEmpty()) {
        DockpipeMobileFreeEnrollment(enrollment, enrollmentSize);
        const QString cleanupError = SavedNetworkStore::remove(origin, SavedNetworkStore::Record::PendingDevice);
        if (!cleanupError.isEmpty())
            result.insert(QStringLiteral("message"), cleanupError);

        return result;
    }

    const auto generation = result.value(QStringLiteral("pairingGeneration")).toString().toULongLong();
    char *recovery = nullptr;
    int recoverySize = 0;
    result = readResult(DockpipeMobileSignOutWithPairingRecovery(generation, enrollment, enrollmentSize,
        &recovery, &recoverySize));
    DockpipeMobileFreeEnrollment(enrollment, enrollmentSize);

    QString message = saveError;
    const auto signOutError = result.value(QStringLiteral("message")).toString();
    if (!signOutError.isEmpty()) {
        message += QLatin1Char(' ') + signOutError;
        if (pendingRevocationIdentity(result).origin.isEmpty())
            result.insert(QStringLiteral("unconfirmedRevocationOrigin"), origin);
    }

    result.insert(QStringLiteral("message"), message);
    protectPairingRecovery(result, recovery, recoverySize);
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
        const auto confirmedId = view.value(QStringLiteral("confirmedRevocationId")).toString();
        const auto unreadableId = view.value(QStringLiteral("unreadableRevocationId")).toString();
        if (m_pendingRevocations.contains(unreadableId))
            m_unreadablePendingRevocations.insert(unreadableId);
        m_unreadablePendingRevocations.remove(view.value(QStringLiteral("readableRevocationId")).toString());
        m_unreadablePendingRevocations.remove(view.value(QStringLiteral("removedUnreadableRevocationId")).toString());

        if (!unconfirmedOrigin.isEmpty() || !confirmedId.isEmpty()) {
            QSettings settings;
            auto records = readRevocationRecords(settings);
            if (!unconfirmedOrigin.isEmpty()) {
                rememberRevocation(records, unconfirmedOrigin,
                    view.value(QStringLiteral("unconfirmedEnrollmentFingerprint")).toString(),
                    view.value(QStringLiteral("unconfirmedRevocationHash")).toString());
            }
            if (!confirmedId.isEmpty())
                records.remove(confirmedId);

            if (!saveRevocationRecords(settings, records))
                m_message += QLatin1Char(' ') + tr("Could not save the revocation warning on this device.");
        }
        m_devicePairing = view.value("devicePairing").toObject().toVariantMap();
        loadNetworkLists();

        m_environments = view.value("environments").toArray().toVariantList();
        m_busy = false;

        const bool lock = std::exchange(m_lockAfterOperation, false) && m_signedIn
            && (!m_savedNetworksKnown || currentNetworkSaved());
        if (lock) {
            endSession(true);
            return;
        }

        emit changed();
    });

    if (savedNetworksSupported()) {
        auto *application = qobject_cast<QGuiApplication *>(QGuiApplication::instance());
        connect(application, &QGuiApplication::applicationStateChanged, this, [this](Qt::ApplicationState state) {
            if (state == Qt::ApplicationActive && !m_busy && !m_pendingRevocationsKnown) {
                loadNetworkLists();
                emit changed();
            }

            if (state != Qt::ApplicationHidden && state != Qt::ApplicationSuspended)
                return;

            if (m_busy) {
                m_lockAfterOperation = true;
            } else if (m_signedIn) {
                if (!currentNetworkSaved())
                    loadNetworkLists();
                if (!m_savedNetworksKnown || currentNetworkSaved())
                    endSession(true);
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

void NetworkClient::acknowledgeRevocationWarning(const QString &warningId)
{
    if (m_busy || !m_pendingRevocationsKnown || m_pendingRevocations.contains(warningId))
        return;

    QSettings settings;
    auto records = readRevocationRecords(settings);
    if (!records.remove(warningId))
        return;

    if (!saveRevocationRecords(settings, records))
        m_message = tr("Could not dismiss the revocation warning on this device.");
    loadNetworkLists();
    emit changed();
}

bool NetworkClient::canRetryRevocation(const QString &warningId, const QVariantMap &warning) const
{
    if (!m_pendingRevocationsKnown)
        return false;
    if (m_pendingRevocations.contains(warningId))
        return true;

    const QString origin = warning.value(QStringLiteral("origin")).toString();
    const QString fingerprint = warning.value(QStringLiteral("fingerprint")).toString();
    return m_savedNetworksKnown && m_savedNetworks.contains(origin) && !fingerprint.isEmpty()
        && m_savedEnrollmentFingerprints.value(origin) == fingerprint
        && !warning.value(QStringLiteral("digest")).toString().isEmpty();
}

QVariantList NetworkClient::revocationWarnings() const
{
    QVariantList warnings;
    for (auto entry = m_revocationWarnings.cbegin(); entry != m_revocationWarnings.cend(); ++entry) {
        const QVariantMap record = entry.value().toMap();
        warnings.append(QVariantMap{{QStringLiteral("id"), entry.key()},
                                     {QStringLiteral("origin"), record.value(QStringLiteral("origin"))},
                                     {QStringLiteral("retryable"), canRetryRevocation(entry.key(), record)},
                                     {QStringLiteral("removable"), m_pendingRevocationsKnown
                                         && m_pendingRevocations.contains(entry.key())
                                         && m_unreadablePendingRevocations.contains(entry.key())},
                                     {QStringLiteral("dismissible"), m_pendingRevocationsKnown
                                         && !m_pendingRevocations.contains(entry.key())}});
    }
    return warnings;
}

void NetworkClient::retryRevocation(const QString &warningId)
{
    const QVariantMap warning = m_revocationWarnings.value(warningId).toMap();
    if (m_busy || m_signedIn || m_scanningPairingCode || !canRetryRevocation(warningId, warning))
        return;

    const auto pending = m_pendingRevocations.constFind(warningId);
    if (pending != m_pendingRevocations.cend()) {
        start([identity = pending.value(), warningId] {
            auto read = SavedNetworkStore::readPendingRevocation(identity);
            if (read.recovery.isEmpty()) {
                QJsonObject result{{QStringLiteral("message"), read.error}};
                if (read.unreadable)
                    result.insert(QStringLiteral("unreadableRevocationId"), warningId);

                return result;
            }

            QByteArray address = identity.origin.toUtf8();
            QByteArray enrollmentFingerprint = identity.enrollmentFingerprint.toLatin1();
            QByteArray sessionDigest = identity.sessionDigest.toLatin1();
            auto result = readResult(DockpipeMobileRetryPairingRevocation(address.data(), read.recovery.data(),
                int(read.recovery.size()), enrollmentFingerprint.data(), sessionDigest.data(), previewRevocationAllowed));
            read.recovery.fill('\0');
            result.insert(QStringLiteral("readableRevocationId"), warningId);

            const auto reply = result.value(QStringLiteral("message"));
            if (!reply.isString() || !reply.toString().isEmpty())
                return result;

            QSettings settings;
            settings.sync();
            auto records = readRevocationRecords(settings);
            if (settings.status() != QSettings::NoError
                    || (records.remove(warningId) && !saveRevocationRecords(settings, records))) {
                result.insert(QStringLiteral("message"),
                    tr("The session was revoked. Could not clear its warning on this device. Try again."));
                return result;
            }

            const QString error = SavedNetworkStore::removePendingRevocation(identity);
            if (!error.isEmpty())
                result.insert(QStringLiteral("message"), error);

            return result;
        });
        return;
    }

    const QString origin = warning.value(QStringLiteral("origin")).toString();
    const QString fingerprint = warning.value(QStringLiteral("fingerprint")).toString();
    const QString digest = warning.value(QStringLiteral("digest")).toString();
    start([origin, fingerprint, digest, warningId]() {
        QString error;
        QByteArray enrollment = SavedNetworkStore::unlock(origin, error);
        if (enrollment.isEmpty())
            return QJsonObject{{QStringLiteral("message"), error}};

        QByteArray address = origin.toUtf8();
        QByteArray expectedEnrollment = fingerprint.toLatin1();
        QByteArray sessionDigest = digest.toLatin1();
        auto result = readResult(DockpipeMobileRetryRevocation(address.data(), enrollment.data(), int(enrollment.size()),
            expectedEnrollment.data(), sessionDigest.data(), previewRevocationAllowed));
        enrollment.fill('\0');
        const auto message = result.value(QStringLiteral("message"));
        if (message.isString() && message.toString().isEmpty())
            result.insert(QStringLiteral("confirmedRevocationId"), warningId);
        return result;
    });
}

void NetworkClient::removeUnreadableRevocation(const QString &warningId)
{
    if (m_busy || m_signedIn || m_scanningPairingCode || !m_pendingRevocationsKnown
            || !m_unreadablePendingRevocations.contains(warningId))
        return;

    const auto pending = m_pendingRevocations.constFind(warningId);
    if (pending == m_pendingRevocations.cend())
        return;

    start([identity = pending.value(), warningId] {
        QSettings settings;
        settings.sync();
        auto records = readRevocationRecords(settings);
        rememberRevocation(records, identity.origin, identity.enrollmentFingerprint, identity.sessionDigest);
        if (settings.status() != QSettings::NoError || !saveRevocationRecords(settings, records)) {
            return QJsonObject{{QStringLiteral("message"),
                tr("Could not keep the revocation warning on this device. Recovery was kept in Keychain.")}};
        }

        const auto error = SavedNetworkStore::removePendingRevocation(identity);
        if (!error.isEmpty())
            return QJsonObject{{QStringLiteral("message"), error}};

        return QJsonObject{
            {QStringLiteral("removedUnreadableRevocationId"), warningId},
            {QStringLiteral("message"), tr("Recovery was removed from this device. Ask the network owner to revoke the device’s access.")}
        };
    });
}

void NetworkClient::loadNetworkLists()
{
    QSettings settings;
    m_revocationWarnings = readRevocationRecords(settings);
    if (settings.contains(legacyRevocationWarningsKey) || settings.contains(legacyRevocationHashesKey))
        saveRevocationRecords(settings, m_revocationWarnings);

    QString error;
    const auto pendingRevocations = SavedNetworkStore::pendingRevocations(error);
    m_pendingRevocationsKnown = error.isEmpty();
    if (m_pendingRevocationsKnown) {
        m_pendingRevocations = pendingRevocations;
        m_unreadablePendingRevocations.intersect(QSet<QString>(
            m_pendingRevocations.keyBegin(), m_pendingRevocations.keyEnd()));
    } else if (m_message.isEmpty()) {
        m_message = error;
    }

    for (const auto &identity : std::as_const(m_pendingRevocations))
        rememberRevocation(m_revocationWarnings, identity.origin, identity.enrollmentFingerprint, identity.sessionDigest);

    m_savedEnrollmentFingerprints = m_revocationWarnings.isEmpty()
        ? QMap<QString, QString>{} : SavedNetworkStore::enrollmentFingerprints();
    error.clear();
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

        if ((savedNetworksSupported() || pairingScannerAvailable()) && address.isValid() && !address.hasFragment()
            && query.queryItems().size() == fields && !origin.isEmpty() && !brokerKey.isEmpty()
            && !origin.contains(QChar(u'\0')) && !node.contains(QChar(u'\0')) && !brokerKey.contains(QChar(u'\0'))
            && origin.size() <= 250 && node.size() <= 64 && brokerKey.size() <= 128) {
            m_message.clear();
            emit changed();
            emit deviceSetupReceived(canonicalDeviceOrigin(origin), node, brokerKey);
        } else {
            m_message = tr("Could not open this setup link. Ask your network owner to check it.");
            emit changed();
        }

        return;
    }

#ifndef DOCKPIPE_MOBILE_PREVIEW_PAIRING
    m_message = tr("Copy a Dockpipe pairing link or ask your network admin for a new one.");
    emit changed();
#else
    if (!link.startsWith(QStringLiteral("dockpipe://pair-test?")) || link.size() > 4096) {
        m_message = tr("Copy a Dockpipe pairing link or ask your network admin for a new one.");
        emit changed();
        return;
    }

    const bool remember = savedNetworksSupported();
    const auto origin = canonicalDeviceOrigin(
        QUrlQuery(QUrl(link)).queryItemValue(QStringLiteral("origin"), QUrl::FullyDecoded));
    const auto matches = [this, &origin](const QString &stored) {
        return canonicalDeviceOrigin(stored) == origin;
    };

    if (remember && std::any_of(m_savedNetworks.cbegin(), m_savedNetworks.cend(), matches)) {
        m_message = tr("This network is already saved. Unlock it from the list.");
        emit changed();
        return;
    }
    if (remember && std::any_of(m_pendingNetworks.cbegin(), m_pendingNetworks.cend(), matches)) {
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
        char *recovery = nullptr;
        int recoverySize = 0;
        auto result = readResult(DockpipeMobilePair(secret.data(), int(secret.size()), &enrollment, &enrollmentSize,
            &recovery, &recoverySize));
        secret.fill('\0');

        protectPairingRecovery(result, recovery, recoverySize);
        if (!enrollment)
            return result;

        const auto origin = result.value("networkOrigin").toString();
        return finishEnrollment(std::move(result), origin, enrollment, enrollmentSize);
    });
#endif
}

bool NetworkClient::savedNetworksSupported() const
{
    return SavedNetworkStore::supported();
}

void NetworkClient::unlockForAlert()
{
    if (m_alertOrigin.isEmpty() || m_busy || m_signedIn)
        return;

    const auto origin = std::exchange(m_alertOrigin, QString{});
    unlockSavedNetwork(origin);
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
#ifdef DOCKPIPE_MOBILE_PREVIEW_PAIRING
        const auto result = readResult(DockpipeMobileUnlock(address.data(), enrollment.data(), int(enrollment.size())));
#else
        const auto result = readResult(DockpipeMobileUnlockProduction(address.data(), enrollment.data(), int(enrollment.size())));
#endif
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

QString NetworkClient::canonicalDeviceOrigin(const QString &origin) const
{
    const QString trimmed = origin.trimmed();
    QUrl address(trimmed, QUrl::StrictMode);
    if (trimmed.contains(QChar(u'\0')) || !address.isValid() || address.scheme() != QStringLiteral("https")
            || address.host().isEmpty() || address.authority().contains(QLatin1Char('@'))
            || address.hasQuery() || address.hasFragment()
            || (!address.path().isEmpty() && address.path() != QStringLiteral("/")))
        return trimmed;

    address.setPath(QString());
    if (address.port() == 443)
        address.setPort(-1);

    return QString::fromLatin1(address.toEncoded());
}

void NetworkClient::startDevicePairing(const QString &origin, const QString &node, const QString &brokerKey)
{
    if ((!savedNetworksSupported() && !pairingScannerAvailable()) || m_busy || m_signedIn || m_scanningPairingCode)
        return;

    const QString address = canonicalDeviceOrigin(origin);
    if (address.contains(QChar(u'\0')) || node.contains(QChar(u'\0')) || brokerKey.contains(QChar(u'\0'))) {
        m_message = tr("The network setup contains invalid characters.");
        emit changed();
        return;
    }
    const auto matches = [this, &address](const QString &stored) {
        return canonicalDeviceOrigin(stored) == address;
    };
    if (std::any_of(m_savedNetworks.cbegin(), m_savedNetworks.cend(), matches)
            || std::any_of(m_pendingNetworks.cbegin(), m_pendingNetworks.cend(), matches)) {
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
        char *recovery = nullptr;
        int recoverySize = 0;
        auto result = readResult(DockpipeMobileActivateDevice(endpoint.data(), pending.data(), int(pending.size()),
            &credential, &size, &recovery, &recoverySize));
        pending.fill('\0');

        protectPairingRecovery(result, recovery, recoverySize);
        if (!credential)
            return result;

        if (!SavedNetworkStore::supported()) {
            // The Android session already owns its credential. Keep no saved copy.
            DockpipeMobileFreeEnrollment(credential, size);
            SavedNetworkStore::remove(origin, SavedNetworkStore::Record::PendingDevice);
            return result;
        }

        return finishEnrollment(std::move(result), origin, credential, size);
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
#if defined(Q_OS_IOS) || defined(DOCKPIPE_ANDROID_SCANNER)
    return true;
#else
    return false;
#endif
}

void NetworkClient::scanPairingCode()
{
#if defined(Q_OS_IOS) || defined(DOCKPIPE_ANDROID_SCANNER)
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
    endSession(false);
}

void NetworkClient::endSession(bool background)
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
    if (background && m_savedNetworks.contains(origin))
        m_alertOrigin = origin;
    else
        m_alertOrigin.clear();

    start([origin, background] {
        const auto preparation = readResult(DockpipeMobilePrepareSignOut());
        const auto generation = preparation.value(QStringLiteral("signOutGeneration")).toString().toULongLong();
        const auto identity = pendingRevocationIdentity(preparation);
        bool warningSaved = false;
        if (identity.isValid()) {
            QSettings settings;
            settings.sync();
            auto records = readRevocationRecords(settings);
            rememberRevocation(records, identity.origin, identity.enrollmentFingerprint, identity.sessionDigest);
            warningSaved = settings.status() == QSettings::NoError && saveRevocationRecords(settings, records);
        }

        auto view = readResult(background ? DockpipeMobileLockForBackground(generation)
                                          : DockpipeMobileSignOut(generation));
        QString message = view.value(QStringLiteral("message")).toString();
        if (message.isEmpty()) {
            if (identity.isValid())
                view.insert(QStringLiteral("confirmedRevocationId"), identity.key());
            return view;
        }

        if (pendingRevocationIdentity(view).origin.isEmpty()) {
            if (identity.isValid()) {
                view.insert(QStringLiteral("unconfirmedRevocationOrigin"), identity.origin);
                view.insert(QStringLiteral("unconfirmedEnrollmentFingerprint"), identity.enrollmentFingerprint);
                view.insert(QStringLiteral("unconfirmedRevocationHash"), identity.sessionDigest);
            } else {
                view.insert(QStringLiteral("unconfirmedRevocationOrigin"), origin);
            }
        }
        if (identity.isValid() && !warningSaved)
            message += QLatin1Char(' ') + tr("Could not record the revocation warning before signing out.");
        view.insert(QStringLiteral("message"), message);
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
