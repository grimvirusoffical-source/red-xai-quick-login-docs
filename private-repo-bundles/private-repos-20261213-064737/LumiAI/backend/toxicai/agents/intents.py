"""Detect 'make an agent that...' in chat / Lumi Private and create + (optionally) start it."""
from __future__ import annotations

import re

from .store import ALL_TOOLS, DEFAULT_TOOLS

MAKE_RE = re.compile(
    r"(?is)^\s*(?:lumi[,:\s]+|!)?\s*"
    r"(?:(?:please|pls|can you|could you|would you)\s+)?"
    r"(?:make|create|spin\s*up|spawn|build|set\s*up)\s+"
    r"(?:me\s+|us\s+)?"
    r"(?:an?\s+)?"
    r"(?:new\s+)?"
    r"agents?\s+"
    r"(?:that\s+|to\s+|for\s+|which\s+|who\s+)?(?P<goal>.+?)\s*$"
)
STOP_RE = re.compile(r"(?is)^\s*(?:lumi[,:\s]+|!)?\s*(?:stop|kill|cancel)\s+(?:all\s+)?agents?\b")
LIST_RE = re.compile(r"(?is)^\s*(?:lumi[,:\s]+|!)?\s*(?:list|show|what)\s+(?:my\s+|the\s+)?agents?\b")

TOOL_HINTS = [
    (re.compile(r"\b(search|research|look\s*up|google|web|news|article|trend)\b", re.I),
     ["web_search", "web_fetch", "files", "notify_grim"]),
    (re.compile(r"\b(browser|click|form|login|page)\b", re.I),
     ["web_search", "web_fetch", "browser", "files", "notify_grim"]),
    (re.compile(r"\b(file|folder|organiz|clean\s*up|rename|sort)\b", re.I),
     ["files", "shell", "notify_grim"]),
    (re.compile(r"\b(shell|terminal|command|script)\b", re.I),
     ["shell", "files", "notify_grim"]),
    (re.compile(r"\b(screenshot|mouse|keyboard|click\s+on|type\s+into)\b", re.I),
     ["pc_screenshot", "pc_mouse", "pc_keyboard", "notify_grim"]),
    (re.compile(r"\b(image|picture|draw|selfie)\b", re.I),
     ["generate_image", "files", "notify_grim"]),
    (re.compile(r"\b(voice|speak|say|tts|audio)\b", re.I),
     ["tts", "files", "notify_grim"]),
    (re.compile(r"\b(every\s+\d+|hourly|daily|each\s+day|every\s+morning|on\s+a\s+schedule|recurring)\b", re.I),
     None),  # schedule hint only
]


def tools_for(goal: str) -> list[str]:
    picked = set(DEFAULT_TOOLS)
    for rx, tools in TOOL_HINTS:
        if tools and rx.search(goal):
            picked.update(tools)
    return [t for t in ALL_TOOLS if t in picked]


def schedule_for(goal: str) -> dict:
    m = re.search(r"every\s+(\d+)\s*(minute|min|hour|hr|h|day)s?", goal, re.I)
    if m:
        n, u = int(m.group(1)), m.group(2).lower()
        sec = n * (60 if u.startswith("m") else 3600 if u.startswith("h") else 86400)
        return {"kind": "interval", "every_sec": max(60, sec)}
    if re.search(r"\b(daily|each day|every morning|every night)\b", goal, re.I):
        at = "09:00"
        if re.search(r"night|evening", goal, re.I):
            at = "21:00"
        return {"kind": "daily", "at": at}
    if re.search(r"\b(when i (text|message)|on (private )?message|when (the )?stream starts)\b", goal, re.I):
        if re.search(r"stream starts", goal, re.I):
            return {"kind": "trigger", "event": "stream_start"}
        return {"kind": "trigger", "event": "private_message"}
    return {"kind": "once"}


def name_for(goal: str) -> str:
    g = re.sub(r"\s+", " ", goal).strip()
    return (g[:40] + "…") if len(g) > 40 else (g or "agent")


def handle_text(mgr, text: str) -> dict | None:
    """If `text` is an agent command, run it and return a reply dict; else None."""
    t = (text or "").strip()
    if STOP_RE.search(t):
        mgr.stop_all()
        return {"handled": True, "reply": "Okay — kill switch is on and every running agent was told to stop. "
                                         "Turn it off on the Agents page when you want them again."}
    if LIST_RE.search(t):
        agents = mgr.store.list()
        if not agents:
            return {"handled": True, "reply": "You don't have any agents yet. Say «make an agent that …» and I'll spin one up."}
        lines = [f"• {a['name']} [{a.get('status','?')}] — {(a.get('goal') or '')[:80]}" for a in agents[-15:]]
        return {"handled": True, "reply": "Your agents:\n" + "\n".join(lines)}
    m = MAKE_RE.search(t)
    if not m:
        return None
    goal = m.group("goal").strip(" .!")
    if len(goal) < 4:
        return {"handled": True, "reply": "Tell me what the agent should do — e.g. «make an agent that summarizes Twitch trends daily»."}
    try:
        a = mgr.create(name=name_for(goal), goal=goal, tools=tools_for(goal),
                       schedule=schedule_for(goal), source="chat")
        if a["schedule"]["kind"] == "once":
            mgr.enqueue(a["id"], reason="created-from-chat")
            when = "I started it."
        elif a["schedule"]["kind"] == "interval":
            when = f"It'll run every {a['schedule']['every_sec'] // 60} min."
        elif a["schedule"]["kind"] == "daily":
            when = f"It'll run daily at {a['schedule']['at']} (America/New_York)."
        else:
            when = f"It'll run on trigger «{a['schedule'].get('event')}»."
        return {"handled": True, "reply": f"On it — created agent «{a['name']}» ({a['id']}). {when} "
                                          f"Tools: {', '.join(a['tools']) or 'none'}. Open Agents to watch it.",
                "agent": a}
    except Exception as e:
        return {"handled": True, "reply": f"Couldn't create that agent: {e}"}
