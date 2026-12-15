#pragma once

#include "NativeWorkerHost.h"
#include "NativeRelease.h"
#include <QJsonObject>
#include <QStringList>

struct NativeRegistration {
    QString label;
    QString request;
    QByteArray plist;
    QString jobStatus;
    QString problem;
    std::optional<NativeWorkerImageReview> images;
    bool distributionVerified = false;
    bool automaticRestart = false;
    bool enabled = false;
    NativeRelease release;

    bool needsUpgrade() const;

    void checkLaunchAgent(const QString &file, const QString &host, const QString &status, const QString &overrides);
    bool sameSelection(const NativeRegistration &other) const;
};

QList<NativeRegistration> discoverNativeRegistrations();
NativeRegistration verifyNativeRegistration(const NativeRegistration &selected, const NativeRelease &release);
QString upgradeRegisteredService(const NativeRegistration &selected, const std::function<bool()> &ready);
QJsonObject nativeWorkerDiagnostic(const NativeWorkerImageReview &review, const QString &command);

using NativeActivation = std::function<QString(const NativeRegistration &)>;
QStringList reconcileNativeRegistrations(const QList<NativeRegistration> &entries,
    const std::function<NativeRelease()> &resolve, const NativeActivation &activate);
