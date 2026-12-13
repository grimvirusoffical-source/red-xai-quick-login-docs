"""LumiChat dataset: uploaded/crawled text + chat transcripts -> training JSONL (chat SFT + raw-text continuation),
with a frozen held-out split (by content hash) so perplexity is comparable across LumiChat versions."""
from __future__ import annotations

import hashlib
import json
import re
from pathlib import Path

HELDOUT_EVERY = 20          # ~5 % of documents, chosen by hash -> stable forever


def is_heldout(sha: str) -> bool:
    return int(sha[:8], 16) % HELDOUT_EVERY == 0


def parse_chat_jsonl(text: str) -> list[list[dict]]:
    """Accepts {"messages":[...]}, {"prompt","response"}, {"instruction","input","output"} per line."""
    convs = []
    for line in text.splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            o = json.loads(line)
        except json.JSONDecodeError:
            continue
        if isinstance(o.get("messages"), list):
            msgs = [{"role": m.get("role", "user"), "content": str(m.get("content", ""))} for m in o["messages"]
                    if m.get("content")]
        elif "prompt" in o and ("response" in o or "completion" in o):
            msgs = [{"role": "user", "content": str(o["prompt"])},
                    {"role": "assistant", "content": str(o.get("response", o.get("completion")))}]
        elif "instruction" in o and "output" in o:
            u = str(o["instruction"]) + (("\n\n" + str(o["input"])) if o.get("input") else "")
            msgs = [{"role": "user", "content": u}, {"role": "assistant", "content": str(o["output"])}]
        else:
            continue
        if any(m["role"] == "assistant" for m in msgs):
            convs.append(msgs)
    return convs


def clean_text(t: str) -> str:
    t = t.replace("\r\n", "\n").replace("\r", "\n")
    t = re.sub(r"[ \t]+", " ", t)
    t = re.sub(r"\n{3,}", "\n\n", t)
    return t.strip()


def chunk_text(text: str, max_chars: int = 2000, min_chars: int = 200) -> list[str]:
    """Split at paragraph, then sentence boundaries; pieces <= max_chars; tiny tail merged into previous."""
    paras = [p.strip() for p in clean_text(text).split("\n\n") if p.strip()]
    pieces: list[str] = []
    for p in paras:
        if len(p) <= max_chars:
            pieces.append(p)
            continue
        cur = ""
        for s in re.split(r"(?<=[.!?])\s+", p):
            while len(s) > max_chars:
                if cur:
                    pieces.append(cur)
                    cur = ""
                pieces.append(s[:max_chars])
                s = s[max_chars:]
            if len(cur) + len(s) + 1 > max_chars:
                pieces.append(cur)
                cur = s
            else:
                cur = (cur + " " + s).strip()
        if cur:
            pieces.append(cur)
    out: list[str] = []
    for p in pieces:
        if out and (len(out[-1]) + len(p) + 2 <= max_chars):
            out[-1] = out[-1] + "\n\n" + p
        else:
            out.append(p)
    if len(out) > 1 and len(out[-1]) < min_chars:
        tail = out.pop()
        out[-1] = (out[-1] + "\n\n" + tail)[: max_chars + min_chars]
    return out


def ingest_text(store, text_root: Path, content: str, *, source: str, url: str = "", title: str = "",
                kind: str = "text", use_for_training: bool = True, rag=None, languages: list[str] | None = None,
                common_lines: set[str] | None = None) -> dict:
    from .quality import strip_boilerplate, text_quality
    if kind != "chat":
        content = clean_text(strip_boilerplate(content, common_lines))
        q = text_quality(content, languages, min_chars=200 if source != "user" else 40)
        if not q["ok"]:
            if hasattr(store, "add_reject"):
                store.add_reject("text", url or title, "; ".join(q["reasons"]))
            return {"added": 0, "skipped": "; ".join(q["reasons"])}
    if len(content) < 40:
        return {"added": 0, "skipped": "too short"}
    sha = hashlib.sha256(content.encode("utf-8")).hexdigest()
    dest = Path(text_root) / sha[:2] / f"{sha}.{'jsonl' if kind == 'chat' else 'txt'}"
    dest.parent.mkdir(parents=True, exist_ok=True)
    if not dest.exists():
        dest.write_text(content, "utf-8")
    held = is_heldout(sha) and kind == "text"
    rid = store.add_doc(sha256=sha, path=str(dest), kind=kind, source=source, source_url=url, title=title[:300],
                        chars=len(content), heldout=held, use_for_training=use_for_training)
    if rid and rag is not None and kind == "text":
        rag.add_document(doc_id=sha, text=content[:200000], meta={"url": url, "title": title, "source": source})
    return {"added": 1 if rid else 0, "sha256": sha, "heldout": held}


def build_chat_dataset(store, out_path: Path, persona: str, max_chars: int = 2000) -> dict:
    """Write train JSONL: chat transcripts become {"messages": [system, ...]}; raw text becomes {"text": chunk}.
    Held-out docs go to eval JSONL beside it."""
    out_path = Path(out_path)
    eval_path = out_path.with_name("eval.jsonl")
    n_chat = n_text = n_eval = chars = 0
    with open(out_path, "w", encoding="utf-8") as tr, open(eval_path, "w", encoding="utf-8") as ev:
        for d in store.docs(training_only=True):
            p = Path(d["path"])
            if not p.exists():
                continue
            body = p.read_text("utf-8", errors="replace")
            if d["kind"] == "chat":
                for msgs in parse_chat_jsonl(body):
                    if msgs[0]["role"] != "system":
                        msgs = [{"role": "system", "content": persona}] + msgs
                    tr.write(json.dumps({"messages": msgs}, ensure_ascii=False) + "\n")
                    n_chat += 1
                continue
            target = ev if d["heldout"] else tr
            for piece in chunk_text(body, max_chars):
                target.write(json.dumps({"text": piece, "doc": d["sha256"][:12]}, ensure_ascii=False) + "\n")
                if d["heldout"]:
                    n_eval += 1
                else:
                    n_text += 1
                    chars += len(piece)
    return {"train": str(out_path), "eval": str(eval_path), "chat_samples": n_chat, "text_samples": n_text,
            "eval_samples": n_eval, "chars": chars}


def tokenize_record(tok, rec: dict, max_len: int) -> tuple[list[int], list[int]]:
    """-> (input_ids, labels). Chat: loss only on assistant turns. Text: loss on everything."""
    if "messages" in rec:
        msgs = rec["messages"]

        def tmpl(m, gen=False):
            r = tok.apply_chat_template(m, tokenize=True, add_generation_prompt=gen)
            return list(r["input_ids"] if isinstance(r, dict) else r)

        full = tmpl(msgs)
        labels = [-100] * len(full)
        for i, m in enumerate(msgs):
            if m["role"] != "assistant":
                continue
            a, b = len(tmpl(msgs[:i], True)), len(tmpl(msgs[: i + 1]))
            for j in range(a, min(b, len(full))):
                labels[j] = full[j]
        return full[:max_len], labels[:max_len]
    ids = tok(rec["text"], add_special_tokens=False)["input_ids"]
    if tok.eos_token_id is not None:
        ids = ids + [tok.eos_token_id]
    return ids[:max_len], ids[:max_len]


def pack(samples: list[tuple[list[int], list[int]]], max_len: int) -> list[tuple[list[int], list[int]]]:
    """Greedy-pack short raw-text samples into max_len sequences (chat samples stay alone)."""
    out, cur_i, cur_l = [], [], []
    for ids, lab in samples:
        if len(cur_i) + len(ids) > max_len and cur_i:
            out.append((cur_i, cur_l))
            cur_i, cur_l = [], []
        cur_i += ids
        cur_l += lab
    if cur_i:
        out.append((cur_i, cur_l))
    return out
