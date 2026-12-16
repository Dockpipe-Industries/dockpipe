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

    /// Reports a host or CLI mismatch, not permission to upgrade.
    bool needsUpgrade() const;

    /// Updates service state and blocks unverifiable jobs via problem.
    void checkLaunchAgent(const QString &file, const QString &host, const QString &status, const QString &overrides);
    /// Compares label, paths, plist, descriptor and image hashes with an unblocked snapshot.
    bool sameSelection(const NativeRegistration &other) const;
};

/// Inspects local jobs synchronously, stopping between files on cancellation.
QList<NativeRegistration> discoverNativeRegistrations(const std::function<bool()> &cancelled = {});
/// Only distributionVerified rows may proceed to activation after live checks.
NativeRegistration verifyNativeRegistration(const NativeRegistration &selected, const NativeRelease &release);
/// May publish descriptors and restart the selected job.
/// Returns a success confirmation or a failure diagnostic.
QString upgradeRegisteredService(const NativeRegistration &selected, const std::function<bool()> &ready);
/// Runs a bounded CLI query. Empty indicates unavailable or invalid evidence.
QJsonObject nativeWorkerDiagnostic(const NativeWorkerImageReview &review, const QString &command);

using NativeActivation = std::function<QString(const NativeRegistration &)>;
/// Reports problems and attempted activations per label. Cancellation lets active swaps finish.
QStringList reconcileNativeRegistrations(const QList<NativeRegistration> &entries,
    const std::function<NativeRelease()> &resolve, const NativeActivation &activate,
    const std::function<bool()> &cancelled = {});
