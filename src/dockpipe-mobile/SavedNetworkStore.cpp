#include "SavedNetworkStore.h"

#include <QCoreApplication>
#include <QMutex>

namespace SavedNetworkStore {
#ifdef Q_OS_ANDROID
namespace {
// Retain only the unfinished QR handoff until owner approval, discard or exit.
QMutex pendingMutex;
QString pendingOrigin;
QByteArray pendingDevice;
}
#endif

bool supported()
{
    return false;
}

QString availabilityError()
{
    return {};
}

QStringList networks(QString &, Record record)
{
#ifdef Q_OS_ANDROID
    QMutexLocker lock(&pendingMutex);
    if (record == Record::PendingDevice && !pendingDevice.isEmpty())
        return {pendingOrigin};
#else
    Q_UNUSED(record);
#endif
    return {};
}

QMap<QString, QString> enrollmentFingerprints()
{
    return {};
}

QString save(const QString &origin, const char *data, int size, Record record)
{
#ifdef Q_OS_ANDROID
    QMutexLocker lock(&pendingMutex);
    if (record == Record::PendingDevice && data && size > 0 && size <= 4096 && !origin.isEmpty()) {
        if (!pendingDevice.isEmpty())
            return QCoreApplication::translate("SavedNetworkStore", "Finish or discard the pending pairing first.");

        pendingOrigin = origin;
        pendingDevice = QByteArray(data, size);
        return {};
    }
#else
    Q_UNUSED(origin);
    Q_UNUSED(data);
    Q_UNUSED(size);
    Q_UNUSED(record);
#endif
    return QCoreApplication::translate("SavedNetworkStore", "This build cannot save networks.");
}

QByteArray unlock(const QString &origin, QString &error, Record record)
{
#ifdef Q_OS_ANDROID
    QMutexLocker lock(&pendingMutex);
    if (record == Record::PendingDevice && origin == pendingOrigin && !pendingDevice.isEmpty())
        return QByteArray(pendingDevice.constData(), pendingDevice.size());
#else
    Q_UNUSED(origin);
    Q_UNUSED(record);
#endif
    error = QCoreApplication::translate("SavedNetworkStore", "This build cannot unlock saved networks.");
    return {};
}

QString remove(const QString &origin, Record record)
{
#ifdef Q_OS_ANDROID
    QMutexLocker lock(&pendingMutex);
    if (record == Record::PendingDevice && origin == pendingOrigin) {
        pendingDevice.fill('\0');
        pendingDevice.clear();
        pendingOrigin.clear();
        return {};
    }
#else
    Q_UNUSED(origin);
    Q_UNUSED(record);
#endif
    return QCoreApplication::translate("SavedNetworkStore", "This build cannot remove saved networks.");
}

QMap<QString, PendingRevocation> pendingRevocations(QString &)
{
    return {};
}

QString savePendingRevocation(const PendingRevocation &, const char *, int)
{
    return QCoreApplication::translate("SavedNetworkStore", "This build cannot protect session revocation recovery.");
}

PendingRevocationRead readPendingRevocation(const PendingRevocation &)
{
    return {{}, QCoreApplication::translate("SavedNetworkStore", "This build cannot unlock session revocation recovery.")};
}

QString removePendingRevocation(const PendingRevocation &)
{
    return QCoreApplication::translate("SavedNetworkStore", "This build cannot remove session revocation recovery.");
}
}
