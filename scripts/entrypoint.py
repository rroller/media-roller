"""Optional Docker identity and file creation mask for Media Roller and its children."""
import os
from pathlib import Path
import re
import shutil
import sys
import tempfile


def settings(env):
    mask = env.get("UMASK", "")
    if mask and not re.fullmatch(r"0?[0-7]{3}", mask):
        raise ValueError("UMASK must be three octal digits, e.g. 002 or 022")
    ids = env.get("PUID", ""), env.get("PGID", "")
    identity = None
    if any(ids):
        if not all(re.fullmatch(r"[0-9]{1,10}", n) and int(n) < 4294967295 for n in ids):
            raise ValueError("Set both PUID and PGID to valid numeric IDs")
        identity = tuple(map(int, ids))
    return identity, int(mask, 8) if mask else None


def configure():
    identity, mask = settings(os.environ)
    if mask is not None:
        os.umask(mask)
    if identity is None:
        return

    uid, gid = identity
    downloads = Path(os.environ.get("MR_DOWNLOAD_DIR") or "/download")
    if os.geteuid() == 0:
        # Only assign ownership when creating the directory ourselves.
        try:
            downloads.mkdir(parents=True)
        except FileExistsError:
            pass
        else:
            os.chown(downloads, uid, gid, follow_symlinks=False)
        os.setgroups([])
        os.setgid(gid)
        os.setuid(uid)
    elif identity != (os.geteuid(), os.getegid()):
        raise ValueError("PUID and PGID conflict with the container's current user")

    if not downloads.is_dir() or not os.access(downloads, os.R_OK | os.W_OK | os.X_OK):
        raise ValueError("Grant PUID and PGID read/write access to the MR_DOWNLOAD_DIR mount")

    # Keep caches private. Only opt-in nightly updates need a mutable executable.
    if uid != 0:
        home = Path(tempfile.mkdtemp(prefix="media-roller-", dir="/tmp"))
        os.environ["HOME"] = str(home)
        if os.environ.get("MR_YTDLP_AUTO_UPDATE", "").lower() != "true":
            return
        (home / "bin").mkdir(mode=0o700)
        tool = home / "bin" / "yt-dlp"
        shutil.copyfile("/usr/local/bin/yt-dlp", tool)
        tool.chmod(0o700)
        os.environ["PATH"] = str(tool.parent) + os.pathsep + os.environ["PATH"]


if __name__ == "__main__":
    try:
        configure()
        os.execv(sys.argv[1], sys.argv[1:])
    except (OSError, ValueError) as exc:
        sys.exit(f"Media Roller startup failed: {exc}")
