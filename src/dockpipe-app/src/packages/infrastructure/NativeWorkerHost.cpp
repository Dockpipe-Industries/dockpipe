#include "NativeWorkerHost.h"
#include "DockpipeNativeWorkerPackage.h"

#include <QCryptographicHash>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QJsonDocument>
#include <QJsonArray>
#include <QSet>
#include <QSaveFile>
#include <QTemporaryFile>
#include <QLockFile>
#include <QMap>
#include <vector>
#include <QJsonObject>
#include <QRegularExpression>
#include <cerrno>
#include <cstdio>
#include <cstring>

#if defined(Q_OS_UNIX)
#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>
#endif

namespace {
constexpr qint64 MaximumDescriptorBytes = 32768;
constexpr qint64 MaximumImageBytes = 128 * 1024 * 1024;

bool exactFields(const QJsonObject &object, const QStringList &fields)
{
    if (object.size() != fields.size())
        return false;
    for (const auto &field : fields) {
        if (!object.contains(field))
            return false;
    }
    return true;
}

bool digest(const QByteArray &value)
{
    static const QRegularExpression pattern("^[0-9a-f]{64}$");
    return pattern.match(QString::fromLatin1(value)).hasMatch();
}

bool canonicalPath(const QString &path)
{
    return !path.isEmpty() && !path.contains(QChar(0)) && path.toUtf8().size() <= 4096 && QFileInfo(path).isAbsolute()
        && QDir::cleanPath(path) == path && QFileInfo(path).canonicalFilePath() == path;
}

struct StringToken {
    qsizetype start;
    qsizetype length;
};

// Qt validates JSON first. This bounded lexical pass rejects duplicate
// object keys (including escaped aliases), which Qt otherwise silently replaces.
// Each token is visited once; key decoding stays with Qt's JSON implementation.
bool uniqueObjectKeys(const QByteArray &json, QMap<QStringList, StringToken> *fields = nullptr)
{
    struct Scope {
        bool object = false;
        QSet<QString> keys;
        QString key;
    };
    std::vector<Scope> scopes;
    for (qsizetype index = 0; index < json.size(); ++index) {
        const char value = json[index];
        if (value == '{' || value == '[') {
            scopes.push_back({value == '{', {}, {}});
        } else if (value == '}' || value == ']') {
            if (scopes.empty())
                return false;
            scopes.pop_back();
        } else if (value == '"') {
            const auto start = index;
            for (++index; index < json.size(); ++index) {
                if (json[index] == '\\')
                    ++index;
                else if (json[index] == '"')
                    break;
            }
            auto next = index + 1;
            while (next < json.size() && (json[next] == ' ' || json[next] == '\t' || json[next] == '\r' || json[next] == '\n'))
                ++next;
            if (next < json.size() && json[next] == ':') {
                if (scopes.empty() || !scopes.back().object)
                    return false;
                const auto token = json.mid(start, index - start + 1);
                const auto key = QJsonDocument::fromJson(QByteArrayLiteral("[") + token + ']').array()[0].toString();
                if (scopes.back().keys.contains(key))
                    return false;
                scopes.back().keys.insert(key);
                scopes.back().key = key;
            } else if (fields && scopes.size() <= 3) {
                QStringList path;
                for (const auto &scope : scopes) {
                    if (!scope.object)
                        break;
                    path.append(scope.key);
                }
                if (path.size() == qsizetype(scopes.size()))
                    fields->insert(path, {start, index - start + 1});
            }
        }
    }
    return scopes.empty();
}

#if defined(Q_OS_UNIX)
std::optional<QByteArray> readOwnedFile(const QString &path, qint64 maximum, bool privateFile, bool executable)
{
    if (!canonicalPath(path))
        return std::nullopt;
    const auto encoded = QFile::encodeName(path);
    const int descriptor = ::open(encoded.constData(), O_RDONLY | O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK);
    if (descriptor < 0)
        return std::nullopt;
    struct stat info {};
    const bool admitted = ::fstat(descriptor, &info) == 0 && S_ISREG(info.st_mode)
        && (info.st_uid == ::geteuid() || (!privateFile && info.st_uid == 0))
        && (privateFile ? (info.st_mode & 0777) == 0600 : (info.st_mode & 0022) == 0)
        && (!executable || (info.st_mode & 0111) != 0) && info.st_size > 0 && info.st_size <= maximum;
    QFile file;
    if (!admitted || !file.open(descriptor, QIODevice::ReadOnly, QFileDevice::AutoCloseHandle)) {
        ::close(descriptor);
        return std::nullopt;
    }
    const auto data = file.read(maximum + 1);
    struct stat after {};
    if (file.error() != QFileDevice::NoError || data.size() != info.st_size || data.size() > maximum
        || ::fstat(descriptor, &after) != 0 || after.st_size != info.st_size || after.st_mtime != info.st_mtime)
        return std::nullopt;
    return data;
}

bool privateStateDirectory(const QString &path)
{
    if (!canonicalPath(path))
        return false;
    struct stat info {};
    const auto encoded = QFile::encodeName(path);
    return ::lstat(encoded.constData(), &info) == 0 && S_ISDIR(info.st_mode)
        && info.st_uid == ::geteuid() && (info.st_mode & 0777) == 0700;
}
#endif
} // namespace

bool nativeWorkerUniqueKeys(const QByteArray &validatedJson)
{
    return uniqueObjectKeys(validatedJson);
}

NativeWorkerHostArguments parseNativeWorkerHostArguments(int argc, char *argv[])
{
    NativeWorkerHostArguments result;
    for (int index = 1; index < argc; ++index) {
        if (std::strcmp(argv[index], "--native-worker-host") == 0)
            result.requested = true;
    }
    if (!result.requested)
        return result;
    if (argc != 4 || std::strcmp(argv[1], "--native-worker-host") != 0 || std::strcmp(argv[2], "--request") != 0)
        return result;
    result.descriptorPath = QString::fromUtf8(argv[3]);
    result.valid = QFileInfo(result.descriptorPath).isAbsolute();
    return result;
}

bool verifyNativeWorkerHostFile(const QString &path, const QByteArray &sha256, bool executable, QString &error)
{
#if defined(Q_OS_UNIX)
    const auto content = readOwnedFile(path, MaximumImageBytes, false, executable);
    if (digest(sha256) && content && QCryptographicHash::hash(*content, QCryptographicHash::Sha256).toHex() == sha256)
        return true;
#else
    Q_UNUSED(path);
    Q_UNUSED(sha256);
    Q_UNUSED(executable);
#endif
    error = QStringLiteral("Native worker image ownership, path or pinned hash is invalid.");
    return false;
}

static std::optional<NativeWorkerHostDescriptor> parseOwnedDescriptor(const QString &path, QByteArray &original, QString &error)
{
    error = QStringLiteral("Native worker host requires an exact owned private descriptor.");
#if defined(Q_OS_UNIX)
    const auto content = readOwnedFile(path, MaximumDescriptorBytes, true, false);
    if (!content)
        return std::nullopt;
    QJsonParseError parseError {};
    const auto document = QJsonDocument::fromJson(*content, &parseError);
    if (parseError.error != QJsonParseError::NoError || !document.isObject() || !uniqueObjectKeys(*content))
        return std::nullopt;
    const auto object = document.object();
    const auto module = object.value("module").toObject();
    const auto cli = object.value("cli").toObject();
    const auto trust = object.value("trust").toObject();
    NativeWorkerHostDescriptor result;
    QStringList fields{"schema", "module", "cli", "state_directory", "profile", "trust"};
    if (object.value("schema") == "dockpipe.native-worker-host/v2") {
        fields.append("compatibility");
        const auto declaration = object.value("compatibility").toObject();
        error = QStringLiteral("Incompatible native SDK or ABI. Obtain a compatible package and reapprove it.");
        if (!exactFields(declaration, {"package", "version", "sdk_major", "sdk_minor", "abi", "templates"})
            || declaration.value("sdk_major").toInt(-1) != int(DOCKPIPE_NATIVE_WORKER_SDK_MAJOR)
            || declaration.value("sdk_minor").toInt(-1) < 0
            || declaration.value("sdk_minor").toInt(-1) > int(DOCKPIPE_NATIVE_WORKER_SDK_MINOR)
            || declaration.value("abi").toInt(-1) != int(DOCKPIPE_NATIVE_WORKER_ABI_V1)
            || !declaration.value("templates").isArray())
            return std::nullopt;

        static const QRegularExpression identifier("^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}\\z");
        result.package = declaration.value("package").toString();
        result.packageVersion = declaration.value("version").toString();
        if (!identifier.match(result.package).hasMatch() || !identifier.match(result.packageVersion).hasMatch())
            return std::nullopt;
        for (const auto &key : declaration.value("templates").toArray()) {
            if (!identifier.match(key.toString()).hasMatch() || result.templateKeys.contains(key.toString()))
                return std::nullopt;
            result.templateKeys.append(key.toString());
        }
    } else if (object.value("schema") == "dockpipe.native-worker-host/v1") {
        // Existing ABI 1 packages use named host template references.
        const auto profile = object.value("profile").toObject();
        for (const auto &key : profile.keys()) {
            if (key.endsWith("_host_template") || key == "host_template")
                result.templateKeys.append(key);
        }
    } else {
        error = QStringLiteral("Unsupported native host contract. Review this package before upgrading.");
        return std::nullopt;
    }

    error = QStringLiteral("Invalid native host descriptor or private state.");
    if (!exactFields(object, fields)
        || !exactFields(module, {"path", "sha256"}) || !exactFields(cli, {"path", "sha256"})
        || !object.value("profile").isObject())
        return std::nullopt;
    result.modulePath = module.value("path").toString();
    result.moduleSha256 = module.value("sha256").toString().toLatin1();
    result.cliPath = cli.value("path").toString();
    result.cliSha256 = cli.value("sha256").toString().toLatin1();
    result.stateDirectory = object.value("state_directory").toString();
    result.profileJson = QJsonDocument(object.value("profile").toObject()).toJson(QJsonDocument::Compact);
    if (!privateStateDirectory(result.stateDirectory) || result.profileJson.size() > DOCKPIPE_NATIVE_WORKER_PROFILE_LIMIT_V1)
        return std::nullopt;
    if (trust.value("mode") == "production") {
        static const QRegularExpression team("^[A-Z0-9]{10}$");
        if (!exactFields(trust, {"mode", "team_identifier"}) || !team.match(trust.value("team_identifier").toString()).hasMatch())
            return std::nullopt;
        result.teamIdentifier = trust.value("team_identifier").toString();
    } else if (trust.value("mode") == "review-adhoc") {
        result.hostSha256 = trust.value("host_sha256").toString().toLatin1();
        if (!exactFields(trust, {"mode", "host_sha256"}) || !digest(result.hostSha256))
            return std::nullopt;
        result.trust = NativeWorkerHostDescriptor::Trust::ReviewAdhoc;
    } else {
        return std::nullopt;
    }
    if (!digest(result.moduleSha256) || !digest(result.cliSha256))
        return std::nullopt;
    original = *content;
    error.clear();
    return result;
#else
    Q_UNUSED(path);
    return std::nullopt;
#endif
}

std::optional<NativeWorkerHostDescriptor> readNativeWorkerHostDescriptor(const QString &path, QString &error)
{
    QByteArray original;
    auto descriptor = parseOwnedDescriptor(path, original, error);
    if (!descriptor || !verifyNativeWorkerHostFile(descriptor->modulePath, descriptor->moduleSha256, false, error)
        || !verifyNativeWorkerHostFile(descriptor->cliPath, descriptor->cliSha256, true, error))
        return std::nullopt;
    return descriptor;
}

#ifdef Q_OS_MACOS
int runNativeWorkerHostMac(const NativeWorkerHostDescriptor &descriptor);
#endif

std::optional<int> dispatchNativeWorkerHost(int argc, char *argv[])
{
    const auto arguments = parseNativeWorkerHostArguments(argc, argv);
    if (!arguments.requested)
        return std::nullopt;
    if (!arguments.valid) {
        std::fputs("Native worker host requires --native-worker-host --request <absolute-private-file>.\n", stderr);
        return 2;
    }
#ifdef Q_OS_MACOS
    QString error;
    const auto descriptor = readNativeWorkerHostDescriptor(arguments.descriptorPath, error);
    if (!descriptor) {
        std::fputs("Native worker host descriptor admission failed.\n", stderr);
        return 2;
    }
    return runNativeWorkerHostMac(*descriptor);
#else
    std::fputs("Native worker host is supported only by the macOS Dockpipe app.\n", stderr);
    return 2;
#endif
}

bool nativeWorkerHostResultIsClean(const DockpipeNativeWorkerResultV1 &result)
{
    return result.struct_size == sizeof(result) && result.outcome <= DOCKPIPE_NATIVE_WORKER_FAILURE_V1
        && result.cleanup_verified == 1;
}

int nativeWorkerHostResultExitCode(const DockpipeNativeWorkerResultV1 &result)
{
    if (!nativeWorkerHostResultIsClean(result))
        return 1;
    if (result.outcome == DOCKPIPE_NATIVE_WORKER_SUCCESS_V1)
        return 0;
    return result.outcome == DOCKPIPE_NATIVE_WORKER_CANCELLED_V1 ? 130 : 1;
}

bool nativeWorkerHostSignatureAllowed(const NativeWorkerHostDescriptor &descriptor,
    const NativeWorkerHostSignature &signature, bool host)
{
    if (!signature.valid || signature.libraryValidationDisabled
        || (host && signature.identifier != QStringLiteral("com.dockpipe.launcher")))
        return false;
    if (descriptor.trust == NativeWorkerHostDescriptor::Trust::ReviewAdhoc)
        return signature.adhoc;
    return !signature.adhoc && signature.developerId && !descriptor.teamIdentifier.isEmpty()
        && signature.teamIdentifier == descriptor.teamIdentifier && (!host || signature.hardenedRuntime);
}

bool NativeWorkerImageReview::hostMatches() const
{
    return descriptor.trust == NativeWorkerHostDescriptor::Trust::Production
        || descriptor.hostSha256 == hostHash;
}

bool NativeWorkerImageReview::cliMatches() const
{
    return descriptor.cliSha256 == cliHash;
}

bool NativeWorkerImageReview::permitsRepair(const QByteArray &approvedHost, const QByteArray &approvedCli) const
{
    return moduleMatches && digest(hostHash) && digest(cliHash)
        && hostHash == approvedHost && cliHash == approvedCli;
}

std::optional<NativeWorkerImageReview> inspectNativeWorkerImages(const QString &path, const QString &hostPath,
    const QString &bundledCli, QString &error)
{
#if defined(Q_OS_UNIX)
    NativeWorkerImageReview review;
    const auto descriptor = parseOwnedDescriptor(path, review.original, error);
    if (!descriptor)
        return std::nullopt;
    if (descriptor->cliPath != bundledCli) {
        error = QStringLiteral("The registration belongs to another Dockpipe installation.");
        return std::nullopt;
    }

    auto host = readOwnedFile(hostPath, MaximumImageBytes, false, true);
    if (host)
        review.hostHash = QCryptographicHash::hash(*host, QCryptographicHash::Sha256).toHex();
    host.reset();
    const auto cli = readOwnedFile(bundledCli, MaximumImageBytes, false, true);
    if (review.hostHash.isEmpty() || !cli) {
        error = QStringLiteral("Cannot verify the installed app and bundled CLI.");
        return std::nullopt;
    }

    review.descriptor = *descriptor;
    review.hostPath = hostPath;
    review.cliHash = QCryptographicHash::hash(*cli, QCryptographicHash::Sha256).toHex();
    review.moduleMatches = verifyNativeWorkerHostFile(descriptor->modulePath, descriptor->moduleSha256, false, error);
    return review;
#else
    Q_UNUSED(path);
    Q_UNUSED(hostPath);
    Q_UNUSED(bundledCli);
    error = QStringLiteral("Native worker review is unavailable on this platform.");
    return std::nullopt;
#endif
}

#if defined(Q_OS_UNIX)
namespace {
QByteArray sha256(const QByteArray &bytes)
{
    return QCryptographicHash::hash(bytes, QCryptographicHash::Sha256).toHex();
}

bool syncDescriptor(int descriptor)
{
#ifdef Q_OS_MACOS
    if (::fcntl(descriptor, F_FULLFSYNC) == 0)
        return true;
    if (errno != ENOTSUP && errno != EINVAL && errno != ENOTTY)
        return false;
#endif
    return ::fsync(descriptor) == 0;
}

bool syncParent(const QString &path)
{
    const auto parent = QFile::encodeName(QFileInfo(path).absolutePath());
    const int directory = ::open(parent.constData(), O_RDONLY | O_DIRECTORY | O_CLOEXEC | O_NOFOLLOW);
    if (directory < 0)
        return false;

    const bool synced = syncDescriptor(directory);
    ::close(directory);
    return synced;
}

bool savePrivateCopy(const QString &path, const QByteArray &bytes)
{
    if (QFileInfo::exists(path))
        return readOwnedFile(path, MaximumDescriptorBytes, true, false) == bytes && syncParent(path);

    QTemporaryFile output(path + ".XXXXXX");
    if (!output.open() || !output.setPermissions(QFileDevice::ReadOwner | QFileDevice::WriteOwner)
        || output.write(bytes) != bytes.size() || !output.flush() || !syncDescriptor(output.handle()))
        return false;

    // A same-directory hard link publishes the complete file without
    // replacing a competing writer. The temporary name is removed on exit.
    if (::link(QFile::encodeName(output.fileName()).constData(), QFile::encodeName(path).constData()) != 0
        && errno != EEXIST)
        return false;
    return readOwnedFile(path, MaximumDescriptorBytes, true, false) == bytes && syncParent(path);
}

bool swapPrivateFile(const QString &path, const QByteArray &expected, const QByteArray &replacement)
{
    if (readOwnedFile(path, MaximumDescriptorBytes, true, false) != expected)
        return false;
    if (expected == replacement)
        return true;

    QSaveFile output(path);
    output.setDirectWriteFallback(false);
    return output.open(QIODevice::WriteOnly)
        && output.setPermissions(QFileDevice::ReadOwner | QFileDevice::WriteOwner)
        && output.write(replacement) == replacement.size() && output.flush() && syncDescriptor(output.handle())
        && readOwnedFile(path, MaximumDescriptorBytes, true, false) == expected && output.commit();
}

// Replace only selected JSON string tokens, from right to left so offsets
// stay valid. Package data, formatting and numeric literals remain opaque.
bool rewriteFields(QByteArray &bytes, const QMap<QStringList, QString> &changes)
{
    QMap<QStringList, StringToken> tokens;
    if (!uniqueObjectKeys(bytes, &tokens))
        return false;

    QMap<qsizetype, QStringList> offsets;
    for (auto it = changes.cbegin(); it != changes.cend(); ++it) {
        if (!tokens.contains(it.key()))
            return false;
        offsets.insert(tokens.value(it.key()).start, it.key());
    }

    auto it = offsets.cend();
    while (it != offsets.cbegin()) {
        --it;
        const auto token = tokens.value(it.value());
        const auto encoded = QJsonDocument(QJsonArray{changes.value(it.value())}).toJson(QJsonDocument::Compact);
        bytes.replace(token.start, token.length, encoded.mid(1, encoded.size() - 2));
    }
    return true;
}

struct UpgradePlan {
    NativeWorkerHostDescriptor owner;
    QByteArray host;
    QByteArray cli;
    QMap<QString, QByteArray> templates;
    QSet<QString> visited;

    bool prepare(const QString &path, const QByteArray &expected, QByteArray &replacement, QString &error, int depth = 0)
    {
        if (depth > 8 || visited.size() >= 32 || visited.contains(path)) {
            error = "Repeated or overly deep native template reference. Review package dependencies.";
            return false;
        }
        visited.insert(path);

        QByteArray bytes;
        const auto current = parseOwnedDescriptor(path, bytes, error);
        if (!current)
            return false;
        error = "Native descriptor, template or package identity changed. Reapproval required.";
        if (sha256(bytes) != expected || current->modulePath != owner.modulePath
            || current->moduleSha256 != owner.moduleSha256 || current->cliPath != owner.cliPath
            || current->stateDirectory != owner.stateDirectory || current->trust != owner.trust
            || current->teamIdentifier != owner.teamIdentifier || current->hostSha256 != owner.hostSha256
            || current->cliSha256 != owner.cliSha256
            || (!current->package.isEmpty() && (current->package != owner.package || current->packageVersion != owner.packageVersion)))
            return false;

        replacement = bytes;
        QMap<QStringList, QString> changes;
        if (owner.cliSha256 != cli)
            changes.insert({"cli", "sha256"}, QString::fromLatin1(cli));
        if (owner.trust == NativeWorkerHostDescriptor::Trust::ReviewAdhoc && owner.hostSha256 != host)
            changes.insert({"trust", "host_sha256"}, QString::fromLatin1(host));

        auto expectedObject = QJsonDocument::fromJson(bytes).object();
        auto expectedCli = expectedObject.value("cli").toObject();
        expectedCli["sha256"] = QString::fromLatin1(cli);
        expectedObject["cli"] = expectedCli;
        if (owner.trust == NativeWorkerHostDescriptor::Trust::ReviewAdhoc) {
            auto trust = expectedObject.value("trust").toObject();
            trust["host_sha256"] = QString::fromLatin1(host);
            expectedObject["trust"] = trust;
        }

        auto profile = expectedObject.value("profile").toObject();
        for (const auto &key : current->templateKeys) {
            const auto reference = profile.value(key).toObject();
            const auto child = reference.value("path").toString();
            const auto pin = reference.value("sha256").toString().toLatin1();
            if (!exactFields(reference, {"path", "sha256"}) || !digest(pin))
                return false;

            QByteArray updated;
            if (!prepare(child, pin, updated, error, depth + 1))
                return false;
            const auto updatedPin = sha256(updated);
            if (updatedPin == pin)
                continue;

            // Copy on write keeps old and shared template graphs usable.
            const auto destination = QFileInfo(child).dir().filePath("native-template-" + updatedPin + ".json");
            changes.insert({"profile", key, "path"}, destination);
            changes.insert({"profile", key, "sha256"}, QString::fromLatin1(updatedPin));
            profile[key] = QJsonObject{{"path", destination}, {"sha256", QString::fromLatin1(updatedPin)}};
            templates.insert(destination, updated);
        }
        expectedObject["profile"] = profile;
        return rewriteFields(replacement, changes) && replacement.size() <= MaximumDescriptorBytes
            && QJsonDocument(profile).toJson(QJsonDocument::Compact).size() <= DOCKPIPE_NATIVE_WORKER_PROFILE_LIMIT_V1
            && QJsonDocument::fromJson(replacement).object() == expectedObject;
    }
};
} // namespace
#endif

bool checkNativeWorkerUpgrade(const QString &path, const NativeWorkerImageReview &review, QString &error)
{
#if defined(Q_OS_UNIX)
    UpgradePlan plan{review.descriptor, review.hostHash, review.cliHash, {}, {}};
    QByteArray replacement;
    if (!plan.prepare(path, sha256(review.original), replacement, error))
        return false;

    error.clear();
    return true;
#else
    Q_UNUSED(path);
    Q_UNUSED(review);
    error = "Native host upgrade unavailable.";
    return false;
#endif
}

bool upgradeNativeWorker(const QString &path, const NativeWorkerImageReview &review,
    const QByteArray &approvedHost, const QByteArray &approvedCli,
    const std::function<bool()> &activate, QString &error)
{
    error = "The approved installation changed. Inspect it again.";
#if defined(Q_OS_UNIX)
    if (!activate || !review.permitsRepair(approvedHost, approvedCli)
        || !verifyNativeWorkerHostFile(review.hostPath, approvedHost, true, error)
        || !verifyNativeWorkerHostFile(review.descriptor.cliPath, approvedCli, true, error)
        || !verifyNativeWorkerHostFile(review.descriptor.modulePath, review.descriptor.moduleSha256, false, error))
        return false;

    QLockFile lock(path + ".upgrade.lock");
    if (!lock.tryLock()) {
        error = "Registration is already being reconciled or cannot be locked.";
        return false;
    }

    UpgradePlan plan{review.descriptor, approvedHost, approvedCli, {}, {}};
    QByteArray replacement;
    if (!plan.prepare(path, sha256(review.original), replacement, error))
        return false;

    error = "Could not stage the native upgrade. Original registration retained.";
    for (auto entry = plan.templates.cbegin(); entry != plan.templates.cend(); ++entry) {
        QString admissionError;
        if (!savePrivateCopy(entry.key(), entry.value()) || !readNativeWorkerHostDescriptor(entry.key(), admissionError))
            return false;
    }

    const QString backup = path + ".previous-" + sha256(review.original);
    if (replacement != review.original && !savePrivateCopy(backup, review.original))
        return false;
    if (!swapPrivateFile(path, review.original, replacement))
        return false;

    // Once committed, even a directory sync failure needs guarded rollback.
    const bool published = replacement == review.original || syncParent(path);
    const auto admitted = readNativeWorkerHostDescriptor(path, error);
    if (published && admitted && admitted->cliSha256 == approvedCli
        && (admitted->trust == NativeWorkerHostDescriptor::Trust::Production || admitted->hostSha256 == approvedHost)
        && activate()) {
        error.clear();
        return true;
    }

    if (swapPrivateFile(path, replacement, review.original) && (replacement == review.original || syncParent(path)))
        error = "Activation unconfirmed. Previous registration restored. Verify service status and the matching app version.";
    else if (replacement == review.original)
        error = "Registration changed during activation. Check service status and review the current registration.";
    else
        error = "Could not confirm registration rollback. Check service status and recover the private backup at " + backup;
#else
    Q_UNUSED(path);
    Q_UNUSED(review);
    Q_UNUSED(approvedHost);
    Q_UNUSED(approvedCli);
    Q_UNUSED(activate);
#endif
    return false;
}
