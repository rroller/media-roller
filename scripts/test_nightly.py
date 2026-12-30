from io import BytesIO
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from urllib.error import URLError

import verify_yt_dlp as verifier


class NightlyTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dest = Path(tmp.name) / "yt-dlp.pyz"
        self.dest.write_bytes(b"working nightly")
        self.latest = "2026.12.22.232701"
        self.start = "2026.12.20.232701"
        self.lookup = patch.object(verifier, "urlopen")
        self.lookup.start().return_value = BytesIO(b'{"tag_name":"2026.12.22.232701"}')
        self.addCleanup(self.lookup.stop)

    def test_verified_nightly_replaces_previous_archive(self):
        with (patch.object(verifier, "version_of", side_effect=[self.start, self.latest]),
              patch.object(verifier, "fetch", return_value=("digest", b"new nightly")) as fetch):
            verifier.update_nightly(self.dest)
        fetch.assert_called_once_with(self.latest, nightly=True)
        self.assertEqual(self.dest.read_bytes(), b"new nightly")
        self.assertEqual(self.dest.stat().st_mode & 0o777, 0o400)

    def test_no_downgrade_or_reinstall(self):
        with (patch.object(verifier, "version_of", return_value=self.latest),
              patch.object(verifier, "fetch") as fetch):
            verifier.update_nightly(self.dest)
        fetch.assert_not_called()
        self.assertEqual(self.dest.read_bytes(), b"working nightly")

    def test_reject_other_signed_version_before_activation(self):
        with (patch.object(verifier, "version_of", side_effect=[self.start, "2025.01.01"]),
              patch.object(verifier, "fetch", return_value=("digest", b"older")),
              self.assertRaisesRegex(ValueError, "does not match")):
            verifier.update_nightly(self.dest)
        self.assertEqual(list(self.dest.parent.iterdir()), [self.dest])
        self.assertEqual(self.dest.read_bytes(), b"working nightly")

    def test_failed_verification_keeps_working_archive(self):
        with (patch.object(verifier, "version_of", return_value=self.start),
              patch.object(verifier, "fetch", side_effect=ValueError("bad signature")),
              self.assertRaisesRegex(ValueError, "bad signature")):
            verifier.update_nightly(self.dest)
        self.assertEqual(self.dest.read_bytes(), b"working nightly")

    def test_network_failure_keeps_bundled_fallback(self):
        self.dest.unlink()
        with (patch.object(verifier, "urlopen", side_effect=URLError("offline")),
              self.assertRaises(URLError)):
            verifier.update_nightly(self.dest)
        self.assertFalse(self.dest.exists())
