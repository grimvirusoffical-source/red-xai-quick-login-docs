"""Creator control: grim's own accounts (and enrolled voice) can command Lumi; everyone else's commands are ignored.

creator_control.json: {accounts: [{platform, username, user_id}], phone, confirm_phrase}
 - Chat: a message counts as the creator only when the platform user ID matches a saved account's user_id.
   Accounts saved without a user_id (platform gives none, e.g. "site") match by exact username and may only run
   non-destructive commands.
 - Voice (talk mode): needs an enrolled-voiceprint match flagged as the creator; destructive commands also need the
   confirm phrase in the same utterance.
Every creator command (accepted or refused) is logged to creator_commands.jsonl."""
from __future__ import annotations

import json
import re
import threading
import time
from pathlib import Path

PLATFORMS = ("twitch", "youtube", "x", "kik", "discord", "site")
DESTRUCTIVE = {"end_stream"}
CMDS = [
    ("end_stream", r"(?:end|stop)\s*(?:the\s*)?stream"),
    ("roam_on", r"(?:start\s*)?(?:free\s*)?roam(?:\s*on|\s*start)?"),
    ("roam_off", r"(?:stop\s*(?:free\s*)?roam|(?:free\s*)?roam\s*(?:off|stop))"),
    ("review", r"review\s+(?P<url>https?://\S+|[\w.-]+\.[a-z]{2,}\S*)"),
    ("evil_on", r"evil(?:\s*mode)?\s*on"),
    ("evil_off", r"evil(?:\s*mode)?\s*off"),
    ("cohost_on", r"co-?host(?:\s*mode)?\s*on"),
    ("cohost_off", r"co-?host(?:\s*mode)?\s*off"),
    ("call_me", r"call\s*me"),
    ("text_me", r"text\s*me(?:\s+(?P<msg>.+))?"),
]
_ORDER = ["end_stream", "roam_off", "roam_on", "review", "evil_on", "evil_off", "cohost_on", "cohost_off",
          "call_me", "text_me"]


def parse(text: str) -> dict | None:
    """'!end stream', 'lumi, call me', '!review example.com', '!text me hi' -> {cmd, arg}. Needs a '!' or 'lumi'
    prefix so normal chatter isn't treated as a command."""
    m = re.match(r"(?is)^\s*(?:!|lumi[,:\s]+)\s*(.+?)\s*[.!]?\s*$", text or "")
    if not m:
        return None
    body = m.group(1)
    pats = dict(CMDS)
    for name in _ORDER:
        mm = re.fullmatch(pats[name], body, re.I | re.S)
        if mm:
            arg = (mm.groupdict().get("url") or mm.groupdict().get("msg") or "").strip()
            return {"cmd": name, "arg": arg[:300]}
    return None


class CreatorControl:
    def __init__(self, root: Path, actions: dict | None = None):
        self.root = Path(root)
        self.file = self.root / "creator_control.json"
        self.log_file = self.root / "creator_commands.jsonl"
        self.actions = actions or {}            # cmd -> callable(arg) -> str
        self._lock = threading.Lock()

    def settings(self) -> dict:
        try:
            d = json.loads(self.file.read_text("utf-8"))
        except Exception:
            d = {}
        return {"accounts": d.get("accounts", []), "phone": d.get("phone", ""),
                "confirm_phrase": d.get("confirm_phrase", "")}

    def save(self, b: dict) -> dict:
        cur = self.settings()
        if "accounts" in b:
            acc = []
            for a in (b.get("accounts") or [])[:40]:
                p = str(a.get("platform", "")).lower()
                if p not in PLATFORMS or not str(a.get("username", "")).strip():
                    continue
                acc.append({"platform": p, "username": str(a["username"]).strip().lstrip("@")[:80],
                            "user_id": str(a.get("user_id") or "").strip()[:64]})
            cur["accounts"] = acc
        if "phone" in b:
            ph = re.sub(r"[^\d+]", "", str(b["phone"] or ""))
            if ph and not re.fullmatch(r"\+\d{8,15}", ph):
                raise ValueError("phone must be +countrycode number")
            cur["phone"] = ph
        if "confirm_phrase" in b:
            cur["confirm_phrase"] = str(b["confirm_phrase"] or "")[:60]
        self.root.mkdir(parents=True, exist_ok=True)
        self.file.write_text(json.dumps(cur, indent=2), "utf-8")
        return cur

    # ---------------- identity ----------------
    def identify(self, platform: str, m: dict) -> str:
        """'strong' (user ID match), 'weak' (username match on an account with no stored ID) or ''."""
        uid = str(m.get("user_id") or "").strip()
        user = str(m.get("user") or "").strip().lstrip("@").lower()
        for a in self.settings()["accounts"]:
            if a["platform"] != platform:
                continue
            if a["user_id"]:
                if uid and uid == a["user_id"]:
                    return "strong"
            elif user and user == a["username"].lower() and not uid:
                return "weak"       # platform gives no IDs: username only, non-destructive commands
        return ""

    def _log(self, rec: dict):
        rec["t"] = time.time()
        with self._lock, open(self.log_file, "a", encoding="utf-8") as f:
            f.write(json.dumps(rec) + "\n")

    def log(self, n: int = 100) -> list[dict]:
        try:
            return [json.loads(l) for l in self.log_file.read_text("utf-8").splitlines()[-n:] if l.strip()]
        except Exception:
            return []

    # ---------------- entry points ----------------
    def on_chat(self, platform: str, m: dict) -> dict | None:
        """Returns None when the text isn't a command. Non-creator commands are ignored (not logged as commands)."""
        c = parse(m.get("text", ""))
        if not c:
            return None
        who = self.identify(platform, m)
        if not who:
            return {"ignored": True}
        if who == "weak" and c["cmd"] in DESTRUCTIVE:
            return self._refuse(c, f"{platform}:{m.get('user')}", "unverified account (no user ID) can't end the stream")
        return self._run(c, f"{platform}:{m.get('user')}", who)

    def on_voice(self, speaker: dict, text: str) -> dict | None:
        """speaker: talk-mode result {is_creator: bool, score: float}. Requires an enrolled voiceprint match."""
        ph = self.settings()["confirm_phrase"].strip().lower()
        said = (text or "").lower()
        confirmed = bool(ph) and ph in said
        c = parse(re.sub(r"[\s,]+", " ", said.replace(ph, " ")) if confirmed else text)
        if not c:
            return None
        if not (speaker or {}).get("is_creator"):
            return {"ignored": True}
        if c["cmd"] in DESTRUCTIVE:
            if not confirmed:
                return self._refuse(c, "voice", "say the confirm phrase with destructive commands")
        return self._run(c, "voice", "voiceprint")

    def _refuse(self, c, src, why):
        self._log({"src": src, **c, "ok": False, "result": why})
        return {"ok": False, "cmd": c["cmd"], "error": why}

    def _run(self, c, src, how) -> dict:
        fn = self.actions.get(c["cmd"])
        if fn is None:
            return self._refuse(c, src, "not available")
        try:
            res = str(fn(c["arg"]) or "ok")[:300]
            ok = True
        except Exception as e:
            res, ok = str(e)[:300], False
        self._log({"src": src, "how": how, **c, "ok": ok, "result": res})
        return {"ok": ok, "cmd": c["cmd"], "result": res}
