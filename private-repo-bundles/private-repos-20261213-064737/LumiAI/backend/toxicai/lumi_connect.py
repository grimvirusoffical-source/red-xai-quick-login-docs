"""Desktop-only Sign in with ChatGPT and text backup, using documented public APIs.

No login endpoint is exposed through FastAPI. Never log OAuth URLs, token responses,
provider bodies, or chat content. Network calls are made only by explicit app actions.
Access, refresh, and ID tokens live in the OS credential store. The on-disk account
list is non-secret registration metadata only.
"""
from __future__ import annotations

import base64
import hashlib
import hmac
import json
import math
import os
import platform
import secrets
import threading
import time
import uuid
from contextlib import contextmanager
from contextvars import ContextVar
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlencode, urlsplit

import httpx
import jwt
from cryptography.fernet import Fernet, InvalidToken
from filelock import FileLock, Timeout

from .cloudsync.secrets import SecretStore
from .config import default_home

ISSUER = "https://auth.openai.com"
AUTHORIZE = ISSUER + "/api/accounts/authorize"
TOKEN = ISSUER + "/api/accounts/oauth/token"
RESOURCE = "https://api.openai.com/v1"
DISCOVERY = ISSUER + "/.well-known/openid-configuration"
USAGE_URL = "https://chatgpt.com/settings/usage"
SCOPES = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
STORE_KEY = "token_lumi_connect_storage"  # Unlocks a pre-port encrypted session, if one exists.
TOKEN_FIELDS = ("access_token", "refresh_token", "id_token")
LOCK_PATH = None
META_PATH = None
_home = ContextVar("lumi_connect_home", default=None)
_lock = threading.RLock()
_sign_in_lock = threading.Lock()


class ConnectError(RuntimeError):
    """A fixed, safe-to-display error, never an upstream response or credential."""

    def __init__(self, message: str, *, reauth: bool = False):
        super().__init__(message)
        self.reauth = reauth


@contextmanager
def use_home(path):
    token = _home.set(Path(path))
    try:
        yield
    finally:
        _home.reset(token)


def home() -> Path:
    return Path(_home.get() or default_home())


def _connect_dir() -> Path:
    return home() / "lumi-connect"


def _directory() -> Path:
    root = _connect_dir()
    root.mkdir(parents=True, exist_ok=True)
    return root


def _meta_path() -> Path:
    return META_PATH or (_directory() / "accounts.json")


def _legacy_path() -> Path:
    return _connect_dir() / "session.enc"


def _lock_path() -> Path:
    return LOCK_PATH or _directory() / "session.lock"


def _token_key(account_id: str, field: str) -> str:
    return f"acct:{account_id}:{field}"


def _key_scope() -> str:
    return "lumi-connect-" + hashlib.sha256(str(home().resolve()).encode()).hexdigest()[:24]


def _secret_store():
    import keyring
    backend = keyring.get_keyring()
    prefixes = {"Darwin": ("keyring.backends.macOS",), "Windows": ("keyring.backends.Windows",),
                "Linux": ("keyring.backends.SecretService", "keyring.backends.kwallet")}
    if not any(type(backend).__module__.startswith(prefix) for prefix in prefixes.get(platform.system(), ())):
        raise ConnectError("Lumi Connect requires macOS Keychain, Windows Credential Manager, or Linux Secret Service/KWallet.")
    return SecretStore(backend=backend)


def get_secret(key: str) -> str:
    try:
        return _secret_store().get(_key_scope(), key) or ""
    except ConnectError:
        raise
    except Exception:
        raise ConnectError("Lumi Connect could not read the OS credential store.") from None


def set_secret(key: str, value: str) -> None:
    try:
        store = _secret_store()
        store.set(_key_scope(), key, value)
        if store.get(_key_scope(), key) != value:
            raise ConnectError("The OS credential store did not confirm the saved Lumi Connect key.")
    except ConnectError:
        raise
    except Exception:
        raise ConnectError("Lumi Connect could not save to the OS credential store.") from None


def delete_secret(key: str) -> None:
    try:
        _secret_store().delete(_key_scope(), key)
    except ConnectError:
        raise
    except Exception:
        raise ConnectError("Lumi Connect could not update the OS credential store.") from None


@contextmanager
def _locked():
    # Refresh rotation must also be serialized across separate Lumi processes.
    with _lock:
        try:
            with FileLock(str(_lock_path()), timeout=130):
                yield
        except Timeout:
            raise ConnectError("Lumi Connect is busy in another Lumi process. Try again shortly.") from None


def _empty_store() -> dict:
    return {"host_id": "", "active_account": "", "accounts": {}}


def _shred(path: Path) -> None:
    if not path.is_file():
        return
    try:
        size = path.stat().st_size
        fd = os.open(path, os.O_WRONLY)
        try:
            os.write(fd, b"\0" * size)
            os.fsync(fd)
        finally:
            os.close(fd)
    except OSError:
        pass
    try:
        path.unlink()
    except OSError:
        pass


def _write_json(path: Path, payload: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name(path.name + "." + uuid.uuid4().hex + ".tmp")
    body = (json.dumps(payload, indent=2) + "\n").encode()
    try:
        fd = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "wb") as stream:
            stream.write(body)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        temporary.unlink(missing_ok=True)


def _read_meta(path: Path) -> dict:
    try:
        data = json.loads(path.read_text("utf-8"))
    except (OSError, ValueError):
        raise ConnectError("Lumi Connect's account list could not be read. Nothing was changed.") from None
    if not isinstance(data, dict) or not isinstance(data.get("accounts"), dict):
        raise ConnectError("Lumi Connect's account list could not be read. Nothing was changed.")
    for record in data["accounts"].values():
        if not isinstance(record, dict) or any(field in record for field in TOKEN_FIELDS):
            raise ConnectError("Lumi Connect refused an account list that contained credentials. Nothing was changed.")
    return data


def _decode_legacy(path: Path) -> dict:
    """One-time read of a pre-port encrypted session. The file is removed after tokens move to the Keychain."""
    key = get_secret(STORE_KEY)
    if not key:
        raise ConnectError("An older Lumi Connect session is on disk, but its Keychain key is unavailable. Restore the Keychain. Nothing was changed.")
    try:
        data = json.loads(Fernet(key.encode()).decrypt(path.read_bytes()))
    except (InvalidToken, ValueError, OSError, TypeError):
        raise ConnectError("An older Lumi Connect session could not be unlocked. Nothing was changed.") from None
    if not isinstance(data, dict) or not isinstance(data.get("accounts"), dict):
        raise ConnectError("An older Lumi Connect session could not be read. Nothing was changed.")
    for record in data["accounts"].values():
        if not isinstance(record, dict):
            raise ConnectError("An older Lumi Connect session could not be read. Nothing was changed.")
    return data


def _attach_tokens(data: dict) -> dict:
    for ident, record in data["accounts"].items():
        for field in TOKEN_FIELDS:
            value = get_secret(_token_key(ident, field))
            if value:
                record[field] = value
    return data


def _load() -> dict:
    path = _meta_path()
    legacy = _legacy_path()
    if not path.exists():
        if legacy.is_file():
            _save(_decode_legacy(legacy))
        else:
            return _empty_store()
    data = _read_meta(path)
    if legacy.is_file() and legacy.resolve() != path.resolve():
        _shred(legacy)
    return _attach_tokens(data)


def _save(data: dict) -> None:
    accounts = data.get("accounts")
    if (not isinstance(accounts, dict) or not isinstance(data.get("host_id", ""), str)
            or not isinstance(data.get("active_account", ""), str)):
        raise ConnectError("Lumi Connect's account list could not be saved.")
    public_accounts = {}
    staged: list[tuple[str, str]] = []
    cleared: list[str] = []
    for ident, record in accounts.items():
        if not isinstance(ident, str) or not ident or not isinstance(record, dict):
            raise ConnectError("Lumi Connect's account list could not be saved.")
        public_accounts[ident] = {key: value for key, value in record.items() if key not in TOKEN_FIELDS}
        for field in TOKEN_FIELDS:
            value = record.get(field) or ""
            if not isinstance(value, str):
                raise ConnectError("Lumi Connect could not store the ChatGPT session.")
            key = _token_key(ident, field)
            if value:
                staged.append((key, value))
            else:
                cleared.append(key)
    public = {"host_id": data.get("host_id") or "", "active_account": data.get("active_account") or "",
              "accounts": public_accounts}
    encoded = json.dumps(public)
    for _, value in staged:
        if value in encoded:
            raise ConnectError("Lumi Connect refused to write credentials to a file.")
    for key, value in staged:
        set_secret(key, value)
    for key in cleared:
        delete_secret(key)
    _write_json(_meta_path(), public)
    legacy = _legacy_path()
    if legacy.is_file() and legacy.resolve() != _meta_path().resolve():
        _shred(legacy)


def _status(data: dict) -> dict:
    active = data.get("active_account", "")
    accounts = [
        {"id": identity, "label": record["label"], "connected": bool(record.get("access_token"))}
        for identity, record in data["accounts"].items()
    ]
    return {
        "active_account": active, "accounts": accounts,
        "connected": bool(data["accounts"].get(active, {}).get("access_token")),
    }


def status() -> dict:
    with _locked():
        return _status(_load())


def _reset_route() -> None:
    from .lumi_connect_settings import reset_route
    reset_route(home())


def select_account(account_id: str) -> dict:
    with _locked():
        data = _load()
        if account_id not in data["accounts"]:
            raise ConnectError("Choose a saved ChatGPT account.")
        if data.get("active_account") != account_id:
            _reset_route()
        data["active_account"] = account_id
        _save(data)
        return _status(data)


def _client() -> httpx.Client:
    return httpx.Client(timeout=httpx.Timeout(45, connect=10), follow_redirects=False, trust_env=False)


def _error(status_code: int = 0, code: str = "") -> ConnectError:
    if code in {"subscription_sharing_usage_limit_exceeded", "subscription_sharing_usage_unavailable"} or status_code == 429:
        return ConnectError("ChatGPT plan usage is unavailable or at its limit. Check Manage usage or try later. No paid API fallback was used.")
    if status_code in {401, 403} or code in {"invalid_grant", "access_denied"}:
        return ConnectError("ChatGPT access was declined, expired, or is unavailable for this account. Continue with ChatGPT again and check plan permission.", reauth=True)
    return ConnectError("Lumi Connect could not complete the OpenAI request. Check your connection and try again. No paid API fallback was used.")


def _check_response(response: httpx.Response) -> None:
    if not response.is_success:
        code = ""
        try:
            error = response.json().get("error", {})
            code = error.get("code", "") if isinstance(error, dict) else str(error)
        except (ValueError, AttributeError):
            pass
        raise _error(response.status_code, code)


def _json_request(method: str, url: str, **kwargs) -> dict:
    try:
        with _client() as client:
            response = client.request(method, url, **kwargs)
        _check_response(response)
        body = response.json()
        if not isinstance(body, dict):
            raise ValueError()
        return body
    except (httpx.HTTPError, ValueError):
        raise _error() from None


def _auth_endpoint(value: str) -> str:
    if not isinstance(value, str):
        raise ConnectError("OpenAI sign-in metadata failed endpoint validation.")
    url = urlsplit(value)
    if (url.scheme != "https" or url.netloc != "auth.openai.com"
            or url.username or url.password or url.query or url.fragment):
        raise ConnectError("OpenAI sign-in metadata failed endpoint validation.")
    return value


def _discovery() -> dict:
    data = _json_request("GET", DISCOVERY)
    if data.get("issuer") != ISSUER:
        raise ConnectError("OpenAI sign-in metadata failed issuer validation.")
    for name in ("jwks_uri", "revocation_endpoint"):
        _auth_endpoint(data.get(name, ""))
    return data


def _validate_id_token(token: str, client_id: str, nonce: str | None, subject: str = "") -> dict:
    discovery = _discovery()
    keys = _json_request("GET", discovery["jwks_uri"])
    try:
        header = jwt.get_unverified_header(token)
        if header.get("alg") != "RS256":
            raise ValueError()
        key = next(item for item in keys["keys"] if item.get("kid") == header.get("kid"))
        public_key = jwt.PyJWK.from_dict(key, algorithm="RS256").key
        claims = jwt.decode(
            token, public_key, algorithms=["RS256"], audience=client_id, issuer=ISSUER,
            options={"require": ["iss", "aud", "exp", "iat", "sub"]}, leeway=30,
        )
        if not isinstance(claims["sub"], str) or not claims["sub"]:
            raise ValueError()
        if nonce is not None and not hmac.compare_digest(str(claims.get("nonce", "")), nonce):
            raise ValueError()
        if subject and not hmac.compare_digest(claims["sub"], subject):
            raise ValueError()
        if ("azp" in claims and claims["azp"] != client_id) or (isinstance(claims["aud"], list) and len(claims["aud"]) > 1 and claims.get("azp") != client_id):
            raise ValueError()
        return claims
    except (jwt.PyJWTError, ValueError, KeyError, TypeError, StopIteration):
        raise ConnectError("ChatGPT identity validation failed. Nothing was connected. Please sign in again.") from None


def _tokens(body: dict, previous: dict | None = None) -> dict:
    previous = previous or {}
    scopes = str(body.get("scope", " ".join(previous.get("scopes", [])))).split()
    if not {"chatgpt.tokens.use.direct", "resource.invoke"}.issubset(scopes):
        raise ConnectError("ChatGPT plan permission was not granted. Enable it in ChatGPT before using the backup.")
    try:
        expires = float(body["expires_in"])
        access = body["access_token"]
        refresh = body.get("refresh_token") or previous.get("refresh_token", "")
        if (str(body.get("token_type", "")).lower() != "bearer"
                or not isinstance(access, str) or not access
                or not isinstance(refresh, str) or not refresh
                or not math.isfinite(expires) or expires <= 0):
            raise ValueError()
    except (KeyError, ValueError, TypeError):
        raise ConnectError("OpenAI returned an incomplete sign-in. Please try again.") from None
    return {"access_token": access, "refresh_token": refresh,
            "id_token": body.get("id_token") or previous.get("id_token", ""),
            "expires_at": time.time() + expires, "scopes": scopes}


def _callback_values(path: str, host: str, port: int, state: str, client_id: str) -> tuple[str, str]:
    parsed = urlsplit(path)
    if parsed.scheme or parsed.netloc or parsed.path != "/auth/callback" or host != f"127.0.0.1:{port}":
        raise ConnectError("Unexpected sign-in callback address.")
    values = parse_qs(parsed.query, keep_blank_values=True)
    if any(len(values.get(key, [])) != 1 for key in ("state",)):
        raise ConnectError("Invalid sign-in state.")
    if not values["state"][0].isascii() or not hmac.compare_digest(values["state"][0], state):
        raise ConnectError("Invalid sign-in state.")
    if "error" in values:
        raise ConnectError("Sign-in was declined. Your existing account was not changed.")
    if len(values.get("code", [])) != 1 or not values["code"][0]:
        raise ConnectError("Sign-in did not return an authorization code.")
    if "client_id" in values and len(values["client_id"]) != 1:
        raise ConnectError("Invalid sign-in client registration.")
    issued = values.get("client_id", [client_id])[0]
    if not issued or issued == "dynamic_agent_client" or (client_id and issued != client_id):
        raise ConnectError("Sign-in returned a different or incomplete client registration.")
    return values["code"][0], issued


def _open_sign_in(url: str) -> bool:
    """ChatGPT sign-in uses a private window of the Mac's default browser."""
    from .private_browser import PrivateBrowserError, open_login
    try:
        return bool(open_login(url).get("opened"))
    except PrivateBrowserError:
        return False


def sign_in(account_id: str | None = None, cancel_event: threading.Event | None = None) -> dict:
    if not _sign_in_lock.acquire(blocking=False):
        raise ConnectError("A ChatGPT sign-in is already open. Finish or cancel it first.")
    try:
        return _sign_in(account_id, cancel_event or threading.Event())
    finally:
        _sign_in_lock.release()


def _sign_in(account_id: str | None, cancelled: threading.Event) -> dict:
    with _locked():
        data = _load()
        if account_id and account_id not in data["accounts"]:
            raise ConnectError("Choose an existing account or add a new account.")
        previous = dict(data["accounts"].get(account_id, {}))
        if not data.get("host_id"):
            data["host_id"] = "urn:uuid:" + str(uuid.uuid4())
        _save(data)  # Verify protected storage before opening any authorization.
        host_id = data["host_id"]
    verifier = secrets.token_urlsafe(64)
    state, nonce = secrets.token_urlsafe(32), secrets.token_urlsafe(32)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).decode().rstrip("=")
    result: dict = {}
    result_lock = threading.Lock()
    client_id = previous.get("client_id", "")

    class CallbackServer(ThreadingHTTPServer):
        daemon_threads = True

        def get_request(self):
            connection, address = super().get_request()
            connection.settimeout(1.0)
            return connection, address

    class Callback(BaseHTTPRequestHandler):
        def do_GET(self):
            try:
                code_value, issued_value = _callback_values(
                    self.path, self.headers.get("Host", ""), self.server.server_port, state, client_id,
                )
                with result_lock:
                    if result or cancelled.is_set():
                        raise ConnectError("This sign-in attempt is already finished.")
                    result.update(code=code_value, client_id=issued_value)
                body, code = b"Sign-in received. Return to Lumi Connect to finish.", 200
            except ConnectError as exc:
                # Invalid/unrelated callbacks do not consume the pending attempt.
                body, code = b"Sign-in callback rejected. Return to Lumi Connect and try again.", 400
                if str(exc) == "Sign-in was declined. Your existing account was not changed.":
                    with result_lock:
                        if not result:
                            result["error"] = str(exc)
            self.send_response(code)
            self.send_header("Content-Type", "text/plain; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.end_headers()
            try:
                self.wfile.write(body)
            except (BrokenPipeError, ConnectionResetError):
                pass

        def log_message(self, *_args):
            pass  # Authorization codes and state must never enter HTTP logs.

    with CallbackServer(("127.0.0.1", 0), Callback) as server:
        server.timeout = 0.3
        redirect = f"http://127.0.0.1:{server.server_port}/auth/callback"
        params = {"client_id": client_id or "dynamic_agent_client", "ext_agent_host_id": host_id,
                  "response_type": "code", "redirect_uri": redirect, "scope": SCOPES,
                  "resource": RESOURCE, "state": state, "nonce": nonce,
                  "code_challenge_method": "S256", "code_challenge": challenge}
        if client_id:
            if previous.get("id_token"):
                params["id_token_hint"] = previous["id_token"]
            if previous.get("email"):
                params["login_hint"] = previous["email"]
        else:
            params["agent_name_hint"] = "Lumi Connect"
        if not _open_sign_in(AUTHORIZE + "?" + urlencode(params)):
            raise ConnectError("Could not open the system browser. Set a default browser and try again.")
        deadline = time.monotonic() + 180
        while not result and time.monotonic() < deadline and not cancelled.is_set():
            server.handle_request()
    if cancelled.is_set():
        raise ConnectError("ChatGPT sign-in cancelled. Your existing account was not changed.")
    if result.get("error"):
        raise ConnectError(result["error"])
    if not result:
        raise ConnectError("ChatGPT sign-in timed out. Continue with ChatGPT to try again.")
    issued = result["client_id"]
    body = _json_request("POST", TOKEN, data={"grant_type": "authorization_code", "client_id": issued,
        "code": result["code"], "code_verifier": verifier, "redirect_uri": redirect, "resource": RESOURCE})
    claims = _validate_id_token(body.get("id_token", ""), issued, nonce, previous.get("subject", ""))
    tokens = _tokens(body)
    if cancelled.is_set():
        _revoke({**tokens, "client_id": issued})
        raise ConnectError("ChatGPT sign-in cancelled.")
    with _locked():
        if cancelled.is_set():
            _revoke({**tokens, "client_id": issued})
            raise ConnectError("ChatGPT sign-in cancelled.")
        data = _load()
        record_id = account_id or uuid.uuid4().hex
        # Keep registrations separate even if the same email appears twice.
        email = str(claims.get("email") or "ChatGPT account")
        data["accounts"][record_id] = {
            "client_id": issued, "subject": claims["sub"], "email": email,
            "label": f"{email} · {record_id[:8]}", **tokens,
        }
        _reset_route()
        data["active_account"] = record_id
        _save(data)
        return _status(data)


def _revoke(record: dict) -> bool:
    if not record.get("refresh_token"):
        return True
    try:
        endpoint = _discovery()["revocation_endpoint"]
        for attempt in range(2):
            try:
                with _client() as client:
                    response = client.post(endpoint, data={"token": record["refresh_token"],
                        "token_type_hint": "refresh_token", "client_id": record["client_id"]})
                if response.status_code == 200:
                    return True
                if response.status_code < 500:
                    return False
            except httpx.HTTPError:
                pass
            if attempt == 0:
                time.sleep(0.5)
    except ConnectError:
        pass
    return False


def disconnect(account_id: str | None = None) -> dict:
    with _locked():
        data = _load()
        if account_id is not None and data.get("active_account") != account_id:
            raise ConnectError("The ChatGPT account changed. Refresh Lumi Connect before disconnecting.")
        record = data["accounts"].get(data.get("active_account"), {})
        _reset_route()
        revoked = _revoke(record)
        for key in ("access_token", "refresh_token", "id_token", "expires_at", "scopes"):
            record.pop(key, None)
        _save(data)
        result = _status(data)
        if not revoked:
            result["warning"] = "Signed out locally; remote revocation was not confirmed. Disconnect Lumi Connect in ChatGPT Settings."
        return result


def _access(data: dict) -> str:
    record = data["accounts"].get(data.get("active_account"), {})
    if not record.get("access_token"):
        raise ConnectError("Continue with ChatGPT in Lumi's native Settings > Lumi Connect first.")
    if record.get("expires_at", 0) <= time.time() + 60:
        body = _json_request("POST", TOKEN, data={"grant_type": "refresh_token", "client_id": record["client_id"],
            "refresh_token": record["refresh_token"], "resource": RESOURCE})
        if body.get("id_token"):
            _validate_id_token(body["id_token"], record["client_id"], None, record["subject"])
        record.update(_tokens(body, record))
        _save(data)  # Persist rotated refresh and access tokens atomically.
    if not {"chatgpt.tokens.use.direct", "resource.invoke"}.issubset(record.get("scopes", [])):
        raise ConnectError("This account has not granted ChatGPT plan usage.")
    return record["access_token"]


def _models(token: str) -> list[dict]:
    body = _json_request("GET", RESOURCE + "/models", headers={"Authorization": "Bearer " + token})
    models = [{"slug": item["slug"], "display_name": item.get("display_name") or item["slug"]}
        for item in body.get("models", []) if isinstance(item, dict) and item.get("visibility") == "list"
        and isinstance(item.get("slug"), str) and item["slug"]]
    if not models:
        raise ConnectError("No eligible ChatGPT models are available for this account.")
    return models


@contextmanager
def _session():
    with _locked():
        data = _load()
        try:
            yield data
        except ConnectError as exc:
            if exc.reauth:
                record = data["accounts"].get(data.get("active_account"), {})
                for key in ("access_token", "refresh_token", "id_token", "expires_at", "scopes"):
                    record.pop(key, None)
                _save(data)
                _reset_route()
            raise


def list_models(account_id: str | None = None) -> list[dict]:
    with _session() as data:
        if account_id is not None and data.get("active_account") != account_id:
            raise ConnectError("The ChatGPT account changed. Refresh Lumi Connect and load models again.")
        return _models(_access(data))


def _read_stream(lines, check=None) -> str:
    chunks, event_lines = [], []
    completed = False
    size = 0
    deadline = time.monotonic() + 180
    for line in lines:
        if check:
            check()
        size += len(line)
        if size > 8_000_000 or time.monotonic() > deadline:
            raise ConnectError("The ChatGPT response exceeded Lumi Connect's safety limit. Try a shorter request.")
        if line.startswith("data:"):
            event_lines.append(line[5:].lstrip())
        elif line == "" and event_lines:
            raw, event_lines = "\n".join(event_lines), []
            if raw == "[DONE]":
                continue
            try:
                event = json.loads(raw)
                kind = event.get("type")
            except (ValueError, AttributeError):
                raise ConnectError("ChatGPT returned an invalid response stream.") from None
            if kind in {"response.output_text.delta", "response.refusal.delta"}:
                delta = event.get("delta")
                if not isinstance(delta, str):
                    raise ConnectError("ChatGPT returned an invalid text response.")
                chunks.append(delta)
            elif kind in {"response.failed", "error"}:
                error = event.get("response", {}).get("error") or event.get("error") or event
                raise _error(code=error.get("code", "") if isinstance(error, dict) else "")
            elif kind == "response.incomplete":
                raise ConnectError("ChatGPT did not finish this response. No partial answer was saved. Try a shorter request.")
            elif kind == "response.completed":
                completed = True
    if not completed:
        raise ConnectError("ChatGPT's response was interrupted before completion. No partial answer was saved.")
    text = "".join(chunks).strip()
    if not text:
        raise ConnectError("ChatGPT finished without a text answer.")
    return text


def chat(model: str, instructions: str, input_messages: list[dict], *, account_id: str = "", check=None,
         authorize=None) -> str:
    if not model:
        raise ConnectError("Load models and choose a ChatGPT backup model in Settings > Lumi Connect.")
    # Hold the cross-process lock through inference so Disconnect cannot race a
    # refresh or let a later request use a signed-out session.
    with _session() as data:
        if check:
            check()
        if authorize:
            authorize()  # Recheck current consent while holding the same cross-process settings/session lock.
        if not account_id or data.get("active_account") != account_id:
            raise ConnectError("The ChatGPT account changed. Review Lumi Connect settings and confirm plan usage again.")
        token = _access(data)
        if model not in {item["slug"] for item in _models(token)}:
            raise ConnectError("The selected model is unavailable for this account. Load models and choose again.")
        payload = {"model": model, "instructions": instructions, "input": input_messages,
                   "store": False, "stream": True}
        if check:
            check()
        try:
            with _client() as client:
                with client.stream("POST", RESOURCE + "/responses", json=payload,
                        headers={"Authorization": "Bearer " + token}) as response:
                    if not response.is_success:
                        response.read()
                        _check_response(response)
                    return _read_stream(response.iter_lines(), check)
        except httpx.HTTPError:
            raise _error() from None
