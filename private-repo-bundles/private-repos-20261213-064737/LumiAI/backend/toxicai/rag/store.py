"""Local text RAG memory. Uses a SQLite table of chunk embeddings (hashing trick vector — no heavy deps required).
When sentence-transformers is installed and a model is downloaded, uses real embeddings instead.
"""
from __future__ import annotations

import hashlib
import json
import math
import re
import sqlite3
import struct
import threading
import time
from pathlib import Path
from typing import Any


DIM = 256


def _hash_embed(text: str, dim: int = DIM) -> list[float]:
    """Deterministic bag-of-hashed-ngrams embedding (works offline with zero downloads)."""
    vec = [0.0] * dim
    tokens = re.findall(r"[a-z0-9]{2,}", text.lower())
    if not tokens:
        return vec
    for i, tok in enumerate(tokens):
        for n in (tok, " ".join(tokens[i:i+2]), " ".join(tokens[i:i+3])):
            if not n.strip():
                continue
            h = int(hashlib.md5(n.encode()).hexdigest(), 16)
            vec[h % dim] += 1.0
            vec[(h // dim) % dim] -= 0.5
    # L2 normalize
    norm = math.sqrt(sum(v * v for v in vec)) or 1.0
    return [v / norm for v in vec]


def _pack(vec: list[float]) -> bytes:
    return struct.pack(f"{len(vec)}f", *vec)


def _unpack(blob: bytes) -> list[float]:
    n = len(blob) // 4
    return list(struct.unpack(f"{n}f", blob))


def _cos(a: list[float], b: list[float]) -> float:
    return sum(x * y for x, y in zip(a, b))


class RagStore:
    def __init__(self, paths):
        self.path = Path(paths.root) / "rag.sqlite3"
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self._lock = threading.Lock()
        self._local = threading.local()
        with self._conn() as c:
            c.execute("""CREATE TABLE IF NOT EXISTS chunks (
                id INTEGER PRIMARY KEY, doc_id TEXT, chunk_idx INTEGER,
                text TEXT, meta TEXT, emb BLOB, created REAL,
                UNIQUE(doc_id, chunk_idx))""")

    def _conn(self):
        c = getattr(self._local, "conn", None)
        if c is None:
            c = sqlite3.connect(self.path, timeout=30, check_same_thread=False)
            c.row_factory = sqlite3.Row
            self._local.conn = c
        return c

    def _embed(self, text: str) -> list[float]:
        # Prefer sentence-transformers if available + model present
        try:
            from sentence_transformers import SentenceTransformer
            # lazy global
            global _ST
            try:
                _ST
            except NameError:
                _ST = None
            if _ST is None:
                _ST = SentenceTransformer("sentence-transformers/all-MiniLM-L6-v2")
            v = _ST.encode(text, normalize_embeddings=True)
            return [float(x) for x in v]
        except Exception:
            return _hash_embed(text)

    def add_document(self, doc_id: str, text: str, meta: dict[str, Any] | None = None, chunk_size: int = 800) -> int:
        chunks = []
        text = (text or "").strip()
        if not text:
            return 0
        for i in range(0, len(text), chunk_size):
            chunks.append(text[i:i + chunk_size])
        meta = meta or {}
        with self._lock, self._conn() as c:
            for idx, ch in enumerate(chunks):
                emb = _pack(self._embed(ch))
                c.execute(
                    "INSERT OR REPLACE INTO chunks(doc_id,chunk_idx,text,meta,emb,created) VALUES (?,?,?,?,?,?)",
                    (doc_id, idx, ch, json.dumps(meta), emb, time.time()),
                )
        return len(chunks)

    def search(self, query: str, k: int = 5) -> list[dict]:
        q = self._embed(query)
        rows = self._conn().execute("SELECT doc_id, chunk_idx, text, meta, emb FROM chunks").fetchall()
        scored = []
        for r in rows:
            score = _cos(q, _unpack(r["emb"]))
            scored.append((score, r))
        scored.sort(key=lambda x: -x[0])
        out = []
        for score, r in scored[:k]:
            out.append({"score": score, "doc_id": r["doc_id"], "text": r["text"],
                        "meta": json.loads(r["meta"] or "{}")})
        return out

    def count(self) -> int:
        return self._conn().execute("SELECT COUNT(*) FROM chunks").fetchone()[0]
