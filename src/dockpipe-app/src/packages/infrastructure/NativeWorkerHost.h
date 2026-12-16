#pragma once

#include "DockpipeNativeWorkerPackage.h"
#include <QByteArray>
#include <QString>
#include <optional>
#include <functional>
#include <QStringList>

struct NativeWorkerHostArguments {
    bool requested = false;
    bool valid = false;
    QString descriptorPath;
};

struct NativeWorkerHostDescriptor {
    enum class Trust { Production, ReviewAdhoc };
    QString package;
    QString packageVersion;
    QStringList templateKeys;
    QString modulePath;
    QByteArray moduleSha256;
    QString cliPath;
    QByteArray cliSha256;
    QString stateDirectory;
    QByteArray profileJson;
    Trust trust = Trust::Production;
    QString teamIdentifier;
    QByteArray hostSha256;
};

bool nativeWorkerUniqueKeys(const QByteArray &validatedJson);
NativeWorkerHostArguments parseNativeWorkerHostArguments(int argc, char *argv[]);
std::optional<NativeWorkerHostDescriptor> readNativeWorkerHostDescriptor(const QString &path, QString &error);
bool verifyNativeWorkerHostFile(const QString &path, const QByteArray &sha256, bool executable, QString &error);
// No value means normal GUI startup; a value is this dedicated mode's exit code.
std::optional<int> dispatchNativeWorkerHost(int argc, char *argv[]);

bool nativeWorkerHostResultIsClean(const DockpipeNativeWorkerResultV1 &result);
int nativeWorkerHostResultExitCode(const DockpipeNativeWorkerResultV1 &result);

struct NativeWorkerHostSignature {
    bool valid = false;
    bool adhoc = false;
    bool developerId = false;
    bool hardenedRuntime = false;
    bool libraryValidationDisabled = false;
    QString teamIdentifier;
    QString identifier;
};
bool nativeWorkerHostSignatureAllowed(const NativeWorkerHostDescriptor &descriptor,
    const NativeWorkerHostSignature &signature, bool host);

// Diagnostic snapshots are never executable admission. The host must still
// admit the complete descriptor and verify signatures on every launch.
struct NativeWorkerImageReview {
    NativeWorkerHostDescriptor descriptor;
    QString hostPath;
    QByteArray original;
    QByteArray hostHash;
    QByteArray cliHash;
    bool moduleMatches = false;

    bool hostMatches() const;
    bool cliMatches() const;
    bool permitsRepair(const QByteArray &approvedHost, const QByteArray &approvedCli) const;
};

/// Returns a snapshot even for a module mismatch. Check moduleMatches and
/// error before considering repair. Unreadable images return no snapshot.
std::optional<NativeWorkerImageReview> inspectNativeWorkerImages(const QString &path, const QString &hostPath,
    const QString &bundledCli, QString &error);
/// Validates a replacement plan and its dependencies without staging files.
bool checkNativeWorkerUpgrade(const QString &path, const NativeWorkerImageReview &review, QString &error);

/// After validating the caller-approved images and publishing the descriptor,
/// invokes activate to confirm readiness. Restoring descriptor bytes on failure
/// cannot undo external service actions already performed by that callback.
bool upgradeNativeWorker(const QString &path, const NativeWorkerImageReview &review,
    const QByteArray &approvedHost, const QByteArray &approvedCli,
    const std::function<bool()> &activate, QString &error);

#ifdef Q_OS_MACOS
bool verifyNativeWorkerInstallation(const NativeWorkerHostDescriptor &descriptor, const QString &hostPath);
QString bundledNativeWorkerCli();
#endif
