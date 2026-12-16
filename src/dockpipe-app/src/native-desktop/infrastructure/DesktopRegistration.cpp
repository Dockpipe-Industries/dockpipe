#include "DesktopRegistration.h"
#include "DesktopPermissionAccess.h"

#include <QJsonDocument>
#include <QRegularExpression>
#include <QElapsedTimer>
#include <QThread>

namespace {
bool sameWorker(const QJsonObject &first, const QJsonObject &second)
{
    if (!first.value("verified").toBool() || !second.value("verified").toBool())
        return false;

    for (const auto key : {"node", "endpoint", "worker_fingerprint", "broker_fingerprint", "provider_artifact"}) {
        if (first.value(key).toString().isEmpty() || first.value(key) != second.value(key))
            return false;
    }
    for (const auto key : {"view_granted", "input_granted"}) {
        if (!first.value(key).isBool() || first.value(key) != second.value(key))
            return false;
    }
    return true;
}

} // namespace

bool DesktopRegistration::desktopWorker() const
{
    if (!images)
        return false;
    const auto profile = QJsonDocument::fromJson(images->descriptor.profileJson).object();
    return profile.value("schema") == "dockpipe.desktop.native.host/v1" && profile.value("operation") == "worker";
}

bool DesktopRegistration::hasVerifiedSelection() const
{
    if (!images || !problem.isEmpty() || !distributionVerified)
        return false;
    if (!desktopWorker())
        return true;
    return sameWorker(readiness, readiness)
        && readiness.value("view_granted").toBool()
        && readiness.value("provider_artifact").toString().toLatin1() == images->descriptor.moduleSha256;
}

bool DesktopRegistration::freshProvider(const QJsonObject &current) const
{
    static const QRegularExpression generation("^[a-f0-9]{64}\\z");
    return hasVerifiedSelection() && sameWorker(readiness, current)
        && generation.match(current.value("instance").toString()).hasMatch()
        && current.value("instance") != readiness.value("instance") && current.value("view_ready").toBool()
        && (!readiness.value("input_granted").toBool() || current.value("input_ready").toBool());
}

QList<DesktopRegistration> discoverDesktopRegistrations()
{
    QList<DesktopRegistration> entries;
    for (const auto &registration : discoverNativeRegistrations())
        entries.append(DesktopRegistration{registration, {}});
    return entries;
}

static DesktopRegistration checkProvider(const NativeRegistration &entry)
{
    DesktopRegistration result{entry, {}};
    if (!result.distributionVerified || !result.desktopWorker())
        return result;

    result.readiness = nativeWorkerDiagnostic(*result.images, "desktop-readiness");
    if (result.readiness.isEmpty())
        result.problem = "Desktop readiness unavailable. Check the bundled CLI version.";
    else if (result.readiness.value("provider_artifact").toString().toLatin1() != result.images->descriptor.moduleSha256)
        result.problem = "Saved provider does not match the registered module. Check the package and grants.";
    return result;
}

DesktopRegistration checkDesktopRegistration(const DesktopRegistration &selected)
{
    const auto release = selected.needsUpgrade() ? installedNativeRelease() : NativeRelease{};
    return checkProvider(verifyNativeRegistration(selected, release));
}

static bool desktopConsent(const DesktopRegistration &entry)
{
    const auto permissions = createDesktopPermissionAccess();
    return permissions->state(DesktopPermission::ScreenCapture) == DesktopPermissionState::Allowed
        && (!entry.readiness.value("input_granted").toBool()
            || permissions->state(DesktopPermission::Accessibility) == DesktopPermissionState::Allowed);
}

QStringList reconcileInstalledNativePackages(const std::function<bool()> &cancelled)
{
    return reconcileNativeRegistrations(discoverNativeRegistrations(cancelled),
        [&] { return installedNativeRelease(cancelled); },
        [&](const NativeRegistration &verified) -> QString {
            const auto entry = checkProvider(verified);
            if (!entry.problem.isEmpty())
                return entry.problem;
            if (!entry.hasVerifiedSelection()) {
                const auto reason = entry.readiness.value("detail").toString();
                return reason.isEmpty() ? QStringLiteral("Review the selected worker pairing and grants.") : reason;
            }
            if (cancelled && cancelled())
                return {};
            return reactivateDesktopRegistration(entry);
        }, cancelled);
}

QString reactivateDesktopRegistration(const DesktopRegistration &selected)
{
    if (!selected.hasVerifiedSelection())
        return "Verify this native registration first.";
    if (!selected.desktopWorker())
        return upgradeRegisteredService(selected, [] { return true; });

    if (!desktopConsent(selected))
        return "Review Screen Recording and Accessibility permissions in System Settings before reactivation.";
    const auto before = nativeWorkerDiagnostic(*selected.images, "desktop-readiness");
    if (!sameWorker(selected.readiness, before) || selected.readiness.value("instance") != before.value("instance"))
        return "Worker, grants or registration changed. Check desktop again.";

    return upgradeRegisteredService(selected, [&selected] {
        QElapsedTimer deadline;
        deadline.start();
        while (deadline.elapsed() < 15000) {
            const auto current = nativeWorkerDiagnostic(*selected.images, "desktop-readiness");
            if (!sameWorker(selected.readiness, current))
                return false;
            if (selected.freshProvider(current))
                return desktopConsent(selected);
            QThread::msleep(1000);
        }
        return false;
    });
}
