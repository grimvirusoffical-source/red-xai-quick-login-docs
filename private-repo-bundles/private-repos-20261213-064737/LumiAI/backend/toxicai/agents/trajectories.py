"""Record agent trajectories for training. Respects per-provider train_allow toggles, the don't-remember /
off-record switch, and never pulls Lumi Private into stream learning unless on-record + learn is on.

Trajectories are always kept locally under ~/LumiAI/agents/_trajectories/ for debugging.
They are ingested into LumiChat training data only when train_allow[provider] is True.
"""
from __future__ import annotations

import json
import threading
import time
from pathlib import Path

from . import providers

_lock = threading.Lock()


def traj_root(store_root: Path) -> Path:
    p = Path(store_root) / "_trajectories"
    p.mkdir(parents=True, exist_ok=True)
    return p


def record(mgr, agent: dict, run_id: str, steps: list[dict], *, success: bool, summary: str = "",
           error: str = "", model_id: str = "") -> dict:
    """steps: [{thought, tool, args, obs, t}, ...]. Returns {saved, trained, reason}."""
    model_id = model_id or agent.get("model") or mgr.store.settings().get("model") or "local:auto"
    pid, _ = providers.parse_model(model_id)
    root = mgr.store.root
    rec = {
        "t": time.time(), "agent_id": agent.get("id"), "agent": agent.get("name"), "run": run_id,
        "goal": (agent.get("goal") or "")[:500], "model": model_id, "provider": pid,
        "success": bool(success), "summary": (summary or "")[:2000], "error": (error or "")[:500],
        "steps": steps[-40:], "source": "agent",
    }
    # Always write local trajectory file (no secrets — policy.redact already applied in runner logs)
    day = time.strftime("%Y-%m-%d")
    path = traj_root(root) / f"{day}.jsonl"
    with _lock, open(path, "a", encoding="utf-8") as f:
        f.write(json.dumps(rec, ensure_ascii=False, default=str) + "\n")

    if not providers.train_allowed(root, model_id):
        return {"saved": True, "trained": False,
                "reason": f"train_allow off for {pid} (API terms / your toggle)"}

    # Don't-remember / off-record: skip training ingest entirely
    try:
        from ..vtuber.private_api import get_lp
        lp = get_lp(mgr.ctx)
        if lp.off_record():
            return {"saved": True, "trained": False, "reason": "off the record — not used for training"}
    except Exception:
        pass

    # Build a chat SFT sample from the trajectory (goal + successful tool use + final summary)
    if not success and not summary:
        return {"saved": True, "trained": False, "reason": "unsuccessful run — kept local only"}
    user = f"Agent goal: {agent.get('goal','')}\n"
    if agent.get("instructions"):
        user += f"Instructions: {agent['instructions'][:400]}\n"
    for s in steps[-8:]:
        user += f"\nThought: {s.get('thought','')}\nAction: {s.get('tool')} {json.dumps(s.get('args') or {}, ensure_ascii=False)[:200]}\nResult: {str(s.get('obs') or '')[:400]}\n"
    assistant = summary or ("Completed." if success else f"Stopped: {error or 'error'}")
    sample = {"messages": [
        {"role": "system", "content": "You are Lumi AI's agent runner. Use tools carefully and finish with a clear summary."},
        {"role": "user", "content": user[:6000]},
        {"role": "assistant", "content": assistant[:2000]},
    ]}
    try:
        # Prefer LumiChat ingest (doesn't require learning switch — agent training is opt-in via train_allow)
        L = mgr.ctx.lumi()
        r = L.ingest_text(json.dumps(sample, ensure_ascii=False), source=f"agent:{pid}", title=f"agent:{agent.get('name')}",
                          kind="chat")
        # Also mirror into learning memory when learning is on (stream-separate via source prefix)
        try:
            lrn = mgr.ctx.vtuber().learning()
            if lrn.state().get("enabled"):
                lrn.add_text(f"agent:{agent.get('name')}: {agent.get('goal','')}\nLumi AI: {assistant}",
                             source=f"agent:{pid}", kind="chat", force=False)
        except Exception:
            pass
        return {"saved": True, "trained": bool(r.get("added")), "ingest": r}
    except Exception as e:
        return {"saved": True, "trained": False, "reason": f"ingest failed: {e}"}


def stats(store_root: Path) -> dict:
    root = traj_root(store_root)
    n = providers_count = success = 0
    by = {}
    for f in sorted(root.glob("*.jsonl"))[-30:]:
        for line in f.read_text("utf-8", errors="replace").splitlines():
            try:
                r = json.loads(line)
            except ValueError:
                continue
            n += 1
            if r.get("success"):
                success += 1
            p = r.get("provider") or "?"
            by[p] = by.get(p, 0) + 1
    return {"trajectories": n, "success": success, "by_provider": by, "dir": str(root)}
