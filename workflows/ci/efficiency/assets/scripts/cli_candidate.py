#!/usr/bin/env python3
"""Observe an exact Linux CLI build candidate through GitHub Actions."""
import argparse
from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import select
import shutil
import subprocess
import tempfile
import time
import zipfile
import zlib


WORKFLOW = '.github/workflows/ci.yml'
PREFIX = 'dockpipe-ci-linux-amd64-cli-v2-'
BINARY = 'dockpipe.bin'
MANIFEST = 'candidate.json'
MAX_ARTIFACT_BYTES = 64 * 1024 * 1024
MAX_MANIFEST_BYTES = 4096
MAX_PRODUCERS = 5
BUILD_INPUTS = ('go.mod', 'go.sum', 'go.work', 'go.work.sum', 'src/cmd', 'src/lib',
                'workflows/build/cli', 'workflows/shared', 'workflows/ci/efficiency', WORKFLOW)


class CandidateMiss(Exception):
    """A candidate whose inputs, contents, or producer cannot be verified."""


@dataclass(frozen=True)
class Identity:
    repository: str
    repository_id: int
    commit: str
    run_id: int
    attempt: int

    @classmethod
    def from_runner(cls):
        identity = cls(os.environ['GITHUB_REPOSITORY'], int(os.environ['GITHUB_REPOSITORY_ID']),
                       os.environ['GITHUB_SHA'], int(os.environ['GITHUB_RUN_ID']),
                       int(os.environ['GITHUB_RUN_ATTEMPT']))
        if (not re.fullmatch(r'[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+', identity.repository)
                or not re.fullmatch(r'[0-9a-f]{40}', identity.commit)):
            raise ValueError('Invalid GitHub repository or checkout identity')
        return identity


def artifact_name(fingerprint, attempt):
    return PREFIX + fingerprint + '-attempt-' + str(attempt)


def digest(stream):
    checksum = hashlib.sha256()
    for block in iter(lambda: stream.read(64 * 1024), b''):
        checksum.update(block)
    return checksum.hexdigest()


def file_digest(path):
    with path.open('rb') as stream:
        return digest(stream)


def command(*arguments, env=None):
    return subprocess.check_output(
        arguments, env=env, stderr=subprocess.DEVNULL, timeout=30,
    )


def verify_build_info(info, identity, go):
    settings = {setting['Key']: setting['Value'] for setting in info['Settings']}
    expected = {
        '-buildmode': 'exe',
        '-compiler': 'gc',
        '-trimpath': 'true',
        'CGO_ENABLED': '0',
        'GOARCH': 'amd64',
        'GOOS': 'linux',
        'GOAMD64': go['GOAMD64'],
        'vcs': 'git',
        'vcs.revision': identity.commit,
        'vcs.modified': 'false',
    }
    if (info.get('GoVersion') != go['GOVERSION'] or info.get('Path') != 'dockpipe/src/cmd'
            or any(settings.get(key) != value for key, value in expected.items())
            or any(settings.get(flag, 'false') != 'false' for flag in ('-race', '-asan', '-msan'))):
        raise CandidateMiss('fresh binary metadata does not match the expected build profile and clean VCS revision')


def fingerprint(identity, binary):
    if command('git', 'rev-parse', 'HEAD').decode().strip() != identity.commit:
        raise CandidateMiss('checkout SHA does not match the workflow')
    if command('git', 'status', '--porcelain=v1', '--untracked-files=normal'):
        raise CandidateMiss('checkout changed during the build')

    environment = dict(os.environ, CGO_ENABLED='0')
    for key in ('GOOS', 'GOARCH'):
        environment.pop(key, None)
    go = json.loads(command(
        'go', 'env', '-json', 'CGO_ENABLED', 'GOOS', 'GOARCH', 'GOAMD64', 'GOEXPERIMENT',
        'GOFLAGS', 'GOTOOLCHAIN', 'GOVERSION', 'GOROOT', 'GOTOOLDIR', 'GOWORK', 'GOMOD', 'GOSUMDB',
        'GOPRIVATE', 'GONOSUMDB',
        env=environment,
    ))
    if (go['GOOS'], go['GOARCH'], go['CGO_ENABLED'], go['GOTOOLCHAIN'], go['GOSUMDB']) != (
        'linux', 'amd64', '0', 'local', 'sum.golang.org'
    ):
        raise CandidateMiss('unsupported toolchain or dependency verification profile')
    if (go['GOFLAGS'] or go['GOPRIVATE'] or go['GONOSUMDB']
            or Path(go.pop('GOWORK')) != Path.cwd() / 'go.work'
            or Path(go.pop('GOMOD')) != Path.cwd() / 'go.mod'):
        raise CandidateMiss('unverified Go flags or workspace inputs')

    build_info = json.loads(command('go', 'version', '-m', '-json', str(binary), env=environment))
    verify_build_info(build_info, identity, go)

    go_root = Path(go.pop('GOROOT'))
    go_tools = Path(go.pop('GOTOOLDIR'))
    module_format = '{{.Path}}\t{{.Version}}\t{{.Main}}\t{{if .Replace}}replaced{{end}}'
    modules = command('go', 'list', '-m', '-f', module_format, 'all', env=environment).decode().splitlines()
    if any(line.endswith('\treplaced') for line in modules) or sum(
        line.endswith('\ttrue\t') for line in modules
    ) != 1:
        raise CandidateMiss('external or replacement module inputs')

    command('go', 'mod', 'verify', env=environment)

    source_paths = command('git', 'ls-files', '-z', '--', *BUILD_INPUTS).split(b'\0')
    source = {os.fsdecode(path): file_digest(Path(os.fsdecode(path))) for path in source_paths if path}
    tool_paths = [go_root / 'bin/go', go_root / 'go.env']
    tool_paths.extend(path for directory in (go_root / 'src', go_tools)
                      for path in directory.rglob('*') if path.is_file())
    tooling = {str(path.relative_to(go_root)): file_digest(path) for path in tool_paths}
    inputs = {
        'source': source,
        'tree': command('git', 'rev-parse', 'HEAD^{tree}').decode().strip(),
        'commit': identity.commit,
        'go_environment': go,
        'build_info': build_info,
        'go_toolchain': tooling,
        'modules': modules,
        'runner': [os.environ['ImageOS'], os.environ['ImageVersion'], platform.machine(), platform.release()],
        'profile': 'native linux/amd64; trimpath; stripped; version=dev; VCS on; no sanitizer',
    }
    return hashlib.sha256(json.dumps(inputs, sort_keys=True).encode()).hexdigest()


class Actions:
    def __init__(self, identity):
        self.repository = 'repos/' + identity.repository + '/actions'

    def read(self, endpoint):
        return json.loads(command('gh', 'api', self.repository + '/' + endpoint))

    def download(self, artifact_id, path):
        # Download to a private scratch file. Never extract or run candidate files.
        arguments = ['gh', 'api', f'{self.repository}/artifacts/{artifact_id}/zip']
        deadline = time.monotonic() + 30
        size = 0
        with path.open('wb') as archive, subprocess.Popen(
            arguments, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        ) as download:
            try:
                while select.select([download.stdout], [], [], max(0, deadline - time.monotonic()))[0]:
                    block = os.read(download.stdout.fileno(), 64 * 1024)
                    if not block:
                        break
                    size += len(block)
                    if size > MAX_ARTIFACT_BYTES:
                        raise CandidateMiss('downloaded archive exceeds the pilot limit')
                    archive.write(block)
                if download.wait(timeout=max(0, deadline - time.monotonic())):
                    raise CandidateMiss('GitHub could not deliver the candidate artifact')
            finally:
                if download.poll() is None:
                    download.kill()


def trusted_run(run, identity, attempt):
    return (
        run.get('path') in (WORKFLOW, WORKFLOW + '@refs/heads/dev')
        and run.get('event') == 'push'
        and run.get('head_branch') == 'dev'
        and run.get('head_sha') == identity.commit
        and run.get('status') == 'completed'
        and run.get('conclusion') == 'success'
        and run.get('run_attempt') == attempt
        and (run.get('repository') or {}).get('id') == identity.repository_id
        and (run.get('head_repository') or {}).get('id') == identity.repository_id
        and (run.get('repository') or {}).get('full_name', '').casefold() == identity.repository.casefold()
    )


def verify_archive(archive, artifact, expected_fingerprint, identity, run_id, attempt, fresh_digest):
    if archive.stat().st_size != artifact['size_in_bytes'] or 'sha256:' + file_digest(archive) != artifact['digest']:
        raise CandidateMiss('corrupt GitHub artifact archive')

    try:
        with zipfile.ZipFile(archive) as bundle:
            if sorted(bundle.namelist()) != sorted((BINARY, MANIFEST)):
                raise CandidateMiss('unexpected artifact archive entries')
            if not 0 < bundle.getinfo(MANIFEST).file_size <= MAX_MANIFEST_BYTES:
                raise CandidateMiss('invalid candidate manifest size')
            if not 0 < bundle.getinfo(BINARY).file_size <= MAX_ARTIFACT_BYTES:
                raise CandidateMiss('invalid candidate CLI size')

            manifest = json.loads(bundle.read(MANIFEST))
            if not isinstance(manifest, dict):
                raise CandidateMiss('invalid candidate manifest')
            if manifest.get('fingerprint') != expected_fingerprint:
                raise CandidateMiss('candidate build inputs differ')
            expected_producer = {
                'repository': identity.repository.lower(),
                'workflow': WORKFLOW,
                'commit': identity.commit,
                'run_id': run_id,
                'attempt': attempt,
                'ref_protected': True,
            }
            producer = manifest.get('producer')
            if not isinstance(producer, dict) or producer.get('ref_protected') is not True:
                raise CandidateMiss('candidate lacks protected dev producer evidence')
            if producer != expected_producer:
                raise CandidateMiss('candidate manifest producer differs from GitHub Actions')

            with bundle.open(BINARY) as candidate:
                checksum = digest(candidate)
            if checksum != manifest.get('sha256'):
                raise CandidateMiss('corrupt candidate CLI checksum')
            if checksum != fresh_digest:
                raise CandidateMiss('candidate CLI differs from the fresh build')
    except (UnicodeError, ValueError, zipfile.BadZipFile, RuntimeError, NotImplementedError, zlib.error) as error:
        raise CandidateMiss('corrupt candidate archive contents') from error


def verify_candidate(actions, artifact, expected_fingerprint, identity, run_id, attempt, fresh_digest):
    producer = artifact.get('workflow_run') or {}
    if (producer.get('id'), producer.get('repository_id'), producer.get('head_repository_id'),
            producer.get('head_branch'), producer.get('head_sha')) != (
        run_id, identity.repository_id, identity.repository_id, 'dev', identity.commit
    ):
        raise CandidateMiss('untrusted artifact producer metadata')

    run = actions.read(f'runs/{run_id}/attempts/{attempt}')
    if run.get('id') != run_id or not trusted_run(run, identity, attempt):
        raise CandidateMiss('producer is not a successful same-repository dev push from CI')

    size = artifact.get('size_in_bytes', 0)
    if (type(size) is not int or not 0 < size <= MAX_ARTIFACT_BYTES
            or not re.fullmatch(r'sha256:[0-9a-f]{64}', artifact.get('digest') or '')):
        raise CandidateMiss('missing or invalid GitHub artifact digest or size')

    artifact_id = artifact.get('id')
    if type(artifact_id) is not int or artifact_id < 1:
        raise CandidateMiss('invalid GitHub artifact identity')
    with tempfile.TemporaryDirectory(prefix='dockpipe-ci-candidate-') as temp:
        archive = Path(temp) / 'candidate.zip'
        actions.download(artifact_id, archive)
        verify_archive(archive, artifact, expected_fingerprint, identity, run_id, attempt, fresh_digest)


def lookup(actions, identity, expected_fingerprint, fresh_digest):
    candidates = actions.read(
        f'workflows/ci.yml/runs?branch=dev&event=push&head_sha={identity.commit}&per_page={MAX_PRODUCERS}',
    )['workflow_runs']
    name = re.compile(re.escape(PREFIX) + r'([0-9a-f]{64})-attempt-([1-9][0-9]{0,5})')
    misses = []
    different_fingerprint = False
    for producer in candidates[:MAX_PRODUCERS]:
        run_id = producer.get('id')
        if type(run_id) is not int or run_id < 1:
            continue
        artifacts = actions.read(f'runs/{run_id}/artifacts?per_page=30')['artifacts']
        for artifact in artifacts:
            match = name.fullmatch(artifact.get('name') or '')
            if not match or artifact.get('expired') is not False:
                continue
            candidate_fingerprint, attempt_text = match.groups()
            if candidate_fingerprint != expected_fingerprint:
                different_fingerprint = True
                continue
            attempt = int(attempt_text)
            if (run_id, attempt) == (identity.run_id, identity.attempt):
                continue
            try:
                verify_candidate(actions, artifact, expected_fingerprint, identity, run_id, attempt, fresh_digest)
            except CandidateMiss as error:
                if str(error) not in misses:
                    misses.append(str(error))
            else:
                return f'verified match from run {run_id}, attempt {attempt}'

    if misses:
        return 'miss — ' + ', '.join(misses)
    if different_fingerprint:
        return 'miss — prior dev candidate build inputs differ'
    return 'miss — no exact candidate from a recent dev push'


def seal(bundle, binary, identity, build_fingerprint, checksum):
    bundle.mkdir()
    shutil.copyfile(binary, bundle / BINARY)
    manifest = {
        'fingerprint': build_fingerprint,
        'sha256': checksum,
        'producer': {
            'repository': identity.repository.lower(),
            'workflow': WORKFLOW,
            'commit': identity.commit,
            'run_id': identity.run_id,
            'attempt': identity.attempt,
            'ref_protected': True,
        },
    }
    (bundle / MANIFEST).write_text(json.dumps(manifest, sort_keys=True) + '\n', encoding='utf-8')


def prepare(binary, bundle):
    started = time.monotonic()
    try:
        identity = Identity.from_runner()
        if not 0 < binary.stat().st_size <= MAX_ARTIFACT_BYTES:
            raise CandidateMiss('fresh output size is outside the pilot limit')
        build_fingerprint = fingerprint(identity, binary)
        checksum = file_digest(binary)

        with open(os.environ['GITHUB_OUTPUT'], 'a', encoding='utf-8') as outputs:
            outputs.write(f'fingerprint={build_fingerprint}\nchecksum={checksum}\n')
            if (os.environ['GITHUB_EVENT_NAME'] == 'push'
                    and os.environ['GITHUB_REF'] == 'refs/heads/dev'
                    and os.environ.get('GITHUB_REF_PROTECTED') == 'true'):
                seal(bundle, binary, identity, build_fingerprint, checksum)
                outputs.write(f'artifact={artifact_name(build_fingerprint, identity.attempt)}\n')
    except CandidateMiss as error:
        report('miss — ' + str(error), '', started)
    except (KeyError, OSError, TypeError, ValueError, subprocess.SubprocessError):
        report('miss — build inputs or candidate staging unavailable', '', started)


def report(status, build_fingerprint, started):
    message = f'Linux CLI candidate: {status}. Fresh build kept and tests run independently.'
    if build_fingerprint:
        message += f' Fingerprint `{build_fingerprint}`.'
    message += f' Probe took {time.monotonic() - started:.2f}s.'
    with open(os.environ['GITHUB_STEP_SUMMARY'], 'a', encoding='utf-8') as summary:
        summary.write(message + '\n')
    print(message)


def observe(build_fingerprint, checksum):
    started = time.monotonic()
    if not all(re.fullmatch(r'[0-9a-f]{64}', value) for value in (build_fingerprint, checksum)):
        report('miss — fresh build receipt is invalid', '', started)
        return

    try:
        identity = Identity.from_runner()
        status = lookup(Actions(identity), identity, build_fingerprint, checksum)
    except (KeyError, OSError, TypeError, ValueError, subprocess.SubprocessError):
        status = 'miss — GitHub Actions lookup or download unavailable'

    report(status, build_fingerprint, started)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='command', required=True)
    preparation = commands.add_parser('prepare')
    preparation.add_argument('--binary', type=Path, required=True)
    preparation.add_argument('--bundle', type=Path, required=True)
    commands.add_parser('observe')
    arguments = parser.parse_args()

    if arguments.command == 'prepare':
        prepare(arguments.binary, arguments.bundle)
    else:
        observe(os.environ.get('DOCKPIPE_CLI_FINGERPRINT', ''), os.environ.get('DOCKPIPE_CLI_CHECKSUM', ''))


if __name__ == '__main__':
    main()
