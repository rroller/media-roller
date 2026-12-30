"""Drop Docker startup privileges before running Media Roller or its tools."""
import ctypes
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
        if not all(re.fullmatch(r"[0-9]{1,10}", n) and 0 < int(n) < 4294967295 for n in ids):
            raise ValueError("Set both PUID and PGID to positive, non-root numeric IDs")
        identity = tuple(map(int, ids))
    return identity, int(mask, 8) if mask else None


def runtime_identity(requested, uid, gid):
    if uid == 0:
        return requested or (99, 100)
    if requested and requested != (uid, gid):
        raise ValueError("PUID and PGID conflict with the container's current user")
    if gid == 0:
        raise ValueError("Specify a non-root group as well as a user, e.g. --user 99:100")
    return uid, gid


def configure():
    identity, mask = settings(os.environ)
    if mask is not None:
        os.umask(mask)
    uid, gid = runtime_identity(identity, os.geteuid(), os.getegid())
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

    # Inherited by all children, including when launched outside Compose.
    if sys.platform == "linux":
        pr_set_no_new_privs = 38
        libc = ctypes.CDLL(None, use_errno=True)
        if libc.prctl(pr_set_no_new_privs, 1, 0, 0, 0) != 0:
            raise OSError(ctypes.get_errno(), "Unable to prevent privilege escalation")

    if not downloads.is_dir() or not os.access(downloads, os.R_OK | os.W_OK | os.X_OK):
        raise ValueError(f"Grant UID {uid} and GID {gid} access to {downloads} or set PUID and PGID")

    home = Path(tempfile.mkdtemp(prefix="media-roller-", dir="/tmp"))
    os.environ["HOME"] = str(home)
    if os.environ.get("MR_YTDLP_AUTO_UPDATE", "").lower() == "true":
        (home / "bin").mkdir(mode=0o700)
        tool = home / "bin" / "yt-dlp"
        shutil.copyfile("/usr/local/bin/yt-dlp", tool)
        tool.chmod(0o700)
        if not os.access(tool, os.X_OK):
            raise ValueError("Nightly updates require executable /tmp. Disable MR_YTDLP_AUTO_UPDATE for noexec mounts.")
        os.environ["PATH"] = str(tool.parent) + os.pathsep + os.environ["PATH"]


if __name__ == "__main__":
    try:
        configure()
        os.execv(sys.argv[1], sys.argv[1:])
    except (OSError, ValueError) as exc:
        sys.exit(f"Media Roller startup failed: {exc}")
