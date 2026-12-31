#!/usr/bin/env bash
# Smoke-test the actual runner image in both entrypoint modes, without internet.
set -euo pipefail
image=$1
check='
test "$(id -u):$(id -g)" = "$PUID:$PGID"
grep -Eq "^NoNewPrivs:[[:space:]]+1$" /proc/self/status
grep -Eq "^CapEff:[[:space:]]+0+$" /proc/self/status
test ! -w /app
test ! -w /usr/local/bin/yt-dlp
test -w "$HOME"
touch /download/check
stable=$(yt-dlp --version)
# Offline fixture for the same archive path that verified nightlies use.
cp /opt/yt-dlp/yt-dlp "$HOME/yt-dlp.pyz"
chmod 400 "$HOME/yt-dlp.pyz"
test "$(yt-dlp --version)" = "$stable"
ffmpeg -version >/dev/null
'
# No environment overrides. The bootstrap drops to the Unraid identity.
docker run --rm --network none --entrypoint python3 "$image" \
  -I /app/entrypoint.py /bin/sh -ec "PUID=99; PGID=100; $check"

# Explicitly start unprivileged on a read-only root with no capabilities.
docker run --rm --network none --read-only --cap-drop=ALL \
  --security-opt=no-new-privileges --user 1234:1234 \
  --tmpfs /tmp:rw,nodev,nosuid,noexec,mode=1777 \
  --tmpfs /download:rw,nodev,nosuid,noexec,uid=1234,gid=1234 \
  -e PUID=1234 -e PGID=1234 --entrypoint python3 "$image" \
  -I /app/entrypoint.py /bin/sh -ec "$check"

# Verify that the image entrypoint actually serves the web UI read-only.
container=$(docker run -d --network none --read-only --cap-drop=ALL \
  --security-opt=no-new-privileges --user 99:100 \
  --tmpfs /tmp:rw,nodev,nosuid,noexec,mode=1777 \
  --tmpfs /download:rw,nodev,nosuid,noexec,uid=99,gid=100 "$image")
trap 'docker rm -f "$container" >/dev/null' EXIT
docker exec -i "$container" python3 -I - "${GITHUB_SHA:-}" "${EXPECTED_VERSION:-}" "${EXPECTED_DATE:-}" <<'PY'
from datetime import datetime
from pathlib import Path
import sys
from time import sleep
from urllib.request import urlopen

commit, version, timestamp = sys.argv[1:]
built = ""
if timestamp:
    dt = datetime.fromisoformat(timestamp)
    built = f"{dt:%b} {dt.day}, {dt:%Y · %H:%M UTC}"
alpine = Path("/etc/alpine-release").read_text().strip()
for attempt in range(30):
    try:
        with urlopen("http://127.0.0.1:3000/about", timeout=5) as response:
            page = response.read().decode()
            for expected in ("Golang", "Alpine Linux", alpine, commit, version, built):
                if expected and expected not in page:
                    raise SystemExit(f"About is missing {expected}")
            if "Dependency warnings" in page:
                raise SystemExit("Unexpected About status in the release image")
            break
    except OSError:
        pass
    sleep(0.5)
else:
    raise SystemExit("Read-only server did not respond")
PY
