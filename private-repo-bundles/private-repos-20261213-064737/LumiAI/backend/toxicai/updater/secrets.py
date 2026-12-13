"""GitHub release token. macOS Keychain only — never logs, files, or API responses."""
from __future__ import annotations

SERVICE = "LumiAI"
ACCOUNT = "github-release-token"


class TokenStoreError(RuntimeError):
    pass


def validate_token(token: str) -> str:
    """Accept a fine-grained PAT (github_pat_…). Reject anything else without echoing it."""
    token = (token or "").strip()
    if any(c.isspace() for c in token):
        raise TokenStoreError("The token must be a single line with no spaces.")
    if len(token) > 255 or len(token) < 40 or not token.startswith("github_pat_"):
        raise TokenStoreError(
            "Use a fine-grained GitHub token (it starts with github_pat_) with Contents: Read-only "
            "on grimvirusoffical-source/LumiAI."
        )
    return token


class TokenStore:
    def __init__(self, backend=None, service: str = SERVICE, account: str = ACCOUNT):
        self.service = service
        self.account = account
        self._backend = backend

    def _kr(self):
        if self._backend is not None:
            return self._backend
        try:
            import keyring
        except ImportError as e:
            raise TokenStoreError("The Keychain isn't available (the keyring package is missing).") from e
        self._backend = keyring
        return keyring

    def get(self) -> str | None:
        try:
            value = self._kr().get_password(self.service, self.account)
        except TokenStoreError:
            raise
        except Exception as e:
            raise TokenStoreError("Could not read the macOS Keychain.") from e
        return value or None

    def set(self, token: str) -> None:
        token = validate_token(token)
        try:
            self._kr().set_password(self.service, self.account, token)
        except Exception as e:
            raise TokenStoreError("Could not save the token to the macOS Keychain.") from e

    def clear(self) -> None:
        try:
            self._kr().delete_password(self.service, self.account)
        except Exception:
            pass


def scrub(text: str, secret: str | None) -> str:
    """Remove a token from anything that might be logged, stored, or returned."""
    if not text or not secret:
        return text or ""
    return text.replace(secret, "[redacted]")
