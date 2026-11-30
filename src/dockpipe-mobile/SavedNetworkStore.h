#pragma once

#include <QByteArray>
#include <QMap>
#include <QString>
#include <QStringList>

namespace SavedNetworkStore {
enum class Record { Enrollment, PendingDevice };
bool supported();
QString availabilityError();
QStringList networks(QString &error, Record record = Record::Enrollment);
QMap<QString, QString> enrollmentFingerprints();
QString save(const QString &origin, const char *enrollment, int size, Record record = Record::Enrollment);
QByteArray unlock(const QString &origin, QString &error, Record record = Record::Enrollment);
QString remove(const QString &origin, Record record = Record::Enrollment);
}
