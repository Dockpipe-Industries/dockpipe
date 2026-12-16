#include "NativeRelease.h"
#include "NativeWorkerHost.h"

#include <QCryptographicHash>
#include <QEventLoop>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QNetworkAccessManager>
#include <QNetworkReply>
#include <QRegularExpression>
#include <QTimer>

namespace {
constexpr qint64 MaximumMetadata = 2 * 1024 * 1024;

bool secure(const QUrl &url)
{
    return url.isValid() && url.scheme() == "https" && !url.host().isEmpty()
        && url.userInfo().isEmpty() && !url.hasFragment();
}

/// Allow 15 seconds and 2 MiB per request, with at most three redirects
/// when enabled. Cancellation, rejection or transfer failure returns empty bytes.
QByteArray download(const QUrl &url, bool allowRedirect, const std::function<bool()> &cancelled)
{
    if (cancelled && cancelled())
        return {};

    QNetworkAccessManager manager;
    QNetworkRequest request(url);
    request.setRawHeader("User-Agent", "Dockpipe-native-upgrade");
    request.setAttribute(QNetworkRequest::RedirectPolicyAttribute, allowRedirect
        ? QNetworkRequest::NoLessSafeRedirectPolicy : QNetworkRequest::ManualRedirectPolicy);
    request.setMaximumRedirectsAllowed(3);
    request.setAttribute(QNetworkRequest::CookieLoadControlAttribute, QNetworkRequest::Manual);
    request.setAttribute(QNetworkRequest::CookieSaveControlAttribute, QNetworkRequest::Manual);
    request.setAttribute(QNetworkRequest::AuthenticationReuseAttribute, QNetworkRequest::Manual);

    QEventLoop loop;
    QTimer timeout;
    timeout.setSingleShot(true);
    auto *reply = manager.get(request);
    reply->setReadBufferSize(MaximumMetadata + 1);
    QObject::connect(reply, &QNetworkReply::readyRead, &loop, [reply] {
        if (reply->bytesAvailable() > MaximumMetadata)
            reply->abort();
    });
    QObject::connect(reply, &QNetworkReply::finished, &loop, &QEventLoop::quit);
    QObject::connect(&timeout, &QTimer::timeout, reply, &QNetworkReply::abort);
    QTimer cancellation;
    if (cancelled) {
        QObject::connect(&cancellation, &QTimer::timeout, reply, [reply, &cancelled] {
            if (cancelled())
                reply->abort();
        });
        cancellation.start(100);
    }
    timeout.start(15000);
    if (!reply->isFinished())
        loop.exec();
    if (!timeout.isActive() || reply->error() != QNetworkReply::NoError
        || reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt() != 200
        || !secure(reply->url()) || reply->bytesAvailable() > MaximumMetadata)
        return {};
    return reply->readAll();
}

QJsonObject asset(const QJsonArray &assets, const QString &name)
{
    QJsonObject result;
    for (const auto &value : assets) {
        const auto item = value.toObject();
        if (item.value("name") != name)
            continue;
        if (!result.isEmpty())
            return {};
        result = item;
    }
    return result;
}

QJsonObject metadata(const QByteArray &data)
{
    if (data.isEmpty() || data.size() > MaximumMetadata)
        return {};
    const auto document = QJsonDocument::fromJson(data);
    if (!document.isObject() || !nativeWorkerUniqueKeys(data))
        return {};
    return document.object();
}

bool validHash(const QString &value)
{
    static const QRegularExpression pattern("^[0-9a-f]{64}\\z");
    return pattern.match(value).hasMatch();
}
} // namespace

NativeRelease resolveNativeRelease(const NativeReleaseSource &source, const NativeReleaseFetch &fetch)
{
    NativeRelease result;
    result.error = "No trusted release source for this build. Install a published Dockpipe release.";
    static const QRegularExpression revision("^[a-f0-9]{40}\\z");
    static const QRegularExpression version("^[0-9]+[.][0-9]+[.][0-9]+\\z");
    if (!secure(source.tagApi) || !revision.match(source.revision).hasMatch() || !version.match(source.version).hasMatch()
        || (source.platform != "darwin-arm64" && source.platform != "darwin-amd64"))
        return result;

    const auto tag = source.tagApi.fileName();
    const bool staging = tag != "v" + source.version;
    const QRegularExpression candidate("^v" + QRegularExpression::escape(source.version)
        + "-staging[.][0-9]+[.][0-9]+[.]" + source.revision.left(12) + "\\z");
    if (staging && !candidate.match(tag).hasMatch())
        return result;

    result.error = "Release metadata unavailable or inconsistent. Check connectivity and retry with the published build.";
    // Empty fetches yield no metadata and cannot satisfy the release checks.
    const auto release = metadata(fetch(source.tagApi, false));
    if (release.value("tag_name") != tag || release.value("target_commitish") != source.revision
        || release.value("draft") != QJsonValue(false) || release.value("prerelease") != QJsonValue(staging))
        return result;

    const auto assets = release.value("assets").toArray();
    const auto manifest = asset(assets, "release-manifest.json");
    const QUrl url(manifest.value("browser_download_url").toString());
    if (!secure(url))
        return result;
    const auto data = fetch(url, true);
    if (data.isEmpty() || data.size() > MaximumMetadata)
        return result;

    result.error = "Release integrity check failed. Reinstall Dockpipe from a verified distribution.";
    const auto digest = QCryptographicHash::hash(data, QCryptographicHash::Sha256).toHex();
    if (manifest.value("digest") != "sha256:" + QString::fromLatin1(digest))
        return result;

    const auto catalog = metadata(data);
    if (catalog.value("schema").toInt() != 1 || catalog.value("artifact_class") != "runtime"
        || catalog.value("source_sha") != source.revision || catalog.value("version") != source.version)
        return result;
    if (staging) {
        if (catalog.value("channel") != "staging" || catalog.value("candidate") != tag.mid(1))
            return result;
    } else if (catalog.contains("candidate") || (catalog.contains("channel") && catalog.value("channel") != "stable")) {
        return result;
    }

    const auto record = catalog.value("native_workers").toObject().value(source.platform).toObject();
    const auto archive = QStringLiteral("dockpipe-desktop_%1_darwin_%2.zip")
        .arg(source.version, source.platform.section('-', 1));
    const auto zipHash = record.value("archive_sha256").toString();
    const auto host = record.value("host_sha256").toString();
    const auto cli = record.value("cli_sha256").toString();
    if (record.value("archive") != archive || !validHash(zipHash) || !validHash(host) || !validHash(cli)
        || asset(assets, archive).value("digest") != "sha256:" + zipHash)
        return result;

    result.host = host.toLatin1();
    result.cli = cli.toLatin1();
    result.error.clear();
    return result;
}

NativeRelease installedNativeRelease(const std::function<bool()> &cancelled)
{
    const NativeReleaseSource source{QUrl(QStringLiteral(DOCKPIPE_NATIVE_RELEASE_API)),
        QStringLiteral(DOCKPIPE_NATIVE_RELEASE_SOURCE), QStringLiteral(DOCKPIPE_NATIVE_RELEASE_VERSION),
        QStringLiteral(DOCKPIPE_NATIVE_RELEASE_PLATFORM)};
    return resolveNativeRelease(source, [&](const QUrl &url, bool redirects) {
        return download(url, redirects, cancelled);
    });
}
