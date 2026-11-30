#include "SavedNetworkStore.h"

#include <QCoreApplication>

namespace SavedNetworkStore {
bool supported()
{
    return false;
}

QString availabilityError()
{
    return {};
}

QStringList networks(QString &, Record)
{
    return {};
}

QMap<QString, QString> enrollmentFingerprints()
{
    return {};
}

QString save(const QString &, const char *, int, Record)
{
    return QCoreApplication::translate("SavedNetworkStore", "This build cannot save networks.");
}

QByteArray unlock(const QString &, QString &error, Record)
{
    error = QCoreApplication::translate("SavedNetworkStore", "This build cannot unlock saved networks.");
    return {};
}

QString remove(const QString &, Record)
{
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

QByteArray readPendingRevocation(const PendingRevocation &, QString &error)
{
    error = QCoreApplication::translate("SavedNetworkStore", "This build cannot unlock session revocation recovery.");
    return {};
}

QString removePendingRevocation(const PendingRevocation &)
{
    return QCoreApplication::translate("SavedNetworkStore", "This build cannot remove session revocation recovery.");
}
}
