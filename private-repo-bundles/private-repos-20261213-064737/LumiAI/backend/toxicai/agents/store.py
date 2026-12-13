"""Agent specs + per-agent state on disk: <agents root>/<id>/{agent.json, memory.json, scratchpad.md, log.jsonl,
workspace/}. The agents root is ~/LumiAI/agents (next to the data folder). Global settings + action log live at
the root (settings.json, actions.jsonl)."""
from __future__ import annotations

import json
import re
import threading
import time
import uuid
from pathlib import Path

ALL_TOOLS = ["web_search", "web_fetch", "browser", "files", "shell", "pc_screenshot", "pc_mouse", "pc_keyboard",
             "generate_image", "tts", "notify_grim", "spawn_agent", "request_action", "social"]
ALWAYS = ["remember", "note", "finish"]
DEFAULT_TOOLS = ["web_search", "web_fetch", "files", "notify_grim"]
SCHEDULES = ("once", "interval", "daily", "trigger", "manual")
TRIGGERS = ("private_message", "stream_start", "stream_end")
LOCAL_MODELS = ("auto", "qwen3b", "qwen7b", "lumichat")
MODELS = LOCAL_MODELS  # back-compat
DEFAULT_SETTINGS = {"kill": False, "pc_control": False, "model": "local:auto", "pause_while_live": True,
                    "max_depth": 2, "max_children": 3, "max_agents": 50, "max_steps": 12,
                    "approval_timeout_min": 30}


def _valid_model(v: str) -> str:
    v = str(v or "local:auto").strip()[:120]
    if v in LOCAL_MODELS:
        return f"local:{v}" if v != "auto" else "local:auto"
    if v.startswith("local:"):
        rest = v.split(":", 1)[1]
        return v if rest in LOCAL_MODELS or rest.startswith("lumichat") else "local:auto"
    if ":" in v:
        pid, _rest = v.split(":", 1)
        from .providers import PROVIDERS
        if pid in PROVIDERS and _rest:
            return v
    if v.startswith("lumichat"):
        return f"local:{v}"
    return "local:auto"



def agents_root(ctx) -> Path:
    r = Path(ctx.paths.root)
    return (r.parent / "agents") if r.name == "data" else (r / "agents")


def slug(s: str) -> str:
    return re.sub(r"[^a-z0-9]+", "-", (s or "").lower()).strip("-")[:40] or "agent"


class Store:
    def __init__(self, root: Path):
        self.root = Path(root)
        self.root.mkdir(parents=True, exist_ok=True)
        self._lock = threading.RLock()

    # ---------- settings ----------
    def settings(self) -> dict:
        try:
            d = json.loads((self.root / "settings.json").read_text("utf-8"))
        except (OSError, ValueError):
            d = {}
        return {k: d.get(k, v) for k, v in DEFAULT_SETTINGS.items()}

    def save_settings(self, patch: dict) -> dict:
        with self._lock:
            s = self.settings()
            for k, v in (patch or {}).items():
                if k not in DEFAULT_SETTINGS:
                    continue
                d = DEFAULT_SETTINGS[k]
                if isinstance(d, bool):
                    s[k] = bool(v)
                elif isinstance(d, int):
                    lim = {"max_depth": (0, 4), "max_children": (0, 10), "max_agents": (1, 500), "max_steps": (2, 40),
                           "approval_timeout_min": (1, 1440)}[k]
                    s[k] = max(lim[0], min(lim[1], int(v)))
                elif k == "model":
                    s[k] = _valid_model(v)
            (self.root / "settings.json").write_text(json.dumps(s, indent=2), "utf-8")
            return s

    # ---------- agents ----------
    def dir(self, aid: str) -> Path:
        if not re.fullmatch(r"[a-z0-9-]{1,60}", aid or ""):
            raise ValueError("bad agent id")
        return self.root / aid

    def workspace(self, aid: str) -> Path:
        p = self.dir(aid) / "workspace"
        p.mkdir(parents=True, exist_ok=True)
        return p

    def list(self) -> list[dict]:
        out = []
        for f in sorted(self.root.glob("*/agent.json")):
            try:
                out.append(json.loads(f.read_text("utf-8")))
            except (OSError, ValueError):
                continue
        return sorted(out, key=lambda a: a.get("created", 0))

    def get(self, aid: str) -> dict | None:
        try:
            return json.loads((self.dir(aid) / "agent.json").read_text("utf-8"))
        except (OSError, ValueError):
            return None

    def put(self, a: dict) -> dict:
        with self._lock:
            d = self.dir(a["id"])
            d.mkdir(parents=True, exist_ok=True)
            tmp = d / "agent.json.tmp"
            tmp.write_text(json.dumps(a, indent=2), "utf-8")
            tmp.replace(d / "agent.json")
            return a

    def update(self, aid: str, **kw) -> dict | None:
        with self._lock:
            a = self.get(aid)
            if a is None:
                return None
            a.update(kw)
            return self.put(a)

    def new_id(self, name: str) -> str:
        return f"{slug(name)[:30]}-{uuid.uuid4().hex[:6]}"

    def delete(self, aid: str) -> bool:
        import shutil
        d = self.dir(aid)
        if not d.is_dir():
            return False
        shutil.rmtree(d)
        return True

    # ---------- memory / scratchpad ----------
    def memory(self, aid: str) -> list[dict]:
        try:
            return json.loads((self.dir(aid) / "memory.json").read_text("utf-8"))
        except (OSError, ValueError):
            return []

    def remember(self, aid: str, note: str) -> int:
        with self._lock:
            m = self.memory(aid)
            note = note.strip()[:400]
            if note and not any(x["note"] == note for x in m):
                m.append({"t": time.time(), "note": note})
            m = m[-60:]
            (self.dir(aid) / "memory.json").write_text(json.dumps(m, indent=1), "utf-8")
            return len(m)

    def scratch(self, aid: str) -> str:
        try:
            return (self.dir(aid) / "scratchpad.md").read_text("utf-8")
        except OSError:
            return ""

    def add_scratch(self, aid: str, text: str):
        with self._lock:
            with open(self.dir(aid) / "scratchpad.md", "a", encoding="utf-8") as f:
                f.write(f"- [{time.strftime('%m-%d %H:%M')}] {text.strip()[:600]}\n")
            p = self.dir(aid) / "scratchpad.md"
            lines = p.read_text("utf-8").splitlines()
            if len(lines) > 200:
                p.write_text("\n".join(lines[-200:]) + "\n", "utf-8")

    # ---------- logs ----------
    def log(self, aid: str, typ: str, **kw):
        rec = {"t": time.time(), "type": typ, **kw}
        line = json.dumps(rec, ensure_ascii=False, default=str)
        with self._lock:
            try:
                with open(self.dir(aid) / "log.jsonl", "a", encoding="utf-8") as f:
                    f.write(line + "\n")
            except OSError:
                pass
            with open(self.root / "actions.jsonl", "a", encoding="utf-8") as f:
                f.write(json.dumps({"agent": aid, **rec}, ensure_ascii=False, default=str) + "\n")
        return rec

    def logs(self, aid: str, n: int = 200, run: str = "") -> list[dict]:
        try:
            lines = (self.dir(aid) / "log.jsonl").read_text("utf-8").splitlines()
        except OSError:
            return []
        out = []
        for l in lines[-(n * 4 if run else n):]:
            try:
                r = json.loads(l)
            except ValueError:
                continue
            if not run or r.get("run") == run:
                out.append(r)
        return out[-n:]
