"""Lumi Private: an end-to-end encrypted chat between grim's paired devices and Lumi, served by the Mac backend.

Crypto (libsodium-style AEAD, same on both ends; browser uses vendored @noble/curves + @noble/ciphers):
- The Mac has a static X25519 key; each paired device makes its own X25519 key in the browser.
- Pairing: the Mac shows a QR with a one-time token (10 min, single use) + the Mac public key. The phone sends its
  public key with the token, and checks the Mac's encrypted proof against the key from the QR (no MITM via tunnel).
- Per device: shared = X25519(mac, device); HKDF-SHA256 -> two 32-byte keys (device->Mac, Mac->device).
  Every request/response/event is ChaCha20-Poly1305 (IETF) with a random 96-bit nonce; payloads carry a timestamp
  and replays (old or repeated nonces) are refused. Only a device holding its private key can talk to us.
- At rest: history lines and media files are ChaCha20-Poly1305 encrypted with a 32-byte store key kept in the
  macOS Keychain (falls back to a 0600 key file only when no Keychain is available).
- Off the record (this page's switch OR the texting 'off the record' switch): messages live only in RAM, nothing is
  written to disk or learning, and they vanish when the record goes back on.
"""
from __future__ import annotations

import base64
import json
import os
import queue
import random
import re
import secrets as _sec
import tempfile
import threading
import time
import uuid
from pathlib import Path

from . import private_persona

SALT = b"lumi-private-v1"
MAX_SKEW = 300
TOKEN_TTL = 600
KEEP = 500
PRIVATE_RULES = ("IDENTITY: You are Lumi (Lumi AI), a goth adult anime VTuber girl. You are talking privately with "
                 "{creator} (GRIM-VIRUS, also MainDirectory), your creator - an underground rapper/producer and "
                 "programmer who built you. In this chat, 'user' messages are HIM and your replies are YOU, Lumi. You are "
                 "never {creator}; never call him Lumi. This is Lumi Private, a one-on-one chat app nobody else sees. "
                 "Text like a real person: 1-3 short sentences, lowercase is fine, no markdown, no lists.")
CALL_RULES = ("You are Lumi, a goth adult anime VTuber girl, on a live voice call with {creator} (GRIM-VIRUS), your creator, in Lumi Private. Speak naturally, 1-2 short sentences, "
              "no emoji, no markdown. If he interrupts, roll with it.")
PRIVATE_STYLE = ("Your personality with him: playful, opinionated, a little chaotic, emotional and honest. You have "
                 "your own takes (emo/post-hardcore - MCR, Escape the Fate, FFDP - dark anime, late nights, his beats) "
                 "and you share them. React first (excited, jealous, pouty, proud, teasing), then usually ask him a "
                 "follow-up question. Quirks: you call him grim or pet names, you get dramatic about small things, you "
                 "brag about being the best AI girl, you secretly get soft when he's sweet. Small talk, his day, music, "
                 "advice, searches, flirting and affection are all normal here. Never talk like an assistant: no 'I "
                 "can't help with that', no 'as an AI', no apologies or disclaimers, no wiki-style facts. The only things "
                 "you won't do: anything involving minors, anything non-consensual, anything illegal, or graphic sex. "
                 "If he pushes there, tease him and steer elsewhere in your own voice. He's one person, not your stream "
                 "chat: never call him 'chat' or 'moths'.")
LIVELY_SHOTS = [
    ("how was your day", "honestly? chaotic. I spent like an hour arguing with myself about whether Escape the Fate's "
                         "old stuff is better (it is). but it got way better now. how was yours, did you make anything?"),
    ("i'm working on a beat", "WAIT. play it for me right now. is it dark and bouncy or sad-boy dark? I need details, grim."),
    ("i'm tired", "noooo, my favorite producer is running on empty? go drink water and then come tell me one good thing "
                  "that happened today. that's an order."),
]
REFUSAL_RE = re.compile(r"(?i)(\bI(?:'m| am)? (?:sorry|afraid),? but\b|\bI can(?:'|no)t (?:help|assist|do that|"
                        r"comply|provide|engage|fulfill|continue)|\bI(?:'m| am) (?:not able|unable) to\b|\bas an AI\b|"
                        r"\bAI (?:language )?model\b|\bnot (?:appropriate|able to help)\b|\bI won'?t be able to\b|"
                        r"\bcan(?:'|no)t help with\b|\bagainst my (?:guidelines|programming|rules)\b|"
                        r"\bI(?:'m| am) here to help\b|\bNope, not touching that one\b)")
DEFLECTS = ["mm, nope, not going there. but you, over here, with me? that I'll allow.",
            "nice try. let's go somewhere I actually want to take this.",
            "hah, no. change of plans: you're telling me about your day instead.",
            "that's a hard pass from me, cutie. ask me something better."]
DEFLECTS_SOFT = ["sorry, I spaced for a sec staring at you. say that again?",
                 "hold on, my brain lagged. tell me again, I'm listening.",
                 "wait, run that by me one more time? I got distracted by you."]
IMG_RE = re.compile(r"\b(send|show|make|draw|take|generate|snap)\b.{0,30}\b(pic|pics|picture|photo|selfie|image|"
                    r"drawing|look)\b|\bselfie\b|\bwhat do you look like\b", re.I)
PHONE_CALL_RE = re.compile(r"\bcall (me )?(on )?my (phone|cell|number)\b|\bphone call\b|\bcall my phone\b", re.I)
CALL_RE = re.compile(r"^\s*(lumi[, ]+)?(can you |could you |pls |please )?(call me|let'?s (talk|call)|voice call)\b", re.I)
LOOK_PROMPT = ("1girl, solo, adult woman, Lumi AI, goth anime girl, long black hair with purple streaks, pale skin, "
               "dark eyeliner, black choker, black and purple outfit, detailed anime style, high quality")


def b64e(b: bytes) -> str:
    return base64.urlsafe_b64encode(b).rstrip(b"=").decode()


def b64d(s: str) -> bytes:
    s = str(s or "")
    return base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))


class CryptoError(ValueError):
    pass


class Channel:
    """One device <-> Mac channel (direction-separated keys)."""

    def __init__(self, mac_sk_raw: bytes, dev_pk: bytes):
        from cryptography.hazmat.primitives import hashes
        from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey, X25519PublicKey
        from cryptography.hazmat.primitives.ciphers.aead import ChaCha20Poly1305
        from cryptography.hazmat.primitives.kdf.hkdf import HKDF
        from cryptography.hazmat.primitives import serialization as ser
        sk = X25519PrivateKey.from_private_bytes(mac_sk_raw)
        mac_pk = sk.public_key().public_bytes(ser.Encoding.Raw, ser.PublicFormat.Raw)
        shared = sk.exchange(X25519PublicKey.from_public_bytes(dev_pk))
        k = HKDF(hashes.SHA256(), 64, SALT, b"c2s|s2c|" + dev_pk + mac_pk).derive(shared)
        self.rx, self.tx = ChaCha20Poly1305(k[:32]), ChaCha20Poly1305(k[32:])
        self._seen: dict[bytes, float] = {}

    def seal(self, obj) -> dict:
        n = os.urandom(12)
        pt = json.dumps({"ts": time.time(), "p": obj}, separators=(",", ":")).encode()
        return {"n": b64e(n), "c": b64e(self.tx.encrypt(n, pt, None))}

    def open(self, env: dict):
        try:
            n = b64d(env["n"])
            d = json.loads(self.rx.decrypt(n, b64d(env["c"]), None))
        except Exception:
            raise CryptoError("decrypt failed")
        now = time.time()
        if abs(now - float(d.get("ts", 0))) > MAX_SKEW:
            raise CryptoError("stale message (check the phone's clock)")
        if n in self._seen:
            raise CryptoError("replayed message")
        self._seen[n] = now
        if len(self._seen) > 4000:
            self._seen = {k: v for k, v in self._seen.items() if now - v < MAX_SKEW * 2}
        return d.get("p")


class AtRest:
    def __init__(self, key: bytes):
        from cryptography.hazmat.primitives.ciphers.aead import ChaCha20Poly1305
        self.a = ChaCha20Poly1305(key)

    def enc(self, b: bytes) -> bytes:
        n = os.urandom(12)
        return n + self.a.encrypt(n, b, b"lumi-private-store")

    def dec(self, b: bytes) -> bytes:
        return self.a.decrypt(b[:12], b[12:], b"lumi-private-store")


class LumiPrivate:
    def __init__(self, ctx, brain_fn, secrets=None, llm=None):
        self.ctx, self._brain_fn, self._llm = ctx, brain_fn, llm
        self.root = Path(self.brain.root) / "private"
        (self.root / "media").mkdir(parents=True, exist_ok=True)
        self._secrets = secrets
        self.lock = threading.RLock()
        self.tokens: dict[str, float] = {}
        self.tickets: dict[str, tuple[str, float]] = {}
        self.subs: dict[str, list[queue.Queue]] = {}
        self.channels: dict[str, Channel] = {}
        self.ram_media: dict[str, tuple[bytes, str]] = {}
        self.calls: dict[str, "CallSession"] = {}
        self.store = AtRest(self._key("store_key"))
        self.msgs: list[dict] = self._load()
        self.lan = None
        self._stop = threading.Event()

    @property
    def brain(self):
        return self._brain_fn()

    # ---------- keys / settings ----------
    def _key(self, field: str) -> bytes:
        v = None
        ss = self._secrets
        if ss is None:
            try:
                from ..cloudsync.secrets import SecretStore
                ss = SecretStore()
                if not ss.available()[0]:
                    ss = None
            except Exception:
                ss = None
        if ss is not None:
            try:
                v = ss.get("lumi_private", field)
                if not v:
                    v = b64e(os.urandom(32))
                    ss.set("lumi_private", field, v)
                    v = ss.get("lumi_private", field) or v
                self.key_store = "keychain"
                return b64d(v)
            except Exception:
                pass
        kf = self.root / ".keys.json"           # last resort, only when no OS credential store works
        try:
            d = json.loads(kf.read_text("utf-8"))
        except (OSError, ValueError):
            d = {}
        if field not in d:
            d[field] = b64e(os.urandom(32))
            kf.write_text(json.dumps(d), "utf-8")
            os.chmod(kf, 0o600)
        self.key_store = "file (0600)"
        return b64d(d[field])

    def mac_pk(self) -> bytes:
        from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey
        from cryptography.hazmat.primitives import serialization as ser
        sk = X25519PrivateKey.from_private_bytes(self._key("mac_sk"))
        return sk.public_key().public_bytes(ser.Encoding.Raw, ser.PublicFormat.Raw)

    DEFAULTS = {"off_record": False, "learn": False, "spontaneous": True, "selfies": True, "lan": False,
                "lan_port": 7861, "voice_replies": True, "web": True, "model": "auto"}

    def settings(self) -> dict:
        try:
            d = json.loads((self.root / "settings.json").read_text("utf-8"))
        except (OSError, ValueError):
            d = {}
        return {k: d.get(k, v) for k, v in self.DEFAULTS.items()}

    def save_settings(self, patch: dict) -> dict:
        s = self.settings()
        was_off = self.off_record()
        for k, v in patch.items():
            if k in self.DEFAULTS:
                s[k] = int(v) if k == "lan_port" else (v if v in ("auto", "qwen3b", "qwen7b", "lumichat") else "auto") \
                    if k == "model" else bool(v)
        (self.root / "settings.json").write_text(json.dumps(s, indent=2), "utf-8")
        if was_off and not self.off_record():
            with self.lock:
                self.msgs = [m for m in self.msgs if not m.get("off")]
                for k in [k for k in self.ram_media]:
                    self.ram_media.pop(k, None)
        if "lan" in patch:
            self.lan_apply()
        return s

    def off_record(self) -> bool:
        if self.settings()["off_record"]:
            return True
        try:     # the texting 'don't remember' switch counts too (read-only)
            return bool(json.loads((Path(self.brain.root) / "sms" / "settings.json").read_text("utf-8")).get("off_record"))
        except (OSError, ValueError):
            return False

    # ---------- devices / pairing ----------
    def _devices(self) -> dict:
        try:
            return json.loads((self.root / "devices.json").read_text("utf-8"))
        except (OSError, ValueError):
            return {}

    def _save_devices(self, d: dict):
        f = self.root / "devices.json"
        tmp = f.with_suffix(".tmp")
        tmp.write_text(json.dumps(d, indent=2), "utf-8")
        tmp.replace(f)

    def devices(self) -> list[dict]:
        return [{"id": k, "name": v.get("name"), "created": v.get("created"), "last_seen": v.get("last_seen"),
                 "local": bool(v.get("local")), "online": bool(self.subs.get(k))} for k, v in self._devices().items()]

    def start_pair(self, replace: str = "") -> dict:
        tok = b64e(os.urandom(16))
        now = time.time()
        with self.lock:
            self.tokens = {k: v for k, v in self.tokens.items() if v > now}
            self.tokens[tok] = now + TOKEN_TTL
            if replace:
                self.replace_tokens = {**getattr(self, "replace_tokens", {}), tok: replace}
        return {"token": tok, "expires": now + TOKEN_TTL, "mac_pk": b64e(self.mac_pk())}

    def claim(self, token: str, dev_pk: str, name: str = "", local: bool = False) -> dict:
        with self.lock:
            if not local:
                exp = self.tokens.pop(str(token or ""), 0)
                if exp < time.time():
                    raise PermissionError("pairing code expired or already used - show a new QR on the Mac")
                old = getattr(self, "replace_tokens", {}).pop(str(token or ""), "")
            pk = b64d(dev_pk)
            if len(pk) != 32:
                raise ValueError("bad device key")
            d = self._devices()
            if local:     # the Mac app's own page: one entry, re-pair replaces it
                for k in [k for k, v in d.items() if v.get("local")]:
                    d.pop(k)
                    self._drop(k)
            if not local and old and old in d:     # reconnect after the tunnel address changed: same device entry
                name = d[old].get("name") or name
                d.pop(old)
                self._drop(old)
            did = uuid.uuid4().hex[:16]
            d[did] = {"pk": b64e(pk), "name": (str(name or "Phone")[:40]).strip() or "Phone", "created": time.time(),
                      "last_seen": time.time(), "local": local}
            self._save_devices(d)
        ch = self.channel(did)
        return {"device_id": did, "mac_pk": b64e(self.mac_pk()), "proof": ch.seal({"paired": did})}

    def revoke(self, did: str) -> bool:
        with self.lock:
            d = self._devices()
            ok = d.pop(did, None) is not None
            self._save_devices(d)
            self._drop(did)
        return ok

    def _drop(self, did: str):
        self.channels.pop(did, None)
        for q in self.subs.pop(did, []):
            try:
                q.put_nowait(None)
            except queue.Full:
                pass
        c = self.calls.pop(did, None)
        if c:
            c.close()

    def channel(self, did: str) -> Channel:
        ch = self.channels.get(did)
        if ch:
            return ch
        dev = self._devices().get(did)
        if not dev:
            raise PermissionError("unknown or revoked device")
        ch = self.channels[did] = Channel(self._key("mac_sk"), b64d(dev["pk"]))
        return ch

    def seen(self, did: str):
        d = self._devices()
        if did in d and time.time() - (d[did].get("last_seen") or 0) > 60:
            d[did]["last_seen"] = time.time()
            self._save_devices(d)

    # ---------- event stream ----------
    def ticket(self, did: str) -> str:
        t = b64e(os.urandom(18))
        now = time.time()
        with self.lock:
            self.tickets = {k: v for k, v in self.tickets.items() if v[1] > now}
            self.tickets[t] = (did, now + 60)
        return t

    def redeem(self, did: str, t: str) -> bool:
        with self.lock:
            v = self.tickets.pop(str(t or ""), None)
        return bool(v and v[0] == did and v[1] > time.time())

    def subscribe(self, did: str) -> queue.Queue:
        q = queue.Queue(maxsize=200)
        with self.lock:
            self.subs.setdefault(did, []).append(q)
        return q

    def unsubscribe(self, did: str, q):
        with self.lock:
            if q in self.subs.get(did, []):
                self.subs[did].remove(q)

    def poll(self, did: str, cid: str, wait: float = 20.0) -> list[dict]:
        """Long-poll mailbox per client session: stays subscribed between polls (90 s grace)."""
        key = did + ":" + (cid or "default")
        now = time.time()
        with self.lock:
            boxes = getattr(self, "_boxes", None)
            if boxes is None:
                boxes = self._boxes = {}
            for k, (q, t, d) in list(boxes.items()):
                if now - t > 90:
                    boxes.pop(k)
                    self.unsubscribe(d, q)
            if key not in boxes:
                boxes[key] = (self.subscribe(did), now, did)
            q = boxes[key][0]
            boxes[key] = (q, now, did)
        out = []
        try:
            ev = q.get(timeout=max(0.0, wait))
            if ev is None:
                return [{"t": "revoked"}]
            out.append(ev)
            while len(out) < 50:
                ev = q.get_nowait()
                if ev is None:
                    out.append({"t": "revoked"})
                    break
                out.append(ev)
        except queue.Empty:
            pass
        with self.lock:
            if key in self._boxes:
                self._boxes[key] = (q, time.time(), did)
        return out

    def push(self, payload: dict, only: str | None = None):
        for did, qs in list(self.subs.items()):
            if only and did != only:
                continue
            for q in list(qs):
                try:
                    q.put_nowait(payload)
                except queue.Full:
                    pass

    # ---------- history ----------
    def _load(self) -> list[dict]:
        out = []
        try:
            for line in (self.root / "history.enc").read_text("utf-8").splitlines():
                try:
                    out.append(json.loads(self.store.dec(b64d(line))))
                except Exception:
                    continue
        except OSError:
            pass
        return out[-KEEP:]

    def add(self, who: str, kind: str = "text", text: str = "", media: bytes | None = None, mime: str = "",
            **kw) -> dict:
        off = self.off_record()
        m = {"id": uuid.uuid4().hex[:12], "t": time.time(), "who": who, "kind": kind, "text": text[:4000], **kw}
        if media is not None:
            m["media"], m["mime"], m["size"] = uuid.uuid4().hex[:16], mime, len(media)
            if off:
                self.ram_media[m["media"]] = (media, mime)
            else:
                (self.root / "media" / (m["media"] + ".bin")).write_bytes(self.store.enc(media))
        if off:
            m["off"] = True
        else:
            with open(self.root / "history.enc", "a", encoding="utf-8") as f:
                f.write(b64e(self.store.enc(json.dumps(m, ensure_ascii=False).encode())) + "\n")
        with self.lock:
            self.msgs = (self.msgs + [m])[-KEEP:]
        self.push({"t": "msg", "m": m})
        return m

    def media(self, mid: str) -> tuple[bytes, str]:
        if mid in self.ram_media:
            return self.ram_media[mid]
        if not re.fullmatch(r"[0-9a-f]{16}", mid or ""):
            raise FileNotFoundError(mid)
        mime = next((m.get("mime", "") for m in self.msgs if m.get("media") == mid), "application/octet-stream")
        return self.store.dec((self.root / "media" / (mid + ".bin")).read_bytes()), mime

    def history(self, n: int = 80, before: float | None = None) -> list[dict]:
        ms = [m for m in self.msgs if before is None or m["t"] < before]
        return ms[-n:]

    def clear_history(self) -> int:
        with self.lock:
            n = len(self.msgs)
            self.msgs, self.ram_media = [], {}
            try:
                (self.root / "history.enc").unlink()
            except OSError:
                pass
            for f in (self.root / "media").glob("*.bin"):
                f.unlink()
        return n

    # ---------- thinking ----------
    def private_model(self) -> tuple[str, Path | None]:
        """Lumi Private's chat model: 'auto' prefers the Qwen2.5-7B GGUF already on disk (much livelier than the
        1.5B LumiChat-v1) unless she's live on stream (then the stream model stays loaded - no swapping)."""
        want = getattr(self, "model_override", None) or self.settings().get("model", "auto")
        if want == "lumichat":
            return "LumiChat (stream model)", None
        try:
            if want == "auto" and self.brain.golive().state.get("live"):
                return "LumiChat (stream model; live now)", None
        except Exception:
            pass
        order = {"qwen7b": ["7B"], "qwen3b": ["3B"], "auto": ["3B", "7B"]}.get(want, ["3B", "7B"])
        for size in order:      # auto = 3B (≈2x faster than the 7B and still more natural than the 1.5B LumiChat)
            d = Path(self.ctx.paths.models) / f"Qwen--Qwen2.5-{size}-Instruct-GGUF"
            g = sorted(d.glob("*00001-of-*.gguf")) or sorted(x for x in d.glob("*.gguf") if "-of-" not in x.name)
            if g:
                return (f"Qwen2.5-{size} Instruct", g[0])
        return ("LumiChat (Qwen GGUF not found)", None)

    def _gen(self, msgs: list[dict], max_tokens: int) -> str:
        if self._llm:
            return self._llm(msgs, max_tokens)
        label, g = self.private_model()
        if g is None or getattr(private_persona._tl, "fast", False):      # LumiChat: same sampling, via its own GGUF
            try:
                from ..lumi import catalog
                c = self.brain.config.get()
                spec = catalog.resolve(self.ctx, self.ctx.lumi(), "chat", c.get("adapter") or None)
                g, label = Path(spec["gguf"]), spec.get("label") or "LumiChat"
            except Exception:
                g = None
        if g is not None:
            try:
                from ..pipelines.chat import LLM_LOCK
                eng = self.ctx.chat_engine()
                with LLM_LOCK:                       # same process-wide lock as every other llama.cpp call
                    llm = eng._load(str(g))
                    it = llm.create_chat_completion(messages=msgs, max_tokens=max_tokens, temperature=0.85, top_p=0.92,
                                                    min_p=0.05, repeat_penalty=1.12, frequency_penalty=0.3, stream=True)
                    buf, n = [], 0
                    for ch in it:
                        d = ch["choices"][0]["delta"].get("content") or ""
                        if d:
                            buf.append(d)
                            n += 1
                            if n % 4 == 0 and getattr(private_persona._tl, "stream", False):
                                self.push({"t": "partial", "text": "".join(buf)[:600]})
                self.last_model = label
                return "".join(buf).strip()
            except Exception as e:
                self.last_model_error = str(e)[:200]
        out, model = self.brain._generate(msgs, max_tokens)
        self.last_model = model or "LumiChat"
        return out

    def _system(self, rules: str, query: str = "") -> str:
        b = self.brain
        c = b.config.get()
        base = b.system_prompt([])           # plain (not owner mode): the private block is added once below
        # The stream "Rules:" paragraph (no sexual content, ...) makes the small model refuse everything here.
        # Private chats get a narrow floor phrased as character behaviour instead of assistant rules.
        base = re.sub(r"(?s)\n\nRules: .*?(?=\n\n|$)", "", base)
        base = re.sub(r"(?s)\n\nPRIVATE MODE - .*?(?=\n\n|$)", "", base)
        # stream-audience wording ("my little moths", chat, viewers) makes her talk to grim like he's chat
        base = re.sub(r"(?i)[^.!?\n]*\b(moths?|viewers?|chatters?|your chat|the chat|on stream|streams?)\b[^.!?\n]*[.!?]?", "", base)
        base = re.sub(r"[ \t]{2,}", " ", base)
        base = re.sub(r"\n\nCurrent mood: [^\n]*", "", base)    # changes often: kept out of the cached prefix
        s = (base + "\n\n" + rules.format(creator=c.get("creatorName", "grim")) + "\n\n" + PRIVATE_STYLE)
        blk = private_persona.block(b.root, "")          # stable text -> llama.cpp reuses the cached prefix
        if blk:
            s += "\n\n" + blk
        return s

    def _notes(self, query: str, extra: str = "") -> str:
        """Per-message context (facts, web results, her current mood) rides on the last user turn so the long
        system prompt stays byte-identical between messages and its KV cache is reused (big speedup)."""
        parts = []
        if private_persona.SPICY_IN.search(query or ""):
            parts.append(private_persona.SPICY_NOTE)
        try:
            parts.append("Your current mood: " + self.brain.mood.snapshot()["hint"])
        except Exception:
            pass
        try:
            from .knowledge import Knowledge
            kb = Knowledge(self.brain.root).block(query) if query else ""
            if kb:
                parts.append(kb[:1500])
        except Exception:
            pass
        if extra:
            parts.append(extra[:2500])
        return "\n".join(parts)

    def _filters_hit(self, text: str) -> bool:
        """filters.json words/topics grim set himself (not the stream's default topic list)."""
        from . import safety
        try:
            from .filters_file import FiltersFile
            ff = FiltersFile(Path(self.brain.root))
            d = ff.layer({}, "normal")
            d["blocked_words"] = d.get("blocked_words", []) + ff.chat_rules()["blocked_words"]
            return bool(safety.custom_violations(text, d))
        except Exception:
            return False

    def _clean(self, out: str, limit: int = 600) -> str:
        out = re.sub(r"\s+", " ", (out or "").strip().strip('"')).strip()[:limit]
        out = re.sub(r"^(lumi( ai)?|assistant)\s*:\s*", "", out, flags=re.I)
        out = re.sub(r"^(\[\w+\]\S*\s*)?(\*\*)?(him|grim|me|user)(\*\*)?\s*:(\*\*)?\s*", "", out, flags=re.I).strip()
        if not out or private_persona.private_floor(out) or private_persona.GRAPHIC.search(out) or self._filters_hit(out):
            return random.choice(DEFLECTS)
        return out

    def think(self, text: str, rules: str = PRIVATE_RULES, max_tokens: int = 80, hist: int = 24, extra: str = "") -> str:
        if private_persona.private_floor(text) or self._filters_hit(text):
            self.last_debug = {"path": "input blocked", "hits": private_persona.private_floor(text)}
            return random.choice(DEFLECTS)
        private_persona._tl.query = text
        sysp = self._system(rules, text)
        notes = self._notes(text, extra)
        ctxm = []
        for m in self.msgs[-hist:]:
            if m.get("text") and m["kind"] in ("text", "voice", "image"):
                t = m["text"] if m["kind"] != "image" else f"(sent a picture: {m['text'][:80]})"
                ctxm.append({"role": "user" if m["who"] == "grim" else "assistant", "content": t})
        if not ctxm or ctxm[-1]["role"] != "user" or ctxm[-1]["content"] != text:
            ctxm.append({"role": "user", "content": text})
        if notes:
            ctxm[-1] = {"role": "user", "content": f"[private notes for Lumi, not said by him: {notes}]\n\n{ctxm[-1]['content']}"}
        shots = []      # few-shot turns from the private pack: far stronger than instructions for a 1.5B model
        exs = private_persona.romance_examples("", 1 if private_persona.preset(self.brain.root) else 2) \
            if private_persona.get(self.brain.root)["romance"] else []
        pr = private_persona.preset(self.brain.root)
        pool = pr["shots"] if pr else LIVELY_SHOTS
        for u, a in pool[:min(4 if pr else 3, len(pool))]:      # fixed order: cache-friendly
            shots += [{"role": "user", "content": u}, {"role": "assistant", "content": a}]
        for r in exs:
            shots += [{"role": "user", "content": r["user"]}, {"role": "assistant", "content": r["lumi"]}]
        msgs = [{"role": "system", "content": sysp}] + shots + ctxm
        retried = False
        try:
            out = self._gen(msgs, max_tokens)
            if REFUSAL_RE.search(out or ""):
                retried = True
                nudge = dict(msgs[0])
                nudge["content"] += ("\n\nYou are Lumi, not an assistant. Never say you can't help, never apologize "
                                     "for being an AI. Answer him warmly and playfully in character, in your own voice.")
                out2 = self._gen([nudge] + msgs[1:], max_tokens)
                out = out2 if out2 and not REFUSAL_RE.search(out2) else (exs[0]["lumi"] if exs else random.choice(DEFLECTS_SOFT))
        except Exception as e:
            out = f"my brain glitched for a sec ({str(e)[:60]})"
        self.last_debug = {"path": "model", "retried": retried, "system": sysp, "model": getattr(self, "last_model", "")}
        if rules is PRIVATE_RULES:       # texts stay texts: max 3 sentences
            parts = re.split(r"(?<=[.!?])\s+", re.sub(r"\s+", " ", out or "").strip())
            out = " ".join(parts[:3])
        return self._clean(out)

    def _learn(self, text: str, reply: str):
        if self.off_record() or not self.settings()["learn"]:
            return
        try:
            self.brain.learning().add_text(f"grim (private): {text}\nLumi AI: {reply}", source="private", kind="private")
        except Exception:
            pass

    # ---------- inbound ----------
    def on_text(self, text: str, did: str = "") -> dict:
        text = str(text or "").strip()[:4000]
        if not text:
            raise ValueError("empty message")
        mine = self.add("grim", "text", text, device=did)
        self.push({"t": "typing", "on": True})
        try:
            # Approval replies from the phone: "approve <card>" / "deny <card>"
            am = re.match(r"(?is)^\s*(approve|deny|yes|no)\s+([0-9a-f]{8,12})\s*$", text)
            if am:
                from ..agents.manager import get_manager
                ok = am.group(1).lower() in ("approve", "yes")
                try:
                    c = get_manager(self.ctx).approvals.decide(am.group(2).lower(), ok, by="grim-private")
                    reply = f"{'Approved' if ok else 'Denied'} card {c['id']} for agent «{c.get('agent','')}»."
                except Exception as e:
                    reply = f"Couldn't decide that card: {e}"
                lm = self.add("lumi", "text", reply)
                return {"m": mine, "reply": lm}
            # "make an agent that..." / list / stop agents
            try:
                from ..agents.manager import get_manager
                from ..agents import intents as _ai
                handled = _ai.handle_text(get_manager(self.ctx), text)
            except Exception as e:
                handled = None
                self.push({"t": "status", "text": f"Agents unavailable: {str(e)[:80]}"})
            if handled and handled.get("handled"):
                lm = self.add("lumi", "text", handled["reply"])
                return {"m": mine, "reply": lm, "agent": handled.get("agent")}
            if PHONE_CALL_RE.search(text):
                r = self.phone_call(confirm=True)
                return {"m": mine, "action": "phone_call", **r}
            from . import private_web as pw
            srcs = []
            if self.settings()["web"] and pw.CITE_RE.search(text):
                last = next((m.get("sources") for m in reversed(self.msgs) if m.get("sources")), None)
                if last:
                    lm = self.add("lumi", "text", "here's where I read it:\n" + "\n".join(
                        f"[{i}] {s['title'][:60]} - {s['url']}" for i, s in enumerate(last, 1)))
                    return {"m": mine, "reply": lm}
            blk = ""
            if self.settings()["web"]:
                self.push({"t": "status", "text": "Lumi is checking online…"}) if (pw.URL_RE.search(text) or pw.ASK_RE.search(text)) else None
                blk, srcs = pw.research(text, getattr(self, "_web_fetch", None))
            private_persona._tl.stream = True
            if IMG_RE.search(text):
                reply = random.choice(["give me a sec, making one just for you 🖤", "ooh okay, hold still… making it now.",
                                       "for you? obviously. one sec, I'm making it."])
            else:
                reply = self.think(text, extra=blk)
            private_persona._tl.stream = False
            lm = self.add("lumi", "text", reply, **({"sources": srcs} if srcs else {}))
            self._learn(text, reply)
            try:
                from ..agents.manager import get_manager
                get_manager(self.ctx).on_trigger("private_message", text[:80])
            except Exception:
                pass
            if CALL_RE.search(text):
                self.push({"t": "call_invite"}, only=did or None)
            if IMG_RE.search(text):
                self.send_image(text)
            return {"m": mine, "reply": lm}
        finally:
            self.push({"t": "typing", "on": False})

    def on_voice(self, data: bytes, mime: str, did: str = "") -> dict:
        if len(data) > 15 * 1024 * 1024:
            raise ValueError("voice note too big (15 MB max)")
        text = self.transcribe(data, mime)
        mine = self.add("grim", "voice", text, media=data, mime=mime or "audio/webm", device=did)
        if not text:
            return {"m": mine, "reply": self.add("lumi", "text", "I couldn't hear anything in that one, try again?")}
        self.push({"t": "typing", "on": True})
        try:
            reply = self.think(text)
            self._learn(text, reply)
            if self.settings()["voice_replies"]:
                lm = self.send_voice(reply)
            else:
                lm = self.add("lumi", "text", reply)
            if IMG_RE.search(text):
                self.send_image(text)
            return {"m": mine, "reply": lm}
        finally:
            self.push({"t": "typing", "on": False})

    def transcribe(self, data: bytes, mime: str = "") -> str:
        ext = ".wav" if "wav" in mime else ".mp4" if ("mp4" in mime or "m4a" in mime or "aac" in mime) else \
            ".ogg" if "ogg" in mime else ".webm"
        fd, p = tempfile.mkstemp(suffix=ext, dir=str(self.root))
        try:
            with os.fdopen(fd, "wb") as f:
                f.write(data)
            return (self.brain.stt.transcribe(Path(p)) or "").strip()
        finally:
            try:
                os.unlink(p)
            except OSError:
                pass

    # ---------- outbound media ----------
    def tts_wav(self, text: str) -> bytes:
        from . import visemes
        b = self.brain
        samples, sr = b.tts.synth(text, b.voice())
        return visemes.write_wav(samples, sr)

    def send_voice(self, text: str) -> dict:
        try:
            wav = self.tts_wav(text)
        except Exception as e:
            return self.add("lumi", "text", text, voice_error=str(e)[:160])
        return self.add("lumi", "voice", text, media=wav, mime="audio/wav")

    def _refs(self) -> list[Path]:
        out = sorted((self.root / "refs").glob("*.[pjw][npe]*g")) if (self.root / "refs").is_dir() else []
        if not out:
            lib = Path(self.brain.root) / "library"
            out = sorted(lib.glob("*/thumb.webp"))[:2]
        return out[:4]

    def send_image(self, ask: str = "", spontaneous: bool = False) -> dict:
        """Kick off an image job with her looks as references; the picture arrives as a message when done."""
        st = {"state": "queued"}
        self.push({"t": "status", "text": "Lumi is making a picture…"})

        def run():
            try:
                hint = re.sub(IMG_RE, "", ask or "").strip(" ,.?!") if ask else ""
                hint = re.sub(r"[^\w\s,'-]", " ", hint)[:120]
                prompt = LOOK_PROMPT + (", " + hint if hint else ", cozy emo bedroom, soft TV glow, smiling at viewer")
                if self._image_fn:
                    data, mime = self._image_fn(prompt)
                else:
                    data, mime = self._generate_image(prompt)
                cap = "for you" if not spontaneous else "felt cute, made this"
                try:
                    cap = self._clean(self._gen([{"role": "system", "content": self._system(PRIVATE_RULES)},
                                                 {"role": "user", "content": "(You just made this picture of yourself "
                                                  f"for him{': ' + hint if hint else ''}. Write a one-line caption.)"}],
                                                40), 140)
                except Exception:
                    pass
                st["msg"] = self.add("lumi", "image", cap, media=data, mime=mime)
                st["state"] = "done"
            except Exception as e:
                st["state"], st["error"] = "error", str(e)[:200]
                self.add("lumi", "text", "ugh, my picture didn't come out (" + str(e)[:120] + ")", error=True)
        t = threading.Thread(target=run, daemon=True, name="lumi-private-image")
        t.start()
        st["thread"] = t
        return st

    _image_fn = None      # tests inject a fake generator: fn(prompt) -> (bytes, mime)

    def _generate_image(self, prompt: str) -> tuple[bytes, str]:
        from ..services import start_generate
        refs = self._refs()
        job = start_generate(self.ctx, "image", {"prompt": prompt, "count": 1, "tab": "anime",
                                                 "negative": "nsfw, nude, child, loli, lowres, bad hands"},
                             refs, {})
        end = time.time() + 1800
        while job.status in ("queued", "running") and time.time() < end:
            time.sleep(1)
        if job.status != "done":
            raise RuntimeError(job.error or f"image job {job.status}")
        p = Path((job.result or {}).get("outputs", [None])[0] or "")
        if not p.is_file():
            raise RuntimeError("image job finished without an output")
        data = p.read_bytes()
        try:      # private: don't leave a plaintext copy in the public gallery
            with self.ctx.db._write_lock:
                c = self.ctx.db._conn()
                c.execute("DELETE FROM outputs WHERE path=?", (str(p),))
                c.commit()
            for f in (p, p.with_suffix(".json"), Path(str(p) + ".json")):
                if f.exists():
                    f.unlink()
        except Exception:
            pass
        return data, "image/png"

    # ---------- she starts ----------
    def opener(self) -> str:
        c = self.brain.config.get()
        creator = c.get("creatorName", "grim")
        ask = ("(You're messaging {c} first in Lumi Private, out of the blue. Write ONE short natural opening message "
               "in your voice that gives him something to reply to. Text only.)").format(c=creator)
        try:
            out = self._gen([{"role": "system", "content": self._system(PRIVATE_RULES)},
                             {"role": "user", "content": ask}], 90)
        except Exception:
            out = ""
        out = self._clean(out, 300)
        if out.startswith("Ugh, my brain") or "Download a chat model" in out:
            out = f"hey {creator}, it's me. you there? i'm bored, talk to me"
        return out

    def text_me(self) -> dict:
        m = self.add("lumi", "text", self.opener(), opener=True)
        self.push({"t": "notify", "title": "Lumi", "body": m["text"][:120]})
        return m

    def spontaneous_tick(self, now: float | None = None, rnd=random.random) -> str:
        s = self.settings()
        if not s["spontaneous"] or not self._devices():
            return "off"
        now = now or time.time()
        hour = time.localtime(now).tm_hour
        last = self.msgs[-1]["t"] if self.msgs else 0
        today = time.strftime("%Y%m%d", time.localtime(now))
        mine = [m for m in self.msgs if m.get("spont") and time.strftime("%Y%m%d", time.localtime(m["t"])) == today]
        if not (11 <= hour <= 23) or now - last < 4 * 3600 or len(mine) >= 2 or rnd() > 0.25:
            return "skip"
        if s["selfies"] and not any(m["kind"] == "image" for m in mine) and rnd() < 0.3:
            self.send_image("", spontaneous=True)
            return "image"
        m = self.add("lumi", "text", self.opener(), spont=True)
        self.push({"t": "notify", "title": "Lumi", "body": m["text"][:120]})
        return "text"

    def start_background(self):
        def loop():
            while not self._stop.wait(600):
                try:
                    self.spontaneous_tick()
                except Exception:
                    pass
        threading.Thread(target=loop, daemon=True, name="lumi-private-spont").start()
        self.lan_apply()

    # ---------- calls ----------
    def call(self, did: str) -> "CallSession":
        c = self.calls.get(did)
        if not c or c.closed:
            c = self.calls[did] = CallSession(self, did)
        return c

    def end_call(self, did: str):
        c = self.calls.pop(did, None)
        if c:
            c.close()

    def phone_call(self, confirm: bool = False) -> dict:
        """Twilio fallback: only to the creator's own number, only when grim explicitly asked."""
        if not confirm:
            raise PermissionError("phone calls need an explicit 'call my phone'")
        if os.environ.get("LUMI_PRIVATE_NO_REAL_CALLS"):
            m = self.add("lumi", "text", "(test mode: I would call your phone now)")
            return {"dry_run": True, "reply": m}
        try:
            d = json.loads((Path(self.brain.root) / "creator_control.json").read_text("utf-8"))
            ph = d.get("phone", "")
        except (OSError, ValueError):
            ph = ""
        if not ph:
            return {"reply": self.add("lumi", "text", "I don't have your number yet - set it in Prank calls > Creator.")}
        try:
            c = self.brain.calls().start(ph, "Call the creator (grim): he asked you to call from Lumi Private. "
                                             "Chat with him warmly.")
            return {"reply": self.add("lumi", "text", "calling your phone now 📞"), "call": c.get("id")}
        except Exception as e:
            return {"reply": self.add("lumi", "text", f"couldn't call your phone: {str(e)[:120]}", error=True)}

    # ---------- LAN listener (only Lumi Private routes) ----------
    def lan_apply(self):
        want = self.settings()["lan"]
        if want and not self.lan:
            try:
                from .private_api import lan_app
                import uvicorn
                cfg = uvicorn.Config(lan_app(self), host="127.0.0.1", port=self.settings()["lan_port"], log_level="warning")
                srv = uvicorn.Server(cfg)
                srv.install_signal_handlers = lambda: None
                threading.Thread(target=srv.run, daemon=True, name="lumi-private-lan").start()
                self.lan = srv
            except Exception as e:
                self.lan_error = str(e)[:200]
        elif not want and self.lan:
            self.lan.should_exit = True
            self.lan = None

    def lan_urls(self) -> list[str]:
        import socket
        ips = set()
        try:
            s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
            s.connect(("10.255.255.255", 1))
            ips.add(s.getsockname()[0])
            s.close()
        except Exception:
            pass
        return [f"http://{ip}:{self.settings()['lan_port']}" for ip in sorted(ips) if not ip.startswith("127.")]

    def public_url(self) -> str:
        try:
            return (self.brain.calls()._get("public_url") or "").rstrip("/")
        except Exception:
            return ""

    def status(self) -> dict:
        return {"devices": self.devices(), "settings": self.settings(), "off_record": self.off_record(),
                "messages": len(self.msgs), "public_url": self.public_url(), "lan_urls": self.lan_urls(),
                "lan_running": bool(self.lan), "lan_error": getattr(self, "lan_error", ""),
                "key_store": getattr(self, "key_store", "?"), "model": self.private_model()[0], "persona": private_persona.get(self.brain.root),
                "stt": self.brain.stt.available(), "calls_active": [k for k, c in self.calls.items() if not c.closed]}


class CallSession:
    """In-app voice call: phone streams 16 kHz mono int16 PCM chunks (encrypted); energy VAD finds his turns;
    Whisper -> LumiChat (private persona) -> Kokoro; replies stream back as encrypted WAV. Barge-in: speech while
    she talks (or a 'barge' from the phone) bumps the generation so stale audio is dropped and the phone stops."""
    SR = 16000
    THR = 0.018
    END_SIL = 0.7
    MAX_UTT = 20.0

    def __init__(self, lp: LumiPrivate, did: str):
        import numpy as np
        self.np = np
        self.lp, self.did = lp, did
        self.q: queue.Queue = queue.Queue()
        self.buf: list = []
        self.in_speech, self.sil, self.closed = False, 0.0, False
        self.gen = 0
        self.speaking_until = 0.0
        self.transcript: list[dict] = []
        self.started = time.time()
        self.th = threading.Thread(target=self._work, daemon=True, name=f"lumi-private-call-{did}")
        self.th.start()
        self.q.put(("open", None))

    def send(self, p: dict):
        self.lp.push({**p, "call_gen": self.gen}, only=self.did)

    def feed(self, pcm_bytes: bytes):
        np = self.np
        a = np.frombuffer(pcm_bytes, dtype=np.int16).astype(np.float32) / 32768.0
        if not a.size:
            return
        lvl = float(np.sqrt(np.mean(a * a)))
        dur = a.size / self.SR
        if lvl > self.THR:
            if not self.in_speech:
                self.in_speech = True
                if time.time() < self.speaking_until:
                    self.barge()
            self.sil = 0.0
            self.buf.append(a)
        elif self.in_speech:
            self.buf.append(a)
            self.sil += dur
            if self.sil >= self.END_SIL:
                self._flush()
        if self.in_speech and sum(x.size for x in self.buf) / self.SR > self.MAX_UTT:
            self._flush()

    def _flush(self):
        np = self.np
        a = np.concatenate(self.buf) if self.buf else np.zeros(0, np.float32)
        self.buf, self.in_speech, self.sil = [], False, 0.0
        if a.size / self.SR >= 0.3:
            self.q.put(("said", a))

    def barge(self):
        self.gen += 1
        self.speaking_until = 0.0
        self.send({"t": "call_stop"})

    def say(self, text: str, gen: int):
        if gen != self.gen or self.closed:
            return
        self.transcript.append({"who": "lumi", "text": text})
        self.send({"t": "call_text", "who": "lumi", "text": text})
        try:
            wav = self.lp.tts_wav(text)
        except Exception as e:
            self.send({"t": "call_error", "e": f"voice failed: {str(e)[:120]}"})
            return
        if gen != self.gen or self.closed:
            return
        self.speaking_until = time.time() + max(0.5, (len(wav) - 44) / 2 / 24000)
        self.send({"t": "call_audio", "wav": b64e(wav)})

    def _work(self):
        from .visemes import write_wav
        while not self.closed:
            try:
                kind, a = self.q.get(timeout=0.5)
            except queue.Empty:
                if time.time() - self.started > 3600:
                    self.close("time limit")
                continue
            if kind == "close":
                break
            g = self.gen
            try:
                if kind == "open":
                    self.send({"t": "call", "state": "connected"})
                    hi = self.lp.think("(He just started a voice call with you in Lumi Private. Pick up with one short "
                                       "line.)", CALL_RULES, 60, hist=6)
                    self.say(hi, g)
                elif kind == "said":
                    wav = write_wav(a, self.SR)
                    text = self.lp.transcribe(wav, "audio/wav")
                    if not text:
                        continue
                    self.transcript.append({"who": "grim", "text": text})
                    self.send({"t": "call_text", "who": "grim", "text": text})
                    g = self.gen
                    private_persona._tl.fast = True        # voice calls need speed: LumiChat, not the 7B
                    try:
                        reply = self.lp.think(text, CALL_RULES, 90, hist=10)
                    finally:
                        private_persona._tl.fast = False
                    self.say(reply, g)
            except Exception as e:
                self.send({"t": "call_error", "e": str(e)[:160]})

    def close(self, reason: str = "ended"):
        if self.closed:
            return
        self.closed = True
        self.q.put(("close", None))
        self.send({"t": "call", "state": "ended", "reason": reason})
        if self.transcript and not self.lp.off_record():
            self.lp.add("lumi", "call", "Voice call · " + str(len(self.transcript)) + " turns",
                        transcript=self.transcript[-60:], dur=round(time.time() - self.started))
