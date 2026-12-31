#!/usr/bin/env bash
go run -ldflags "$(sh scripts/build-flags.sh)" ./src
