"""Connect a named tunnel: login, create, DNS route, then keep it up with the backend."""
from __future__ import annotations

import json
import os
import re
import shutil
import tempfile
import threading
import time
from pathlib import Path

from .access import AccessChecker, AccessConfig, AccessError, is_live_control, normalize_team, request_is_remote
from .secrets import RemoteSecrets
from .tunnel import NamedTunnel, TunnelError, default_runner, find_cloudflared

HOSTNAME = re.compile(r"^(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$")
EMAIL = re.compile(r"^[^@\s]+@[^@\s]+\.[^@\s]+$")
AUD = re.compile(r"^[A-Za-z0-9._-]{16,200}$")
TUNNEL_ID = re.compile(r"with id ([0-9a-fA-F-]{36})")
TUNNEL_NAME = "lumi"


class RemoteError(RuntimeError):
    pass


def normalize_hostname(hostname: str) -> str:
    host = (hostname or "").strip().lower().rstrip(".")
    if host.startswith("https://"):
        host = host[len("https://"):].split("/", 1)[0]
    if host.startswith("http://") or not HOSTNAME.match(host) or host.endswith(".trycloudflare.com") or host.endswith(".local"):
        raise RemoteError("Pick a hostname on your domain, like lumi.example.com.")
    return host


def validate_public(hostname: str, team: str, aud: str, email: str) -> tuple[str, AccessConfig]:
    host = normalize_hostname(hostname)
    try:
        team_host = normalize_team(team)
    except AccessError as exc:
        raise RemoteError(str(exc)) from exc
    audience = (aud or "").strip()
    if not AUD.match(audience):
        raise RemoteError("Paste the Access application AUD (the audience tag).")
    who = (email or "").strip().lower()
    if not EMAIL.match(who):
        raise RemoteError("Enter the email Access allows. That should be grim's identity and nothing else.")
    return host, AccessConfig(team=team_host, aud=audience, email=who)


class RemoteService:
    def __init__(self, ctx, secrets: RemoteSecrets | None = None, runner=None, tunnel: NamedTunnel | None = None,
                 binary: str | None = None):
        self.ctx = ctx
        self.secrets = secrets if secrets is not None else RemoteSecrets()
        self.runner = runner or default_runner
        self.binary = binary
        self.access = AccessChecker()
        self.tunnel = tunnel or NamedTunnel(self.runtime, self.secrets, binary=binary, port=self._port())
        self.state = self._load()
        self.phase = ""
        self.detail = ""
        self.login_url = ""
        self._opened_logins: set[str] = set()
        self._lock = threading.Lock()
        self._worker: threading.Thread | None = None
        self._stop = threading.Event()
        self._started = False

    @property
    def runtime(self) -> Path:
        return self.ctx.paths.root.parent / "runtime"

    def _port(self) -> int:
        try:
            return int(os.environ.get("LUMIAI_BOUND_PORT") or 7860)
        except ValueError:
            return 7860

    def start(self) -> None:
        if self._started:
            return
        self._started = True
        threading.Thread(target=self._loop, name="lumi-cloudflared", daemon=True).start()

    def stop(self) -> None:
        self._stop.set()
        self.tunnel.stop()

    def _loop(self) -> None:
        while not self._stop.is_set():
            try:
                self._maintain()
            except Exception as exc:
                self.detail = self.secrets.scrub(str(exc))[:300] or "The tunnel stopped."
                self.phase = "error"
            self._stop.wait(15)

    def _maintain(self) -> None:
        host = self.state.get("hostname") or ""
        if not host or not self.secrets.credentials().get("TunnelSecret"):
            return
        if self.phase == "connecting":
            return
        outcome = self.tunnel.ensure(host)
        if outcome in ("running", "started", "starting"):
            if self.phase != "connecting":
                self.phase = "up"
                self.detail = ""
        elif outcome == "restarted":
            self.phase = "restarting"
            self.detail = "Reconnecting"

    def view(self) -> dict:
        host = self.state.get("hostname") or ""
        running = self.tunnel.healthy() if host else False
        phase = self.phase
        if running and phase not in ("connecting", "error"):
            label = "Connected"
        elif phase == "connecting":
            label = "Waiting for Cloudflare sign-in" if self.login_url or "sign-in" in self.detail.lower() else "Connecting"
        elif phase == "restarting":
            label = "Reconnecting"
        elif phase == "error" and self.detail:
            label = self.detail
        elif host and self.secrets.credentials().get("TunnelID"):
            label = "Reconnecting" if not running else "Connected"
        else:
            label = "Not connected"
        return {
            "hostname": host,
            "team": self.state.get("team") or "",
            "aud": self.state.get("aud") or "",
            "email": self.state.get("email") or "",
            "url": f"https://{host}" if host and label == "Connected" else "",
            "status": label,
            "login_url": "",
            "private_window": bool(self.login_url) and phase == "connecting",
            "running": running,
            "tunnel_id": self.state.get("tunnel_id") or "",
        }

    def authorize(self, request):
        from fastapi.responses import JSONResponse

        host = request.client.host if request.client else ""
        if not request_is_remote(host, request.headers):
            return None
        if is_live_control(request.method, request.url.path):
            # Still require Access first so a stranger doesn't get a different answer than any other route.
            try:
                self._verify_request(request)
            except AccessError:
                return JSONResponse({"detail": "Cloudflare Access required"}, status_code=401)
            return JSONResponse({"detail": "Live start and stop stay on this Mac."}, status_code=403)
        try:
            self._verify_request(request)
        except AccessError:
            return JSONResponse({"detail": "Cloudflare Access required"}, status_code=401)
        return None

    def _verify_request(self, request) -> dict:
        token = request.headers.get("cf-access-jwt-assertion") or ""
        config = AccessConfig(
            team=self.state.get("team") or "",
            aud=self.state.get("aud") or "",
            email=self.state.get("email") or "",
        )
        certs = getattr(self, "_test_certs", None)
        return self.access.verify(token, config, certs=certs)

    def begin_connect(self, hostname: str, team: str, aud: str, email: str) -> dict:
        host, config = validate_public(hostname, team, aud, email)
        with self._lock:
            worker = self._worker
            if worker is not None and worker.is_alive():
                return {"started": True, "status": self.view()["status"]}
            self.state.update({"hostname": host, "team": config.team, "aud": config.aud, "email": config.email})
            self._save()
            self.phase = "connecting"
            self.detail = "Waiting for Cloudflare sign-in"
            self.login_url = ""
            self._worker = threading.Thread(target=self._connect_guard, args=(host, config), name="lumi-cf-connect", daemon=True)
            self._worker.start()
        return {"started": True, "status": "Waiting for Cloudflare sign-in"}

    def finish_connect(self, timeout: float = 20) -> None:
        worker = self._worker
        if worker is not None:
            worker.join(timeout)
            if worker.is_alive():
                raise TimeoutError("connect did not finish")

    def _connect_guard(self, host: str, config: AccessConfig) -> None:
        try:
            self.connect(host, config)
            self.phase = "up"
            self.detail = ""
            self.login_url = ""
        except Exception as exc:
            self.phase = "error"
            self.detail = self.secrets.scrub(str(exc))[:300] or "Couldn't connect the tunnel."
            self.login_url = ""

    def connect(self, host: str, config: AccessConfig) -> None:
        self._opened_logins = set()
        self._require_binary()
        home = self._workspace()
        try:
            code, out = self._cloudflared(["tunnel", "login"], home, timeout=180, private_login=True)
            url = _login_url(out)
            if url:
                self._open_private(url)
            self._harvest(home)
            if code != 0 and not self.secrets.cert():
                raise RemoteError("Cloudflare sign-in didn't finish. Try Connect Cloudflare again.")
        finally:
            shutil.rmtree(home, ignore_errors=True)
        if not self.secrets.cert():
            raise RemoteError("Cloudflare sign-in didn't finish. Try Connect Cloudflare again.")
        home = self._workspace()
        try:
            code, out = self._cloudflared(["tunnel", "create", TUNNEL_NAME], home, timeout=60)
            self._harvest(home)
            if code != 0 and "already exists" not in out.lower() and not self.secrets.credentials().get("TunnelID"):
                raise RemoteError(self.secrets.scrub(out)[:200] or "Couldn't create the tunnel.")
            found = TUNNEL_ID.search(out or "")
            if found:
                self.state["tunnel_id"] = found.group(1)
        finally:
            shutil.rmtree(home, ignore_errors=True)
        if not self.secrets.credentials().get("TunnelSecret"):
            raise RemoteError("Cloudflare did not return tunnel credentials.")
        self.state["tunnel_id"] = self.secrets.credentials().get("TunnelID") or self.state.get("tunnel_id") or ""
        home = self._workspace()
        try:
            code, out = self._cloudflared(
                ["tunnel", "route", "dns", "--overwrite-dns", TUNNEL_NAME, normalize_hostname(host)],
                home, timeout=60,
            )
            self._harvest(home)
            if code != 0:
                raise RemoteError(self.secrets.scrub(out)[:200] or "Couldn't add the DNS route.")
        finally:
            shutil.rmtree(home, ignore_errors=True)
        self.state["hostname"] = normalize_hostname(host)
        self.state["team"] = config.team
        self.state["aud"] = config.aud
        self.state["email"] = config.email
        self._save()
        self.tunnel.port = self._port()
        self.tunnel.ensure(self.state["hostname"])

    def _require_binary(self) -> None:
        if self.runner is not default_runner:
            return
        find_cloudflared(self.binary)

    def _cloudflared(self, args: list[str], home: Path, *, timeout: float, private_login: bool = False) -> tuple[int, str]:
        binary = self.binary or "cloudflared"
        if self.runner is default_runner:
            binary = find_cloudflared(self.binary)
        full = [binary, *args]
        if any(part in ("--url", "trycloudflare") or "trycloudflare" in part for part in full):
            raise RemoteError("Quick tunnels are not used.")
        env = os.environ.copy()
        env["HOME"] = str(home)
        env.pop("TUNNEL_TOKEN", None)
        if private_login:
            from ..private_browser import hide_system_open
            env["PATH"] = hide_system_open(home / "bin") + os.pathsep + env.get("PATH", "")
        def note(line: str) -> None:
            url = _login_url(self.secrets.scrub(line))
            if url and private_login:
                self._open_private(url)

        code, out = self.runner(full, env=env, cwd=home, timeout=timeout, on_line=note)
        return code, self.secrets.scrub(out)

    def _workspace(self) -> Path:
        home = Path(tempfile.mkdtemp(prefix="lumi-cf-"))
        os.chmod(home, 0o700)
        folder = home / ".cloudflared"
        folder.mkdir()
        os.chmod(folder, 0o700)
        cert = self.secrets.cert()
        if cert:
            path = folder / "cert.pem"
            path.write_text(cert, encoding="utf-8")
            os.chmod(path, 0o600)
        return home

    def _harvest(self, home: Path) -> None:
        folder = home / ".cloudflared"
        cert = folder / "cert.pem"
        if cert.is_file():
            self.secrets.set_cert(cert.read_text(encoding="utf-8"))
        for path in folder.glob("*.json"):
            text = path.read_text(encoding="utf-8")
            if "TunnelSecret" in text:
                saved = self.secrets.set_credentials(text)
                self.state["tunnel_id"] = saved["TunnelID"]

    def _load(self) -> dict:
        path = self.runtime / "remote-access.json"
        state = {"hostname": "", "team": "", "aud": "", "email": "", "tunnel_id": ""}
        if path.is_file():
            try:
                data = json.loads(path.read_text(encoding="utf-8"))
            except (OSError, ValueError):
                data = {}
            for key in state:
                if key in data and isinstance(data[key], str):
                    state[key] = data[key]
        return state

    def _save(self) -> None:
        self.runtime.mkdir(parents=True, exist_ok=True)
        payload = {key: self.state.get(key) or "" for key in ("hostname", "team", "aud", "email", "tunnel_id")}
        raw = json.dumps(payload, indent=2)
        raw = self.secrets.scrub(raw)
        path = self.runtime / "remote-access.json"
        tmp = path.with_suffix(".tmp")
        tmp.write_text(raw, encoding="utf-8")
        os.chmod(tmp, 0o600)
        tmp.replace(path)


    def _open_private(self, url: str) -> None:
        if not url or url in self._opened_logins:
            return
        self._opened_logins.add(url)
        self.login_url = url
        self.detail = "Waiting for Cloudflare sign-in"
        from ..private_browser import open_login
        try:
            open_login(url)
        except Exception:
            return


def _login_url(output: str) -> str:
    for token in (output or "").replace("\n", " ").split():
        if token.startswith("https://dash.cloudflare.com/") or token.startswith("https://login.cloudflareaccess.com/"):
            return token.rstrip(").,")
    return ""
