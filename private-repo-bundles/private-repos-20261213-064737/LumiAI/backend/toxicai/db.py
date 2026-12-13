"""Local SQLite dataset index + library of generated outputs."""
from __future__ import annotations

import json
import sqlite3
import threading
import time
from pathlib import Path
from typing import Any, Iterable

SCHEMA = """
CREATE TABLE IF NOT EXISTS images (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sha256 TEXT UNIQUE NOT NULL,
  path TEXT NOT NULL,
  source TEXT NOT NULL,
  source_url TEXT,
  page_url TEXT,
  license TEXT,
  author TEXT,
  tags TEXT NOT NULL DEFAULT '[]',
  caption TEXT NOT NULL DEFAULT '',
  width INTEGER, height INTEGER,
  rating TEXT,
  use_for_training INTEGER NOT NULL DEFAULT 1,
  created REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_images_source ON images(source);
CREATE TABLE IF NOT EXISTS outputs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  path TEXT NOT NULL,
  kind TEXT NOT NULL,
  prompt TEXT,
  meta TEXT NOT NULL DEFAULT '{}',
  created REAL NOT NULL
);
CREATE TABLE IF NOT EXISTS visited (url TEXT PRIMARY KEY, status INTEGER, fetched REAL);
CREATE TABLE IF NOT EXISTS media (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  sha256 TEXT UNIQUE NOT NULL,
  path TEXT NOT NULL,
  kind TEXT NOT NULL,
  source TEXT NOT NULL,
  source_url TEXT,
  meta TEXT NOT NULL DEFAULT '{}',
  created REAL NOT NULL
);
CREATE TABLE IF NOT EXISTS chat_messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  role TEXT NOT NULL,
  content TEXT NOT NULL,
  meta TEXT NOT NULL DEFAULT '{}',
  created REAL NOT NULL
);
"""


class Database:
    def __init__(self, path: Path):
        self.path = Path(path)
        self._local = threading.local()
        self._write_lock = threading.Lock()
        with self._conn() as c:
            c.executescript(SCHEMA)

    def _conn(self) -> sqlite3.Connection:
        c = getattr(self._local, "conn", None)
        if c is None:
            c = sqlite3.connect(self.path, timeout=30, check_same_thread=False)
            c.row_factory = sqlite3.Row
            c.execute("PRAGMA journal_mode=WAL")
            self._local.conn = c
        return c

    # dataset
    def has_sha(self, sha: str) -> bool:
        return self._conn().execute("SELECT 1 FROM images WHERE sha256=?", (sha,)).fetchone() is not None

    def add_image(self, *, sha256: str, path: str, source: str, source_url: str = "", page_url: str = "",
                  license: str = "", author: str = "", tags: Iterable[str] = (), caption: str = "",
                  width: int | None = None, height: int | None = None, rating: str = "",
                  use_for_training: bool = True) -> int | None:
        with self._write_lock, self._conn() as c:
            cur = c.execute(
                "INSERT OR IGNORE INTO images(sha256,path,source,source_url,page_url,license,author,tags,caption,"
                "width,height,rating,use_for_training,created) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
                (sha256, path, source, source_url, page_url, license, author, json.dumps(list(tags)), caption,
                 width, height, rating, 1 if use_for_training else 0, time.time()))
            return cur.lastrowid if cur.rowcount else None

    def update_tags(self, image_id: int, tags: list[str], caption: str) -> None:
        with self._write_lock, self._conn() as c:
            c.execute("UPDATE images SET tags=?, caption=? WHERE id=?", (json.dumps(tags), caption, image_id))

    def set_training(self, image_id: int, use: bool) -> None:
        with self._write_lock, self._conn() as c:
            c.execute("UPDATE images SET use_for_training=? WHERE id=?", (1 if use else 0, image_id))

    def images(self, limit: int = 200, offset: int = 0, training_only: bool = False,
               search: str = "", source: str = "") -> list[dict[str, Any]]:
        q = "SELECT * FROM images WHERE 1=1"
        args: list[Any] = []
        if source:
            q += " AND source=?"
            args.append(source)
        if training_only:
            q += " AND use_for_training=1"
        if search:
            q += " AND (tags LIKE ? OR caption LIKE ?)"
            args += [f"%{search}%", f"%{search}%"]
        q += " ORDER BY id DESC LIMIT ? OFFSET ?"
        args += [limit, offset]
        rows = self._conn().execute(q, args).fetchall()
        out = []
        for r in rows:
            d = dict(r)
            d["tags"] = json.loads(d["tags"])
            out.append(d)
        return out

    def count_images(self, training_only: bool = False) -> int:
        q = "SELECT COUNT(*) FROM images" + (" WHERE use_for_training=1" if training_only else "")
        return self._conn().execute(q).fetchone()[0]

    def tag_stats(self, top: int = 50) -> list[tuple[str, int]]:
        counts: dict[str, int] = {}
        for (tags,) in self._conn().execute("SELECT tags FROM images"):
            for t in json.loads(tags):
                counts[t] = counts.get(t, 0) + 1
        return sorted(counts.items(), key=lambda kv: -kv[1])[:top]

    # crawler bookkeeping
    def visited(self, url: str) -> bool:
        return self._conn().execute("SELECT 1 FROM visited WHERE url=?", (url,)).fetchone() is not None

    def mark_visited(self, url: str, status: int) -> None:
        with self._write_lock, self._conn() as c:
            c.execute("INSERT OR REPLACE INTO visited(url,status,fetched) VALUES (?,?,?)", (url, status, time.time()))

    # outputs
    def add_output(self, path: str, kind: str, prompt: str, meta: dict[str, Any]) -> int:
        with self._write_lock, self._conn() as c:
            cur = c.execute("INSERT INTO outputs(path,kind,prompt,meta,created) VALUES (?,?,?,?,?)",
                            (path, kind, prompt, json.dumps(meta), time.time()))
            return cur.lastrowid

    def outputs(self, limit: int = 200) -> list[dict[str, Any]]:
        rows = self._conn().execute("SELECT * FROM outputs ORDER BY id DESC LIMIT ?", (limit,)).fetchall()
        return [dict(r) | {"meta": json.loads(r["meta"])} for r in rows]

    def add_media(self, *, sha256: str, path: str, kind: str, source: str, source_url: str = "", meta: dict | None = None) -> int | None:
        with self._write_lock, self._conn() as c:
            cur = c.execute(
                "INSERT OR IGNORE INTO media(sha256,path,kind,source,source_url,meta,created) VALUES (?,?,?,?,?,?,?)",
                (sha256, path, kind, source, source_url, json.dumps(meta or {}), time.time()))
            return cur.lastrowid if cur.rowcount else None

    def media(self, kind: str = "", limit: int = 200) -> list[dict]:
        q = "SELECT * FROM media"
        args: list = []
        if kind:
            q += " WHERE kind=?"
            args.append(kind)
        q += " ORDER BY id DESC LIMIT ?"
        args.append(limit)
        rows = self._conn().execute(q, args).fetchall()
        return [dict(r) | {"meta": json.loads(r["meta"])} for r in rows]

    def add_chat(self, role: str, content: str, meta: dict | None = None) -> int:
        with self._write_lock, self._conn() as c:
            cur = c.execute("INSERT INTO chat_messages(role,content,meta,created) VALUES (?,?,?,?)",
                            (role, content, json.dumps(meta or {}), time.time()))
            return cur.lastrowid

    def chat_history(self, limit: int = 100) -> list[dict]:
        rows = self._conn().execute("SELECT * FROM chat_messages ORDER BY id DESC LIMIT ?", (limit,)).fetchall()
        return list(reversed([dict(r) | {"meta": json.loads(r["meta"])} for r in rows]))
