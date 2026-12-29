# Media Roller
A mobile friendly tool for downloading videos from social media.
The backend is a Golang server that will take a URL (YouTube, Reddit, Twitter, etc),
download the video file, and return a URL to directly download the video. The video will be transcoded to produce a single mp4 file.

This is built on [yt-dlp](https://github.com/yt-dlp/yt-dlp). The container ships a checksum-verified release; media-roller updates yt-dlp to the latest nightly at startup and every 12 hours. Container builds do not call the nightly update API.

Note: This was written to run on a home network and should not be exposed to public traffic. There's no auth.

![Screenshot 1](https://i.imgur.com/lxwf1qU.png)

![Screenshot 2](https://i.imgur.com/TWAtM7k.png)


# Running
Make sure you have [yt-dlp](https://github.com/yt-dlp/yt-dlp) and [FFmpeg](https://github.com/FFmpeg/FFmpeg) installed then pull the repo and run:
```bash
./run.sh
```
Or for docker locally:
```bash
 ./docker-build.sh
 ./docker-run.sh
```

With Docker, published to both dockerhub and github.
* ghcr: `docker pull ghcr.io/rroller/media-roller:master`
* dockerhub: `docker pull ronnieroller/media-roller`

See:
* https://github.com/rroller/media-roller/pkgs/container/media-roller
* https://hub.docker.com/repository/docker/ronnieroller/media-roller

The files are saved to the /download directory which you can mount as needed.

## Environment variables
* `MR_DOWNLOAD_DIR` where videos are saved. Defaults to `/download`
* `MR_PROXY` will pass the value to yt-dlp witht he `--proxy` argument. Defaults to empty
* `MR_MEDIA_LIST_ENABLED` controls the Downloads library on the home page. Defaults to `true`; set to `false` to hide it.
* `MR_COOKIES_DIR` is the directory containing `cookies.txt`. Defaults to `cookies` (`/app/cookies` in Docker).

## Cookies

Place a Netscape-format `cookies.txt` export in a directory on the server. When
present, the app passes `--cookies <directory>/cookies.txt` to yt-dlp for downloads
from both the web form and API. If the file is absent, downloads run without cookies.
To refresh or remove cookies, replace or delete the file in that directory.

For local runs:

```bash
MR_COOKIES_DIR="/absolute/path/to/cookies" ./run.sh
```

For Docker, mount the directory containing `cookies.txt`:

```bash
docker run -p 3000:3000 \
  -v "$(pwd)/download:/download" \
  -v "/absolute/path/to/cookies:/app/cookies" \
  ronnieroller/media-roller
```

`./docker-run.sh` mounts `./cookies` by default; set `MR_COOKIES_DIR` to use another
host directory. The cookie file and directory must be writable by yt-dlp, which
updates its cookie jar. Keep this directory outside the download and static
folders. The default cookie directory and `*cookies*.txt` exports are excluded
from Git and Docker build contexts.

Cookies and proxies are configured on the server through `MR_COOKIES_DIR` and
`MR_PROXY`. HTTP requests cannot override cookies, proxies, or output paths.

# Daily dependency updates

The **Daily dependency updates** GitHub Actions workflow runs daily at 10:23 UTC
and can also be started manually from the Actions tab. It opens or refreshes a
single PR with stable Go, Python, yt-dlp, FFmpeg, and golangci-lint releases,
Go module upgrades, and the newest compatible Alpine image variants available
for both amd64 and arm64. Prereleases and image tags missing either architecture
are excluded, and the updater refuses version downgrades.

Before opening the PR, it verifies the yt-dlp checksum, runs Go tests,
golangci-lint, and the application build, and builds both container platforms
without publishing.
Updates are merged through normal PR review. The workflow requires the repository
setting **Actions → General → Workflow permissions → Allow GitHub Actions to
create and approve pull requests**. Its schedule becomes active after the workflow
is merged into the default branch.

The **CI** workflow runs on pull requests and pushes to `master`. It runs the
updater tests, Go tests, golangci-lint, and the application build, then builds
the container separately for amd64 and arm64 without publishing images.
PRs created with the daily workflow's `GITHUB_TOKEN` do not trigger another CI
run; that workflow performs the same validation before opening the PR.

# API
To download a video directly, use the API endpoint:

```
/api/download?url=SOME_URL
```

For iOS Photos-compatible output, add `preset=ios`:

```
/api/download?preset=ios&url=SOME_URL
```

The iOS preset returns an MP4 encoded with H.264 video and AAC audio so the
Shortcuts app can save downloaded videos directly to Photos.

Requests accept HTTP/HTTPS media URLs, `preset=ios`, and the media-selection
options `--format` and `--format-sort`. Other downloader options are rejected
with HTTP 400. Duplicate download parameters and empty option values are also
rejected.

Create a bookmarklet, allowing one click downloads (From a PC):

```
javascript:(location.href="http://127.0.0.1:3000/fetch?url="+encodeURIComponent(location.href));
```

# Integrating with mobile
After you have your server up, install this shortcut. Update the endpoint to your server address by editing the shortcut before running it. 

https://www.icloud.com/shortcuts/12d5ab16ee3b4aa48cccfcb305ca03e4

# Unraid
media-roller is available in Unraid and can be found on the "Apps" tab by searching its name.
