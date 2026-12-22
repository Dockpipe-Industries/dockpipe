"""Exercise the combined SPK session with stand-ins for the graphical programs."""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SESSION = Path(__file__).resolve().parents[1] / 'assets/desktop/session.sh'


class DesktopSessionTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix='desktop home ')
        self.addCleanup(temporary.cleanup)
        self.home = Path(temporary.name)
        self.autostart = self.home / '.config/autostart'
        self.autostart.mkdir(parents=True)
        self.registration = self.autostart / 'com.dockpipe.remote.worker.012345abcdef.desktop'
        self.digest = 'a' * 64
        self.header = f'# Dockpipe executable sha256: {self.digest}\n'

        self.program('openbox', 'exit 0')
        self.program('dockpipe', """
            printf '%s\\n' "$XDG_CURRENT_DESKTOP" "$@" >> "$HOME/requests"
        """)
        self.program('dockpipe-launcher', """
            printf '%s\\n' "$XDG_CURRENT_DESKTOP" "$XDG_CONFIG_HOME" >> "$HOME/windows"
            if [ -f "$HOME/reopen" ]; then
                mv "$HOME/reopen" "$HOME/reopened"
                exit 0
            fi
            kill -TERM "$PPID"
        """)

    def program(self, name, body):
        path = self.home / name
        path.write_text('#!/bin/sh\n' + body + '\n')
        path.chmod(0o755)

    def run_session(self):
        environment = {'HOME': str(self.home), 'PATH': f'{self.home}:{os.defpath}', 'DISPLAY': ':42'}
        return subprocess.run(
            ['sh', str(SESSION)], env=environment, check=True, timeout=5,
            capture_output=True, text=True,
        )

    def test_registered_worker_resumes_once_per_session_and_stays_removed(self):
        self.registration.write_text(self.header + '[Desktop Entry]\nExec=untrusted-command\n')
        (self.home / 'reopen').touch()
        self.run_session()
        self.run_session()
        self.registration.unlink()
        self.run_session()

        request = [
            'Openbox', 'remote', 'service-worker-desktop', '--request', str(self.registration),
            '--expected-digest', self.digest,
        ]
        self.assertEqual((self.home / 'requests').read_text().splitlines(), request * 2)
        window = ['Openbox', str(self.home / '.config')]
        self.assertEqual((self.home / 'windows').read_text().splitlines(), window * 4)

    def test_invalid_or_unrelated_entries_do_not_prevent_gui_startup(self):
        unrelated = self.autostart / 'other.desktop'
        unrelated.write_text(self.header)
        self.registration.symlink_to(unrelated)
        malformed = self.autostart / 'com.dockpipe.remote.worker.aaaaaaaaaaaa.desktop'
        malformed.write_text(self.header.rstrip() + ' extra\n')

        result = self.run_session()

        self.assertIn('Invalid worker registration', result.stderr)
        self.assertFalse((self.home / 'requests').exists())
        self.assertTrue((self.home / 'windows').exists())
