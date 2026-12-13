"""Prank calls with Lumi (Twilio, outbound only) - with the guardrails the law and decency need.

Flow (no Media Streams; TwiML <Gather input="speech"> loop, Twilio does the callee's speech-to-text):
  start(to) -> Twilio REST Calls.create(From = grim's own Twilio number, Url = <public>/api/vtuber/calls/twiml/<cid>)
  twiml/<cid>  -> her opening line: ALWAYS discloses she's an AI assistant calling on grim's behalf, then <Gather>
  turn/<cid>   -> callee's words: stop/do-not-call request => apologise, add to the do-not-call list, <Hangup/>;
                  otherwise LumiChat replies (safety floor + call rules + grim's pending side-instructions) -> her
                  TTS voice (<Play> of a wav served from the public URL; <Say> fallback) -> <Gather> again
  hangup(cid)  -> REST update Status=completed
Guardrails: AI disclosure first line of every call; immediate end + DNC on any stop request; DNC list checked before
dialling; caller ID is always grim's configured Twilio number (no spoofing, no custom From); no calls to emergency /
short codes; no threats, harassment, impersonating real people/companies/police/emergency services (system rules +
safety floor on every line); max call length; every call logged (transcript) under data/vtuber/calls/.
Credentials (Account SID, auth token or API key+secret, from-number) live in the OS keychain only.
"""
from __future__ import annotations

import base64
import hashlib
import hmac
import json
import re
import secrets as _secrets
import threading
import time
import uuid
from pathlib import Path
from urllib.parse import urlencode
from xml.sax.saxutils import escape

from . import safety

API = "https://api.twilio.com/2010-04-01"
E164 = re.compile(r"^\+[1-9]\d{7,14}$")
BLOCKED_NUMBERS = re.compile(r"^\+?1?(911|112|999|000|988|311|411|611|711|811)$")
STOP = re.compile(r"\b(stop( calling)?|do ?n[o']?t call|don'?t call|never call|remove (me|my number)|take me off|"
                  r"unsubscribe|leave me alone|lose my number|quit calling|no more calls|hang up|go away|"
                  r"not interested|harass(ing|ment)?|i'?ll call the police|reported)\b", re.I)
MAX_TURNS = 30
MAX_SECONDS = 600
CALL_RULES = """You're on a live PHONE CALL as Lumi AI, an AI assistant calling on behalf of {creator}. This is a
lighthearted, harmless prank-style call. Hard rules you never break:
- You already said you're an AI assistant calling for {creator}; if asked again, confirm it honestly.
- Never threaten, harass, insult, scare or pressure anyone. Never ask for money, passwords, codes or personal data.
- Never pretend to be a real person, a real company, the police, a doctor, a bank, the government or emergency services.
- If they want to stop, you stop. Keep every reply short: 1-2 spoken sentences, natural phone talk, no lists, no emoji.
{extra}"""


def _xml(*parts: str) -> str:
    return '<?xml version="1.0" encoding="UTF-8"?><Response>' + "".join(parts) + "</Response>"


def twilio_signature(url: str, params: dict, token: str) -> str:
    data = url + "".join(f"{k}{params[k]}" for k in sorted(params))
    return base64.b64encode(hmac.new(token.encode(), data.encode(), hashlib.sha1).digest()).decode()


class Calls:
    def __init__(self, brain, secrets=None, http=None):
        self.brain = brain
        self._secrets = secrets
        self.http = http
        self.root = Path(brain.root) / "calls"
        self.root.mkdir(parents=True, exist_ok=True)
        self.calls: dict[str, dict] = {}
        self.media: dict = {}              # cid -> MediaCall (real-time Media Streams session)
        self.realtime = True               # full-duplex Media Streams; False = old <Gather> turn-taking
        self.lock = threading.Lock()

    # ---------------- credentials (keychain only) ----------------
    @property
    def secrets(self):
        if self._secrets is None:
            from ..cloudsync.secrets import SecretStore
            self._secrets = SecretStore()
        return self._secrets

    def _get(self, f):
        try:
            return self.secrets.get("twilio", f) or ""
        except Exception:
            return ""

    def save_settings(self, b: dict) -> dict:
        sid = (b.get("account_sid") or "").strip()
        if sid and not re.fullmatch(r"AC[0-9a-fA-F]{32}", sid):
            raise ValueError("Account SID looks like AC + 32 hex characters")
        frm = (b.get("from_number") or "").strip().replace(" ", "")
        if frm and not E164.match(frm):
            raise ValueError("from-number must be your Twilio number in +E.164 format, e.g. +15551234567")
        ks = (b.get("api_key_sid") or "").strip()
        if ks and not re.fullmatch(r"SK[0-9a-fA-F]{32}", ks):
            raise ValueError("API key SID looks like SK + 32 hex characters")
        pub = (b.get("public_url") or "").strip().rstrip("/")
        if pub and not re.match(r"^https://[^\s/]+", pub):
            raise ValueError("public URL must start with https:// (Twilio has to reach it)")
        for f, v in (("account_sid", sid), ("auth_token", (b.get("auth_token") or "").strip()), ("api_key_sid", ks),
                     ("api_key_secret", (b.get("api_key_secret") or "").strip()), ("from_number", frm),
                     ("public_url", pub)):
            if v:
                self.secrets.set("twilio", f, v)
        return self.settings()

    def settings(self) -> dict:
        frm = self._get("from_number")
        return {"account_sid": bool(self._get("account_sid")), "auth_token": bool(self._get("auth_token")),
                "api_key": bool(self._get("api_key_sid") and self._get("api_key_secret")),
                "from_number": (frm[:-4].translate(str.maketrans("0123456789", "•" * 10)) + frm[-4:]) if frm else "",
                "public_url": self._get("public_url"), "configured": self.configured()}

    def configured(self) -> bool:
        return bool(self._get("account_sid") and self._get("from_number") and
                    (self._get("auth_token") or (self._get("api_key_sid") and self._get("api_key_secret"))))

    def _auth(self):
        if self._get("api_key_sid") and self._get("api_key_secret"):
            return (self._get("api_key_sid"), self._get("api_key_secret"))
        return (self._get("account_sid"), self._get("auth_token"))

    def _http(self):
        if self.http is None:
            import requests
            self.http = requests
        return self.http

    # ---------------- do-not-call + log ----------------
    # owner-approved call list: people who consented to be called by Lumi (autonomous calls only go here)
    def _allow_file(self) -> Path:
        return self.root / "allowlist.json"

    def allowlist(self) -> list[str]:
        try:
            return sorted(json.loads(self._allow_file().read_text("utf-8")))
        except (OSError, ValueError):
            return []

    def allow_add(self, num: str) -> list[str]:
        n = self.norm(num)
        if not E164.match(n) or BLOCKED_NUMBERS.match(n.lstrip("+")):
            raise ValueError("enter a full phone number (+country code)")
        s = set(self.allowlist()) | {n}
        self._allow_file().write_text(json.dumps(sorted(s)), "utf-8")
        return sorted(s)

    def allow_remove(self, num: str) -> list[str]:
        s = set(self.allowlist()) - {self.norm(num)}
        self._allow_file().write_text(json.dumps(sorted(s)), "utf-8")
        return sorted(s)

    def _dnc_file(self) -> Path:
        return self.root / "do_not_call.json"

    def dnc(self) -> list[str]:
        try:
            return sorted(json.loads(self._dnc_file().read_text("utf-8")))
        except Exception:
            return []

    def dnc_add(self, num: str, reason: str = "") -> list[str]:
        num = self.norm(num)
        s = set(self.dnc()) | {num}
        self._dnc_file().write_text(json.dumps(sorted(s)), "utf-8")
        self._log({"event": "dnc_add", "to": num, "reason": reason[:200]})
        return sorted(s)

    def dnc_remove(self, num: str) -> list[str]:
        s = set(self.dnc()) - {self.norm(num)}
        self._dnc_file().write_text(json.dumps(sorted(s)), "utf-8")
        return sorted(s)

    def _log(self, row: dict):
        row = {"t": time.time(), **row}
        with open(self.root / "call_log.jsonl", "a", encoding="utf-8") as f:
            f.write(json.dumps(row) + "\n")

    def send_sms(self, to: str, body: str, status_callback: str = "") -> dict:
        """Plain outbound SMS (used only for 'text me' to the creator's own number)."""
        if not self.configured():
            raise RuntimeError("Twilio isn't set up")
        to = self.norm(to)
        if not E164.match(to):
            raise ValueError("bad number")
        if to == self._get("from_number"):
            raise ValueError("that's Lumi's own Twilio number - put YOUR phone number in the Text me card")
        data = {"To": to, "From": self._get("from_number"), "Body": body[:1500]}
        if status_callback:
            data["StatusCallback"] = status_callback
        r = self._http().post(f"{API}/Accounts/{self._get('account_sid')}/Messages.json", auth=self._auth(), timeout=30,
                              data=data)
        js = r.json() if hasattr(r, "json") else {}
        if getattr(r, "status_code", 200) >= 300:
            raise RuntimeError(f"Twilio refused the SMS: {str(js.get('message') or js)[:200]}")
        self._log({"event": "sms_out", "to": to[-4:]})
        return {"sid": js.get("sid"), "to": to, "status": js.get("status"), "from": data["From"]}

    # ---------------- sending number (10DLC vs toll-free) ----------------
    TOLLFREE = re.compile(r"^\+1(800|888|877|866|855|844|833)\d{7}$")

    def numbers(self) -> list[dict]:
        """Every number on the Twilio account (read-only) with toll-free verification state."""
        h, acct, a = self._http(), self._get("account_sid"), self._auth()
        nums = (h.get(f"{API}/Accounts/{acct}/IncomingPhoneNumbers.json", params={"PageSize": 100}, auth=a,
                      timeout=20).json() or {}).get("incoming_phone_numbers") or []
        tfv = {}
        try:
            for v in (h.get("https://messaging.twilio.com/v1/Tollfree/Verifications", params={"PageSize": 50}, auth=a,
                            timeout=20).json() or {}).get("verifications") or []:
                tfv[v.get("tollfree_phone_number_sid")] = v.get("status")
        except Exception:
            pass
        cur = self._get("from_number")
        out = []
        for n in nums:
            p = n.get("phone_number", "")
            tf = bool(self.TOLLFREE.match(p))
            out.append({"sid": n["sid"], "number": p, "display": n.get("friendly_name") or p,
                        "toll_free": tf, "sms": bool((n.get("capabilities") or {}).get("sms")),
                        "verification": tfv.get(n["sid"], "not submitted") if tf else "",
                        "current": p == cur})
        out.sort(key=lambda x: (not x["current"], not x["toll_free"], x["number"]))
        return out

    def set_sender(self, number_sid: str) -> dict:
        n = next((x for x in self.numbers() if x["sid"] == number_sid), None)
        if not n:
            raise ValueError("that number isn't on your Twilio account")
        if not n["sms"]:
            raise ValueError("that number can't send texts")
        self.secrets.set("twilio", "from_number", n["number"])
        self._log({"event": "sender_switch", "to": n["number"][-4:], "toll_free": n["toll_free"]})
        return n

    def best_sender(self) -> dict | None:
        """A verified (TWILIO_APPROVED) toll-free number that can text, if the account has one."""
        try:
            return next((x for x in self.numbers() if x["toll_free"] and x["sms"]
                         and str(x["verification"]).upper() == "TWILIO_APPROVED"), None)
        except Exception:
            return None

    def message(self, sid: str) -> dict:
        r = self._http().get(f"{API}/Accounts/{self._get('account_sid')}/Messages/{sid}.json", auth=self._auth(), timeout=20)
        return r.json() if getattr(r, "status_code", 200) < 300 else {}

    def check_account(self) -> dict:
        """Auth test + texting health (read-only: sends nothing). Never returns secrets."""
        out = {"configured": self.configured(), "auth_ok": False}
        if not self.configured():
            out["problems"] = ["Twilio isn't set up (Account SID, auth token and Lumi's Twilio number)"]
            return out
        h, acct, a = self._http(), self._get("account_sid"), self._auth()
        probs = []
        r = h.get(f"{API}/Accounts/{acct}.json", auth=a, timeout=20)
        js = r.json() if getattr(r, "status_code", 500) < 500 else {}
        out["auth_ok"] = getattr(r, "status_code", 0) == 200
        if not out["auth_ok"]:
            out["problems"] = [f"Twilio rejected the saved credentials ({str(js.get('message') or r.status_code)[:120]})"]
            return out
        out.update(account_status=js.get("status"), account_type=js.get("type"))
        if js.get("type") == "Trial":
            probs.append("Trial account: texts only reach verified numbers and start with a trial notice")
        frm = self._get("from_number")
        nums = (h.get(f"{API}/Accounts/{acct}/IncomingPhoneNumbers.json", params={"PhoneNumber": frm}, auth=a,
                      timeout=20).json() or {}).get("incoming_phone_numbers") or []
        if not nums:
            probs.append("Lumi's from-number isn't on this Twilio account")
        else:
            n = nums[0]
            out["sms_capable"] = bool((n.get("capabilities") or {}).get("sms"))
            out["sms_webhook"] = n.get("sms_url") or ""
        tollfree = bool(re.match(r"^\+1(800|888|877|866|855|844|833)", frm))
        out["number_type"] = "toll-free" if tollfree else ("US local (10DLC)" if frm.startswith("+1") else "non-US")
        if not tollfree and frm.startswith("+1"):
            try:                                 # US 10DLC: the number must sit in an A2P-registered Messaging Service
                svcs = (h.get("https://messaging.twilio.com/v1/Services", auth=a, timeout=20).json() or {}).get("services") or []
                reg = False
                for sv in svcs:
                    if not sv.get("us_app_to_person_registered"):
                        continue
                    pn = (h.get(f"https://messaging.twilio.com/v1/Services/{sv['sid']}/PhoneNumbers", auth=a,
                                timeout=20).json() or {}).get("phone_numbers") or []
                    reg = reg or any(p.get("phone_number") == frm for p in pn)
                out["a2p_registered"] = reg
                if not reg:
                    probs.append("Lumi's number isn't in an A2P 10DLC-registered campaign, so US carriers will block "
                                 "her texts (Twilio error 30034). Fix: Twilio Console > Messaging > Regulatory "
                                 "Compliance > register a Sole Proprietor brand + campaign and add this number to "
                                 "its Messaging Service (or buy + verify a toll-free number).")
            except Exception:
                pass
        try:
            ms = (h.get(f"{API}/Accounts/{acct}/Messages.json", params={"From": frm, "PageSize": 5}, auth=a,
                        timeout=20).json() or {}).get("messages") or []
            codes = [int(m["error_code"]) for m in ms if m.get("error_code")]
            out["recent_outbound"] = [{"status": m.get("status"), "error_code": m.get("error_code"),
                                       "date": m.get("date_created")} for m in ms]
            if 30034 in codes and not any("30034" in p for p in probs):
                probs.append("Carrier block 30034: this US number isn't registered for A2P 10DLC, so US carriers drop "
                             "its texts. Register a brand + campaign in Twilio Console > Messaging > Regulatory "
                             "Compliance (Sole Proprietor works), or use a verified toll-free number.")
            if 30032 in codes:
                probs.append("Error 30032: toll-free number not verified yet")
            if 21610 in codes:
                probs.append("Error 21610: your phone replied STOP to this number - text START to it to unblock")
            if 30007 in codes:
                probs.append("Error 30007: carrier filtered a message as spam")
        except Exception:
            pass
        try:
            nl = self.numbers()
            tfs = [x for x in nl if x["toll_free"]]
            out["toll_free_numbers"] = [{"sid": x["sid"], "last4": x["number"][-4:], "verification": x["verification"],
                                         "current": x["current"]} for x in tfs]
            out["numbers_on_account"] = len(nl)
            if tollfree:
                v = next((x["verification"] for x in tfs if x["current"]), "")
                if str(v).upper() != "TWILIO_APPROVED":
                    probs.append(f"Lumi's toll-free number isn't verified yet (status: {v or 'not submitted'}); "
                                 "unverified toll-free texts get blocked (30032).")
        except Exception:
            pass
        out["problems"] = probs
        return out

    def history(self, n: int = 50) -> list[dict]:
        out = []
        for f in sorted(self.root.glob("call_*.json"), key=lambda p: p.stat().st_mtime, reverse=True)[:n]:
            try:
                c = json.loads(f.read_text("utf-8"))
                out.append({k: c.get(k) for k in ("id", "to", "status", "started", "ended", "end_reason")})
            except Exception:
                pass
        return out

    def _persist(self, c: dict):
        pub = {k: v for k, v in c.items() if k not in ("token", "pending")}
        (self.root / f"call_{c['id']}.json").write_text(json.dumps(pub, indent=1), "utf-8")

    @staticmethod
    def norm(num: str) -> str:
        n = re.sub(r"[^\d+]", "", num or "")
        if n and not n.startswith("+"):
            n = "+1" + n if len(n) == 10 else "+" + n
        return n

    # ---------------- calls ----------------
    def start(self, to: str, goal: str = "") -> dict:
        if not self.configured():
            raise RuntimeError("add your Twilio Account SID, auth token (or API key + secret) and from-number first")
        to = self.norm(to)
        if not E164.match(to) or BLOCKED_NUMBERS.match(to.lstrip("+")) or len(to) < 9:
            raise ValueError("enter a full phone number (+country code); emergency and short codes can't be called")
        if to in self.dnc():
            raise ValueError("that number is on the do-not-call list")
        frm = self._get("from_number")
        if to == frm:
            raise ValueError("that's your own Twilio number")
        pub = self._get("public_url")
        if not pub:
            raise RuntimeError("set the public https URL Twilio can reach (e.g. a Cloudflare tunnel to this Mac)")
        if goal and safety.floor_violations(goal):
            raise ValueError("that call idea trips the safety floor")
        cid = uuid.uuid4().hex[:12]
        tok = _secrets.token_urlsafe(16)
        c = {"id": cid, "to": to, "status": "dialing", "started": time.time(), "goal": goal[:300],
             "transcript": [], "token": tok, "pending": [], "turns": 0}
        self.calls[cid] = c
        url = f"{pub}/api/vtuber/calls/twiml/{cid}?k={tok}"
        acct = self._get("account_sid")
        r = self._http().post(f"{API}/Accounts/{acct}/Calls.json", auth=self._auth(), timeout=30,
                              data={"To": to, "From": frm, "Url": url, "Method": "POST",
                                    "StatusCallback": f"{pub}/api/vtuber/calls/status/{cid}?k={tok}",
                                    "StatusCallbackEvent": "initiated ringing answered completed",
                                    "TimeLimit": str(MAX_SECONDS), "MachineDetection": "Enable"})
        js = r.json() if hasattr(r, "json") else {}
        if getattr(r, "status_code", 200) >= 300 or not js.get("sid"):
            c["status"] = "failed"
            c["error"] = str(js.get("message") or js)[:300]
            self._persist(c)
            self._log({"event": "call_failed", "id": cid, "to": to, "error": c["error"]})
            raise RuntimeError(f"Twilio refused the call: {c['error']}")
        c["twilio_sid"] = js["sid"]
        self._persist(c)
        self._log({"event": "call_start", "id": cid, "to": to})
        return self.public(cid)

    def public(self, cid: str) -> dict:
        c = self.calls[cid]
        return {k: v for k, v in c.items() if k not in ("token",)}

    def check(self, cid: str, k: str, url: str = "", params: dict | None = None, sig: str = "") -> dict:
        c = self.calls.get(cid)
        if not c or not hmac.compare_digest(str(c["token"]), str(k or "")):
            raise PermissionError("unknown call")
        tok = self._get("auth_token")
        if tok and url and sig and not hmac.compare_digest(twilio_signature(url, params or {}, tok), sig):
            raise PermissionError("bad Twilio signature")
        return c

    def instruct(self, cid: str, text: str) -> dict:
        c = self.calls[cid]
        text = (text or "").strip()[:300]
        if not text:
            raise ValueError("type an instruction")
        if safety.floor_violations(text) or re.search(r"(?i)\b(threat|kill|hurt|bomb|police|911|ssn|password|"
                                                      r"credit card|bank)\b", text):
            raise ValueError("she won't do that one on a call (safety rules)")
        c["pending"].append(text)
        c["transcript"].append({"t": time.time(), "who": "grim (side note)", "text": text})
        self._persist(c)
        return self.public(cid)

    def hangup(self, cid: str, reason: str = "hung up by grim") -> dict:
        c = self.calls[cid]
        if c.get("twilio_sid") and c["status"] not in ("completed", "ended"):
            try:
                self._http().post(f"{API}/Accounts/{self._get('account_sid')}/Calls/{c['twilio_sid']}.json",
                                  auth=self._auth(), data={"Status": "completed"}, timeout=30)
            except Exception as e:
                c["error"] = str(e)[:200]
        self._end(c, reason)
        return self.public(cid)

    def _end(self, c: dict, reason: str):
        if c["status"] != "ended":
            c["status"] = "ended"
            c["ended"] = time.time()
            c["end_reason"] = reason
            self._persist(c)
            self._log({"event": "call_end", "id": c["id"], "to": c["to"], "reason": reason})
            self._pub(c, "ended", reason=reason)
        s = self.media.pop(c["id"], None)
        if s is not None:
            s.close(reason)
        cb = getattr(self, "on_end", {}).pop(c["id"], None)
        if cb:
            try:
                cb(c)
            except Exception:
                pass

    def _pub(self, c: dict, state: str, **kw):
        try:
            self.brain.publish({"type": "call_state", "call": c["id"], "state": state, **kw})
        except Exception:
            pass

    def on_status(self, c: dict, status: str):
        if status in ("completed", "busy", "failed", "no-answer", "canceled"):
            self._end(c, status)
        elif c["status"] != "ended":
            c["status"] = status
            self._persist(c)
            self._pub(c, status)

    # ---------------- her voice ----------------
    def _voice_xml(self, c: dict, text: str) -> str:
        filt = self.brain.config.get().get("filter")
        if safety.floor_violations(text) or safety.custom_violations(text, filt):
            text = "Sorry, let's keep this friendly."
        text = safety.redact(text)
        c["transcript"].append({"t": time.time(), "who": "lumi", "text": text})
        try:
            ev = self.brain.speak(text, meta={"phone_call": c["id"]})
            if ev.get("audio"):
                pub = self._get("public_url")
                return f"<Play>{escape(pub + '/api/vtuber/calls/audio/' + c['id'] + '/' + ev['id'] + '?k=' + c['token'])}</Play>"
        except Exception:
            pass
        return f'<Say voice="Polly.Joanna">{escape(text)}</Say>'

    def _gather(self, c: dict) -> str:
        pub = self._get("public_url")
        act = escape(f"{pub}/api/vtuber/calls/turn/{c['id']}?k={c['token']}")
        return (f'<Gather input="speech" action="{act}" method="POST" speechTimeout="auto" language="en-US" '
                f'actionOnEmptyResult="true"></Gather>')

    def stream_xml(self, c: dict) -> str:
        """Real-time call: hand the audio to our Media Streams websocket (disclosure is spoken there, first)."""
        host = self._get("public_url").split("://", 1)[-1]
        c["status"] = "in-progress"
        c["realtime"] = True
        self._persist(c)
        url = escape(f"wss://{host}/api/vtuber/calls/media/{c['id']}")
        return _xml(f'<Connect><Stream url="{url}"><Parameter name="k" value="{escape(c["token"])}"/></Stream></Connect>')

    def opening(self, c: dict) -> str:
        if self.realtime:
            return self.stream_xml(c)
        creator = self.brain.config.get().get("creatorName") or "grim"
        c["status"] = "in-progress"
        disclosure = (f"Hi! Heads up, I'm Lumi, an AI assistant calling on behalf of {creator}. "
                      "If you'd rather not chat, just say stop and I'll hang up.")
        hook = self._reply(c, "(The call just connected. After your disclosure, open with one short friendly, "
                              "funny line" + (f" about: {c['goal']}" if c.get("goal") else "") + ".)")
        xml = _xml(self._voice_xml(c, disclosure + " " + hook), self._gather(c))
        self._persist(c)
        return xml

    def turn(self, c: dict, said: str) -> str:
        said = (said or "").strip()
        c["turns"] += 1
        if said:
            c["transcript"].append({"t": time.time(), "who": "them", "text": safety.redact(said)[:500]})
        if said and STOP.search(said):
            self.dnc_add(c["to"], "asked to stop during a call")
            xml = _xml(self._voice_xml(c, "Of course, sorry to bother you. I won't call again. Bye!"), "<Hangup/>")
            self._end(c, "callee asked to stop - added to do-not-call")
            return xml
        if c["turns"] > MAX_TURNS or time.time() - c["started"] > MAX_SECONDS:
            xml = _xml(self._voice_xml(c, "Okay, I've got to run. Thanks for chatting, bye!"), "<Hangup/>")
            self._end(c, "time limit")
            return xml
        if not said:
            if c.get("silent"):
                xml = _xml(self._voice_xml(c, "Seems like a bad time. Bye for now!"), "<Hangup/>")
                self._end(c, "no response")
                return xml
            c["silent"] = True
            return _xml(self._voice_xml(c, "Hello? You still there?"), self._gather(c))
        c["silent"] = False
        reply = self._reply(c, said)
        xml = _xml(self._voice_xml(c, reply), self._gather(c))
        self._persist(c)
        return xml

    def chat(self, text: str, history: list | None = None) -> str:
        """Off-call chat with grim: plan a call idea together (no dialing happens here)."""
        text = (text or "").strip()[:600]
        if not text:
            raise ValueError("say something")
        b = self.brain
        hist = [{"role": "user" if h.get("who") == "grim" else "assistant", "content": str(h.get("text", ""))[:600]}
                for h in (history or [])[-10:]]
        rules = ("You're planning a harmless, funny prank call with grim. Every call you make opens by saying you're an AI; "
                 "you never threaten, harass, impersonate real people, police, banks or emergency services, never ask for "
                 "personal or financial info, and you hang up the moment someone asks you to stop. Pitch light, "
                 "good-natured ideas; refuse anything mean. Keep replies short.")
        msgs = [{"role": "system", "content": b.system_prompt([]) + "\n\n" + rules}, *hist, {"role": "user", "content": text}]
        try:
            out, _ = b._generate(msgs, 200)
        except Exception as e:
            raise RuntimeError(f"her brain isn't loaded: {e}")
        return re.sub(r"\s+", " ", (out or "").strip())[:800]

    def _reply(self, c: dict, said: str) -> str:
        b = self.brain
        extra = ""
        if c["pending"]:
            extra = ("grim (your creator, the person you're calling for) quietly asked you to work this in naturally "
                     f"if it fits the rules: {c['pending'].pop(0)}")
        hist = "\n".join(f"{t['who']}: {t['text']}" for t in c["transcript"][-10:] if t["who"] in ("lumi", "them"))
        creator = b.config.get().get("creatorName") or "grim"
        msgs = [{"role": "system", "content": b.system_prompt([]) + "\n\n" + CALL_RULES.format(creator=creator,
                                                                                                extra=extra)},
                {"role": "user", "content": f"Call so far:\n{hist or '(nothing yet)'}\n\nThey just said: {said}\n"
                                            "Reply with what you say next (spoken words only)."}]
        try:
            out, _ = b._generate(msgs, 120)
        except Exception:
            out = "Ha, fair enough!"
        out = re.sub(r"\s+", " ", (out or "").strip().strip('"'))[:300] or "Ha, fair enough!"
        if re.search(r"(?i)\b(i'?m|this is) (a real person|human|officer|detective|from the (police|bank|irs))\b", out):
            out = "Ha, anyway, I'm just an AI having fun. How's your day going?"
        return out
