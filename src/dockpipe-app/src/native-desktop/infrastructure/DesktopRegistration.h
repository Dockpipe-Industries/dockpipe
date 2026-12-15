#pragma once

#include "NativeRegistration.h"

struct DesktopRegistration : NativeRegistration {
    QJsonObject readiness;

    bool desktopWorker() const;
    bool hasVerifiedSelection() const;
    bool freshProvider(const QJsonObject &current) const;
};

QList<DesktopRegistration> discoverDesktopRegistrations();
DesktopRegistration checkDesktopRegistration(const DesktopRegistration &selected);
QString reactivateDesktopRegistration(const DesktopRegistration &selected);
QStringList reconcileInstalledNativePackages();
