#!/usr/bin/env bash
set -euo pipefail

cookies_dir="${MR_COOKIES_DIR:-$(pwd)/cookies}"
uid=$(id -u)
gid=$(id -g)
if [[ $uid == 0 ]]; then
  uid=99
  gid=100
  for dir in "$cookies_dir" "$PWD/download"; do
    if [[ ! -d $dir ]]; then
      install -d -o "$uid" -g "$gid" -m 0750 "$dir"
    fi
  done
else
  mkdir -p "$cookies_dir" "$PWD/download"
fi
cookies_dir="$(cd "$cookies_dir" && pwd)"
docker run -p 3000:3000 --init --user "$uid:$gid" \
  --read-only --tmpfs /tmp:rw,nosuid,nodev,noexec,size=256m,mode=1777 \
  --cap-drop=ALL --security-opt=no-new-privileges \
  --pids-limit=256 --memory=2g --cpus=2 \
  -e MR_YTDLP_AUTO_UPDATE="${MR_YTDLP_AUTO_UPDATE:-true}" \
  -v "$PWD/download:/download" \
  -v "$cookies_dir:/app/cookies" \
  media-roller
