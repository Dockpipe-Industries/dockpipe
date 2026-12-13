"""Required Flatpak host and explicit optional-package qualification boundaries."""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import yaml


ROOT = Path(__file__).resolve().parents[4]
HOST = Path(__file__).resolve().parents[4] / '.github/workflows/flatpak.yml'
OPTIONAL = Path(__file__).resolve().parents[4] / '.github/workflows/flatpak-catalog.yml'
BUILD = Path(__file__).resolve().parents[4] / 'workflows/build/flatpak/assets/scripts/build.sh'

specification = importlib.util.spec_from_file_location(
    'workflow_contract_testing', ROOT / 'workflows/shared/contract_testing.py')
contracts = importlib.util.module_from_spec(specification)
specification.loader.exec_module(contracts)


def workflow(path):
    return yaml.load(path.read_text(), Loader=yaml.BaseLoader)


SDK_TESTS = BUILD.with_name('qualify-sdk-tests.sh')


class FlatpakWorkflowBoundariesTest(unittest.TestCase):
    def test_host_build_requires_browser_generic_extensions_and_host_runtime_checks(self):
        document = workflow(HOST)
        self.assertIn('workflow_call', document['on'])
        job = document['jobs']['desktop']
        script = '\n'.join(contracts.expanded_run(ROOT, step.get('run', '')) for step in job['steps'])
        for required in ('workflows/build/cli/config.yml', 'prepare-flatpak-browser-sdk.py',
                         'build.sh', 'build-package.sh', 'verify-installed-host.py', 'container-smoke.py'):
            self.assertIn(required, script)
        self.assertNotIn('package compile core', script)
        self.assertNotIn('--only core', script)
        for optional in ('ingest-pinned-stores.py', 'prepare-cockpit.py', 'build-catalog.py',
                         'verify-installed-cockpit.py', 'verify-marketplace-cockpit.py',
                         'DOCKPIPE_FLATPAK_COCKPIT_ASSETS'):
            self.assertNotIn(optional, script)
        uploads = {step['with']['name']: step for step in job['steps']
                   if 'upload-artifact@' in step.get('uses', '')}
        release = uploads['release-flatpak']
        host = uploads['flatpak-host-qualification-amd64']
        self.assertEqual("inputs.version != '' && !inputs.native_host_owns_scope", release['if'])
        self.assertEqual("${{ env.DOCKPIPE_CI_SCRATCH }}/flatpak/*.flatpak", release['with']['path'])
        self.assertEqual("inputs.version == '' || inputs.native_host_owns_scope", host['if'])
        self.assertEqual('false', document['on']['workflow_call']['inputs']['native_host_owns_scope']['default'])
        release_workflow = workflow(ROOT / '.github/workflows/release.yml')
        self.assertNotIn('native_host_owns_scope', release_workflow['jobs']['build-flatpak']['with'])
        self.assertIn('flatpak-host-qualification/', host['with']['path'])
        self.assertIn('flatpak-package/store/', host['with']['path'])

    def test_optional_lane_preserves_pinned_installed_catalog_and_cockpit_checks(self):
        document = workflow(OPTIONAL)
        self.assertNotIn('workflow_call', document['on'])
        self.assertIn('workflow_dispatch', document['on'])
        script = '\n'.join(contracts.expanded_run(ROOT, step.get('run', '')) for step in document['jobs']['catalog']['steps'])
        containers = ROOT / 'workflows/build/flatpak/assets/scripts/qualify-containers.sh'
        self.assertIn(containers.relative_to(ROOT).as_posix(), script)
        self.assertIn('container-smoke.py', containers.read_text())
        for required in ('ingest-pinned-stores.py', '--lock workflows/catalog/compose/assets/pinned-stores.lock.json',
                         'prepare-cockpit.py prepare', '--lock workflows/qualify/cockpit/assets/cockpit.lock.json',
                         'verify-installed-cockpit.py', 'prepare-package-tools.py', '--finalize-cockpit',
                         'build-catalog.py', 'verify-marketplace-cockpit.py',
                         'verify-installed-host.py', 'build-package.sh'):
            self.assertIn(required, script)
        self.assertNotIn('release/artifacts', script)
        uploads = [step['with'] for step in document['jobs']['catalog']['steps']
                   if 'upload-artifact@' in step.get('uses', '')]
        self.assertEqual([item['name'] for item in uploads], ['flatpak-optional-catalog-qualification-amd64'])
        uploaded_paths = {line.removeprefix('${{ env.DOCKPIPE_CI_SCRATCH }}/') for line in uploads[0]['path'].splitlines()}
        self.assertEqual({
            'flatpak/*.flatpak',
            'flatpak/*-commit.txt',
            'flatpak-package/store/',
            'flatpak-catalog/store/',
            'flatpak-catalog/qualification.json',
            'flatpak-cockpit-qualification/qualification.json',
            'flatpak-cockpit-qualification/rendering.log',
            'flatpak-cockpit-qualification/loaded-maps.txt',
            'flatpak-cockpit-qualification/render.png',
            'flatpak-marketplace-cockpit/qualification.json',
            'flatpak-marketplace-cockpit/*.log',
            'flatpak-marketplace-cockpit/*.stdout',
            'flatpak-marketplace-cockpit/loaded-maps.txt',
            'flatpak-marketplace-cockpit/render.png',
            'flatpak-marketplace-cockpit/saved-project-state.json',
        }, uploaded_paths)
        self.assertEqual('0', uploads[0]['compression-level'])

    def test_host_and_optional_qualification_join_before_install(self):
        host = workflow(HOST)['jobs']['desktop']['steps']
        optional = workflow(OPTIONAL)['jobs']['catalog']['steps']
        host_build = next(step for step in host if 'qualify-host-build.yml' in step.get('run', ''))
        optional_build = next(step for step in optional if 'qualify-build.yml' in step.get('run', ''))
        self.assertNotIn('DOCKPIPE_FLATPAK_DEFER_BUNDLE', host_build['env'])
        self.assertIn('--prepare-host-qualification', optional_build['run'])

        host_operations = [step.get('run', '') for step in host]
        for gate in ('qualify-host.yml', 'qualify-containers.yml'):
            command = next(run for run in host_operations if gate in run)
            self.assertLess(host_operations.index(host_build['run']), host_operations.index(command))

        host_workflow = workflow(ROOT / 'workflows/build/flatpak/qualify-host-build.yml')
        prepare, parallel, require_bundle = host_workflow['steps']
        self.assertIn('--prepare-host-qualification', prepare['cmd'])
        self.assertEqual('async', parallel['group']['mode'])
        tasks = {task['id']: task['cmd'] for task in parallel['group']['tasks']}
        self.assertEqual({'sdk-tests', 'desktop-bundle'}, set(tasks))
        self.assertIn('qualify-sdk-tests.sh', tasks['sdk-tests'])
        self.assertIn('build-bundle.sh', tasks['desktop-bundle'])
        self.assertIn('test -s ', require_bundle['cmd'])

        operations = [step.get('run', '') for step in optional]
        join = next(command for command in operations if 'qualify-catalog-and-bundle.yml' in command)
        installed = next(command for command in operations if 'qualify-host.yml' in command)
        cockpit = next(command for command in operations if 'qualify-cockpit.yml' in command)
        market = next(command for command in operations if 'qualify-marketplace.yml' in command)
        self.assertIn('--qualify-runtime', join)
        self.assertLess(operations.index(optional_build['run']), operations.index(join))
        self.assertLess(operations.index(join), operations.index(installed))
        self.assertLess(operations.index(installed), operations.index(cockpit))
        self.assertLess(operations.index(cockpit), operations.index(market))

        document = workflow(ROOT / 'workflows/build/flatpak/qualify-catalog-and-bundle.yml')
        group = document['steps'][0]['group']
        self.assertEqual('async', group['mode'])
        self.assertEqual({'desktop-bundle', 'optional-catalog'}, {step['id'] for step in group['tasks']})
        self.assertEqual({'desktop-bundle.env', 'optional-catalog.env'},
                         {step['outputs'] for step in group['tasks']})
        require_results = document['steps'][1]
        self.assertEqual('require-results', require_results['id'])
        self.assertIn('_linux_amd64.flatpak', require_results['cmd'])
        self.assertIn('/flatpak-catalog/qualification.json', require_results['cmd'])
        scripts = contracts.expanded_run(ROOT, join)
        self.assertIn('flatpak build-bundle --runtime-repo=', scripts)
        catalog_script = (ROOT / 'workflows/build/flatpak/assets/scripts/qualify-catalog.sh').read_text()
        sdk_check = catalog_script.index('qualify-sdk-tests.sh')
        docker_check = catalog_script.index('qualify-containers.sh')
        catalog_build = catalog_script.index('build-catalog.py')
        self.assertLess(sdk_check, docker_check)
        self.assertLess(docker_check, catalog_build)
        self.assertIn('build-bundle.sh', BUILD.read_text())

    def test_public_hosted_sdk_tests_use_four_workers_and_keep_the_full_selection(self):
        workers = ("${{ runner.environment == 'github-hosted' && "
                   "!github.event.repository.private && '4' || '1' }}")
        for path, job, operation in ((HOST, 'desktop', 'qualify-host-build.yml'),
                                     (OPTIONAL, 'catalog', 'qualify-catalog-and-bundle.yml')):
            with self.subTest(workflow=path.name):
                steps = workflow(path)['jobs'][job]['steps']
                build = next(step for step in steps if operation in step.get('run', ''))
                self.assertEqual(build['env']['DOCKPIPE_FLATPAK_TEST_JOBS'], workers)

        script = SDK_TESTS.read_text()
        ctest = script[script.index('  ctest --test-dir '):]
        self.assertIn('--no-tests=error', ctest)
        self.assertIn('--label-exclude installed-platform', ctest)
        self.assertIn('"${ctest_parallel[@]}"', ctest)
        self.assertIn('--timeout 120', ctest)
        self.assertIn('--output-junit "$test_report"', ctest)
        self.assertNotIn(' -R ', ctest)
        cmake = (ROOT / 'src/dockpipe-app/CMakeLists.txt').read_text()
        for name in ('terminal-widget', 'dashboard-performance', 'dashboard-browser-performance'):
            with self.subTest(serial=name):
                start = cmake.index(f'set_tests_properties({name} PROPERTIES')
                properties = cmake[start:cmake.index(')', start)]
                self.assertIn('RUN_SERIAL TRUE', properties)

    def test_host_cmake_keeps_generic_plugin_tests_and_only_real_cockpit_is_conditional(self):
        cmake = (Path(__file__).resolve().parents[4] / 'src/dockpipe-app/CMakeLists.txt').read_text()
        conditional = cmake.index('if(DOCKPIPE_COCKPIT_ASSETS)')
        self.assertLess(cmake.index('add_test(NAME package-native-display '), conditional)
        build = BUILD.read_text()
        self.assertIn('--label-exclude installed-platform', SDK_TESTS.read_text())
        self.assertIn('DOCKPIPE_FLATPAK_BROWSER_SDK:?', build)
        self.assertNotIn('DOCKPIPE_FLATPAK_COCKPIT_ASSETS:?', build)


class FlatpakReleaseStageTest(unittest.TestCase):
    def test_release_upload_restores_only_the_tested_standalone_bundle(self):
        steps = workflow(HOST)['jobs']['desktop']['steps']
        upload = next(step['with'] for step in steps if step.get('with', {}).get('name') == 'release-flatpak')
        pattern = upload['path'].removeprefix('${{ env.DOCKPIPE_CI_SCRATCH }}/')
        with tempfile.TemporaryDirectory(prefix='flatpak-release-stage-') as temporary:
            root = Path(temporary)
            flatpak = root / 'scratch/flatpak'
            flatpak.mkdir(parents=True)
            bundle = 'dockpipe-desktop_1.2.3_linux_amd64.flatpak'
            (flatpak / bundle).write_bytes(b'qualified desktop fixture')
            (flatpak / 'desktop-commit.txt').write_text('fixture commit')

            restored = root / 'restored'
            restored.mkdir()
            for asset in flatpak.parent.glob(pattern):
                shutil.copyfile(asset, restored / asset.name)

            self.assertEqual([asset.name for asset in restored.iterdir()], [bundle])
            self.assertEqual((restored / bundle).read_bytes(), b'qualified desktop fixture')
            helper = ROOT / 'workflows/release/metadata/assets/scripts/release-artifacts.py'
            specification = importlib.util.spec_from_file_location('stage_release_artifacts', helper)
            verifier = importlib.util.module_from_spec(specification)
            specification.loader.exec_module(verifier)
            with patch.object(verifier, 'PLATFORMS', ()):
                verifier.prepare(restored, '1.2.3')
            catalog = json.loads((restored / 'release-manifest.json').read_text())
            self.assertEqual(catalog['stores'], {})


class FlatpakConfigureRoutingTest(unittest.TestCase):
    """Capture CMake arguments without running a Flatpak build."""
    def configure(self, optional, jobs=None, cache=False):
        with tempfile.TemporaryDirectory(prefix='flatpak-configure-routing-') as temporary:
            root = Path(temporary)
            tools = root / 'tools'
            tools.mkdir()
            browser = root / 'browser'
            browser.mkdir()
            store = root / 'core-store'
            store.mkdir()
            fixture = root / 'optional assets'
            fixture.mkdir()
            cli = root / 'dockpipe'
            cli.write_text('#!/bin/sh\nprintf "1.2.3\\n"\n')
            cli.chmod(0o755)
            capture = root / 'configure.json'
            build_capture = root / 'build.json'
            scripts = {
                'python3': '#!/bin/sh\nexit 0\n',
                'sha256sum': '#!/bin/sh\ncat >/dev/null\n',
                'curl': '#!/bin/sh\nexit 0\n',
                'tar': '#!/bin/sh\nexit 0\n',
                'flatpak': f'''#!{sys.executable}
import json, os, pathlib, sys
arguments = sys.argv[1:]
if arguments == ['--default-arch']:
    print('x86_64')
if 'cmake' in arguments and '-S' in arguments:
    pathlib.Path(os.environ['CONFIGURE_CAPTURE']).write_text(json.dumps(arguments))
if 'cmake' in arguments and '--build' in arguments:
    pathlib.Path(os.environ['BUILD_CAPTURE']).write_text(json.dumps(arguments))
    sys.exit(97)
''',
            }
            for name, text in scripts.items():
                tool = tools / name
                tool.write_text(text)
                tool.chmod(0o755)
            # The real script installs the source license before configure.
            # Seed that one file instead of invoking any network or extractor.
            output = root / 'output'
            environment = dict(os.environ, PATH=str(tools) + os.pathsep + os.defpath,
                               HOME=str(root), DOCKPIPE_FLATPAK_BROWSER_SDK=str(browser),
                               CONFIGURE_CAPTURE=str(capture), BUILD_CAPTURE=str(build_capture))
            environment['RUNNER_TEMP'] = str(root)
            environment['DOCKPIPE_FLATPAK_CCACHE'] = '1' if cache else '0'
            environment.pop('DOCKPIPE_FLATPAK_COCKPIT_ASSETS', None)
            environment.pop('DOCKPIPE_FLATPAK_BUILD_JOBS', None)
            if optional:
                environment['DOCKPIPE_FLATPAK_COCKPIT_ASSETS'] = str(fixture)
            if jobs:
                environment['DOCKPIPE_FLATPAK_BUILD_JOBS'] = jobs
            # mkdir is reached before the extraction stub. The stub can populate
            # its task-owned license path once output has been created.
            (tools / 'tar').write_text(f'''#!{sys.executable}
from pathlib import Path
import sys
arguments = sys.argv[1:]
destination = Path(arguments[arguments.index('-C') + 1]) / 'libXres-1.2.3'
destination.mkdir(parents=True)
(destination / 'COPYING').write_text('fixture license')
''')
            result = subprocess.run(['bash', str(BUILD), '1.2.3', str(cli), str(store), str(output)],
                                    cwd=ROOT, env=environment, capture_output=True, text=True, timeout=15)
            self.assertEqual(result.returncode, 97, result.stderr)
            return json.loads(capture.read_text()), json.loads(build_capture.read_text()), str(fixture)

    def test_host_configures_without_any_optional_package_fixture(self):
        arguments, build, _ = self.configure(False)
        self.assertFalse(any('DOCKPIPE_COCKPIT_ASSETS' in item for item in arguments))
        self.assertTrue(any('CMAKE_PREFIX_PATH=' in item for item in arguments))
        cmake = build.index('cmake')
        self.assertEqual('--env=SOURCE_DATE_EPOCH=1', build[cmake - 2])
        self.assertEqual('app', Path(build[cmake - 1]).name)
        self.assertEqual(build[-2:], ['--parallel', '2'])
        self.assertNotIn('ccache', ' '.join(arguments + build))
        self.assertNotIn('-DCMAKE_DISABLE_PRECOMPILE_HEADERS=ON', arguments)

    def test_qualification_mounts_only_the_compiler_cache_outside_the_app(self):
        configure, build, fixture = self.configure(False, cache=True)
        cache = Path(fixture).parent / 'ccache'
        self.assertIn('-DCMAKE_DISABLE_PRECOMPILE_HEADERS=ON', configure)
        for command in (configure, build):
            self.assertIn(f'--filesystem={cache}', command)
            self.assertIn(f'--env=CCACHE_DIR={cache}', command)
            self.assertIn('--env=CMAKE_CXX_COMPILER_LAUNCHER=/usr/bin/ccache', command)
            self.assertIn('--env=CCACHE_MAXSIZE=512M', command)

    def test_release_flatpak_does_not_restore_or_enable_qualification_cache(self):
        steps = workflow(HOST)['jobs']['desktop']['steps']
        restore = next(step for step in steps if step.get('uses', '').startswith('actions/cache@'))
        build = next(step for step in steps if 'DOCKPIPE_FLATPAK_CCACHE' in step.get('env', {}))
        condition = "runner.environment == 'github-hosted' && (inputs.native_host_owns_scope || inputs.version == '')"
        self.assertEqual(restore['if'], condition)
        self.assertIn(condition, build['env']['DOCKPIPE_FLATPAK_CCACHE'])
        self.assertEqual(restore['with']['path'], '${{ env.DOCKPIPE_CI_SCRATCH }}/ccache')

        catalog = workflow(OPTIONAL)['jobs']['catalog']['steps']
        optional = next(step for step in catalog if step.get('uses', '').startswith('actions/cache@'))
        self.assertNotEqual(restore['with']['key'], optional['with']['key'])
        self.assertIn(restore['with']['restore-keys'], optional['with']['restore-keys'])

    def test_explicit_optional_fixture_adds_its_read_only_mount_and_cmake_path(self):
        arguments, build, fixture = self.configure(True, jobs='4')
        self.assertIn('--filesystem=' + fixture + ':ro', arguments)
        self.assertIn('-DDOCKPIPE_COCKPIT_ASSETS=' + fixture, arguments)
        self.assertEqual(build[-2:], ['--parallel', '4'])


if __name__ == '__main__':
    unittest.main()
