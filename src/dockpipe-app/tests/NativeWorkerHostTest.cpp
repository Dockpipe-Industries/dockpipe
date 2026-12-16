#include "DesktopRegistration.h"
#include "NativeWorkerHost.h"

#include <QCryptographicHash>
#include <QDir>
#include <QFile>
#include <QJsonDocument>
#include <QJsonObject>
#include <QTemporaryDir>
#include <QJsonArray>
#include <QtTest>
#include <sys/stat.h>

class NativeWorkerHostTest final : public QObject {
    Q_OBJECT
private:
    QTemporaryDir m_root;

    QString path(const QString &name) const { return QDir(QDir(m_root.path()).canonicalPath()).filePath(name); }

    void write(const QString &name, const QByteArray &content, mode_t mode)
    {
        QFile file(path(name));
        QVERIFY(file.open(QIODevice::WriteOnly));
        QCOMPARE(file.write(content), content.size());
        file.close();
        QCOMPARE(::chmod(QFile::encodeName(path(name)).constData(), mode), 0);
    }

    QJsonObject descriptor(bool preview = false) const
    {
        const auto hash = QCryptographicHash::hash(QByteArrayLiteral("owned fixture image"), QCryptographicHash::Sha256).toHex();
        const QJsonObject module{{"path", path("module")}, {"sha256", QString::fromLatin1(hash)}};
        const QJsonObject cli{{"path", path("cli")}, {"sha256", QString::fromLatin1(hash)}};
        const QJsonObject trust = preview ? QJsonObject{{"mode", "review-adhoc"}, {"host_sha256", QString(64, 'a')}}
                                         : QJsonObject{{"mode", "production"}, {"team_identifier", "ABCDE12345"}};
        return {{"schema", "dockpipe.native-worker-host/v1"}, {"module", module}, {"cli", cli},
            {"state_directory", QDir(m_root.path()).canonicalPath()}, {"profile", QJsonObject{{"opaque_operation", "fixture"}}}, {"trust", trust}};
    }

    std::optional<NativeWorkerHostDescriptor> admit(const QJsonObject &object, QString &error)
    {
        write("descriptor.json", QJsonDocument(object).toJson(), 0600);
        return readNativeWorkerHostDescriptor(path("descriptor.json"), error);
    }

private slots:
    void init()
    {
        QVERIFY(m_root.isValid());
        QCOMPARE(::chmod(QFile::encodeName(m_root.path()).constData(), 0700), 0);
        write("module", "owned fixture image", 0600);
        write("cli", "owned fixture image", 0700);
    }

    void modeArgumentsCannotFallThroughToGui()
    {
        auto parse = [](QList<QByteArray> values) {
            QList<char *> pointers;
            for (auto &value : values)
                pointers.append(value.data());
            return parseNativeWorkerHostArguments(pointers.size(), pointers.data());
        };
        QVERIFY(!parse({"DockPipe", "--version"}).requested);
        QVERIFY(!parse({"DockPipe", "--allow-second-instance"}).requested);
        QVERIFY(parse({"DockPipe", "--native-worker-host", "--request", "/private/owner.json"}).valid);
        for (const auto &arguments : QList<QList<QByteArray>>{
                 {"DockPipe", "--native-worker-host"},
                 {"DockPipe", "--native-worker-host", "--request", "relative.json"},
                 {"DockPipe", "--version", "--native-worker-host", "--request", "/private/owner.json"},
                 {"DockPipe", "--native-worker-host", "--request", "/private/owner.json", "--allow-second-instance"},
                 {"DockPipe", "--native-worker-host", "--native-worker-host", "/private/owner.json"}}) {
            const auto result = parse(arguments);
            QVERIFY(result.requested && !result.valid);
        }
    }

    void exactOwnedDescriptorPreservesOpaqueProfile()
    {
        for (bool preview : {false, true}) {
            QString error;
            const auto admitted = admit(descriptor(preview), error);
            QVERIFY2(admitted.has_value(), qPrintable(error));
            QCOMPARE(admitted->modulePath, path("module"));
            QCOMPARE(admitted->cliPath, path("cli"));
            QCOMPARE(admitted->profileJson, QByteArrayLiteral("{\"opaque_operation\":\"fixture\"}"));
            QCOMPARE(admitted->trust, preview ? NativeWorkerHostDescriptor::Trust::ReviewAdhoc : NativeWorkerHostDescriptor::Trust::Production);
        }
    }

    void repairBindsBothInstalledImagesAndPreservesProfile()
    {
        write("host", "new host", 0700);
        auto request = descriptor(true);
        request["cli"] = QJsonObject{{"path", path("cli")}, {"sha256", QString(64, 'b')}};
        QString error;
        QVERIFY(!admit(request, error));

        const auto file = path("descriptor.json");
        const auto review = inspectNativeWorkerImages(file, path("host"), path("cli"), error);
        QVERIFY2(review, qPrintable(error));
        QVERIFY(!review->hostMatches());
        QVERIFY(!review->cliMatches());
        QVERIFY(review->moduleMatches);
        QVERIFY(!upgradeNativeWorker(file, *review, review->hostHash, "wrong", [] { return true; }, error));

        write("host", "replaced", 0700);
        QVERIFY(!upgradeNativeWorker(file, *review, review->hostHash, review->cliHash, [] { return true; }, error));
        write("host", "new host", 0700);
        write("module", "different", 0600);
        QVERIFY(!upgradeNativeWorker(file, *review, review->hostHash, review->cliHash, [] { return true; }, error));
        write("module", "owned fixture image", 0600);
        write("descriptor.json", review->original + " ", 0600);
        QVERIFY(!upgradeNativeWorker(file, *review, review->hostHash, review->cliHash, [] { return true; }, error));

        write("descriptor.json", review->original, 0600);
        QVERIFY2(upgradeNativeWorker(file, *review, review->hostHash, review->cliHash, [] { return true; }, error), qPrintable(error));
        const auto admitted = readNativeWorkerHostDescriptor(file, error);
        QVERIFY(admitted);
        QCOMPARE(admitted->stateDirectory, review->descriptor.stateDirectory);
        QCOMPARE(admitted->profileJson, review->descriptor.profileJson);
        QCOMPARE(admitted->hostSha256, review->hostHash);
        QCOMPARE(admitted->cliSha256, review->cliHash);
        QVERIFY(!upgradeNativeWorker(file, *review, review->hostHash, review->cliHash, [] { return true; }, error));
    }

    void independentPackagesKeepOriginalTemplatesAndRollback()
    {
        write("host", "replacement host", 0700);
        auto legacy = descriptor(true);
        legacy["cli"] = QJsonObject{{"path", path("cli")}, {"sha256", QString(64, 'b')}};
        const auto originalTemplate = QJsonDocument(legacy).toJson();
        write("child.json", originalTemplate, 0600);
        const auto checksum = QCryptographicHash::hash(originalTemplate, QCryptographicHash::Sha256).toHex();
        const QJsonObject reference{{"path", path("child.json")}, {"sha256", QString::fromLatin1(checksum)}};
        auto first = legacy;
        first["profile"] = QJsonObject{{"virtual_display_host_template", reference}, {"opaque", QString(64, 'b')}};
        auto escaped = QJsonDocument(first).toJson();
        escaped.replace("child.json", "child\\u002ejson");
        escaped.replace(QByteArray(64, 'b'), QByteArray("\\u0062") + QByteArray(63, 'b'));
        write("first.json", escaped, 0600);

        auto second = legacy;
        second["schema"] = "dockpipe.native-worker-host/v2";
        second["profile"] = QJsonObject{{"render", reference}};
        QJsonObject requirements{{"package", "fixture.power"}, {"version", "7.3.2"}, {"sdk_major", 1},
            {"sdk_minor", 0}, {"abi", 1}, {"templates", QJsonArray{"render"}}};
        second["compatibility"] = requirements;
        const auto secondBytes = QJsonDocument(second).toJson();
        write("second.json", secondBytes, 0600);
        QString error;
        const auto a = inspectNativeWorkerImages(path("first.json"), path("host"), path("cli"), error);
        const auto b = inspectNativeWorkerImages(path("second.json"), path("host"), path("cli"), error);
        QVERIFY2(a && b, qPrintable(error));
        QCOMPARE(b->descriptor.packageVersion, "7.3.2");
        QVERIFY(checkNativeWorkerUpgrade(path("first.json"), *a, error));
        QVERIFY(checkNativeWorkerUpgrade(path("second.json"), *b, error));

        const auto read = [](const QString &file) {
            QFile input(file);
            if (!input.open(QIODevice::ReadOnly))
                return QByteArray();
            return input.readAll();
        };
        bool activated = false;
        const auto confirm = [&] {
            const auto root = QJsonDocument::fromJson(read(path("first.json"))).object();
            const auto profile = root.value("profile").toObject();
            const auto child = profile.value("virtual_display_host_template").toObject();
            const auto file = child.value("path").toString();
            activated = file != path("child.json") && profile.value("opaque") == QString(64, 'b')
                && QCryptographicHash::hash(read(file), QCryptographicHash::Sha256).toHex() == child.value("sha256").toString().toLatin1()
                && readNativeWorkerHostDescriptor(file, error).has_value();
            return activated;
        };
        QVERIFY2(upgradeNativeWorker(path("first.json"), *a, a->hostHash, a->cliHash, confirm, error), qPrintable(error));
        QVERIFY(activated);
        const auto upgraded = read(path("first.json"));
        bool tried = false;
        const auto reject = [&] {
            tried = readNativeWorkerHostDescriptor(path("second.json"), error).has_value();
            return false;
        };
        QVERIFY(!upgradeNativeWorker(path("second.json"), *b, b->hostHash, b->cliHash, reject, error));
        QVERIFY(tried);
        QVERIFY(error.contains("restored"));
        QCOMPARE(read(path("second.json")), secondBytes);
        QCOMPARE(read(path("child.json")), originalTemplate);
        QCOMPARE(read(path("first.json")), upgraded);

        write("child.json", originalTemplate + " ", 0600);
        tried = false;
        QVERIFY(!checkNativeWorkerUpgrade(path("second.json"), *b, error));
        QVERIFY(!upgradeNativeWorker(path("second.json"), *b, b->hostHash, b->cliHash, reject, error));
        QVERIFY(!tried);
        QCOMPARE(read(path("second.json")), secondBytes);
        for (const auto key : {"sdk_major", "sdk_minor", "abi"}) {
            auto incompatible = requirements;
            incompatible[key] = 2;
            second["compatibility"] = incompatible;
            write("incompatible.json", QJsonDocument(second).toJson(), 0600);
            QVERIFY(!inspectNativeWorkerImages(path("incompatible.json"), path("host"), path("cli"), error));
            QVERIFY(error.contains("reapprove"));
        }
    }

    void trustedDistributionRequiresExactTagSourceAndAssets()
    {
        const QString revision(40, 'a');
        const QString tag = "v2.3.4-staging.15.1." + revision.left(12);
        const NativeReleaseSource source{QUrl("https://api.invalid/releases/tags/" + tag),
            revision, "2.3.4", "darwin-arm64"};
        const QString archive = "dockpipe-desktop_2.3.4_darwin_arm64.zip";
        const QString manifestUrl = "https://distribution.invalid/release-manifest.json";
        const QJsonObject record{{"archive", archive}, {"archive_sha256", QString(64, 'b')},
            {"host_sha256", QString(64, 'c')}, {"cli_sha256", QString(64, 'd')}};
        QJsonObject catalog{{"schema", 1}, {"source_sha", revision}, {"artifact_class", "runtime"},
            {"version", "2.3.4"}, {"candidate", tag.mid(1)}, {"channel", "staging"},
            {"native_workers", QJsonObject{{"darwin-arm64", record}}}};
        auto data = QJsonDocument(catalog).toJson();
        const auto manifestHash = [&] {
            return "sha256:" + QString::fromLatin1(QCryptographicHash::hash(data, QCryptographicHash::Sha256).toHex());
        };
        QJsonObject manifest{{"name", "release-manifest.json"}, {"browser_download_url", manifestUrl},
            {"digest", manifestHash()}};
        QJsonObject zip{{"name", archive}, {"digest", "sha256:" + QString(64, 'b')}};
        QJsonObject release{{"target_commitish", revision}, {"tag_name", tag}, {"draft", false},
            {"prerelease", true}, {"assets", QJsonArray{manifest, zip}}};
        const auto fetch = [&](const QUrl &url, bool redirects) -> QByteArray {
            if (url == source.tagApi && !redirects)
                return QJsonDocument(release).toJson();
            if (url == QUrl(manifestUrl) && redirects)
                return data;
            return {};
        };

        auto valid = resolveNativeRelease(source, fetch);
        QVERIFY2(valid.error.isEmpty(), qPrintable(valid.error));
        QCOMPARE(valid.host, QByteArray(64, 'c'));
        QCOMPARE(valid.cli, QByteArray(64, 'd'));
        QVERIFY(!resolveNativeRelease(source, [](const QUrl &, bool) { return QByteArray(); }).error.isEmpty());
        data.append(' ');
        QVERIFY(!resolveNativeRelease(source, fetch).error.isEmpty());
        data.chop(1);
        release["target_commitish"] = QString(40, 'e');
        QVERIFY(!resolveNativeRelease(source, fetch).error.isEmpty());
        release["target_commitish"] = revision;
        release["assets"] = QJsonArray{manifest, zip, zip};
        QVERIFY(!resolveNativeRelease(source, fetch).error.isEmpty());
        release["assets"] = QJsonArray{manifest};
        QVERIFY(!resolveNativeRelease(source, fetch).error.isEmpty());

        catalog.remove("candidate");
        catalog.remove("channel");
        data = QJsonDocument(catalog).toJson();
        manifest["digest"] = manifestHash();
        release["assets"] = QJsonArray{manifest, zip};
        QVERIFY(!resolveNativeRelease(source, fetch).error.isEmpty());
        auto stable = source;
        stable.tagApi = QUrl("https://api.invalid/releases/tags/v2.3.4");
        release["tag_name"] = "v2.3.4";
        release["prerelease"] = false;
        const auto stableFetch = [&](const QUrl &url, bool redirects) {
            return fetch(url == stable.tagApi ? source.tagApi : url, redirects);
        };
        QVERIFY(resolveNativeRelease(stable, stableFetch).error.isEmpty());
        stable.platform = "darwin-amd64";
        QVERIFY(!resolveNativeRelease(stable, stableFetch).error.isEmpty());
    }

    void unattendedUpgradeSkipsDisabledAndRollsBackOnlyFailedPackage()
    {
        write("host", "replacement host", 0700);
        QList<NativeRegistration> entries;
        for (const QString &label : QStringList{"first", "second", "disabled", "stopped", "incompatible"}) {
            const auto directory = path(label);
            QVERIFY(QDir().mkpath(directory));
            QCOMPARE(::chmod(QFile::encodeName(directory).constData(), 0700), 0);
            auto request = descriptor(true);
            request["state_directory"] = directory;
            request["profile"] = QJsonObject{{"package", label}};
            request["cli"] = QJsonObject{{"path", path("cli")}, {"sha256", QString(64, 'b')}};
            write(label + ".json", QJsonDocument(request).toJson(), 0600);

            NativeRegistration entry;
            entry.label = label;
            entry.enabled = label != "disabled";
            entry.automaticRestart = label != "stopped";
            entry.request = path(label + ".json");
            entry.images = inspectNativeWorkerImages(entry.request, path("host"), path("cli"), entry.problem);
            QVERIFY(entry.images);
            if (label == "incompatible")
                entry.problem = "Incompatible SDK. Reapprove package.";
            entries.append(entry);
        }

        int requests = 0;
        QStringList attempts;
        NativeRelease release{entries.first().images->hostHash, entries.first().images->cliHash, {}};
        const auto resolve = [&] {
            ++requests;
            return release;
        };
        const auto activate = [&](const NativeRegistration &entry) {
            attempts.append(entry.label);
            QString error;
            upgradeNativeWorker(entry.request, *entry.images, entry.release.host, entry.release.cli,
                [&entry] { return entry.label == "first"; }, error);
            return error;
        };
        reconcileNativeRegistrations({}, resolve, activate);
        reconcileNativeRegistrations(entries.mid(2), resolve, activate);
        QCOMPARE(requests, 0);
        bool stopping = false;
        reconcileNativeRegistrations(entries, [&] {
            stopping = true;
            return release;
        }, activate, [&] { return stopping; });
        QVERIFY(attempts.isEmpty());

        const auto approved = release;
        release.error = "No release metadata";
        reconcileNativeRegistrations(entries, resolve, activate);
        release = approved;
        release.cli = QByteArray(64, '0');
        reconcileNativeRegistrations(entries, resolve, activate);
        QVERIFY(attempts.isEmpty());
        release = approved;
        requests = 0;
        const auto reports = reconcileNativeRegistrations(entries, resolve, activate);
        QCOMPARE(requests, 1);
        QCOMPARE(attempts, (QStringList{"first", "second"}));
        QVERIFY(reports.join(' ').contains("restored"));

        for (const auto &entry : entries) {
            QString error;
            const auto current = inspectNativeWorkerImages(entry.request, path("host"), path("cli"), error);
            QVERIFY(current);
            QCOMPARE(current->descriptor.stateDirectory, path(entry.label));
            QCOMPARE(current->descriptor.profileJson, entry.images->descriptor.profileJson);
            if (entry.label == "first") {
                QVERIFY(current->cliMatches() && current->hostMatches());
                auto complete = entry;
                complete.images = current;
                reconcileNativeRegistrations({complete}, resolve, activate);
                QCOMPARE(requests, 1);
            } else {
                QCOMPARE(current->original, entry.images->original);
            }
        }
    }

    void launchAgentRequiresExactLoadedArgumentsAndEnablement()
    {
        DesktopRegistration row;
        row.label = "fixture.desktop";
        row.request = path("profile with spaces");
        const auto plist = path(row.label + ".plist");
        const auto host = path("app executable");
        const auto status = QStringLiteral("\tpath = %1\n\tstate = not running\n\tprogram = %2\n"
            "\targuments = {\n\t\t%2\n\t\t--native-worker-host\n\t\t--request\n\t\t%3\n\t}\n\tlast exit code = 2\n")
            .arg(plist, host, row.request);
        const auto enabled = QStringLiteral("disabled services = {\n \"fixture.desktop\" => enabled\n}");
        row.checkLaunchAgent(plist, host, status, enabled);
        QVERIFY2(row.problem.isEmpty(), qPrintable(row.problem));
        QVERIFY(row.jobStatus.contains("last exit 2"));

        row.checkLaunchAgent(plist, host, status, QString(enabled).replace("enabled", "disabled"));
        QVERIFY(!row.problem.isEmpty());
        row.checkLaunchAgent(plist, host, status, {});
        QVERIFY(!row.problem.isEmpty());
        row.request = path("other profile");
        row.checkLaunchAgent(plist, host, status, enabled);
        QVERIFY(!row.problem.isEmpty());
    }

    void freshDesktopRequiresExactSelectionAndNewProvider()
    {
        DesktopRegistration selected;
        selected.images.emplace();
        selected.distributionVerified = true;
        selected.images->descriptor.profileJson = R"({"schema":"dockpipe.desktop.native.host/v1","operation":"worker"})";
        selected.images->descriptor.moduleSha256 = QByteArray(64, 'd');
        selected.readiness = {{"node", "shared"}, {"endpoint", "https://broker.invalid"},
            {"worker_fingerprint", "worker"}, {"broker_fingerprint", "broker"},
            {"provider_artifact", QString(64, 'd')}, {"verified", true}, {"view_granted", true},
            {"input_granted", true}, {"instance", QString(64, 'a')}};
        auto current = selected.readiness;
        current["view_ready"] = true;
        current["input_ready"] = true;
        QVERIFY(!selected.freshProvider(current));
        current["instance"] = QString(64, 'b');
        QVERIFY(selected.freshProvider(current));

        auto viewOnly = selected;
        viewOnly.readiness["input_granted"] = false;
        auto viewProvider = current;
        viewProvider["input_granted"] = false;
        viewProvider["input_ready"] = false;
        QVERIFY(viewOnly.freshProvider(viewProvider));

        for (const auto key : {"worker_fingerprint", "broker_fingerprint", "provider_artifact", "endpoint"}) {
            auto wrong = current;
            wrong[key] = "different";
            QVERIFY(!selected.freshProvider(wrong));
        }
        for (const auto key : {"view_ready", "input_ready", "input_granted", "verified"}) {
            auto wrong = current;
            wrong[key] = false;
            QVERIFY(!selected.freshProvider(wrong));
        }
    }

    void rejectsAuthorityAndResourceChanges()
    {
        const auto base = descriptor();
        QList<QJsonObject> invalid;
        auto object = base;
        object.insert("unexpected", true);
        invalid.append(object);
        object = base;
        object["profile"] = QStringLiteral("not an object");
        invalid.append(object);
        object = base;
        object["profile"] = QJsonObject{{"bytes", QString(DOCKPIPE_NATIVE_WORKER_PROFILE_LIMIT_V1, 'x')}};
        invalid.append(object);
        object = base;
        object["trust"] = QJsonObject{{"mode", "production"}, {"team_identifier", "wrong-team"}};
        invalid.append(object);
        object = base;
        object["trust"] = QJsonObject{{"mode", "review-adhoc"}};
        invalid.append(object);
        object = base;
        object["trust"] = QJsonObject{{"mode", "none"}, {"host_sha256", QString(64, 'a')}};
        invalid.append(object);
        object = base;
        auto module = object["module"].toObject();
        module["sha256"] = QString(64, 'f');
        object["module"] = module;
        invalid.append(object);
        for (const auto &candidate : invalid) {
            QString error;
            QVERIFY(!admit(candidate, error));
            QVERIFY(!error.isEmpty());
        }
    }

    void duplicateAuthorityAndEscapedAliasesAreRejected()
    {
        const auto compact = QJsonDocument(descriptor()).toJson(QJsonDocument::Compact);
        for (const auto &key : {QByteArrayLiteral("trust"), QByteArrayLiteral("tr\\u0075st")}) {
            auto duplicate = compact;
            duplicate.chop(1);
            duplicate += ",\"" + key + "\":{\"mode\":\"review-adhoc\",\"host_sha256\":\"" + QByteArray(64, 'a') + "\"}}";
            write("descriptor.json", duplicate, 0600);
            QString error;
            QVERIFY(!readNativeWorkerHostDescriptor(path("descriptor.json"), error));
        }
    }

    void rejectsSharedLinkedAndNonExecutableFiles()
    {
        QString error;
        QVERIFY(admit(descriptor(), error));
        QCOMPARE(::chmod(QFile::encodeName(path("descriptor.json")).constData(), 0644), 0);
        QVERIFY(!readNativeWorkerHostDescriptor(path("descriptor.json"), error));
        QCOMPARE(::chmod(QFile::encodeName(path("module")).constData(), 0660), 0);
        QVERIFY(!admit(descriptor(), error));
        write("module", "owned fixture image", 0600);
        QCOMPARE(::chmod(QFile::encodeName(path("cli")).constData(), 0600), 0);
        QVERIFY(!admit(descriptor(), error));
        write("cli", "owned fixture image", 0700);
        QFile::remove(path("module-link"));
        QVERIFY(QFile::link(path("module"), path("module-link")));
        auto linked = descriptor();
        auto module = linked["module"].toObject();
        module["path"] = path("module-link");
        linked["module"] = module;
        QVERIFY(!admit(linked, error));
        QCOMPARE(::chmod(QFile::encodeName(m_root.path()).constData(), 0755), 0);
        QVERIFY(!admit(descriptor(), error));
    }

    void signerPolicyNeverFallsBackOrDisablesValidation()
    {
        NativeWorkerHostDescriptor descriptor;
        descriptor.teamIdentifier = QStringLiteral("ABCDE12345");
        NativeWorkerHostSignature signature;
        signature.valid = true;
        signature.developerId = true;
        signature.hardenedRuntime = true;
        signature.teamIdentifier = descriptor.teamIdentifier;
        signature.identifier = QStringLiteral("com.dockpipe.launcher");
        QVERIFY(nativeWorkerHostSignatureAllowed(descriptor, signature, true));
        signature.teamIdentifier = QStringLiteral("OTHER12345");
        QVERIFY(!nativeWorkerHostSignatureAllowed(descriptor, signature, true));
        signature.teamIdentifier = descriptor.teamIdentifier;
        signature.hardenedRuntime = false;
        QVERIFY(!nativeWorkerHostSignatureAllowed(descriptor, signature, true));
        QVERIFY(nativeWorkerHostSignatureAllowed(descriptor, signature, false));
        signature.hardenedRuntime = true;
        signature.libraryValidationDisabled = true;
        QVERIFY(!nativeWorkerHostSignatureAllowed(descriptor, signature, true));
        signature.libraryValidationDisabled = false;
        signature.adhoc = true;
        QVERIFY(!nativeWorkerHostSignatureAllowed(descriptor, signature, true));
        descriptor.trust = NativeWorkerHostDescriptor::Trust::ReviewAdhoc;
        QVERIFY(nativeWorkerHostSignatureAllowed(descriptor, signature, true));
        signature.valid = false;
        QVERIFY(!nativeWorkerHostSignatureAllowed(descriptor, signature, true));
        signature.valid = true;
        signature.libraryValidationDisabled = true;
        QVERIFY(!nativeWorkerHostSignatureAllowed(descriptor, signature, true));
        signature.libraryValidationDisabled = false;
        signature.identifier = QStringLiteral("external.package.app");
        QVERIFY(!nativeWorkerHostSignatureAllowed(descriptor, signature, true));
    }

    void missingOrUnknownCleanupCannotBecomeSuccess()
    {
        DockpipeNativeWorkerResultV1 result{sizeof(result), DOCKPIPE_NATIVE_WORKER_SUCCESS_V1, 0};
        QVERIFY(!nativeWorkerHostResultIsClean(result));
        QCOMPARE(nativeWorkerHostResultExitCode(result), 1);
        result.cleanup_verified = 1;
        QVERIFY(nativeWorkerHostResultIsClean(result));
        QCOMPARE(nativeWorkerHostResultExitCode(result), 0);
        result.outcome = DOCKPIPE_NATIVE_WORKER_CANCELLED_V1;
        QCOMPARE(nativeWorkerHostResultExitCode(result), 130);
        result.outcome = DOCKPIPE_NATIVE_WORKER_FAILURE_V1;
        QCOMPARE(nativeWorkerHostResultExitCode(result), 1);
        result.outcome = 9;
        QVERIFY(!nativeWorkerHostResultIsClean(result));
        result.outcome = DOCKPIPE_NATIVE_WORKER_SUCCESS_V1;
        result.struct_size = 0;
        QVERIFY(!nativeWorkerHostResultIsClean(result));
    }
};

QTEST_APPLESS_MAIN(NativeWorkerHostTest)
#include "NativeWorkerHostTest.moc"
