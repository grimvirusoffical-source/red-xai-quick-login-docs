"""Lumi-specific update flow: Keychain token, busy checks, and the Updater interface.

A check on launch and every few hours downloads and verifies a newer release
on its own. The install and restart wait until she is not streaming, generating,
or running a job. There is no restart button.
"""
from __future__ import annotations

import os
import threading
import time
from pathlib import Path

from .. import __version__
from .engine import CheckResult, ChecksumError, UpdateError, Updater, detect_install_root
from .relaunch import MacHost, supervise
from .secrets import TokenStore, TokenStoreError, scrub

CHECK_EVERY_S = 4 * 3600
STATE_KEYS = (
    "checked_at", "latest_version", "latest_notes", "latest_sha256",
    "failed_sha256", "error", "update_available",
)


class BusyError(Exception):
    def __init__(self, reasons: list[str]):
        self.reasons = list(reasons)
        super().__init__("Lumi is busy: " + "; ".join(self.reasons))


def current_version() -> str:
    return __version__


class UpdateService:
    def __init__(self, ctx, http=None, host=None, secrets=None, install_root: Path | None = None,
                 trust_root: bool = False):
        self.ctx = ctx
        self.secrets = secrets if secrets is not None else TokenStore()
        self.host = host if host is not None else MacHost(runtime=self.runtime)
        self.updater = Updater(http=http, host=self.host)
        self._root = Path(install_root) if install_root else None
        self.trust_root = trust_root
        self.progress = {"phase": "", "done": 0, "total": 0, "percent": 0}
        self.state = self._load()
        self._applying = False
        self._preparing = False
        self._checking = False
        self._epoch = 0
        self._worker: threading.Thread | None = None
        self._lock = threading.RLock()
        self._pursue_lock = threading.Lock()
        self._check_lock = threading.Lock()
        self._stop = threading.Event()
        self._started = False
        self._consume_result()

    @property
    def runtime(self) -> Path:
        return self.ctx.paths.root.parent / "runtime"

    @property
    def backup_root(self) -> Path:
        return self.ctx.paths.root.parent / "hotfix_backup"

    def start(self) -> None:
        if self._started:
            return
        self._started = True
        threading.Thread(target=self._loop, name="lumi-updates", daemon=True).start()

    def _loop(self) -> None:
        while not self._stop.is_set():
            try:
                self.kick_check_if_stale()
                if self.state.get("update_available"):
                    self.follow()
            except Exception:
                pass
            self._stop.wait(30)

    def kick_check_if_stale(self) -> None:
        checked = float(self.state.get("checked_at") or 0)
        if checked and time.time() - checked < CHECK_EVERY_S:
            return
        if self._checking:
            return
        threading.Thread(target=self._check_bg, name="lumi-update-check", daemon=True).start()

    def _check_bg(self) -> None:
        if not self._check_lock.acquire(blocking=False):
            return
        self._checking = True
        try:
            result = self.refresh(manual=False)
            if result.update_available:
                self.follow()
        finally:
            self._checking = False
            self._check_lock.release()

    def refresh(self, *, manual: bool = False) -> CheckResult:
        epoch = self._epoch
        if manual:
            self.state["failed_sha256"] = ""
            self._save()
        token, key_error = self._read_token()
        if key_error:
            result = CheckResult(current=current_version(), latest=None, update_available=False,
                                 token_set=False, error=key_error)
        else:
            result = self.updater.check(token=token, current=current_version())
        if epoch != self._epoch:
            return result
        self._remember(result)
        return result

    def view(self) -> dict:
        self._consume_result()
        token_set, key_error = self._token_flag()
        latest = None
        if self.state.get("latest_version"):
            latest = {
                "version": self.state.get("latest_version") or "",
                "notes": self.state.get("latest_notes") or "",
                "sha256": self.state.get("latest_sha256") or "",
            }
        reasons = self.busy_reasons()
        error = self.state.get("error") or ""
        if key_error and not error:
            error = key_error
        return {
            "current": current_version(),
            "token_set": token_set,
            "update_available": bool(self.state.get("update_available")) and token_set,
            "latest": latest,
            "checked_at": self.state.get("checked_at") or None,
            "error": error,
            "busy": bool(reasons),
            "busy_reasons": reasons,
            "status": self.status_line(),
            "ready": self._archive_ready(),
            "progress": dict(self.progress),
            "installed": self._root is not None or detect_install_root() is not None,
        }

    def status_line(self) -> str:
        token_set, key_error = self._token_flag()
        if key_error and not token_set:
            return key_error
        if not token_set:
            return ""
        phase = self.progress.get("phase") or ""
        version = self.state.get("latest_version") or ""
        if phase in ("downloading", "verifying") or self._preparing:
            return self._downloading_line(version)
        if self._applying or phase in ("installing", "restarting"):
            return "Restarting…"
        if self._archive_ready() and self.busy_reasons():
            return "Will restart when idle"
        error = self.state.get("error") or ""
        if error:
            return error
        if self.state.get("checked_at") and not self.state.get("update_available"):
            return "Up to date"
        if self.state.get("update_available") and version:
            if self._archive_ready():
                return "Will restart when idle" if self.busy_reasons() else "Restarting…"
            return self._downloading_line(version)
        return ""

    def _downloading_line(self, version: str) -> str:
        label = f"Downloading v{version}" if version else "Downloading"
        percent = self.progress.get("percent") or 0
        if self.progress.get("phase") == "downloading" and percent:
            text = f"{percent:g}"
            return f"{label} · {text}%"
        return label

    def arm(self) -> None:
        """Show Downloading or Restarting as soon as a check finds something newer."""
        if not self.state.get("update_available"):
            return
        if self.state.get("failed_sha256") == (self.state.get("latest_sha256") or ""):
            return
        if self.progress.get("phase") in ("downloading", "verifying", "installing", "restarting"):
            return
        if self._archive_ready() and not self.busy_reasons():
            self.progress = {"phase": "restarting", "done": 0, "total": 1, "percent": 0}
            return
        if not self._archive_ready():
            self.progress = {"phase": "downloading", "done": 0, "total": 0, "percent": 0}

    def save_token(self, token: str) -> dict:
        if (token or "").strip():
            self.secrets.set(token)
        else:
            self.secrets.clear()
        self._epoch += 1
        self.state["checked_at"] = 0
        self.state["update_available"] = False
        self.state["latest_version"] = ""
        self.state["latest_notes"] = ""
        self.state["latest_sha256"] = ""
        self.state["error"] = ""
        self.state["failed_sha256"] = ""
        self.progress = {"phase": "", "done": 0, "total": 0, "percent": 0}
        self._save()
        return {"token_set": self._token_flag()[0]}

    def busy_reasons(self) -> list[str]:
        reasons: list[str] = []
        vtuber = getattr(self.ctx, "_vtuber", None)
        if vtuber is not None:
            try:
                if vtuber.golive().status().get("live"):
                    reasons.append("Lumi is live streaming")
            except Exception:
                reasons.append("Couldn't confirm whether Lumi is live, so the update is postponed.")
            try:
                pending = vtuber.library().generations().get("pending") or []
                if pending:
                    reasons.append(f"{len(pending)} generation(s) still running")
            except Exception:
                reasons.append("Couldn't confirm whether a generation is running, so the update is postponed.")
        for job in self.ctx.jobs.list():
            if job.status not in ("queued", "running"):
                continue
            if job.kind == "update":
                continue
            if "download" in (job.title or "").lower():
                continue
            kind = "A training job is running" if job.kind == "train" else "A job is running"
            reasons.append(f"{kind}: {job.title}")
        return reasons

    def follow(self) -> None:
        """Download, verify, and install when idle. Returns without waiting."""
        with self._lock:
            worker = self._worker
            if worker is not None and worker.is_alive():
                return
            self._worker = threading.Thread(target=self._pursue_guard, name="lumi-update-apply", daemon=True)
            self._worker.start()

    def finish(self, timeout: float = 20) -> None:
        worker = self._worker
        if worker is not None:
            worker.join(timeout)
            if worker.is_alive():
                raise TimeoutError("update did not finish")

    def _pursue_guard(self) -> None:
        if not self._pursue_lock.acquire(blocking=False):
            return
        try:
            self.pursue()
        finally:
            self._pursue_lock.release()

    def pursue(self) -> None:
        """Download and verify even while busy. Install and restart only when idle."""
        epoch = self._epoch
        try:
            archive = self._download_verified(epoch)
            if epoch != self._epoch or archive is None:
                return
            if self.busy_reasons():
                self.progress = {"phase": "", "done": 0, "total": 0, "percent": 0}
                return
            self._install_verified(archive)
        except BusyError:
            self.progress = {"phase": "", "done": 0, "total": 0, "percent": 0}
        except ChecksumError as exc:
            self.state["failed_sha256"] = self.state.get("latest_sha256") or ""
            self.state["error"] = self._scrub(str(exc)) or "Update failed."
            self.progress = {"phase": "", "done": 0, "total": 0, "percent": 0}
            self._save()
        except Exception as exc:
            self.state["error"] = self._scrub(str(exc)) or "Update failed."
            self.progress = {"phase": "", "done": 0, "total": 0, "percent": 0}
            self._save()

    def _download_verified(self, epoch: int) -> Path | None:
        token, key_error = self._read_token()
        if key_error:
            raise UpdateError(key_error)
        if not token:
            raise UpdateError("No GitHub token set. Add a read-only fine-grained token in Settings.")
        if not self.state.get("update_available"):
            return None
        result = self.updater.check(token=token, current=current_version())
        if epoch != self._epoch:
            return None
        if result.latest is not None and self.state.get("failed_sha256") == result.latest.sha256:
            return None
        self._remember(result)
        if not result.update_available or result.latest is None:
            return None
        manifest = result.latest
        if self.state.get("failed_sha256") == manifest.sha256:
            return None
        archive = self._archive_path(manifest.version)
        side = self._sha_path(archive)
        if archive.is_file() and side.is_file() and side.read_text(encoding="utf-8").strip() == manifest.sha256:
            return archive
        self._preparing = True
        try:
            def progress(name, done, total):
                self.progress = {
                    "phase": "downloading" if name == "Downloading" else "verifying",
                    "done": done,
                    "total": total,
                    "percent": round(100.0 * done / total, 1) if total else 0,
                }

            self.progress = {"phase": "downloading", "done": 0, "total": 0, "percent": 0}
            try:
                self.updater.download(manifest, archive, token=token, progress=progress)
                progress("Verifying checksum", 1, 1)
                self.updater.verify(archive, manifest.sha256)
            except Exception:
                archive.unlink(missing_ok=True)
                side.unlink(missing_ok=True)
                raise
            side.write_text(manifest.sha256 + "\n", encoding="utf-8")
            self.state["error"] = ""
            self._save()
            return archive
        finally:
            self._preparing = False

    def _install_verified(self, archive: Path) -> None:
        reasons = self.busy_reasons()
        if reasons:
            raise BusyError(reasons)
        version = self.state.get("latest_version") or ""
        root = self._install_root()
        stamp = time.strftime("%Y%m%d_%H%M%S")
        backup = self.backup_root / f"{stamp}_v{version}"
        staged = None
        if self.host.deferred_restart:
            staged = self.host.stage_supervisor()
        self._applying = True
        self.progress = {"phase": "installing", "done": 0, "total": 1, "percent": 0}
        try:
            self.updater.apply(archive, root, backup, data_root=self.ctx.paths.root, trust_root=self.trust_root)
            reasons = self.busy_reasons()
            if reasons:
                self.updater.rollback(backup, root)
                raise BusyError(reasons)
            port = int(os.environ.get("LUMIAI_BOUND_PORT") or 7860)
            self.progress = {"phase": "restarting", "done": 1, "total": 1, "percent": 100}
            if self.host.deferred_restart:
                self.host.spawn_supervisor(root=root, backup=backup, port=port, staged=staged)
                self.state["error"] = ""
                self.state["update_available"] = False
                self._save()
                return
            outcome = supervise(
                root=root, backup=backup, port=port,
                quit_fn=self.host.quit, launch_fn=self.host.launch, health_fn=self.host.health_check,
                cache_fn=self.host.clear_caches, sign_fn=self.host.codesign,
                pids_fn=self.host.backend_pids, kill_fn=self.host.kill_pid,
                sleep_fn=lambda _s: None, pause=0,
            )
            if outcome == "ok":
                self.state["error"] = ""
                self.state["update_available"] = False
                self.progress = {"phase": "", "done": 0, "total": 0, "percent": 0}
                self._save()
                return
            if outcome == "rolled_back":
                message = "The new version failed the health check and was rolled back."
            else:
                message = "The update failed and the automatic rollback did not come back healthy. A backup is in hotfix_backup."
            self.state["failed_sha256"] = self.state.get("latest_sha256") or ""
            self.state["error"] = message
            self.progress = {"phase": "", "done": 0, "total": 0, "percent": 0}
            self._save()
            raise UpdateError(message)
        finally:
            self._applying = False

    def _archive_path(self, version: str) -> Path:
        return self.runtime / "updates" / f"LumiAI-{version}-resources.tar.gz"

    def _sha_path(self, archive: Path) -> Path:
        return archive.with_name(archive.name + ".sha256")

    def _archive_ready(self) -> bool:
        if not self.state.get("update_available"):
            return False
        version = self.state.get("latest_version") or ""
        sha = self.state.get("latest_sha256") or ""
        if not version or not sha or self.state.get("failed_sha256") == sha:
            return False
        archive = self._archive_path(version)
        side = self._sha_path(archive)
        try:
            recorded = side.read_text(encoding="utf-8").strip() if side.is_file() else ""
        except OSError:
            return False
        return archive.is_file() and recorded == sha

    def _install_root(self) -> Path:
        root = self._root or detect_install_root()
        if root is None:
            raise UpdateError("Lumi isn't installed at /Applications/LumiAI.app, so there's nothing to update.")
        return Path(root)

    def _read_token(self) -> tuple[str, str]:
        try:
            return self.secrets.get() or "", ""
        except TokenStoreError as exc:
            return "", str(exc)

    def _token_flag(self) -> tuple[bool, str]:
        token, error = self._read_token()
        return bool(token), error

    def _scrub(self, text: str) -> str:
        token, _error = ("", "")
        try:
            token = self.secrets.get() or ""
        except Exception:
            token = ""
        return scrub(text, token)

    def _remember(self, result: CheckResult) -> None:
        self.state["checked_at"] = time.time()
        self.state["update_available"] = bool(result.update_available)
        self.state["error"] = self._scrub(result.error)
        if result.latest is not None:
            self.state["latest_version"] = result.latest.version
            self.state["latest_notes"] = result.latest.notes
            self.state["latest_sha256"] = result.latest.sha256
        elif not result.update_available:
            self.state["latest_version"] = ""
            self.state["latest_notes"] = ""
            self.state["latest_sha256"] = ""
        self._save()

    def _load(self) -> dict:
        path = self.runtime / "update-state.json"
        state = {key: False if key == "update_available" else (0 if key == "checked_at" else "") for key in STATE_KEYS}
        if path.is_file():
            try:
                import json
                data = json.loads(path.read_text("utf-8"))
                for key in STATE_KEYS:
                    if key in data:
                        state[key] = data[key]
            except (OSError, ValueError):
                pass
        return state

    def _save(self) -> None:
        import json
        self.runtime.mkdir(parents=True, exist_ok=True)
        payload = {key: self.state.get(key) for key in STATE_KEYS}
        raw = json.dumps(payload, indent=2)
        token = ""
        try:
            token = self.secrets.get() or ""
        except Exception:
            token = ""
        if token and token in raw:
            raw = raw.replace(token, "[redacted]")
        path = self.runtime / "update-state.json"
        tmp = path.with_suffix(".tmp")
        tmp.write_text(raw, "utf-8")
        tmp.replace(path)

    def _consume_result(self) -> None:
        path = self.runtime / "update-result.json"
        if not path.is_file():
            return
        try:
            import json
            data = json.loads(path.read_text("utf-8"))
        except (OSError, ValueError):
            return
        outcome = data.get("outcome")
        if outcome == "rolled_back":
            self.state["error"] = "The new version failed the health check and was rolled back."
        elif outcome == "rollback_failed":
            self.state["error"] = "The update failed and the automatic rollback did not come back healthy. A backup is in hotfix_backup."
        path.unlink(missing_ok=True)
        self._save()
