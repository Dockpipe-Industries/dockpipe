#!/usr/bin/env python3
"""Check whether a trusted native desktop run can dispatch to an idle M6 slot."""

import json
import os
import re
import subprocess
from pathlib import Path

QUALIFICATION_WORKFLOW = '.github/workflows/native-macos-symbols.yml@refs/heads/dev'
GROUP_NAME = 'dockpipe-m6'
RUNNER_LABELS = {'self-hosted', 'macos', 'arm64', 'dockpipe-m6-arm64'}


def read_api(path, *, paginate=False):
    command = ['gh', 'api']
    if paginate:
        command.extend(['--paginate', '--slurp'])
    command.append(path)
    result = subprocess.run(command, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                            check=True, timeout=8)
    return json.loads(result.stdout)


def available(group_id, repository):
    organization, _ = repository.split('/', 1)
    path = f'orgs/{organization}/actions/runner-groups/{group_id}'
    group = read_api(path)
    workflows = group['selected_workflows']
    if (group['name'] != GROUP_NAME
            or group['restricted_to_workflows'] is not True
            or group['allows_public_repositories'] is not True
            or not isinstance(workflows, list)
            or f'{repository}/{QUALIFICATION_WORKFLOW}' not in workflows):
        return False

    if group['visibility'] == 'selected':
        pages = read_api(f'{path}/repositories?per_page=100', paginate=True)
        if not any(repo['full_name'] == repository for page in pages for repo in page['repositories']):
            return False
    elif group['visibility'] != 'all':
        return False

    pages = read_api(f'{path}/runners?per_page=100', paginate=True)
    for page in pages:
        for runner in page['runners']:
            if runner['status'] == 'online' and runner['busy'] is False:
                labels = {label['name'].casefold() for label in runner['labels']}
                if RUNNER_LABELS <= labels:
                    return True
    return False


def main():
    group_id = os.environ.get('DOCKPIPE_M6_RUNNER_GROUP_ID', '')
    repository = os.environ.get('GITHUB_REPOSITORY', '')
    selected = False
    if (os.environ.get('GH_TOKEN')
            and re.fullmatch(r'[1-9][0-9]{0,15}', group_id)
            and re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+', repository)):
        try:
            selected = available(group_id, repository)
        except (OSError, subprocess.SubprocessError, ValueError, KeyError, TypeError, AttributeError):
            print('M6 capacity could not be verified.')
    if selected:
        print('An eligible M6 runner was idle when checked.')
    else:
        print('Using the GitHub-hosted Apple Silicon queue.')
    with Path(os.environ['GITHUB_OUTPUT']).open('a', encoding='utf-8') as output:
        print(f'available={str(selected).lower()}', file=output)


if __name__ == '__main__':
    main()
