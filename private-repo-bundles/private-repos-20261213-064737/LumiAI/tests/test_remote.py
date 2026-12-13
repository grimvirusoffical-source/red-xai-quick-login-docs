"""Cloudflare Access JWT checks, and refusal of anything that is not on this Mac."""
import datetime
import io
import json
import os
import sys
import time
from pathlib import Path

from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from cryptography.x509.oid import NameOID
from fastapi.testclient import TestClient

from toxicai.remote.access import certs_url, normalize_team, sign_test_jwt
from toxicai.remote.secrets import RemoteSecrets
from toxicai.remote.tunnel import NamedTunnel, TunnelError, _run
from toxicai.server import bind_host, create_app

TEAM = "grimsteam.cloudflareaccess.com"
AUD = "a1b2c3d4e5f67890abcd1234"
EMAIL = "grim@example.com"
SECRET = "tunnel-secret-value-not-real"
TUNNEL_ID = "11111111-1111-1111-1111-111111111111"
CERT_PEM = "-----BEGIN CERTIFICATE-----\nMIIBTEST\n-----END CERTIFICATE-----\n"


class MemoryKeyring:
    def __init__(self):
        self.store = {}

    def set_password(self, service, user, password):
        self.store[(service, user)] = password

    def get_password(self, service, user):
        return self.store.get((service, user))

    def delete_password(self, service, user):
        self.store.pop((service, user), None)


def make_key():
    key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
    name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, "cloudflare-access")])
    now = datetime.datetime.now(datetime.timezone.utc).replace(tzinfo=None)
    cert = (
        x509.CertificateBuilder()
        .subject_name(name)
        .issuer_name(name)
        .public_key(key.public_key())
        .serial_number(x509.random_serial_number())
        .not_valid_before(now - datetime.timedelta(days=1))
        .not_valid_after(now + datetime.timedelta(days=2))
        .sign(key, hashes.SHA256())
    )
    pem = cert.public_bytes(serialization.Encoding.PEM).decode()
    return key, {"public_certs": [{"kid": "test-kid", "cert": pem}], "keys": []}


def token(key, **overrides):
    now = int(time.time())
    fields = dict(kid="test-kid", aud=AUD, iss="https://" + TEAM, email=EMAIL, exp=now + 600)
    fields.update(overrides)
    return sign_test_jwt(key, **fields)


def configured(ctx, key, certs):
    ctx.remote_certs = certs
    app_client = TestClient(create_app(ctx), client=("testclient", 5000))
    service = app_client.app.state.remote
    service.state.update({"team": TEAM, "aud": AUD, "email": EMAIL, "hostname": "lumi.example.com"})
    return app_client, service


def test_bind_host_never_opens_the_lan():
    assert bind_host(None, lan_access=True) == "127.0.0.1"
    assert bind_host("0.0.0.0", lan_access=True) == "127.0.0.1"
    assert bind_host("192.168.1.20", lan_access=False) == "127.0.0.1"
    assert bind_host("::1") == "::1"


def test_team_name_is_only_the_access_host():
    assert normalize_team("https://Grimsteam.cloudflareaccess.com/cdn-cgi/access/certs") == TEAM
    assert certs_url(TEAM) == "https://" + TEAM + "/cdn-cgi/access/certs"
    for bad in ("evil.com", "https://evil.com", "team.cloudflareaccess.com.evil.com", "a.b.cloudflareaccess.com"):
        try:
            normalize_team(bad)
            raise AssertionError(bad)
        except Exception as exc:
            assert "cloudflareaccess.com" in str(exc)


def test_jwt_accepts_grim_and_rejects_everyone_else(ctx):
    key, certs = make_key()
    local, _service = configured(ctx, key, certs)
    assert local.get("/api/health").status_code == 200
    assert local.get("/api/system").status_code == 200

    remote = TestClient(create_app(ctx), client=("203.0.113.9", 5000))
    remote.app.state.remote.state.update({"team": TEAM, "aud": AUD, "email": EMAIL})
    remote.app.state.remote._test_certs = certs
    assert remote.get("/api/health").status_code == 401
    assert remote.get("/api/system", headers={"X-Lumi-Token": ctx.settings.access_token}).status_code == 401
    good = {"Cf-Access-Jwt-Assertion": token(key)}
    assert remote.get("/api/health", headers=good).status_code == 200
    body = remote.get("/api/system", headers=good)
    assert body.status_code == 200 and "hardware" in body.json()
    assert SECRET not in body.text and "Cf-Access" not in body.text

    loopback = TestClient(create_app(ctx), client=("127.0.0.1", 5000))
    loopback.app.state.remote.state.update({"team": TEAM, "aud": AUD, "email": EMAIL})
    loopback.app.state.remote._test_certs = certs
    assert loopback.get("/api/health", headers={"CF-Connecting-IP": "203.0.113.9"}).status_code == 401
    assert loopback.get("/api/health", headers={"CF-Ray": "abc", "Cf-Access-Jwt-Assertion": token(key)}).status_code == 200

    def denied(header_token):
        response = remote.get("/api/system", headers={"Cf-Access-Jwt-Assertion": header_token})
        assert response.status_code == 401
        assert "required" in response.text.lower()
        assert header_token[:20] not in response.text

    denied(token(key, aud="bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))
    denied(token(key, email="other@example.com"))
    denied(token(key, exp=int(time.time()) - 300))
    denied(token(key, iss="https://other.cloudflareaccess.com"))
    denied(token(key)[:-4] + ("A" if token(key)[-4] != "A" else "B"))
    denied("not-a-jwt")
    none_token = sign_test_jwt(key, kid="test-kid", aud=AUD, iss="https://" + TEAM, email=EMAIL, exp=int(time.time()) + 60, alg="none")
    denied(none_token)


def test_remote_cannot_start_or_stop_live_or_update(ctx):
    key, certs = make_key()
    remote = TestClient(create_app(ctx), client=("203.0.113.10", 5000))
    remote.app.state.remote.state.update({"team": TEAM, "aud": AUD, "email": EMAIL, "hostname": "lumi.example.com"})
    remote.app.state.remote._test_certs = certs
    headers = {"Cf-Access-Jwt-Assertion": token(key)}
    for path in ("/api/vtuber/live/start", "/api/vtuber/live/stop", "/api/vtuber/live/emergency"):
        response = remote.post(path, headers=headers, json={})
        assert response.status_code == 403
        assert "stay on this Mac" in response.text
    updates = remote.post("/api/updates/check", headers=headers)
    assert updates.status_code == 403
    from toxicai.remote.access import is_live_control, request_is_remote
    assert is_live_control("POST", "/api/vtuber/live/start")
    assert not request_is_remote("127.0.0.1", {})


def test_connect_stores_credentials_in_the_keychain_only(ctx):
    calls = []
    shims = []

    def runner(args, *, env, cwd, timeout, on_line=None):
        calls.append(list(args))
        if args[1:3] == ["tunnel", "login"]:
            first = env["PATH"].split(":")[0]
            shims.append((Path(first) / "open").read_text())
        folder = Path(env["HOME"]) / ".cloudflared"
        folder.mkdir(parents=True, exist_ok=True)
        if args[1:3] == ["tunnel", "login"]:
            (folder / "cert.pem").write_text(CERT_PEM)
            return 0, "Open https://dash.cloudflare.com/argotunnel?aud=1 to log in"
        if args[1:3] == ["tunnel", "create"]:
            (folder / (TUNNEL_ID + ".json")).write_text(json.dumps({
                "AccountTag": "acct", "TunnelSecret": SECRET, "TunnelID": TUNNEL_ID,
            }))
            return 0, "Created tunnel lumi with id " + TUNNEL_ID
        if args[1:4] == ["tunnel", "route", "dns"]:
            assert "lumi.example.com" in args
            assert "--url" not in args
            return 0, "routed"
        raise AssertionError(args)

    class Proc:
        def __init__(self):
            self.returncode = None
            self.stdout = io.BytesIO(b"registered\n")

        def poll(self):
            return self.returncode

        def terminate(self):
            self.returncode = 0

        def kill(self):
            self.returncode = -9

        def wait(self, timeout=None):
            self.returncode = 0
            return 0

    spawned = []

    def popen(args, **kwargs):
        spawned.append(list(args))
        return Proc()

    secrets = RemoteSecrets(MemoryKeyring())
    tunnel = NamedTunnel(ctx.paths.root.parent / "runtime", secrets, binary="/bin/echo", popen=popen, probe=lambda url: 200)
    ctx.remote_secrets = secrets
    ctx.remote_runner = runner
    ctx.remote_tunnel = tunnel
    ctx.remote_binary = "/bin/echo"
    client = TestClient(create_app(ctx), client=("testclient", 5000))
    started = client.post("/api/remote/connect", json={
        "hostname": "lumi.example.com",
        "team": "https://grimsteam.cloudflareaccess.com",
        "aud": AUD,
        "email": "Grim@Example.com",
    })
    assert started.status_code == 200
    client.app.state.remote.finish_connect()
    view = client.get("/api/remote").json()
    assert view["status"] == "Connected"
    assert view["url"] == "https://lumi.example.com"
    assert view["email"] == EMAIL
    assert SECRET not in json.dumps(view)
    assert CERT_PEM not in json.dumps(view)
    state = (ctx.paths.root.parent / "runtime" / "remote-access.json").read_text()
    assert SECRET not in state and "BEGIN CERTIFICATE" not in state
    assert secrets.credentials()["TunnelSecret"] == SECRET
    assert secrets.cert() == CERT_PEM
    joined = " ".join(" ".join(c) for c in calls)
    assert shims and "exit 0" in shims[0] and "/usr/bin/open" not in shims[0]
    assert view["login_url"] == ""
    assert "tunnel login" in joined and "tunnel create" in joined and "route dns" in joined
    assert "--url" not in joined and "trycloudflare" not in joined
    run = " ".join(spawned[-1])
    assert "tunnel" in run and "run" in run and "--protocol" in run and "quic" in run
    assert "--url" not in run and "trycloudflare" not in run
    creds = ctx.paths.root.parent / "runtime" / "cloudflared" / "credentials.json"
    config = ctx.paths.root.parent / "runtime" / "cloudflared" / "config.yml"
    assert creds.is_file() and oct(creds.stat().st_mode & 0o777) == "0o600"
    assert SECRET not in config.read_text()
    assert "http://127.0.0.1:" in config.read_text()
    client.app.state.remote.stop()
    assert not creds.exists() and not config.exists()
    remote = TestClient(create_app(ctx), client=("203.0.113.4", 5000))
    assert remote.post("/api/remote/connect", json={"hostname": "lumi.example.com", "team": TEAM, "aud": AUD, "email": EMAIL}).status_code == 401
    bad = client.post("/api/remote/connect", json={"hostname": "x.trycloudflare.com", "team": TEAM, "aud": AUD, "email": EMAIL})
    assert bad.status_code == 400


def test_tunnel_restarts_when_health_fails(ctx):
    secrets = RemoteSecrets(MemoryKeyring())
    secrets.set_credentials(json.dumps({"AccountTag": "acct", "TunnelSecret": SECRET, "TunnelID": TUNNEL_ID}))
    spawned = []

    class Proc:
        def __init__(self):
            self.returncode = None
            self.stdout = io.BytesIO(b"")

        def poll(self):
            return self.returncode

        def terminate(self):
            self.returncode = 0

        def kill(self):
            self.returncode = -9

        def wait(self, timeout=None):
            self.returncode = 0
            return 0

    def popen(args, **kwargs):
        spawned.append(list(args))
        return Proc()

    probe = {"code": 200}

    def health(url):
        assert url.startswith("http://127.0.0.1:")
        return probe["code"]

    tunnel = NamedTunnel(ctx.paths.root.parent / "runtime", secrets, binary="/bin/echo", popen=popen, probe=health)
    assert tunnel.ensure("lumi.example.com") == "started"
    tunnel.started_at = time.time() - 30
    probe["code"] = 500
    assert tunnel.ensure("lumi.example.com") == "restarted"
    assert len(spawned) == 2
    tunnel.proc.returncode = 1
    assert tunnel.ensure("lumi.example.com") == "restarted"
    assert len(spawned) == 3
    assert all("--url" not in " ".join(args) and "trycloudflare" not in " ".join(args) for args in spawned)


def test_login_reports_the_url_and_still_times_out(tmp_path):
    seen = []
    script = "import time\nprint('https://dash.cloudflare.com/argotunnel', flush=True)\ntime.sleep(30)\n"
    started = time.time()
    try:
        _run([sys.executable, "-c", script], env=os.environ.copy(), cwd=tmp_path, timeout=0.6, on_line=seen.append)
    except TunnelError as exc:
        assert "too long" in str(exc)
    else:
        raise AssertionError("a hung login has to be stopped")
    assert time.time() - started < 4
    assert any("https://dash.cloudflare.com/argotunnel" in line for line in seen)


def test_runner_returns_when_the_command_exits(tmp_path):
    code, out = _run(["/bin/echo", "ok"], env=os.environ.copy(), cwd=tmp_path, timeout=5)
    assert code == 0
    assert "ok" in out
