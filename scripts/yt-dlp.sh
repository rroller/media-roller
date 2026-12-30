#!/bin/sh
# Media Roller's scheduled update must go through the pinned verifier.
set -eu
if [ "$#" = 3 ] && [ "$1" = --update ] && [ "$2" = --update-to ] && [ "$3" = nightly ]; then
    exec python3 -I /opt/yt-dlp/verify_yt_dlp.py --nightly
fi

# Read the verified zipapp as data, even on a noexec tmpfs. Keep its file
# descriptor open so a concurrent atomic update cannot change imports.
if [ -n "${HOME:-}" ] && [ -f "$HOME/yt-dlp.pyz" ]; then
    exec python3 -I /proc/self/fd/3 "$@" 3<"$HOME/yt-dlp.pyz"
fi
exec /opt/yt-dlp/yt-dlp "$@"
