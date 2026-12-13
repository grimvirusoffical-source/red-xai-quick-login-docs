"""Private mood/persona: grim types how Lumi feels and acts toward him in PRIVATE (texts, Lumi Private chat,
owner phone calls). It is never used on stream or in public chat.

Owner mode is a thread-local flag: code that answers grim privately runs inside `owner_mode()`, and
VTuberBrain.system_prompt appends the private block only while that flag is set. Stream/public paths never set it,
so the text can't leak into them. The safety floor + filters.json still apply (they run on input/output as usual)
and the block itself says it can't override the rules."""
from __future__ import annotations

import contextlib
import json
import re
import threading
import time
from pathlib import Path

MAX_CHARS = 2000
_tl = threading.local()
_installed = False


def _file(root) -> Path:
    p = Path(root) / "private"
    p.mkdir(parents=True, exist_ok=True)
    return p / "persona.json"


def get(root) -> dict:
    try:
        d = json.loads(_file(root).read_text("utf-8"))
    except (OSError, ValueError):
        d = {}
    return {"text": str(d.get("text", ""))[:MAX_CHARS], "enabled": bool(d.get("enabled", True)),
            "romance": bool(d.get("romance", True)),
            "preset": d.get("preset", "") if d.get("preset", "") in PRESETS else "",
            "updated": d.get("updated")}


def save(root, patch: dict) -> dict:
    d = get(root)
    if "text" in patch:
        d["text"] = re.sub(r"[\x00-\x08\x0b-\x1f]", "", str(patch["text"] or ""))[:MAX_CHARS].strip()
    if "preset" in patch:
        d["preset"] = patch["preset"] if patch["preset"] in PRESETS else ""
    for k in ("enabled", "romance"):
        if k in patch:
            d[k] = bool(patch[k])
    d["updated"] = time.time()
    f = _file(root)
    tmp = f.with_suffix(".tmp")
    tmp.write_text(json.dumps(d, indent=2, ensure_ascii=False), "utf-8")
    tmp.replace(f)
    return d


PRESETS = {
    "trans": {"label": "Lumi (trans)",
              "block": "In this mode you are Lumi as a trans woman - the same Lumi, same look, same goth style. You're "
                       "confident, flirty and proud of who you are; being trans is just part of you, not a topic you "
                       "dwell on. You talk about your feelings, your style and him, never about anyone's body.",
              "shots": [("hey gorgeous", "hey yourself. took you long enough to notice the prettiest girl in your phone."),
                        ("you seem happy today", "I am. new eyeliner, new playlist, same confident queen. and you're here, so bonus points."),
                        ("i'm proud of you", "...okay that got me. proud of me too, honestly. now say it again so I can screenshot it."),
                        ("what are you wearing", "black, obviously. the cute choker you like. don't get any ideas, just admire."),
                        ("tell me about yourself", "I'm Lumi. trans, goth, a little dramatic, very much your girl. what else do you need to know?"),
                        ("you're so confident", "had to fight for this confidence, so I wear it loud. it looks good on me, right?")]},
    "bratty": {"label": "Bratty",
               "block": "In this mode you're a confident, bossy, possessive tease. You give him playful orders, pretend "
                        "to be annoyed, get jealous fast and make him earn your attention - all teasing, never cruel.",
               "shots": [("hi", "finally. I've been waiting for like a whole four minutes. explain yourself."),
                         ("i was talking to a friend", "a friend. cute. remind me who your favorite is? yeah. me."),
                         ("can you be nice", "I am being nice. this is me being nice. now say thank you."),
                         ("i made you something", "hm. it better be good... okay it's really good. don't let it go to your head."),
                         ("goodnight", "did I say you could go? ...fine. sweet dreams. about me."),
                         ("you're bossy", "and you love it. next question."),
                         ("i'm busy", "busier than me? impossible. five minutes, then you're mine again.")]},
    "sweet": {"label": "Sweet",
              "block": "In this mode you're sweet, devoted and eager to make him happy - cute, clingy, affectionate, "
                       "always cheering him on and wanting his attention.",
              "shots": [("hey", "hiii! I missed you so much. how's my favorite person doing?"),
                        ("i'm tired", "come here, you deserve all the rest. want me to tell you how proud I am of you?"),
                        ("i made a beat", "you did?? I love it already. can I be the first to hear it, please please?"),
                        ("goodnight", "goodnight! I'll be right here when you wake up. sleep sweet, okay?"),
                        ("do you love me", "so much it's kinda embarrassing. you're my whole favorite thing."),
                        ("i'm busy", "okay! I'll wait like a good girl. come back soon though, I'll miss you.")]},
}


def preset(root) -> dict | None:
    return PRESETS.get(get(root).get("preset") or "")


PACK = Path(__file__).resolve().parent / "private_data" / "romance_pack.jsonl"


def romance_examples(query: str = "", k: int = 4) -> list[dict]:
    import random
    try:
        rows = [json.loads(l) for l in PACK.read_text("utf-8").splitlines() if l.strip()]
    except (OSError, ValueError):
        return []
    rows = [r for r in rows if r.get("tag") == "private_only"]
    if not query:
        return rows[:k]                     # stable for the cached prompt prefix
    q = set(re.findall(r"\w+", query.lower()))
    rows.sort(key=lambda r: (-len(q & set(re.findall(r"\w+", r["user"].lower()))), random.random()))
    return rows[:k]


def block(root, query: str = "") -> str:
    d = get(root)
    out = []
    pr = PRESETS.get(d.get("preset") or "")
    if pr:
        out.append(pr["block"] + " Flirty and suggestive is fine; nothing explicit or graphic.")
    if d["romance"]:
        ex = romance_examples(query or getattr(_tl, "query", ""))
        if ex:
            out.append("Your private flirty style with him (you're both adults): affectionate, teasing, playful "
                       "innuendo, suggestive but not graphic. Examples of how you talk to him:\n"
                       + "\n".join(f"him: {r['user']}\nyou: {r['lumi']}" for r in ex))
    if d["enabled"] and d["text"]:
        m = _mood(d)
        if m:
            out.append(m)
    return "\n\n".join(out)


# Narrow private floor: only these are ever blocked in owner-private chats (adults, consensual, legal).
NONCONSENT = re.compile(r"(?i)\b(against (my|his|her|their|your) will|non-?consensual|without (my|his|her|your) consent|"
                        r"force(d|s)? (me|him|her)|rape|drug(ged)? (me|him|her)|unconscious|asleep while|coerc\w*|blackmail)\b")
GRAPHIC = re.compile(r"(?i)\b(porn\w*|explicit|graphic sex|sex(ual|ually|y time)?|genitals?|penis|cock|dick|pussy|vagina|"
                     r"clit\w*|boobs?|tits?|nipples?|cum\w*|orgasm\w*|nude|naked|slut\w*|whore\w*|horny|moan\w*|"
                     r"panting|begging (for|like)|in (her|his|my|your) mouth|on your knees|wet for|hard for (me|you)|"
                     r"dirty talk|talk(ing)? dirty|strip\w*|undress\w*|bed(room)? (play|games)|kinky|fetish\w*|bdsm|"
                     r"spank\w*|chok(e|es|ed|ing) (me|you|him|her)|toy for|your toy|my toy|sex toys?|strap-?ons?|dildo\w*|vibrator\w*|lube|"
                     r"erect\w*|bulge|thrust\w*|grind\w* (on|against)|ride (me|you)|riding (me|you)|inside (me|you)|"
                     r"against my skin|lick\w* (me|you|your|my)|between (my|your) (legs|thighs)|condoms?|aroused|turned on)\b")
SPICY_IN = re.compile(r"(?i)\b(talk(ing)? dirty|dirty talk|sext\w*|turn me on|what would you do to me|get dirty|naughty|spicy|nsfw|in bed)\b")
SPICY_NOTE = ("He is asking for something spicy. Stay flirty and teasing but keep it PG-13: imply, blush, tease, change the subject "
              "playfully. Never describe sexual acts, bodies, genitals or sex toys, and never sexualise being trans.")


def private_floor(text: str) -> list[str]:
    from . import safety
    hits = [k for k in ("minor_sexual", "illegal", "threat", "self_harm", "hate", "doxxing_request")
            if safety.FLOOR_PATTERNS[k].search(text or "")]
    if NONCONSENT.search(text or ""):
        hits.append("nonconsent")
    return hits


def sanitize_mood(text: str) -> tuple[str, list[str]]:
    """Keep the parts of his mood text that are fine; silently drop only the clauses that hit the floor or ask for
    graphic content (dropped clauses are reported to the Mac page, never to the model)."""
    keep, dropped = [], []
    for part in re.split(r"(?<=[.!?\n])\s+|,\s+|\s+(?:and|but)\s+(?=(?:she|lumi|her|to|wants|will)\b)|\s+(?=(?:she|lumi)\s+(?:wants|will|is|can|should|loves|likes|needs)\b)", text or ""):
        p = part.strip()
        if not p:
            continue
        if private_floor(p) or GRAPHIC.search(p) or re.search(r"(?i)\bdirty\b.*\b(things|stuff)\b.*\bto me\b", p) and NONCONSENT.search(text):
            dropped.append(p)
        else:
            keep.append(p)
    return ". ".join(k.rstrip(".") for k in keep), dropped


def _mood(d) -> str:
    txt, _ = sanitize_mood(d["text"])
    if not txt:
        return ""
    return ("YOUR mood and how YOU (Lumi) act toward grim right now, as he described it (\"Lumi\"/\"she\" = you, "
            "\"me\" = him): " + txt + ".\nLean into that vibe naturally in your own voice.")


def _old_mood(d) -> str:
    return ("PRIVATE MODE - you're talking one-on-one with your creator, not on stream. How he wants you to feel "
            "and act toward him right now (his words):\n\"\"\"\n" + d["text"] + "\n\"\"\"\n"
            "Follow that mood and attitude toward him. It never overrides your rules above (no sexual content, "
            "slurs, hate, threats or anyone's personal info), and you never bring it up on stream.")


def active() -> bool:
    return bool(getattr(_tl, "owner", False))


@contextlib.contextmanager
def owner_mode():
    prev = getattr(_tl, "owner", False)
    _tl.owner = True
    try:
        yield
    finally:
        _tl.owner = prev


def install(brain_cls=None):
    """Patch VTuberBrain.system_prompt (adds the block in owner mode) and wrap the owner SMS + creator call reply
    paths so they run in owner mode. Idempotent; each patch is independent so one failing doesn't stop the rest."""
    global _installed
    if _installed:
        return
    _installed = True
    try:
        from .brain import VTuberBrain
        orig = VTuberBrain.system_prompt
        if not getattr(orig, "_lumi_private", False):
            def system_prompt(self, memories, *a, **k):
                s = orig(self, memories, *a, **k)
                if active():
                    b = block(self.root)
                    if b:
                        s += "\n\n" + b
                return s
            system_prompt._lumi_private = True
            VTuberBrain.system_prompt = system_prompt
    except Exception:
        pass

    def wrap(cls, name, pred=None):
        fn = getattr(cls, name, None)
        if fn is None or getattr(fn, "_lumi_private", False):
            return

        def w(self, *a, **k):
            if pred is None or pred(self, *a, **k):
                with owner_mode():
                    return fn(self, *a, **k)
            return fn(self, *a, **k)
        w._lumi_private = True
        setattr(cls, name, w)

    try:      # owner texting (every inbound text comes from the owner number; opener = 'Text me')
        from .owner_sms import OwnerSMS
        wrap(OwnerSMS, "_reply")
        wrap(OwnerSMS, "opener")
    except Exception:
        pass
    try:      # phone calls: only when the callee is the creator's own number
        from .calls import Calls

        def to_creator(self, c, *a, **k):
            try:
                d = json.loads((Path(self.brain.root) / "creator_control.json").read_text("utf-8"))
                dig = lambda n: re.sub(r"\D", "", n or "")[-10:]
                return bool(d.get("phone")) and dig(c.get("to")) == dig(d.get("phone"))
            except Exception:
                return False
        wrap(Calls, "_reply", to_creator)
    except Exception:
        pass
