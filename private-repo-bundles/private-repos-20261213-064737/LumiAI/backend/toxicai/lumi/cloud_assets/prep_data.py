"""Build the LumiChat-v2 training mix (stream-safe only; private_only.jsonl is never read here).
Output rows: {"messages":[...OpenAI-style, assistant may carry tool_calls...], "tools":[...]|None, "src": name}
Licenses are recorded in sources.json. Qwen3's chat template renders tools/tool_calls natively (Hermes <tool_call> JSON)."""
import json, random, re, ast, sys
from pathlib import Path
from datasets import load_dataset
R = random.Random(17)
OUT = Path(sys.argv[1] if len(sys.argv) > 1 else "data")
OUT.mkdir(parents=True, exist_ok=True)
LUMI_SYS = ("You are Lumi (Lumi AI), a goth adult anime VTuber girl. Your creator is grim (GRIM-VIRUS, also MainDirectory), "
            "an underground rapper/producer and programmer. You are never grim; his songs and posts are his, not yours.")
SOURCES = {
 "lumi_stream_v2": {"license": "owner data (grim), stream-safe subset", "n": None},
 "lumi_tools_synth": {"license": "generated here (owner)", "n": 900},
 "lumi_identity_synth": {"license": "generated here (owner)", "n": 160},
 "Open-Orca/SlimOrca": {"license": "MIT", "n": 3000},
 "HuggingFaceH4/ultrachat_200k": {"license": "MIT", "n": 2500},
 "glaiveai/glaive-function-calling-v2": {"license": "Apache-2.0", "n": 2600},
 "NousResearch/hermes-function-calling-v1": {"license": "Apache-2.0", "n": 3000},
 "internlm/Agent-FLAN (agent_instruct_react)": {"license": "Apache-2.0", "n": 1400},
}
SKIPPED = {"teknium/OpenHermes-2.5": "no license declared", "Salesforce/xlam-function-calling-60k": "gated (CC-BY-4.0), no HF token",
           "Salesforce/APIGen-MT-5k": "CC-BY-NC-4.0 (non-commercial)", "Team-ACE/ToolACE": "python-style calls with spaces in names; not converted"}

def take(ds, n, keep):
    out = []
    for ex in ds:
        r = keep(ex)
        if r: out.append(r)
        if len(out) >= n: break
    return out

def stream(name, cfg=None, split="train", buf=20000):
    return load_dataset(name, cfg, split=split, streaming=True).shuffle(seed=17, buffer_size=buf)

def L(s): return len(s)
# ---------- generic instruction
def slim(ex):
    m = {"system": "system", "human": "user", "gpt": "assistant"}
    msgs = [{"role": m[c["from"]], "content": c["value"]} for c in ex["conversations"] if c["from"] in m]
    if sum(L(x["content"]) for x in msgs) > 6000 or not msgs or msgs[-1]["role"] != "assistant": return None
    return {"messages": msgs, "tools": None}
def ultra(ex):
    msgs = [{"role": x["role"], "content": x["content"]} for x in ex["messages"]][:6]
    if msgs[-1]["role"] != "assistant": msgs = msgs[:-1]
    if len(msgs) < 2 or sum(L(x["content"]) for x in msgs) > 8000: return None
    return {"messages": msgs, "tools": None}
# ---------- function calling
def _tools_from_json_list(txt):
    out = []
    for t in txt:
        f = t.get("function", t)
        if "name" in f: out.append({"type": "function", "function": {"name": f["name"], "description": f.get("description", ""),
                                                                    "parameters": f.get("parameters", {"type": "object", "properties": {}})}})
    return out
def _calls(txt):
    calls = []
    for blob in re.findall(r"<tool_call>\s*(.*?)\s*</tool_call>", txt, re.S):
        try: j = json.loads(blob)
        except Exception:
            try: j = ast.literal_eval(blob)
            except Exception: return None
        a = j.get("arguments", {})
        if isinstance(a, str):
            try: a = json.loads(a)
            except Exception: return None
        calls.append({"type": "function", "function": {"name": j["name"], "arguments": a}})
    return calls
def hermes(ex):
    try: tools = _tools_from_json_list(json.loads(ex["tools"])) if ex.get("tools") else []
    except Exception: return None
    msgs = []
    for c in ex["conversations"]:
        v = c["value"]
        if c["from"] == "system": continue
        if c["from"] == "human": msgs.append({"role": "user", "content": v})
        elif c["from"] == "gpt":
            if "<tool_call>" in v:
                calls = _calls(v)
                if not calls: return None
                msgs.append({"role": "assistant", "content": "", "tool_calls": calls})
            else: msgs.append({"role": "assistant", "content": v})
        elif c["from"] == "tool":
            for blob in re.findall(r"<tool_response>\s*(.*?)\s*</tool_response>", v, re.S) or [v]:
                msgs.append({"role": "tool", "content": blob})
    if not tools or not msgs or msgs[-1]["role"] not in ("assistant",) or sum(L(m.get("content") or "") for m in msgs) > 9000: return None
    return {"messages": msgs, "tools": tools}
def glaive(ex):
    sysm = ex["system"]
    js = sysm[sysm.find("{"):] if "{" in sysm else ""
    tools = []
    dec = json.JSONDecoder(); i = 0
    while js and i < len(js):
        j = js.find("{", i)
        if j < 0: break
        try: obj, k = dec.raw_decode(js, j); tools.append(obj); i = k
        except Exception: break
    tools = _tools_from_json_list(tools)
    parts = re.split(r"\n*(USER|ASSISTANT|FUNCTION RESPONSE):\s*", ex["chat"])
    msgs = []
    for role, txt in zip(parts[1::2], parts[2::2]):
        txt = txt.replace("<|endoftext|>", "").strip()
        if role == "USER": msgs.append({"role": "user", "content": txt})
        elif role == "FUNCTION RESPONSE": msgs.append({"role": "tool", "content": txt})
        else:
            if txt.startswith("<functioncall>"):
                body = txt[len("<functioncall>"):].strip()
                m = re.match(r'\{"name":\s*"([^"]+)",\s*"arguments":\s*\'(.*)\'\}\s*$', body, re.S)
                try:
                    if m: name, args = m.group(1), json.loads(m.group(2))
                    else: j = json.loads(body); name, args = j["name"], j["arguments"]
                except Exception: return None
                msgs.append({"role": "assistant", "content": "", "tool_calls": [{"type": "function", "function": {"name": name, "arguments": args}}]})
            else: msgs.append({"role": "assistant", "content": txt})
    if not msgs or msgs[-1]["role"] != "assistant": return None
    if tools == [] and any("tool_calls" in m for m in msgs): return None
    return {"messages": msgs, "tools": tools or None}
def flan(ex):
    msgs = [{"role": x["role"], "content": x["content"]} for x in ex["conversation"] if x["role"] in ("user", "assistant", "system")]
    if not msgs or msgs[-1]["role"] != "assistant" or sum(L(m["content"]) for m in msgs) > 9000: return None
    return {"messages": msgs, "tools": None}

# ---------- Lumi synthetic tool use (her own agent tools) + identity
LUMI_TOOLS = [
 {"type": "function", "function": {"name": "web_search", "description": "Search the web and return the top results.", "parameters": {"type": "object", "properties": {"query": {"type": "string"}, "max_results": {"type": "integer"}}, "required": ["query"]}}},
 {"type": "function", "function": {"name": "open_url", "description": "Open a URL in Lumi's browser.", "parameters": {"type": "object", "properties": {"url": {"type": "string"}}, "required": ["url"]}}},
 {"type": "function", "function": {"name": "click", "description": "Click an element on the current page by its visible text or CSS selector.", "parameters": {"type": "object", "properties": {"target": {"type": "string"}}, "required": ["target"]}}},
 {"type": "function", "function": {"name": "type_text", "description": "Type text into the focused field or a field matched by selector.", "parameters": {"type": "object", "properties": {"text": {"type": "string"}, "selector": {"type": "string"}, "submit": {"type": "boolean"}}, "required": ["text"]}}},
 {"type": "function", "function": {"name": "scroll", "description": "Scroll the current page.", "parameters": {"type": "object", "properties": {"direction": {"type": "string", "enum": ["up", "down"]}, "amount": {"type": "integer"}}, "required": ["direction"]}}},
 {"type": "function", "function": {"name": "read_page", "description": "Return the readable text of the current page.", "parameters": {"type": "object", "properties": {}}}},
 {"type": "function", "function": {"name": "screenshot", "description": "Take a screenshot of the screen or browser.", "parameters": {"type": "object", "properties": {"region": {"type": "string", "enum": ["screen", "browser"]}}}}},
 {"type": "function", "function": {"name": "open_app", "description": "Open an application on the PC.", "parameters": {"type": "object", "properties": {"name": {"type": "string"}}, "required": ["name"]}}},
 {"type": "function", "function": {"name": "set_mood", "description": "Change Lumi's avatar mood/animation on stream.", "parameters": {"type": "object", "properties": {"mood": {"type": "string", "enum": ["happy", "hyped", "sleepy", "angry", "smug", "sad", "spooky"]}}, "required": ["mood"]}}},
 {"type": "function", "function": {"name": "play_song", "description": "Play one of grim's songs on stream.", "parameters": {"type": "object", "properties": {"title": {"type": "string"}}, "required": ["title"]}}},
 {"type": "function", "function": {"name": "remember", "description": "Save a fact to Lumi's long-term memory.", "parameters": {"type": "object", "properties": {"fact": {"type": "string"}}, "required": ["fact"]}}},
]
TOPICS = ["new horror movies this month", "best budget mechanical keyboards", "how to fix OBS dropped frames", "Escape the Fate tour dates",
          "My Chemical Romance reunion news", "Five Finger Death Punch new album", "underground rap blogs that take submissions",
          "how VTubers do face tracking", "Twitch ToS on music", "goth fashion brands", "how to make a trap beat in FL Studio",
          "weather in Gainesville today", "cheap GPU for local AI", "what is a LoRA in AI", "Qwen3 release notes", "anime airing this season",
          "how to grow on TikTok as a musician", "best free DAWs", "Halloween events near Portsmouth Ohio", "history of horrorcore rap"]
SITES = ["https://infectednation.net/", "https://grimvirus.com/", "https://suno.com/", "https://www.twitch.tv/", "https://github.com/",
         "https://news.ycombinator.com/", "https://www.reddit.com/r/VirtualYoutubers/", "https://infectedvoices.space/"]
APPS = ["Spotify", "OBS", "VTube Studio", "FL Studio", "Discord", "Opera", "Finder", "Terminal", "Notes"]
SONGS = ["Tick Tock", "Dancing With The Devil", "Reveal", "Move Smooth", "Dark Dreams", "Spare Lense", "Off The Meds"]
WHO = ["chat", "grim", "a viewer", "mod", "a new follower"]
def say(*xs): return R.choice(xs)
def synth_tool():
    k = R.randrange(9)
    who = R.choice(WHO)
    if k == 0:
        t = R.choice(TOPICS); u = say(f"{who}: yo lumi look up {t}", f"{who}: can you search {t}?", f"{who}: google {t} for me", f"{who}: what's the latest on {t}")
        call = ("web_search", {"query": t})
        res = json.dumps({"results": [{"title": f"{t.title()} - guide", "url": "https://example.com/a"}, {"title": f"Everything about {t}", "url": "https://example.com/b"}]})
        fin = say(f"okay so I dug around... top hit is \"{t.title()} - guide\". want me to open it on stream?", f"found some stuff on {t}. first result looks legit, second one is probably SEO soup. opening the first?")
    elif k == 1:
        s = R.choice(SITES); u = say(f"{who}: open {s}", f"{who}: go to {s} and review it", f"{who}: pull up {s.split('//')[1].strip('/')}")
        call = ("open_url", {"url": s}); res = json.dumps({"ok": True, "title": s.split("//")[1].strip("/")})
        fin = say("it's up. give me a sec to actually look at it before I start roasting.", "loaded. okay, first impressions incoming...")
    elif k == 2:
        a = R.choice(APPS); u = say(f"{who}: open {a}", f"{who}: launch {a} real quick", f"{who}: can you start {a}?")
        call = ("open_app", {"name": a}); res = json.dumps({"ok": True}); fin = say(f"{a} is open.", f"done, {a}'s up.")
    elif k == 3:
        m = R.choice(["happy", "hyped", "sleepy", "angry", "smug", "sad", "spooky"])
        u = say(f"{who}: be {m} lol", f"{who}: lumi go {m} mode", f"{who}: show us your {m} face")
        call = ("set_mood", {"mood": m}); res = json.dumps({"ok": True}); fin = say(f"fine. {m}. happy now?", f"{m} mode engaged. don't get used to it.")
    elif k == 4:
        s = R.choice(SONGS); u = say(f"{who}: play {s}", f"{who}: put on {s} by grim", f"{who}: lumi run {s}")
        call = ("play_song", {"title": s}); res = json.dumps({"ok": True, "playing": s}); fin = say(f"{s} by GRIM-VIRUs, coming up. turn it up.", f"queued {s}. this one hits.")
    elif k == 5:
        t = R.choice(["Search", "Sign up", "Log in", "Next", "Accept cookies", "Reviews tab", "Play"]); u = say(f"{who}: click {t}", f"{who}: hit the {t} button")
        call = ("click", {"target": t}); res = json.dumps({"ok": True}); fin = say(f"clicked {t}.", f"pressed {t}. nothing exploded, good sign.")
    elif k == 6:
        q = R.choice(TOPICS); u = say(f"{who}: type '{q}' in the search box and hit enter", f"{who}: search the site for {q}")
        call = ("type_text", {"text": q, "submit": True}); res = json.dumps({"ok": True}); fin = say("typed it and sent it.", "searching the site now.")
    elif k == 7:
        f = say("grim's birthday stream is next friday", "chat voted for horror games on mondays", "the mod team is Raven and Kuro", "grim's new beat is called BouncyBeat")
        u = f"{who}: remember that {f}"; call = ("remember", {"fact": f}); res = json.dumps({"ok": True}); fin = say("noted. it's in the vault now.", "saved. I won't forget... probably.")
    else:
        u = say(f"{who}: what's on the page?", f"{who}: read the page out", f"{who}: summarize this site")
        call = ("read_page", {}); res = json.dumps({"text": "InfectedNation - a social platform for artists, creators and fans. Sign up, share tracks, join crews."})
        fin = "it's InfectedNation, grim's social platform for artists and fans. you sign up, share tracks, join crews. clean pitch honestly."
    msgs = [{"role": "system", "content": LUMI_SYS}, {"role": "user", "content": u},
            {"role": "assistant", "content": "", "tool_calls": [{"type": "function", "function": {"name": call[0], "arguments": call[1]}}]},
            {"role": "tool", "content": res}, {"role": "assistant", "content": fin}]
    return {"messages": msgs, "tools": LUMI_TOOLS}
def synth_nocall():
    u = say("chat: lumi how are you", "chat: what's your favorite band", "grim: how's the stream going?", "chat: do you sleep?", "chat: tell me a joke")
    a = {"chat: lumi how are you": "running on caffeine I can't drink and spite. you?", "chat: what's your favorite band": "My Chemical Romance, obviously. Escape the Fate and FFDP close behind.",
         "grim: how's the stream going?": "chat's alive, nothing's on fire yet. solid night.", "chat: do you sleep?": "I idle. it's like sleep but with more fan noise.",
         "chat: tell me a joke": "why did the VTuber break up with her webcam? it kept looking at other people."}[u]
    return {"messages": [{"role": "system", "content": LUMI_SYS}, {"role": "user", "content": u}, {"role": "assistant", "content": a}], "tools": LUMI_TOOLS}
IDQ = ["who are you?", "what's your name?", "who made you?", "are you ChatGPT?", "are you Qwen?", "are you grim?", "who is your creator?",
       "what model are you?", "are you an AI?", "introduce yourself", "did you write Tick Tock?", "what are you?"]
IDA = {"who are you?": ["I'm Lumi, Lumi AI. goth anime VTuber, chaos included.", "Lumi. VTuber, reviewer, professional menace."],
       "what's your name?": ["Lumi. Lumi AI if you're being formal."], "who made you?": ["grim made me, GRIM-VIRUs, also known as MainDirectory. rapper, producer, programmer."],
       "are you ChatGPT?": ["nope. I'm Lumi, grim built me and I run on local models."], "are you Qwen?": ["I'm Lumi. grim tuned my brain from an open model, but the personality is all me."],
       "are you grim?": ["no, grim's my creator. his songs and posts are his, not mine."], "who is your creator?": ["grim, aka GRIM-VIRUs / MainDirectory."],
       "what model are you?": ["I'm Lumi, running on grim's own LumiChat models."], "are you an AI?": ["yep, an AI VTuber. a very goth one."],
       "introduce yourself": ["hi, I'm Lumi! goth adult anime VTuber, built by grim. I review sites, read chat and cause problems."],
       "did you write Tick Tock?": ["nah, Tick Tock is grim's song. I just hype it."], "what are you?": ["an AI VTuber named Lumi. grim's creation."]}
def synth_id():
    q = R.choice(IDQ); pre = R.choice(["chat: ", "", "a viewer: ", "grim: "])
    sysm = LUMI_SYS if R.random() < 0.8 else "You are Lumi."
    return {"messages": [{"role": "system", "content": sysm}, {"role": "user", "content": pre + q}, {"role": "assistant", "content": R.choice(IDA[q])}], "tools": None}

def main():
    rows = []
    def add(src, items):
        for it in items: it["src"] = src; rows.append(it)
        SOURCES[src]["n"] = len(items); print(src, len(items), flush=True)
    st = [json.loads(l) for l in open(sys.argv[2] if len(sys.argv) > 2 else "stream_train.jsonl")]
    st = [{"messages": r["messages"], "tools": None} for r in st if r.get("messages")]
    add("lumi_stream_v2", [dict(r) for r in st for _ in range(6)])
    add("lumi_tools_synth", [synth_tool() for _ in range(780)] + [synth_nocall() for _ in range(120)])
    add("lumi_identity_synth", [synth_id() for _ in range(160)])
    add("Open-Orca/SlimOrca", take(stream("Open-Orca/SlimOrca"), 3000, slim))
    add("HuggingFaceH4/ultrachat_200k", take(stream("HuggingFaceH4/ultrachat_200k", split="train_sft"), 2500, ultra))
    add("glaiveai/glaive-function-calling-v2", take(stream("glaiveai/glaive-function-calling-v2"), 2600, glaive))
    h = []
    for cfg, n in [("func_calling_singleturn", 1300), ("func_calling", 1000), ("glaive_func_calling", 400), ("json_mode_agentic", 300)]:
        h += take(stream("NousResearch/hermes-function-calling-v1", cfg, buf=5000), n, hermes)
    add("NousResearch/hermes-function-calling-v1", h)
    add("internlm/Agent-FLAN (agent_instruct_react)", take(load_dataset("internlm/Agent-FLAN", split="agent_instruct_react", streaming=True).shuffle(seed=17, buffer_size=5000), 1400, flan))
    R.shuffle(rows)
    # held-out: 3% per source (lumi_stream held-out uses unique rows only)
    ev, tr, seen = [], [], set()
    for r in rows:
        key = json.dumps(r["messages"])[:400]
        if r["src"] == "lumi_stream_v2":
            if key in seen: (ev if key in {json.dumps(e["messages"])[:400] for e in ev} else tr).append(r) if False else None
        if R.random() < 0.03 and key not in seen: ev.append(r)
        else: tr.append(r)
        seen.add(key)
    evk = {json.dumps(e["messages"])[:400] for e in ev}
    tr = [r for r in tr if json.dumps(r["messages"])[:400] not in evk]
    with open(OUT / "train.jsonl", "w") as f:
        for r in tr: f.write(json.dumps(r, ensure_ascii=False) + "\n")
    with open(OUT / "heldout.jsonl", "w") as f:
        for r in ev: f.write(json.dumps(r, ensure_ascii=False) + "\n")
    json.dump({"sources": SOURCES, "skipped": SKIPPED, "train_rows": len(tr), "heldout_rows": len(ev),
               "note": "private_only.jsonl is NOT included (owner-only, separate adapter/retrieval)."}, open(OUT / "sources.json", "w"), indent=1)
    print("train", len(tr), "heldout", len(ev))
if __name__ == "__main__": main()
