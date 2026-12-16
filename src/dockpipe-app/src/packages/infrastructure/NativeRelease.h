#pragma once

#include <QByteArray>
#include <QString>
#include <QUrl>
#include <functional>

struct NativeRelease {
    QByteArray host;
    QByteArray cli;
    QString error;
};

struct NativeReleaseSource {
    QUrl tagApi;
    QString revision;
    QString version;
    QString platform;
};

// Only production builds supply a distribution origin. Neither package
// descriptors nor launcher preferences can replace that authority.
/// Permit secure asset redirects only when allowRedirect is true. Failure returns empty bytes.
using NativeReleaseFetch = std::function<QByteArray(const QUrl &, bool allowRedirect)>;
/// Empty fetches reject the release. Use approved hashes only if error is empty.
NativeRelease resolveNativeRelease(const NativeReleaseSource &source, const NativeReleaseFetch &fetch);
/// Resolve the build-time distribution coordinates. Cancellation rejects pending reads.
NativeRelease installedNativeRelease(const std::function<bool()> &cancelled = {});
