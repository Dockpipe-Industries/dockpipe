"""Keep runtime CI aligned with release qualification and compiler containment."""
import json
import os
import shlex
import sys
from pathlib import Path
from unittest.mock import patch
import subprocess
import tempfile
import unittest

import yaml


REPOSITORY = Path(__file__).resolve().parents[4]

import importlib.util
_contract_spec = importlib.util.spec_from_file_location(
    'workflow_contract_testing', REPOSITORY / 'workflows/shared/contract_testing.py')
_contracts = importlib.util.module_from_spec(_contract_spec)
_contract_spec.loader.exec_module(_contracts)


def expanded(command):
    return _contracts.expanded_run(REPOSITORY, command)


class RuntimeCITests(unittest.TestCase):
    def test_deb_smoke_requires_both_docker_success_and_help_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            package = root / 'dockpipe.deb'
            package.write_bytes(b'test package')
            docker = root / 'docker'
            docker.write_text(
                '#!/bin/sh\n'
                'cat >/dev/null\n'
                'printf "%s\\n" "$DOCKER_HELP"\n'
                'exit "$DOCKER_RESULT"\n'
            )
            docker.chmod(0o755)
            script = REPOSITORY / 'tests/unit-tests/test_deb_install.sh'
            cases = [
                ('0', 'Usage: dockpipe', 0, 'test_deb_install OK'),
                ('7', 'Usage: dockpipe', 1, 'Docker exited with status 7'),
                ('0', 'unexpected output', 1, 'did not emit help output'),
            ]
            for docker_result, output, status, message in cases:
                with self.subTest(docker_result=docker_result, output=output):
                    environment = dict(os.environ, PATH=f"{root}{os.pathsep}{os.environ['PATH']}",
                                       DOCKPIPE_DEB_PATH=str(package), DOCKER_RESULT=docker_result,
                                       DOCKER_HELP=output)
                    result = subprocess.run(['bash', str(script)], env=environment,
                                            capture_output=True, text=True, timeout=10)
                    self.assertEqual(result.returncode, status)
                    self.assertIn(message, result.stdout + result.stderr)

    def test_parallel_release_gate_uses_the_existing_test_entrypoints(self):
        base = REPOSITORY / 'workflows/ci/runtime'
        parallel = yaml.safe_load((base / 'regressions-release-parallel.yml').read_text())
        serial = yaml.safe_load((base / 'regressions-release.yml').read_text())
        tooling = yaml.safe_load((REPOSITORY / 'workflows/ci/workflow-contracts/config.yml').read_text())

        self.assertEqual(len(parallel['steps']), 1)
        group = parallel['steps'][0]['group']
        self.assertEqual(group['mode'], 'async')
        self.assertEqual(len(group['tasks']), 2)
        runtime_task, tooling_task = group['tasks']
        self.assertEqual(runtime_task['cmd'], serial['steps'][0]['cmd'])
        tooling_command = tooling['steps'][0]['cmd'].replace('python3', '/usr/bin/python3')
        self.assertEqual(tooling_task['cmd'], f'PATH="/usr/bin:$PATH" {tooling_command}')
        self.assertNotEqual(runtime_task['outputs'], tooling_task['outputs'])

    def test_dev_scope_executes_the_planner_from_the_comparison_base(self):
        ci = yaml.load((REPOSITORY / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        native = yaml.load((REPOSITORY / '.github/workflows/native-macos-symbols.yml').read_text(),
                           Loader=yaml.BaseLoader)
        scopes = [next(step for step in document['jobs'][job]['steps'] if step.get('id') == step_id)
                  for document, job, step_id in ((ci, 'test', 'scope_hint'),
                                                 (ci, 'test-windows', 'scope_hint'),
                                                 (native, 'host-version', 'scope'))]
        for scope in scopes[:2]:
            self.assertIn("github.base_ref == 'dev'", scope['if'])
            self.assertIn("github.ref == 'refs/heads/dev'", scope['if'])
            self.assertIn("github.ref_protected", scope['if'])
        self.assertEqual(scopes[2]['if'], "${{ github.event_name == 'pull_request' && github.base_ref == 'dev' }}")

        # Windows subprocess lookup may search the checkout for a bare git
        # command. Resolve the runner executable in Bash and pass its full path.
        windows_scope = scopes[1]['run']
        self.assertIn('git_bin="$(type -P git)"', windows_scope)
        self.assertIn('git_bin="$(cygpath -am "$git_bin")"', windows_scope)
        self.assertIn('[[ "$git_bin" == *.exe ]] || git_bin+=.exe', windows_scope)
        self.assertIn('DOCKPIPE_CI_GIT="$git_bin" python3 -I -B "$trusted_planner" emit', windows_scope)

        with tempfile.TemporaryDirectory() as directory:
            def git(*arguments):
                return subprocess.check_output(['git', *arguments], cwd=directory, text=True).strip()

            git('init', '-b', 'dev')
            planner = Path(directory) / 'workflows/ci/efficiency/assets/scripts/plan.py'
            planner.parent.mkdir(parents=True)
            planner.write_text('import html\nprint(html.unescape("&amp;"), "from comparison base")\n')
            git('add', str(planner))
            git('-c', 'user.name=CI test', '-c', 'user.email=ci@example.invalid',
                'commit', '-m', 'trusted planner fixture')
            base = git('rev-parse', 'HEAD')
            planner.write_text('raise SystemExit("PR-controlled planner was executed")\n')
            (Path(directory) / 'html.py').write_text('def unescape(value): return "checkout module"\n')

            for scope in scopes:
                with self.subTest(scope=scope['name']):
                    for revision, expected in ((base, '& from comparison base'),
                                               ('0' * 40, 'Full CI: the base commit has no available planner.')):
                        environment = dict(os.environ, CI_SCOPE_BASE=revision, RUNNER_OS='Linux',
                                           RUNNER_TEMP=directory, GITHUB_ENV=str(Path(directory) / 'env'))
                        result = subprocess.run(['bash', '-c', scope['run']], env=environment,
                                                cwd=directory, check=True, text=True, capture_output=True)
                        self.assertEqual(expected, result.stdout.strip())

    def test_scope_outputs_require_successful_verification(self):
        ci = yaml.load((REPOSITORY / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            output = root / 'output'
            go = root / 'go'
            go.write_text('#!/bin/sh\nexit 0\n')
            go.chmod(0o755)
            planner = root / 'dockpipe-ci-scope.py'
            scope = 'mode=go\nselective=true\ntargets=./src/lib/domain/namespace\n'
            planner.write_text(
                'import os\n'
                'from pathlib import Path\n'
                f'Path(os.environ["GITHUB_OUTPUT"]).write_text({scope!r}, encoding="utf-8")\n'
                'raise SystemExit(int(os.environ["FIXTURE_VERIFIER_EXIT"]))\n'
            )

            for job in ('test', 'test-windows'):
                step = next(step for step in ci['jobs'][job]['steps'] if step.get('id') == 'scope')
                self.assertEqual('${{ steps.scope_hint.outcome }}', step['env']['CI_SCOPE_HINT_OUTCOME'])
                for status, mode, verifier_exit, expected in (
                    ('failure', 'docs', '0', ''),
                    ('skipped', 'go', '0', ''),
                    ('success', 'docs', '0', 'mode=docs\nselective=true\ntargets=\n'),
                    ('success', 'go', '1', ''),
                    ('success', 'go', '0', scope),
                ):
                    with self.subTest(job=job, status=status, mode=mode, verifier_exit=verifier_exit):
                        output.write_text('', encoding='utf-8')
                        environment = dict(
                            os.environ, PATH=f"{root}{os.pathsep}{os.environ['PATH']}", RUNNER_OS='Linux',
                            RUNNER_TEMP=str(root), GITHUB_OUTPUT=str(output), CI_SCOPE_HINT_OUTCOME=status,
                            CI_SCOPE_HINT_MODE=mode, CI_SCOPE_HINT_SELECTIVE='true', CI_SCOPE_HINT_TARGETS='',
                            FIXTURE_VERIFIER_EXIT=verifier_exit,
                        )
                        subprocess.run(['bash', '-c', step['run']], env=environment, check=True,
                                       capture_output=True, text=True, timeout=10)
                        self.assertEqual(expected, output.read_text(encoding='utf-8'))

    def test_candidate_observer_executes_from_the_trusted_revision(self):
        ci = yaml.load((REPOSITORY / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        observer = ci['jobs']['cli-shadow']
        checkout, verify = observer['steps']
        self.assertEqual('${{ github.event.pull_request.base.sha || github.sha }}', checkout['with']['ref'])
        self.assertEqual('false', checkout['with']['persist-credentials'])
        self.assertEqual({'contents': 'read', 'actions': 'read'}, observer['permissions'])
        self.assertIn('python3 -I -B "$verifier" observe', verify['run'])

        protected_dispatch = ("github.event_name == 'workflow_dispatch' && "
                              "github.ref == 'refs/heads/dev' && github.ref_protected")
        self.assertIn(protected_dispatch, observer['if'])
        protected_push = "github.event_name == 'push' && github.ref == 'refs/heads/dev' && github.ref_protected"
        linux_steps = {step.get('id'): step for step in ci['jobs']['test']['steps']}
        self.assertIn(protected_dispatch, linux_steps['cli_shadow']['if'])
        self.assertIn(protected_push, observer['if'])
        self.assertIn(protected_push, linux_steps['cli_shadow']['if'])
        upload = next(step for step in ci['jobs']['test']['steps']
                      if step.get('name') == 'Retain the successful dev CLI candidate for shadow verification')
        self.assertIn(protected_push, upload['if'])
        self.assertNotIn('workflow_dispatch', linux_steps['scope_hint']['if'])

    def test_host_runtime_routes_execute_uncached_go_tests(self):
        ci = yaml.safe_load((REPOSITORY / '.github/workflows/ci.yml').read_text())
        cases = (
            ('push', '', '', ['./...']),
            ('pull_request', './src/lib/application ./src/cmd', '', ['./src/lib/application', './src/cmd']),
            ('pull_request', '', './src/lib/infrastructure/remote', ['./src/lib/infrastructure/remote']),
            ('pull_request', './src/cmd', './src/lib/engine', ['./src/lib/engine']),
            ('pull_request', '   ', '', ['./...']),
            ('workflow_dispatch', './src/cmd', './src/lib/engine', ['./...']),
        )
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            python = directory / 'python3'
            python.write_text('#!' + sys.executable + '\nimport json, sys\nprint(json.dumps(sys.argv[1:]))\n')
            python.chmod(0o755)
            for job in ('test', 'test-windows'):
                runtime = next(step for step in ci['jobs'][job]['steps'] if step.get('id') == 'runtime')
                self.assertEqual('true', runtime['env']['DOCKPIPE_CI_PRIORITIZE_GO_PACKAGES'])
                if job == 'test':
                    verifier = next(step for step in ci['jobs'][job]['steps'] if step.get('id') == 'scope')
                    self.assertEqual('1', verifier['env']['CGO_ENABLED'])
                    self.assertEqual(verifier['env']['CGO_ENABLED'], runtime['env']['CGO_ENABLED'])
                else:
                    pinned_setup = next(step for step in ci['jobs'][job]['steps']
                                        if step.get('uses', '').startswith('actions/setup-go@'))
                    self.assertNotIn('if', pinned_setup)
                for event, scoped, source, expected in cases:
                    with self.subTest(job=job, event=event, scoped=scoped, source=source):
                        environment = dict(os.environ, PATH=f"{directory}{os.pathsep}{os.environ['PATH']}",
                                           GITHUB_EVENT_NAME=event, CI_SCOPE_TARGETS=scoped,
                                           CI_SOURCE_TARGETS=source)
                        tested = subprocess.run(['bash', '-e', '-c', runtime['run']], env=environment,
                                                check=True, capture_output=True, text=True, timeout=10)
                        self.assertEqual(json.loads(tested.stdout), [
                            'workflows/shared/launch.py', 'workflows/ci/runtime/config.yml',
                            '--', '-count=1', *expected,
                        ])

    def test_cli_build_binds_git_metadata_to_a_linked_checkout(self):
        specification = importlib.util.spec_from_file_location(
            'cli_builder', REPOSITORY / 'workflows/build/cli/assets/scripts/build.py')
        builder = importlib.util.module_from_spec(specification)
        specification.loader.exec_module(builder)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            link = root / '.git'
            link.write_text('gitdir: example\n')
            git_dir = str(root / 'worktree-metadata')
            environment = {
                'GIT_DIR': 'parent-git-dir',
                'GIT_COMMON_DIR': 'parent-common-dir',
                'GIT_WORK_TREE': 'parent-work-tree',
                'GOTOOLCHAIN': 'local',
            }
            with patch.object(builder.subprocess, 'check_output', return_value=git_dir + '\n') as git:
                builder.bind_worktree_git(root, environment)

            self.assertEqual(git.call_args.args[0], ['git', 'rev-parse', '--absolute-git-dir'])
            self.assertEqual(git.call_args.kwargs['cwd'], root)
            self.assertEqual(environment['GIT_DIR'], git_dir)
            self.assertEqual(environment['GIT_WORK_TREE'], str(root))
            self.assertNotIn('GIT_COMMON_DIR', environment)
            self.assertEqual(environment['GOTOOLCHAIN'], 'local')

            link.unlink()
            link.mkdir()
            unchanged = {'GIT_DIR': 'caller-selected'}
            with patch.object(builder.subprocess, 'check_output') as git:
                builder.bind_worktree_git(root, unchanged)
                git.assert_not_called()
            self.assertEqual(unchanged, {'GIT_DIR': 'caller-selected'})

    def test_selector_qualifies_every_owned_runtime_package(self):
        workflow = yaml.safe_load((REPOSITORY / 'workflows/ci/runtime/config.yml').read_text())
        command = shlex.split(workflow['steps'][0]['cmd'])
        self.assertEqual(command, ['python3', 'workflows/shared/run.py', 'python3',
                                   'workflows/ci/core/assets/scripts/test.py'])
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'test').write_text(
                'import json, os, pathlib, sys\n'
                'pathlib.Path(os.environ["TEST_GO_ARGUMENTS"]).write_text(json.dumps(sys.argv[1:]))\n'
            )
            arguments = root / 'arguments'
            environment = dict(os.environ, DOCKPIPE_TEST_GO=sys.executable,
                               DOCKPIPE_SOURCE_ROOT=str(root), TEST_GO_ARGUMENTS=str(arguments))
            for options in ([], ['-p', '2', './src/lib/...']):
                environment['DOCKPIPE_ARGS_JSON'] = json.dumps(options)
                subprocess.run([sys.executable, str(REPOSITORY / command[1]), sys.executable,
                                str(REPOSITORY / command[3])], cwd=root, env=environment,
                               check=True, capture_output=True, text=True)
                self.assertEqual(json.loads(arguments.read_text()), ['-timeout=8m', *(options or ['./...'])])

    def test_host_and_nested_workflow_use_release_selector_and_pinned_tools(self):
        ci = yaml.load((Path(__file__).resolve().parents[4] / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        nested = yaml.load((Path(__file__).resolve().parents[4] / 'workflows/ci/test/config.yml').read_text(), Loader=yaml.BaseLoader)
        selector = 'python3 workflows/shared/launch.py workflows/ci/runtime/config.yml -- -count=1 "${packages[@]}"'
        for job in ("test", "test-windows"):
            steps = ci["jobs"][job]["steps"]
            runtime = next(step for step in steps if step.get("id") == "runtime")
            hint = next(step for step in steps if step.get("id") == "scope_hint")
            resolver = next(step for step in steps if step.get("id") == "scope")
            setup = next(step for step in steps if step.get("uses", "").startswith("actions/setup-go@"))
            self.assertLess(steps.index(hint), steps.index(setup))
            self.assertLess(steps.index(setup), steps.index(resolver))
            self.assertIn('dockpipe-ci-scope.py" emit-verified', resolver["run"])
            self.assertIn("go|go-source|go-tests)", resolver["run"])
            self.assertIn("steps.scope_hint.outputs.mode", resolver["env"]["CI_SCOPE_HINT_MODE"])
            for step in steps[steps.index(resolver) + 1:]:
                self.assertNotIn("scope_hint", step.get("if", ""))
            self.assertIn(selector, [line.strip() for line in runtime["run"].splitlines()])
            self.assertEqual(runtime["env"]["CI_SOURCE_TARGETS"], "${{ steps.scope.outputs.go_targets }}")
            self.assertEqual(runtime["env"]["CI_SCOPE_TARGETS"], "${{ steps.scope.outputs.targets }}")
            commands = [step.get("run", "") for step in steps]
            self.assertNotIn("go test ./...", "\n".join(commands))
        scan = next(step["cmd"] for step in nested["steps"] if step["id"] == "scan")
        self.assertIn("python3 workflows/ci/core/assets/scripts/test.py", scan)
        self.assertNotIn("go test ./...", scan)
        host = "\n".join(expanded(step.get("run", "")) for step in ci["jobs"]["test"]["steps"])
        for tool in ("honnef.co/go/tools/cmd/staticcheck@v0.7.0",
                     "golang.org/x/vuln/cmd/govulncheck@v1.7.0",
                     "github.com/securego/gosec/v2/cmd/gosec@v2.29.0"):
            self.assertIn(f"go install {tool}", host)
            self.assertIn(f"go install {tool}", scan)
        self.assertEqual(ci["env"]["GOTOOLCHAIN"], "local")
        self.assertEqual(nested["vars"]["GOTOOLCHAIN"], "local")

    def test_isolated_go_worker_limit_is_forwarded_and_bounded(self):
        ci = yaml.load((REPOSITORY / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        docker = next(step for step in ci['jobs']['test']['steps'] if step.get('id') == 'docker_test')
        workers = "${{ runner.environment == 'github-hosted' && !github.event.repository.private && '4' || '2' }}"
        self.assertEqual(docker['env']['DOCKPIPE_CI_GO_BUILD_JOBS'], workers)
        self.assertIn('--env "DOCKPIPE_CI_GO_BUILD_JOBS=$DOCKPIPE_CI_GO_BUILD_JOBS"', docker['run'])

        nested = yaml.safe_load((REPOSITORY / 'workflows/ci/test/config.yml').read_text())
        scan = next(step['cmd'] for step in nested['steps'] if step['id'] == 'scan')
        script = shlex.split(scan)[2]
        worker_setup = script[script.index('build_jobs='):script.index('mkdir -p "$GOTMPDIR"')]
        self.assertIn('test.py -parallel 2 ./...', script)
        self.assertIn('DOCKPIPE_CI_PRIORITIZE_GO_PACKAGES=true GOMAXPROCS="$test_runtime_threads"', script)
        self.assertIn('DOCKPIPE_TEST_TEMP_PARENT="$fixture_parent"', script)
        for setting, expected in (('', '-p=2 4 4'), ('3', '-p=3 4 2'),
                                  ('4', '-p=4 4 2'), ('5', None)):
            with self.subTest(setting=setting):
                result = subprocess.run(
                    ['bash', '-ec', worker_setup + 'printf "%s %s %s\\n" "$GOFLAGS" "$GOMAXPROCS" "$test_runtime_threads"'],
                    env=dict(os.environ, DOCKPIPE_CI_GO_BUILD_JOBS=setting),
                    capture_output=True, text=True,
                )
                if expected is None:
                    self.assertEqual(result.returncode, 1)
                    self.assertIn('must be between 1 and 4', result.stderr)
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(result.stdout.splitlines()[-1], expected)

    def test_hosted_go_test_scope_uses_the_available_c_toolchain(self):
        ci = yaml.load((REPOSITORY / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        steps = ci['jobs']['test']['steps']
        setup = next(step for step in steps if step.get('name') == 'Install build and shell-test dependencies')
        self.assertEqual('${{ steps.scope.outputs.mode }}', setup['env']['CI_DEPENDENCY_SCOPE'])
        self.assertEqual('${{ runner.environment }}', setup['env']['CI_RUNNER_ENVIRONMENT'])
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            cc = root / 'cc'
            cc.write_text('#!/bin/sh\ncat >/dev/null\nexit "$FIXTURE_CC_EXIT"\n')
            cc.chmod(0o755)
            sudo = root / 'sudo'
            sudo.write_text('#!/bin/sh\nprintf "%s\\n" "$*"\n')
            sudo.chmod(0o755)
            cases = (
                ('go', 'github-hosted', '0', False),
                ('go', 'github-hosted', '1', True),
                ('go', 'self-hosted', '0', True),
                ('go-source', 'github-hosted', '0', True),
                ('go-tests', 'github-hosted', '0', True),
                ('full', 'github-hosted', '0', True),
            )
            for scope, runner, compiler_exit, installs in cases:
                with self.subTest(scope=scope, runner=runner, compiler_exit=compiler_exit):
                    environment = dict(
                        os.environ, PATH=f"{root}{os.pathsep}{os.environ['PATH']}", CI_DEPENDENCY_SCOPE=scope,
                        CI_RUNNER_ENVIRONMENT=runner, FIXTURE_CC_EXIT=compiler_exit,
                    )
                    result = subprocess.run(
                        ['bash', '-c', setup['run']], env=environment, check=True,
                        capture_output=True, text=True, timeout=10,
                    )
                    if installs:
                        self.assertEqual(result.stdout.splitlines(), [
                            'apt-get update',
                            'apt-get install -y --no-install-recommends cmake build-essential python3-gi '
                            'python3-yaml python3-pil apt-utils gnupg openssl ripgrep shellcheck',
                        ])
                    else:
                        self.assertIn('Runner C toolchain is ready', result.stdout)
                        self.assertNotIn('apt-get', result.stdout)

    def test_host_security_and_its_prerequisites_run_for_every_scope(self):
        ci = yaml.load((REPOSITORY / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        steps = ci['jobs']['test']['steps']
        go_setup = next(step for step in steps if step.get('uses', '').startswith('actions/setup-go@'))
        self.assertRegex(go_setup['uses'], r'^actions/setup-go@[0-9a-f]{40}$')
        cli = next(step for step in steps if step.get('id') == 'build_cli')
        security = next(step for step in steps if step.get('id') == 'security')

        self.assertLess(steps.index(go_setup), steps.index(cli))
        self.assertLess(steps.index(cli), steps.index(security))
        for step in (go_setup, cli, security):
            with self.subTest(step=step.get('id', step.get('uses'))):
                self.assertNotIn('if', step)
                self.assertNotEqual('true', step.get('continue-on-error'))

    def test_json_vulnerability_findings_fail_the_host_gate(self):
        ci = yaml.load((Path(__file__).resolve().parents[4] / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        scan = next(expanded(step["run"]) for step in ci["jobs"]["test"]["steps"]
                    if step.get("name") == "govulncheck + gosec")
        commands = scan[scan.index("set +e"):scan.index('"$GOBIN/gosec"')]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            scanner = root / "govulncheck"
            scanner.write_text(
                "#!/usr/bin/env bash\n"
                "if [[ $1 == -format ]]; then\n"
                "  echo '{\"finding\":{}}'\n"
                "  exit 0\n"
                "fi\n"
                "cat >/dev/null\n"
                "exit 3\n"
            )
            scanner.chmod(0o755)
            environment = dict(os.environ, GOBIN=str(root), CI_RAW_DIR=str(root))
            result = subprocess.run(["bash", "-c", commands + 'exit "$VC"'],
                                    env=environment, capture_output=True, text=True)
            self.assertEqual(result.returncode, 3, result.stderr)

    def test_security_reports_keep_scope_and_findings_on_failure(self):
        script = REPOSITORY / 'workflows/ci/repository/assets/scripts/security.sh'
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            tools = root / 'tools'
            tools.mkdir()
            binaries = root / 'go/bin'
            binaries.mkdir(parents=True)
            cli = root / 'src/bin/dockpipe'
            cli.parent.mkdir(parents=True)
            cli.write_text('#!/bin/sh\nprintf "%s\\n" "$TEST_CI_ARTIFACTS"\n')
            go = tools / 'go'
            go.write_text('#!/bin/sh\nif [ "$1" = env ]; then printf "%s\\n" "$TEST_GOPATH"; fi\n')
            vulnerability = binaries / 'govulncheck'
            vulnerability.write_text('#!/bin/sh\nif [ "$1" = -format ]; then printf "{}\\n"; else cat >/dev/null; fi\n')
            issue = {'file': 'src/lib/fixture.go', 'line': '12', 'rule_id': 'G104',
                     'severity': 'LOW', 'confidence': 'HIGH', 'details': 'Errors unhandled'}
            report = json.dumps({'Issues': [issue], 'Stats': {'found': 1}})
            security = binaries / 'gosec'
            security.write_text(
                '#!/bin/sh\n'
                'for option do\n'
                '  case "$option" in -out=*) output="${option#-out=}" ;; esac\n'
                'done\n'
                f"printf '%s\\n' '{report}' > \"$output\"\n"
                'exit 1\n'
            )
            for executable in (cli, go, vulnerability, security):
                executable.chmod(0o755)
            local_artifacts = root / 'scoped workflow artifacts/ci-raw'
            job_scratch = root / 'job scratch'
            github_environment = root / 'github-environment'
            environment = dict(os.environ, PATH=f"{tools}:{os.environ['PATH']}",
                               DOCKPIPE_WORKDIR=str(root), TEST_CI_ARTIFACTS=str(local_artifacts),
                               TEST_GOPATH=str(root / 'go'), GITHUB_ENV=str(github_environment))
            environment.pop('DOCKPIPE_CI_SCRATCH', None)
            for scratch in (None, job_scratch):
                with self.subTest(scratch=scratch):
                    run_environment = dict(environment)
                    artifacts = local_artifacts
                    if scratch is not None:
                        run_environment['DOCKPIPE_CI_SCRATCH'] = str(scratch)
                        artifacts = scratch / 'ci-raw'

                    github_environment.unlink(missing_ok=True)
                    result = subprocess.run(['bash', str(script)], cwd=root, env=run_environment,
                                            capture_output=True, text=True)
                    self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                    self.assertIn('src/lib/fixture.go:12: G104 [LOW/HIGH] Errors unhandled', result.stdout)
                    self.assertEqual(json.loads((artifacts / 'gosec.json').read_text())['Issues'], [issue])
                    self.assertTrue((artifacts / 'govulncheck.json').is_file())
                    self.assertEqual(github_environment.read_text(), f'DOCKPIPE_CI_RAW_DIR={artifacts}\n')

        ci = yaml.load((REPOSITORY / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        upload = next(step for step in ci['jobs']['test']['steps']
                      if step.get('name') == 'Upload CI scan receipts')
        self.assertEqual(upload['with']['path'], '${{ env.DOCKPIPE_CI_RAW_DIR }}')
        self.assertEqual(upload['with']['include-hidden-files'], 'true')
        self.assertIn('always()', upload['if'])

    def test_windows_release_and_worktree_entrypoints_keep_real_contracts(self):
        windows = yaml.safe_load((REPOSITORY / 'workflows/ci/runtime/regressions-release-windows.yml').read_text())
        regression = shlex.split(windows['steps'][0]['cmd'])
        self.assertEqual(regression, ['python3', 'workflows/shared/run.py', 'python3',
                                      'workflows/ci/core/assets/scripts/test.py'])
        unix = (REPOSITORY / 'workflows/ci/runtime/assets/scripts/regressions-release.sh').read_text()
        self.assertIn('python3 workflows/ci/core/assets/scripts/test.py', unix)
        self.assertIn('bash tests/run_tests.sh', unix)
        smoke = yaml.safe_load((REPOSITORY / 'workflows/ci/runtime/smoke-release-windows.yml').read_text())
        self.assertIn('python3 workflows/ci/runtime/assets/scripts/native-smoke.py src/bin/dockpipe.exe',
                      smoke['steps'][0]['cmd'])
        ci = yaml.safe_load((REPOSITORY / '.github/workflows/ci.yml').read_text())
        commands = [step.get('run', '') for step in ci['jobs']['test-windows']['steps']]
        self.assertIn('python3 workflows/shared/launch.py workflows/ci/repository/worktree.yml', commands)
        worktree = (REPOSITORY / 'workflows/ci/repository/assets/scripts/test-worktree.py').read_text()
        self.assertIn("'tests/unit-tests/test_clone_worktree_include.sh'", worktree)
        self.assertIn("'DOCKPIPE_TEST_DOCKPIPE_BIN'", worktree)
        self.assertIn("'scope', 'artifacts', 'worktree-cli'", worktree)
        self.assertIn("'./src/cmd'", worktree)

    def test_ci_integration_uses_own_workflow_and_unchanged_assertions(self):
        ci = yaml.safe_load((REPOSITORY / '.github/workflows/ci.yml').read_text())
        step = next(step for step in ci['jobs']['test']['steps']
                    if step.get('name') == 'Integration tests (Docker)')
        self.assertIn('python3 workflows/shared/launch.py workflows/ci/integration/config.yml -- "${cases[@]}"',
                      step['run'].splitlines())
        self.assertEqual(step['env']['CI_INTEGRATION_TESTS'], '${{ steps.scope.outputs.targets }}')
        integration = yaml.safe_load((REPOSITORY / 'workflows/ci/integration/config.yml').read_text())
        self.assertEqual(integration['steps'][0]['cmd'],
                         'python3 workflows/shared/run.py bash tests/integration-tests/run.sh')
        self.assertTrue((REPOSITORY / 'tests/integration-tests/run.sh').is_file())

    def test_release_and_ci_use_the_security_patched_toolchain(self):
        workflow_names = (
            "ci.yml",
            "release.yml",
            "flatpak.yml",
            "native-macos-symbols.yml",
            "compiler-bootstrap.yml",
        )
        for filename in workflow_names:
            workflow = yaml.load((Path(__file__).resolve().parents[4] / '.github/workflows' / filename).read_text(), Loader=yaml.BaseLoader)
            for job in workflow["jobs"].values():
                for step in job.get("steps", []):
                    if step.get("uses", "").startswith("actions/setup-go@"):
                        self.assertEqual(step["with"]["go-version"], "1.26.12")
        self.assertIn("toolchain go1.26.12", (Path(__file__).resolve().parents[4] / 'go.mod').read_text())

        nested = yaml.load((Path(__file__).resolve().parents[4] / 'workflows/ci/test/config.yml').read_text(), Loader=yaml.BaseLoader)
        ci = yaml.load((REPOSITORY / '.github/workflows/ci.yml').read_text(), Loader=yaml.BaseLoader)
        docker_test = next(step for step in ci['jobs']['test']['steps']
                           if step.get('name') == 'Dockpipe workflow — test')
        self.assertIn('docker pull golang:1.26.12-bookworm', docker_test['run'])
        for step in nested["steps"]:
            self.assertEqual(step["isolate"], "golang:1.26.12-bookworm")
        lock = json.loads((Path(__file__).resolve().parents[4] / 'workflows/build/flatpak/assets/package-tools.lock.json').read_text())
        self.assertEqual(lock["tools"]["go"]["version"], "1.26.12")
        self.assertEqual(lock["tools"]["go"]["url"], "https://go.dev/dl/go1.26.12.linux-amd64.tar.gz")

    def test_codeql_retains_go_and_actions_coverage(self):
        workflow = yaml.load((Path(__file__).resolve().parents[4] / '.github/workflows/codeql.yml').read_text(), Loader=yaml.BaseLoader)
        job = workflow["jobs"]["codeql"]
        self.assertEqual(job["strategy"]["matrix"]["include"],
                         [{"language": "go", "build-mode": "autobuild"},
                          {"language": "actions", "build-mode": "none"}])
        analyze = next(step for step in job["steps"] if step.get("uses", "").startswith("github/codeql-action/analyze@"))
        self.assertEqual(analyze["with"]["category"], "/language:${{ matrix.language }}")


if __name__ == "__main__":
    unittest.main()
