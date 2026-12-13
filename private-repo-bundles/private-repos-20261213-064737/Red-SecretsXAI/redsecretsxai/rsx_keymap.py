"""rsx_keymap: offline .red-xai-port keymap + legacy RSX2 SSH GetMap.

Offline (redesign §4, JF setup flow)
------------------------------------
get_map() / GetMap() unlocks a local .red-xai-port folder once per process.
On first run (no port), a setup dialog/prompt asks the user to create a
dedicated offline Red-XAI drive/folder. Apps pass on_setup_prompt=callable
to show their own UI; the callable must return "accept" or "decline".

Legacy SSH (RSX2)
-----------------
If transport= is provided (tests) or mode="ssh" / RSX_SSH_HOST without a
port request, GetMap fetches a rotating server key over SSH. That path never
writes the key to disk.
"""
from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import sys
import tempfile

_LINE = re.compile(r"^RSX-KEY 1 (\d+) ([0-9a-fA-F]{64})$")

# In-process only. Cleared on process exit. Never persisted as plaintext.
_CACHE = {}  # cache key -> bytes

PORT_DIR_NAME = ".red-xai-port"
PORT_MANIFEST = "manifest.json"
PORT_KEYMAP = "keymap.rsx"      # seal(password, master_key)
PORT_RECOVERY = "recovery.rsx"  # seal(recovery_key, master_key)
PORT_SESSION_KXAI = "session.kxai"  # librsx KXAI (RSX3 sessions)
PORT_VERSION = 1
MASTER_KEY_LEN = 32
RECOVERY_KEY_LEN = 32

# Paths created during an in-progress setup; decline/fail deletes ONLY these.
_SETUP_ARTIFACTS = []


class SetupCancelled(Exception):
    """User declined setup or setup aborted; no usable port."""


class SetupDeclined(SetupCancelled):
    """User chose No / decline. Only this-run setup temps were removed."""


def clear_cache():
    _CACHE.clear()


def clear_setup_artifacts_list():
    """Test helper: forget tracked paths without deleting anything."""
    _SETUP_ARTIFACTS.clear()


def parse_response(line: str):
    line = (line or "").strip()
    if line.startswith("ERR"):
        raise RuntimeError(line)
    m = _LINE.match(line)
    if not m:
        raise RuntimeError("bad GetMap response: %r" % line[:80])
    return int(m.group(1)), bytes.fromhex(m.group(2))


def _ssh_transport(cmd: str, host=None, user=None, identity=None, port=None, ssh_bin=None) -> str:
    host = host or os.environ.get("RSX_SSH_HOST")
    if not host:
        raise RuntimeError("RSX_SSH_HOST not set (and no transport= mock provided)")
    user = user or os.environ.get("RSX_SSH_USER", "rsx-keyd")
    identity = identity or os.environ.get("RSX_SSH_KEY")
    port = str(port or os.environ.get("RSX_SSH_PORT", "22"))
    ssh_bin = ssh_bin or os.environ.get("RSX_SSH_BIN", "ssh")
    args = [ssh_bin, "-p", port, "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes"]
    known = os.environ.get("RSX_SSH_KNOWN_HOSTS")
    if known:
        args += ["-o", "UserKnownHostsFile=" + known, "-o", "StrictHostKeyChecking=yes"]
    else:
        args += ["-o", "StrictHostKeyChecking=accept-new"]
    if identity:
        args += ["-i", identity]
    args += ["%s@%s" % (user, host), cmd]
    p = subprocess.run(args, capture_output=True, text=True, timeout=30)
    out = (p.stdout or "").strip()
    if p.returncode != 0 and not out:
        raise RuntimeError("ssh failed (%d): %s" % (p.returncode, (p.stderr or "")[:200]))
    return out.splitlines()[-1] if out else ""


# ---------------------------------------------------------------------------
# Dialog copy (canonical text; see docs/getting-started.md)
# ---------------------------------------------------------------------------
SETUP_TITLE = "Red-SecretsXAI — first-time keymap setup"

SETUP_BODY = """\
Red-SecretsXAI needs a dedicated offline keymap folder named .red-xai-port.

This folder holds your encrypted keymap and a recovery key. Keep it on a drive
or directory you control (USB stick, encrypted volume, or a private folder).
Without this folder (and your password or recovery key), sealed files cannot
be opened.

Create .red-xai-port here now?

  Yes — create the encrypted keymap folder and show a recovery key to back up.
  No  — cancel setup. Only temporary files created during THIS setup attempt
        will be deleted (incomplete .red-xai-port drafts / temp config).
        Your existing documents and any .Red_SecretXAI encrypted files are
        NEVER deleted or modified.
"""

SETUP_NO_SUMMARY = (
    "No removes only partial setup artifacts from this run "
    "(e.g. an incomplete .red-xai-port). It never deletes your files or "
    ".Red_SecretXAI data."
)

BACKUP_PROMPT = """\
=== BACK UP THIS RECOVERY KEY NOW ===
Write it down or store it offline. Anyone with this key can unlock your keymap.
It will not be shown again by the app.

Recovery key (hex):
{recovery_hex}

Press Enter after you have saved a backup (or pass on_backup_prompt to customize).
"""


def setup_dialog_copy() -> dict:
    """Return the user-facing strings for docs / custom UIs."""
    return {
        "title": SETUP_TITLE,
        "body": SETUP_BODY.strip(),
        "no_summary": SETUP_NO_SUMMARY,
        "backup_template": BACKUP_PROMPT,
    }


def _normalize_decision(value) -> str:
    if value is True or value == 1:
        return "accept"
    if value is False or value == 0:
        return "decline"
    if value is None:
        return "decline"
    s = str(value).strip().lower()
    if s in ("accept", "yes", "y", "ok", "true", "1"):
        return "accept"
    if s in ("decline", "no", "n", "cancel", "false", "0"):
        return "decline"
    raise ValueError(
        "on_setup_prompt must return accept/decline (or yes/no); got %r" % (value,)
    )


def default_cli_setup_prompt() -> str:
    """CLI fallback: print SETUP_BODY and read yes/no from stdin."""
    sys.stderr.write("\n" + SETUP_TITLE + "\n\n")
    sys.stderr.write(SETUP_BODY.strip() + "\n\n")
    sys.stderr.write("Create .red-xai-port? [yes/no]: ")
    sys.stderr.flush()
    try:
        line = sys.stdin.readline()
    except Exception:
        return "decline"
    if not line:
        return "decline"
    return _normalize_decision(line.strip() or "no")


def default_tk_setup_prompt() -> str:
    """Tk dialog. Falls back to CLI if Tk is unavailable/headless."""
    try:
        import tkinter as tk
        from tkinter import messagebox
    except Exception:
        return default_cli_setup_prompt()
    root = None
    try:
        root = tk.Tk()
        root.withdraw()
        try:
            root.attributes("-topmost", True)
        except Exception:
            pass
        ok = messagebox.askyesno(SETUP_TITLE, SETUP_BODY.strip(), parent=root)
        return "accept" if ok else "decline"
    except Exception:
        return default_cli_setup_prompt()
    finally:
        if root is not None:
            try:
                root.destroy()
            except Exception:
                pass


def default_setup_prompt() -> str:
    """Prefer Tk when a display exists; otherwise CLI prompt."""
    if os.environ.get("RSX_SETUP_UI") == "cli":
        return default_cli_setup_prompt()
    if os.environ.get("DISPLAY") or sys.platform == "darwin" or os.name == "nt":
        return default_tk_setup_prompt()
    return default_cli_setup_prompt()


def default_backup_prompt(recovery_hex: str) -> None:
    sys.stderr.write("\n" + BACKUP_PROMPT.format(recovery_hex=recovery_hex) + "\n")
    sys.stderr.flush()
    if sys.stdin.isatty():
        try:
            sys.stdin.readline()
        except Exception:
            pass


# ---------------------------------------------------------------------------
# Port path helpers
# ---------------------------------------------------------------------------
def default_port_path(base=None) -> str:
    """Resolve where .red-xai-port should live.

    Order: explicit base, RSX_PORT_PATH, cwd/.red-xai-port.
    RSX_PORT_PATH may point at the port dir itself or its parent.
    """
    env = os.environ.get("RSX_PORT_PATH")
    if base is None and env:
        base = env
    if base is None:
        return os.path.abspath(os.path.join(os.getcwd(), PORT_DIR_NAME))
    base = os.path.abspath(base)
    if os.path.basename(base) == PORT_DIR_NAME or base.endswith(os.sep + PORT_DIR_NAME):
        return base
    if os.path.isdir(base) and os.path.isfile(os.path.join(base, PORT_MANIFEST)):
        return base
    return os.path.join(base, PORT_DIR_NAME)


def port_exists(port_path=None) -> bool:
    """True if a port directory exists with a manifest and either keymap or recovery.
    After tripwire, keymap.rsx is gone but recovery.rsx remains (redesign)."""
    p = default_port_path(port_path)
    return (
        os.path.isdir(p)
        and os.path.isfile(os.path.join(p, PORT_MANIFEST))
        and (
            os.path.isfile(os.path.join(p, PORT_KEYMAP))
            or os.path.isfile(os.path.join(p, PORT_RECOVERY))
        )
    )


def _track(path: str) -> str:
    ap = os.path.abspath(path)
    if ap not in _SETUP_ARTIFACTS:
        _SETUP_ARTIFACTS.append(ap)
    return ap


def cleanup_setup_artifacts(port_root=None) -> list:
    """Delete ONLY paths recorded during this setup attempt.

    Never deletes .Red_SecretXAI files. Returns the list of paths removed.
    """
    removed = []
    for path in list(_SETUP_ARTIFACTS):
        ap = os.path.abspath(path)
        base = os.path.basename(ap)
        if base.endswith(".Red_SecretXAI") or ap.endswith(".Red_SecretXAI"):
            continue
        try:
            if os.path.isdir(ap) and not os.path.islink(ap):
                # Refuse to rmtree a directory that contains a .Red_SecretXAI
                skip = False
                for root, _dirs, files in os.walk(ap):
                    for fn in files:
                        if fn.endswith(".Red_SecretXAI"):
                            skip = True
                            break
                    if skip:
                        break
                if skip:
                    continue
                shutil.rmtree(ap)
                removed.append(ap)
            elif os.path.isfile(ap) or os.path.islink(ap):
                os.unlink(ap)
                removed.append(ap)
        except FileNotFoundError:
            pass
        except OSError:
            pass
        if ap in _SETUP_ARTIFACTS:
            _SETUP_ARTIFACTS.remove(ap)
    return removed


def _write_bytes_exclusive(path: str, data: bytes) -> None:
    """Durable, no-replace write (write_all + fsync + link + dir fsync)."""
    _durable_write(path, data, replace=False)


def _import_crypto():
    from redsecretsxai import rsx_crypto
    return rsx_crypto


def create_port(
    port_path=None,
    password=None,
    *,
    recovery_key=None,
    master_key=None,
    iters=None,
    on_backup_prompt=None,
    tripwire_enabled=False,
) -> dict:
    """Create a new .red-xai-port. Tracks artifacts for cleanup on failure.

    Returns dict: port_path, recovery_hex, master_key, manifest.
    """
    r = _import_crypto()
    if password is None:
        raise ValueError("password is required to create .red-xai-port")
    if not isinstance(password, (bytes, bytearray)):
        raise TypeError("password must be bytes")
    password = bytes(password)
    if iters is None:
        iters = getattr(r, "FILE_ITERS", 1_000_000)

    port = default_port_path(port_path)
    if port_exists(port):
        raise FileExistsError("port already exists: %s" % port)

    parent = os.path.dirname(port) or "."
    os.makedirs(parent, exist_ok=True)

    try:
        os.mkdir(port, 0o700)
    except FileExistsError:
        if os.listdir(port):
            raise FileExistsError("port path exists and is not empty: %s" % port)
    _track(port)

    master = master_key or os.urandom(MASTER_KEY_LEN)
    if len(master) != MASTER_KEY_LEN:
        raise ValueError("master_key must be %d bytes" % MASTER_KEY_LEN)
    # Recovery key is ALWAYS machine-generated (256 bits from the OS CSPRNG).
    # recovery.rsx is RSX1/PBKDF2, so a user-chosen (low-entropy) key would be
    # offline-brute-forceable. Never accept a caller-supplied value.
    if recovery_key is not None:
        raise ValueError("recovery_key must not be supplied; it is generated from os.urandom")
    rec = os.urandom(RECOVERY_KEY_LEN)
    if len(rec) != RECOVERY_KEY_LEN or RECOVERY_KEY_LEN * 8 < 128:
        raise RuntimeError("recovery key generation failed")

    try:
        keymap_blob = r.seal(password, master, iters=iters)
        # Recovery key is 256-bit random: extra stretching adds nothing, so use the floor.
        recovery_blob = r.seal(rec, master, iters=r.MIN_ITERS)
        manifest = {
            "version": PORT_VERSION,
            "alg": "RSX1-seal",
            "master_len": MASTER_KEY_LEN,
            "tripwire_enabled": bool(tripwire_enabled),
            "failed_unlocks": 0,
            "note": "Encrypted keymap for Red-SecretsXAI. Offline only.",
        }
        man_path = os.path.join(port, PORT_MANIFEST)
        km_path = os.path.join(port, PORT_KEYMAP)
        rk_path = os.path.join(port, PORT_RECOVERY)
        # Track first so a failure mid-write is always cleaned up.
        for p_ in (km_path, rk_path, man_path):
            _track(p_)
        _write_bytes_exclusive(km_path, keymap_blob)
        _write_bytes_exclusive(rk_path, recovery_blob)
        # Manifest LAST: port_exists() needs it, so a crash before this point
        # never leaves a valid-looking port.
        _write_bytes_exclusive(
            man_path, (json.dumps(manifest, indent=2) + "\n").encode("utf-8")
        )
        _fsync_dir(parent)
        # Verify by re-reading from disk (no counter side effects).
        for pth, sec in ((km_path, password), (rk_path, rec)):
            with open(pth, "rb") as f:
                if r.open_(bytes(sec), f.read()) != master:
                    raise OSError("port verification failed: %s" % os.path.basename(pth))
        if _read_manifest(port).get("version") != PORT_VERSION:
            raise OSError("port verification failed: manifest")
    except Exception:
        cleanup_setup_artifacts(port)
        raise

    recovery_hex = rec.hex()
    prompt = on_backup_prompt if on_backup_prompt is not None else default_backup_prompt
    prompt(recovery_hex)

    # Successful create: untrack so later cleanup will not wipe a good port
    for p in (
        port,
        os.path.join(port, PORT_MANIFEST),
        os.path.join(port, PORT_KEYMAP),
        os.path.join(port, PORT_RECOVERY),
    ):
        ap = os.path.abspath(p)
        if ap in _SETUP_ARTIFACTS:
            _SETUP_ARTIFACTS.remove(ap)

    # Best-effort: create librsx session.kxai alongside Python keymap (RSX3).
    # Does not rewrite GetMap dialog logic; failure is non-fatal for RSX1 port.
    try:
        ensure_session_keymap(port, password)
    except Exception:
        pass

    return {
        "port_path": port,
        "recovery_hex": recovery_hex,
        "master_key": master,
        "manifest": manifest,
    }


def unlock_port(port_path=None, password=None, *, recovery_key=None) -> bytes:
    """Decrypt master keymap key with password or recovery key. Returns 32 bytes.

    Password path needs keymap.rsx. Recovery path needs only recovery.rsx so a
    backed-up recovery hex still works after the tripwire shreds the keymap
    (Round-4 M1).
    """
    r = _import_crypto()
    port = default_port_path(port_path)
    if not port_exists(port):
        raise FileNotFoundError("no .red-xai-port at %s" % port)
    if password is None and recovery_key is None:
        raise ValueError("password or recovery_key required")

    if password is not None:
        if not isinstance(password, (bytes, bytearray)):
            raise TypeError("password must be bytes")
        km = os.path.join(port, PORT_KEYMAP)
        if not os.path.isfile(km):
            raise FileNotFoundError(
                "keymap.rsx missing (tripwire may have erased it); use recovery_key"
            )
        n = _precount_password_attempt(port)   # persisted BEFORE the attempt
        with open(km, "rb") as f:
            blob = f.read()
        try:
            master = r.open_(bytes(password), blob)
        except ValueError:
            _after_failed_password(port, n)
            raise
    else:
        rk = os.path.join(port, PORT_RECOVERY)
        if not os.path.isfile(rk):
            raise FileNotFoundError("recovery.rsx missing")
        with open(rk, "rb") as f:
            rblob = f.read()
        if isinstance(recovery_key, str):
            recovery_key = bytes.fromhex(recovery_key.strip())
        elif not isinstance(recovery_key, (bytes, bytearray)):
            raise TypeError("recovery_key must be bytes or hex str")
        _precount_recovery_attempt(port)   # separate counter; never shreds
        try:
            master = r.open_(bytes(recovery_key), rblob)
        except ValueError:
            raise
        _reset_recovery(port)
        if len(master) != MASTER_KEY_LEN:
            raise ValueError("corrupt keymap payload")
        return master

    if len(master) != MASTER_KEY_LEN:
        raise ValueError("corrupt keymap payload")
    _reset_failed_unlocks(port)
    return master


class CounterPersistError(OSError):
    """The failed-unlock counter could not be durably written. Unlock refused (fail closed)."""


class RecoveryBackoff(PermissionError):
    """Too many wrong recovery codes; wait before the next attempt."""


TRIPPED_KEY = "tripwire_fired"
RECOVERY_FREE_TRIES = 3
RECOVERY_BACKOFF_MAX_S = 3600


def _write_all(fd: int, data: bytes) -> None:
    """os.write until every byte is out; a 0-byte write is treated as ENOSPC."""
    view = memoryview(data)
    while view:
        n = os.write(fd, view)
        if n <= 0:
            import errno
            raise OSError(errno.ENOSPC, "short write")
        view = view[n:]


def _fsync_dir(d: str) -> None:
    fd = os.open(d, os.O_RDONLY | getattr(os, "O_DIRECTORY", 0))
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def _durable_write(path: str, data: bytes, *, replace: bool) -> None:
    """write_all + fsync(file) + atomic rename + fsync(dir).
    replace=False refuses to overwrite an existing path (link-based no-replace)."""
    d = os.path.dirname(path) or "."
    tmp = "%s.tmp.%d" % (path, os.getpid())
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        try:
            _write_all(fd, data)
            os.fsync(fd)
        finally:
            os.close(fd)
        if replace:
            os.replace(tmp, path)
        else:
            os.link(tmp, path)   # EEXIST if present -> never clobber
            os.unlink(tmp)
        _fsync_dir(d)
    except BaseException:
        try:
            os.unlink(tmp)
        except OSError:
            pass
        raise


def _read_manifest(port: str) -> dict:
    with open(os.path.join(port, PORT_MANIFEST), "r", encoding="utf-8") as f:
        return json.load(f)


def _write_manifest(port: str, man: dict) -> None:
    path = os.path.join(port, PORT_MANIFEST)
    _durable_write(path, (json.dumps(man, indent=2) + "\n").encode("utf-8"), replace=True)


class _PortLock:
    """flock on <port>/.lock so concurrent guesses can't lose counts."""
    def __init__(self, port):
        self.path = os.path.join(port, ".lock"); self.fd = None
    def __enter__(self):
        import fcntl
        self.fd = os.open(self.path, os.O_RDWR | os.O_CREAT, 0o600)
        fcntl.flock(self.fd, fcntl.LOCK_EX)
        return self
    def __exit__(self, *a):
        import fcntl
        try:
            fcntl.flock(self.fd, fcntl.LOCK_UN)
        finally:
            os.close(self.fd)


def _precount_password_attempt(port: str) -> int:
    """Persist failed_unlocks+1 BEFORE trying the password. Any failure to read or
    durably write the manifest refuses the unlock (CounterPersistError)."""
    try:
        with _PortLock(port):
            man = _read_manifest(port)
            if man.get(TRIPPED_KEY):
                _tripwire_erase(port)
                raise FileNotFoundError("tripwire fired: password unlock disabled; use recovery_key")
            n = int(man.get("failed_unlocks", 0)) + 1
            limit = int(man.get("tripwire_limit", 10))
            if man.get("tripwire_enabled") and n > limit:
                man[TRIPPED_KEY] = True
                _write_manifest(port, man)
                _tripwire_erase(port)
                raise FileNotFoundError("tripwire fired: password unlock disabled; use recovery_key")
            man["failed_unlocks"] = n
            _write_manifest(port, man)
            return n
    except (FileNotFoundError, CounterPersistError):
        raise
    except (OSError, ValueError, TypeError) as e:
        raise CounterPersistError("cannot persist failed-unlock counter (%s); unlock refused" % e) from e


def _after_failed_password(port: str, n: int) -> None:
    try:
        with _PortLock(port):
            man = _read_manifest(port)
            if man.get("tripwire_enabled") and n >= int(man.get("tripwire_limit", 10)):
                man[TRIPPED_KEY] = True
                try:
                    _write_manifest(port, man)
                finally:
                    _tripwire_erase(port)
    except OSError:
        _tripwire_erase(port)


def _reset_failed_unlocks(port: str) -> None:
    try:
        with _PortLock(port):
            man = _read_manifest(port)
            if man.get("failed_unlocks"):
                man["failed_unlocks"] = 0
                _write_manifest(port, man)
    except OSError:
        pass   # success already happened; a stale higher count only errs safe


def _precount_recovery_attempt(port: str) -> int:
    """Separate counter + exponential backoff for recovery codes. Never shreds."""
    import time
    try:
        with _PortLock(port):
            man = _read_manifest(port)
            n = int(man.get("failed_recovery", 0))
            nxt = float(man.get("recovery_not_before", 0))
            now = time.time()
            if now < nxt:
                raise RecoveryBackoff("recovery attempts rate-limited; retry in %.0f s" % (nxt - now))
            man["failed_recovery"] = n + 1
            if n + 1 > RECOVERY_FREE_TRIES:
                delay = min(2 ** (n + 1 - RECOVERY_FREE_TRIES), RECOVERY_BACKOFF_MAX_S)
                man["recovery_not_before"] = now + delay
            _write_manifest(port, man)
            return n + 1
    except RecoveryBackoff:
        raise
    except (OSError, ValueError, TypeError) as e:
        raise CounterPersistError("cannot persist recovery counter (%s); unlock refused" % e) from e


def _reset_recovery(port: str) -> None:
    try:
        with _PortLock(port):
            man = _read_manifest(port)
            if man.get("failed_recovery") or man.get("recovery_not_before"):
                man["failed_recovery"] = 0; man.pop("recovery_not_before", None)
                _write_manifest(port, man)
    except OSError:
        pass


def _bump_failed_unlocks(port: str) -> None:
    """Compat shim (old API): count one failure, fail closed."""
    n = _precount_password_attempt(port)
    _after_failed_password(port, n)


def _password_wraps(port: str):
    """Every password-unlockable file in the port: keymap.rsx, session.kxai and any
    backup / generation / temp copies. recovery.rsx and manifest are kept."""
    keep = {PORT_RECOVERY, PORT_MANIFEST, ".lock"}
    out = []
    try:
        names = os.listdir(port)
    except OSError:
        return out
    for n in names:
        if n in keep or n.startswith(PORT_RECOVERY):
            continue
        if (n.startswith(PORT_KEYMAP) or n.startswith(PORT_SESSION_KXAI)
                or n.endswith(".kxai") or ".kxai." in n or n.endswith(".gen")
                or n.endswith(".bak") or n.startswith("keymap")):
            out.append(os.path.join(port, n))
    return out


def _tripwire_erase(port: str) -> None:
    """Shred EVERY password-unlockable wrap (keymap.rsx, session.kxai, backups,
    .gen-linked copies). recovery.rsx MUST survive (redesign §4 / Round-4 M1)."""
    close_cached_sessions()
    for path in _password_wraps(port):
        try:
            if os.path.isfile(path) and not os.path.islink(path):
                size = os.path.getsize(path)
                with open(path, "r+b") as f:
                    f.write(os.urandom(max(size, 1)))
                    f.flush()
                    os.fsync(f.fileno())
            os.unlink(path)
        except OSError:
            pass
    try:
        _fsync_dir(port)
    except OSError:
        pass


def _resolve_password(password, on_password) -> bytes:
    if password is not None:
        if not isinstance(password, (bytes, bytearray)):
            raise TypeError("password must be bytes")
        return bytes(password)
    if on_password is not None:
        pw = on_password()
        if not isinstance(pw, (bytes, bytearray)):
            raise TypeError("on_password must return bytes")
        return bytes(pw)
    import getpass
    return getpass.getpass("Red-XAI keymap password: ").encode("utf-8")


def _should_use_ssh(key_id, transport, port_path, on_setup_prompt, mode) -> bool:
    if mode == "ssh":
        return True
    if mode == "port":
        return False
    if transport is not None:
        return True
    if port_path is not None or on_setup_prompt is not None:
        return False
    if os.environ.get("RSX_PORT_PATH"):
        return False
    if os.environ.get("RSX_SSH_HOST") and not os.environ.get("RSX_PORT_PATH"):
        return True
    return False


def _get_map_ssh(key_id=None, transport=None, use_cache=True, **ssh_kw):
    if use_cache and key_id is not None and key_id in _CACHE:
        return key_id, _CACHE[key_id]
    cmd = "get" if key_id is None else "get %d" % int(key_id)
    fetch = transport or (lambda c: _ssh_transport(c, **ssh_kw))
    kid, key = parse_response(fetch(cmd))
    if key_id is not None and kid != int(key_id):
        raise RuntimeError(
            "server returned unexpected key_id %d (wanted %d)" % (kid, key_id)
        )
    if use_cache:
        _CACHE[kid] = key
    return kid, key


def _get_map_port(
    port_path=None,
    password=None,
    recovery_key=None,
    on_setup_prompt=None,
    on_password=None,
    on_backup_prompt=None,
    iters=None,
    use_cache=True,
):
    port = default_port_path(port_path)
    cache_key = "port:" + port
    if use_cache and cache_key in _CACHE:
        return "port", _CACHE[cache_key]

    if port_exists(port):
        # Existing port: never show setup dialog
        if recovery_key is not None:
            master = unlock_port(port, recovery_key=recovery_key)
        else:
            pw = _resolve_password(password, on_password)
            master = unlock_port(port, password=pw)
        if use_cache:
            _CACHE[cache_key] = master
        return "port", master

    prompt = on_setup_prompt if on_setup_prompt is not None else default_setup_prompt
    decision = _normalize_decision(prompt())
    if decision == "decline":
        cleanup_setup_artifacts(port)
        raise SetupDeclined("setup declined; " + SETUP_NO_SUMMARY)

    tmp_marker = None
    info = None
    try:
        fd, tmp_marker = tempfile.mkstemp(prefix="rsx_setup_", suffix=".tmp")
        os.close(fd)
        _track(tmp_marker)
        pw = _resolve_password(password, on_password)
        if on_backup_prompt is not None:
            backup_cb = on_backup_prompt
        elif on_setup_prompt is not None:
            # SDK / test path: do not block on stdin
            backup_cb = lambda _h: None
        else:
            backup_cb = default_backup_prompt
        info = create_port(port, pw, iters=iters, on_backup_prompt=backup_cb)
    except Exception:
        cleanup_setup_artifacts(port)
        raise
    finally:
        if tmp_marker:
            ap = os.path.abspath(tmp_marker)
            if os.path.isfile(tmp_marker):
                try:
                    os.unlink(tmp_marker)
                except OSError:
                    pass
            if ap in _SETUP_ARTIFACTS:
                _SETUP_ARTIFACTS.remove(ap)

    master = info["master_key"]
    if use_cache:
        _CACHE[cache_key] = master
    return "port", master


def get_map(
    key_id=None,
    transport=None,
    use_cache=True,
    *,
    port_path=None,
    password=None,
    recovery_key=None,
    on_setup_prompt=None,
    on_password=None,
    on_backup_prompt=None,
    iters=None,
    mode=None,
    **ssh_kw,
):
    """Fetch / unlock keymap.

    Offline port mode (default when not using SSH):
      Returns ("port", master_key_32).
      First call with no .red-xai-port runs setup via on_setup_prompt.

    SDK hook (Python):
      def on_setup_prompt() -> str:  # "accept" | "decline" (also True/False, yes/no)
          ...
      kind, key = get_map(on_setup_prompt=on_setup_prompt, password=pw, port_path=...)

    C-friendly conceptual hook (future librsx / SDKs):
      typedef int (*rsx_setup_prompt_fn)(void *userdata);  /* 1=accept, 0=decline */
      int rsx_get_map(const char *port_path,
                      rsx_setup_prompt_fn on_setup,
                      void *userdata, ...);

    Legacy SSH: pass transport= or mode="ssh". Returns (key_id:int, key_bytes).
    """
    if _should_use_ssh(key_id, transport, port_path, on_setup_prompt, mode):
        return _get_map_ssh(key_id, transport, use_cache, **ssh_kw)
    return _get_map_port(
        port_path=port_path,
        password=password,
        recovery_key=recovery_key,
        on_setup_prompt=on_setup_prompt,
        on_password=on_password,
        on_backup_prompt=on_backup_prompt,
        iters=iters,
        use_cache=use_cache,
    )


GetMap = get_map


def as_open2_provider(transport=None, **ssh_kw):
    """Return a callable key_id -> key_bytes for rsx_crypto.open2(..., server_key=...)."""

    def provider(kid):
        _, k = GetMap(kid, transport=transport, mode="ssh", **ssh_kw)
        return k

    return provider


def as_port_provider(port_path=None, password=None, **kw):
    """Return a zero-arg callable -> master_key for session-style use."""

    def provider():
        _, k = get_map(port_path=port_path, password=password, mode="port", **kw)
        return k

    return provider


# ---------------------------------------------------------------------------
# librsx session.kxai (RSX3) — optional; does not change GetMap return type
# ---------------------------------------------------------------------------
_SESSION_CACHE = {}  # port abs path -> Session


def ensure_session_keymap(port_path=None, password=None) -> str:
    """Create or verify port/session.kxai via librsx. Returns path. Wipes password copy."""
    try:
        from redsecretsxai import _librsx as native
    except Exception as e:
        raise RuntimeError("librsx unavailable: %s" % e) from e
    if not native.available():
        raise RuntimeError("librsx shared library not loaded")
    if password is None:
        raise ValueError("password required for session.kxai")
    port = default_port_path(port_path)
    os.makedirs(port, exist_ok=True)
    kxai = os.path.join(port, PORT_SESSION_KXAI)
    # session_open creates the file if missing; reopen validates password
    s = native.session_open(password, kxai)
    s.close()
    try:
        os.chmod(kxai, 0o600)
    except OSError:
        pass
    # Fresh creates are KXAI v2 (87 bytes); v1 files still readable by librsx.
    try:
        with open(kxai, "rb") as f:
            magic = f.read(5)
        if magic[:4] == b"KXAI" and magic[4] not in (1, 2, 3):
            raise ValueError("unsupported KXAI version %d" % magic[4])
    except OSError:
        pass
    return kxai


def open_session(port_path=None, password=None, *, use_cache=True):
    """Open a librsx Session for RSX3 file ops. Caches opaque handle (not raw keys).

    Password is copied into a bytearray and zeroed inside session_open.
    Does not alter GetMap() which still returns master_key bytes for RSX2/legacy.
    """
    try:
        from redsecretsxai import _librsx as native
    except Exception as e:
        raise RuntimeError("librsx unavailable: %s" % e) from e
    if not native.available():
        raise RuntimeError("librsx shared library not loaded")
    port = default_port_path(port_path)
    cache_key = os.path.abspath(port)
    if use_cache and cache_key in _SESSION_CACHE:
        s = _SESSION_CACHE[cache_key]
        if not s.closed():
            return s
    kxai = os.path.join(port, PORT_SESSION_KXAI)
    guarded = os.path.isfile(os.path.join(port, PORT_MANIFEST))
    if guarded:
        man = _read_manifest(port)
        if man.get(TRIPPED_KEY):
            _tripwire_erase(port)
            raise FileNotFoundError("tripwire fired: password unlock disabled; use recovery_key")
    if not os.path.isfile(kxai):
        if guarded:
            raise FileNotFoundError("session.kxai missing; unlock with recovery_key and re-create")
        ensure_session_keymap(port, password)
    if guarded:
        n = _precount_password_attempt(port)
        try:
            s = native.session_open(password, kxai)
        except native.AuthError:
            _after_failed_password(port, n)
            raise
        _reset_failed_unlocks(port)
    else:
        s = native.session_open(password, kxai)
    if use_cache:
        _SESSION_CACHE[cache_key] = s
    return s


def close_cached_sessions():
    """Close all cached librsx sessions."""
    for s in list(_SESSION_CACHE.values()):
        try:
            s.close()
        except Exception:
            pass
    _SESSION_CACHE.clear()
