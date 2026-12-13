"""Lumi dataset index (data/lumi/lumi.sqlite3): audio clips for LumiAudio and text docs for LumiChat.
Images for LumiImageGen stay in the existing images table (toxicai.sqlite3)."""
from __future__ import annotations

import json
import sqlite3
import threading
import time
from pathlib import Path

SCHEMA = """
CREATE TABLE IF NOT EXISTS audio_clips (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sha256 TEXT UNIQUE NOT NULL,
  path TEXT NOT NULL,
  parent_sha256 TEXT NOT NULL,
  source TEXT NOT NULL,
  source_url TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL,                 -- music | sfx
  start REAL NOT NULL, duration REAL NOT NULL, sample_rate INTEGER NOT NULL,
  bpm REAL, musical_key TEXT,
  tags TEXT NOT NULL DEFAULT '[]',
  caption TEXT NOT NULL DEFAULT '',
  use_for_training INTEGER NOT NULL DEFAULT 1,
  created REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_clips_parent ON audio_clips(parent_sha256);
CREATE TABLE IF NOT EXISTS audio_sources (sha256 TEXT PRIMARY KEY, path TEXT, clips INTEGER, created REAL);
CREATE TABLE IF NOT EXISTS image_hashes (sha256 TEXT PRIMARY KEY, dhash TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS rejects (id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT, source_url TEXT, reason TEXT,
  created REAL);
CREATE TABLE IF NOT EXISTS text_docs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sha256 TEXT UNIQUE NOT NULL,
  path TEXT NOT NULL,
  kind TEXT NOT NULL,                 -- text | chat
  source TEXT NOT NULL,
  source_url TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  chars INTEGER NOT NULL,
  heldout INTEGER NOT NULL DEFAULT 0, -- frozen eval split (perplexity tracking across versions)
  use_for_training INTEGER NOT NULL DEFAULT 1,
  created REAL NOT NULL
);
"""


class LumiStore:
    def __init__(self, path: Path):
        self.path = Path(path)
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self._local = threading.local()
        self._w = threading.Lock()
        with self._conn() as c:
            c.executescript(SCHEMA)

    def _conn(self) -> sqlite3.Connection:
        c = getattr(self._local, "c", None)
        if c is None:
            c = sqlite3.connect(self.path, timeout=30, check_same_thread=False)
            c.row_factory = sqlite3.Row
            c.execute("PRAGMA journal_mode=WAL")
            self._local.c = c
        return c

    # ---------- audio
    def has_audio_source(self, sha: str) -> bool:
        return self._conn().execute("SELECT 1 FROM audio_sources WHERE sha256=?", (sha,)).fetchone() is not None

    def add_audio_source(self, sha: str, path: str, clips: int) -> None:
        with self._w, self._conn() as c:
            c.execute("INSERT OR REPLACE INTO audio_sources VALUES (?,?,?,?)", (sha, path, clips, time.time()))

    def add_clip(self, **f) -> int | None:
        f.setdefault("created", time.time())
        f["tags"] = json.dumps(list(f.get("tags") or []))
        f["use_for_training"] = 1 if f.get("use_for_training", True) else 0
        cols = ",".join(f)
        with self._w, self._conn() as c:
            cur = c.execute(f"INSERT OR IGNORE INTO audio_clips({cols}) VALUES ({','.join('?' * len(f))})", list(f.values()))
            return cur.lastrowid if cur.rowcount else None

    def clips(self, training_only: bool = False, limit: int = 10**7, offset: int = 0) -> list[dict]:
        q = "SELECT * FROM audio_clips" + (" WHERE use_for_training=1" if training_only else "") + \
            " ORDER BY id DESC LIMIT ? OFFSET ?"
        return [dict(r) | {"tags": json.loads(r["tags"])} for r in self._conn().execute(q, (limit, offset))]

    def set_clip_training(self, clip_id: int, use: bool) -> None:
        with self._w, self._conn() as c:
            c.execute("UPDATE audio_clips SET use_for_training=? WHERE id=?", (1 if use else 0, clip_id))

    # ---------- quality bookkeeping
    def dhashes(self) -> list[int]:
        return [int(r[0], 16) for r in self._conn().execute("SELECT dhash FROM image_hashes")]

    def add_dhash(self, sha: str, h: int) -> None:
        with self._w, self._conn() as c:
            c.execute("INSERT OR REPLACE INTO image_hashes VALUES (?,?)", (sha, f"{h:016x}"))

    def add_reject(self, kind: str, url: str, reason: str) -> None:
        with self._w, self._conn() as c:
            c.execute("INSERT INTO rejects(kind,source_url,reason,created) VALUES (?,?,?,?)", (kind, url, reason, time.time()))

    def reject_counts(self) -> dict:
        return {r[0]: r[1] for r in self._conn().execute("SELECT kind, COUNT(*) FROM rejects GROUP BY kind")}

    # ---------- text
    def add_doc(self, **f) -> int | None:
        f.setdefault("created", time.time())
        f["use_for_training"] = 1 if f.get("use_for_training", True) else 0
        f["heldout"] = 1 if f.get("heldout") else 0
        cols = ",".join(f)
        with self._w, self._conn() as c:
            cur = c.execute(f"INSERT OR IGNORE INTO text_docs({cols}) VALUES ({','.join('?' * len(f))})", list(f.values()))
            return cur.lastrowid if cur.rowcount else None

    def docs(self, training_only: bool = False, heldout: bool | None = None, limit: int = 10**7) -> list[dict]:
        q, a = "SELECT * FROM text_docs WHERE 1=1", []
        if training_only:
            q += " AND use_for_training=1"
        if heldout is not None:
            q += " AND heldout=?"
            a.append(1 if heldout else 0)
        q += " ORDER BY id LIMIT ?"
        a.append(limit)
        return [dict(r) for r in self._conn().execute(q, a)]

    def stats(self) -> dict:
        c = self._conn()
        one = lambda q: c.execute(q).fetchone()[0] or 0
        return {"audio_clips": one("SELECT COUNT(*) FROM audio_clips"),
                "audio_training": one("SELECT COUNT(*) FROM audio_clips WHERE use_for_training=1"),
                "audio_seconds": round(one("SELECT SUM(duration) FROM audio_clips WHERE use_for_training=1"), 1),
                "audio_music": one("SELECT COUNT(*) FROM audio_clips WHERE kind='music'"),
                "audio_sfx": one("SELECT COUNT(*) FROM audio_clips WHERE kind='sfx'"),
                "text_docs": one("SELECT COUNT(*) FROM text_docs"),
                "text_training": one("SELECT COUNT(*) FROM text_docs WHERE use_for_training=1 AND heldout=0"),
                "text_heldout": one("SELECT COUNT(*) FROM text_docs WHERE heldout=1"),
                "text_chars": one("SELECT SUM(chars) FROM text_docs WHERE use_for_training=1 AND heldout=0"),
                "rejected": self.reject_counts()}
