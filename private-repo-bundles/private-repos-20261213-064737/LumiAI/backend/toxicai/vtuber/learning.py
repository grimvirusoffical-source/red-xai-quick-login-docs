"""Lumi AI learning: an on/off switch (flip it before/after a stream), ingestion of chat, her own explorations
(reviews/browsing), uploaded files of any type and Data & Cloud connections; semantic + hash dedup so nothing
duplicate is stored; memory as a local vector store (SQLite); periodic QLoRA adapter training through the existing
Lumi trainer (single machine). Everything passes the safety floor and PII redaction before it is stored."""
from __future__ import annotations

import hashlib
import json
import math
import re
import sqlite3
import struct
import subprocess
import threading
import time
import zipfile
from pathlib import Path

from . import safety

TEXT_EXT = {".txt", ".md", ".markdown", ".json", ".jsonl", ".csv", ".html", ".htm", ".log", ".yaml", ".yml", ".xml"}
IMAGE_EXT = {".png", ".jpg", ".jpeg", ".webp", ".bmp", ".gif"}
AUDIO_EXT = {".wav", ".mp3", ".flac", ".ogg", ".m4a", ".aac", ".opus"}
VIDEO_EXT = {".mp4", ".mkv", ".mov", ".webm", ".avi"}


def _norm(text: str) -> str:
    t = re.sub(r"[^\w\s]", " ", (text or "").lower())
    return re.sub(r"\s+", " ", t).strip()


def _pack(v):
    return struct.pack(f"{len(v)}f", *v)


def _unpack(b):
    return list(struct.unpack(f"{len(b) // 4}f", b))


def _cos(a, b):
    num = sum(x * y for x, y in zip(a, b))
    da = math.sqrt(sum(x * x for x in a)) or 1.0
    db = math.sqrt(sum(y * y for y in b)) or 1.0
    return num / (da * db)


def default_embed(text: str) -> list[float]:
    try:
        from ..rag.store import _hash_embed
        return _hash_embed(text)
    except Exception:  # pragma: no cover
        v = [0.0] * 256
        for w in _norm(text).split():
            v[int(hashlib.md5(w.encode()).hexdigest(), 16) % 256] += 1.0
        return v


LUMI_LINE = re.compile(r"^(?:Lumi AI|Lumi|lumi):\s*", re.M)


def to_lumichat(L, text: str, source: str, kind: str) -> dict:
    """Route one learned item into the LumiChat dataset. Exchanges ('who: msg\nLumi AI: reply') become chat SFT
    samples in her own voice (short lines would fail the long-text quality filter); notes/reviews become text docs."""
    if kind in ("chat", "sms"):
        m = re.match(r"^(?P<who>[^:\n]{1,40}):\s*(?P<u>.*?)\n(?:Lumi AI|Lumi):\s*(?P<a>.+)$", text.strip(), re.S)
        if not m or len(m["a"].strip()) < 2:
            return {"added": 0}
        conv = {"messages": [{"role": "user", "content": f"{m['who'].strip()}: {m['u'].strip()}"},
                             {"role": "assistant", "content": m["a"].strip()}]}
        return L.ingest_text(json.dumps(conv, ensure_ascii=False), source=f"tentari:{source}", kind="chat",
                             title=source)
    if kind == "text":
        return L.ingest_text(text, source=f"tentari:{source}", kind="text", title=source)
    return {"added": 0}


class LearningStore:
    def __init__(self, root: Path, embed=None, near_dup: float = 0.93, lumi=None, stt=None, chunk: int = 700):
        self.root = Path(root) / "learning"
        self.root.mkdir(parents=True, exist_ok=True)
        self.db = self.root / "memory.sqlite"
        self.state_file = self.root / "state.json"
        self.embed = embed or default_embed
        self.near_dup = near_dup
        self.lumi = lumi              # callable -> Lumi manager (optional), used for QLoRA datasets/training
        self.stt = stt
        self.chunk = chunk
        self._lock = threading.Lock()
        self._backup_at = 0.0
        self._heal_offload_stub()
        with self._conn() as c:
            c.execute("CREATE TABLE IF NOT EXISTS mem (id INTEGER PRIMARY KEY, sha TEXT UNIQUE, text TEXT, source TEXT,"
                      " kind TEXT, vec BLOB, t REAL)")
            c.execute("CREATE TABLE IF NOT EXISTS files (sha TEXT PRIMARY KEY, name TEXT, t REAL)")

    def _conn(self):
        return sqlite3.connect(self.db)

    def _heal_offload_stub(self):
        """Live DBs must stay local. A leftover .lumi-offloaded.json next to memory.sqlite meant sync
        deleted the real DB and left an empty recreated file writing into the void while cloud held
        whatever was last uploaded (often empty). If a local DB file exists, drop the stub so restore
        cannot clobber newer local rows; if only the stub remains, leave it for StorageTiers.ensure_local."""
        stub = Path(str(self.db) + ".lumi-offloaded.json")
        if stub.exists() and self.db.exists():
            try:
                stub.unlink()
            except OSError:
                pass

    def forget_sha(self, sha: str) -> int:
        """Delete one mem row by sha (test/probe cleanup)."""
        with self._lock, self._conn() as c:
            return c.execute("DELETE FROM mem WHERE sha=?", (sha,)).rowcount

    def forget_id(self, mid: int) -> int:
        with self._lock, self._conn() as c:
            return c.execute("DELETE FROM mem WHERE id=?", (int(mid),)).rowcount

    def learn_session(self, source: str, user: str, text: str, reply: str = "", kind: str = "chat") -> dict:
        """On-the-record session turn (streams, free roam, reviews, agents) -> learning memory."""
        line = (f"{user}: {text}" if user else text) + (f"\nLumi AI: {reply}" if reply else "")
        return self.add_text(line, source=source or "session", kind=kind or "chat")

    def request_backup(self, force: bool = False) -> dict:
        """Upload memory.sqlite to the bucket without offloading (debounce 60s unless force)."""
        now = time.time()
        if not force and now - self._backup_at < 60:
            return {"skipped": "debounce"}
        self._backup_at = now
        try:
            from pathlib import Path as _P
            from ..context import AppContext
            from ..storage.tiers import StorageTiers
            data = self.root.parent.parent          # .../data/vtuber/learning -> .../data
            st = StorageTiers(data, AppContext(data).cloud())
            key = None
            for r in st.roots("datasets"):
                if _P(r).resolve() == self.root.resolve():
                    key = st._item_key("datasets", r, self.db)
                    break
            if not key:
                return {"skipped": "learning root not in datasets"}
            try:
                st.pin(key, True)
            except Exception:
                pass
            m = st.upload_item("datasets", key)
            return {"ok": True, "key": key, "files": len(m.get("files") or [])}
        except Exception as e:
            return {"ok": False, "error": f"{type(e).__name__}: {e}"[:200]}

    # ---- switch ----
    def state(self) -> dict:
        try:
            s = json.loads(self.state_file.read_text("utf-8"))
        except Exception:
            s = {}
        s.setdefault("enabled", False)
        s.setdefault("since_train", 0)
        s.setdefault("last_train", None)
        s.setdefault("min_new_for_train", 200)
        s.setdefault("auto_train", True)
        s.setdefault("nightly_hour", 4)          # local hour for the nightly QLoRA run (None = off)
        return s

    def nightly_due(self, now: float | None = None, busy: bool = False) -> bool:
        """True once per night at nightly_hour (local) when auto_train is on, nothing is live/running, and it
        hasn't trained in the last 20 h. maybe_train() still applies the min-new-items rule."""
        s = self.state()
        if busy or not s["auto_train"] or s.get("nightly_hour") is None:
            return False
        now = now or time.time()
        if time.localtime(now).tm_hour != int(s["nightly_hour"]):
            return False
        if now - s.get("last_nightly", 0) < 20 * 3600:
            return False
        return not s["last_train"] or now - s["last_train"] > 20 * 3600

    def nightly_tick(self, busy: bool = False) -> dict | None:
        if not self.nightly_due(busy=busy):
            return None
        s = self.state()
        s["last_nightly"] = time.time()
        self._save_state(s)
        return self.maybe_train()

    def _save_state(self, s):
        self.state_file.write_text(json.dumps(s, indent=2), "utf-8")

    def set_enabled(self, on: bool) -> dict:
        s = self.state()
        was = s["enabled"]
        s["enabled"] = bool(on)
        self._save_state(s)
        res = {"enabled": s["enabled"]}
        if was and not on and s["auto_train"]:                # stream over -> train if there is enough new data
            res["train"] = self.maybe_train()
        return res

    # ---- core: dedup + store ----
    def add_text(self, text: str, source: str = "chat", kind: str = "text", force: bool = False) -> dict:
        if not force and not self.state()["enabled"]:
            return {"stored": 0, "reason": "learning is off"}
        chk = safety.floor_violations(text)
        if chk and set(chk) - {"phone", "email", "gov_id", "card", "street_address"}:
            return {"stored": 0, "reason": f"blocked by safety floor: {chk}"}
        text = safety.redact(text)
        stored = dup = 0
        parts = [text[i:i + self.chunk] for i in range(0, len(text), self.chunk)] or [""]
        with self._lock, self._conn() as c:
            existing = [(r[0], _unpack(r[1])) for r in c.execute("SELECT id, vec FROM mem")]
            for p in parts:
                n = _norm(p)
                if len(n) < 8:
                    continue
                sha = hashlib.sha256(n.encode()).hexdigest()
                if c.execute("SELECT 1 FROM mem WHERE sha=?", (sha,)).fetchone():
                    dup += 1
                    continue
                v = self.embed(p)
                if any(_cos(v, e) >= self.near_dup for _, e in existing):
                    dup += 1
                    continue
                c.execute("INSERT INTO mem (sha, text, source, kind, vec, t) VALUES (?,?,?,?,?,?)",
                          (sha, p, source, kind, _pack(v), time.time()))
                existing.append((None, v))
                stored += 1
        if stored:
            s = self.state()
            s["since_train"] += stored
            self._save_state(s)
            if self.lumi:
                try:
                    to_lumichat(self.lumi(), text, source, kind)
                except Exception:
                    pass
            try:
                self.request_backup()
            except Exception:
                pass
        return {"stored": stored, "duplicates": dup}

    def forget_source(self, source: str) -> int:
        """Delete everything stored from one source (e.g. one SMS conversation). Returns rows removed."""
        with self._lock, self._conn() as c:
            n = c.execute("DELETE FROM mem WHERE source=?", (source,)).rowcount
        return n

    def recall(self, query: str, k: int = 5) -> list[dict]:
        q = self.embed(query)
        with self._conn() as c:
            rows = [(r[0], r[1], r[2], _cos(q, _unpack(r[3]))) for r in c.execute("SELECT text, source, kind, vec FROM mem")]
        rows.sort(key=lambda r: -r[3])
        return [{"text": t, "source": s, "kind": kd, "score": round(sc, 3)} for t, s, kd, sc in rows[:k]]

    def count(self) -> int:
        with self._conn() as c:
            return c.execute("SELECT COUNT(*) FROM mem").fetchone()[0]

    # ---- sources ----
    def learn_chat(self, user: str, text: str, reply: str = "") -> dict:
        line = f"{user}: {text}" + (f"\nLumi AI: {reply}" if reply else "")
        return self.add_text(line, source="chat", kind="chat")

    def learn_exploration(self, title: str, notes: str) -> dict:
        return self.add_text(f"{title}\n{notes}", source="exploration", kind="text")

    def extract(self, path: Path) -> tuple[str, str]:
        """-> (text, kind). Any file type: text, docs, PDFs, images (metadata/tags), audio/video (transcript)."""
        ext = path.suffix.lower()
        if ext in TEXT_EXT:
            body = path.read_text("utf-8", errors="replace")
            if ext in (".html", ".htm", ".xml"):
                body = re.sub(r"<[^>]+>", " ", re.sub(r"(?is)<(script|style).*?</\1>", " ", body))
            return body, "text"
        if ext == ".pdf":
            try:
                return subprocess.run(["pdftotext", "-layout", str(path), "-"], capture_output=True, text=True,
                                      timeout=120).stdout, "doc"
            except Exception as e:
                return "", f"skip: pdftotext unavailable ({e})"
        if ext in (".docx", ".odt", ".pptx", ".xlsx"):
            try:
                with zipfile.ZipFile(path) as z:
                    xml = " ".join(z.read(n).decode("utf-8", "replace") for n in z.namelist()
                                   if n.endswith(".xml") and ("document" in n or "slide" in n or "sheet" in n or n == "content.xml"))
                return re.sub(r"<[^>]+>", " ", xml), "doc"
            except Exception as e:
                return "", f"skip: {e}"
        if ext in IMAGE_EXT:
            try:
                from PIL import Image
                im = Image.open(path)
                desc = f"Image '{path.stem}' {im.size[0]}x{im.size[1]} {im.mode}"
                exif = {k: v for k, v in (im.getexif() or {}).items() if isinstance(v, str)}
                if exif:
                    desc += " exif: " + "; ".join(list(exif.values())[:5])
                return desc, "image"
            except Exception as e:
                return "", f"skip: {e}"
        if ext in AUDIO_EXT | VIDEO_EXT:
            if not self.stt:
                return f"Media file '{path.name}' (no speech-to-text installed)", "media"
            try:
                wav = path
                if ext in VIDEO_EXT or ext != ".wav":
                    wav = self.root / (hashlib.md5(str(path).encode()).hexdigest() + ".wav")
                    subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-i", str(path), "-ac", "1", "-ar", "16000", str(wav)],
                                   check=True, timeout=600)
                r = self.stt.transcribe(Path(wav))
                return (r.get("text", "") if isinstance(r, dict) else str(r)), "media"
            except Exception as e:
                return f"Media file '{path.name}'", f"media (transcript failed: {str(e)[:80]})"
        return "", "skip: unsupported type"

    def learn_file(self, path: Path, force: bool = False) -> dict:
        path = Path(path)
        sha = hashlib.sha256(path.read_bytes()).hexdigest()
        with self._conn() as c:
            if c.execute("SELECT 1 FROM files WHERE sha=?", (sha,)).fetchone():
                return {"file": path.name, "stored": 0, "duplicates": 1, "reason": "same file already learned"}
        text, kind = self.extract(path)
        if kind.startswith("skip") or not text.strip():
            return {"file": path.name, "stored": 0, "reason": kind}
        r = self.add_text(text, source=f"file:{path.name}", kind=kind.split(" ")[0], force=force)
        if r.get("stored") or r.get("duplicates"):
            with self._conn() as c:
                c.execute("INSERT OR IGNORE INTO files VALUES (?,?,?)", (sha, path.name, time.time()))
        if self.lumi and path.suffix.lower() in AUDIO_EXT | VIDEO_EXT | IMAGE_EXT and r.get("stored"):
            try:
                self.lumi().ingest_files([path], source="tentari:upload")
            except Exception:
                pass
        return {"file": path.name, "kind": kind, **r}

    def learn_cloud(self, cloud, conn_id: str, limit: int = 500, kinds=("dataset_items", "tentari_memory")) -> dict:
        """Pull text from a Data & Cloud connection using the keys saved on that page. Tries, in order: a connector
        fetch_texts(), record tables (list_records) and text-like objects in storage (list + get)."""
        import tempfile
        conn = cloud.connector(conn_id)
        stored = dup = seen = 0
        notes = []

        def take(t):
            nonlocal stored, dup, seen
            seen += 1
            r = self.add_text(str(t), source=f"cloud:{conn_id}", kind="text", force=True)
            stored += r.get("stored", 0)
            dup += r.get("duplicates", 0)

        fetch = getattr(conn, "fetch_texts", None)
        if fetch:
            for t in fetch(limit=limit):
                take(t)
        for k in kinds:
            try:
                rows = conn.list_records(k)
            except NotImplementedError:
                notes.append("no record tables")
                break
            except Exception as e:
                notes.append(f"{k}: {str(e)[:80]}")
                continue
            for row in rows[:limit]:
                txt = row.get("text") or row.get("content") or (row.get("meta") or {}).get("caption")
                if txt:
                    take(txt)
        try:
            objs = conn.list("")
        except NotImplementedError:
            objs = []
            notes.append("no object storage")
        except Exception as e:
            objs = []
            notes.append(f"list: {str(e)[:80]}")
        for o in objs[:limit]:
            key = o.get("key") or o.get("name") or ""
            if Path(key).suffix.lower() not in TEXT_EXT | {".pdf", ".docx"}:
                continue
            with tempfile.TemporaryDirectory() as td:
                try:
                    p = conn.get(key, Path(td) / Path(key).name)
                    r = self.learn_file(Path(p), force=True)
                    seen += 1
                    stored += r.get("stored", 0)
                    dup += r.get("duplicates", 0)
                except Exception as e:
                    notes.append(f"{key}: {str(e)[:60]}")
        return {"seen": seen, "stored": stored, "duplicates": dup, "notes": notes[:10]}

    # ---- adapter training ----
    def export_dataset(self, path: Path) -> int:
        n = 0
        with self._conn() as c, open(path, "w", encoding="utf-8") as f:
            for (text,) in c.execute("SELECT text FROM mem WHERE kind IN ('chat','text','doc','media')"):
                f.write(json.dumps({"text": text}, ensure_ascii=False) + "\n")
                n += 1
        return n

    def maybe_train(self, force: bool = False) -> dict:
        s = self.state()
        if not force and s["since_train"] < s["min_new_for_train"]:
            return {"started": False, "reason": f"{s['since_train']}/{s['min_new_for_train']} new items"}
        if not self.lumi:
            return {"started": False, "reason": "trainer unavailable"}
        try:
            r = self.lumi().start_train("LumiChat", {"method": "qlora", "continue_from": "latest"})
        except Exception as e:
            return {"started": False, "reason": str(e)[:200]}
        s["since_train"] = 0
        if r.get("where") == "local":
            s["last_train"] = time.time()
            s["last_result"] = {"t": time.time(), "trained": "started", "run": r.get("run")}
        else:   # no local trainer here: a cloud package was written, nothing was actually trained
            s["last_package"] = time.time()
            s["last_result"] = {"t": time.time(), "trained": False, "where": r.get("where"),
                                "package": r.get("package"), "note": "packaged for cloud; not trained"}
        self._save_state(s)
        return {"started": r.get("where") == "local", **{k: r.get(k) for k in ("where", "run", "continues", "package")}}

    def purge_boilerplate(self) -> int:
        """Drop license/package-metadata files from her memory (they are not knowledge)."""
        from ..lumi.manager import is_boilerplate
        n = 0
        with self._conn() as c:
            for rid, src in c.execute("SELECT id, source FROM mem").fetchall():
                if is_boilerplate(str(src).split(":", 1)[-1]):
                    c.execute("DELETE FROM mem WHERE id=?", (rid,))
                    n += 1
        return n
