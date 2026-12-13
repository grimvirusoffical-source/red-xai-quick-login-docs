"""Connections registry: non-secret metadata in data/lumi/connections.json, secrets in the OS keychain."""
from __future__ import annotations

import json
import secrets as _rnd
import threading
import time
from pathlib import Path

from . import oauth as oauthmod
from .connectors import Ctx, build, google_bearer_factory
from .providers import OAUTH, provider
from .secrets import SecretStore


class CloudManager:
    def __init__(self, ctx, secrets: SecretStore | None = None, session_factory=None):
        self.ctx = ctx
        self.secrets = secrets or SecretStore()
        self._session_factory = session_factory
        self.flows = oauthmod.OAuthFlows()
        self._lock = threading.Lock()
        self.root = Path(ctx.paths.root) / "lumi"
        self.root.mkdir(parents=True, exist_ok=True)
        self.file = self.root / "connections.json"

    def session(self):
        if self._session_factory:
            return self._session_factory()
        import requests
        return requests.Session()

    # ------------------------------------------------------------ storage
    def _read(self) -> dict:
        if not self.file.exists():
            return {"connections": {}}
        return json.loads(self.file.read_text("utf-8"))

    def _write(self, data: dict) -> None:
        # defence in depth: refuse to persist anything that is declared secret
        for c in data["connections"].values():
            secret_keys = {f.key for m in ("form", "manual", "oauth") for f in provider(c["provider"]).all_fields(m)
                           if f.secret}
            leaked = secret_keys & set(c.get("fields", {}))
            if leaked:
                raise RuntimeError(f"refusing to write secrets to JSON: {sorted(leaked)}")
        tmp = self.file.with_suffix(".tmp")
        tmp.write_text(json.dumps(data, indent=2, ensure_ascii=False), "utf-8")
        tmp.replace(self.file)

    def list(self) -> list[dict]:
        out = []
        for c in self._read()["connections"].values():
            p = provider(c["provider"])
            secret_fields = [f.key for f in p.all_fields(c["mode"]) if f.secret]
            has = {k: bool(self.secrets.get(c["id"], k)) for k in secret_fields}
            if c["mode"] == "oauth":
                has["oauth"] = bool(self.secrets.get(c["id"], "oauth"))
            out.append({**c, "provider_label": p.label, "category": p.category, "stores": list(p.stores),
                        "secrets_set": has})
        return sorted(out, key=lambda x: x.get("created", 0))

    def get(self, conn_id: str) -> dict:
        c = self._read()["connections"].get(conn_id)
        if not c:
            raise ValueError(f"unknown connection {conn_id}")
        return c

    # ------------------------------------------------------------ create/update/delete
    def save(self, provider_id: str, mode: str, values: dict, label: str = "", conn_id: str | None = None,
             require: bool = True) -> dict:
        p = provider(provider_id)
        if mode not in ("form", "manual", "oauth"):
            raise ValueError("mode must be form, manual or oauth")
        if mode == "oauth" and not p.oauth:
            raise ValueError(f"{p.label} has no OAuth flow")
        if mode == "form" and not p.fields:
            raise ValueError(f"{p.label} has no key form; use manual")
        fields = p.all_fields(mode)
        known = {f.key: f for f in fields}
        values = {k: (v.strip() if isinstance(v, str) else v) for k, v in (values or {}).items() if k in known}
        with self._lock:
            data = self._read()
            existing = data["connections"].get(conn_id) if conn_id else None
            cid = conn_id or f"{p.id}-{_rnd.token_hex(3)}"
            if require:
                miss = [f.label for f in fields if f.required and not values.get(f.key) and not (
                    existing and (existing["fields"].get(f.key) or (f.secret and self.secrets.get(cid, f.key))))]
                if mode == "manual" and len([f for f in fields if f.secret]) > 1 and not any(
                        values.get(f.key) or self.secrets.get(cid, f.key) for f in fields if f.secret):
                    miss.append(" or ".join(f.label for f in fields if f.secret))
                if miss:
                    raise ValueError("missing: " + ", ".join(miss))
            for k, v in values.items():
                if known[k].secret and v:
                    self.secrets.set(cid, k, v)
            plain = {**(existing or {}).get("fields", {}),
                     **{k: v for k, v in values.items() if not known[k].secret}}
            c = {"id": cid, "provider": p.id, "mode": mode, "label": label or (existing or {}).get("label") or p.label,
                 "fields": plain, "created": (existing or {}).get("created") or time.time(), "updated": time.time(),
                 "last_test": (existing or {}).get("last_test"), "last_sync": (existing or {}).get("last_sync")}
            data["connections"][cid] = c
            self._write(data)
        return c

    def delete(self, conn_id: str) -> bool:
        with self._lock:
            data = self._read()
            c = data["connections"].pop(conn_id, None)
            if not c:
                return False
            p = provider(c["provider"])
            for m in ("form", "manual", "oauth"):
                for f in p.all_fields(m):
                    if f.secret:
                        self.secrets.delete(conn_id, f.key)
            self.secrets.delete(conn_id, "oauth")
            self.secrets.delete(conn_id, "db_password")
            self._write(data)
        return True

    def _patch(self, conn_id: str, **kw) -> None:
        with self._lock:
            data = self._read()
            if conn_id in data["connections"]:
                data["connections"][conn_id].update(kw)
                self._write(data)

    # ------------------------------------------------------------ connectors
    def resolved_fields(self, c: dict) -> dict:
        p = provider(c["provider"])
        out = dict(c["fields"])
        for f in p.all_fields(c["mode"]):
            if f.secret:
                v = self.secrets.get(c["id"], f.key)
                if v:
                    out[f.key] = v
        return out

    def _oauth_bearer(self, c: dict, session):
        tok = self.secrets.get_json(c["id"], "oauth")
        if not tok:
            return None
        kind = provider(c["provider"]).oauth

        def bearer():
            nonlocal tok
            if tok.get("expires_at", 0) < time.time():
                tok = oauthmod.refresh(kind, tok, session)
                self.secrets.set_json(c["id"], "oauth", tok)
            return tok["access_token"]
        return bearer

    def connector(self, conn_id: str, **kw):
        c = self.get(conn_id)
        s = self.session()
        fields = self.resolved_fields(c)
        bearer = self._oauth_bearer(c, s) if c["mode"] == "oauth" else None
        if provider(c["provider"]).oauth == "google":
            bearer = google_bearer_factory(fields, bearer)
        return build(c["provider"], Ctx(fields, bearer=bearer, session=s), **kw)

    def test(self, conn_id: str) -> dict:
        try:
            res = self.connector(conn_id).test()
        except Exception as e:
            res = {"ok": False, "detail": f"{type(e).__name__}: {e}"[:500]}
        res["at"] = time.time()
        self._patch(conn_id, last_test=res)
        return res

    # ------------------------------------------------------------ OAuth
    def oauth_start(self, provider_id: str, client_id: str, redirect_uri: str, client_secret: str = "",
                    values: dict | None = None, label: str = "", conn_id: str | None = None,
                    setup: str = "") -> dict:
        return self.flows.start(provider_id, client_id, redirect_uri, client_secret,
                                scope_key="setup" if setup else None,
                                payload={"values": values or {}, "label": label, "conn_id": conn_id, "setup": setup})

    def oauth_callback(self, state: str, code: str) -> dict:
        try:
            st, tok = self.flows.finish(state, code, self.session())
            pl = st["payload"]
            c = self.save(st["provider"], "oauth", pl["values"], pl["label"], pl["conn_id"], require=False)
            self.secrets.set_json(c["id"], "oauth", tok)
            if pl.get("setup"):
                self._patch(c["id"], pending_setup=pl["setup"])
            self.flows.mark(state, "done", result={"conn_id": c["id"]})
            return c
        except Exception as e:
            self.flows.mark(state, "error", error=str(e)[:500])
            raise

    def copy_oauth(self, src_id: str, dst_id: str) -> None:
        tok = self.secrets.get_json(src_id, "oauth")
        if tok:
            self.secrets.set_json(dst_id, "oauth", tok)

    def redirect_hint(self, base_url: str) -> str:
        return base_url.rstrip("/") + "/api/cloud/oauth/callback"

    def status(self) -> dict:
        ok, detail = self.secrets.available()
        return {"keyring": ok, "keyring_detail": detail,
                "oauth_help": {k: v["client_help"] for k, v in OAUTH.items()}}
