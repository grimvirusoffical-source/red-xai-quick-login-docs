"""Cloudflare tunnel credentials. macOS Keychain only."""
from __future__ import annotations

import json

SERVICE = "LumiAI"
CERT_ACCOUNT = "cloudflare-origin-cert"
CREDS_ACCOUNT = "cloudflare-tunnel-credentials"


class RemoteSecretError(RuntimeError):
    pass


class RemoteSecrets:
    def __init__(self, backend=None, service: str = SERVICE):
        self.service = service
        self._backend = backend

    def _kr(self):
        if self._backend is not None:
            return self._backend
        try:
            import keyring
        except ImportError as exc:
            raise RemoteSecretError("The Keychain isn't available (the keyring package is missing).") from exc
        self._backend = keyring
        return keyring

    def _get(self, account: str) -> str:
        try:
            return self._kr().get_password(self.service, account) or ""
        except RemoteSecretError:
            raise
        except Exception as exc:
            raise RemoteSecretError("Could not read the macOS Keychain.") from exc

    def _set(self, account: str, value: str) -> None:
        try:
            self._kr().set_password(self.service, account, value)
        except Exception as exc:
            raise RemoteSecretError("Could not save to the macOS Keychain.") from exc

    def cert(self) -> str:
        return self._get(CERT_ACCOUNT)

    def set_cert(self, pem: str) -> None:
        if "BEGIN CERTIFICATE" not in pem and "APIToken" not in pem and "AccountTag" not in pem:
            raise RemoteSecretError("Cloudflare did not return a login certificate.")
        self._set(CERT_ACCOUNT, pem)

    def credentials(self) -> dict:
        raw = self._get(CREDS_ACCOUNT)
        if not raw:
            return {}
        try:
            data = json.loads(raw)
        except ValueError as exc:
            raise RemoteSecretError("The tunnel credentials in the Keychain are unreadable.") from exc
        if not isinstance(data, dict):
            return {}
        return data

    def set_credentials(self, raw: str) -> dict:
        try:
            data = json.loads(raw)
        except ValueError as exc:
            raise RemoteSecretError("Cloudflare did not return tunnel credentials.") from exc
        if not isinstance(data, dict) or not data.get("TunnelSecret") or not data.get("TunnelID") or not data.get("AccountTag"):
            raise RemoteSecretError("Cloudflare did not return tunnel credentials.")
        self._set(CREDS_ACCOUNT, json.dumps({
            "AccountTag": data["AccountTag"],
            "TunnelSecret": data["TunnelSecret"],
            "TunnelID": data["TunnelID"],
        }))
        return {"TunnelID": data["TunnelID"], "AccountTag": data["AccountTag"]}

    def secrets(self) -> list[str]:
        values = []
        cert = self.cert()
        if cert:
            values.append(cert)
        creds = self.credentials()
        secret = str(creds.get("TunnelSecret") or "")
        if secret:
            values.append(secret)
        if creds:
            values.append(json.dumps(creds))
        return [value for value in values if value]

    def scrub(self, text: str) -> str:
        cleaned = text or ""
        for secret in self.secrets():
            if secret and secret in cleaned:
                cleaned = cleaned.replace(secret, "[redacted]")
        return cleaned
