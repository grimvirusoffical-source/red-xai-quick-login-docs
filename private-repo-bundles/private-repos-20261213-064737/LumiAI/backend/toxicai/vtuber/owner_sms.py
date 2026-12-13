"""Owner texting: grim texts Lumi's Twilio number, she texts back (LumiChat). Inbound only from the owner number,
Twilio signature verified (fail closed). Replies go back as TwiML <Message> on the same webhook (no extra REST send).

"Don't remember" (off the record): toggle in the app or by texting "off the record" / "on the record". While off,
texts and replies live only in a transient in-RAM context for this conversation; nothing goes to logs, memory, RAG
or training data, and the context is cleared when the record goes back on (or after 30 min idle).
"forget last conversation" (app button or text "forget that"): drops the last conversation from the SMS log +
learning store and clears the context."""
from __future__ import annotations

import hmac
import json
import re
import threading
import time
from pathlib import Path
from xml.sax.saxutils import escape

OFF = re.compile(r"^\s*(off the record|don'?t remember( this)?|incognito)\s*[.!]*\s*$", re.I)
ON = re.compile(r"^\s*(on the record|remember( this)?( again)?)\s*[.!]*\s*$", re.I)
FORGET = re.compile(r"^\s*(forget (that|this|the last conversation|last conversation))\s*[.!]*\s*$", re.I)
IDLE_S = 1800
FINAL = ("delivered", "undelivered", "failed", "read")
ERRORS = {
    "30034": "Carrier blocked it: Lumi's US number isn't registered for A2P 10DLC",
    "30032": "Toll-free number not verified yet",
    "30003": "Your phone was unreachable (off or no signal)",
    "30004": "Blocked by the recipient's phone/carrier",
    "30005": "Unknown or inactive number",
    "30006": "That number can't receive texts (landline?)",
    "30007": "Carrier spam filter blocked it",
    "30008": "Unknown carrier error",
    "21610": "Your phone replied STOP to this number - text START to it",
    "21266": "To and From were the same number",
    "21211": "Invalid 'To' number",
    "21408": "Texting to that country isn't enabled on the Twilio account",
}


def meaning(code) -> str:
    c = str(code or "").strip()
    return ERRORS.get(c, f"Twilio error {c} (see twilio.com/docs/api/errors/{c})") if c and c != "0" else ""
SMS_RULES = ("You are texting with {creator}, your creator, by SMS. Reply like a text: 1-3 short sentences, no emoji "
             "spam, no markdown, under 300 characters.")


def norm_num(n: str) -> str:
    d = re.sub(r"\D", "", n or "")
    return "+" + (d if len(d) != 10 else "1" + d) if d else ""


class OwnerSMS:
    def __init__(self, brain, calls):
        self.brain, self.calls = brain, calls
        self.root = Path(brain.root) / "sms"
        self.root.mkdir(parents=True, exist_ok=True)
        self.file = self.root / "settings.json"
        self.log = self.root / "owner_sms.jsonl"
        self.ctx: list[dict] = []
        self.conv_id, self.last_t = None, 0.0
        self.lock = threading.Lock()
        self.thread_file = self.root / "thread.jsonl"     # UI thread; only written while ON the record
        self.thread: list[dict] = self._load_thread()     # in RAM (off-record messages live only here)
        self.session_file = self.root / "session.json"
        self.delivery: dict = {}                          # last outbound: {sid, status, error_code, t}
        self._dlv_t = 0.0

    # ---- settings ----
    def settings(self) -> dict:
        try:
            s = json.loads(self.file.read_text("utf-8"))
        except (OSError, ValueError):
            s = {}
        return {"enabled": bool(s.get("enabled", False)), "owner_number": s.get("owner_number", ""),
                "off_record": bool(s.get("off_record", False))}

    def save(self, patch: dict) -> dict:
        s = self.settings()
        if "owner_number" in patch:
            n = norm_num(str(patch["owner_number"]))
            if patch["owner_number"] and len(n) < 11:
                raise ValueError("owner number must be a full phone number, e.g. +13525550123")
            s["owner_number"] = n
        for k in ("enabled", "off_record"):
            if k in patch:
                s[k] = bool(patch[k])
        if "off_record" in patch and not s["off_record"]:
            self._clear()
            self.thread = [m for m in self.thread if not m.get("off")]   # off-record lines vanish when the record is back on
        self.file.write_text(json.dumps(s, indent=2), "utf-8")
        return self.status()

    def status(self) -> dict:
        s = self.settings()
        return {**s, "owner_number": (s["owner_number"][:-4].replace(s["owner_number"][2:-4], "•" * len(s["owner_number"][2:-4]))
                                      + s["owner_number"][-4:]) if s["owner_number"] else "",
                "mode": "OFF THE RECORD - nothing saved" if s["off_record"] else "On the record - saved to memory/learning",
                "webhook_path": "/api/vtuber/calls/sms", "context_messages": len(self.ctx),
                "session": self.session(), "delivery": self.delivery, "messages": len(self.thread)}

    # ---- webhook ----
    def verify(self, url: str, form: dict, sig: str) -> bool:
        from .calls import twilio_signature
        tok = self.calls._get("auth_token")
        return bool(tok and sig and hmac.compare_digest(twilio_signature(url, form, tok), sig))

    def handle(self, form: dict, dry: bool = False) -> str:
        """dry=True (local test only): build the reply she WOULD text back, touching no thread, memory or context."""
        if dry:
            ctx, conv, last = list(self.ctx), self.conv_id, self.last_t
            thread, saved = list(self.thread), self._add
            self._add = lambda *a, **k: {}
            rem, self._remember = self._remember, lambda *a, **k: None
            try:
                return self._handle(form)
            finally:
                self.ctx, self.conv_id, self.last_t, self.thread = ctx, conv, last, thread
                self._add, self._remember = saved, rem
        return self._handle(form)

    def _handle(self, form: dict) -> str:
        s = self.settings()
        frm = norm_num(str(form.get("From", "")))
        body = str(form.get("Body", ""))[:1600].strip()
        if not s["enabled"] or not s["owner_number"] or frm != s["owner_number"]:
            return self._xml("")                         # not the owner: silently ignore, nothing stored
        with self.lock:
            if time.time() - self.last_t > IDLE_S:
                self._clear()
            self.last_t = time.time()
            if OFF.match(body):
                self.save({"off_record": True})
                return self._xml("Off the record. I won't remember any of this. Text 'on the record' to switch back.")
            if ON.match(body):
                self.save({"off_record": False})
                return self._xml("Back on the record. I'm remembering again.")
            if FORGET.match(body):
                n = self.forget_last()
                return self._xml(f"Done, forgot our last conversation ({n} messages).")
            self._add("grim", body)
            reply = self._reply(body)
            if not self.settings()["off_record"]:
                self._remember(body, reply)
            m = self._add("lumi", reply, via="twiml", status="sending")
            self._touch_session()
            pub = self.calls._get("public_url")
            act = f"{pub}/api/vtuber/calls/sms/status?m={m.get('id', '')}" if pub and m.get("id") else ""
            return self._xml(reply, act)

    def _reply(self, text: str) -> str:
        from . import safety
        b = self.brain
        c = b.config.get()
        if not safety.check(text, c.get("filter"))["ok"]:
            return safety.SAFE_DEFLECT["normal"]
        sysp = b.system_prompt([]) + "\n\n" + SMS_RULES.format(creator=c.get("creatorName", "grim"))
        try:
            from .knowledge import Knowledge
            kb = Knowledge(b.root).block(text)
            if kb:
                sysp += "\n\n" + kb
        except Exception:
            pass
        self.ctx.append({"role": "user", "content": text})
        out, _ = b._generate([{"role": "system", "content": sysp}] + self.ctx[-12:], 120)
        out = re.sub(r"\s+", " ", out or "").strip()[:320] or "..."
        if safety.floor_violations(out):
            out = safety.SAFE_DEFLECT["normal"]
        self.ctx.append({"role": "assistant", "content": out})
        return out

    def _remember(self, text: str, reply: str):
        if not self.conv_id:
            self.conv_id = time.strftime("%Y%m%d-%H%M%S")
        rec = {"t": time.time(), "conv": self.conv_id, "text": text, "reply": reply}
        with open(self.log, "a", encoding="utf-8") as f:
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")
        try:
            lrn = self.brain.learning()
            lrn.add_text(f"grim (SMS): {text}\nLumi AI: {reply}", source=f"sms:{self.conv_id}", kind="sms")
        except Exception:
            pass

    def _clear(self):
        self.ctx, self.conv_id = [], None

    # ---- conversation thread (shown in the app) ----
    def _load_thread(self) -> list[dict]:
        try:
            return [json.loads(l) for l in self.thread_file.read_text("utf-8").splitlines() if l.strip()][-200:]
        except (OSError, ValueError):
            return []

    def _add(self, who: str, text: str, **kw) -> dict:
        off = self.settings()["off_record"]
        import uuid as _u
        m = {"id": _u.uuid4().hex[:10], "t": time.time(), "who": who, "text": text, **kw}
        if off:
            m["off"] = True                                   # RAM only, never written to disk
        else:
            with open(self.thread_file, "a", encoding="utf-8") as f:
                f.write(json.dumps(m, ensure_ascii=False) + "\n")
        self.thread = (self.thread + [m])[-200:]
        try:
            self.brain.publish({"type": "sms", "who": who, "text": text[:400]})
        except Exception:
            pass
        return m

    def messages(self, n: int = 60) -> list[dict]:
        return self.thread[-n:]

    # ---- texting session (started by the 'Text me' button) ----
    def session(self) -> dict:
        try:
            d = json.loads(self.session_file.read_text("utf-8"))
        except (OSError, ValueError):
            d = {}
        return {"active": bool(d.get("active")), "started": d.get("started"), "last": d.get("last")}

    def _save_session(self, **kw):
        d = {**self.session(), **kw}
        self.session_file.write_text(json.dumps(d), "utf-8")
        return d

    def _touch_session(self):
        if self.session()["active"]:
            self._save_session(last=time.time())

    def end_session(self) -> dict:
        self._save_session(active=False, last=time.time())
        return self.status()

    def owner(self) -> str:
        n = self.settings()["owner_number"]
        if not n:
            try:
                d = json.loads((Path(self.brain.root) / "creator_control.json").read_text("utf-8"))
                n = norm_num(d.get("phone", ""))
            except (OSError, ValueError):
                n = ""
        return n

    def opener(self) -> str:
        """Her first text to grim, in her normal persona (LumiChat)."""
        from . import safety
        b = self.brain
        c = b.config.get()
        creator = c.get("creatorName", "grim")
        sysp = b.system_prompt([]) + "\n\n" + SMS_RULES.format(creator=creator)
        ask = (f"(You're texting {creator} first, out of the blue, to start a text conversation. He pressed the "
               "'Text me' button in your app because he wants to text back and forth with you. Write ONE short, "
               "natural opening text in your own voice: greet him and give him something to reply to. "
               "Text only, no quotes.)")
        try:
            out, _ = b._generate([{"role": "system", "content": sysp}, {"role": "user", "content": ask}], 90)
        except Exception:
            out = ""
        out = re.sub(r"\s+", " ", (out or "").strip().strip('"')).strip()[:300]
        if not out or out.startswith("Ugh, my brain") or "Download a chat model" in out or safety.floor_violations(out):
            out = f"hey {creator}, it's Lumi. you wanted to text? i'm here, what's up?"
        return out

    def text_me(self, dry_run: bool = False, status_callback: str = "") -> dict:
        """Lumi texts the owner first and opens a texting session (replies arrive on the SMS webhook)."""
        to = self.owner()
        if len(to) < 11:
            raise ValueError("save your phone number first (Text me card)")
        msg = self.opener()
        if dry_run:
            return {"dry_run": True, "to": to[:2] + "•" * (len(to) - 6) + to[-4:], "text": msg}
        s = self.settings()
        if not s["enabled"] or s["owner_number"] != to:
            self.save({"enabled": True, "owner_number": to})          # replies from him must be accepted
        res = self.calls.send_sms(to, msg, status_callback=status_callback)
        with self.lock:
            if time.time() - self.last_t > IDLE_S:
                self._clear()
            self.last_t = time.time()
            self.ctx.append({"role": "assistant", "content": msg})
            self._add("lumi", msg, sid=res.get("sid"), via="text_me", status=res.get("status") or "queued",
                      sender=res.get("from", "")[-4:])
        self.delivery = {"id": self.thread[-1].get("id") if self.thread else "", "sid": res.get("sid"),
                         "status": res.get("status") or "queued", "error_code": None, "meaning": "", "t": time.time()}
        self._save_session(active=True, started=time.time(), last=time.time())
        return {"sent": True, "sid": res.get("sid"), "text": msg, **self.status()}

    def on_delivery(self, form: dict, mid: str = ""):
        sid = str(form.get("MessageSid") or form.get("SmsSid") or "")
        st = str(form.get("MessageStatus") or form.get("SmsStatus") or "")
        code = str(form.get("ErrorCode") or "").strip()
        code = "" if code in ("0", "None") else code
        if sid and sid == self.delivery.get("sid") or (mid and mid == self.delivery.get("id")):
            self.delivery.update(status=st, error_code=code or None, meaning=meaning(code), t=time.time())
        for m in self.thread:
            if (sid and m.get("sid") == sid) or (mid and m.get("id") == mid):
                if sid:
                    m["sid"] = sid
                if st:
                    m["status"] = st
                if code:
                    m["error_code"], m["meaning"] = code, meaning(code)
                if m.get("via") == "twiml" or m is self.thread[-1]:
                    self.delivery = {"id": m.get("id"), "sid": m.get("sid"), "status": m.get("status"),
                                     "error_code": m.get("error_code"), "meaning": m.get("meaning", ""), "t": time.time()}
        try:
            self.brain.publish({"type": "sms_status", "sid": sid, "status": st, "error_code": code})
        except Exception:
            pass

    def refresh_delivery(self):
        """Fallback when a status callback can't reach us: ask Twilio about her unfinished texts (max every 10 s)."""
        if time.time() - self._dlv_t < 10:
            return
        self._dlv_t = time.time()
        todo = [m for m in self.thread if m.get("who") == "lumi" and m.get("sid") and m.get("status") not in FINAL][-5:]
        for m in todo:
            try:
                js = self.calls.message(m["sid"])
                if js:
                    self.on_delivery({"MessageSid": m["sid"], "MessageStatus": js.get("status", ""),
                                      "ErrorCode": js.get("error_code") or ""})
            except Exception:
                pass

    def forget_last(self) -> int:
        """Remove the most recent conversation from the SMS log + learning store; clear the context."""
        n = 0
        try:
            rows = [json.loads(l) for l in self.log.read_text("utf-8").splitlines() if l.strip()]
        except OSError:
            rows = []
        conv = self.conv_id or (rows[-1]["conv"] if rows else None)
        if conv:
            keep = [r for r in rows if r.get("conv") != conv]
            n = len(rows) - len(keep)
            self.log.write_text("".join(json.dumps(r, ensure_ascii=False) + "\n" for r in keep), "utf-8")
            try:
                self.brain.learning().forget_source(f"sms:{conv}")
            except Exception:
                pass
        n += len(self.ctx)
        self._clear()
        try:
            rows = [json.loads(l) for l in self.thread_file.read_text("utf-8").splitlines() if l.strip()]
            cut = max([r["t"] for r in rows if r.get("via") == "text_me"] or [0])
            if not cut and rows:
                cut = rows[0]["t"]
            keep = [r for r in rows if r["t"] < cut]
            self.thread_file.write_text("".join(json.dumps(r, ensure_ascii=False) + "\n" for r in keep), "utf-8")
            self.thread = keep[-200:]
        except (OSError, ValueError, KeyError):
            self.thread = []
        return n

    @staticmethod
    def _xml(msg: str, action: str = "") -> str:
        a = f' action="{escape(action)}" method="POST"' if action else ""
        body = f"<Message{a}>{escape(msg)}</Message>" if msg else ""
        return f'<?xml version="1.0" encoding="UTF-8"?><Response>{body}</Response>'
