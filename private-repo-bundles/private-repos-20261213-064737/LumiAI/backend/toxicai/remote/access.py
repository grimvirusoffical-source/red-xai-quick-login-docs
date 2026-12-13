"""Cloudflare Access JWT checks for anything that is not the app on this Mac.

Loopback requests with no Cloudflare headers are Electron. Anything else,
including a tunnel that dials 127.0.0.1, has to present ``Cf-Access-Jwt-Assertion``
signed by the team's certs for this app's AUD.
"""
from __future__ import annotations

import base64
import datetime
import hashlib
import ipaddress
import json
import time
import urllib.error
import urllib.request
from dataclasses import dataclass

from cryptography import x509
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric import padding, rsa

CF_HEADERS = ("cf-access-jwt-assertion", "cf-connecting-ip", "cf-ray", "cf-visitor")
LIVE_PATHS = ("/api/vtuber/live/start", "/api/vtuber/live/stop", "/api/vtuber/live/emergency")
CERTS_PATH = "/cdn-cgi/access/certs"


class AccessError(Exception):
    pass


def is_loopback_host(host: str | None) -> bool:
    if not host:
        return False
    if host in ("localhost", "testclient"):
        return True
    try:
        return ipaddress.ip_address(host.split("%", 1)[0]).is_loopback
    except ValueError:
        return False


def request_is_remote(host: str | None, headers) -> bool:
    """True when the request did not come from Lumi on this machine.

    cloudflared connects to 127.0.0.1, so the TCP peer is loopback. Cloudflare
    still marks the request. Those headers make it remote.
    """
    if any(headers.get(name) for name in CF_HEADERS):
        return True
    return not is_loopback_host(host)


def is_live_control(method: str, path: str) -> bool:
    clean = (path or "").split("?", 1)[0].rstrip("/") or "/"
    return (method or "").upper() == "POST" and clean in LIVE_PATHS


def normalize_team(value: str) -> str:
    text = (value or "").strip().lower()
    if "://" in text:
        text = text.split("://", 1)[1]
    text = text.split("/", 1)[0].split("?", 1)[0].strip(".")
    if text.startswith("www."):
        text = text[4:]
    labels = text.split(".")
    if len(labels) != 3 or labels[-2:] != ["cloudflareaccess", "com"]:
        raise AccessError("The Access team must look like your-team.cloudflareaccess.com.")
    label = labels[0]
    if not label or len(label) > 63 or label.startswith("-") or label.endswith("-"):
        raise AccessError("The Access team must look like your-team.cloudflareaccess.com.")
    if any(ch not in "abcdefghijklmnopqrstuvwxyz0123456789-" for ch in label):
        raise AccessError("The Access team must look like your-team.cloudflareaccess.com.")
    return text


def certs_url(team: str) -> str:
    return "https://" + normalize_team(team) + CERTS_PATH


def _b64url(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def _b64url_decode(text: str) -> bytes:
    pad = "=" * (-len(text) % 4)
    try:
        return base64.urlsafe_b64decode(text + pad)
    except Exception as exc:
        raise AccessError("Cloudflare Access required") from exc


def _public_key_from_cert(pem: str):
    try:
        cert = x509.load_pem_x509_certificate(pem.encode("utf-8"))
    except Exception as exc:
        raise AccessError("Cloudflare Access required") from exc
    expires = getattr(cert, "not_valid_after_utc", None) or cert.not_valid_after
    if expires.tzinfo is None:
        expires = expires.replace(tzinfo=datetime.timezone.utc)
    if expires.timestamp() < time.time() - 60:
        raise AccessError("Cloudflare Access required")
    return cert.public_key()


def _public_key_from_jwk(jwk: dict):
    if jwk.get("kty") != "RSA" or not jwk.get("n") or not jwk.get("e"):
        raise AccessError("Cloudflare Access required")
    n = int.from_bytes(_b64url_decode(jwk["n"]), "big")
    e = int.from_bytes(_b64url_decode(jwk["e"]), "big")
    return rsa.RSAPublicNumbers(e, n).public_key()


def _keys_from_certs(payload: dict) -> list[tuple[str, object]]:
    found: list[tuple[str, object]] = []
    for item in payload.get("public_certs") or []:
        if isinstance(item, dict) and item.get("cert"):
            found.append((str(item.get("kid") or ""), _public_key_from_cert(item["cert"])))
    public = payload.get("public_cert")
    if isinstance(public, dict) and public.get("cert"):
        found.append((str(public.get("kid") or ""), _public_key_from_cert(public["cert"])))
    for jwk in payload.get("keys") or []:
        if isinstance(jwk, dict) and jwk.get("kty") == "RSA":
            found.append((str(jwk.get("kid") or ""), _public_key_from_jwk(jwk)))
    if not found:
        raise AccessError("Cloudflare Access required")
    return found


@dataclass
class AccessConfig:
    team: str = ""
    aud: str = ""
    email: str = ""


class AccessChecker:
    def __init__(self, http_get=None, now=None):
        self._http_get = http_get
        self._now = now or time.time
        self._cache: dict | None = None
        self._cache_at = 0.0

    def verify(self, token: str, config: AccessConfig, *, certs: dict | None = None) -> dict:
        if not config.team or not config.aud or not config.email:
            raise AccessError("Cloudflare Access required")
        team = normalize_team(config.team)
        claims = self._claims(token, certs if certs is not None else self._load_certs(team))
        iss = "https://" + team
        if claims.get("iss") != iss:
            raise AccessError("Cloudflare Access required")
        aud = claims.get("aud")
        allowed = {aud} if isinstance(aud, str) else set(aud or [])
        if config.aud not in allowed:
            raise AccessError("Cloudflare Access required")
        exp = claims.get("exp")
        if not isinstance(exp, (int, float)) or exp < self._now() - 60:
            raise AccessError("Cloudflare Access required")
        nbf = claims.get("nbf")
        if nbf is not None and isinstance(nbf, (int, float)) and nbf > self._now() + 60:
            raise AccessError("Cloudflare Access required")
        email = str(claims.get("email") or claims.get("common_name") or "").strip().lower()
        if email != config.email.strip().lower():
            raise AccessError("Cloudflare Access required")
        return claims

    def _claims(self, token: str, certs: dict) -> dict:
        parts = (token or "").split(".")
        if len(parts) != 3 or any(not part for part in parts):
            raise AccessError("Cloudflare Access required")
        try:
            header = json.loads(_b64url_decode(parts[0]))
            payload = json.loads(_b64url_decode(parts[1]))
        except (AccessError, ValueError) as exc:
            raise AccessError("Cloudflare Access required") from exc
        if not isinstance(header, dict) or not isinstance(payload, dict):
            raise AccessError("Cloudflare Access required")
        if header.get("alg") != "RS256":
            raise AccessError("Cloudflare Access required")
        signature = _b64url_decode(parts[2])
        signed = (parts[0] + "." + parts[1]).encode("ascii")
        keys = _keys_from_certs(certs)
        kid = str(header.get("kid") or "")
        ordered = [key for name, key in keys if name == kid] + [key for name, key in keys if name != kid]
        for key in ordered:
            try:
                key.verify(signature, signed, padding.PKCS1v15(), hashes.SHA256())
                return payload
            except Exception:
                continue
        raise AccessError("Cloudflare Access required")

    def _load_certs(self, team: str) -> dict:
        now = self._now()
        if self._cache is not None and now - self._cache_at < 3600:
            return self._cache
        url = certs_url(team)
        try:
            if self._http_get is not None:
                raw = self._http_get(url)
            else:
                raw = _fetch(url)
            payload = json.loads(raw)
        except (AccessError, ValueError, OSError, urllib.error.URLError) as exc:
            if self._cache is not None:
                return self._cache
            raise AccessError("Cloudflare Access required") from exc
        if not isinstance(payload, dict):
            raise AccessError("Cloudflare Access required")
        self._cache = payload
        self._cache_at = now
        return payload


def _fetch(url: str) -> str:
    if not url.startswith("https://") or url.count("://") != 1:
        raise AccessError("Cloudflare Access required")
    request = urllib.request.Request(url, headers={"Accept": "application/json"})
    try:
        with urllib.request.urlopen(request, timeout=10) as response:
            final = response.geturl()
            if not final.startswith("https://") or "/cdn-cgi/access/certs" not in final:
                raise AccessError("Cloudflare Access required")
            body = response.read(1_000_000)
    except AccessError:
        raise
    except Exception as exc:
        raise AccessError("Cloudflare Access required") from exc
    return body.decode("utf-8")


def sign_test_jwt(private_key, *, kid: str, aud: str, iss: str, email: str, exp: int, nbf: int | None = None, alg: str = "RS256") -> str:
    """Test helper. Not used on the request path."""
    header = {"alg": alg, "kid": kid, "typ": "JWT"}
    payload = {"aud": aud, "iss": iss, "email": email, "exp": exp, "iat": exp - 60, "sub": email}
    if nbf is not None:
        payload["nbf"] = nbf
    signing = _b64url(json.dumps(header, separators=(",", ":")).encode()) + "." + _b64url(json.dumps(payload, separators=(",", ":")).encode())
    if alg == "none":
        return signing + "."
    signature = private_key.sign(signing.encode("ascii"), padding.PKCS1v15(), hashes.SHA256())
    return signing + "." + _b64url(signature)


def fingerprint(pem: str) -> str:
    return hashlib.sha256(pem.encode("utf-8")).hexdigest()
