#pragma once

#include <QByteArray>
#include <QCryptographicHash>
#include <QJsonArray>
#include <QJsonDocument>
#include <QMap>
#include <QRegularExpression>
#include <QString>
#include <QStringList>
#include <QUrl>

namespace SavedNetworkStore {
enum class Record { Enrollment, PendingDevice };

struct PendingRevocation {
    QString origin;
    QString enrollmentFingerprint;
    QString sessionDigest;

    bool isValid() const
    {
        static const QRegularExpression digestPattern(QStringLiteral("\\A[0-9a-f]{64}\\z"));
        const QUrl address(origin, QUrl::StrictMode);

        return origin.size() <= 2048 && !origin.contains(QChar(u'\0'))
            && address.isValid() && address.scheme() == QStringLiteral("https") && !address.host().isEmpty()
            && !address.authority().contains(QLatin1Char('@')) && !address.hasQuery() && !address.hasFragment()
            && (address.path().isEmpty() || address.path() == QStringLiteral("/"))
            && digestPattern.match(enrollmentFingerprint).hasMatch() && digestPattern.match(sessionDigest).hasMatch();
    }

    QByteArray metadata() const
    {
        const QJsonArray identity{origin, enrollmentFingerprint, sessionDigest};
        return QJsonDocument(identity).toJson(QJsonDocument::Compact);
    }

    QString key() const
    {
        return QString::fromLatin1(QCryptographicHash::hash(metadata(), QCryptographicHash::Sha256).toHex());
    }
};

struct PendingRevocationRead {
    QByteArray recovery;
    QString error;
    bool unreadable = false;
};

constexpr int maxPendingRevocations = 16;
constexpr int maxRecoveryBytes = 8192;

bool supported();
QString availabilityError();
QStringList networks(QString &error, Record record = Record::Enrollment);
QMap<QString, QString> enrollmentFingerprints();
QString save(const QString &origin, const char *enrollment, int size, Record record = Record::Enrollment);
QByteArray unlock(const QString &origin, QString &error, Record record = Record::Enrollment);
QString remove(const QString &origin, Record record = Record::Enrollment);

QMap<QString, PendingRevocation> pendingRevocations(QString &error);
QString savePendingRevocation(const PendingRevocation &identity, const char *recovery, int size);
PendingRevocationRead readPendingRevocation(const PendingRevocation &identity);
QString removePendingRevocation(const PendingRevocation &identity);
}
