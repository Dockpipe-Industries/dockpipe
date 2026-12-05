#!/usr/bin/env python3
"""Validate required CTest results and report case timings from JUnit."""
import argparse
import os
from pathlib import Path
import re
import sys
import xml.etree.ElementTree as ET

# Native qualification reports are metadata, not arbitrary test artifacts. Keep
# the supported report capacity explicit even when a fixture prints extra logs.
MAX_REPORT_BYTES = 16 * 1024 * 1024


def read_cases(report):
    if report.is_symlink() or not report.is_file():
        raise ValueError('CTest must produce a fresh regular JUnit report')
    with report.open('rb') as stream:
        payload = stream.read(MAX_REPORT_BYTES + 1)
    if not payload or len(payload) > MAX_REPORT_BYTES:
        raise ValueError('CTest JUnit report exceeds its supported metadata capacity')
    declarations = payload.upper()
    if b'<!DOCTYPE' in declarations or b'<!ENTITY' in declarations:
        raise ValueError('CTest JUnit report must not declare entities')
    return list(ET.fromstring(payload).iter('testcase'))


def require_passes(report, required):
    return require_case_passes(read_cases(report), required)


def require_case_passes(cases, required):
    if not required or len(set(required)) != len(required):
        raise ValueError('Select each required CTest name exactly once')
    for name in required:
        matches = [case for case in cases if case.get('name') == name]
        if len(matches) != 1:
            raise ValueError('Required CTest must appear exactly once: ' + name)
        case = matches[0]
        if case.get('status') != 'run' or any(case.find(tag) is not None for tag in ('skipped', 'failure', 'error')):
            raise ValueError('Required CTest did not genuinely pass: ' + name)
    return tuple(required)


def append_timings(cases, summary_path):
    timings = []
    for case in cases:
        name = case.get('name', '')
        duration = case.get('time', '')
        if (case.get('status') in ('run', 'fail') and re.fullmatch(r'[A-Za-z0-9_.-]+', name)
                and re.fullmatch(r'[0-9]{1,8}(?:\.[0-9]+)?', duration)):
            timings.append((float(duration), name))

    if timings:
        with open(summary_path, 'a', encoding='utf-8') as summary:
            print('### CTest timings\n\n| Slowest cases | Seconds |\n| --- | ---: |', file=summary)
            for seconds, name in sorted(timings, reverse=True)[:10]:
                print(f'| `{name}` | {seconds:.2f} |', file=summary)
            print(file=summary)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--report', type=Path, required=True)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument('--require', action='append', dest='required')
    mode.add_argument('--timings-only', action='store_true')
    options = parser.parse_args()
    summary_path = os.environ.get('GITHUB_STEP_SUMMARY')
    if options.timings_only and not summary_path:
        return

    try:
        cases = read_cases(options.report)
        if options.required:
            passed = require_case_passes(cases, options.required)
            print('PASS: required native CTest results: ' + ', '.join(passed))
    except (OSError, ValueError, ET.ParseError) as error:
        if options.timings_only:
            print(f'CTest timing summary unavailable: {error}', file=sys.stderr)
            return
        parser.exit(1, 'Native qualification rejected: ' + str(error) + '\n')

    if summary_path:
        try:
            append_timings(cases, summary_path)
        except OSError as error:
            print(f'CTest timing summary unavailable: {error}', file=sys.stderr)


if __name__ == '__main__':
    main()
