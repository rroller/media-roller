# Media Roller
Download videos, MP3 audio, images, animated GIFs and Reddit galleries from your phone or browser.
Paste a link into the web form to preview and save the file, or send the link
to the API from a shortcut. Videos default to MP4. Images keep their original format.

Media Roller checks for [yt-dlp](https://github.com/yt-dlp/yt-dlp) nightly
updates on startup and every 12 hours by default. Docker verifies each
nightly before switching versions. The About page shows the active version.

Open **About** to see the Media Roller release, Git commit, UTC build date
and Alpine Linux version (on Alpine). Local builds show Development.
Dependency warnings explain which features may be affected. Checks run
when you open About and are cached for 30 seconds or until yt-dlp changes
version. The home page does not run these checks.

Note: This was written to run on a home network and should not be exposed to public traffic. There's no auth.

![Screenshot 1](https://i.imgur.com/lxwf1qU.png)

![Screenshot 2](https://i.imgur.com/TWAtM7k.png)


# Running
For local use, install [yt-dlp](https://github.com/yt-dlp/yt-dlp),
[FFmpeg](https://github.com/FFmpeg/FFmpeg) and curl (for images).
For Muse share links, yt-dlp also needs a compatible `curl_cffi` (currently
`0.17.x`) to handle HTTP 103 Early Hints. Check `yt-dlp --list-impersonate-targets`
for available browsers. The Docker image includes these dependencies.

To run locally, clone the repo and run
```bash
./run.sh
```
Or for docker locally:
```bash
 ./docker-build.sh
 ./docker-run.sh
```

With Docker, published to both dockerhub and github.
* ghcr: `docker pull ghcr.io/rroller/media-roller:latest`
* dockerhub: `docker pull ronnieroller/media-roller`

See:
* https://github.com/rroller/media-roller/pkgs/container/media-roller
* https://hub.docker.com/repository/docker/ronnieroller/media-roller

The files are saved to the /download directory which you can mount as needed.

## Environment variables
* `MR_YTDLP_AUTO_UPDATE` defaults to `true`. Set it to `false` to stay on the bundled version. See [updates and verification](#updates-and-verification).
* `MR_DOWNLOAD_DIR` where downloads are saved. Defaults to `/download`
* `MR_PROXY` sets the default proxy for video and image downloads. Defaults to empty.
* `MR_ALLOW_PROXY_OVERRIDE` lets clients set `--proxy` per download. Defaults to `false`. Read the [proxy warning](#proxies) before enabling it.
* `MR_MEDIA_LIST_ENABLED` controls the Downloads library on the home page. Defaults to `true`; set to `false` to hide it.
* `MR_COOKIES_DIR` is the directory containing `cookies.txt`. Defaults to `cookies` (`/app/cookies` in Docker).
* `MR_MAX_CONCURRENT_DOWNLOADS` limits concurrent download jobs. Defaults to `3`.
* `MR_DOWNLOAD_TIMEOUT` sets the time limit per job. Defaults to `30m`.
* `MR_AUTO_DELETE_DAYS` sets how many days to keep downloads. Defaults to `0` (keep indefinitely).

## Updates and verification

The daily workflow opens a PR with stable yt-dlp updates, multi-platform
image digests and hashed Python wheels. Both the updater and Docker build
verify the [signed checksum list](https://github.com/yt-dlp/yt-dlp#release-files)
against the key in `scripts/yt-dlp.asc` (fingerprint
`AC0C BBE6 848D 6A87 3464 AF4E 57CF 6593 3B5A 7581`). The build also checks
the repository's SHA-256 pin. Review key changes independently before
updating the key and fingerprint. A valid signature identifies the signer
but cannot guarantee that a release is free of malicious code.

Nightly updates remain enabled by default. In Docker, Media Roller checks
the [official nightly channel](https://github.com/yt-dlp/yt-dlp-nightly-builds)
on startup and every 12 hours. It checks the same signing key and SHA-256
list, confirms the candidate reports the requested newer version, then
atomically activates the verified Python archive. The current version keeps
working during a check and after a failed update. The bundled release stays
intact and is used again on startup until an update succeeds.

Open **About** to see the latest check result, last installed update and
next scheduled check in UTC. These times reset when Media Roller starts.
**Check and update now** installs a newer nightly through the same updater
without changing the 12-hour schedule. A check that finds no new version
leaves the last update time intact. Anyone who can access the app can
trigger a check. Setting `MR_YTDLP_AUTO_UPDATE=false` disables both the
schedule and the button.

Nightlies are signed upstream but have not gone through this project's image
tests. To use only the image release, set `MR_YTDLP_AUTO_UPDATE=false` and
recreate the container. Outside Docker, Media Roller continues to invoke the
installed yt-dlp's own nightly updater, subject to its installation permissions.

Trivy reports high and critical vulnerabilities for both architectures.
A fixable critical finding blocks promotion to `latest`. The publish workflow
pushes a candidate tagged by commit, scans the exact digest, and signs the
multi-platform index in each registry with Cosign before updating `latest`.
The index includes a BuildKit software bill of materials for each platform.
To verify a new release, substitute its image digest in the following commands.

```sh
image=ghcr.io/rroller/media-roller@sha256:REPLACE_WITH_DIGEST
cosign verify --certificate-oidc-issuer=https://token.actions.githubusercontent.com \
  --certificate-identity='https://github.com/rroller/media-roller/.github/workflows/docker-publish.yml@refs/heads/master' "$image"
docker buildx imagetools inspect "$image" --format '{{ json .SBOM }}'
```

## Preview a link

Choose **Preview** to look up the first item without saving it. The title,
thumbnail, duration, source dimensions and approximate source size depend on
the site. The size can change after conversion. Preview uses one available
download slot for up to 35 seconds. It does not run when the page loads or
when you paste a URL. Download still works independently.

## Video quality

Choose **Best** for the usual preset behavior. Select a preferred resolution
directly, or use Preview to narrow the menu to the sizes reported by the
site. Portrait videos use the short side. For example, `quality=720` on
`/fetch` or `/api/download` asks yt-dlp to prefer up to 720p. If every
source is larger, yt-dlp prefers the smallest available. This does not
upscale video or force a transcode. The size in Preview describes the
default source selection.

Use this with Auto, Original, iPhone or Messaging. MP3, GIF, Data saver
and manual format overrides have their own selection rules.

## Stream without saving

Paste one video link and choose **Stream** to open its player page.
Choose **Copy link** or use **Share** on supported devices. The recipient
needs access to the same Media Roller server. They can tap **Play** to
start their own session even after you close yours.

The page address includes the original link after `#`, so share only
links you would send directly. This keeps the source out of the initial
page request. The address contains no temporary player ID or server cookies.
The original link must still work when the recipient opens it.

Use **Quality** under the video to change resolution while you watch.
Switching keeps your position and playback speed. The picker shows the
current quality even if only one stream is available. The initial choice
uses the main form's quality preference. **Download** still uses the preset
and quality from the main form.

Playback runs through Media Roller without creating a library file or queue
job. You can seek, skip 10 seconds in either direction and use fullscreen.
Some phones require a tap on Play.

The player supports browser-compatible MP4 and WebM files and, in browsers with
native HLS support such as Safari, simple unencrypted on-demand HLS streams.
For sources such as YouTube that offer higher resolutions with separate
audio, compatible browsers can play indexed, fragmented MP4 video (H.264
or AV1) with AAC audio. The player requests short ranges of each track and
synchronizes them locally. This mode disables remote playback and falls
back to a combined stream when available if a quality fails to play.
No background transcoding runs during playback.

Available qualities and seeking depend on the source and browser. Live video,
DRM and media requests requiring cookies are unsupported.

Link lookup uses the server's normal cookies and proxy settings. The relay
uses temporary in-memory references and does not forward browser cookies.
Direct relay connections exclude private network addresses. If you set
`MR_PROXY`, enforce network restrictions at the proxy as it resolves
hostnames. Leaving the page cancels the stream. Sessions expire after
four hours, and source links can expire sooner. Reopen Stream to refresh.
Up to 32 sessions and 12 simultaneous relay requests are supported.

## Batch downloads

Select **Batch** or paste multiple lines in the URL field. Enter up to 20
links, one per line, select a shared preset and quality, then choose
**Queue links**. Close the page after confirmation. Open **Queue** to
follow progress or retry failed jobs. Cached results remain in Downloads.

The form posts `urls` (newline-separated), `preset`, `quality`, and optional GIF
timing to `/api/batch`. Invalid input starts no jobs. Blank lines and repeated
requests are skipped. The normal per-link playlist behavior, cache, timeout
and concurrency settings still apply. Batch requires the shared library.

## Using the download library

Paste a link, choose a [download preset](#download-presets), then press
**Download**. Leave **Auto** selected for the usual video or image download.
The library shows 12 downloads per page, ordered by the most recently
modified download folders. Use **Previous** and **Next** to browse, or search
by title, site or file type across all pages. **Searching…** appears as you
type and the previous results stay visible until the new results arrive.
Press Enter to search immediately.

Combine a search with **All sites**, **All types** and **Any time** to narrow
the results by source, media type and when you saved the download. On small
screens, tap **Filters** to reveal these controls. The site list loads only
when you open it. **Clear filters** keeps your search text. The address bar
and page links preserve the current search and filters.

Play video or audio inline, open the source site, or download a saved file.
Deleting a gallery or playlist removes every file in that download.

The server sends the form before reading the download drive. The first
search for an uncommon term may need to read the whole library. Later
searches reuse titles and sources from unchanged files, even after a
download, deletion or cleanup. Media Roller rechecks files as needed
after a minute to pick up edits made outside the app.

Video previews use still images until you tap Play. The first two cards
can show previews immediately, and others load as you scroll. Media Roller uses FFmpeg to create
them on demand and reuses up to 128 previews in memory (at most 16 MiB of
JPEG data). It leaves the download folders and retention dates unchanged.
Cards show the title when available, the file size and the time the
download was saved. Older
downloads use existing yt-dlp metadata, falling back to the filename and
folder timestamp. Source links omit credentials, URL fragments and query
parameters except for YouTube's video ID. Links that require signed query
parameters may no longer open directly. Anyone with access to the library
can see the displayed titles and links.

## Trim a saved video

Choose **Trim** on a video. Scrub to a frame and use **Set start** or
**Set end**, or enter both times in seconds with up to three decimal
places. **Preview** plays your selection. If the browser cannot play the
source, you can still enter the times manually.

**Save clip** creates a separate H.264 MP4 with AAC audio when available.
The original stays in the library. FFmpeg re-encodes the selection so cuts
can start between keyframes. Repeating the same selection reuses the clip.

## Convert a saved download

Select **Convert** on a video card, choose a format, and press **Convert**.
For downloads with several files, select the file first. The server uses the
saved file, so you can convert it even if the original link has expired.
The result appears as a separate library card. Deleting either copy leaves
the other in place. Repeating the same conversion reuses the saved result.

Videos support **iPhone**, **Messaging**, **MP3 audio**, **GIF clip** and
**Data saver**. GIF clips use the same start and duration controls as new
downloads. MP3 needs an audio track. Saved audio files other than MP3 can
also be converted to MP3. Images and existing MP3s have no conversion menu.
**Auto** and **Original** choose streams when downloading from a site.

Use **Run in background** to keep browsing during a conversion. Conversions
share the download queue and timeout. The server uses a temporary copy
when the download drive does not support hard links.

## Download progress

The web form shows when a request is queued, downloading, converting or
complete. The Download button stays disabled while the request is active.
When yt-dlp reports a percentage, speed or estimated time remaining, the numbers
describe the current transfer. They can restart for separate video and
audio tracks. Images and transfers without a known size show an activity bar.

Choose **Run in background** to free the form for another link. Open
**Queue** at `/queue` to track jobs, cancel an active or waiting job, retry
a failed or canceled job, or download a completed result. Only the queue
page polls while visible. The queue includes API requests and conversions.
Cached downloads skip the queue.

Anyone with access can manage these shared jobs. Canceling stops the job
for all callers. Set `MR_MEDIA_LIST_ENABLED=false` to hide the library and
disable the queue page and controls. The queue shows the source host and
preset. Retry keeps the original request (including any proxy override)
in server memory only. History expires after 30 minutes, after 20 newer
jobs finish, or on restart, whichever comes first.

If the connection drops, resubmit the same link to rejoin the running job
or open its cached result. Browsers without streaming support use the regular
HTML form. The iPhone shortcut and `/api/download` still receive the file directly.

## Download limits and automatic cleanup

Both the web form and API use the same queue. A job occupies one slot through
download and conversion. Requests for the same download ID share that slot.
Cached files and playback requests bypass the queue.

Set `MR_MAX_CONCURRENT_DOWNLOADS` to a positive whole number and
`MR_DOWNLOAD_TIMEOUT` to a positive duration such as `45m` or `1h30m`.
Time spent waiting in the queue counts toward the timeout. When the deadline
expires, Media Roller stops processing and discards the temporary files.
The live progress display reports the timeout. The regular HTML form and
API return HTTP 504. You can retry the request. Invalid settings log a warning
and fall back to their defaults.

> [!WARNING]
> Setting `MR_AUTO_DELETE_DAYS` to a positive whole number permanently deletes
> expired downloads and their metadata. This includes existing downloads.
> Use a dedicated download directory and keep backups of anything you want
> to save. Leave this setting at `0` to disable cleanup.

Cleanup runs at startup and every 24 hours when enabled. A download is eligible
only when its ID folder and all files in it are older than the configured number
of 24-hour days. This prevents old source timestamps from expiring new downloads.
Playback does not reset the age. Cleanup skips downloads in use, temporary
folders, symlinks and directories containing unrecognized files or subfolders.
Limits and activity tracking apply within one Media Roller process.

For example, to run two jobs at a time with a 45-minute timeout and keep all
downloads, add these options to `docker run` before the image name.

```sh
-e MR_MAX_CONCURRENT_DOWNLOADS=2 -e MR_DOWNLOAD_TIMEOUT=45m -e MR_AUTO_DELETE_DAYS=0
```

In Unraid, edit the container, add each setting as a **Variable**, then click
**Apply**. Settings are read at startup.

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

Clients can omit the server cookie file for one download with `--no-cookies`.
If your shortcut passes `--cookies` or `--cookies-from-browser`, remove that
parameter and configure the export on the server with `MR_COOKIES_DIR`.

## Proxies

Set `MR_PROXY` on the server to use a default proxy. This works with
per-request overrides disabled. By default, both `/fetch` and `/api/download`
return HTTP 400 if the request includes `--proxy`.

> [!WARNING]
> Enabling proxy overrides lets **anyone who can reach media-roller** route
> downloads through a proxy of their choice, bypassing `MR_PROXY`. The app
> has no authentication. A browser can also send a request from another site.
> A proxy can see destination hosts and read or change unencrypted HTTP
> traffic, including cookies sent over HTTP. Enable this only if you trust
> all clients and restrict access to the service. Keep proxy passwords out
> of request URLs, which can appear in logs and browser history.

To restore per-request proxy selection for existing clients, set
`MR_ALLOW_PROXY_OVERRIDE=true` in the server environment and restart
media-roller. In Docker, add `-e MR_ALLOW_PROXY_OVERRIDE=true` when creating
the container. In Unraid, add a variable with that name and value and click
**Apply**.

The client can keep its existing `--proxy` parameter. For example, this request
uses `http://proxy.home:8080` for one download.

```
/api/download?url=https%3A%2F%2Fexample.com%2Fvideo&--proxy=http%3A%2F%2Fproxy.home%3A8080
```

Requests without `--proxy` still use `MR_PROXY` if configured. Enabling
overrides does not enable other downloader options.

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

## Builds and releases

The **CI** workflow runs updater tests, Go tests, golangci-lint and the
application build. Pull requests and manual runs also build the container
for amd64 and arm64 without publishing. The daily dependency workflow
performs these checks itself before opening a PR with `GITHUB_TOKEN`.

After checks pass on a push to `master`, CI publishes both architectures to
Docker Hub and GHCR, then creates a [GitHub release](https://github.com/rroller/media-roller/releases)
for that commit. Tags use `vYYYY.MM.DD-<short SHA>` with the UTC commit date.
Each release lists merged PRs, direct commits and the matching `sha-<short SHA>`
image tags. If several pushes arrive together, the newest release includes
changes since the previous release.

To retry a failed release, rerun the failed jobs in the original push workflow.
Reruns skip existing releases and superseded commits.

# API
To download a video, image or GIF directly, use the API endpoint

```
/api/download?url=SOME_URL
```

## Download presets

The web form, `/fetch` and `/api/download` use the same presets.

| Pick | Query parameter | Result |
| --- | --- | --- |
| Auto | Omit `preset` | The usual MP4 or original image, GIF or gallery |
| Original | `preset=original` | Best available streams without forced conversion. Playback support depends on the device. |
| iPhone | `preset=ios` | H.264 MP4 with AAC when audio is present, ready for Photos |
| Messaging | `preset=messaging` | Full video as an MP4 under 25 MB when feasible |
| MP3 audio | `preset=mp3` | Audio track only, saved as an MP3 |
| GIF clip | `preset=gif` | Looping, silent GIF of the first five seconds by default |
| Data saver | `preset=data-saver` | MP4 up to 480 pixels tall, preferring a smaller source stream |

Messaging, GIF clip and Data saver take a single video. For an existing
GIF or a gallery, choose Auto. Messaging keeps a compatible fast-start MP4
if it already fits. Otherwise it adjusts compression to the video length
and checks the result. If the full video cannot fit under 25,000,000 bytes,
the request returns an error. The limit applies to the output file. The
server may still need to download a larger source.

For GIF clips, enter a start time and duration in whole seconds. Start
defaults to 0 (maximum 86400) and duration defaults to 5 (range 1–15).
This example makes a three-second GIF starting 12 seconds into a video.

```
/api/download?preset=gif&start=12&duration=3&url=https%3A%2F%2Fexample.com%2Fvideo
```

Different clips and presets are cached separately. The aliases `iphone`,
`audio` and `datasaver` select `ios`, `mp3` and `data-saver` respectively.
Use Auto for custom audio or conversion options in place of Original,
Messaging, GIF clip or Data saver.

### iPhone Photos

For iOS Photos-compatible output, add `preset=ios`:

```
/api/download?preset=ios&url=SOME_URL
```

For videos, the iOS preset returns an MP4 encoded with H.264 video and AAC audio so the
Shortcuts app can save downloaded videos directly to Photos. When ffprobe
is available, Media Roller checks the source first. It keeps compatible
fast-start MP4 files unchanged and copies compatible tracks when only the
container or another track needs conversion. If probing fails, it falls back
to a full conversion.

Simultaneous requests for the same download ID share one download and
conversion within a server process. Different presets use separate downloads.
A failed request can be retried.

## Saved conversion requests

Send a form-encoded `POST` to `/media/convert` with the saved download
`id`, a one-based `item` (default 1) and a `preset` of `ios`, `messaging`,
`mp3`, `gif` or `data-saver`. GIFs also accept `start` and `duration`.
The ID comes from the card's download link. The response is a result page,
or a progress stream when the request accepts `application/x-ndjson`.

For a saved video, use `preset=trim` with `start` and `end` in seconds.
For example, `id=YOUR_ID&preset=trim&start=1.25&end=3.75` saves 2.5 seconds.
The end must be after the start and within the source video.

## Images and animated GIFs

Paste a direct JPEG, PNG, WebP or GIF link into the web form or use the same
API endpoint as your video shortcut. Media Roller recognizes file extensions
and links with a `format` query parameter such as `?format=jpg`. URL-encode the
whole link when passing it to the API.

```
/api/download?preset=ios&url=https%3A%2F%2Fexample.com%2Fanimation.gif
```

Direct images bypass video conversion, even with `preset=ios`. GIFs keep
their animation and timing. The web page shows a preview, and tapping the
filename downloads the original file. Cookie and proxy settings still apply.

## Reddit galleries

Paste a `reddit.com/gallery/…` link or a Reddit post permalink. For a gallery,
the web form shows each image in post order. Open an image to see it full
size, use its numbered download link or choose **Download ZIP** for the full
set. If any image fails, retry the post. Incomplete galleries stay out of the
library. Single-image posts and Reddit videos still return a single file.

For a gallery, `/api/download` streams a ZIP by default. Add `item=2` to get
only the second image. The iPhone shortcut (`preset=ios`) receives the first
image by default. Add `archive=zip` to request the full gallery instead.
The server downloads the complete gallery once for each preset.

Reddit must allow access to the post and its images. If a share link fails,
try the full post permalink, check your [cookies](#cookies), or share an
individual image link from `i.redd.it` or `preview.redd.it`.

## MP3 audio

Use `preset=mp3` for a source with an audio track. Media Roller asks yt-dlp
for the best available audio and uses FFmpeg to convert it when necessary.
You can also specify `--audio-quality`. Existing `-x` and `--audio-format`
requests still work.

```
/api/download?preset=mp3&url=https%3A%2F%2Fexample.com%2Fvideo
```

## Supported download options

Both `/fetch` and `/api/download` accept HTTP and HTTPS URLs, including links
in shared text. Bare domain names default to HTTPS. URL-encode each value,
especially `&` and `+` inside links or format expressions.

| Purpose | Query parameters |
| --- | --- |
| [Download presets](#download-presets) | `preset`, plus `start` and `duration` for GIF clips |
| Gallery API response | `item=2` (one-based) or `archive=zip` |
| Format and sort order | `--format` or `-f`, `--format-sort` or `-S` |
| Conversion | `--merge-output-format` (e.g. `mp4/mkv`), `--recode-video` (one format) |
| Audio | `--extract-audio` or `-x`, `--audio-format` (e.g. `mp3`), `--audio-quality` (0–10 or a bitrate like `192K`) |
| Playlist | `--no-playlist`, `--playlist-items` or `-I` |
| Metadata | `--embed-metadata` or `--add-metadata`, `--embed-thumbnail` |
| Server settings | `--no-cookies`, [optional proxy override](#proxies) via `--proxy` |

Pass switches without a value. For example, an MP3 request looks like this.

```
/api/download?url=https%3A%2F%2Fexample.com%2Fvideo&-x&--audio-format=mp3
```

**Upgrading existing clients** — Only the options above are accepted. Other
dash-prefixed options, duplicate download parameters (including short and long
forms together), and missing option values return HTTP 400. Remove command
hooks, configuration file options and output paths from client requests.
Set the download directory on the server with `MR_DOWNLOAD_DIR` instead.

Create a bookmarklet, allowing one click downloads (From a PC):

```
javascript:(location.href="http://127.0.0.1:3000/fetch?url="+encodeURIComponent(location.href));
```

# Integrating with mobile
After you have your server up, install this shortcut. Update the endpoint to your server address by editing the shortcut before running it. 

https://www.icloud.com/shortcuts/12d5ab16ee3b4aa48cccfcb305ca03e4

Keep `preset=ios` for Photos. To make a sharing shortcut, duplicate it and
change the URL to `/api/download?preset=messaging&url=` followed by the
URL-encoded shared link. To choose each time, use **Choose from List** with
the preset values above and insert the selected item as the value of
`preset`. Use **Save File** for audio or formats Photos may not accept.

# Unraid
media-roller is available in Unraid and can be found on the "Apps" tab by searching its name.

## Unraid and Docker file permissions

**Before upgrading**, check the owner of the downloads and cookie mounts.
When Docker starts as root, a short bootstrap sets up the download directory,
clears supplementary groups, and drops to UID 99 and GID 100 by default.
Media Roller and its tools run unprivileged. If your share uses different IDs,
set both `PUID` and `PGID` to its non-root owner and group. If Docker already
uses `--user UID:GID`, the bootstrap keeps those IDs. Conflicting IDs and
explicit zero IDs are rejected.

| Variable | Example | Purpose |
| --- | --- | --- |
| `PUID` | `99` | User ID for new downloads |
| `PGID` | `100` | Group ID for new downloads |
| `UMASK` | `002` | Typical files are 664 and folders 775 |

For Docker, add `-e PUID=99 -e PGID=100 -e UMASK=002` before the image name.
The optional octal mask also works on its own. Leave it unset to inherit the
container mask. `022` removes group write access. `000` allows writes by other
users when the creating program requests them.

Grant the selected user access to the download mount and any cookie directory
and cookie file before restarting. The container does not change existing
ownership or permissions. The updater uses a private directory under `/tmp`
and never needs to modify the bundled executable.

## Hardened Docker settings

Use `docker compose up -d` with [compose.yaml](compose.yaml) after creating
`./download` and `./cookies` and granting the selected account write access.
Use dedicated folders. Do not mount the Docker socket or your entire NAS.
On Linux, to run as the current non-root user, use

```sh
mkdir -p download cookies
PUID=$(id -u) PGID=$(id -g) docker compose up -d
```

The Compose file and local `./docker-run.sh` helper set a read-only root
filesystem, drop all capabilities, limit resources, and use a 256 MiB temporary
filesystem. They allow two CPUs, 2 GiB of memory and 256 processes/threads.
Tune these limits if large conversions need more resources. The bootstrap also
prevents children from gaining privileges on Linux. Nightly updates work with
a read-only root and a non-executable `/tmp`. These settings apply to new containers started
with these launchers. Pulling the image alone cannot change Docker host settings.

For Unraid, open **Edit → Advanced View → Extra Parameters** and adapt the
following to your share. Use the same numeric IDs as `PUID` and `PGID`.
The explicit user is required when dropping all capabilities, as the bootstrap
can no longer switch users. Mount a writable `/download` and, if used, a
dedicated writable `/app/cookies` directory.

```text
--user=99:100 --read-only --tmpfs=/tmp:rw,nosuid,nodev,noexec,size=256m,mode=1777 --cap-drop=ALL --security-opt=no-new-privileges --pids-limit=256 --memory=2g --cpus=2
```

### Optional home network isolation

[The nftables example](scripts/media-roller.nft) is for a Linux Docker host
using the dedicated `mr-downloads` bridge from Compose. Review and adapt the
private address ranges for your network. Check syntax with
`sudo nft -c -f scripts/media-roller.nft`. To opt in, load the file through
your host firewall configuration. It drops new connections from that bridge
to the host and the listed network ranges while allowing replies to incoming
requests. A LAN proxy will also be blocked. Keep other containers off this
bridge. This policy does not cover host networking, other bridges, public
addresses on the LAN, or an external proxy's own connections. On other
platforms, use equivalent host firewall or VLAN rules. No firewall rules are
applied by the container or Compose.
