#!/usr/bin/env bash
docker build --build-arg BUILD_COMMIT="$(git rev-parse HEAD 2>/dev/null || true)" -f Dockerfile -t media-roller .
