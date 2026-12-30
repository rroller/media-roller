FROM golang:1.27.5-alpine3.25 AS builder

RUN apk add --no-cache curl

WORKDIR /app

COPY src src
COPY templates templates
COPY go.mod go.mod
COPY go.sum go.sum

RUN go mod download
RUN go build -x -o media-roller ./src

# yt-dlp needs python
FROM python:3.15.3-alpine3.25

# This is where the downloaded files will be saved in the container.
ENV MR_DOWNLOAD_DIR="/download"

RUN apk add --update --no-cache \
    # https://github.com/yt-dlp/yt-dlp/issues/14404 \
    deno \
    curl \
    gcc \
    musl-dev \
    python3-dev \
    libffi-dev

# https://hub.docker.com/r/mwader/static-ffmpeg/tags
# https://github.com/wader/static-ffmpeg
COPY --from=mwader/static-ffmpeg:9.1-1 /ffmpeg /usr/local/bin/
COPY --from=mwader/static-ffmpeg:9.1-1 /ffprobe /usr/local/bin/
COPY --from=builder /app/media-roller /app/media-roller
COPY templates /app/templates
COPY static /app/static

WORKDIR /app

RUN pip install curl_cffi --upgrade --pre
RUN pip install -U yt-dlp-ejs

# Get new releases here https://github.com/yt-dlp/yt-dlp/releases
RUN curl -L https://github.com/yt-dlp/yt-dlp/releases/download/2026.12.12/yt-dlp -o /usr/local/bin/yt-dlp && \
    echo "64dc23fcd1838b1c085d20b4e60c63add7d8847f93348f58f28dc91ddf9a07cf /usr/local/bin/yt-dlp" | sha256sum -c - && \
    chmod a+rx /usr/local/bin/yt-dlp

# Keep the checksum-verified release during builds to avoid unauthenticated
# GitHub API rate limits. The app updates to nightly at startup and every 12 hours.

# Sanity check
RUN yt-dlp --version && \
    ffmpeg -version

COPY scripts/entrypoint.py /app/entrypoint.py

# Exercise an actual privilege drop and file creation on both architectures.
RUN --mount=type=tmpfs,target=/tmp \
    PUID=99 PGID=100 UMASK=002 MR_DOWNLOAD_DIR=/tmp/download \
    python3 -I /app/entrypoint.py /bin/sh -ec 'touch /tmp/download/check && \
    test "$(stat -c %u:%g:%a /tmp/download/check)" = "99:100:664" && \
    test -w "$(command -v yt-dlp)" && yt-dlp --version'

ENTRYPOINT ["python3", "-I", "/app/entrypoint.py", "/app/media-roller"]
