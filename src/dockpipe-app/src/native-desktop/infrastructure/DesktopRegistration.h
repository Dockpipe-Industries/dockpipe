#pragma once

#include "NativeRegistration.h"

struct DesktopRegistration : NativeRegistration {
    QJsonObject readiness;

    /// Identifies desktop worker profiles from the inspected descriptor.
    bool desktopWorker() const;
    /// Checks snapshot identity and grants. Reactivation still needs live checks.
    bool hasVerifiedSelection() const;
    /// Requires a new provider instance and readiness for every selected grant.
    bool freshProvider(const QJsonObject &current) const;
};

/// Blocking local discovery. Inspect each row for problems before verification.
QList<DesktopRegistration> discoverDesktopRegistrations();
/// May fetch release metadata and query the broker. Failures populate problem.
DesktopRegistration checkDesktopRegistration(const DesktopRegistration &selected);
/// Rechecks consent and readiness and may restart a service.
/// Returns a success confirmation or a failure diagnostic.
QString reactivateDesktopRegistration(const DesktopRegistration &selected);
/// Blocking discovery and verification may restart eligible jobs. Returns per-job reports.
QStringList reconcileInstalledNativePackages(const std::function<bool()> &cancelled = {});
