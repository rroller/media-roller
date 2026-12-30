#!/usr/bin/env bash
set -euo pipefail

# Trivy 0.77.0. Never mount the Docker socket or credentials in the scanner.
scanner=aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36
mounts=()
if [[ -f $1 ]]; then
  mounts=(-v "$1:/image.tar:ro")
  target=(--input /image.tar)
else
  target=(--image-src remote --platform "linux/$2" "$1")
fi
# Report HIGH and CRITICAL issues and block promotion on fixable critical issues.
cache="${RUNNER_TEMP:-/tmp}/trivy-cache"
mkdir -p "$cache"
scan() {
  docker run --rm -v "$cache:/root/.cache/trivy" "${mounts[@]}" "$scanner" \
    image --scanners vuln --no-progress "$@" "${target[@]}"
}
scan --severity HIGH,CRITICAL
scan --severity CRITICAL --ignore-unfixed --exit-code 1 --skip-db-update
