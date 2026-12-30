import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from entrypoint import settings


class EntrypointTests(unittest.TestCase):
    def test_defaults_and_unraid(self):
        self.assertEqual(settings({}), (None, None))
        self.assertEqual(settings(dict(PUID="99", PGID="100", UMASK="000")), ((99, 100), 0))
        self.assertEqual(settings(dict(UMASK="0022")), (None, 0o22))

    def test_bad_settings(self):
        for env in [dict(PUID="99"), dict(PGID="100"), dict(PUID="-1", PGID="1"),
                    dict(PUID="99", PGID="4294967295"), dict(UMASK="888"), dict(UMASK="0x2")]:
            with self.subTest(env=env), self.assertRaises(ValueError):
                settings(env)

    def test_child_inherits_mask(self):
        with tempfile.TemporaryDirectory() as tmp:
            for mask in ["000", "002", "027"]:
                file = Path(tmp) / mask
                subprocess.run([sys.executable, "-I", Path(__file__).with_name("entrypoint.py"),
                                "/bin/sh", "-c", 'touch "$1"', "test", file],
                               env={"UMASK": mask, "PATH": os.environ["PATH"]}, check=True)
                self.assertEqual(file.stat().st_mode & 0o777, 0o666 & ~int(mask, 8))
