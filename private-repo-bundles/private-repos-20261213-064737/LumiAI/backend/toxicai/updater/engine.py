"""Check, download, verify, apply, and roll back a Lumi release.

Side effects that restart the Mac app live in ``relaunch.py``. This module
does not read the Keychain and does not write under ``~/LumiAI/data``.
"""
from __future__ import annotations

import hashlib
import io
import json
import os
import shutil
import tarfile
import tempfile
import urllib.parse
from dataclasses import dataclass
from pathlib import Path

from .secrets import scrub

REPO = "grimvirusoffical-source/LumiAI"
MANIFEST_NAME = "lumi-update.json"
MAX_BYTES = 2 * 1024 * 1024 * 1024
# Top-level names inside Contents/Resources that a release is allowed to replace.
# The web UI ships inside backend/. User data, models, and the uv runtime are not here.
ALLOWED_TOP = {"backend", "requirements.txt", "cloud", "red-xai-hunt", "app.asar"}
GITHUB_API_HOSTS = {"github.com", "api.github.com"}
GITHUB_HOSTS = GITHUB_API_HOSTS | {"objects.githubusercontent.com", "release-assets.githubusercontent.com"}


class UpdateError(RuntimeError):
    pass


class ChecksumError(UpdateError):
    pass


class UnsafePath(UpdateError):
    pass


@dataclass
class ReleaseManifest:
    version: str
    url: str
    sha256: str
    notes: str = ""

    @classmethod
    def from_json(cls, data: dict) -> "ReleaseManifest":
        if not isinstance(data, dict):
            raise UpdateError("Release manifest is not a JSON object.")
        version = _norm_version(str(data.get("version") or ""))
        url = str(data.get("url") or "").strip()
        sha = str(data.get("sha256") or "").strip().lower()
        notes = str(data.get("notes") or "")
        if not version:
            raise UpdateError("Release manifest is missing a version.")
        if not url:
            raise UpdateError("Release manifest is missing a url.")
        if len(sha) != 64 or any(c not in "0123456789abcdef" for c in sha):
            raise UpdateError("Release manifest sha256 must be 64 hex characters.")
        _assert_github_url(url)
        return cls(version=version, url=url, sha256=sha, notes=notes[:8000])


@dataclass
class CheckResult:
    current: str
    latest: ReleaseManifest | None
    update_available: bool
    token_set: bool
    error: str = ""


def _norm_version(value: str) -> str:
    value = (value or "").strip()
    if value[:1] in ("v", "V"):
        value = value[1:]
    return value


def _version_tuple(value: str) -> tuple[int, ...]:
    parts: list[int] = []
    for piece in _norm_version(value).split("."):
        digits = ""
        for ch in piece:
            if ch.isdigit():
                digits += ch
            else:
                break
        parts.append(int(digits or "0"))
    return tuple(parts)


def version_gt(left: str, right: str) -> bool:
    a, b = _version_tuple(left), _version_tuple(right)
    n = max(len(a), len(b))
    a += (0,) * (n - len(a))
    b += (0,) * (n - len(b))
    return a > b


def _assert_github_url(url: str) -> None:
    parsed = urllib.parse.urlparse(url)
    host = (parsed.hostname or "").lower()
    if parsed.scheme != "https" or host not in GITHUB_HOSTS or parsed.username or parsed.password:
        raise UpdateError("Refusing a release URL that is not on GitHub.")
    if parsed.query and any(k in parsed.query.lower() for k in ("token", "authorization", "key")):
        raise UpdateError("Refusing a release URL that carries credentials.")


def _inside(path: Path, parent: Path) -> bool:
    try:
        path.resolve().relative_to(parent.resolve())
        return True
    except ValueError:
        return False


def assert_safe_locations(*paths: Path, data_root: Path, trust_root: bool = False, install_root: Path | None = None) -> None:
    """Refuse to read or write user data, or to treat a non-app folder as the install."""
    data_root = data_root.resolve()
    for raw in paths:
        path = raw.resolve()
        if path == data_root or _inside(path, data_root) or _inside(data_root, path):
            raise UnsafePath("Refusing to touch user data.")
    if install_root is not None and not trust_root:
        root = install_root.resolve()
        if not (root.name == "Resources" and root.parent.name == "Contents" and root.parent.parent.suffix == ".app"):
            raise UnsafePath("The install root must be LumiAI.app/Contents/Resources.")


def detect_install_root() -> Path | None:
    override = os.environ.get("LUMIAI_INSTALL_ROOT")
    if override:
        return Path(override)
    here = Path(__file__).resolve()
    for candidate in (here, *here.parents):
        if candidate.name == "Resources" and candidate.parent.name == "Contents" and candidate.parent.parent.suffix == ".app":
            return candidate
    mac = Path("/Applications/LumiAI.app/Contents/Resources")
    if mac.is_dir():
        return mac
    return None


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _member_parts(name: str) -> tuple[str, ...]:
    if not name or name.startswith(("/", "\\")) or "\\" in name:
        raise UnsafePath("Archive entry is not a relative path.")
    parts = tuple(p for p in Path(name).parts if p != ".")
    if not parts or ".." in parts:
        raise UnsafePath("Archive entry escapes the install.")
    return parts


def _check_member(member: tarfile.TarInfo) -> tuple[str, ...]:
    parts = _member_parts(member.name)
    if member.issym() or member.islnk() or member.isdev() or member.isfifo():
        raise UnsafePath("Archive contains a link or special file.")
    if parts[0] not in ALLOWED_TOP:
        raise UnsafePath(f"Archive contains an unexpected entry ({parts[0]}).")
    return parts


def _remove(path: Path) -> None:
    if path.is_symlink() or path.is_file():
        path.unlink()
    elif path.is_dir():
        shutil.rmtree(path)


def _copy_to(src: Path, dest: Path) -> None:
    dest.parent.mkdir(parents=True, exist_ok=True)
    if src.is_symlink() or src.is_file():
        if dest.exists() or dest.is_symlink():
            _remove(dest)
        shutil.copy2(src, dest, follow_symlinks=False)
    elif src.is_dir():
        shutil.copytree(src, dest, symlinks=True)


def _swap_in(src: Path, dest: Path) -> None:
    """Replace dest with src by rename. src and dest must be on the same filesystem."""
    prev = dest.with_name(dest.name + ".lumi-prev")
    if prev.exists() or prev.is_symlink():
        _remove(prev)
    moved = False
    if dest.exists() or dest.is_symlink():
        os.rename(dest, prev)
        moved = True
    try:
        os.rename(src, dest)
    except Exception:
        if moved and not (dest.exists() or dest.is_symlink()) and (prev.exists() or prev.is_symlink()):
            os.rename(prev, dest)
        raise
    if prev.exists() or prev.is_symlink():
        _remove(prev)


def rollback_install(backup_dir: Path, root: Path) -> None:
    """Put the backed-up Resources entries back. Does not read the archive or the network."""
    meta_path = Path(backup_dir) / "items.json"
    if not meta_path.is_file():
        raise UpdateError("Backup is missing items.json, so it cannot be restored.")
    meta = json.loads(meta_path.read_text("utf-8"))
    root = Path(root)
    for name in meta.get("created") or []:
        if name not in ALLOWED_TOP or Path(name).name != name:
            raise UnsafePath("Backup lists an unexpected created entry.")
        dest = root / name
        if dest.exists() or dest.is_symlink():
            _remove(dest)
    for name in meta.get("replaced") or []:
        if name not in ALLOWED_TOP or Path(name).name != name:
            raise UnsafePath("Backup lists an unexpected replaced entry.")
        src = Path(backup_dir) / name
        dest = root / name
        if dest.exists() or dest.is_symlink():
            _remove(dest)
        if src.exists() or src.is_symlink():
            _copy_to(src, dest)


def _clear_pycache(root: Path) -> None:
    backend = root / "backend"
    if not backend.is_dir():
        return
    for folder in list(backend.rglob("__pycache__")):
        if folder.is_dir():
            shutil.rmtree(folder, ignore_errors=True)


class RequestsHttp:
    """GitHub downloads. The token is sent only to github.com and api.github.com."""

    def get(self, url: str, headers: dict, stream: bool = False, timeout: int = 60):
        import requests

        current = url
        outgoing = dict(headers)
        for _ in range(5):
            _assert_github_url(current)
            host = (urllib.parse.urlparse(current).hostname or "").lower()
            sent = dict(outgoing)
            if host not in GITHUB_API_HOSTS:
                sent.pop("Authorization", None)
                sent.pop("X-GitHub-Api-Version", None)
            try:
                response = requests.get(current, headers=sent, allow_redirects=False, timeout=timeout, stream=stream)
            except requests.RequestException:
                raise UpdateError("Could not reach GitHub.") from None
            if response.status_code in (301, 302, 303, 307, 308):
                location = response.headers.get("Location") or ""
                response.close()
                if not location:
                    raise UpdateError("GitHub redirect was missing a location.")
                current = urllib.parse.urljoin(current, location)
                continue
            return response
        raise UpdateError("Too many redirects talking to GitHub.")


class Updater:
    """The seven operations the shared updater package is expected to provide."""

    def __init__(self, http=None, host=None, repo: str = REPO):
        self.http = http or RequestsHttp()
        self.host = host
        self.repo = repo

    def _host(self):
        if self.host is None:
            from .relaunch import MacHost
            self.host = MacHost()
        return self.host

    def check(self, *, token: str, current: str) -> CheckResult:
        token = (token or "").strip()
        current = _norm_version(current)
        if not token:
            return CheckResult(current=current, latest=None, update_available=False, token_set=False, error="")
        try:
            release = self._json(
                f"https://api.github.com/repos/{self.repo}/releases/latest",
                token,
                accept="application/vnd.github+json",
            )
            assets = release.get("assets") or []
            manifest_asset = next((a for a in assets if a.get("name") == MANIFEST_NAME), None)
            if not manifest_asset:
                raise UpdateError("The latest release has no lumi-update.json manifest.")
            url = str(manifest_asset.get("browser_download_url") or "")
            raw = self._bytes(url, token)
            try:
                payload = json.loads(raw.decode("utf-8"))
            except (UnicodeDecodeError, json.JSONDecodeError):
                raise UpdateError("The release manifest is not valid JSON.") from None
            manifest = ReleaseManifest.from_json(payload)
            if not manifest.notes:
                manifest.notes = str(release.get("body") or "")[:8000]
            return CheckResult(
                current=current,
                latest=manifest,
                update_available=version_gt(manifest.version, current),
                token_set=True,
                error="",
            )
        except UpdateError as exc:
            return CheckResult(current=current, latest=None, update_available=False, token_set=True,
                               error=scrub(str(exc), token))
        except Exception as exc:
            return CheckResult(current=current, latest=None, update_available=False, token_set=True,
                               error=scrub(str(exc), token) or "Could not check GitHub.")

    def download(self, manifest: ReleaseManifest, dest: Path, *, token: str, progress=None) -> Path:
        _assert_github_url(manifest.url)
        dest = Path(dest)
        dest.parent.mkdir(parents=True, exist_ok=True)
        partial = dest.with_name(dest.name + ".part")
        response = None
        try:
            response = self._open(manifest.url, token, accept="application/octet-stream", stream=True)
            self._raise_for_status(response)
            total = int(response.headers.get("Content-Length") or 0)
            if total > MAX_BYTES:
                raise UpdateError("The release archive is larger than 2 GB.")
            done = 0
            with partial.open("wb") as handle:
                for chunk in response.iter_content(256 * 1024):
                    if not chunk:
                        continue
                    done += len(chunk)
                    if done > MAX_BYTES:
                        raise UpdateError("The release archive is larger than 2 GB.")
                    handle.write(chunk)
                    if progress:
                        progress("Downloading", done, total)
            os.replace(partial, dest)
            if progress:
                progress("Downloading", done, total or done)
            return dest
        except Exception:
            partial.unlink(missing_ok=True)
            dest.unlink(missing_ok=True)
            raise
        finally:
            if response is not None:
                response.close()
            partial.unlink(missing_ok=True)

    def verify(self, path: Path, sha256: str) -> None:
        expected = (sha256 or "").strip().lower()
        actual = sha256_file(Path(path))
        if actual != expected:
            raise ChecksumError("Checksum did not match. The download was discarded and nothing was installed.")

    def apply(self, archive: Path, root: Path, backup_dir: Path, *, data_root: Path, trust_root: bool = False) -> None:
        root = Path(root)
        backup_dir = Path(backup_dir)
        assert_safe_locations(root, backup_dir, data_root=data_root, trust_root=trust_root, install_root=root)
        if _inside(backup_dir, root) or _inside(root, backup_dir):
            raise UnsafePath("The backup must sit outside the app bundle.")
        staging = Path(tempfile.mkdtemp(prefix=".lumi-staging-", dir=str(root.parent)))
        try:
            self._extract(Path(archive), staging)
            tops = [p for p in staging.iterdir()]
            if not tops:
                raise UpdateError("The release archive is empty.")
            for entry in tops:
                if entry.name not in ALLOWED_TOP:
                    raise UnsafePath(f"Archive contains an unexpected entry ({entry.name}).")
            backup_dir.mkdir(parents=True, exist_ok=True)
            replaced: list[str] = []
            created: list[str] = []
            for entry in tops:
                dest = root / entry.name
                if dest.exists() or dest.is_symlink():
                    _copy_to(dest, backup_dir / entry.name)
                    replaced.append(entry.name)
                else:
                    created.append(entry.name)
            (backup_dir / "items.json").write_text(json.dumps({"replaced": replaced, "created": created}), "utf-8")
            try:
                for entry in tops:
                    _swap_in(entry, root / entry.name)
            except Exception:
                rollback_install(backup_dir, root)
                raise
            _clear_pycache(root)
        finally:
            shutil.rmtree(staging, ignore_errors=True)

    def relaunch(self, *, root: Path, backup: Path, port: int = 7860) -> None:
        self._host().spawn_supervisor(root=root, backup=backup, port=port)

    def health_check(self) -> bool:
        return bool(self._host().health_check())

    def rollback(self, backup_dir: Path, root: Path) -> None:
        rollback_install(backup_dir, root)

    def _headers(self, token: str, accept: str) -> dict[str, str]:
        return {
            "Authorization": f"Bearer {token}",
            "Accept": accept,
            "User-Agent": "LumiAI-Updater",
            "X-GitHub-Api-Version": "2022-11-28",
        }

    def _open(self, url: str, token: str, *, accept: str, stream: bool = False):
        _assert_github_url(url)
        return self.http.get(url, self._headers(token, accept), stream=stream, timeout=120)

    def _raise_for_status(self, response) -> None:
        code = getattr(response, "status_code", 0)
        if code == 200:
            return
        if code == 401:
            raise UpdateError("GitHub rejected the token. It needs Contents: Read-only on grimvirusoffical-source/LumiAI.")
        if code == 404:
            raise UpdateError("No published release was found. The token may not be able to see this private repo.")
        if code == 403:
            raise UpdateError("GitHub refused the request (rate limit or permissions). Try again in a little while.")
        raise UpdateError(f"GitHub returned {code}.")

    def _json(self, url: str, token: str, *, accept: str) -> dict:
        response = self._open(url, token, accept=accept, stream=False)
        try:
            self._raise_for_status(response)
            try:
                data = response.json()
            except Exception:
                raise UpdateError("GitHub returned a response that was not JSON.") from None
            if not isinstance(data, dict):
                raise UpdateError("GitHub returned an unexpected response.")
            return data
        finally:
            response.close()

    def _bytes(self, url: str, token: str) -> bytes:
        response = self._open(url, token, accept="application/octet-stream", stream=False)
        try:
            self._raise_for_status(response)
            if hasattr(response, "content") and isinstance(response.content, (bytes, bytearray)):
                return bytes(response.content)
            buf = io.BytesIO()
            for chunk in response.iter_content(256 * 1024):
                buf.write(chunk)
            return buf.getvalue()
        finally:
            response.close()

    def _extract(self, archive: Path, staging: Path) -> None:
        try:
            tf = tarfile.open(archive, "r:gz")
        except tarfile.TarError as exc:
            raise UpdateError("The release archive could not be read.") from exc
        with tf:
            members = tf.getmembers()
            if len(members) > 20000:
                raise UpdateError("The release archive has too many files.")
            for member in members:
                parts = _check_member(member)
                dest = staging.joinpath(*parts)
                if not _inside(dest, staging):
                    raise UnsafePath("Archive entry escapes the install.")
                kwargs = {"set_attrs": False}
                try:
                    tf.extract(member, staging, filter="data", **kwargs)
                except TypeError:
                    tf.extract(member, staging, **kwargs)
