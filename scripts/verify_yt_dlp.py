"""Verify official stable builds and nightly updates with the same pinned signer."""
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from urllib.request import urlopen


# Reviewed trust anchor from https://github.com/yt-dlp/yt-dlp/blob/master/public.key
SIGNER = "AC0CBBE6848D6A873464AF4E57CF65933B5A7581"


def verify_signature(sums, signature):
    with tempfile.TemporaryDirectory() as tmp:
        home = Path(tmp)
        # Docker prepares this public keyring once in the verifier stage.
        keyring = Path(__file__).with_name("yt-dlp.gpg")
        if not keyring.exists():
            keyring = home / "yt-dlp.gpg"
            subprocess.run(["gpg", "--no-options", "--batch", "--homedir", tmp, "--dearmor",
                            "--output", keyring, Path(__file__).with_name("yt-dlp.asc")], check=True)
        (home / "sums").write_bytes(sums)
        (home / "sig").write_bytes(signature)
        result = subprocess.run(["gpgv", "--homedir", tmp, "--keyring", keyring, "--status-fd", "1",
                                 home / "sig", home / "sums"], check=True, stdout=subprocess.PIPE, text=True)
        if not any(line.startswith(f"[GNUPG:] VALIDSIG {SIGNER} ") for line in result.stdout.splitlines()):
            raise ValueError("Unexpected yt-dlp signing key")


STABLE = r"\d{4}\.\d{2}\.\d{2}"
NIGHTLY = STABLE + r"\.\d{6}"
NIGHTLY_REPO = "yt-dlp/yt-dlp-nightly-builds"


def fetch(version, *, nightly=False):
    if not re.fullmatch(NIGHTLY if nightly else STABLE, version):
        raise ValueError("Invalid yt-dlp release version")

    def asset(name):
        repo = NIGHTLY_REPO if nightly else "yt-dlp/yt-dlp"
        url = f"https://github.com/{repo}/releases/download/{version}/{name}"
        with urlopen(url, timeout=60) as response:
            limit = 32 * 1024 * 1024 if name == "yt-dlp" else 1024 * 1024
            data = response.read(limit + 1)
            if len(data) > limit:
                raise ValueError(f"Unexpectedly large {name}")
            return data

    sums = asset("SHA2-256SUMS")
    verify_signature(sums, asset("SHA2-256SUMS.sig"))
    matches = re.findall(r"^([a-f0-9]{64}) [ *]yt-dlp$", sums.decode(), re.MULTILINE)
    if len(matches) != 1:
        raise ValueError("Missing or duplicate yt-dlp checksum")
    binary = asset("yt-dlp")
    if hashlib.sha256(binary).hexdigest() != matches[0]:
        raise ValueError("yt-dlp checksum verification failed")
    return matches[0], binary


def version_of(path):
    version = subprocess.check_output([sys.executable, "-I", path, "--ignore-config", "--version"],
                                      text=True, timeout=30).strip()
    if not re.fullmatch(STABLE, version) and not re.fullmatch(NIGHTLY, version):
        raise ValueError("Invalid installed yt-dlp version")
    return version


def update_nightly(destination):
    with urlopen(f"https://api.github.com/repos/{NIGHTLY_REPO}/releases/latest", timeout=30) as response:
        version = json.loads(response.read(1024 * 1024))["tag_name"]
    if not re.fullmatch(NIGHTLY, version):
        raise ValueError("Invalid nightly release tag")

    current = destination if destination.exists() else Path(__file__).with_name("yt-dlp")
    # Fixed-width upstream tags sort chronologically, including same-day nightlies.
    if version <= version_of(current):
        return

    _, binary = fetch(version, nightly=True)
    with tempfile.TemporaryDirectory(dir=destination.parent) as tmp:
        candidate = Path(tmp) / "candidate.pyz"
        candidate.write_bytes(binary)
        candidate.chmod(0o400)
        if version_of(candidate) != version:
            raise ValueError("Signed artifact does not match the requested nightly version")
        candidate.replace(destination)


if __name__ == "__main__":
    if sys.argv[1:] == ["--nightly"]:
        update_nightly(Path.home() / "yt-dlp.pyz")
    else:
        version, pin, output = sys.argv[1:]
        digest, artifact = fetch(version)
        if digest != pin:
            sys.exit("Signed yt-dlp release does not match Dockerfile pin")
        Path(output).write_bytes(artifact)
