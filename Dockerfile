FROM golang:1.27.5-alpine3.25@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS builder

WORKDIR /app

COPY src src
COPY templates templates
COPY go.mod go.mod
COPY go.sum go.sum

RUN go mod download
COPY scripts/build-flags.sh scripts/
ARG BUILD_VERSION
ARG BUILD_COMMIT
ARG BUILD_DATE
RUN go build -ldflags "$(sh scripts/build-flags.sh) -X media-roller/src/media.containerBuild=true" -x -o media-roller ./src

# yt-dlp needs python
FROM python:3.15.3-alpine3.25@sha256:13776e2caf0d34b5e76aedb7cec8682d4912b694e2cfda15ec7391124c1d211b AS python-base

FROM python-base AS verifier
RUN apk add --no-cache gpg gpgv
COPY scripts/verify_yt_dlp.py scripts/yt-dlp.asc /verify/
ARG YTDLP_VERSION=2026.12.12
ARG YTDLP_SHA256=64dc23fcd1838b1c085d20b4e60c63add7d8847f93348f58f28dc91ddf9a07cf
RUN gpg --batch --dearmor --output /verify/yt-dlp.gpg /verify/yt-dlp.asc
RUN python /verify/verify_yt_dlp.py "$YTDLP_VERSION" "$YTDLP_SHA256" /yt-dlp

FROM python-base
# This is where the downloaded files will be saved in the container.
ENV MR_DOWNLOAD_DIR="/download"

# Apply stable Alpine security fixes published since the pinned base image.
RUN apk upgrade --no-cache && apk add --no-cache deno curl gpgv
COPY requirements.txt /tmp/requirements.txt
# The server does not need pip or its vendored build dependencies at runtime.
RUN python -m pip install --no-cache-dir --only-binary=:all: --require-hashes -r /tmp/requirements.txt && \
    python -m pip uninstall -y pip && \
    python -c 'import ensurepip, pathlib, shutil; shutil.rmtree(pathlib.Path(ensurepip.__file__).parent)'
COPY --from=verifier --chmod=0555 /yt-dlp /opt/yt-dlp/yt-dlp
COPY --from=verifier /verify/verify_yt_dlp.py /verify/yt-dlp.gpg /opt/yt-dlp/
COPY --chmod=0555 scripts/yt-dlp.sh /usr/local/bin/yt-dlp

# https://hub.docker.com/r/mwader/static-ffmpeg/tags
# https://github.com/wader/static-ffmpeg
COPY --from=mwader/static-ffmpeg:9.1-1@sha256:52d9dd0ea1d6521e6205634f27bb187860b1c5a4bb8f7f1279aded27184ae138 /ffmpeg /usr/local/bin/
COPY --from=mwader/static-ffmpeg:9.1-1@sha256:52d9dd0ea1d6521e6205634f27bb187860b1c5a4bb8f7f1279aded27184ae138 /ffprobe /usr/local/bin/
COPY --from=builder /app/media-roller /app/media-roller
COPY templates /app/templates
COPY static /app/static

WORKDIR /app

# Installing curl_cffi alone does not guarantee yt-dlp supports its version.
RUN yt-dlp --version && \
    yt-dlp --list-impersonate-targets | grep -E 'curl_cffi[[:space:]]*$' && \
    ffmpeg -version

COPY scripts/entrypoint.py /app/entrypoint.py

# Exercise an actual privilege drop and file creation on both architectures.
RUN --mount=type=tmpfs,target=/tmp \
    PUID=99 PGID=100 UMASK=002 MR_DOWNLOAD_DIR=/tmp/download \
    python3 -I /app/entrypoint.py /bin/sh -ec 'touch /tmp/download/check && \
    test "$(stat -c %u:%g:%a /tmp/download/check)" = "99:100:664" && \
    test ! -w "$(command -v yt-dlp)" && yt-dlp --version && \
    cp /opt/yt-dlp/yt-dlp "$HOME/yt-dlp.pyz" && chmod 400 "$HOME/yt-dlp.pyz" && \
    yt-dlp --version'

ENTRYPOINT ["python3", "-I", "/app/entrypoint.py", "/app/media-roller"]
