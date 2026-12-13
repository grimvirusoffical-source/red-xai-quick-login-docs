"""Restart Lumi on macOS, then health-check and roll back.

The running app copies this file to ~/LumiAI/runtime before it quits, so a
broken new build cannot stop the rollback. Nothing in here reads a token.
"""
from __future__ import annotations

import argparse
import json
import os
import shutil
import signal
import subprocess
import sys
import time
import urllib.request
from pathlib import Path

ELECTRON_CACHES = ("Cache", "Code Cache", "Service Worker", "GPUCache")
BACKEND_PATTERN = "toxicai --port 7860"


def electron_support_dir(home: Path | None = None) -> Path:
    return Path(home) if home else Path.home() / "Library" / "Application Support" / "LumiAI"


def clear_electron_caches(home: Path | None = None) -> None:
    """Same four folders tools/deploy.sh removes. Nothing else in Application Support."""
    base = electron_support_dir(home)
    for name in ELECTRON_CACHES:
        target = base / name
        if target.is_dir():
            shutil.rmtree(target, ignore_errors=True)
        elif target.is_symlink() or target.is_file():
            target.unlink(missing_ok=True)


def ensure_single(pids: list[int], kill_fn) -> int:
    """Leave at most one backend. Keeps the newest pid."""
    alive = [int(pid) for pid in pids if int(pid) > 0]
    if len(alive) <= 1:
        return len(alive)
    keep = max(alive)
    for pid in alive:
        if pid != keep:
            kill_fn(pid)
    return 1


def probe_health(port: int, attempts: int = 30, pause: float = 2.0, sleep_fn=time.sleep) -> bool:
    url = f"http://127.0.0.1:{int(port)}/api/health"
    for _ in range(attempts):
        try:
            with urllib.request.urlopen(url, timeout=2) as resp:
                body = resp.read(4000)
                if resp.status == 200 and b'"ok"' in body:
                    return True
        except Exception:
            pass
        sleep_fn(pause)
    return False


def _healthy(health_fn, pids_fn, kill_fn) -> bool:
    if not health_fn():
        return False
    pids = [int(p) for p in (pids_fn() or [])]
    if len(pids) > 1:
        ensure_single(pids, kill_fn)
        pids = [int(p) for p in (pids_fn() or [])]
        if len(pids) > 1 or not health_fn():
            return False
    return True


def supervise(*, root: Path, backup: Path, port: int, quit_fn, launch_fn, health_fn, cache_fn,
              sign_fn, pids_fn, kill_fn, sleep_fn=time.sleep, pause: float = 2.0) -> str:
    """Quit, clear caches, relaunch, and roll the files back if /api/health never returns."""
    from .engine import rollback_install

    root, backup = Path(root), Path(backup)

    def bring_up() -> bool:
        quit_fn()
        sleep_fn(pause)
        cache_fn()
        sign_fn(root)
        launch_fn()
        return _healthy(health_fn, pids_fn, kill_fn)

    if bring_up():
        return "ok"
    quit_fn()
    sleep_fn(pause)
    rollback_install(backup, root)
    cache_fn()
    sign_fn(root)
    launch_fn()
    if _healthy(health_fn, pids_fn, kill_fn):
        return "rolled_back"
    return "rollback_failed"


def quit_lumi() -> None:
    if sys.platform == "darwin":
        subprocess.run(["osascript", "-e", 'quit app "LumiAI"'], check=False)
    for args in (
        ["pkill", "-f", "LumiAI.app/Contents"],
        ["pkill", "-f", BACKEND_PATTERN],
    ):
        subprocess.run(args, check=False)
    time.sleep(1)
    subprocess.run(["pkill", "-9", "-f", BACKEND_PATTERN], check=False)
    subprocess.run(["pkill", "-f", "imageio_ffmpeg/binaries/ffmpeg"], check=False)


def launch_lumi() -> None:
    if sys.platform != "darwin":
        return
    subprocess.run(["open", "-a", "LumiAI"], check=False)


def codesign_app(root: Path) -> None:
    app = Path(root).resolve().parent.parent
    if sys.platform != "darwin" or app.suffix != ".app":
        return
    subprocess.run(["codesign", "--force", "--deep", "-s", "-", str(app)], check=False)


def backend_pids() -> list[int]:
    try:
        out = subprocess.check_output(["pgrep", "-f", BACKEND_PATTERN], text=True)
    except (subprocess.CalledProcessError, FileNotFoundError):
        return []
    pids = []
    for line in out.split():
        try:
            pids.append(int(line))
        except ValueError:
            continue
    return pids


def kill_pid(pid: int) -> None:
    try:
        os.kill(int(pid), signal.SIGTERM)
    except OSError:
        pass


class MacHost:
    """Real macOS restart. Deferred: a copied script does the health check after this process quits."""

    deferred_restart = True

    def __init__(self, runtime: Path | None = None):
        self.runtime = Path(runtime) if runtime else Path.home() / "LumiAI" / "runtime"

    def quit(self) -> None:
        quit_lumi()

    def launch(self) -> None:
        launch_lumi()

    def health_check(self) -> bool:
        port = int(os.environ.get("LUMIAI_BOUND_PORT") or 7860)
        return probe_health(port)

    def clear_caches(self) -> None:
        clear_electron_caches()

    def codesign(self, root: Path) -> None:
        codesign_app(root)

    def backend_pids(self) -> list[int]:
        return backend_pids()

    def kill_pid(self, pid: int) -> None:
        kill_pid(pid)

    def stage_supervisor(self) -> Path:
        """Copy this updater off the app bundle before the swap, so rollback still runs if the new build cannot import."""
        dest = self.runtime / "lumi-updater"
        package = dest / "toxicai" / "updater"
        if dest.exists():
            shutil.rmtree(dest)
        (dest / "toxicai").mkdir(parents=True)
        shutil.copytree(Path(__file__).resolve().parent, package, ignore=shutil.ignore_patterns("__pycache__", "*.pyc"))
        (dest / "toxicai" / "__init__.py").write_text("")
        return dest

    def spawn_supervisor(self, *, root: Path, backup: Path, port: int = 7860, staged: Path | None = None) -> None:
        self.runtime.mkdir(parents=True, exist_ok=True)
        staged = Path(staged) if staged else self.stage_supervisor()
        result = self.runtime / "update-result.json"
        log = open(self.runtime / "update-relaunch.log", "ab")
        env = os.environ.copy()
        env["PYTHONPATH"] = str(staged) + os.pathsep + env.get("PYTHONPATH", "")
        env.pop("LUMIAI_UPDATE_AUTOSTART", None)
        subprocess.Popen(
            [sys.executable, "-m", "toxicai.updater.relaunch", "--supervise", "--root", str(root),
             "--backup", str(backup), "--port", str(port), "--result", str(result)],
            start_new_session=True, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT, env=env,
        )


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Relaunch Lumi after an update")
    parser.add_argument("--supervise", action="store_true")
    parser.add_argument("--rollback-only", action="store_true")
    parser.add_argument("--root", required=True)
    parser.add_argument("--backup", required=True)
    parser.add_argument("--port", type=int, default=7860)
    parser.add_argument("--result", default="")
    parser.add_argument("--no-sleep", action="store_true")
    parser.add_argument("--cache-root", default="")
    args = parser.parse_args(argv)
    root, backup = Path(args.root), Path(args.backup)
    if args.rollback_only:
        from .engine import rollback_install
        rollback_install(backup, root)
        return 0
    cache_home = Path(args.cache_root) if args.cache_root else None
    outcome = supervise(
        root=root, backup=backup, port=args.port,
        quit_fn=quit_lumi, launch_fn=launch_lumi,
        health_fn=lambda: probe_health(args.port),
        cache_fn=lambda: clear_electron_caches(cache_home),
        sign_fn=codesign_app, pids_fn=backend_pids, kill_fn=kill_pid,
        pause=0 if args.no_sleep else 2,
    )
    if args.result:
        Path(args.result).write_text(json.dumps({"outcome": outcome}), "utf-8")
    return 0 if outcome in ("ok", "rolled_back") else 1


if __name__ == "__main__":
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
    raise SystemExit(main())
