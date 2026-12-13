"""Bridge to Red-XAI-Hunt (Node.js). Spawns the bundled CLI and streams NDJSON progress into a Job reporter."""
from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

def _hunt_root() -> Path:
    env = os.environ.get("LUMIAI_HUNT_ROOT")
    if env:
        return Path(env)
    return Path(__file__).resolve().parents[2] / "red-xai-hunt"

HUNT_ROOT = _hunt_root()  # evaluated at import; find_cli resolves live
HUNT_CLI = HUNT_ROOT / "dist" / "cli.cjs"


def find_node() -> str:
    env = os.environ.get("LUMIAI_NODE") or os.environ.get("TOXICAI_NODE")
    if env and Path(env).exists():
        return env
    for name in ("node", "node.exe"):
        p = shutil.which(name)
        if p:
            return p
    # portable node next to app
    for cand in (
        HUNT_ROOT.parent / "tools" / "node" / ("node.exe" if os.name == "nt" else "bin/node"),
        Path(os.environ.get("LUMIAI_ROOT", Path.home() / "LumiAI")) / "runtime" / "node" / ("node.exe" if os.name == "nt" else "bin/node"),
    ):
        if cand.exists():
            return str(cand)
    raise RuntimeError(
        "Node.js 20+ is required for Red-XAI-Hunt. Install Node, or run the portable setup so it downloads one."
    )


def run_hunt(rep, *, seed_url: str, out_dir: Path, scope: str = "same-origin", max_depth: int = 5,
             max_pages: int = 200, concurrency: int = 4, rate: float = 1.0, resume: bool = True,
             use_playwright: bool = False, user_agent: str | None = None) -> dict:
    cli = _hunt_root() / "dist" / "cli.cjs"
    if not cli.exists():
        # packaged layout: resources/red-xai-hunt/dist/cli.cjs
        cli = _hunt_root() / "cli.cjs"
    if not cli.exists():
        raise RuntimeError(f"Red-XAI-Hunt CLI missing at {cli}. Run: cd red-xai-hunt && npm run build")
    node = find_node()
    out_dir = Path(out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)
    args = [node, str(cli), "--url", seed_url, "--out", str(out_dir),
            "--scope", scope, "--depth", str(max_depth), "--max-pages", str(max_pages),
            "--concurrency", str(concurrency), "--rate", str(rate)]
    if not resume:
        args.append("--no-resume")
    if use_playwright:
        args.append("--playwright")
    if user_agent:
        args += ["--ua", user_agent]
    rep.stage("Red-XAI-Hunt crawling", max_pages)
    out_dir.mkdir(parents=True, exist_ok=True)
    err_path = out_dir / "hunt-stderr.log"
    err_file = open(err_path, "w", encoding="utf-8", errors="replace")
    proc = subprocess.Popen(args, stdout=subprocess.PIPE, stderr=err_file, text=True, encoding="utf-8",
                            errors="replace", bufsize=1)
    result = None
    assert proc.stdout is not None
    for line in proc.stdout:
        line = line.strip()
        if not line:
            continue
        try:
            ev = json.loads(line)
        except json.JSONDecodeError:
            rep.log(line[:300])
            continue
        typ = ev.get("type")
        if typ == "log":
            rep.log(ev.get("message", ""))
        elif typ == "progress":
            done = ev.get("pagesDone") or 0
            total = max(ev.get("pagesTotalSeen") or max_pages, 1)
            rep.stage(ev.get("stage") or "crawling", total)
            rep(done)
        elif typ == "done":
            result = ev.get("result") or {}
        elif typ == "error":
            raise RuntimeError(ev.get("error") or "hunt error")
        rep.check()
    code = proc.wait(timeout=30)
    err_file.close()
    err = err_path.read_text("utf-8", errors="replace")
    if code != 0:
        raise RuntimeError(f"Red-XAI-Hunt exited {code}: {err[-1500:]}")
    if result is None:
        # CLI also writes result.json
        rp = out_dir / "result.json"
        result = json.loads(rp.read_text("utf-8")) if rp.exists() else {"outDir": str(out_dir)}
    return result


def import_manifest(ctx, out_dir: Path, train: bool | None = None) -> dict:
    """Import a Red-XAI-Hunt manifest: each item is routed by media type into the matching Lumi model dataset
    (images -> LumiImageGen, audio/video soundtracks -> LumiAudio clips, text -> LumiChat + RAG)."""
    from .lumi.routing import route_manifest
    return route_manifest(ctx, Path(out_dir), train=train)
