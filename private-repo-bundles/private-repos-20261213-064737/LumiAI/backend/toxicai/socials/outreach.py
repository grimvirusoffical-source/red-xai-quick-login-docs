"""Subscriber outreach: find creators who sell subscriptions, and invite a few of them, with grim's approval.

Every anti-spam rule lives in ``check_send`` and runs again right before each message goes out:
  1. grim approved the person, AND grim approved this exact personalized message (hash-locked; an edit
     after approval voids it)
  2. one invite per person, ever, deduped across platforms (profile handles + linked pages = one identity)
  3. no follow-ups unless grim turned them on, and then at most one, inside the reply window
  4. a permanent do-not-contact list: declined, blocked, said stop, or no answer within 14 days
  5. a daily cap per sending account (default 10, max 25) and randomized spacing between messages
  6. every message says it's from an AI agent and carries an opt-out; the invite URL is a setting
  7. a site that rate-limits pauses that account for a day
Discovery reads public pages only (robots.txt respected through private_web), never DMs, follower lists behind a
login, emails or anything private, and stores only public profile fields.
"""
from __future__ import annotations

import difflib
import hashlib
import json
import random
import re
import threading
import time
import urllib.parse
import uuid

DAY = 86400.0
DEFAULT_SETTINGS = {"invite_url": "", "include_musicians": True, "daily_cap": 10, "followups_enabled": False,
                    "min_gap_min": 6, "max_gap_min": 20, "reply_window_days": 14, "followup_after_days": 5,
                    "queries": ["site:patreon.com creator", "site:ko-fi.com membership",
                                "\"paid members\" creator", "twitch affiliate subscribe"]}
CAP_MAX = 25
DISCLOSURE = re.compile(r"(?i)\bAI agent\b")
OPT_OUT = re.compile(r"(?i)\breply\s+stop\b|\bopt[ -]?out\b|\bunsubscribe\b")
STOP_WORDS = re.compile(r"(?i)^\s*(stop|unsubscribe|no thanks|no thank you|not interested|leave me alone|"
                        r"don'?t (message|contact|dm) me|remove me|go away|block(ed)?)\b")
OPT_OUT_LINE = "Not interested? Reply STOP and you'll never hear from me again."

SUB_SIGNS = {
    "patreon": (re.compile(r"(?i)patreon\.com/(?!join\b|login\b)[\w.-]+"), "Patreon page"),
    "onlyfans": (re.compile(r"(?i)onlyfans\.com/[\w.-]+"), "OnlyFans link"),
    "twitch_subs": (re.compile(r"(?i)twitch\.tv/(subs/)?[\w]+.*?\b(sub(scribe|s)?)\b|\btwitch (affiliate|partner)\b"),
                    "sells Twitch subs"),
    "x_subs": (re.compile(r"(?i)(x|twitter)\.com/[\w]+/(creator-)?subscriptions|\bsubscribe on x\b"),
               "X paid subscriptions"),
    "youtube_members": (re.compile(r"(?i)youtube\.com/(@[\w.-]+|channel/[\w-]+)/join|\bchannel member(ship)?s?\b"),
                        "YouTube memberships"),
    "kofi": (re.compile(r"(?i)ko-fi\.com/[\w]+"), "Ko-fi membership"),
    "bmc": (re.compile(r"(?i)buymeacoffee\.com/[\w]+"), "Buy Me a Coffee membership"),
}
MUSIC_LINKS = re.compile(r"(?i)open\.spotify\.com/artist|spotify\.com/artist|soundcloud\.com/[\w-]+|"
                         r"[\w-]+\.bandcamp\.com|bandcamp\.com/|music\.apple\.com/")
MUSIC_WORDS = re.compile(r"(?i)\b(musician|producer|singer|songwriter|rapper|band|dj|beatmaker|composer|"
                         r"vocalist|guitarist|drummer|new single|my album|ep out)\b")
EST = re.compile(r"(?i)([\d][\d.,]*)\s*([km])?\+?\s*(paid members|patrons|members|subscribers|subs)\b")
URL = re.compile(r"https?://[^\s\"'<>)]+")
PROFILE_HOSTS = ("patreon.com", "onlyfans.com", "ko-fi.com", "buymeacoffee.com", "twitch.tv", "youtube.com",
                 "x.com", "twitter.com", "instagram.com", "tiktok.com", "threads.net", "bsky.app", "reddit.com",
                 "linktr.ee", "soundcloud.com", "open.spotify.com")


class OutreachBlocked(RuntimeError):
    pass


def _num(s: str, suffix: str | None) -> int:
    v = float(s.replace(",", ""))
    return int(v * {"k": 1_000, "m": 1_000_000}.get((suffix or "").lower(), 1))


def classify(bio: str = "", links=(), text: str = "", platform: str = "") -> dict:
    """Public-profile signals only: which subscriptions they sell, whether they look like a musician, and
    the public subscriber / patron count if the page shows one."""
    links = [str(l) for l in (links or [])]
    blob = " \n".join([bio or "", text or "", *links])
    subs, reasons = [], []
    for k, (rx, label) in SUB_SIGNS.items():
        if rx.search(blob):
            subs.append(k)
            reasons.append(label)
    if platform == "twitch" and "twitch_subs" not in subs and re.search(r"(?i)\bsub(scribe|s)?\b", blob):
        subs.append("twitch_subs")
        reasons.append("sells Twitch subs")
    music_link = MUSIC_LINKS.search(blob)
    musician = bool(music_link or MUSIC_WORDS.search(bio or ""))
    if musician:
        reasons.append("musician (" + (music_link.group(0).split("/")[0] if music_link else "bio") + ")")
    est = None
    m = EST.search(blob)
    if m:
        est = {"count": _num(m.group(1), m.group(2)), "what": m.group(3).lower()}
    return {"sub_platforms": subs, "musician": musician, "reason": "; ".join(reasons), "sub_estimate": est}


def norm_url(u: str) -> str | None:
    try:
        p = urllib.parse.urlsplit(u.strip())
    except ValueError:
        return None
    host = (p.hostname or "").lower()
    host = host[4:] if host.startswith("www.") else host
    host = "x.com" if host == "twitter.com" else host
    path = p.path.rstrip("/").lower()
    if not host or not path or not any(host == h or host.endswith("." + h) for h in PROFILE_HOSTS):
        return None
    segs = [x for x in path.split("/") if x]
    if host == "bsky.app" and segs[:1] == ["profile"] and len(segs) > 1:
        return f"{host}/profile/{segs[1]}"
    if host == "patreon.com" and segs[:1] == ["c"] and len(segs) > 1:
        segs = segs[1:]
    first = segs[0] if segs else ""
    if first in GENERIC:
        return None
    if host.endswith("bandcamp.com"):
        return host
    if host == "youtube.com" and first in ("channel", "c", "user"):
        return f"{host}/{'/'.join(path.split('/')[1:3])}"
    if host == "open.spotify.com":
        return f"{host}/{'/'.join(path.split('/')[1:3])}"
    if host == "reddit.com" and first in ("user", "u"):
        return f"{host}/user/{path.split('/')[2]}" if path.count("/") >= 2 else None
    return f"{host}/{first.lstrip('@')}" if first else None


GENERIC = {"p", "reel", "reels", "status", "watch", "i", "intent", "share", "home", "explore", "search",
           "hashtag", "login", "signup", "join", "settings", "messages", "shorts", "results", "r", "directory"}

HOST_OF = {"x": "x.com", "instagram": "instagram.com", "tiktok": "tiktok.com", "youtube": "youtube.com",
           "twitch": "twitch.tv", "threads": "threads.net", "bluesky": "bsky.app", "reddit": "reddit.com",
           "patreon": "patreon.com"}


def identity_keys(platform: str, handle: str, url: str = "", links=()) -> list[str]:
    """One person = every public profile they link. Overlap on any key means it's the same person."""
    keys = set()
    h = (handle or "").strip().lstrip("@").lower()
    if h and platform:
        host = HOST_OF.get(platform, platform)
        if platform == "reddit":
            keys.add(f"{host}/user/{h}")
        elif platform == "bluesky":
            keys.add(f"{host}/profile/{h}")
        else:
            keys.add(f"{host}/{h}")
    for u in [url, *(links or [])]:
        n = norm_url(u or "")
        if n:
            keys.add(n)
    return sorted(keys)


def finalize(text: str, agent_name: str, invite_url: str) -> str:
    """Make sure the message says it's from an AI agent, carries the invite link and an opt-out."""
    t = re.sub(r"[ \t]+", " ", str(text or "")).strip()
    if invite_url and invite_url not in t:
        t += f"\n\n{invite_url}"
    if not DISCLOSURE.search(t):
        t += f"\n\n— {agent_name}, an AI agent for GRIM-VIRUS"
    if not OPT_OUT.search(t):
        t += f"\n{OPT_OUT_LINE}"
    return t[:1500]


def msg_hash(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


class Outreach:
    def __init__(self, store, queue, clock=time.time, rng=None, search_fn=None, read_fn=None):
        self.store, self.queue = store, queue
        self.clock = clock
        self.rng = rng or random.Random()
        self.search_fn, self.read_fn = search_fn, read_fn
        self._lock = threading.RLock()
        self.dir = store.root / "outreach"
        self.dir.mkdir(parents=True, exist_ok=True)
        queue.outreach = self

    # ---------- files ----------
    def _read(self, name, default):
        try:
            return json.loads((self.dir / name).read_text("utf-8"))
        except (OSError, ValueError):
            return default

    def _write(self, name, data):
        tmp = self.dir / (name + ".tmp")
        tmp.write_text(json.dumps(data, indent=1, ensure_ascii=False), "utf-8")
        tmp.replace(self.dir / name)

    # ---------- settings ----------
    def settings(self) -> dict:
        d = self._read("settings.json", {})
        return {k: d.get(k, v) for k, v in DEFAULT_SETTINGS.items()}

    def save_settings(self, patch: dict) -> dict:
        with self._lock:
            s = self.settings()
            for k, v in (patch or {}).items():
                if k not in DEFAULT_SETTINGS:
                    continue
                if k == "invite_url":
                    v = str(v or "").strip()
                    if v:
                        p = urllib.parse.urlsplit(v)
                        if p.scheme != "https" or not p.hostname:
                            raise ValueError("invite URL must be an https:// link")
                    s[k] = v[:300]
                elif k in ("include_musicians", "followups_enabled"):
                    s[k] = bool(v)
                elif k == "daily_cap":
                    s[k] = max(1, min(CAP_MAX, int(v)))
                elif k in ("min_gap_min", "max_gap_min"):
                    s[k] = max(2, min(240, int(v)))
                elif k == "followup_after_days":
                    s[k] = max(2, min(13, int(v)))
                elif k == "queries":
                    s[k] = [str(q)[:120] for q in (v or [])][:12]
                # reply_window_days is fixed at 14 by the spec; not editable
            if s["max_gap_min"] < s["min_gap_min"]:
                s["max_gap_min"] = s["min_gap_min"]
            self._write("settings.json", s)
            return s

    # ---------- do-not-contact (permanent; there is no remove) ----------
    def dnc(self) -> dict:
        return self._read("dnc.json", {})

    def add_dnc(self, keys, reason: str) -> None:
        with self._lock:
            d = self.dnc()
            for k in keys:
                d.setdefault(k, {"reason": reason, "at": self.clock()})
            self._write("dnc.json", d)

    def is_dnc(self, keys) -> str | None:
        d = self.dnc()
        for k in keys:
            if k in d:
                return d[k]["reason"]
        return None

    # ---------- contacts ----------
    def contacts(self) -> list[dict]:
        return self._read("contacts.json", [])

    def _contacts_for(self, keys) -> list[dict]:
        ks = set(keys)
        return [c for c in self.contacts() if ks & set(c["keys"])]

    # ---------- candidates ----------
    def candidates(self) -> list[dict]:
        return self._read("candidates.json", [])

    def _save_cands(self, cs):
        self._write("candidates.json", cs)

    def get(self, cid: str) -> dict:
        for c in self.candidates():
            if c["id"] == cid:
                return c
        raise KeyError("no such candidate")

    def _update(self, cid: str, **kw) -> dict:
        with self._lock:
            cs = self.candidates()
            for c in cs:
                if c["id"] == cid:
                    c.update(kw)
                    self._save_cands(cs)
                    return c
        raise KeyError("no such candidate")

    def review_list(self) -> list[dict]:
        s = self.settings()
        out = []
        for c in self.candidates():
            if c.get("musician") and not s["include_musicians"]:
                continue
            c = dict(c)
            c["dnc"] = self.is_dnc(c["keys"])
            c["contacted"] = len(self._contacts_for(c["keys"]))
            out.append(c)
        return sorted(out, key=lambda c: -c.get("found_at", 0))

    def add_candidate(self, platform: str, handle: str, url: str, display_name: str = "", bio: str = "",
                      links=(), text: str = "", found_by: str = "") -> dict | None:
        """Add a public profile to the review list if it sells subscriptions. Returns None when skipped."""
        links = [str(l)[:300] for l in (links or [])][:30]
        cls = classify(bio, links, text, platform)
        if not cls["sub_platforms"]:
            return None
        if cls["musician"] and not self.settings()["include_musicians"]:
            return None
        keys = identity_keys(platform, handle, url, links)
        if not keys:
            return None
        with self._lock:
            cs = self.candidates()
            for c in cs:                       # same person on another site: merge, never a second entry
                if set(c["keys"]) & set(keys):
                    c["keys"] = sorted(set(c["keys"]) | set(keys))
                    c["sub_platforms"] = sorted(set(c["sub_platforms"]) | set(cls["sub_platforms"]))
                    c["also_on"] = sorted(set(c.get("also_on", [])) | {platform} - {c["platform"]})
                    self._save_cands(cs)
                    return c
            c = {"id": uuid.uuid4().hex[:10], "platform": platform, "handle": (handle or "").lstrip("@")[:60],
                 "display_name": str(display_name or handle)[:80], "url": str(url)[:300],
                 "bio": re.sub(r"\s+", " ", bio or "")[:300], "links": links[:12], **cls, "keys": keys,
                 "status": "new", "person_approved": False, "found_by": found_by, "found_at": self.clock()}
            cs.append(c)
            self._save_cands(cs)
        return c

    def discover(self, found_by: str = "", limit: int = 20) -> dict:
        """Search public pages for creators who sell subscriptions. Only public pages allowed by robots.txt."""
        from ..vtuber import private_web as pw
        search = self.search_fn or (lambda q: pw.search(q, n=8))
        read = self.read_fn or (lambda u: pw.read(u, 4000) if pw.allowed(u) else {"error": "robots"})
        added, seen = [], set()
        for q in self.settings()["queries"]:
            for h in search(q) or []:
                u = h.get("url") or ""
                if not u.startswith("https://") or u in seen:
                    continue
                seen.add(u)
                r = read(u) or {}
                if r.get("error"):
                    continue
                text = r.get("text") or ""
                plat, handle = self._platform_handle(u)
                c = self.add_candidate(plat, handle, u, h.get("title") or handle, h.get("snippet") or "",
                                       URL.findall(text)[:30], text[:4000], found_by)
                if c:
                    added.append(c["id"])
                if len(added) >= limit:
                    break
            if len(added) >= limit:
                break
        if found_by:
            try:
                self.store.log(found_by, "social", action="discover", found=len(added))
            except Exception:
                pass
        return {"added": added, "checked": len(seen)}

    @staticmethod
    def _platform_handle(u: str) -> tuple[str, str]:
        n = norm_url(u) or ""
        host, _, h = n.partition("/")
        rev = {v: k for k, v in HOST_OF.items()}
        return rev.get(host, host.split(".")[0] or "web"), h.split("/")[-1]

    # ---------- grim's decisions ----------
    def approve_person(self, cid: str, approve: bool = True) -> dict:
        c = self.get(cid)
        if self.is_dnc(c["keys"]):
            raise OutreachBlocked("on the do-not-contact list")
        return self._update(cid, person_approved=bool(approve), status="approved" if approve else "rejected")

    def draft(self, cid: str, agent_id: str, platform: str, text: str, kind: str = "invite") -> dict:
        """An agent's personalized draft goes to the Approvals queue. Nothing is sent yet."""
        c = self.get(cid)
        s = self.settings()
        if not c.get("person_approved"):
            raise OutreachBlocked("grim hasn't approved this person yet")
        if not s["invite_url"]:
            raise OutreachBlocked("set the invite URL in Outreach settings first")
        why = self.is_dnc(c["keys"])
        if why:
            raise OutreachBlocked(f"do-not-contact ({why})")
        if c.get("status") in ("draft_pending", "scheduled"):
            raise OutreachBlocked("a message to this person is already waiting")
        self._check_count(c, kind, s)
        body = str(text or "").strip()
        names = {c.get("handle", "").lower(), (c.get("display_name") or "").lower()} - {""}
        if not any(n in body.lower() for n in names):
            raise OutreachBlocked("draft isn't personalized: mention them by name or handle")
        for prev in self._sent_texts():
            if difflib.SequenceMatcher(None, _core(prev), _core(body)).ratio() > 0.85:
                raise OutreachBlocked("draft is too close to a message already sent; write a personal one")
        a = self.store.get(agent_id) or {"name": agent_id}
        final = finalize(body, a.get("name", agent_id), s["invite_url"])
        it = self.queue.submit(agent_id, platform, "outreach_dm", text=final, target=c["url"],
                               meta={"candidate": cid, "outreach_kind": kind, "who": c["display_name"],
                                     "reason": c.get("reason", "")}, by=agent_id)
        self._update(cid, status="draft_pending", draft_item=it["id"])
        return it

    def refinalize(self, it: dict, text: str) -> str:
        a = self.store.get(it["agent_id"]) or {"name": it["agent_id"]}
        return finalize(text, a.get("name", it["agent_id"]), self.settings()["invite_url"])

    def _sent_texts(self) -> list[str]:
        return [c.get("text", "") for c in self.contacts()]

    def on_draft_approved(self, it: dict) -> None:
        """grim approved the exact text: lock its hash and schedule it into the next free slot."""
        cid = it["meta"]["candidate"]
        self._update(cid, status="scheduled", approved_hash=msg_hash(it["text"]), approved_item=it["id"])
        it["status"] = "scheduled"
        it["send_at"] = self._next_slot(it["agent_id"], it["platform"])
        self.queue._save()
        self.store.log(it["agent_id"], "social", action="outreach_scheduled", platform=it["platform"],
                       item=it["id"], candidate=cid, send_at=it["send_at"])

    def on_draft_denied(self, it: dict) -> None:
        self._update(it["meta"]["candidate"], status="approved")

    # ---------- caps / spacing ----------
    def _account(self, aid, p):
        return f"{aid}:{p}"

    def _pacing(self) -> dict:
        return self._read("pacing.json", {})

    def sent_today(self, aid: str, p: str, now: float | None = None) -> int:
        now = self.clock() if now is None else now
        acct = self._account(aid, p)
        return sum(1 for c in self.contacts() if c["account"] == acct and now - c["sent_at"] < DAY)

    def _next_slot(self, aid, p) -> float:
        pace = self._pacing().get(self._account(aid, p), {})
        return max(self.clock(), pace.get("next_ok", 0))

    def _check_count(self, c: dict, kind: str, s: dict) -> None:
        prior = self._contacts_for(c["keys"])
        invites = [x for x in prior if x["kind"] == "invite"]
        followups = [x for x in prior if x["kind"] == "followup"]
        if kind == "invite":
            if invites:
                raise OutreachBlocked("already invited once (one invite per person, ever)")
        elif kind == "followup":
            if not s["followups_enabled"]:
                raise OutreachBlocked("follow-ups are off")
            if not invites:
                raise OutreachBlocked("no invite to follow up on")
            if followups:
                raise OutreachBlocked("already followed up once")
            if c.get("replied"):
                raise OutreachBlocked("they replied; no follow-up")
            age = self.clock() - invites[0]["sent_at"]
            if age < s["followup_after_days"] * DAY:
                raise OutreachBlocked("too soon for a follow-up")
            if age >= s["reply_window_days"] * DAY:
                raise OutreachBlocked("reply window is over")
        else:
            raise OutreachBlocked(f"unknown outreach kind {kind!r}")

    def check_send(self, it: dict) -> None:
        """Every rule, again, right before a message goes out. Raises OutreachBlocked."""
        s = self.settings()
        now = self.clock()
        cid = (it.get("meta") or {}).get("candidate")
        if it.get("kind") != "outreach_dm" or not cid:
            raise OutreachBlocked("not an outreach message")
        c = self.get(cid)
        if not c.get("person_approved"):
            raise OutreachBlocked("person not approved")
        if c.get("approved_hash") != msg_hash(it["text"]) or c.get("approved_item") != it["id"]:
            raise OutreachBlocked("this exact message wasn't approved")
        why = self.is_dnc(c["keys"])
        if why:
            raise OutreachBlocked(f"do-not-contact ({why})")
        self._check_count(c, it["meta"].get("outreach_kind", "invite"), s)
        if not DISCLOSURE.search(it["text"]) or not OPT_OUT.search(it["text"]):
            raise OutreachBlocked("message must say it's from an AI agent and include an opt-out")
        if not s["invite_url"] or s["invite_url"] not in it["text"]:
            raise OutreachBlocked("message must carry the invite URL from settings")
        acct = self._account(it["agent_id"], it["platform"])
        pace = self._pacing().get(acct, {})
        if now < pace.get("paused_until", 0):
            raise OutreachBlocked("this account is paused after the site asked to slow down")
        if self.sent_today(it["agent_id"], it["platform"], now) >= min(CAP_MAX, s["daily_cap"]):
            raise OutreachBlocked("daily cap reached for this account")
        if now < pace.get("next_ok", 0):
            raise OutreachBlocked("spacing: too soon after the last message")

    def send(self, iid: str) -> dict:
        it = self.queue.items[iid]
        try:
            self.check_send(it)
        except OutreachBlocked as e:
            it["blocked"] = str(e)
            self.queue._save()
            raise
        res = self.queue._execute(it)
        s = self.settings()
        now = self.clock()
        acct = self._account(it["agent_id"], it["platform"])
        with self._lock:
            pacing = self._pacing()
            pace = pacing.setdefault(acct, {})
            if res["status"] == "rate_limited":
                pace["paused_until"] = now + DAY
                it["status"] = "scheduled"
                it["send_at"] = now + DAY
            elif res["status"] == "sent":
                gap = self.rng.uniform(s["min_gap_min"], s["max_gap_min"]) * 60
                pace["next_ok"] = now + gap
                c = self.get(it["meta"]["candidate"])
                cs = self.contacts()
                cs.append({"candidate": c["id"], "keys": c["keys"], "kind": it["meta"].get("outreach_kind", "invite"),
                           "account": acct, "agent": it["agent_id"], "platform": it["platform"], "sent_at": now,
                           "text": it["text"], "item": iid})
                self._write("contacts.json", cs)
                self._update(c["id"], status="invited" if it["meta"].get("outreach_kind") != "followup"
                             else "followed_up", last_sent=now)
            self._write("pacing.json", pacing)
        self.queue._save()
        return dict(it)

    def tick(self) -> list[dict]:
        """Send what's due (scheduler calls this every minute). Blocked items stay put with their reason."""
        self.sweep()
        out = []
        now = self.clock()
        due = sorted((i for i in self.queue.items.values()
                      if i["kind"] == "outreach_dm" and i["status"] == "scheduled" and i.get("send_at", 0) <= now),
                     key=lambda i: i["send_at"])
        for it in due:
            try:
                out.append(self.send(it["id"]))
            except OutreachBlocked as e:
                msg = str(e)
                if msg.startswith(("daily cap", "spacing", "this account is paused")):
                    it["send_at"] = max(now + 60, self._next_slot(it["agent_id"], it["platform"]))
                else:
                    it["status"] = "blocked"
                self.queue._save()
        return out

    # ---------- responses ----------
    def record_response(self, cid: str, kind: str, text: str = "") -> dict:
        """kind: replied | declined | blocked | stop. A reply that says stop/no thanks counts as stop."""
        c = self.get(cid)
        if kind == "replied" and STOP_WORDS.search(text or ""):
            kind = "stop"
        if kind in ("declined", "blocked", "stop"):
            self.add_dnc(c["keys"], kind)
            return self._update(cid, status="do_not_contact", replied=True, response=kind)
        if kind == "replied":
            return self._update(cid, status="replied", replied=True, response="replied")
        raise ValueError("kind must be replied, declined, blocked or stop")

    def sweep(self) -> int:
        """No answer within the reply window (14 days) after the last message = do-not-contact forever."""
        s = self.settings()
        now = self.clock()
        n = 0
        for c in self.candidates():
            if c.get("replied") or not c.get("last_sent"):
                continue
            if now - c["last_sent"] >= s["reply_window_days"] * DAY and not self.is_dnc(c["keys"]):
                self.add_dnc(c["keys"], "no_answer_14d")
                self._update(c["id"], status="do_not_contact", response="no_answer_14d")
                n += 1
        return n


def _core(t: str) -> str:
    t = re.sub(r"https?://\S+", "", t or "").lower()
    t = t.replace(OPT_OUT_LINE.lower(), "")
    t = re.sub(r"—.*an ai agent for grim-virus", "", t)
    return re.sub(r"[^a-z0-9 ]+", "", t).strip()
