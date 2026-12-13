"""Sync LumiAI data to a connection: datasets (files + manifest rows), Lumi model versions (zips + metadata rows),
the RAG memory (vectors to vector DBs / pgvector, or a SQLite snapshot to blob stores) and compare records.
Incremental: data/lumi/sync_state.json remembers what each connection already has."""
from __future__ import annotations

import json
import shutil
import sqlite3
import struct
import tempfile
import threading
import time
import zipfile
from pathlib import Path

from ..metadata import sidecar_path

WHAT = ("datasets", "models", "vectors", "compares")


class SyncEngine:
    def __init__(self, ctx, cloud):
        self.ctx, self.cloud = ctx, cloud
        self.file = cloud.root / "sync_state.json"
        self._lock = threading.Lock()

    # ------------------------------------------------------------ state
    def state(self, conn_id: str) -> dict:
        data = json.loads(self.file.read_text("utf-8")) if self.file.exists() else {}
        st = data.get(conn_id) or {}
        for k in ("datasets", "models", "vectors", "compares", "pulled"):
            st.setdefault(k, {})
        return st

    def _save_state(self, conn_id: str, st: dict) -> None:
        with self._lock:
            data = json.loads(self.file.read_text("utf-8")) if self.file.exists() else {}
            data[conn_id] = st
            tmp = self.file.with_suffix(".tmp")
            tmp.write_text(json.dumps(data), "utf-8")
            tmp.replace(self.file)

    # ------------------------------------------------------------ inventory
    def dataset_items(self) -> list[dict]:
        out = []
        for r in self.ctx.db.images(limit=10 ** 7):
            p = Path(r["path"])
            if p.exists():
                out.append({"id": r["sha256"], "family": "LumiImageGen", "path": p,
                            "key": f"datasets/LumiImageGen/{r['sha256']}{p.suffix.lower()}",
                            "meta": {"caption": r.get("caption") or "", "source": r.get("source") or "",
                                     "source_url": r.get("source_url") or "", "license": r.get("license") or "",
                                     "use_for_training": bool(r.get("use_for_training"))}})
        lumi = self.ctx.lumi()
        for c in lumi.store.clips():
            p = Path(c["path"])
            if p.exists():
                out.append({"id": c["sha256"], "family": "LumiAudio", "path": p,
                            "key": f"datasets/LumiAudio/{c['sha256']}{p.suffix.lower()}",
                            "meta": {"caption": c["caption"], "seconds": c["duration"], "kind": c.get("kind"),
                                     "source": c["source"], "source_url": c["source_url"],
                                     "use_for_training": bool(c["use_for_training"])}})
        for d in lumi.store.docs():
            p = Path(d.get("path") or "")
            if d.get("path") and p.exists():
                out.append({"id": d["sha256"], "family": "LumiChat", "path": p,
                            "key": f"datasets/LumiChat/{d['sha256']}{p.suffix.lower() or '.txt'}",
                            "meta": {"kind": d["kind"], "chars": d["chars"], "heldout": bool(d["heldout"]),
                                     "source": d["source"], "source_url": d["source_url"],
                                     "use_for_training": bool(d["use_for_training"])}})
        return out

    def rag_points(self) -> tuple[list[dict], int]:
        rag = self.ctx.rag()
        rows = rag._conn().execute("SELECT doc_id, chunk_idx, text, meta, emb FROM chunks").fetchall()
        pts, dims = [], {}
        for r in rows:
            n = len(r["emb"]) // 4
            vec = list(struct.unpack(f"{n}f", r["emb"]))
            dims[n] = dims.get(n, 0) + 1
            pts.append({"id": f"{r['doc_id']}:{r['chunk_idx']}", "vector": vec, "text": r["text"],
                        "meta": json.loads(r["meta"] or "{}")})
        if not pts:
            return [], 0
        dim = max(dims, key=dims.get)            # ignore stragglers from another embedder
        return [p for p in pts if len(p["vector"]) == dim], dim

    # ------------------------------------------------------------ push
    def sync(self, conn_id: str, what=WHAT, rep=None) -> dict:
        con = self.cloud.connector(conn_id)
        st = self.state(conn_id)
        res = {"conn": conn_id, "uploaded": 0, "records": 0, "vectors": 0, "skipped": [], "errors": []}
        lumi = self.ctx.lumi()
        what = [w for w in what if w in WHAT]

        def stage(name, total=None):
            if rep:
                rep.stage(name, total)

        if "datasets" in what and (con.blobs or con.records):
            items = [i for i in self.dataset_items() if i["id"] not in st["datasets"]]
            stage(f"datasets: {len(items)} new item(s)", len(items) or None)
            if con.blobs and items:
                files = []
                for i in items:
                    files.append((i["key"], i["path"]))
                    sc = sidecar_path(i["path"])
                    if sc.exists():
                        files.append((i["key"] + ".json", sc))
                con.put_many(files, progress=(lambda n: rep(min(n, len(items)))) if rep else None)
                res["uploaded"] += len(files)
            if con.records and items:
                for fam in ("LumiImageGen", "LumiAudio", "LumiChat"):
                    rows = [{"id": i["id"], "family": fam, "key": i["key"], **i["meta"]} for i in items
                            if i["family"] == fam]
                    if rows:
                        res["records"] += con.upsert_records("dataset_items", rows)
            for i in items:
                st["datasets"][i["id"]] = time.time()
            self._save_state(conn_id, st)
        elif "datasets" in what:
            res["skipped"].append("datasets (not supported by this provider)")

        if "models" in what and (con.blobs or con.records):
            vers = [v for fam in ("LumiAudio", "LumiImageGen", "LumiChat") for v in lumi.registry.versions(fam)
                    if v.name not in st["models"]]
            stage(f"models: {len(vers)} new version(s)", len(vers) or None)
            for n, v in enumerate(vers):
                if con.blobs:
                    with tempfile.TemporaryDirectory() as td:
                        zp = Path(td) / f"{v.name}.zip"
                        with zipfile.ZipFile(zp, "w", zipfile.ZIP_STORED) as z:
                            for p in v.path.rglob("*"):
                                if p.is_file():
                                    z.write(p, p.relative_to(v.path).as_posix())
                        con.put(f"models/{v.family}/{v.name}.zip", zp)
                    res["uploaded"] += 1
                if con.records:
                    res["records"] += con.upsert_records("models", [{"id": v.name, **v.meta}])
                st["models"][v.name] = time.time()
                self._save_state(conn_id, st)
                if rep:
                    rep(n + 1)
        elif "models" in what:
            res["skipped"].append("models (not supported by this provider)")

        if "vectors" in what:
            pts, dim = self.rag_points()
            if con.vectors:
                new = [p for p in pts if p["id"] not in st["vectors"]]
                stage(f"RAG memory: {len(new)} new chunk(s) (dim {dim})", len(new) or None)
                if new:
                    res["vectors"] += con.upsert_vectors(new, dim)
                for p in new:
                    st["vectors"][p["id"]] = 1
                self._save_state(conn_id, st)
            elif con.blobs and pts:
                stage("RAG memory: uploading a SQLite snapshot")
                with tempfile.TemporaryDirectory() as td:
                    snap = Path(td) / "rag.sqlite3"
                    src = self.ctx.rag()._conn()
                    dst = sqlite3.connect(snap)
                    src.backup(dst)
                    dst.close()
                    con.put("rag/latest.sqlite3", snap)
                res["uploaded"] += 1
            elif not con.vectors and not con.blobs:
                res["skipped"].append("RAG vectors (not supported by this provider)")

        if "compares" in what and con.records:
            from ..lumi.compare import list_compares
            recs = [r for r in list_compares(lumi, 10 ** 6) if r.get("id") not in st["compares"]]
            if recs:
                res["records"] += con.upsert_records("compares", recs)
            for r in recs:
                st["compares"][r["id"]] = 1
            self._save_state(conn_id, st)

        res["at"] = time.time()
        self.cloud._patch(conn_id, last_sync={k: res[k] for k in ("uploaded", "records", "vectors", "at")})
        return res

    # ------------------------------------------------------------ pull
    def pull_models(self, conn_id: str, rep=None) -> dict:
        """Download Lumi model zips that exist in the cloud but not locally (e.g. trained on another PC)."""
        con = self.cloud.connector(conn_id)
        if not con.blobs:
            raise ValueError("this provider stores metadata only; model files need a storage provider")
        st = self.state(conn_id)
        lumi = self.ctx.lumi()
        mine = {f"models/{v.family}/{v.name}.zip" for fam in ("LumiAudio", "LumiImageGen", "LumiChat")
                for v in lumi.registry.versions(fam) if v.name in st["models"]}
        keys = [o["key"] for o in con.list("models/") if o["key"].endswith(".zip")]
        todo = [k for k in keys if k not in mine and k not in st["pulled"]]
        if rep:
            rep.stage(f"pulling {len(todo)} model version(s)", len(todo) or None)
        got = []
        for n, k in enumerate(todo):
            with tempfile.TemporaryDirectory() as td:
                zp = con.get(k, Path(td) / Path(k).name)
                v = lumi.registry.import_zip(zp, activate=False)
            st["pulled"][k] = v.name
            st["models"][v.name] = time.time()
            self._save_state(conn_id, st)
            got.append(v.name)
            if rep:
                rep(n + 1)
        return {"pulled": got, "available": len(keys)}
