"""Require real host qualification except for verified dev documentation changes."""
import json
import os
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import patch

import yaml

WORKFLOW = Path(__file__).resolve().parents[4] / '.github/workflows/native-macos-symbols.yml'


def workflow():
    return yaml.safe_load(WORKFLOW.read_text())


def run_gateway(results, dev_docs=False, unchanged=False, styles=False):
    gate = workflow()['jobs']['required-host']
    shell = gate['steps'][0]['run']
    code = shell.split("<<'PYTHON'\n", 1)[1].rsplit('PYTHON', 1)[0]
    with patch.dict(os.environ, QUALIFICATION_RESULTS=json.dumps(results),
                    QUALIFICATION_DEV_DOCS='true' if dev_docs else 'false',
                    QUALIFICATION_DEV_STYLES='true' if styles else 'false',
                    VERIFIED_UNCHANGED='true' if unchanged else 'false'):
        return subprocess.run([sys.executable, '-c', code], capture_output=True, timeout=10)


class NativeHostGatewayTests(unittest.TestCase):
    def test_every_protected_pr_and_dispatch_emits_the_host_gateway(self):
        document = workflow()
        events = document.get('on', document.get(True))
        self.assertEqual(events['pull_request'], {'branches': ['dev', 'staging', 'master']})
        self.assertIn('workflow_dispatch', events)
        gateway = document['jobs']['required-host']
        self.assertEqual(gateway['name'], 'Native desktop host qualification')
        self.assertIn('always()', gateway['if'])
        self.assertEqual(gateway['permissions'], {})
        self.assertEqual(set(gateway['needs']),
                         {'host-version', 'tree-scope', 'owned-symbols', 'windows-terminal', 'flatpak-host',
                          'desktop-styles'})
        self.assertEqual(gateway['steps'][0]['env']['QUALIFICATION_DEV_DOCS'],
                         "${{ github.event_name == 'pull_request' && github.base_ref == 'dev' && "
                         "needs.host-version.outputs.mode == 'docs' }}")

    def test_real_native_assertions_and_standalone_flatpak_are_required(self):
        jobs = workflow()['jobs']
        windows = (WORKFLOW.parents[2] / 'workflows/qualify/native-desktop/assets/scripts/windows.ps1').read_text()
        adapter = '\n'.join(step.get('run', '') for step in jobs['windows-terminal']['steps'])
        self.assertIn('workflows/qualify/native-desktop/config.yml -- --platform windows', adapter)
        self.assertIn('--target terminal-session-win-test hardware-key-transport-test', windows)
        self.assertIn("-R '^(terminal-session-win|hardware-key-transport)$'", windows)
        self.assertIn('--output-junit $transportReport', windows)
        self.assertIn('--require terminal-session-win --require hardware-key-transport', windows)
        self.assertIn("-R '^desktop-app-window-win$'", windows)
        self.assertIn('--stop-on-failure', windows)
        self.assertEqual(jobs['flatpak-host']['uses'], './.github/workflows/flatpak.yml')
        self.assertEqual(jobs['flatpak-host']['needs'], ['host-version', 'tree-scope'])
        self.assertIs(jobs['flatpak-host']['with']['native_host_owns_scope'], True)
        self.assertNotIn('secrets', jobs['flatpak-host'])
        self.assertEqual(jobs['flatpak-host']['permissions'], {'contents': 'read', 'attestations': 'read'})
        self.assertFalse(any('cockpit' in name.lower() for name in jobs['required-host']['needs']))

    def test_only_dev_pr_merge_queue_and_cache_push_select_arm64_alone(self):
        matrix = workflow()['jobs']['owned-symbols']['strategy']['matrix']
        self.assertEqual(matrix['runner'], (
            "${{ fromJSON( "
            "((github.event_name == 'pull_request' && github.base_ref == 'dev') || "
            "(github.event_name == 'merge_group' && github.event.merge_group.base_ref == 'refs/heads/dev') || "
            "(github.event_name == 'push' && github.ref == 'refs/heads/dev')) && "
            """'["macos-26"]' || '["macos-26", "macos-26-intel"]') }}"""
        ))

    def test_hosted_macos_sizes_compilation_independently_of_tests(self):
        job = workflow()['jobs']['owned-symbols']
        qualification = next(step for step in job['steps']
                             if step.get('name') == 'Qualify the native macOS host through Dockpipe')
        workers = "${{ runner.environment == 'github-hosted' && 'auto' || '2' }}"
        self.assertEqual(qualification['env']['DOCKPIPE_NATIVE_BUILD_JOBS'], workers)
        self.assertIn('--platform macos --jobs 2', qualification['run'])

        script = (WORKFLOW.parents[2] / 'workflows/qualify/native-desktop/assets/scripts/macos.sh').read_text()
        build = next(line for line in script.splitlines() if line.startswith('cmake --build '))
        self.assertIn('--parallel "$build_jobs" --target dockpipe-native-desktop-qualification', build)
        ctest = next(line for line in script.splitlines() if line.startswith('ctest '))
        self.assertIn('--parallel "$jobs"', ctest)
        self.assertIn('workspace-git.py "$jobs"', script)
        self.assertIn('go build -p "$jobs"', script)

    def test_macos_caches_are_hosted_only_and_runner_specific(self):
        steps = workflow()['jobs']['owned-symbols']['steps']
        caches = [step for step in steps if step.get('uses', '').startswith('actions/cache@')]
        self.assertEqual(len(caches), 2)
        for cache in caches:
            self.assertEqual(cache['if'], "runner.environment == 'github-hosted'")
            self.assertIn('matrix.runner', cache['with']['key'])

        sdk, objects = [step['with'] for step in caches]
        self.assertIn('macos-qt.sh', sdk['key'])
        self.assertNotIn('restore-keys', sdk)
        self.assertEqual(objects['key'], objects['restore-keys'].strip() + '${{ github.sha }}')
        self.assertTrue(objects['path'].endswith('/ccache'))

        # macos-26 is also a prefix of macos-26-intel.
        self.assertIn('runner.arch', objects['restore-keys'])

    def test_dev_cache_population_is_limited_to_desktop_build_inputs(self):
        document = workflow()
        events = document.get('on', document.get(True))
        self.assertEqual(events['push']['branches'], ['dev'])
        self.assertIn('.github/workflows/native-macos-symbols.yml', events['push']['paths'])
        self.assertNotIn('src/**', events['push']['paths'])

        jobs = document['jobs']
        self.assertIn("github.event_name != 'push'", jobs['required-host']['if'])
        for name in ('owned-symbols', 'windows-terminal', 'flatpak-host'):
            self.assertNotIn("github.event_name != 'push'", jobs[name]['if'])

        self.assertIn('workflows/qualify/native-desktop/assets/scripts/windows*.ps1', events['push']['paths'])
        self.assertIn('workflows/build/flatpak/assets/scripts/build.sh', events['push']['paths'])
        self.assertIn("github.event_name == 'push'", document['concurrency']['group'])

    def test_windows_cache_is_hosted_x64_only_and_keeps_diagnostics_in_job_scratch(self):
        steps = workflow()['jobs']['windows-terminal']['steps']
        cache = next(step for step in steps if step.get('uses', '').startswith('actions/cache@'))
        scratch = next(step for step in steps if step.get('uses') == './.github/actions/job-scratch')
        build = next(step for step in steps if 'DOCKPIPE_WINDOWS_CCACHE' in step.get('env', {}))

        condition = "runner.environment == 'github-hosted' && runner.arch == 'X64'"
        self.assertEqual(cache['if'], condition)
        self.assertIn(condition, scratch['with']['stable-build-path'])
        self.assertIn(condition, build['env']['DOCKPIPE_WINDOWS_CCACHE'])
        self.assertEqual(cache['with']['path'], '${{ env.DOCKPIPE_CI_SCRATCH }}/ccache')
        self.assertEqual(cache['with']['key'], cache['with']['restore-keys'].strip() + '${{ github.sha }}')

    def test_public_hosted_windows_parallelizes_compilation_without_changing_test_workers(self):
        job = workflow()['jobs']['windows-terminal']
        qualification = next(step for step in job['steps']
                             if step.get('name') == 'Qualify the native Windows host through Dockpipe')
        workers = ("${{ runner.environment == 'github-hosted' && "
                   "!github.event.repository.private && '4' || '2' }}")
        self.assertEqual(qualification['env']['DOCKPIPE_NATIVE_BUILD_JOBS'], workers)
        self.assertIn('--platform windows --jobs 2', qualification['run'])

        script = (WORKFLOW.parents[2] / 'workflows/qualify/native-desktop/assets/scripts/windows.ps1').read_text()
        builds = [line for line in script.splitlines() if line.startswith('cmake --build ')]
        tests = [line.strip() for line in script.splitlines() if line.strip().startswith('ctest ')]
        self.assertEqual(len(builds), 3)
        self.assertTrue(all('--parallel $buildJobs' in build for build in builds))
        self.assertEqual(len(tests), 3)
        self.assertTrue(all('--parallel $Jobs' in test for test in tests))
        self.assertIn('workspace-git.py $Jobs', script)
        self.assertIn('go build -p $Jobs', script)

    def test_m6_routing_requires_verified_capacity_and_a_protected_dev_dispatch(self):
        document = workflow()
        events = document.get('on', document.get(True))
        option = events['workflow_dispatch']['inputs']['dockpipe_m6']
        self.assertEqual('boolean', option['type'])
        self.assertTrue(option['default'])

        runner = document['jobs']['owned-symbols']['runs-on']
        for guard in ("matrix.runner == 'macos-26'",
                      "github.repository == 'Dockpipe-Industries/dockpipe'",
                      "github.event_name == 'workflow_dispatch' && inputs.dockpipe_m6",
                      "github.ref == 'refs/heads/dev' && github.ref_protected"):
            self.assertIn(guard, runner)
        probe = document['jobs']['m6-capacity']
        for guard in ("github.event_name == 'workflow_dispatch'",
                      "&& !inputs.mcp_lifecycle_only",
                      "&& inputs.dockpipe_m6"):
            self.assertIn(guard, probe['if'])
        self.assertIn("github.ref == 'refs/heads/dev' && github.ref_protected", probe['if'])
        self.assertEqual('dockpipe-m6-capacity', probe['environment'])
        self.assertIs(probe['continue-on-error'], True)
        self.assertEqual({'contents': 'read'}, probe['permissions'])
        self.assertEqual("${{ secrets.DOCKPIPE_M6_RUNNER_STATUS_TOKEN }}", probe['steps'][-1]['env']['GH_TOKEN'])
        self.assertIn('m6-capacity', document['jobs']['owned-symbols']['needs'])
        self.assertNotIn('m6-capacity', document['jobs']['required-host']['needs'])
        self.assertIn("needs.m6-capacity.result == 'success' && needs.m6-capacity.outputs.available == 'true'", runner)
        self.assertIn('"group":"dockpipe-m6"', runner)
        self.assertIn('["self-hosted","macOS","ARM64","dockpipe-m6-arm64"]', runner)
        self.assertTrue(runner.endswith('|| matrix.runner }}'))

    def test_gateway_executes_and_rejects_each_failed_skipped_cancelled_or_missing_dependency(self):
        gate = workflow()['jobs']['required-host']
        for dependency in set(gate['needs']) - {'tree-scope', 'desktop-styles'}:
            for result in ('success', 'failure', 'skipped', 'cancelled', 'missing'):
                results = {name: {'result': 'success'} for name in gate['needs']}
                results['desktop-styles']['result'] = 'skipped'
                if result == 'missing':
                    del results[dependency]
                else:
                    results[dependency]['result'] = result
                with self.subTest(dependency=dependency, result=result):
                    self.assertEqual(run_gateway(results).returncode == 0, result == 'success')

    def test_dev_documentation_requires_successful_planning_and_all_hosts_skipped(self):
        results = {
            'host-version': {'result': 'success'},
            'tree-scope': {'result': 'success'},
            'owned-symbols': {'result': 'skipped'},
            'windows-terminal': {'result': 'skipped'},
            'flatpak-host': {'result': 'skipped'},
            'desktop-styles': {'result': 'skipped'},
        }
        self.assertEqual(0, run_gateway(results, dev_docs=True).returncode)
        self.assertNotEqual(0, run_gateway(results).returncode)
        for name in set(results) - {'tree-scope'}:
            with self.subTest(job=name):
                self.assertNotEqual(0, run_gateway({**results, name: {'result': 'failure'}},
                                                   dev_docs=True).returncode)

    def test_verified_styles_require_the_focused_suite_and_skip_the_full_hosts(self):
        results = {
            'host-version': {'result': 'success'},
            'tree-scope': {'result': 'success'},
            'desktop-styles': {'result': 'success'},
            'owned-symbols': {'result': 'skipped'},
            'windows-terminal': {'result': 'skipped'},
            'flatpak-host': {'result': 'skipped'},
        }
        self.assertEqual(0, run_gateway(results, styles=True).returncode)
        self.assertNotEqual(0, run_gateway(results).returncode)
        for job, outcome in (('desktop-styles', 'skipped'), ('desktop-styles', 'failure'),
                             ('desktop-styles', 'cancelled'), ('tree-scope', 'failure'),
                             ('owned-symbols', 'success'), ('flatpak-host', 'failure')):
            with self.subTest(job=job, outcome=outcome):
                self.assertNotEqual(0, run_gateway({**results, job: {'result': outcome}},
                                                   styles=True).returncode)

    def test_no_native_matrix_job_or_assertion_can_ignore_or_skip_failure(self):
        jobs = workflow()['jobs']
        self.assertFalse(jobs['owned-symbols']['strategy']['fail-fast'])
        for name in ('owned-symbols', 'windows-terminal', 'flatpak-host'):
            job = jobs[name]
            self.assertIn("github.base_ref != 'dev' || needs.host-version.outputs.mode != 'docs'", job['if'])
            expected_needs = ['host-version', 'tree-scope']
            if name == 'owned-symbols':
                expected_needs.append('m6-capacity')
            self.assertEqual(expected_needs, job['needs'])
            self.assertIn("needs.tree-scope.result != 'success' || needs.tree-scope.outputs.unchanged != 'true'",
                          job['if'])
            self.assertFalse(job.get('continue-on-error', False))
            for step in job.get('steps', []):
                self.assertFalse(step.get('continue-on-error', False))
                if 'ctest ' in step.get('run', ''):
                    self.assertNotIn('if', step)

    def test_flatpak_prs_and_manual_runs_use_the_qualified_tree_version(self):
        jobs = workflow()['jobs']
        self.assertEqual(jobs['flatpak-host']['with']['version'],
                         '${{ needs.host-version.outputs.version }}')
        self.assertIs(jobs['flatpak-host']['with']['native_host_owns_scope'], True)
        version = jobs['host-version']
        self.assertEqual(version['outputs']['version'], '${{ steps.version.outputs.version }}')
        self.assertIn('cat VERSION', version['steps'][1]['run'])
        self.assertEqual(version['permissions'], {'contents': 'read'})
        self.assertNotIn('secrets', jobs['flatpak-host'])

    def test_optional_package_checks_keep_separate_strict_entrypoints(self):
        for name in ('cockpit-sdk-compatibility.yml', 'flatpak-catalog.yml'):
            document = yaml.safe_load((Path(__file__).resolve().parents[4] / '.github/workflows' / name).read_text())
            events = document.get('on', document.get(True))
            self.assertIn('workflow_dispatch', events)
            self.assertIn('pull_request', events)
            self.assertIn('paths', events['pull_request'])
        serialized = json.dumps(workflow()['jobs']['required-host'])
        self.assertNotIn('cockpit', serialized.lower())
        self.assertNotIn('catalog', serialized.lower())

    def test_reused_flatpak_job_keeps_required_browser_terminal_and_docker_checks(self):
        document = yaml.safe_load((Path(__file__).resolve().parents[4] / '.github/workflows/flatpak.yml').read_text())
        events = document.get('on', document.get(True))
        native = workflow()
        native_events = native.get('on', native.get(True))
        self.assertEqual(events['pull_request']['branches-ignore'], native_events['pull_request']['branches'])
        self.assertEqual(events['pull_request']['branches-ignore'], ['dev', 'staging', 'master'])
        self.assertIn('paths', events['pull_request'])
        self.assertIn('workflow_dispatch', events)
        self.assertEqual(events['workflow_call']['inputs']['version']['default'], '')
        job = document['jobs']['desktop']
        self.assertFalse(job.get('continue-on-error', False))
        steps = {step.get('name'): step for step in job['steps']}
        for name in ('Prepare exact attested Flatpak Browser SDK',
                     'Build and test Flatpak desktop and generic bundled dependency',
                     'Qualify installed Flatpak host terminals',
                     'Qualify real Docker and Compose bind mounts'):
            self.assertIn(name, steps)
            self.assertFalse(steps[name].get('continue-on-error', False))
            self.assertNotIn('if', steps[name])


if __name__ == '__main__':
    unittest.main()
