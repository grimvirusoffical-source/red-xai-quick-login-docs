"""Creator knowledge (persona RAG): verified facts about grim's music (GRIM-VIRUs) and programming (MainDirectory).
File: <home>/vtuber/knowledge/creator.json  {facts:[{fact, source}], unknown:[...], rule}.
Injected into her system prompt only when the message is about her creator or his music, so small models stay
focused, and always with the "say you're not sure, don't invent" rule."""
from __future__ import annotations

import json
import re
from pathlib import Path

TOPIC = re.compile(r"grim|virus|virrus|main\s*directory|maindirectory|fogspit|creator|made you|built you|your (dad|maker|dev)|"
                   r"\brap|rapper|song|track|album|\bep\b|single|music|lyric|discograph|spotify|apple music|"
                   r"off the meds|glass half|dark dreams|reveal|move smooth|tick tock|tic toc|monroe|spare lens|"
                   r"snow makes|no love zone|10 bodies|dancing with the devil|deadman|viral infection", re.I)


class Knowledge:
    def __init__(self, root: Path):
        self.dir = Path(root) / "knowledge"
        self.file = self.dir / "creator.json"

    def data(self) -> dict:
        try:
            return json.loads(self.file.read_text("utf-8"))
        except (OSError, ValueError):
            return {}

    def relevant(self, text: str) -> bool:
        return bool(text and TOPIC.search(text))

    def block(self, text: str = "", force: bool = False) -> str:
        d = self.data()
        if not d or not (force or self.relevant(text)):
            return ""
        lines = ["Verified facts about your creator (from public music stores/press; only use these):"]
        lines += [f"- {f['fact']}" for f in d.get("facts", []) if f.get("fact")]
        if d.get("unknown"):
            lines.append("Unknown / not verified (say you're not sure if asked):")
            lines += [f"- {u}" for u in d["unknown"]]
        lines.append(d.get("rule") or "If it's not listed, say you're not sure. Never invent songs, lyrics, dates or collabs.")
        return "\n".join(lines)
