"""Agent tools. Each returns a short text observation for the model. Risky ones ask grim first (approvals.py)."""
from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import time
from pathlib import Path

from . import policy

S, I, B = {"type": "string"}, {"type": "integer"}, {"type": "boolean"}


def _en(*v):
    return {"type": "string", "enum": list(v)}


SPECS = {
    "web_search": ("Search the public web. Returns titles, urls, snippets.",
                   {"query": S}, ["query"]),
    "web_fetch": ("Read the text of a public web page (robots.txt respected).",
                  {"url": S}, ["url"]),
    "browser": ("Headless browser. action=open (url) | text | links | forms | click (text) | fill (field, value) | "
                "submit | screenshot. Form Submit always needs grim's approval.",
                {"action": _en("open", "text", "links", "forms", "click", "fill", "submit", "screenshot"),
                 "url": S, "text": S, "field": S, "value": S}, ["action"]),
    "files": ("Read / write / list / move / delete files in YOUR workspace only. "
              "action=list|read|write|append|mkdir|move|copy|delete|info.",
              {"action": _en("list", "read", "write", "append", "mkdir", "move", "copy", "delete", "info"),
               "path": S, "to": S, "content": S}, ["action"]),
    "shell": ("Run a shell command. Commands that stay inside your workspace and only use an allow-listed program "
              "run automatically; anything else asks grim first. Never used for Keychain / password stores.",
              {"command": S}, ["command"]),
    "pc_screenshot": ("Take a screenshot of grim's Mac screen (needs Screen Recording permission).", {}, []),
    "pc_mouse": ("Move / click / drag the mouse on grim's Mac. Off by default; always asks grim first.",
                 {"action": _en("move", "click", "double", "right", "drag"), "x": I, "y": I, "x2": I, "y2": I},
                 ["action", "x", "y"]),
    "pc_keyboard": ("Type text or press keys on grim's Mac. Off by default; always asks grim first.",
                    {"text": S, "keys": S}, []),
    "generate_image": ("Generate an image with Lumi's image model. Returns a path in your workspace.",
                       {"prompt": S}, ["prompt"]),
    "tts": ("Speak text with Lumi's voice. Returns a wav path in your workspace.",
            {"text": S}, ["text"]),
    "notify_grim": ("Send grim a short note in Lumi Private (and as a Mac notification).",
                    {"text": S}, ["text"]),
    "spawn_agent": ("Create a child agent with a smaller goal. Depth and child count are limited.",
                    {"name": S, "goal": S, "tools": {"type": "array", "items": S},
                     "schedule": _en("once", "manual")}, ["name", "goal"]),
    "request_action": ("Ask grim to approve something you cannot do yourself (send a message, post, log in, buy...). "
                       "Describe exactly what and why. You must wait for his answer.",
                       {"kind": _en("shell_outside", "delete", "overwrite", "purchase", "send", "email", "sms",
                                    "call", "post", "login", "credentials", "form", "pc_control", "other"),
                        "summary": S, "detail": S}, ["kind", "summary"]),
    "social": ("Use YOUR OWN social accounts (Socials tab). action=browse|follow|like (run now) | post|reply|dm|go_live "
               "(wait in grim's Approvals queue; DMs and going live always do) | add_creator (put a public profile "
               "that sells subscriptions on grim's outreach review list) | draft_invite (a personal invite for a "
               "creator grim already approved; it waits for his approval). Never spam, never copy-paste.",
               {"action": _en("browse", "follow", "like", "post", "reply", "dm", "go_live", "add_creator",
                              "draft_invite"),
                "platform": _en("x", "instagram", "tiktok", "youtube", "twitch", "threads", "bluesky", "reddit",
                                "discord"),
                "url": S, "text": S, "handle": S, "name": S}, ["action", "platform"]),
    "remember": ("Save a short fact to your long-term memory for later runs.", {"note": S}, ["note"]),
    "note": ("Append a short working note to your scratchpad.", {"text": S}, ["text"]),
    "finish": ("You're done. Put the final answer for grim in summary.", {"summary": S}, ["summary"]),
}


def schema_for(tools: list[str]) -> dict:
    names = [t for t in tools if t in SPECS] + ["remember", "note", "finish"]
    props = {}
    for n in names:
        desc, p, req = SPECS[n]
        props[n] = {"type": "object", "description": desc,
                    "properties": p, "required": req, "additionalProperties": False}
    return {
        "type": "object",
        "properties": {
            "thought": {"type": "string", "description": "One short sentence of private reasoning."},
            "tool": {"type": "string", "enum": names},
            "args": {"type": "object"},
        },
        "required": ["thought", "tool", "args"],
        "additionalProperties": False,
    }


def tools_prompt(tools: list[str]) -> str:
    lines = []
    for n in [t for t in tools if t in SPECS] + ["remember", "note", "finish"]:
        lines.append(f"- {n}: {SPECS[n][0]}")
    return "\n".join(lines)


class Tools:
    def __init__(self, mgr, agent: dict, run_id: str, stop_evt):
        self.mgr, self.agent, self.run_id, self.stop = mgr, agent, run_id, stop_evt
        self.ws = mgr.store.workspace(agent["id"])
        self._browser = None
        self.allowed = set(agent.get("tools") or []) | {"remember", "note", "finish"}

    def close(self):
        if self._browser:
            try:
                self._browser["page"].context.browser.close()
            except Exception:
                pass
            try:
                self._browser["pw"].stop()
            except Exception:
                pass
            self._browser = None

    def run(self, name: str, args: dict) -> str:
        if name not in self.allowed:
            return f"ERROR: tool '{name}' is not allowed for this agent"
        args = args or {}
        try:
            fn = getattr(self, "t_" + name, None)
            if fn is None:
                return f"ERROR: unknown tool {name}"
            out = fn(**{k: v for k, v in args.items() if k in SPECS.get(name, ("", {}, []))[1] or k in ("note", "text", "summary", "kind", "detail", "command", "prompt", "query", "url", "path", "to", "content", "action", "field", "value", "x", "y", "x2", "y2", "keys", "goal", "name", "tools", "schedule", "platform", "handle")})
            return policy.redact(str(out))[:4000]
        except TypeError as e:
            return f"ERROR: bad args for {name}: {e}"
        except Exception as e:
            return f"ERROR: {type(e).__name__}: {e}"[:500]

    def _ask(self, kind: str, summary: str, detail: str = "") -> bool:
        c = self.mgr.approvals.request(self.agent, self.run_id, kind, summary, detail, stop_evt=self.stop)
        return c.get("status") == "approved"

    # ---------- web ----------
    def t_web_search(self, query: str = "") -> str:
        from ..vtuber import private_web as pw
        hits = pw.search(str(query)[:200], n=5)
        if not hits:
            return "no results"
        return "\n".join(f"- {h['title']}\n  {h['url']}\n  {h.get('snippet','')[:200]}" for h in hits)

    def t_web_fetch(self, url: str = "") -> str:
        from ..vtuber import private_web as pw
        r = pw.read(str(url)[:500], 2500)
        if r.get("error"):
            return f"ERROR: {r['error']}"
        return f"# {r.get('title','')}\n{r['url']}\n\n{r.get('text','')}"

    # ---------- browser ----------
    def _br(self):
        if self._browser:
            return self._browser["page"]
        from playwright.sync_api import sync_playwright
        pw = sync_playwright().start()
        b = pw.chromium.launch(headless=True, args=["--disable-dev-shm-usage", "--no-sandbox"])
        page = b.new_page(viewport={"width": 1280, "height": 900},
                          user_agent="LumiAI-Agent/1.0 (+personal assistant; respects robots.txt)")
        self._browser = {"pw": pw, "page": page}
        return page

    def t_browser(self, action: str = "text", url: str = "", text: str = "", field: str = "", value: str = "") -> str:
        from ..vtuber import private_web as pw
        page = self._br()
        if action == "open":
            if not pw.allowed(url):
                return "ERROR: blocked by robots.txt or not a public URL"
            if any(k in (url or "").lower() for k in ("login", "signin", "sign-in", "auth", "oauth", "account")):
                if not self._ask("login", f"Open what looks like a login page: {url}", url):
                    return "DENIED by grim"
            page.goto(url, wait_until="domcontentloaded", timeout=25000)
            return f"opened {page.url} · title: {page.title()}"
        if action == "text":
            t = page.inner_text("body")
            return re.sub(r"\s+", " ", t)[:3000]
        if action == "links":
            links = page.eval_on_selector_all("a[href]",
                "els => els.slice(0,40).map(a => ({t:(a.innerText||'').trim().slice(0,80), h:a.href}))")
            return "\n".join(f"- {l['t'] or '(no text)'}: {l['h']}" for l in links) or "(no links)"
        if action == "forms":
            forms = page.eval_on_selector_all("form", """els => els.slice(0,8).map(f => ({
              action: f.action, method: f.method,
              fields: [...f.querySelectorAll('input,textarea,select')].slice(0,20).map(i =>
                ({name:i.name||i.id||'', type:i.type||i.tagName, placeholder:i.placeholder||''}))
            }))""")
            return json.dumps(forms, indent=1)[:3000]
        if action == "click":
            page.get_by_text(text, exact=False).first.click(timeout=8000)
            return f"clicked '{text}' · now at {page.url}"
        if action == "fill":
            sel = f"[name='{field}'],#{field},[placeholder='{field}']"
            page.locator(sel).first.fill(value or "", timeout=8000)
            return f"filled '{field}'"
        if action == "submit":
            if not self._ask("form", f"Submit a form on {page.url}", page.url):
                return "DENIED by grim"
            page.locator("form").first.evaluate("f => f.submit()")
            page.wait_for_load_state("domcontentloaded", timeout=15000)
            return f"submitted · now at {page.url}"
        if action == "screenshot":
            p = self.ws / f"shot_{int(time.time())}.png"
            page.screenshot(path=str(p), full_page=False)
            return f"saved {p.name}"
        return f"ERROR: unknown browser action {action}"

    # ---------- files ----------
    def t_files(self, action: str = "list", path: str = ".", to: str = "", content: str = "") -> str:
        if action == "list":
            d = policy.resolve(self.ws, path or ".")
            if not d.is_dir():
                return f"ERROR: not a directory: {path}"
            rows = []
            for c in sorted(d.iterdir())[:200]:
                try:
                    rows.append(f"{'d' if c.is_dir() else 'f'} {c.relative_to(self.ws)}  {c.stat().st_size}")
                except OSError:
                    continue
            return "\n".join(rows) or "(empty)"
        if action == "info":
            p = policy.resolve(self.ws, path)
            if not p.exists():
                return "missing"
            st = p.stat()
            return f"{'dir' if p.is_dir() else 'file'} size={st.st_size} mtime={time.strftime('%Y-%m-%d %H:%M', time.localtime(st.st_mtime))}"
        if action == "read":
            p = policy.resolve(self.ws, path)
            if not p.is_file():
                return "ERROR: not a file"
            data = p.read_bytes()[:80_000]
            try:
                return data.decode("utf-8")
            except UnicodeDecodeError:
                return f"(binary, {len(data)} bytes, hex head) " + data[:80].hex()
        if action == "mkdir":
            policy.resolve(self.ws, path).mkdir(parents=True, exist_ok=True)
            return "ok"
        if action in ("write", "append"):
            p = policy.resolve(self.ws, path)
            if action == "write" and p.exists() and p.is_file():
                if not self._ask("overwrite", f"Overwrite {p.relative_to(self.ws)}", str(p.relative_to(self.ws))):
                    return "DENIED by grim"
            p.parent.mkdir(parents=True, exist_ok=True)
            if action == "write":
                p.write_text(content or "", "utf-8")
            else:
                with open(p, "a", encoding="utf-8") as f:
                    f.write(content or "")
            return f"wrote {len(content or '')} chars to {p.relative_to(self.ws)}"
        if action in ("move", "copy"):
            src, dst = policy.resolve(self.ws, path), policy.resolve(self.ws, to)
            if dst.exists() and dst.is_file():
                if not self._ask("overwrite", f"Overwrite {dst.relative_to(self.ws)}", str(dst.relative_to(self.ws))):
                    return "DENIED by grim"
            dst.parent.mkdir(parents=True, exist_ok=True)
            (shutil.move if action == "move" else shutil.copy2)(src, dst)
            return f"{action}d → {dst.relative_to(self.ws)}"
        if action == "delete":
            p = policy.resolve(self.ws, path)
            if not self._ask("delete", f"Delete {p.relative_to(self.ws)}", str(p.relative_to(self.ws))):
                return "DENIED by grim"
            if p.is_dir():
                shutil.rmtree(p)
            else:
                p.unlink()
            return "deleted"
        return f"ERROR: unknown files action {action}"

    # ---------- shell ----------
    def t_shell(self, command: str = "") -> str:
        cmd = (command or "").strip()
        if not cmd:
            return "ERROR: empty command"
        hits = policy.blocked(cmd, getattr(self.mgr, "brain_root", None))
        if "secret_store" in hits or "illegal_or_tos" in hits:
            return "ERROR: that command is never allowed (" + ", ".join(hits) + ")"
        level, why = policy.classify_shell(cmd, self.ws)
        if level == "never":
            return f"ERROR: never allowed — {why}"
        if level == "approval":
            if not self._ask("shell_outside" if "outside" in why or "allow-list" in why else "credentials" if "credential" in why else "other",
                             f"Shell: {cmd[:180]}", f"{why}\n\n{cmd}"):
                return "DENIED by grim"
            outside = True
        else:
            outside = False
        return self._run_shell(cmd, outside)

    def _run_shell(self, cmd: str, outside: bool) -> str:
        profile = policy.sandbox_profile(self.ws, allow_outside_writes=outside)
        pf = self.ws / ".sandbox.sb"
        pf.write_text(profile, "utf-8")
        env = policy.clean_env(self.ws)
        use_sb = shutil.which("sandbox-exec") is not None
        argv = (["sandbox-exec", "-f", str(pf), "/bin/zsh", "-lc", cmd] if use_sb
                else ["/bin/zsh", "-lc", cmd])
        try:
            p = subprocess.run(argv, cwd=str(self.ws), env=env, capture_output=True, text=True, timeout=60)
        except subprocess.TimeoutExpired:
            return "ERROR: timed out after 60s"
        out = ((p.stdout or "") + (("\n" + p.stderr) if p.stderr else "")).strip()
        return f"exit {p.returncode}\n{out}"[:3500]

    # ---------- PC control ----------
    def _pc_on(self) -> str | None:
        if not self.mgr.store.settings()["pc_control"]:
            return "ERROR: PC control is off. Grim can turn it on on the Agents page."
        return None

    def t_pc_screenshot(self) -> str:
        if (e := self._pc_on()):
            return e
        if not self._ask("pc_control", "Take a screenshot of your Mac"):
            return "DENIED by grim"
        p = self.ws / f"screen_{int(time.time())}.png"
        r = subprocess.run(["/usr/sbin/screencapture", "-x", "-C", str(p)], capture_output=True, text=True, timeout=20)
        if r.returncode or not p.exists():
            return ("ERROR: screencapture failed. On macOS, open System Settings → Privacy & Security → "
                    "Screen Recording and allow LumiAI (or Terminal if you launched it that way). "
                    + (r.stderr or "")[:200])
        return f"saved {p.name} ({p.stat().st_size} bytes)"

    def t_pc_mouse(self, action: str = "click", x: int = 0, y: int = 0, x2: int = 0, y2: int = 0) -> str:
        if (e := self._pc_on()):
            return e
        if not self._ask("pc_control", f"Mouse {action} at ({x},{y})", f"action={action} x={x} y={y} x2={x2} y2={y2}"):
            return "DENIED by grim"
        return self._mouse(action, int(x), int(y), int(x2), int(y2))

    def t_pc_keyboard(self, text: str = "", keys: str = "") -> str:
        if (e := self._pc_on()):
            return e
        if not self._ask("pc_control", f"Type / press keys: {(text or keys)[:80]}", (text or keys)[:400]):
            return "DENIED by grim"
        return self._keys(text or "", keys or "")

    def _mouse(self, action, x, y, x2, y2) -> str:
        # Prefer cliclick if installed; else AppleScript System Events (needs Accessibility).
        if shutil.which("cliclick"):
            m = {"move": f"m:{x},{y}", "click": f"c:{x},{y}", "double": f"dc:{x},{y}",
                 "right": f"rc:{x},{y}", "drag": f"dd:{x},{y} du:{x2},{y2}"}
            r = subprocess.run(["cliclick"] + m[action].split(), capture_output=True, text=True, timeout=10)
            return "ok" if r.returncode == 0 else f"ERROR: {r.stderr or r.stdout}"
        script = {
            "move": f'tell application "System Events" to set position of mouse to {{{x}, {y}}}',
            "click": f'tell application "System Events" to click at {{{x}, {y}}}',
            "double": f'tell application "System Events" to double click at {{{x}, {y}}}',
            "right": f'tell application "System Events" to right click at {{{x}, {y}}}',
            "drag": f'tell application "System Events"\nset position of mouse to {{{x}, {y}}}\n'
                    f'-- drag not supported without cliclick; click destination\nclick at {{{x2}, {y2}}}\nend tell',
        }.get(action)
        if not script:
            return f"ERROR: unknown mouse action {action}"
        r = subprocess.run(["osascript", "-e", script], capture_output=True, text=True, timeout=10)
        if r.returncode:
            return ("ERROR: Accessibility permission needed. System Settings → Privacy & Security → Accessibility → "
                    "allow LumiAI. " + (r.stderr or "")[:200])
        return "ok"

    def _keys(self, text: str, keys: str) -> str:
        if text:
            # escape for AppleScript
            t = text.replace("\\", "\\\\").replace('"', '\\"')
            r = subprocess.run(["osascript", "-e", f'tell application "System Events" to keystroke "{t}"'],
                               capture_output=True, text=True, timeout=15)
            if r.returncode:
                return ("ERROR: Accessibility permission needed. System Settings → Privacy & Security → Accessibility → "
                        "allow LumiAI. " + (r.stderr or "")[:200])
            return f"typed {len(text)} chars"
        if keys:
            # keys like "cmd+c" or "return"
            parts = keys.lower().replace(" ", "").split("+")
            key, mods = parts[-1], parts[:-1]
            mmap = {"cmd": "command down", "command": "command down", "ctrl": "control down", "control": "control down",
                    "alt": "option down", "option": "option down", "shift": "shift down"}
            using = ", ".join(mmap[m] for m in mods if m in mmap)
            key_map = {"return": "return", "enter": "return", "tab": "tab", "esc": "escape", "escape": "escape",
                       "space": "space", "delete": "delete", "backspace": "delete", "up": "up arrow",
                       "down": "down arrow", "left": "left arrow", "right": "right arrow"}
            k = key_map.get(key, key if len(key) == 1 else None)
            if k is None:
                return f"ERROR: unknown key {keys}"
            using_clause = f" using {{{using}}}" if using else ""
            if len(k) == 1:
                expr = f'tell application "System Events" to keystroke "{k}"{using_clause}'
            else:
                expr = f'tell application "System Events" to key code 36{using_clause}' if k == "return" else \
                       f'tell application "System Events" to keystroke (ASCII character 9){using_clause}' if k == "tab" else \
                       f'tell application "System Events" to key code {{"escape":53,"delete":51,"space":49,"up arrow":126,"down arrow":125,"left arrow":123,"right arrow":124}}\'s {json.dumps(k)} '
                # simpler: use keystroke for letters, key code map for specials
                codes = {"return": 36, "tab": 48, "escape": 53, "delete": 51, "space": 49,
                         "up arrow": 126, "down arrow": 125, "left arrow": 123, "right arrow": 124}
                expr = f'tell application "System Events" to key code {codes[k]}{using_clause}'
            r = subprocess.run(["osascript", "-e", expr], capture_output=True, text=True, timeout=10)
            if r.returncode:
                return "ERROR: " + (r.stderr or "Accessibility denied")[:200]
            return f"pressed {keys}"
        return "ERROR: give text or keys"

    # ---------- media ----------
    def t_generate_image(self, prompt: str = "") -> str:
        prompt = (prompt or "").strip()[:500]
        if not prompt:
            return "ERROR: empty prompt"
        hits = policy.blocked(prompt, getattr(self.mgr, "brain_root", None))
        if hits:
            return "ERROR: prompt blocked (" + ", ".join(hits) + ")"
        from ..services import start_generate
        job = start_generate(self.mgr.ctx, "image",
                             {"prompt": prompt, "count": 1, "tab": "anime",
                              "negative": "nsfw, nude, child, loli, lowres"}, [], {})
        end = time.time() + 900
        while job.status in ("queued", "running") and time.time() < end:
            if self.stop.is_set():
                return "ERROR: stopped"
            time.sleep(2)
        if job.status != "done":
            return f"ERROR: image job {job.status}: {job.error or ''}"
        src = Path((job.result or {}).get("outputs", [None])[0] or "")
        if not src.is_file():
            return "ERROR: no output"
        dest = self.ws / src.name
        shutil.copy2(src, dest)
        return f"saved {dest.name}"

    def t_tts(self, text: str = "") -> str:
        text = (text or "").strip()[:500]
        if not text:
            return "ERROR: empty"
        try:
            from ..vtuber import visemes
            b = self.mgr.ctx.vtuber()
            samples, sr = b.tts.synth(text, b.voice())
            dest = self.ws / f"tts_{int(time.time())}.wav"
            dest.write_bytes(visemes.write_wav(samples, sr))
            return f"saved {dest.name}"
        except Exception as e:
            return f"ERROR: TTS unavailable ({e})"

    # ---------- notify / spawn / memory ----------
    def t_notify_grim(self, text: str = "") -> str:
        """Private note to grim in Lumi Private. Always allowed (he already opted into that channel); SMS / email /
        public posts still go through request_action so they need an approval card."""
        text = (text or "").strip()[:400]
        if not text:
            return "ERROR: empty"
        try:
            self.mgr.notify_text(f"[agent:{self.agent['name']}] {text}")
        except Exception as e:
            return f"ERROR: {e}"
        return "notified"

    def t_spawn_agent(self, name: str = "", goal: str = "", tools=None, schedule: str = "once") -> str:
        try:
            child = self.mgr.create(name=name or "sub-agent", goal=goal, tools=tools or list(self.agent.get("tools") or []),
                                    schedule={"kind": schedule or "once"}, parent=self.agent["id"],
                                    model=self.agent.get("model"), depth=int(self.agent.get("depth") or 0) + 1,
                                    source="spawn")
            if schedule == "once":
                self.mgr.enqueue(child["id"], reason="spawned")
            return f"spawned {child['id']} ({child['name']})"
        except Exception as e:
            return f"ERROR: {e}"

    def t_request_action(self, kind: str = "other", summary: str = "", detail: str = "") -> str:
        c = self.mgr.approvals.request(self.agent, self.run_id, kind or "other", summary or "(no summary)", detail or "")
        return f"grim said: {c['status']}" + (f" (by {c.get('decided_by')})" if c.get("decided_by") else "")

    def _socials(self):
        svc = getattr(self, "_social_service", None)
        if svc is None:
            from ..socials.api import get_service
            svc = self._social_service = get_service(self.mgr.ctx)
        return svc

    def t_social(self, action: str = "", platform: str = "", url: str = "", text: str = "", handle: str = "",
                 name: str = "") -> str:
        """Public actions are queued for grim by the socials rules; this tool can't bypass them."""
        svc = self._socials()
        aid = self.agent["id"]
        if action in ("browse", "follow", "like", "post", "reply", "dm", "go_live"):
            it = svc.queue.submit(aid, platform, action, text=text, target=url, by=aid)
            if it["status"] == "pending":
                return f"queued {action} on {platform}: waiting for grim's approval ({it['reason']}, item {it['id']})"
            done = svc.queue.items.get(it["id"], it)
            if done.get("observed"):
                return f"{action} {done['status']}: {done['observed'][:2500]}"
            return f"{action} on {platform}: {done['status']}" + (f" ({done.get('needs')})" if done.get("needs") else "")
        if action == "add_creator":
            c = svc.outreach.add_candidate(platform, handle, url, name or handle, text, [], "", aid)
            return f"added {c['display_name']} to grim's review list: {c['reason']}" if c else \
                "skipped: no public subscription signals (or musicians are off)"
        if action == "draft_invite":
            match = [c for c in svc.outreach.candidates() if handle and handle.lstrip("@").lower() == c["handle"].lower()]
            if not match:
                return "ERROR: that creator isn't on the review list"
            it = svc.outreach.draft(match[0]["id"], aid, platform, text)
            return f"draft invite waiting for grim's approval (item {it['id']})"
        return f"ERROR: unknown social action {action!r}"

    def t_remember(self, note: str = "") -> str:
        n = self.mgr.store.remember(self.agent["id"], note or "")
        return f"remembered ({n} notes)"

    def t_note(self, text: str = "") -> str:
        self.mgr.store.add_scratch(self.agent["id"], text or "")
        return "noted"

    def t_finish(self, summary: str = "") -> str:
        return summary or "(done)"
