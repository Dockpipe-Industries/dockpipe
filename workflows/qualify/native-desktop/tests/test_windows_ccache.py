"""Check the Windows cache installer without contacting a release server."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

INSTALLER = Path(__file__).resolve().parents[1] / 'assets/scripts/windows-ccache.ps1'


@unittest.skipUnless(shutil.which('pwsh'), 'PowerShell is required')
class WindowsCompilerCacheTests(unittest.TestCase):
    def test_download_failure_falls_back_and_invalid_archive_stops_before_extraction(self):
        command = """
            $ErrorActionPreference = 'Stop'
            $env:CMAKE_CXX_COMPILER_LAUNCHER = $null

            function curl.exe {
                $outputIndex = [array]::IndexOf($args, '--output') + 1
                Set-Content -LiteralPath $args[$outputIndex] -Value 'bad archive'
                $global:LASTEXITCODE = [int]$env:DOWNLOAD_RESULT
            }

            function Expand-Archive {
                throw 'Unexpected extraction'
            }

            & $env:INSTALLER
            if ($env:CMAKE_CXX_COMPILER_LAUNCHER) {
                throw 'Unexpected compiler launcher'
            }
        """
        with tempfile.TemporaryDirectory() as directory:
            for download_result in ('28', '0'):
                with self.subTest(download_result=download_result):
                    environment = dict(os.environ, INSTALLER=str(INSTALLER), RUNNER_TEMP=directory,
                                       DOWNLOAD_RESULT=download_result)
                    result = subprocess.run(
                        ['pwsh', '-NoProfile', '-NonInteractive', '-Command', command],
                        env=environment, capture_output=True, text=True, timeout=15,
                    )
                    self.assertNotIn('Unexpected extraction', result.stderr)
                    if download_result == '28':
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertIn('uncached native build', result.stdout)
                    else:
                        self.assertNotEqual(result.returncode, 0)
                        self.assertIn('checksum mismatch', result.stderr)
