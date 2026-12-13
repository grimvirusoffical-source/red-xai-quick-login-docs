"""Read-only audits for cloud-first storage and training-data sources. No trainer files touched."""
from __future__ import annotations

import json
import sqlite3
from pathlib import Path


def cloud_first(ctx) -> dict:
    out = {"bucket": None, "cloud_first": False, "categories": [], "offloaded_models": [],
           "issues": [], "ok": True}
    try:
        from ..storage.api import tiers_for
        t = tiers_for(ctx)
        c = t.config()
        out["cloud_first"] = bool(c.get("cloud_first"))
        out["connection"] = c.get("connection") or c.get("connection_suggested") or ""
        try:
            u = t.usage()
            out["categories"] = [{"key": x["key"], "label": x["label"], "mode": x["mode"],
                                  "local_bytes": x["local_bytes"], "cloud_bytes": x["cloud_bytes"],
                                  "offloaded": x.get("offloaded", 0), "items": x.get("items", 0)}
                                 for x in u.get("categories", [])]
            out["disk"] = u.get("disk")
        except Exception as e:
            out["issues"].append(f"usage: {e}")
        # Manifest offloaded models
        man = t.manifest()
        for ikey, it in (man.get("items") or {}).items():
            if it.get("offloaded") and ikey.startswith("models/"):
                out["offloaded_models"].append({"key": ikey, "files": len(it.get("files") or {})})
        # Bucket name from connection
        try:
            cm = ctx.cloud()
            conns = []
            try:
                conns = cm.list() if hasattr(cm, "list") else (cm.connections() if hasattr(cm, "connections") else [])
            except Exception:
                conns = []
            out["gcs_connections"] = [{"id": c.get("id"), "label": c.get("label"),
                                       "bucket": (c.get("fields") or {}).get("bucket", "")}
                                      for c in (conns or []) if (c.get("provider") or c.get("type") or "") in
                                      ("gcs", "google_cloud_storage", "google", "") or "bucket" in (c.get("fields") or {})]
            cid = out["connection"]
            for c in conns or []:
                if c.get("id") == cid or (not cid and (c.get("fields") or {}).get("bucket")):
                    out["bucket"] = (c.get("fields") or {}).get("bucket") or out.get("bucket")
                    if not cid:
                        out["connection"] = c.get("id")
                    break
            # Prefer known Lumi bucket if present in any connection
            for c in conns or []:
                b = (c.get("fields") or {}).get("bucket") or ""
                if "lumi-ai-reviews" in b:
                    out["bucket"] = b
                    out["connection"] = out["connection"] or c.get("id")
        except Exception as e:
            out["issues"].append(f"cloud conn: {e}")
        # Can we resolve chat model (pull-on-demand path)
        try:
            from ..lumi import catalog
            spec = catalog.resolve(ctx, ctx.lumi(), "chat", None)
            gguf = Path(spec["gguf"])
            out["chat_model"] = {"label": spec.get("label"), "path": str(gguf), "exists": gguf.is_file()}
            if not gguf.is_file():
                out["issues"].append("selected chat GGUF missing locally (cloud-first should fetch on use)")
                out["ok"] = False
        except Exception as e:
            out["issues"].append(f"chat resolve: {e}")
            out["ok"] = False
    except Exception as e:
        out["ok"] = False
        out["issues"].append(str(e))
    return out


def training_sources(ctx) -> dict:
    """Count docs/mem by source; flag junk / role problems. Does not modify trainer code."""
    report = {"lumi_chat_docs": {}, "learning_mem": {}, "agent_trajectories": {},
              "issues": [], "fixes": [], "ok": True}
    # LumiChat text_docs
    try:
        store = ctx.lumi().store
        rows = store._conn().execute(
            "SELECT source, kind, COUNT(*), SUM(chars), SUM(CASE WHEN use_for_training=1 THEN 1 ELSE 0 END) "
            "FROM text_docs GROUP BY source, kind").fetchall()
        for source, kind, n, chars, train_n in rows:
            report["lumi_chat_docs"][f"{source}|{kind}"] = {
                "n": n, "chars": chars or 0, "training": train_n or 0}
        # Sample recent chat docs for role sanity
        chats = store._conn().execute(
            "SELECT path, source FROM text_docs WHERE kind='chat' ORDER BY id DESC LIMIT 40").fetchall()
        bad_roles = junk = 0
        for path, source in chats:
            try:
                body = Path(path).read_text("utf-8", errors="replace")
                obj = json.loads(body)
                msgs = obj.get("messages") if isinstance(obj, dict) else obj
                if not isinstance(msgs, list):
                    junk += 1
                    continue
                roles = [m.get("role") for m in msgs if isinstance(m, dict)]
                if "assistant" not in roles or "user" not in roles:
                    bad_roles += 1
                # error-ish content
                text = " ".join(str(m.get("content", "")) for m in msgs if isinstance(m, dict))
                if any(x in text.lower() for x in ("traceback (most recent", "internal server error",
                                                    "http error 5", "ssl: certificate")):
                    junk += 1
            except Exception:
                junk += 1
        if bad_roles:
            report["issues"].append(f"{bad_roles} recent chat docs missing user/assistant roles")
            report["ok"] = False
        if junk:
            report["issues"].append(f"{junk} recent chat docs look like junk/error payloads")
            report["ok"] = False
        # private separation: sources starting with private / agent should not be mixed unlabeled
        priv = [k for k in report["lumi_chat_docs"] if k.startswith("private") or "tentari:private" in k
                or k.startswith("agent:")]
        report["private_sources"] = priv
    except Exception as e:
        report["issues"].append(f"lumi store: {e}")
        report["ok"] = False

    # Learning memory
    try:
        lrn = ctx.vtuber().learning()
        with lrn._conn() as c:
            rows = c.execute("SELECT source, kind, COUNT(*) FROM mem GROUP BY source, kind").fetchall()
        for source, kind, n in rows:
            report["learning_mem"][f"{source}|{kind}"] = n
        report["learning_enabled"] = lrn.state().get("enabled")
        report["learning_total"] = lrn.count()
    except Exception as e:
        report["issues"].append(f"learning: {e}")

    # Agent trajectories
    try:
        from . import trajectories
        from .store import agents_root
        report["agent_trajectories"] = trajectories.stats(agents_root(ctx))
    except Exception as e:
        report["issues"].append(f"trajectories: {e}")

    # Expected sources checklist
    expected = ["chat", "exploration", "sms", "private", "agent", "lumi:stream", "lumi:creator", "file:"]
    found = " ".join(list(report["lumi_chat_docs"]) + list(report["learning_mem"]))
    report["source_coverage"] = {e: (e in found or any(e in s for s in found.split())) for e in expected}

    # Off-record check: private_chat settings
    try:
        from ..vtuber.private_api import get_lp
        lp = get_lp(ctx)
        report["private"] = {"off_record": lp.off_record(), "learn": lp.settings().get("learn"),
                             "devices": len(lp.devices())}
        if lp.off_record():
            report["fixes"].append("Lumi Private is off-the-record — correctly excluded from training ingest")
    except Exception as e:
        report["issues"].append(f"private: {e}")

    return report


def test_fetch_one_offloaded(ctx) -> dict:
    """If any model is offloaded, fetch it back and confirm the file lands."""
    from ..storage.api import tiers_for
    from ..storage.tiers import CAT
    t = tiers_for(ctx)
    man = t.manifest()
    # Prefer a small offloaded base model
    candidates = [(k, it) for k, it in (man.get("items") or {}).items() if it.get("offloaded")]
    # sort by number of files ascending (smaller first)
    candidates.sort(key=lambda kv: len((kv[1].get("files") or {})))
    for ikey, it in candidates:
        cat = ikey.split("/", 1)[0] if "/" in ikey else ""
        if cat not in CAT:
            # map common prefixes
            for c in CAT:
                if ikey.startswith(c) or ikey.startswith(c.replace("_", "-")):
                    cat = c
                    break
        if cat not in CAT:
            continue
        if "model" not in cat and "base_models" not in cat and "lumi_models" not in cat:
            continue
        try:
            path = t.fetch(cat, ikey, lambda d, tot: None)
            exists = Path(path).exists() if path else False
            return {"ok": exists, "key": ikey, "category": cat, "path": str(path),
                    "files": len(it.get("files") or {})}
        except Exception as e:
            return {"ok": False, "key": ikey, "category": cat, "error": str(e)[:300]}
    return {"ok": True, "skipped": True, "reason": "no offloaded model in manifest to test"}

JUNK_NAME_RE = ("LICENSE", "entry_points.txt", "meta.json", "RECORD", "WHEEL", "METADATA", ".dist-info")


def fix_junk_docs(ctx) -> dict:
    """Mark obvious package/license junk as not-for-training. Does not delete rows."""
    store = ctx.lumi().store
    n = 0
    rows = store._conn().execute("SELECT id, source, title, path, use_for_training FROM text_docs").fetchall()
    with store._w, store._conn() as c:
        for rid, source, title, path, use in rows:
            blob = f"{source} {title} {path}"
            if use and any(j in blob for j in JUNK_NAME_RE):
                c.execute("UPDATE text_docs SET use_for_training=0 WHERE id=?", (rid,))
                n += 1
    return {"cleared": n}
