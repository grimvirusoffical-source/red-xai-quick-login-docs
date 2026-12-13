"""One-click public URL for Twilio webhooks.

cloudflared quick tunnel (auto-downloaded to ~/LumiAI/runtime/bin) -> a tiny local gate -> the backend.
The gate only forwards the Twilio webhook routes (twiml/turn/status/audio/inbound/ping); everything else on the
public URL is a 404, so the tunnel never exposes the app's API. Those routes are already token + Twilio-signature
checked by calls.py. Fallback: ngrok, if an ngrok authtoken is saved in the Keychain (service "ngrok").
A supervisor restarts the tunnel if it drops or stops answering from the internet (new URL -> settings + Twilio
number SMS webhook updated again). The voice webhook is only touched when it's empty or already ours, so a call
forward set up in the Twilio console survives.
"""
from __future__ import annotations

import http.client
import http.server
import os
import platform
import re
import shutil
import socketserver
import subprocess
import tarfile
import threading
import time
from pathlib import Path

ALLOWED = re.compile(r"^/api/vtuber/calls/(twiml|turn|status|audio|inbound|sms|ping)(/[A-Za-z0-9_\-/]*)?(\?.*)?$")
REGISTERED = re.compile(r"Registered tunnel connection|Connection [0-9a-f-]+ registered", re.I)
CF_URL = re.compile(r"https://[a-z0-9-]+\.trycloudflare\.com")
NG_URL = re.compile(r'"url":"(https://[^"]+)"')
CF_RELEASE = "https://github.com/cloudflare/cloudflared/releases/latest/download/"


def cf_asset() -> str:
    sysname, arch = platform.system().lower(), platform.machine().lower()
    a = "arm64" if arch in ("arm64", "aarch64") else "amd64"
    if sysname == "darwin":
        return f"cloudflared-darwin-{a}.tgz"
    if sysname == "windows":
        return f"cloudflared-windows-{a}.exe"
    return f"cloudflared-linux-{a}"


class _Gate(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True


def make_gate(backend_port: int, calls=None) -> _Gate:
    class H(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def _fwd(self):
            if (calls is not None and self.command == "GET" and "websocket" in (self.headers.get("Upgrade") or "").lower()
                    and self.path.startswith("/api/vtuber/calls/media/")):
                from .media_call import serve_media_ws        # Twilio Media Streams (real-time calls)
                return serve_media_ws(self, calls)
            if not ALLOWED.match(self.path) or self.command not in ("GET", "POST", "HEAD"):
                self.send_response(404); self.send_header("Content-Length", "0"); self.end_headers()
                return
            n = int(self.headers.get("Content-Length") or 0)
            body = self.rfile.read(n) if n else None
            hdr = {k: v for k, v in self.headers.items() if k.lower() in
                   ("content-type", "x-twilio-signature", "user-agent", "accept", "i-twilio-idempotency-token")}
            hdr["X-Lumi-Public"] = "1"
            try:
                c = http.client.HTTPConnection("127.0.0.1", backend_port, timeout=60)
                c.request(self.command, self.path, body=body, headers=hdr)
                r = c.getresponse()
                data = r.read()
                self.send_response(r.status)
                for k in ("Content-Type", "Cache-Control"):
                    if r.getheader(k):
                        self.send_header(k, r.getheader(k))
                self.send_header("Content-Length", str(len(data))); self.end_headers()
                if self.command != "HEAD":
                    self.wfile.write(data)
            except Exception:
                self.send_response(502); self.send_header("Content-Length", "0"); self.end_headers()
        do_GET = do_POST = do_HEAD = _fwd
        def do_PUT(self): self.command = "PUT"; self._fwd()
        do_DELETE = do_PATCH = do_OPTIONS = do_PUT

    return _Gate(("127.0.0.1", 0), H)


class Tunnel:
    def __init__(self, calls, bin_dir: Path, backend_port: int | None = None, http=None, popen=None):
        self.calls = calls
        self.bin_dir = Path(bin_dir); self.bin_dir.mkdir(parents=True, exist_ok=True)
        self.port = backend_port or int(os.environ.get("LUMIAI_BOUND_PORT") or 7860)
        self.http, self.popen = http, popen or subprocess.Popen
        self.proc = None; self.gate = None; self.url = ""; self.kind = ""
        self.state = {"status": "off", "url": "", "error": "", "restarts": 0, "webhook": ""}
        self._stop = threading.Event(); self._sup = None; self.step = lambda t, p=None: None
        self._start_lock = threading.Lock(); self._fails = 0

    def _req(self):
        if self.http is None:
            import requests
            self.http = requests
        return self.http

    # ---- binaries
    def cloudflared(self) -> str:
        for c in (shutil.which("cloudflared"), str(self.bin_dir / "cloudflared"), "/opt/homebrew/bin/cloudflared"):
            if c and Path(c).exists():
                return c
        asset = cf_asset()
        self.step("Downloading cloudflared (one time)", 15)
        r = self._req().get(CF_RELEASE + asset, stream=True, timeout=300, allow_redirects=True)
        if getattr(r, "status_code", 200) != 200:
            raise RuntimeError(f"couldn't download cloudflared ({getattr(r, 'status_code', '?')})")
        tmp = self.bin_dir / (asset + ".part")
        with open(tmp, "wb") as f:
            for c in r.iter_content(1 << 20):
                f.write(c)
        dest = self.bin_dir / "cloudflared"
        if asset.endswith(".tgz"):
            with tarfile.open(tmp) as t:
                m = next(x for x in t.getmembers() if x.name.endswith("cloudflared"))
                with t.extractfile(m) as src, open(dest, "wb") as out:
                    shutil.copyfileobj(src, out)
            tmp.unlink()
        else:
            tmp.replace(dest)
        dest.chmod(0o755)
        if platform.system() == "Darwin":
            subprocess.run(["xattr", "-d", "com.apple.quarantine", str(dest)], capture_output=True)
        return str(dest)

    def _ngrok_token(self) -> str:
        try:
            return self.calls.secrets.get("ngrok", "authtoken") or ""
        except Exception:
            return ""

    # ---- lifecycle
    def _spawn(self) -> str:
        if self.gate is None:
            self.gate = make_gate(self.port, self.calls)
            threading.Thread(target=self.gate.serve_forever, daemon=True, name="tunnel-gate").start()
        gport = self.gate.server_address[1]
        err = ""
        try:
            exe = self.cloudflared()
            self.step("Starting the Cloudflare tunnel", 35)
            self.proc = self.popen([exe, "tunnel", "--no-autoupdate", "--url", f"http://127.0.0.1:{gport}"],
                                   stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
            self.kind = "cloudflared"
            url = self._read_url(CF_URL)
            if url:
                return url
            err = "cloudflared started but never printed a URL"
        except Exception as e:
            err = f"cloudflared: {str(e)[:150]}"
        self._kill()
        tok, ng = self._ngrok_token(), shutil.which("ngrok") or str(self.bin_dir / "ngrok")
        if tok and Path(ng).exists():
            self.step("Cloudflare failed - trying ngrok", 40)
            self.proc = self.popen([ng, "http", str(gport), "--authtoken", tok, "--log", "stdout", "--log-format", "json"],
                                   stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
            self.kind = "ngrok"
            url = self._read_url(NG_URL, group=1)
            if url:
                return url
            self._kill()
            err += "; ngrok gave no URL"
        raise RuntimeError(err or "no tunnel available")

    def _read_url(self, rx, group=0, limit=40.0) -> str:
        end = time.time() + limit
        out = self.proc.stdout
        while time.time() < end:
            line = out.readline()
            if not line:
                if self.proc.poll() is not None:
                    return ""
                continue
            txt = line.decode("utf-8", "replace") if isinstance(line, bytes) else line
            m = rx.search(txt)
            if m:
                url = m.group(group)
                if self.kind == "cloudflared":          # the URL prints before the edge connection is ready
                    end2 = time.time() + 25
                    while time.time() < end2:
                        l2 = out.readline()
                        if not l2:
                            if self.proc.poll() is not None:
                                return ""
                            continue
                        if REGISTERED.search(l2.decode("utf-8", "replace") if isinstance(l2, bytes) else l2):
                            break
                threading.Thread(target=lambda: [None for _ in iter(out.readline, b"")], daemon=True).start()
                return url
        return ""

    def _probe(self, url: str) -> int:
        """HTTP status of url from the internet side. Falls back to curl over DNS-over-HTTPS when this Mac's DNS
        hasn't seen the brand-new tunnel hostname yet (or cached a 'not found' for it)."""
        try:
            return self._req().get(url, timeout=10).status_code
        except Exception as e:
            err = e
        curl = shutil.which("curl")
        if curl and (self.http is None or getattr(self.http, "__name__", "") == "requests"):
            try:
                r = subprocess.run([curl, "-s", "-m", "10", "-o", "/dev/null", "-w", "%{http_code}", "--doh-url",
                                    "https://1.1.1.1/dns-query", url], capture_output=True, text=True, timeout=15)
                code = int((r.stdout or "0").strip() or 0)
                if code:
                    return code
            except Exception:
                pass
        raise err

    def _health(self, url: str, limit=90.0) -> None:
        end = time.time() + limit
        last = ""
        while time.time() < end:
            try:
                code = self._probe(url + "/api/vtuber/calls/ping")
                if code == 200:
                    if self._probe(url + "/api/vtuber/calls") == 200:          # must NOT be reachable
                        raise RuntimeError("the public URL exposes the app API - stopped for safety")
                    return
                last = f"HTTP {code}"
            except RuntimeError:
                raise
            except Exception as e:
                last = str(e)[:100]
            time.sleep(3)
        raise RuntimeError(f"public URL never answered ({last})")

    def _webhook(self, url: str) -> str:
        c = self.calls
        sid, frm = c._get("account_sid"), c._get("from_number")
        if not (sid and frm and (c._get("auth_token") or c._get("api_key_sid"))):
            return "skipped (no Twilio credentials yet)"
        base = f"https://api.twilio.com/2010-04-01/Accounts/{sid}/IncomingPhoneNumbers"
        r = self._req().get(base + ".json", params={"PhoneNumber": frm}, auth=c._auth(), timeout=30)
        nums = (r.json() or {}).get("incoming_phone_numbers") or []
        if not nums:
            return "skipped (from-number not found on the account)"
        n = nums[0]
        data = {"SmsUrl": url + "/api/vtuber/calls/sms", "SmsMethod": "POST"}
        vu = n.get("voice_url") or ""
        if not vu or "trycloudflare.com" in vu or "ngrok" in vu or "/api/vtuber/calls/" in vu:
            data.update(VoiceUrl=url + "/api/vtuber/calls/inbound", VoiceMethod="POST")
        if n.get("sms_application_sid"):
            data["SmsApplicationSid"] = ""                  # an attached TwiML app would override SmsUrl
        r = self._req().post(f"{base}/{n['sid']}.json", auth=c._auth(), timeout=30, data=data)
        if getattr(r, "status_code", 200) >= 300:
            return f"failed (HTTP {r.status_code})"
        return "SMS webhook updated" + (" + voice" if "VoiceUrl" in data else " (voice forward left alone)")

    def _up(self) -> dict:
        url = self._spawn()
        self.step(f"Got {url} - checking it from the internet", 60)
        self._health(url)
        self.url = url
        self.calls.secrets.set("twilio", "public_url", url)
        self.step("Pointing your Twilio number's SMS webhook at it", 85)
        try:
            self.state["webhook"] = self._webhook(url)
        except Exception as e:
            self.state["webhook"] = f"failed: {str(e)[:120]}"
        self.state.update(status="up", url=url, error="", via=self.kind, since=time.time())
        return self.status()

    def start(self, step=None, keep: bool = True, attempts: int = 3) -> dict:
        """Bring the tunnel up (up to `attempts` fresh tunnels). keep=True: a supervisor keeps it alive afterwards,
        and keeps retrying in the background even if this first start failed."""
        if step:
            self.step = step
        with self._start_lock:
            if self.state["status"] == "up" and self.proc and self.proc.poll() is None:
                return self.status()
            self._stop.clear()
            self.state.update(status="starting", error="")
            err = None
            for i in range(max(1, attempts)):
                try:
                    out = self._up()
                    err = None
                    break
                except Exception as e:
                    err = e
                    self._kill()
                    if "exposes the app API" in str(e):
                        break
                    self.step(f"Tunnel attempt {i + 1} failed - trying a fresh one", 30)
            if keep and (self._sup is None or not self._sup.is_alive()):
                self._sup = threading.Thread(target=self._supervise, daemon=True, name="tunnel-sup")
                self._sup.start()
            if err is not None:
                self.state.update(status="failed", error=str(err)[:300])
                raise err
            return out

    def ensure(self) -> dict:
        """Non-blocking 'make sure it's up' (app start, Text me button)."""
        st = self.status()
        if (st["status"] == "up" and st["running"]) or st["status"] in ("starting", "restarting") or self._start_lock.locked():
            return st
        threading.Thread(target=lambda: self._safe_start(), daemon=True, name="tunnel-ensure").start()
        return {**self.status(), "status": "starting"}

    def _safe_start(self):
        try:
            self.start()
        except Exception:
            pass

    def _supervise(self):
        delay, last_check = 3, time.time()
        while not self._stop.is_set():
            time.sleep(3)
            if self._stop.is_set():
                return
            dead = self.proc is None or self.proc.poll() is not None
            if not dead and self.url and time.time() - last_check > 60:
                last_check = time.time()
                try:
                    ok = self._probe(self.url + "/api/vtuber/calls/ping") == 200
                except Exception:
                    ok = False
                self._fails = 0 if ok else self._fails + 1
                self.state["last_check"] = {"t": time.time(), "ok": ok}
                if self._fails >= 3:                      # alive locally but unreachable from the internet
                    self._fails = 0
                    self._kill(); dead = True
            if dead:
                if self._start_lock.locked():
                    continue
                self.state.update(status="restarting")
                self.state["restarts"] += 1
                try:
                    self.step = lambda t, p=None: None
                    with self._start_lock:
                        self._up()
                    delay, last_check = 3, time.time()
                except Exception as e:
                    self._kill()
                    self.state.update(status="failed", error=f"restart failed: {str(e)[:200]}")
                    self._stop.wait(delay); delay = min(120, delay * 2)

    def _kill(self):
        p, self.proc = self.proc, None
        if p:
            try:
                p.terminate(); p.wait(timeout=5)
            except Exception:
                try:
                    p.kill()
                except Exception:
                    pass

    def stop(self) -> dict:
        self._stop.set()
        self._kill()
        if self.gate:
            try:
                self.gate.shutdown(); self.gate.server_close()
            except Exception:
                pass
            self.gate = None
        self.state.update(status="off", url="")
        return self.status()

    def status(self) -> dict:
        alive = bool(self.proc and self.proc.poll() is None)
        return {**self.state, "running": alive}
