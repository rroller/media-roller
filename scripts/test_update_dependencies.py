import hashlib
from io import BytesIO
import subprocess
from contextlib import chdir
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from urllib.error import HTTPError

import update_dependencies as updater


def tag(name, architectures=("amd64", "arm64")):
    return {"name": name, "images": [
        {"os": "linux", "architecture": arch} for arch in architectures]}


class UpdateTests(unittest.TestCase):
    def test_python_selects_published_stable_image_without_alpine_downgrade(self):
        manifest = b"\n".join([
            b"Tags: 3.16.0a3-alpine3.25, 3.16-rc-alpine3.25",
            b"Tags: 3.15.10-alpine3.25, 3.15.10-alpine3.24",
            b"Tags: 3.15.9-alpine3.25, 3.15-alpine3.25",
        ])
        with patch.object(updater, "download", return_value=manifest):
            with patch.object(updater, "json_url", return_value=tag("3.15.10-alpine3.25")) as fetch:
                self.assertEqual(updater.latest_python("3.15.2", "3.25"), ("3.15.10", "3.25"))
                self.assertTrue(fetch.call_args.args[0].endswith("/3.15.10-alpine3.25"))

    def test_python_skips_unpublished_or_single_platform_images(self):
        manifest = b"Tags: 3.15.5-alpine3.25, 3.15.4-alpine3.25, 3.15.3-alpine3.25"
        responses = [HTTPError("url", 404, "not published", {}, None),
                     tag("3.15.4-alpine3.25", ("amd64",)), tag("3.15.3-alpine3.25")]
        with patch.object(updater, "download", return_value=manifest):
            with patch.object(updater, "json_url", side_effect=responses):
                self.assertEqual(updater.latest_python("3.15.2", "3.25"), ("3.15.3", "3.25"))

    def test_python_refuses_version_downgrade(self):
        with patch.object(updater, "download", return_value=b"Tags: 3.15.2-alpine3.25"):
            with self.assertRaises(ValueError):
                updater.latest_python("3.15.3", "3.25")

    def test_ffmpeg_selects_numeric_version_and_revision_across_pages(self):
        pages = [
            {"results": [tag("9.9-3"), tag("latest"), tag("9.10-gzip-test"),
                         tag("9.11-1", ("amd64",))], "next": "page2"},
            {"results": [tag("9.10"), tag("9.10-1"), tag("9.10-2"), tag("9.10-2-amd64")]},
        ]
        with patch.object(updater, "json_url", side_effect=pages):
            self.assertEqual(updater.latest_ffmpeg("9.1-1"), "9.10-2")
        self.assertGreater(updater.ffmpeg_version("9.1.1"), updater.ffmpeg_version("9.1-10"))

    def test_ffmpeg_refuses_downgrade(self):
        with patch.object(updater, "json_url", return_value={"results": [tag("9.0.2-1")]}):
            with self.assertRaises(ValueError):
                updater.latest_ffmpeg("9.1-1")

    def test_linter_accepts_stable_release(self):
        release = {"tag_name": "v2.16.0", "draft": False, "prerelease": False}
        with patch.object(updater, "json_url", return_value=release):
            self.assertEqual(updater.latest_golangci_lint("2.13.2"), "2.16.0")

    def test_linter_rejects_prerelease_draft_and_downgrade(self):
        for version, draft, prerelease in [("v2.17.0-rc1", False, True),
                                            ("v2.17.0", True, False), ("v2.12.0", False, False)]:
            with self.subTest(version=version, draft=draft):
                release = {"tag_name": version, "draft": draft, "prerelease": prerelease}
                with patch.object(updater, "json_url", return_value=release):
                    with self.assertRaises(ValueError):
                        updater.latest_golangci_lint("2.13.2")

    def test_main_updates_all_pins_idempotently_and_preserves_files_on_failure(self):
        pin = "@sha256:" + "1" * 64
        docker = "\n".join([
            "FROM golang:1.27.4-alpine3.24" + pin + " AS builder",
            "FROM python:3.15.2-alpine3.24" + pin + " AS python-base",
            "COPY --from=mwader/static-ffmpeg:9.0.2-1" + pin + " /ffmpeg  /usr/local/bin/",
            "COPY --from=mwader/static-ffmpeg:9.0.2-1" + pin + " /ffprobe /usr/local/bin/",
            "ARG YTDLP_VERSION=2026.11.23",
            "ARG YTDLP_SHA256=" + "a" * 64,
        ]) + "\n"
        files = {"Dockerfile": docker, "requirements.txt": "old pins", "go.mod": "module media-roller\n\ngo 1.27.4\n",
                 ".tool-versions": "golang 1.27.4\ngolangci-lint 2.13.2\n"}
        releases = [{"version": "go1.27.5", "stable": True}, {"version": "go1.28rc1", "stable": False}]
        with tempfile.TemporaryDirectory() as directory, chdir(directory):
            for name, text in files.items():
                Path(name).write_text(text)
            with (patch.object(updater, "json_url", return_value=releases),
                  patch.object(updater, "latest_alpine", return_value="3.25"),
                  patch.object(updater, "latest_python", return_value=("3.15.3", "3.25")),
                  patch.object(updater, "latest_ffmpeg", return_value="9.1-1"),
                  patch.object(updater, "latest_golangci_lint", return_value="2.16.0"),
                  patch.object(updater, "image_pin", side_effect=lambda repo, name: name + pin),
                  patch.object(updater, "python_pins", return_value="new pins"),
                  patch.object(updater, "latest_yt_dlp") as yt):
                yt.side_effect = ValueError("checksum verification failed")
                with self.assertRaises(ValueError):
                    updater.main()
                self.assertEqual({name: Path(name).read_text() for name in files}, files)
                yt.side_effect = None
                yt.return_value = ("2026.12.12", "b" * 64)
                updater.main()
                first = {name: Path(name).read_text() for name in files}
                self.assertIn("python:3.15.3-alpine3.25" + pin, first["Dockerfile"])
                self.assertIn("ARG YTDLP_SHA256=" + "b" * 64, first["Dockerfile"])
                self.assertEqual(first["requirements.txt"], "new pins")
                self.assertEqual(first["Dockerfile"].count("mwader/static-ffmpeg:9.1-1"), 2)
                self.assertIn("golang:1.27.5-alpine3.25", first["Dockerfile"])
                self.assertIn("go 1.27.5", first["go.mod"])
                self.assertIn("golang 1.27.5", first[".tool-versions"])
                self.assertIn("golangci-lint 2.16.0", first[".tool-versions"])
                updater.main()
                self.assertEqual({name: Path(name).read_text() for name in files}, first)

    def test_selects_newest_numeric_alpine_across_pages_with_both_platforms(self):
        pages = [
            {"results": [tag("1.27.4-alpine3.9"), tag("1.27.4-alpine3.25", ("amd64",)),
                         tag("1.27.4-alpine"), tag("1.27.3-alpine3.26")], "next": "page2"},
            {"results": [tag("1.27.4-alpine3.24"), tag("1.27.4-alpine3.23")], "next": None},
        ]
        with patch.object(updater, "json_url", side_effect=pages):
            self.assertEqual(updater.latest_alpine("golang", "1.27.4", "3.23"), "3.24")

    def test_refuses_alpine_downgrade_or_missing_architecture(self):
        page = {"results": [tag("3.15.2-alpine3.23"), tag("3.15.2-alpine3.25", ("amd64",))]}
        with patch.object(updater, "json_url", return_value=page):
            with self.assertRaises(ValueError):
                updater.latest_alpine("python", "3.15.2", "3.24")

    def test_checks_downloaded_executable_against_published_checksum(self):
        artifact = b"release executable"
        digest = hashlib.sha256(artifact).hexdigest()
        verify = updater.verify_yt_dlp
        for binary in (artifact, b"corrupt"):
            responses = [BytesIO(f"{digest}  yt-dlp\n".encode()), BytesIO(b"sig"), BytesIO(binary)]
            with (patch.object(verify, "urlopen", side_effect=responses),
                  patch.object(verify, "verify_signature") as check):
                if binary == artifact:
                    self.assertEqual(verify.fetch("2026.10.26"), (digest, artifact))
                else:
                    with self.assertRaisesRegex(ValueError, "checksum verification failed"):
                        verify.fetch("2026.10.26")
                check.assert_called_once_with(f"{digest}  yt-dlp\n".encode(), b"sig")

    def test_invalid_signature_stops_before_downloading_executable(self):
        verify = updater.verify_yt_dlp
        with patch.object(verify, "urlopen", side_effect=[BytesIO(b"sums"), BytesIO(b"fake")]) as get:
            with self.assertRaises(subprocess.CalledProcessError):
                verify.fetch("2026.12.12")
            self.assertEqual(get.call_count, 2)

    def test_image_requires_multiarch_digest(self):
        for item in [dict(tag("v"), digest="latest"), dict(tag("v", ("amd64",)), digest="sha256:" + "0"*64)]:
            with patch.object(updater, "json_url", return_value=item), self.assertRaises(ValueError):
                updater.image_pin("library/python", "v")

    def test_curl_cffi_stays_on_supported_patch_line(self):
        releases = {v: [{"yanked": False}] for v in ("0.17.9", "0.17.10", "0.17.11rc1", "0.18.0")}
        releases["0.17.11"] = [{"yanked": True}]
        self.assertEqual(updater.curl_cffi_release(releases), ("0.17.10", releases["0.17.10"]))
        with self.assertRaises(ValueError):
            updater.curl_cffi_release({"0.18.0": releases["0.18.0"]})

    def test_wheel_digest_and_downgrade(self):
        for version, digest in [("0.17.0", "0"*64), ("0.17.2", "malformed")]:
            data = {"releases": {version: [
                {"yanked": False, "filename": "test-py3-none-any.whl", "digests": {"sha256": digest}}]}}
            with patch.object(updater, "json_url", return_value=data), self.assertRaises(ValueError):
                updater.python_pins("curl_cffi==0.17.1 --hash=sha256:old", "3.15.3")

    def test_rejects_prerelease(self):
        release = {"tag_name": "2026.10.26", "draft": False, "prerelease": True}
        with patch.object(updater, "json_url", return_value=release):
            with self.assertRaises(ValueError):
                updater.latest_yt_dlp()

    def test_rejects_missing_or_duplicate_pins(self):
        for text in ("missing", "go 1.27.4\ngo 1.27.3\n"):
            with self.assertRaises(ValueError):
                updater.replace_once(text, r"^go \S+$", "go 1.27.5")


if __name__ == "__main__":
    unittest.main()
