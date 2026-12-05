#!/usr/bin/env python3
"""Require actual WorkspaceGit test results during native qualification."""
import argparse
import json
import subprocess
import sys


PACKAGE = 'dockpipe/src/lib/infrastructure/workspacegit'


def main(arguments=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('jobs', type=int)
    options = parser.parse_args(arguments)
    if options.jobs < 1:
        parser.error('jobs must be positive')

    command = ['go', 'test', '-json', '-p', str(options.jobs), '-count=1',
               './src/lib/infrastructure/workspacegit']
    passed_tests = 0
    package_passed = False
    with subprocess.Popen(command, stdout=subprocess.PIPE, text=True, encoding='utf-8', errors='replace') as child:
        for line in child.stdout:
            try:
                event = json.loads(line)
            except ValueError:
                sys.stdout.write(line)
                continue

            sys.stdout.write(event.get('Output', ''))
            if event.get('Package') != PACKAGE or event.get('Action') != 'pass':
                continue
            test = event.get('Test')
            if test is None:
                package_passed = True
            elif '/' not in test:
                passed_tests += 1

        outcome = child.wait()

    if outcome:
        return outcome
    if not package_passed or not passed_tests:
        print('Native WorkspaceGit qualification produced no passing tests.', file=sys.stderr)
        return 1

    print(f'Native WorkspaceGit qualification passed {passed_tests} top-level tests.')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
