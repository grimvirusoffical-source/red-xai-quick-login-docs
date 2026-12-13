"""Seed LumiChat / LumiImageGen data from what Lumi has actually done and from legitimate public sources.

Text (LumiChat): just-chatting transcripts, her review scripts (site + per page), owner SMS log (only what was kept
on the record), creator.json facts (public, sourced), stream recordings (her own speech via local Whisper) and the
public pages of infectednation.net that robots.txt allows. Images (LumiImageGen): her own looks, reference sheet and
renders. Nothing is cloned, nothing NC/research-only, nothing third-party copyrighted (downloads are NOT scanned).
Idempotent: every item is content-hashed by the dataset store, so re-running only adds what is new."""
from __future__ import annotations

import json
import re
import subprocess
import tempfile
import time
import urllib.parse
import urllib.request
import urllib.robotparser
from pathlib import Path

UA = "LumiAI-dataset-seeder/1.0 (+owner's own site)"
SITE = "https://infectednation.net/"


def _chat(L, user: str, reply: str, source: str, title: str) -> int:
    if len((reply or "").strip()) < 2 or not (user or "").strip():
        return 0
    conv = {"messages": [{"role": "user", "content": user.strip()[:2000]},
                         {"role": "assistant", "content": reply.strip()[:4000]}]}
    return int(L.ingest_text(json.dumps(conv, ensure_ascii=False), source=source, kind="chat", title=title)
               .get("added") or 0)


def _jsonl(p: Path):
    if not p.exists():
        return
    for line in p.read_text("utf-8", errors="replace").splitlines():
        try:
            yield json.loads(line)
        except json.JSONDecodeError:
            continue


def seed_just_chatting(L, vt: Path) -> int:
    n, prev = 0, None
    for o in _jsonl(vt / "just_chatting" / "transcript.jsonl"):
        who = o.get("who")
        if who in ("system", None):
            continue
        if who == "lumi":
            if prev:
                n += _chat(L, f"{prev[0]}: {prev[1]}", o.get("text", ""), "lumi:just_chatting", "just chatting")
            prev = None
        else:
            prev = (who, o.get("text", ""))
    return n


def seed_reviews(L, vt: Path) -> int:
    n = 0
    for sj in sorted((vt / "reviews").glob("*/session.json")):
        try:
            d = json.loads(sj.read_text("utf-8"))
        except (OSError, json.JSONDecodeError):
            continue
        sc = d.get("script") or {}
        lines = [s.get("say", "") for s in sc.get("segments", []) if s.get("say")]
        if not lines:
            continue
        ask = f"Review this page on stream: {d.get('title') or ''} ({d.get('url')})"
        n += _chat(L, ask, " ".join(lines), "lumi:review", f"review {d.get('id')}")
    for f in sorted((vt / "site_reviews").glob("*/*.jsonl")):
        for o in _jsonl(f):
            if o.get("type") == "page" and o.get("comments"):
                ask = f"Review the page {o.get('title') or ''} ({o.get('url')}) and rate it out of 10."
                say = " ".join(o["comments"]) + (f" I'd give it a {o['score']} out of 10." if o.get("score") else "")
                n += _chat(L, ask, say, "lumi:site_review", f"site review {f.parent.name}")
    return n


def seed_sms(L, vt: Path) -> int:
    """owner_sms only logs on-the-record texts, so the log already respects the don't-remember switch."""
    n = 0
    for f in sorted((vt / "sms").glob("*.jsonl")):
        for o in _jsonl(f):
            if o.get("off_record"):
                continue
            n += _chat(L, f"grim (SMS): {o.get('text', '')}", o.get("reply", ""), "lumi:sms", "owner sms")
    return n


def seed_creator(L, vt: Path) -> int:
    p = vt / "knowledge" / "creator.json"
    if not p.exists():
        return 0
    d = json.loads(p.read_text("utf-8"))
    facts = [f for f in d.get("facts", []) if f.get("fact")]
    n = 0
    doc = (d.get("about", "") + "\n\n" + "\n".join(f"- {f['fact']} (source: {f.get('source', '')})" for f in facts))
    n += int(L.ingest_text(doc, source="lumi:creator", title="creator facts").get("added") or 0)
    qs = ["Who made you?", "Tell me about your creator.", "Who is GRIM-VIRUS?", "What do you know about MainDirectory?"]
    for i, f in enumerate(facts):
        n += _chat(L, qs[i % len(qs)] if i < len(qs) else f"What's something true about grim? (#{i + 1})",
                   f["fact"], "lumi:creator", "creator fact")
    return n


def _html_text(html: str) -> tuple[str, str]:
    t = re.search(r"(?is)<title[^>]*>(.*?)</title>", html)
    body = re.sub(r"(?is)<(script|style|noscript|svg)[^>]*>.*?</\1>", " ", html)
    body = re.sub(r"(?s)<[^>]+>", "\n", body)
    import html as _h
    body = _h.unescape(re.sub(r"\n\s*\n+", "\n\n", body))
    return (_h.unescape(t.group(1).strip()) if t else ""), body


def seed_site(L, base: str = SITE, max_pages: int = 80, delay: float = 1.5, rep=None) -> dict:
    """Public pages of grim's own site, robots.txt honoured, polite delay, no login."""
    rp = urllib.robotparser.RobotFileParser(urllib.parse.urljoin(base, "/robots.txt"))
    try:
        rp.read()
    except Exception:
        pass
    urls: list[str] = []
    try:
        sm = urllib.request.urlopen(urllib.request.Request(urllib.parse.urljoin(base, "/sitemap.xml"),
                                                           headers={"User-Agent": UA}), timeout=20).read().decode()
        urls = re.findall(r"<loc>\s*([^<\s]+)\s*</loc>", sm)
    except Exception:
        pass
    if base not in urls:
        urls.insert(0, base)
    host = urllib.parse.urlparse(base).netloc
    out = {"pages": 0, "added": 0, "blocked": 0, "errors": 0}
    for u in urls[:max_pages]:
        if urllib.parse.urlparse(u).netloc != host:
            continue
        if not rp.can_fetch(UA, u):
            out["blocked"] += 1
            continue
        try:
            html = urllib.request.urlopen(urllib.request.Request(u, headers={"User-Agent": UA}), timeout=20) \
                .read().decode("utf-8", errors="replace")
            title, text = _html_text(html)
            out["pages"] += 1
            out["added"] += int(L.ingest_text(text, source="crawl:infectednation.net", url=u, title=title)
                                .get("added") or 0)
        except Exception:
            out["errors"] += 1
        if rep:
            rep.log(f"site {out['pages']}/{len(urls)} {u}")
        time.sleep(delay)
    return out


def _ffmpeg() -> str:
    import shutil
    try:
        import imageio_ffmpeg
        return imageio_ffmpeg.get_ffmpeg_exe()
    except Exception:
        return shutil.which("ffmpeg") or "ffmpeg"


def seed_recordings(L, vt: Path, stt, max_files: int = 8, rep=None) -> dict:
    """Her stream recordings -> 16 kHz mono wav -> local Whisper -> text docs (her own words on stream)."""
    out = {"files": 0, "added": 0, "errors": []}
    if stt is None:
        out["errors"].append("speech-to-text not available")
        return out
    done_f = vt / "live" / "recordings" / ".transcribed.json"
    done = set(json.loads(done_f.read_text())) if done_f.exists() else set()
    for f in sorted((vt / "live" / "recordings").glob("*.ts"))[:max_files]:
        if f.name in done:
            continue
        try:
            with tempfile.TemporaryDirectory() as td:
                wav = Path(td) / "a.wav"
                subprocess.run([_ffmpeg(), "-nostdin", "-y", "-loglevel", "error", "-i", str(f), "-vn", "-ac", "1",
                                "-ar", "16000", str(wav)], check=True, timeout=1800)
                text = stt.transcribe(wav) or ""
            out["files"] += 1
            for i, chunk in enumerate(re.findall(r"(?s).{1,1800}(?:\s|$)", text)):
                out["added"] += int(L.ingest_text(chunk, source="lumi:stream", title=f"{f.stem} part {i}")
                                    .get("added") or 0)
            done.add(f.name)
            done_f.write_text(json.dumps(sorted(done)))
            if rep:
                rep.log(f"transcribed {f.name}: {len(text)} chars")
        except Exception as e:
            out["errors"].append(f"{f.name}: {e}")
    return out


def seed_images(ctx, vt: Path, extra: list[Path] | None = None) -> dict:
    """Her looks only: avatar expression renders, the goth/evil reference sheets, look thumbnails."""
    from ..services import import_user_refs
    cands: list[Path] = []
    cands += [p for p in (vt / "reviews").glob("avatar_*.png")]
    cands += [p for p in (vt / "library").glob("*/*") if p.suffix.lower() in (".png", ".jpg", ".jpeg", ".webp")]
    for p in extra or []:
        if p.exists():
            cands.append(p)
    ok = []
    for p in cands:
        try:
            if p.stat().st_size > 2048:          # skip offload stubs
                ok.append(p)
        except OSError:
            pass
    added = import_user_refs(ctx, ok)["added"] if ok else 0
    return {"candidates": len(ok), "added": added}


def seed_all(ctx, brain=None, rep=None, site: bool = True, recordings: bool = True) -> dict:
    L = ctx.lumi()
    vt = ctx.paths.root / "vtuber"
    res: dict = {}
    steps = [("just_chatting", lambda: seed_just_chatting(L, vt)), ("reviews", lambda: seed_reviews(L, vt)),
             ("sms", lambda: seed_sms(L, vt)), ("creator", lambda: seed_creator(L, vt))]
    if site:
        steps.append(("site", lambda: seed_site(L, rep=rep)))
    if recordings:
        steps.append(("recordings", lambda: seed_recordings(L, vt, getattr(brain, "stt", None), rep=rep)))
    home = Path.home() / "LumiAI" / "hotfix"
    steps.append(("images", lambda: seed_images(ctx, vt, [home / n for n in (
        "goth_front.png", "goth_side.png", "goth_thumb.png", "ref_evil_front.png", "ref_evil_side.png")])))
    for i, (name, fn) in enumerate(steps):
        if rep:
            rep.stage(f"seeding {name}", len(steps), start=i)
        try:
            res[name] = fn()
        except Exception as e:           # one source failing never stops the others
            res[name] = {"error": f"{type(e).__name__}: {e}"}
    res["stats"] = L.dataset_stats()
    (L.root / "seed_report.json").write_text(json.dumps({"t": time.time(), **res}, indent=1, default=str))
    return res
