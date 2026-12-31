#!/usr/bin/env bash
go build -ldflags "$(sh scripts/build-flags.sh)" -x -o media-roller ./src
