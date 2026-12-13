"""Secrets for cloud connections are stored in the OS credential store (Windows Credential Manager, macOS Keychain,
Secret Service) through `keyring` - never in LumiAI's JSON files. Only non-secret metadata goes to connections.json."""
from __future__ import annotations

import json

SERVICE = "LumiAI"


class SecretStoreError(RuntimeError):
    pass


class SecretStore:
    def __init__(self, backend=None, service: str = SERVICE):
        self.service = service
        self._kr = backend

    @property
    def kr(self):
        if self._kr is None:
            try:
                import keyring
            except ImportError as e:
                raise SecretStoreError("the 'keyring' package is missing (pip install keyring)") from e
            self._kr = keyring
        return self._kr

    def available(self) -> tuple[bool, str]:
        try:
            k = self.kr.get_keyring()
        except SecretStoreError as e:
            return False, str(e)
        except AttributeError:          # test doubles
            return True, "in-memory"
        name = type(k).__name__
        prio = getattr(k, "priority", 1)
        if "fail" in type(k).__module__.lower() or (isinstance(prio, (int, float)) and prio <= 0):
            return False, f"no usable OS credential store ({name}); install a keyring backend"
        return True, name

    @staticmethod
    def _user(conn_id: str, field: str) -> str:
        return f"{conn_id}:{field}"

    def set(self, conn_id: str, field: str, value: str) -> None:
        if value is None or value == "":
            return
        try:
            self.kr.set_password(self.service, self._user(conn_id, field), str(value))
        except Exception as e:      # keyring.errors.* or backend errors
            raise SecretStoreError(f"could not save secret to the OS credential store: {e}") from e

    def get(self, conn_id: str, field: str) -> str | None:
        try:
            return self.kr.get_password(self.service, self._user(conn_id, field))
        except Exception as e:
            raise SecretStoreError(f"could not read secret from the OS credential store: {e}") from e

    def delete(self, conn_id: str, field: str) -> None:
        try:
            self.kr.delete_password(self.service, self._user(conn_id, field))
        except Exception:
            pass

    def set_json(self, conn_id: str, field: str, value: dict) -> None:
        self.set(conn_id, field, json.dumps(value))

    def get_json(self, conn_id: str, field: str) -> dict | None:
        v = self.get(conn_id, field)
        return json.loads(v) if v else None


class MemoryKeyring:
    """In-memory keyring for tests (same API as the keyring module)."""

    def __init__(self):
        self.store: dict[tuple[str, str], str] = {}

    def set_password(self, service, user, pw):
        self.store[(service, user)] = pw

    def get_password(self, service, user):
        return self.store.get((service, user))

    def delete_password(self, service, user):
        self.store.pop((service, user), None)
