import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from entrypoint import runtime_identity, settings


class EntrypointTests(unittest.TestCase):
    def test_defaults_and_unraid(self):
        self.assertEqual(settings({}), (None, None))
        self.assertEqual(settings(dict(PUID="99", PGID="100", UMASK="000")), ((99, 100), 0))
        self.assertEqual(settings(dict(UMASK="0022")), (None, 0o22))
        self.assertEqual(runtime_identity(None, 0, 0), (99, 100))
        self.assertEqual(runtime_identity((101, 102), 0, 0), (101, 102))
        self.assertEqual(runtime_identity(None, 456, 789), (456, 789))
        self.assertEqual(runtime_identity((456, 789), 456, 789), (456, 789))

    def test_bad_settings(self):
        for env in [dict(PUID="99"), dict(PGID="100"), dict(PUID="-1", PGID="1"),
                    dict(PUID="00", PGID="100"), dict(PUID="99", PGID="0"),
                    dict(PUID="99", PGID="4294967295"), dict(UMASK="888"), dict(UMASK="0x2")]:
            with self.subTest(env=env), self.assertRaises(ValueError):
                settings(env)
        with self.assertRaises(ValueError):
            runtime_identity((99, 100), 101, 100)
        with self.assertRaises(ValueError):
            runtime_identity(None, 123, 0)

    def test_child_inherits_mask(self):
        with tempfile.TemporaryDirectory() as tmp:
            # Root test runners drop to 99:100 before creating the test files.
            if os.geteuid() == 0:
                os.chown(tmp, 99, 100)
            for mask in ["000", "002", "027"]:
                file = Path(tmp) / mask
                subprocess.run([sys.executable, "-I", Path(__file__).with_name("entrypoint.py"),
                                "/bin/sh", "-ec", 'test "$(id -u)" != 0; touch "$1"; rmdir "$HOME"', "test", file],
                               env={"UMASK": mask, "MR_DOWNLOAD_DIR": tmp, "PATH": os.environ["PATH"]}, check=True)
                self.assertEqual(file.stat().st_mode & 0o777, 0o666 & ~int(mask, 8))
