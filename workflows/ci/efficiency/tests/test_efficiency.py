"""Test policy decisions and the CLI candidate with real Git and ZIP inputs."""
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import zipfile


sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'assets/scripts'))
import cli_candidate
import plan


@contextmanager
def working_directory(path):
    previous = Path.cwd()
    os.chdir(path)
    try:
        yield
    finally:
        os.chdir(previous)


def git(*arguments):
    return subprocess.check_output(['git', *arguments], stderr=subprocess.PIPE, text=True).strip()


class PlannerTests(unittest.TestCase):
    def test_stylesheet_scope_checks_the_verified_merge_diff_and_file_mode(self):
        path = 'src/dockpipe-app/resources/theme/dockpipe.qss'
        manifest = 'src/dockpipe-app/dockpipe-launcher.qrc'
        old = 'a' * 40
        topic = 'b' * 40
        candidate = 'c' * 40
        event = {'action': 'stacked', 'pull_request': {'base': {'sha': old}, 'head': {'sha': topic}}}

        def raw(path, mode='100644', status='M'):
            return f':100644 {mode} 1234567 1234568 {status}\0{path}\0'.encode()

        cases = (
            ('dev', 'pull_request', topic, [path], raw(path), True),
            ('dev', 'pull_request', old, [path], raw(path), False),
            ('dev', 'pull_request', topic, [path, manifest], raw(path) + raw(manifest), False),
            ('dev', 'pull_request', topic, [path], raw(path, '120000', 'T'), False),
            ('dev', 'pull_request', topic, [path], raw(path, '000000', 'D'), False),
            ('staging', 'pull_request', topic, [path], raw(path), False),
            ('master', 'pull_request', topic, [path], raw(path), False),
            ('codex/unknown', 'pull_request', topic, [path], raw(path), False),
            ('dev', 'push', topic, [path], raw(path), False),
        )
        for target, event_name, second_parent, paths, raw_changes, expected in cases:
            with self.subTest(target=target, event=event_name, parent=second_parent, paths=paths):
                answers = (candidate.encode(), f'{old} {second_parent}'.encode(),
                           ('\0'.join(paths) + '\0').encode(), raw_changes)
                with patch.object(plan, 'git', side_effect=answers), patch.dict(
                        os.environ, GITHUB_EVENT_NAME=event_name):
                    changed = plan.verified_changes('pull_request', event, candidate)
                    self.assertEqual(expected, plan.verified_style_edits(target, changed))

    def test_docs_only_retains_repository_checks(self):
        _, affected, _, unknown = plan.plan('dev', ['docs/runtime/artifacts.md'])

        self.assertEqual(plan.REPOSITORY_LANES, affected)
        self.assertFalse(unknown)

    def test_isolated_integration_test_retains_its_build_and_lint_dependencies(self):
        _, affected, _, unknown = plan.plan('dev', ['tests/integration-tests/test_detach.sh'])

        self.assertEqual(plan.REPOSITORY_LANES | {'linux-integration', 'linux-shellcheck'},
                         affected)
        self.assertFalse(unknown)

    def test_full_fallback_paths(self):
        for path in ('src/lib/domain/remote/job.go', 'src/lib/sdkassets/pipelang/sdk_test.go',
                     'src/lib/infrastructure/remote/connection_test.go', 'go.work.sum',
                     '.github/workflows/ci.yml'):
            with self.subTest(path=path):
                _, affected, _, unknown = plan.plan('dev', [path])
                self.assertEqual(plan.ALL_LANES, affected)
                self.assertFalse(unknown)

        for path in ('docs/fixtures/source.md', 'src/dockpipe-app/unknown.bin'):
            with self.subTest(path=path):
                _, affected, _, unknown = plan.plan('dev', ['README.md', path])
                self.assertEqual(plan.ALL_LANES, affected)
                self.assertEqual([path], unknown)

        self.assertEqual(plan.ALL_LANES, plan.plan('dev', [])[1])

    def test_promotion_and_manual_run_the_full_applicable_suite(self):
        for branch in ('staging', 'master', ''):
            with self.subTest(branch=branch):
                self.assertEqual(plan.ALL_LANES, plan.plan(branch, ['README.md'])[1])

    def test_report_quotes_path_and_identifies_a_false_negative(self):
        report = plan.summary('dev', ['docs/<details>.md'],
                              {'linux-runtime': 'failure'}, 'test', 'docs')

        self.assertIn('&lt;details&gt;', report)
        self.assertIn('**failure in an excluded lane**', report)

    def test_execution_requires_known_inputs_and_existing_integration_cases(self):
        with tempfile.TemporaryDirectory() as directory, working_directory(directory):
            case = Path('tests/integration-tests/test_detach.sh')
            case.parent.mkdir(parents=True)
            case.touch()
            go_test = Path('src/lib/domain/remote/job_test.go')
            go_test.parent.mkdir(parents=True)
            go_test.touch()
            shared_source = go_test.with_name('job.go')
            shared_source.touch()
            go_source = Path('src/lib/domain/namespace/namespace.go')
            go_source.parent.mkdir(parents=True)
            go_source.touch()
            environment_source = Path('src/lib/domain/environment/environment.go')
            environment_source.parent.mkdir(parents=True)
            environment_source.touch()

            self.assertEqual(('docs', []), plan.execution_scope('dev', ['README.md']))
            self.assertEqual(('integration', ['test_detach.sh']),
                             plan.execution_scope('dev', ['README.md', case.as_posix()]))
            self.assertEqual(('go', ['./src/lib/domain/remote']),
                             plan.execution_scope('dev', ['README.md', go_test.as_posix()]))
            self.assertEqual(('go-source', []),
                             plan.execution_scope('dev', [go_source.as_posix(), go_test.as_posix()]))
            self.assertEqual(('go-source', []),
                             plan.execution_scope('dev', [environment_source.as_posix()]))
            self.assertEqual(('full', []),
                             plan.execution_scope('dev', [environment_source.as_posix(), shared_source.as_posix()]))
            self.assertEqual(('full', []),
                             plan.execution_scope('staging', [environment_source.as_posix()]))
            self.assertEqual(('full', []),
                             plan.execution_scope('dev', [go_source.as_posix(), '.github/workflows/ci.yml']))
            self.assertEqual(('full', []), plan.execution_scope('dev', [shared_source.as_posix()]))
            self.assertEqual(('full', []),
                             plan.execution_scope('dev', [go_source.as_posix(), shared_source.as_posix()]))
            self.assertEqual(('full', []), plan.execution_scope('staging', [go_source.as_posix()]))
            self.assertEqual(('full', []),
                             plan.execution_scope('dev', [case.as_posix(), go_test.as_posix()]))
            _, go_affected, _, _ = plan.plan('dev', [go_test.as_posix()])
            self.assertEqual(plan.REPOSITORY_LANES | {'linux-runtime', 'windows-runtime'}, go_affected)


            for target in ('staging', 'master', ''):
                self.assertEqual(('full', []), plan.execution_scope(target, [case.as_posix()]))

            self.assertEqual(('full', []), plan.execution_scope('dev', []))
            self.assertEqual(('full', []), plan.execution_scope('dev', ['README.md', 'go.sum']))
            self.assertEqual(('full', []), plan.execution_scope('dev', ['README.md', 'tests/integration-tests/helpers.sh']))
            case.unlink()
            self.assertEqual(('full', []), plan.execution_scope('dev', [case.as_posix()]))
            go_source.unlink()
            self.assertEqual(('full', []), plan.execution_scope('dev', [go_source.as_posix()]))

    def test_audited_host_tests_keep_other_lanes_enabled(self):
        with tempfile.TemporaryDirectory() as directory, working_directory(directory):
            host_test = Path('src/lib/infrastructure/workspacegit/snapshot_test.go')
            domain_test = Path('src/lib/domain/namespace/namespace_test.go')
            for testcase in (host_test, domain_test):
                testcase.parent.mkdir(parents=True)
                testcase.touch()
            changed = ['README.md', host_test.as_posix(), domain_test.as_posix()]
            self.assertEqual(('go-tests', []), plan.execution_scope('dev', changed))
            self.assertEqual(plan.ALL_LANES, plan.plan('dev', changed)[1])
            self.assertNotIn('go-tests', plan.SELECTIVE_MODES)
            self.assertEqual({
                'dockpipe/src/lib/infrastructure/workspacegit': {'snapshot_test.go'},
                'dockpipe/src/lib/domain/namespace': {'namespace_test.go'},
            }, plan.host_runtime_test_inputs(changed))

            for target in ('staging', 'master', ''):
                self.assertEqual(('full', []), plan.execution_scope(target, changed))
            for extra in ('go.mod', 'src/lib/infrastructure/workspacegit/snapshot.go',
                          'src/lib/infrastructure/other/helper_test.go', 'docs/testdata/example.md'):
                self.assertEqual(('full', []), plan.execution_scope('dev', [*changed, extra]))
            host_test.unlink()
            self.assertEqual(('full', []), plan.execution_scope('dev', changed))

    def test_audited_test_selection_requires_each_file_in_the_platform_graph(self):
        owner = 'dockpipe/src/lib/infrastructure/remote'
        files = {owner: {'terminal_test.go', 'terminal_linux_test.go'}}
        package = {'ImportPath': owner, 'Match': ['./...'], 'Module': {'Main': True},
                   'TestGoFiles': ['terminal_linux_test.go'], 'XTestGoFiles': ['terminal_test.go']}

        def resolve():
            return plan.affected_go_packages(json.dumps(package), {}, files)

        self.assertEqual(['./src/lib/infrastructure/remote'], resolve())
        package['TestGoFiles'] = []
        self.assertEqual([], resolve())
        package['TestGoFiles'] = ['terminal_linux_test.go']
        package['Incomplete'] = True
        self.assertEqual([], resolve())

    def test_go_graph_selects_source_owners_and_transitive_test_consumers(self):
        source = 'dockpipe/src/lib/domain/remote'
        direct = 'dockpipe/src/lib/application'
        test_consumer = 'dockpipe/src/cmd'
        test_owner = 'dockpipe/src/lib/domain/other'
        independent = 'dockpipe/src/lib/independent'
        dotted_consumer = 'dockpipe/src/lib/consumer.test'
        module = {'Main': True}
        packages = [
            {'ImportPath': name, 'Match': ['./...'], 'Module': module}
            for name in (source, direct, test_consumer, test_owner, independent, dotted_consumer)
        ]
        packages[0]['GoFiles'] = ['source.go']
        packages[1]['Deps'] = [source]
        packages[3]['TestGoFiles'] = ['owner_test.go']
        packages.append({
            'ImportPath': f'{test_consumer}_test [{test_consumer}.test]',
            'ForTest': test_consumer,
            'Module': module,
            'Deps': [direct, source],
        })
        packages.extend((
            {'ImportPath': dotted_consumer + '.test', 'Module': module},
            {'ImportPath': f'{dotted_consumer}_test [{dotted_consumer}.test]',
             'ForTest': dotted_consumer, 'Module': module, 'Deps': [f'{source} [{dotted_consumer}.test]']},
        ))
        graph = '\n\n'.join(map(json.dumps, packages))
        sources = {source: {'source.go'}}
        self.assertEqual(['./src/cmd', './src/lib/application', './src/lib/consumer.test',
                          './src/lib/domain/other', './src/lib/domain/remote'],
                         plan.affected_go_packages(graph, sources, {test_owner: {'owner_test.go'}}))
        self.assertEqual([], plan.affected_go_packages(graph, {source + '/deleted': {'source.go'}}, {}))

        packages[0]['Incomplete'] = True
        incomplete_graph = '\n'.join(map(json.dumps, packages))
        self.assertEqual([], plan.affected_go_packages(incomplete_graph, sources, {}))

    @unittest.skipUnless(shutil.which('go'), 'The actual Go toolchain is needed for platform file selection')
    def test_verified_scope_requires_each_changed_file_on_the_runner_platform(self):
        with tempfile.TemporaryDirectory() as directory, working_directory(directory):
            Path('go.mod').write_text('module dockpipe\n\ngo 1.21\n')
            package = Path('src/lib/domain/environment')
            package.mkdir(parents=True)
            source = package / 'source.go'
            source.write_text('package environment\n')
            platform_source = package / 'source_windows.go'
            platform_source.write_text('package environment\n')
            test = package / 'example_windows_test.go'
            test.write_text('package environment\nimport "testing"\nfunc TestWindows(t *testing.T) {}\n')
            output = Path(directory) / 'output'
            environment = dict(DOCKPIPE_CI_GO=shutil.which('go'), GOTOOLCHAIN='local', GOWORK='off',
                               GOFLAGS='-buildvcs=false', CGO_ENABLED='0', GOARCH='amd64', GITHUB_OUTPUT=str(output),
                               GOCACHE=str(Path(directory) / 'go-cache'))
            for files, selection in (([test.as_posix()], 'go'),
                                     ([source.as_posix(), test.as_posix()], 'go-source'),
                                     ([platform_source.as_posix()], 'go-source'),
                                     ([source.as_posix(), platform_source.as_posix()], 'go-source')):
                for platform in ('linux', 'windows'):
                    with self.subTest(platform=platform, files=files):
                        with patch.dict(os.environ, dict(environment, GOOS=platform)), \
                             patch.object(plan, 'event_changes', return_value=('dev', files)), \
                             patch.object(sys, 'argv', ['plan.py', 'emit-verified']):
                            output.write_text('')
                            plan.main()
                        values = dict(line.split('=', 1) for line in output.read_text().splitlines())
                        if platform == 'linux':
                            self.assertEqual(dict(mode='full', selective='false', targets='', go_targets=''), values)
                        else:
                            self.assertEqual(values['mode'], selection)
                            self.assertEqual(values['selective'], 'true' if selection == 'go' else 'false')
                            self.assertEqual(values['go_targets'], './src/lib/domain/environment')
                            self.assertEqual(values['targets'], values['go_targets'] if selection == 'go' else '')

    def test_unusable_go_graph_falls_back_to_the_full_suite(self):
        with tempfile.TemporaryDirectory() as directory, working_directory(directory):
            source = Path('src/lib/domain/namespace/namespace.go')
            source.parent.mkdir(parents=True)
            source.touch()
            with patch.dict(os.environ, DOCKPIPE_CI_GO=sys.executable), \
                    patch.object(plan.subprocess, 'check_output', return_value='invalid Go graph'):
                self.assertEqual([], plan.go_test_scope('dev', [source.as_posix()]))


class IntegrationRunnerTests(unittest.TestCase):
    def test_selected_runner_retains_default_suite_and_rejects_invalid_paths(self):
        runner = Path(__file__).resolve().parents[4] / 'tests/integration-tests/run.sh'
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            tests = root / 'tests/integration-tests'
            tests.mkdir(parents=True)
            shutil.copyfile(runner, tests / 'run.sh')
            (tests / 'helpers.sh').touch()
            (tests / 'test_first.sh').write_text('echo FIRST_CASE\n')
            (tests / 'test_second.sh').write_text('echo SECOND_CASE\n')
            docker = root / 'docker'
            docker.write_text('#!/bin/sh\nexit 0\n')
            docker.chmod(0o700)

            env = dict(os.environ, PATH=str(root) + os.pathsep + os.environ['PATH'], TMPDIR=str(root), ACT='')
            command = ['bash', str(tests / 'run.sh')]
            full = subprocess.run(command, env=env, capture_output=True, text=True, check=True)
            selected = subprocess.run(command + ['test_second.sh'], env=env, capture_output=True,
                                      text=True, check=True)
            invalid = subprocess.run(command + ['../test_first.sh'], env=env, capture_output=True,
                                     text=True, check=False)

            self.assertIn('FIRST_CASE', full.stdout)
            self.assertIn('SECOND_CASE', full.stdout)
            self.assertNotIn('FIRST_CASE', selected.stdout)
            self.assertIn('SECOND_CASE', selected.stdout)
            self.assertEqual(2, invalid.returncode)
            self.assertIn('Invalid integration test selection', invalid.stderr)

            # Shorten only the actual GNU timer to reproduce termination without
            # shortening the production timeout or mocking its exit status.
            timer = shutil.which('timeout') or shutil.which('gtimeout')
            if timer is None:
                return
            timeout = root / 'timeout'
            timeout.write_text(
                '#!/bin/sh\n'
                'if [ "$2" = 5m ]; then\n'
                '  shift 2\n'
                f'  exec "{timer}" --kill-after=1s 0.2s "$@"\n'
                'fi\n'
                f'exec "{timer}" "$@"\n'
            )
            timeout.chmod(0o700)
            (tests / 'test_first.sh').write_text("trap 'touch term-received' TERM\nsleep 30\n")
            summary = root / 'summary.md'
            timed = subprocess.run(command, env=dict(env, GITHUB_STEP_SUMMARY=str(summary)),
                                   capture_output=True, text=True, check=False, timeout=8)

            self.assertEqual(1, timed.returncode)
            self.assertTrue((root / 'term-received').is_file())
            self.assertIn('test_first.sh: timed out or killed (124)', timed.stdout)
            self.assertIn('SECOND_CASE', timed.stdout)
            self.assertIn('| `test_second.sh` |', summary.read_text())



class ComparisonTests(unittest.TestCase):
    def test_push_and_pr_compare_the_tested_candidate(self):
        with tempfile.TemporaryDirectory() as directory, working_directory(directory):
            git('init', '-b', 'dev')
            git('config', 'user.name', 'CI test')
            git('config', 'user.email', 'test@example.invalid')
            Path('README.md').write_text('base\n', encoding='utf-8')
            git('add', 'README.md')
            git('commit', '-m', 'base')
            initial = git('rev-parse', 'HEAD')

            git('checkout', '-b', 'feature')
            Path('README.md').write_text('feature\n', encoding='utf-8')
            git('commit', '-am', 'feature')
            feature = git('rev-parse', 'HEAD')

            git('checkout', 'dev')
            Path('LICENSE').write_text('base branch-only change\n', encoding='utf-8')
            git('add', 'LICENSE')
            git('commit', '-m', 'updated dev')
            base = git('rev-parse', 'HEAD')
            git('merge', '--no-ff', 'feature', '-m', 'tested merge')
            head = git('rev-parse', 'HEAD')

            pr = {'pull_request': {'base': {'sha': base}, 'head': {'sha': feature}}}
            self.assertEqual(['README.md'], plan.verified_changes('pull_request', pr, head))
            self.assertEqual(['LICENSE', 'README.md'], plan.verified_changes(
                'push', {'before': initial, 'after': head}, head,
            ))

            incorrect = {'pull_request': {'base': {'sha': initial}, 'head': {'sha': feature}}}
            self.assertFalse(plan.verified_changes('pull_request', incorrect, head))
            self.assertFalse(plan.verified_changes('push', {'before': initial, 'after': feature}, head))
            self.assertFalse(plan.verified_changes('push', {'before': '0' * 40, 'after': head}, head))
            self.assertFalse(plan.verified_changes('push', {'before': head, 'after': head}, head))
            with self.assertRaises(subprocess.SubprocessError):
                plan.verified_changes('push', {'before': 'f' * 40, 'after': head}, head)

            event = Path(directory) / 'event.json'
            output = Path(directory) / 'output'
            environment = dict(GITHUB_EVENT_NAME='pull_request', GITHUB_EVENT_PATH=str(event),
                               GITHUB_SHA=head, GITHUB_OUTPUT=str(output))
            for branch, expected in (('dev', 'docs'), ('staging', 'full'), ('master', 'full')):
                with self.subTest(branch=branch):
                    pr['pull_request']['base']['ref'] = branch
                    event.write_text(json.dumps(pr), encoding='utf-8')
                    output.write_text('', encoding='utf-8')
                    with patch.dict(os.environ, environment), patch.object(sys, 'argv', ['plan.py', 'emit']):
                        plan.main()
                    self.assertIn(f'mode={expected}\n', output.read_text(encoding='utf-8'))


class FakeActions:
    def __init__(self, artifact, archive, run):
        self.artifact = artifact
        self.archive = archive
        self.run = run
        self.downloaded = False

    def read(self, endpoint):
        if endpoint.startswith('workflows/ci.yml/runs?'):
            return {'workflow_runs': [{'id': self.run['id']}]}
        if endpoint.endswith('/artifacts?per_page=30'):
            return {'artifacts': [self.artifact]}
        if endpoint == f"runs/{self.run['id']}/attempts/1":
            return self.run
        raise AssertionError(endpoint)

    def download(self, artifact_id, destination):
        if artifact_id != self.artifact['id']:
            raise AssertionError(artifact_id)
        self.downloaded = True
        shutil.copyfile(self.archive, destination)


class CandidateTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.bundle = Path(self.temp.name) / 'archive.zip'
        self.identity = cli_candidate.Identity('owner/dockpipe', 245, 'a' * 40, 425, 2)
        self.fingerprint = 'b' * 64
        self.binary = b'Dockpipe test binary, never executed'
        self.checksum = hashlib.sha256(self.binary).hexdigest()
        self.manifest = {
            'fingerprint': self.fingerprint,
            'sha256': self.checksum,
            'producer': {
                'repository': 'owner/dockpipe',
                'workflow': cli_candidate.WORKFLOW,
                'commit': self.identity.commit,
                'run_id': 425,
                'attempt': 1,
                'ref_protected': True,
            },
        }
        self.run = {
            'id': 425, 'head_branch': 'dev', 'event': 'push', 'head_sha': self.identity.commit,
            'status': 'completed', 'conclusion': 'success', 'run_attempt': 1,
            'path': cli_candidate.WORKFLOW, 'repository': {'id': 245, 'full_name': 'owner/dockpipe'},
            'head_repository': {'id': 245},
        }

    def test_preparation_passes_digest_and_only_seals_protected_dev_pushes(self):
        root = Path(self.temp.name)
        binary = root / 'fresh'
        binary.write_bytes(self.binary)
        cases = (
            ('pull_request', 'refs/heads/dev', 'true', False),
            ('workflow_dispatch', 'refs/heads/dev', 'true', False),
            ('push', 'refs/heads/dev', 'true', True),
            ('push', 'refs/heads/dev', 'false', False),
            ('push', 'refs/heads/dev', None, False),
            ('push', 'refs/heads/staging', 'true', False),
        )
        for index, (event, branch, protection, sealed) in enumerate(cases):
            with self.subTest(event=event, branch=branch, protection=protection):
                outputs = root / f'outputs-{index}'
                bundle = root / f'bundle-{index}'
                environment = {
                    'GITHUB_OUTPUT': str(outputs),
                    'GITHUB_EVENT_NAME': event,
                    'GITHUB_REF': branch,
                }
                if protection is not None:
                    environment['GITHUB_REF_PROTECTED'] = protection
                with patch.dict(os.environ, environment, clear=True), \
                        patch.object(cli_candidate.Identity, 'from_runner', return_value=self.identity), \
                        patch.object(cli_candidate, 'fingerprint', return_value=self.fingerprint):
                    cli_candidate.prepare(binary, bundle)

                values = dict(line.split('=', 1) for line in outputs.read_text().splitlines())
                self.assertEqual(self.fingerprint, values['fingerprint'])
                self.assertEqual(self.checksum, values['checksum'])
                self.assertEqual(sealed, 'artifact' in values)
                self.assertEqual(sealed, bundle.exists())
                if sealed:
                    manifest = json.loads((bundle / cli_candidate.MANIFEST).read_text())
                    self.assertIs(manifest['producer']['ref_protected'], True)

    def test_observation_requires_a_valid_fresh_digest(self):
        with patch.object(cli_candidate, 'report') as report, \
                patch.object(cli_candidate, 'lookup') as lookup:
            cli_candidate.observe(self.fingerprint, 'invalid')

        self.assertIn('receipt is invalid', report.call_args.args[0])
        lookup.assert_not_called()

    def actions(self, artifact_name=None, binary=None, extra_entry=None):
        with zipfile.ZipFile(self.bundle, 'w') as archive:
            archive.writestr(cli_candidate.BINARY, binary if binary is not None else self.binary)
            archive.writestr(cli_candidate.MANIFEST, json.dumps(self.manifest))
            if extra_entry:
                archive.writestr(extra_entry, 'unexpected candidate entry')

        artifact = {
            'id': 569,
            'name': artifact_name or cli_candidate.artifact_name(self.fingerprint, 1),
            'expired': False,
            'size_in_bytes': self.bundle.stat().st_size,
            'digest': 'sha256:' + cli_candidate.file_digest(self.bundle),
            'workflow_run': {
                'id': self.run['id'],
                'repository_id': self.identity.repository_id,
                'head_repository_id': self.identity.repository_id,
                'head_branch': 'dev',
                'head_sha': self.identity.commit,
            },
        }
        return FakeActions(artifact, self.bundle, self.run)

    def lookup(self, actions):
        return cli_candidate.lookup(actions, self.identity, self.fingerprint, self.checksum)

    def test_fresh_binary_must_embed_the_clean_checkout_and_profile(self):
        values = {
            '-buildmode': 'exe', '-compiler': 'gc', '-trimpath': 'true', 'CGO_ENABLED': '0',
            'GOARCH': 'amd64', 'GOOS': 'linux', 'GOAMD64': 'v1', 'vcs': 'git',
            'vcs.revision': self.identity.commit, 'vcs.modified': 'false',
        }
        go = {'GOVERSION': 'go1.26.12', 'GOAMD64': 'v1'}

        def metadata(settings):
            return {
                'GoVersion': 'go1.26.12', 'Path': 'dockpipe/src/cmd',
                'Settings': [{'Key': name, 'Value': value} for name, value in settings.items()],
            }

        cli_candidate.verify_build_info(metadata(values), self.identity, go)
        for name, changed in (('vcs.modified', 'true'), ('vcs.revision', 'd' * 40), ('-asan', 'true')):
            with self.subTest(name=name), self.assertRaises(cli_candidate.CandidateMiss):
                cli_candidate.verify_build_info(metadata({**values, name: changed}), self.identity, go)

    def test_successful_exact_match_for_an_earlier_attempt(self):
        actions = self.actions()

        self.assertEqual('verified match from run 425, attempt 1', self.lookup(actions))
        self.assertTrue(actions.downloaded)

    def test_candidate_requires_explicit_protected_producer_evidence(self):
        for protection in (None, False, 'true', 1):
            with self.subTest(protection=protection):
                if protection is None:
                    self.manifest['producer'].pop('ref_protected', None)
                else:
                    self.manifest['producer']['ref_protected'] = protection
                self.assertIn('candidate lacks protected dev producer evidence', self.lookup(self.actions()))

    def test_missing_or_mismatched_build_inputs(self):
        actions = self.actions(artifact_name='unrelated')
        self.assertIn('no exact candidate', self.lookup(actions))

        actions = self.actions(artifact_name=cli_candidate.artifact_name('c' * 64, 1))
        self.assertIn('prior dev candidate build inputs differ', self.lookup(actions))
        self.assertFalse(actions.downloaded)

        self.manifest['fingerprint'] = 'c' * 64
        self.assertIn('candidate build inputs differ', self.lookup(self.actions()))

    def test_untrusted_run_is_rejected_before_downloading(self):
        for property_name, value in (
            ('conclusion', 'failure'), ('event', 'pull_request'), ('head_branch', 'staging'),
            ('path', '.github/workflows/other.yml'), ('head_repository', {'id': 456}),
        ):
            with self.subTest(property_name=property_name):
                actions = self.actions()
                actions.run = {**self.run, property_name: value}
                self.assertIn('producer is not a successful same-repository dev push from CI',
                              self.lookup(actions))
                self.assertFalse(actions.downloaded)

    def test_corrupt_archive_and_corrupt_binary_are_distinct(self):
        actions = self.actions()
        actions.artifact['digest'] = 'sha256:' + '0' * 64
        self.assertIn('corrupt GitHub artifact archive', self.lookup(actions))

        actions = self.actions(binary=b'corrupted')
        self.assertIn('corrupt candidate CLI checksum', self.lookup(actions))

    def test_archive_entries_and_sizes_are_bounded(self):
        actions = self.actions(extra_entry='../outside')
        self.assertIn('unexpected artifact archive entries', self.lookup(actions))

        actions = self.actions()
        actions.artifact['size_in_bytes'] = cli_candidate.MAX_ARTIFACT_BYTES + 1
        self.assertIn('missing or invalid GitHub artifact digest or size', self.lookup(actions))
        self.assertFalse(actions.downloaded)

    def test_candidate_bytes_also_have_to_match_the_fresh_build(self):
        self.binary = b'different but correctly sealed CLI'
        self.manifest['sha256'] = hashlib.sha256(self.binary).hexdigest()

        self.assertIn('candidate CLI differs from the fresh build', self.lookup(self.actions()))


if __name__ == '__main__':
    unittest.main()
