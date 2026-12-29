#!/usr/bin/env python3
"""Refresh version pins; Go module upgrades run separately with the new toolchain."""

import hashlib
import json
import os
from pathlib import Path
import re
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import Request, urlopen


def download(url):
    headers = {"User-Agent": "media-roller-dependency-updater"}
    if url.startswith("https://api.github.com/") and os.environ.get("GH_TOKEN"):
        headers["Authorization"] = f"Bearer {os.environ['GH_TOKEN']}"
    with urlopen(Request(url, headers=headers), timeout=60) as response:
        return response.read()


def json_url(url):
    return json.loads(download(url))


def replace_once(text, pattern, replacement):
    result, count = re.subn(pattern, lambda _: replacement, text, flags=re.MULTILINE)
    if count != 1:
        raise ValueError(f"Expected exactly one match for {pattern!r}; got {count}")
    return result


def version_tuple(version):
    return tuple(int(part) for part in version.split("."))


def supports_platforms(tag):
    platforms = {(item["os"], item["architecture"]) for item in tag["images"]}
    return {("linux", "amd64"), ("linux", "arm64")} <= platforms


def docker_tags(repository, query=None):
    params = {"page_size": 100, **(query or {})}
    url = f"https://hub.docker.com/v2/repositories/{repository}/tags?{urlencode(params)}"
    while url:
        page = json_url(url)
        yield from page["results"]
        url = page.get("next")


def latest_alpine(image, version, minimum):
    candidates = []
    for tag in docker_tags(f"library/{image}", {"name": f"{version}-alpine"}):
        match = re.fullmatch(re.escape(version) + r"-alpine(\d+\.\d+)", tag["name"])
        if match and supports_platforms(tag) and version_tuple(match[1]) >= version_tuple(minimum):
            candidates.append(match[1])
    if not candidates:
        raise ValueError(f"No multi-platform {image}:{version}-alpine >= {minimum}")
    return max(candidates, key=version_tuple)


def latest_python(minimum_version, minimum_alpine):
    # The official image manifest lists maintained tags without traversing years
    # of Docker Hub history. Check publication and architectures on Docker Hub.
    manifest = download("https://raw.githubusercontent.com/docker-library/official-images/master/library/python").decode()
    candidates = set()
    for line in manifest.splitlines():
        if not line.startswith("Tags: "):
            continue
        for name in line.removeprefix("Tags: ").split(", "):
            match = re.fullmatch(r"(3\.\d+\.\d+)-alpine(\d+\.\d+)", name)
            if (match and version_tuple(match[1]) >= version_tuple(minimum_version)
                    and version_tuple(match[2]) >= version_tuple(minimum_alpine)):
                candidates.add((match[1], match[2]))
    for version, alpine in sorted(candidates, key=lambda pair: tuple(map(version_tuple, pair)), reverse=True):
        try:
            tag = json_url(f"https://hub.docker.com/v2/repositories/library/python/tags/{version}-alpine{alpine}")
        except HTTPError as error:
            if error.code == 404:
                continue  # Manifest updates may precede image publication.
            raise
        if supports_platforms(tag):
            return version, alpine
    raise ValueError("No published stable Python image satisfies the current version and Alpine pins")


def ffmpeg_version(tag):
    match = re.fullmatch(r"(\d+\.\d+(?:\.\d+)?)(?:-(\d+))?", tag)
    if not match:
        raise ValueError(f"Unrecognized FFmpeg image tag: {tag}")
    version = version_tuple(match[1])
    return (*version, *([0] * (3 - len(version))), int(match[2] or 0))


def latest_ffmpeg(minimum):
    candidates = []
    for tag in docker_tags("mwader/static-ffmpeg"):
        if re.fullmatch(r"\d+\.\d+(?:\.\d+)?(?:-\d+)?", tag["name"]):
            if supports_platforms(tag) and ffmpeg_version(tag["name"]) >= ffmpeg_version(minimum):
                candidates.append(tag["name"])
    if not candidates:
        raise ValueError("No published stable FFmpeg image satisfies the current pin")
    return max(candidates, key=ffmpeg_version)


def latest_golangci_lint(minimum):
    release = json_url("https://api.github.com/repos/golangci/golangci-lint/releases/latest")
    version = release["tag_name"].removeprefix("v")
    if (release["draft"] or release["prerelease"] or not re.fullmatch(r"\d+\.\d+\.\d+", version)
            or version_tuple(version) < version_tuple(minimum)):
        raise ValueError(f"Invalid golangci-lint release or attempted downgrade: {version}")
    return version


def latest_yt_dlp():
    release = json_url("https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest")
    version = release["tag_name"]
    if release["prerelease"] or release["draft"] or not re.fullmatch(r"\d{4}\.\d{2}\.\d{2}", version):
        raise ValueError(f"Unexpected yt-dlp release: {version}")
    base = f"https://github.com/yt-dlp/yt-dlp/releases/download/{version}/"
    sums = download(base + "SHA2-256SUMS").decode()
    checksum = next(line.split()[0] for line in sums.splitlines()
                    if len(line.split()) == 2 and line.split()[1] in ("yt-dlp", "*yt-dlp"))
    if not re.fullmatch(r"[0-9a-f]{64}", checksum):
        raise ValueError("Invalid yt-dlp checksum")
    if hashlib.sha256(download(base + "yt-dlp")).hexdigest() != checksum:
        raise ValueError("yt-dlp checksum verification failed")
    return version, checksum


def main():
    docker_path = Path("Dockerfile")
    docker = docker_path.read_text()
    go_image = re.search(r"^FROM golang:(\d+\.\d+\.\d+)-alpine(\d+\.\d+) AS builder$", docker, re.M)
    python_image = re.search(r"^FROM python:(\d+\.\d+\.\d+)-alpine(\d+\.\d+)$", docker, re.M)
    ffmpeg_images = re.findall(r"^COPY --from=mwader/static-ffmpeg:(\S+) /ff(?:mpeg|probe) +/usr/local/bin/$", docker, re.M)
    tools_path = Path(".tool-versions")
    tools = tools_path.read_text()
    lint_pin = re.search(r"^golangci-lint (\d+\.\d+\.\d+)$", tools, re.M)
    if not go_image or not python_image or len(ffmpeg_images) != 2 or len(set(ffmpeg_images)) != 1 or not lint_pin:
        raise ValueError("Unrecognized or inconsistent dependency pins")
    releases = json_url("https://go.dev/dl/?mode=json")
    go_version = max((release["version"].removeprefix("go") for release in releases
                      if release["stable"] and re.fullmatch(r"go\d+\.\d+\.\d+", release["version"])),
                     key=version_tuple)
    if version_tuple(go_version) < version_tuple(go_image[1]):
        raise ValueError("Refusing to downgrade Go")
    go_alpine = latest_alpine("golang", go_version, go_image[2])
    python_version, python_alpine = latest_python(python_image[1], python_image[2])
    ffmpeg = latest_ffmpeg(ffmpeg_images[0])
    lint_version = latest_golangci_lint(lint_pin[1])
    yt_version, checksum = latest_yt_dlp()
    current_yt = re.search(r"releases/download/(\d{4}\.\d{2}\.\d{2})/yt-dlp", docker)
    if not current_yt or yt_version < current_yt[1]:
        raise ValueError("Unrecognized yt-dlp pin or attempted downgrade")
    docker = replace_once(docker, r"^FROM golang:.* AS builder$",
                          f"FROM golang:{go_version}-alpine{go_alpine} AS builder")
    docker = replace_once(docker, r"^FROM python:.*$",
                          f"FROM python:{python_version}-alpine{python_alpine}")
    for binary in ("ffmpeg", "ffprobe"):
        docker = replace_once(docker, rf"^COPY --from=mwader/static-ffmpeg:\S+ /{binary} +/usr/local/bin/$",
                              f"COPY --from=mwader/static-ffmpeg:{ffmpeg} /{binary} /usr/local/bin/")
    docker = replace_once(docker, r"https://github\.com/yt-dlp/yt-dlp/releases/download/[^/]+/yt-dlp",
                          f"https://github.com/yt-dlp/yt-dlp/releases/download/{yt_version}/yt-dlp")
    docker = replace_once(docker, r'[0-9a-f]{64} /usr/local/bin/yt-dlp',
                          f"{checksum} /usr/local/bin/yt-dlp")
    mod_path = Path("go.mod")
    mod = replace_once(mod_path.read_text(), r"^go \S+$", f"go {go_version}")
    tools = replace_once(tools, r"^golang \S+$", f"golang {go_version}")
    tools = replace_once(tools, r"^golangci-lint \S+$", f"golangci-lint {lint_version}")
    # Resolve and verify every upstream artifact before changing any files.
    docker_path.write_text(docker)
    mod_path.write_text(mod)
    tools_path.write_text(tools)
    print(f"Go {go_version}; Python {python_version}; FFmpeg image {ffmpeg}; "
          f"golangci-lint {lint_version}; yt-dlp {yt_version}; Alpine builder {go_alpine}, runtime {python_alpine}")


if __name__ == "__main__":
    main()
