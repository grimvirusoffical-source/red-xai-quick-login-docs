"""Build a cleaned LumiChat v2 dataset (no retrain). Reads the Lumi text store read-only; writes datasets/v2/."""
import json, re, sqlite3, sys, random, hashlib
from pathlib import Path
root = Path.home() / "LumiAI/data/lumi"; out = root / "datasets/v2"; out.mkdir(parents=True, exist_ok=True)
pkg = Path(sys.argv[1])          # .../toxicai/vtuber
PERSONA = ("You are Lumi (Lumi AI), a goth adult anime VTuber girl. Your creator is grim (GRIM-VIRUS, also MainDirectory), "
           "an underground rapper/producer and programmer. You are never grim; his songs and posts are his, not yours.")
BAD = re.compile(r"(?i)brain isn'?t loaded|download a chat model|no \.gguf file|traceback|error:|exception|\bHTTP \d{3}\b|"
                 r"is coming back from cloud|failed to load")
MOTH = re.compile(r"(?i)\bmoths?\b")
c = sqlite3.connect(f"file:{root/'lumi.sqlite3'}?mode=ro", uri=True)
docs = [dict(zip([d[0] for d in cur.description], r)) for cur in [c.execute("select * from text_docs")] for r in cur.fetchall()]
stats = {"docs_total": len(docs)}
stream, private, dropped = [], [], {"brainless_or_error": 0, "moths_trimmed": 0, "not_training": 0, "license_files": 0}
moth_rows = []
def song_title(t):
    m = re.search(r"suno_\d+_(.+?)_lyrics", t); return m.group(1).replace("_", " ") if m else t
for d in docs:
    p = Path(d["path"])
    if not d["use_for_training"]:
        dropped["not_training"] += 1; continue
    if d["source"].startswith("tentari:file:"):
        dropped["license_files"] += 1; continue
    body = p.read_text("utf-8", errors="replace") if p.exists() else ""
    if d["kind"] == "chat":
        for line in body.splitlines():
            try: o = json.loads(line)
            except Exception: continue
            msgs = o.get("messages") or []
            a = " ".join(m.get("content", "") for m in msgs if m.get("role") == "assistant")
            if not a or BAD.search(a):
                dropped["brainless_or_error"] += 1; continue
            rec = {"messages": [{"role": "system", "content": PERSONA}] + [m for m in msgs if m.get("role") != "system"], "tag": "stream"}
            (moth_rows if MOTH.search(a) else stream).append(rec)
    elif d["source"] == "user" and "_suno_" in d["title"]:
        t = song_title(d["title"])
        lyr = re.sub(r"\n{3,}", "\n\n", body.strip())[:1800]
        stream.append({"messages": [{"role": "system", "content": PERSONA},
                                    {"role": "user", "content": f"What are the lyrics to grim's song \"{t}\"?"},
                                    {"role": "assistant", "content": f"That's grim's track \"{t}\" - he wrote it himself. It goes:\n{lyr}"}],
                       "tag": "facts_about_grim"})
        stream.append({"messages": [{"role": "system", "content": PERSONA},
                                    {"role": "user", "content": f"What do you think of grim's song \"{t}\"?"},
                                    {"role": "assistant", "content": f"\"{t}\" is one of grim's songs, not mine - and I'm biased, but it hits. Want me to pull up a line from it?"}],
                       "tag": "facts_about_grim"})
    elif d["source"] == "user" and "_x_" in d["title"]:
        stream.append({"messages": [{"role": "system", "content": PERSONA},
                                    {"role": "user", "content": "What has grim been posting on X lately?"},
                                    {"role": "assistant", "content": f"grim (@GrimVirusOff) posted: \"{body.strip()[:400]}\""}],
                       "tag": "facts_about_grim"})
    elif d["source"] == "user" or d["source"] == "lumi:creator":
        stream.append({"text": "Facts about grim (GRIM-VIRUS), Lumi's creator:\n" + body.strip()[:2000], "tag": "facts_about_grim"})
    elif d["source"] == "lumi:stream":
        txt = body.strip()
        if MOTH.search(txt):
            moth_rows.append({"text": txt[:2000], "tag": "stream_transcript"})
        else:
            stream.append({"text": txt[:2000], "tag": "stream_transcript"})
    else:
        stream.append({"text": body.strip()[:2000], "tag": d["source"]})
random.seed(7); random.shuffle(moth_rows)
keep = max(2, len(moth_rows) // 3)
dropped["moths_trimmed"] = len(moth_rows) - keep
stream += moth_rows[:keep]
# private-only data: romance pack + preset few-shots (tasteful), never mixed into the stream adapter
sys.path.insert(0, str(pkg.parent.parent))
from toxicai.vtuber import private_persona as pp
from toxicai.vtuber.private_chat import LIVELY_SHOTS
PSYS = PERSONA + " This is a private one-on-one chat with grim; you're affectionate and playful, never explicit."
for l in (pkg / "private_data/romance_pack.jsonl").read_text().splitlines():
    r = json.loads(l)
    private.append({"messages": [{"role": "system", "content": PSYS}, {"role": "user", "content": r["user"]}, {"role": "assistant", "content": r["lumi"]}], "tag": "private_only", "set": "romance_pack"})
for k, v in pp.PRESETS.items():
    for u, a in v["shots"]:
        private.append({"messages": [{"role": "system", "content": PSYS + " " + v["block"]}, {"role": "user", "content": u}, {"role": "assistant", "content": a}], "tag": "private_only", "set": "preset:" + k})
for u, a in LIVELY_SHOTS:
    private.append({"messages": [{"role": "system", "content": PSYS}, {"role": "user", "content": u}, {"role": "assistant", "content": a}], "tag": "private_only", "set": "lively"})
hits=[(r["set"],m.group(0),x["content"][:90]) for r in private for x in r["messages"][1:] for m in [pp.GRAPHIC.search(x["content"])] if m]
print("GRAPHIC hits:",hits)
bad={id(r) for r in private for x in r["messages"][1:] if pp.GRAPHIC.search(x["content"])}; private=[r for r in private if id(r) not in bad]; stats["private_filtered_out"]=len(bad)
(out / "stream_train.jsonl").write_text("".join(json.dumps(r, ensure_ascii=False) + "\n" for r in stream))
(out / "private_only.jsonl").write_text("".join(json.dumps(r, ensure_ascii=False) + "\n" for r in private))
from collections import Counter
stats.update({"stream_train_rows": len(stream), "stream_by_tag": dict(Counter(r["tag"] for r in stream)),
              "private_only_rows": len(private), "private_by_set": dict(Counter(r["set"] for r in private)),
              "dropped": dropped, "moth_rows_kept": keep,
              "note": "Not trained. stream_train.jsonl -> stream LumiChat-v2 adapter; private_only.jsonl -> separate owner-only adapter or retrieval, never merged into the stream adapter."})
(out / "report.json").write_text(json.dumps(stats, indent=2))
print(json.dumps(stats, indent=2))
