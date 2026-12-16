#include "NativeRegistration.h"

#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QJsonArray>
#include <QJsonDocument>
#include <QProcess>
#include <QRegularExpression>
#include <QThread>
#include <QStandardPaths>
#ifdef Q_OS_MACOS
#include <unistd.h>
#endif

namespace {
/// Timeout is in milliseconds. Kill on timeout or output above 256 KiB.
/// Missing executable, start failure, abnormal/nonzero exit or exceeded limits
/// return nullopt. Successful commands may return an engaged empty buffer.
std::optional<QByteArray> execute(const QString &program, const QStringList &arguments, int timeout = 3000)
{
    if (program.isEmpty())
        return std::nullopt;

    QProcess child;
    child.setStandardInputFile(QProcess::nullDevice());
    child.setStandardErrorFile(QProcess::nullDevice());
    constexpr qint64 maximumOutput = 262144;
    QObject::connect(&child, &QProcess::readyReadStandardOutput, &child, [&child] {
        if (child.bytesAvailable() > maximumOutput)
            child.kill();
    });
    child.start(program, arguments);
    if (!child.waitForFinished(timeout)) {
        child.kill();
        child.waitForFinished(1000);
        return std::nullopt;
    }
    if (child.exitStatus() != QProcess::NormalExit || child.exitCode() != 0 || child.bytesAvailable() > maximumOutput)
        return std::nullopt;
    return child.readAllStandardOutput();
}

#ifdef Q_OS_MACOS
QString systemTool(const QString &name)
{
    const size_t length = ::confstr(_CS_PATH, nullptr, 0);
    if (!length)
        return {};
    QByteArray paths(length, 0);
    if (::confstr(_CS_PATH, paths.data(), length) != length)
        return {};
    const auto directories = QString::fromLocal8Bit(paths.constData()).split(':', Qt::SkipEmptyParts);
    if (directories.isEmpty())
        return {};
    return QStandardPaths::findExecutable(name, directories);
}

QString domain()
{
    return QStringLiteral("gui/%1").arg(::geteuid());
}

QString target(const QString &label)
{
    return domain() + '/' + label;
}

std::optional<NativeRegistration> inspect(const QFileInfo &file)
{
    if (!file.isFile() || file.ownerId() != ::geteuid() || file.absoluteFilePath() != file.canonicalFilePath()
        || file.size() > 32768 || file.permissions().testAnyFlags(QFile::WriteGroup | QFile::WriteOther))
        return std::nullopt;

    QFile source(file.absoluteFilePath());
    if (!source.open(QIODevice::ReadOnly))
        return std::nullopt;
    NativeRegistration result;
    result.plist = source.read(32769);
    if (result.plist.size() > 32768 || !result.plist.contains("--native-worker-host"))
        return std::nullopt;

    const auto data = execute(systemTool("plutil"), {"-convert", "json", "-o", "-", file.absoluteFilePath()});
    const auto job = QJsonDocument::fromJson(data.value_or(QByteArray())).object();
    result.label = job.value("Label").toString();
    static const QRegularExpression leaf("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}\\z");
    if (!leaf.match(result.label).hasMatch() || file.completeBaseName() != result.label)
        return std::nullopt;

    const auto args = job.value("ProgramArguments").toArray();
    if (args.size() != 4 || args.at(1) != "--native-worker-host" || args.at(2) != "--request")
        return std::nullopt;
    result.request = args.at(3).toString();
    const auto host = QFileInfo(QCoreApplication::applicationFilePath()).canonicalFilePath();
    if (host.isEmpty() || args.at(0) != host || job.value("Program").toString(host) != host) {
        result.problem = "Open the Dockpipe installation named in this registration to inspect it.";
        return result;
    }

    result.images = inspectNativeWorkerImages(result.request, host, bundledNativeWorkerCli(), result.problem);
    if (!result.images)
        return result;

    const auto &images = *result.images;
    const auto printed = execute(systemTool("launchctl"), {"print", target(result.label)});
    const auto disabled = execute(systemTool("launchctl"), {"print-disabled", domain()});
    result.checkLaunchAgent(file.absoluteFilePath(), host, QString::fromUtf8(printed.value_or(QByteArray())),
        QString::fromUtf8(disabled.value_or(QByteArray())));
    if (!result.problem.isEmpty())
        return result;
    // A one-shot request must never become a background job just because
    // an installation changed.
    result.automaticRestart = result.automaticRestart && (!job.value("KeepAlive").toObject().isEmpty()
        || job.value("KeepAlive").toBool());
    if (!images.moduleMatches)
        result.problem = "The native module changed. Reinstall or reapprove its package before upgrading.";
    else if (!verifyNativeWorkerInstallation(images.descriptor, host))
        result.problem = "Signing policy failed. Verify the installation and package publisher.";
    return result;
}
#endif
} // namespace

void NativeRegistration::checkLaunchAgent(const QString &file, const QString &host,
    const QString &status, const QString &overrides)
{
    problem.clear();
    const auto field = [&](const QString &name) {
        return QRegularExpression("^\\t" + name + " = ([^\\n]+)$", QRegularExpression::MultilineOption)
            .match(status).captured(1);
    };
    jobStatus = field("state");
    automaticRestart = jobStatus == "running" || field("last exit code") == "2";
    if (!jobStatus.isEmpty() && !field("last exit code").isEmpty())
        jobStatus += " · last exit " + field("last exit code");

    const QRegularExpression setting("^\\s*\"" + QRegularExpression::escape(label)
        + "\"\\s*=>\\s*(disabled|enabled|true|false)\\s*[,;]?$");
    enabled = overrides.contains("disabled services") && overrides.trimmed().endsWith('}');
    for (const auto &line : overrides.split('\n')) {
        if (!line.contains('"' + label + '"'))
            continue;
        const auto value = setting.match(line).captured(1);
        if (value != "enabled" && value != "false")
            enabled = false;
    }
    const auto arguments = QStringList{host, "--native-worker-host", "--request", request};
    const auto expected = QStringLiteral("\targuments = {\n\t\t") + arguments.join("\n\t\t") + "\n\t}";
    if (!enabled)
        problem = "LaunchAgent disabled or enablement unknown. Check the service before repair.";
    else if (field("path") != file || field("program") != host
        || !status.contains(expected) || jobStatus.isEmpty())
        problem = "Loaded LaunchAgent identity could not be verified. Check its registration.";
}

bool NativeRegistration::sameSelection(const NativeRegistration &other) const
{
    return images && other.images && other.problem.isEmpty() && label == other.label
        && request == other.request && plist == other.plist && images->original == other.images->original
        && images->hostPath == other.images->hostPath && images->hostHash == other.images->hostHash
        && images->cliHash == other.images->cliHash;
}

QList<NativeRegistration> discoverNativeRegistrations(const std::function<bool()> &cancelled)
{
    QList<NativeRegistration> results;
#ifdef Q_OS_MACOS
    const QDir agents(QDir::home().filePath("Library/LaunchAgents"));
    for (const auto &file : agents.entryInfoList({"*.plist"}, QDir::Files | QDir::NoSymLinks)) {
        if (cancelled && cancelled())
            break;
        if (auto registration = inspect(file))
            results.append(*registration);
    }
#endif
    return results;
}

QJsonObject nativeWorkerDiagnostic(const NativeWorkerImageReview &review, const QString &command)
{
    QString error;
    if (!verifyNativeWorkerHostFile(review.descriptor.cliPath, review.cliHash, true, error))
        return {};

    const auto result = execute(review.descriptor.cliPath, {"remote", command,
        "--state", review.descriptor.stateDirectory, "--auth", "never"}, 13000);
    return QJsonDocument::fromJson(result.value_or(QByteArray())).object();
}

bool NativeRegistration::needsUpgrade() const
{
    return images && (!images->hostMatches() || !images->cliMatches());
}

NativeRegistration verifyNativeRegistration(const NativeRegistration &selected, const NativeRelease &release)
{
    NativeRegistration result = selected;
    result.distributionVerified = false;
    if (!result.images || !result.problem.isEmpty() || !result.enabled)
        return result;

    const auto &images = *result.images;
    if (result.needsUpgrade()) {
        if (!release.error.isEmpty()) {
            result.problem = release.error;
            return result;
        }
        if (!images.permitsRepair(release.host, release.cli)) {
            result.problem = "Installed executable differs from the verified distribution. Reinstall Dockpipe.";
            return result;
        }
        result.release = release;
    } else {
        result.release = {images.hostHash, images.cliHash, {}};
    }

    if (!checkNativeWorkerUpgrade(result.request, images, result.problem))
        return result;
    result.distributionVerified = true;
    return result;
}

QStringList reconcileNativeRegistrations(const QList<NativeRegistration> &entries,
    const std::function<NativeRelease()> &resolve, const NativeActivation &activate,
    const std::function<bool()> &cancelled)
{
    QStringList reports;
    std::optional<NativeRelease> release;
    for (const auto &entry : entries) {
        if (cancelled && cancelled())
            break;

        const auto prefix = entry.label + " · ";
        if (!entry.problem.isEmpty()) {
            reports.append(prefix + entry.problem);
            continue;
        }
        if (!entry.enabled || !entry.needsUpgrade())
            continue;
        if (!entry.automaticRestart) {
            reports.append(prefix + "Stopped service preserved. Review the registration in Connection settings.");
            continue;
        }

        if (!release)
            release = resolve();
        if (cancelled && cancelled())
            break;

        const auto verified = verifyNativeRegistration(entry, *release);
        if (!verified.distributionVerified) {
            reports.append(prefix + verified.problem);
            continue;
        }
        if (cancelled && cancelled())
            break;

        reports.append(prefix + activate(verified));
    }
    return reports;
}

QString upgradeRegisteredService(const NativeRegistration &selected, const std::function<bool()> &ready)
{
#ifdef Q_OS_MACOS
    const auto file = QDir(QDir::home().filePath("Library/LaunchAgents")).filePath(selected.label + ".plist");
    const auto current = inspect(QFileInfo(file));
    if (!ready || !selected.distributionVerified || !current || !selected.sameSelection(*current)
        || (selected.automaticRestart && !current->automaticRestart))
        return "Registration changed. Verify this installation again.";

    const auto &images = *current->images;
    const auto activate = [&] {
        const auto service = target(current->label);
        const auto manager = systemTool("launchctl");
        const auto before = execute(manager, {"print", service});
        const auto overrides = execute(manager, {"print-disabled", domain()});
        if (!before || !overrides)
            return false;
        NativeRegistration loaded = *current;
        loaded.checkLaunchAgent(file, images.hostPath, QString::fromUtf8(*before), QString::fromUtf8(*overrides));
        QFile plist(file);
        if (!loaded.problem.isEmpty() || (selected.automaticRestart && !loaded.automaticRestart)
            || !plist.open(QIODevice::ReadOnly) || plist.read(32769) != selected.plist)
            return false;
        const QRegularExpression pidField("^\\tpid = ([0-9]+)$", QRegularExpression::MultilineOption);
        const auto previousPid = pidField.match(QString::fromUtf8(*before)).captured(1);
        // launchd has no atomic restart-if-running operation. Narrow the
        // stop race by checking the selected process immediately before restart.
        if (selected.automaticRestart) {
            const auto latest = execute(manager, {"print", service});
            if (!latest)
                return false;
            const auto output = QString::fromUtf8(*latest);
            if (pidField.match(output).captured(1) != previousPid
                || (!previousPid.isEmpty() && !output.contains("\tstate = running\n"))
                || (previousPid.isEmpty() && !output.contains("\tlast exit code = 2\n")))
                return false;
        }
        if (!execute(manager, {"kickstart", "-k", service}))
            return false;

        // An immediate exit or a new PID during the stability check is a
        // failed activation, even if launchctl accepted the request.
        QString pid;
        for (int sample = 0; sample < 3; ++sample) {
            QThread::msleep(1000);
            const auto state = execute(manager, {"print", service});
            const auto output = QString::fromUtf8(state.value_or(QByteArray()));
            const auto match = pidField.match(output);
            if (!output.contains("\tstate = running\n") || !match.hasMatch()
                || match.captured(1) == previousPid || (!pid.isEmpty() && pid != match.captured(1)))
                return false;
            pid = match.captured(1);
        }
        if (!ready())
            return false;

        const auto finalState = execute(manager, {"print", service});
        const auto output = QString::fromUtf8(finalState.value_or(QByteArray()));
        return output.contains("\tstate = running\n") && pidField.match(output).captured(1) == pid;
    };

    QString error;
    if (!upgradeNativeWorker(current->request, images, selected.release.host, selected.release.cli, activate, error))
        return error;
    return "Native package restarted and activation checks passed.";
#else
    Q_UNUSED(selected);
    Q_UNUSED(ready);
    return "Native LaunchAgent upgrades require macOS.";
#endif
}
