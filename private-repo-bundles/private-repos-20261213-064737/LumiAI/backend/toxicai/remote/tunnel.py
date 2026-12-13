"""Run a named cloudflared tunnel. No quick tunnels and no trycloudflare hostnames.

Credentials are written from the Keychain into a private runtime file only while
cloudflared is running, then deleted. They are never passed on the command line.
"""
from __future__ import annotations

import json
import os
import shutil
import socket
import subprocess
import threading
import time
import urllib.request
from pathlib import Path

from .secrets import RemoteSecrets


class TunnelError(RuntimeError):
    pass


def find_cloudflared(explicit: str | None = None) -> str:
    candidates = [explicit, os.environ.get("CLOUDFLARED"), shutil.which("cloudflared"),
                  "/opt/homebrew/bin/cloudflared", "/usr/local/bin/cloudflared"]
    for candidate in candidates:
        if candidate and Path(candidate).is_file() and os.access(candidate, os.X_OK):
            return str(candidate)
    raise TunnelError("cloudflared isn't installed. On this Mac: brew install cloudflared")


def free_port() -> int:
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    try:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])
    finally:
        sock.close()


def _run(args: list[str], *, env: dict, cwd: Path, timeout: float, on_line=None) -> tuple[int, str]:
    """Run cloudflared until it exits. A line that never arrives still hits the timeout.

    ``cloudflared tunnel login`` prints the sign-in URL and then waits. The URL
    is reported as soon as that line appears. If the process never exits, it is
    killed when ``timeout`` elapses.
    """
    proc = subprocess.Popen(
        args, cwd=str(cwd), env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL,
    )
    lines: list[str] = []

    def read() -> None:
        assert proc.stdout is not None
        for line in proc.stdout:
            text = line.decode("utf-8", "replace")
            lines.append(text)
            if on_line is not None:
                on_line(text)

    reader = threading.Thread(target=read, name="lumi-cloudflared-login", daemon=True)
    reader.start()
    reader.join(timeout)
    if reader.is_alive():
        try:
            proc.kill()
        except Exception:
            pass
        reader.join(2)
        raise TunnelError("cloudflared took too long.")
    try:
        proc.wait(timeout=3)
    except Exception:
        try:
            proc.kill()
        except Exception:
            pass
    code = proc.returncode if proc.returncode is not None else 1
    return code, "".join(lines)


class NamedTunnel:
    """cloudflared tunnel run, with a local health check and restart."""

    def __init__(self, runtime: Path, secrets: RemoteSecrets, *, binary: str | None = None,
                 popen=None, probe=None, port: int = 7860):
        self.runtime = Path(runtime)
        self.secrets = secrets
        self.binary = binary
        self.popen = popen or subprocess.Popen
        self.probe = probe or _probe_ready
        self.port = port
        self.proc = None
        self.metrics_port = 0
        self.started_at = 0.0
        self.restarts = 0
        self._lock = threading.Lock()

    def work_dir(self) -> Path:
        path = self.runtime / "cloudflared"
        path.mkdir(parents=True, exist_ok=True)
        os.chmod(path, 0o700)
        return path

    def write_files(self, hostname: str) -> Path:
        creds = self.secrets.credentials()
        if not creds.get("TunnelSecret") or not creds.get("TunnelID"):
            raise TunnelError("There's no tunnel in the Keychain yet.")
        folder = self.work_dir()
        cred_path = folder / "credentials.json"
        cred_path.write_text(json.dumps({
            "AccountTag": creds["AccountTag"],
            "TunnelSecret": creds["TunnelSecret"],
            "TunnelID": creds["TunnelID"],
        }) + "\n", encoding="utf-8")
        os.chmod(cred_path, 0o600)
        config = folder / "config.yml"
        origin = "http://127.0.0.1:%d" % int(self.port)
        config.write_text(
            "tunnel: %s\n"
            "credentials-file: %s\n"
            "ingress:\n"
            "  - hostname: %s\n"
            "    service: %s\n"
            "  - service: http_status:404\n" % (
                _yaml_safe(str(creds["TunnelID"])),
                cred_path,
                _yaml_safe(hostname),
                origin,
            ),
            encoding="utf-8",
        )
        os.chmod(config, 0o600)
        return config

    def start(self, hostname: str) -> None:
        with self._lock:
            self.stop_locked()
            config = self.write_files(hostname)
            binary = self.binary or find_cloudflared()
            self.metrics_port = free_port()
            args = [
                binary, "tunnel", "--config", str(config), "--no-autoupdate",
                "--metrics", f"127.0.0.1:{self.metrics_port}", "--protocol", "quic", "run",
            ]
            log_path = self.work_dir() / "cloudflared.log"
            log = open(log_path, "ab")
            try:
                self.proc = self.popen(args, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL)
            except Exception:
                log.close()
                self._wipe_files()
                raise
            self.started_at = time.time()
            threading.Thread(target=self._drain, args=(self.proc, log), name="lumi-cloudflared-log", daemon=True).start()

    def stop_locked(self) -> None:
        proc = self.proc
        self.proc = None
        if proc is not None and proc.poll() is None:
            try:
                proc.terminate()
            except Exception:
                pass
            try:
                proc.wait(timeout=5)
            except Exception:
                try:
                    proc.kill()
                except Exception:
                    pass
        self._wipe_files()

    def stop(self) -> None:
        with self._lock:
            self.stop_locked()

    def healthy(self) -> bool:
        proc = self.proc
        if proc is None or proc.poll() is not None:
            return False
        if time.time() - self.started_at < 3:
            return True
        return self._ready()

    def _ready(self) -> bool:
        try:
            return self.probe(f"http://127.0.0.1:{int(self.metrics_port)}/ready") == 200
        except Exception:
            return False

    def ensure(self, hostname: str) -> str:
        """Start or restart. Returns running, restarted, or stopped."""
        if not hostname or not self.secrets.credentials().get("TunnelSecret"):
            return "stopped"
        proc = self.proc
        alive = proc is not None and proc.poll() is None
        if alive and time.time() - self.started_at < 8:
            return "running" if self._ready() else "starting"
        if alive and self._ready():
            return "running"
        self.restarts += 1 if self.started_at else 0
        self.start(hostname)
        return "restarted" if self.restarts else "started"

    def _wipe_files(self) -> None:
        folder = self.runtime / "cloudflared"
        for name in ("credentials.json", "config.yml"):
            path = folder / name
            try:
                if path.is_file():
                    path.write_bytes(b"\0" * path.stat().st_size)
            except OSError:
                pass
            path.unlink(missing_ok=True)

    def _drain(self, proc, log) -> None:
        try:
            stream = proc.stdout
            if stream is None:
                return
            for line in iter(stream.readline, b""):
                text = line.decode("utf-8", "replace") if isinstance(line, bytes) else str(line)
                log.write(self.secrets.scrub(text).encode("utf-8", "replace"))
        except Exception:
            pass
        finally:
            try:
                log.close()
            except Exception:
                pass


def _probe_ready(url: str) -> int:
    if not url.startswith("http://127.0.0.1:"):
        raise TunnelError("The tunnel health check stays on this Mac.")
    with urllib.request.urlopen(url, timeout=3) as response:
        return int(response.status)


def _yaml_safe(value: str) -> str:
    if any(ch in value for ch in "\n\r:#\"'\\") or not value:
        raise TunnelError("The tunnel settings have a character cloudflared can't store.")
    return value


def default_runner(args, *, env, cwd, timeout, on_line=None):
    return _run(args, env=env, cwd=cwd, timeout=timeout, on_line=on_line)
