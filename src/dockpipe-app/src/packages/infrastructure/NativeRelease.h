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
using NativeReleaseFetch = std::function<QByteArray(const QUrl &, bool allowRedirect)>;
NativeRelease resolveNativeRelease(const NativeReleaseSource &source, const NativeReleaseFetch &fetch);
NativeRelease installedNativeRelease();
