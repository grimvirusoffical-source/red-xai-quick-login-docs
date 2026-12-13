"""ReAct / JSON tool-calling loop for one agent run."""
from __future__ import annotations

import json
import time
import traceback
import uuid

from . import llm, policy
from .tools import Tools, schema_for, tools_prompt

SYSTEM = """You are {name}, an agent of Lumi AI working for grim (GRIM-VIRUS / MainDirectory), the owner of this Mac.
You run ONLY on Lumi's local models. You cannot browse paid APIs or cloud LLMs.

Your goal:
{goal}

Extra instructions from grim:
{instructions}

Rules:
- Work in short steps. Each reply MUST be one JSON object with keys thought, tool, args — nothing else.
- Prefer public web search / fetch and your own workspace files. Respect robots.txt (the tools already do).
- Never invent facts. If a tool fails, try another approach or finish with what you have.
- Never try to read Keychain, browser password/cookie stores, .ssh, or any credentials. Never print secrets.
- Never do anything illegal, and never break Twitch / YouTube / X / Instagram / TikTok ToS (no viewbots, no mass DMs, no scraping private DMs, no spam).
- For anything risky (shell outside your sandbox, deleting files, buying, sending public messages / SMS / email / calls, logging in, touching credentials, controlling the mouse/keyboard) call request_action or use the tool that already asks grim. Wait for his answer.
- When you're done, call finish with a clear summary grim can read.

Available tools:
{tools}
"""

SCHEMA = None  # filled per-call from the agent's tool list


def run_once(mgr, agent: dict, reason: str = "manual", stop_evt=None) -> dict:
    """Execute one full run. Returns a result dict. stop_evt is a threading.Event owned by the manager."""
    import threading
    stop_evt = stop_evt or threading.Event()
    store = mgr.store
    run_id = uuid.uuid4().hex[:10]
    store.update(agent["id"], status="running", last_run=run_id, last_started=time.time(), last_error="",
                 last_reason=reason)
    store.log(agent["id"], "start", run=run_id, reason=reason, goal=agent.get("goal", "")[:200])
    traj_steps: list[dict] = []
    tools = Tools(mgr, agent, run_id, stop_evt)
    model = agent.get("model") or store.settings()["model"]
    max_steps = int(agent.get("max_steps") or store.settings()["max_steps"])
    mem = store.memory(agent["id"])
    scratch = store.scratch(agent["id"])
    sys_msg = SYSTEM.format(
        name=agent.get("name", "agent"),
        goal=(agent.get("goal") or "(no goal)").strip()[:1500],
        instructions=(agent.get("instructions") or "(none)").strip()[:1500],
        tools=tools_prompt(list(agent.get("tools") or [])),
    )
    if mem:
        sys_msg += "\n\nYour memory from earlier runs:\n" + "\n".join(f"- {m['note']}" for m in mem[-20:])
    if scratch:
        sys_msg += "\n\nScratchpad so far:\n" + scratch[-1500:]
    messages = [{"role": "system", "content": sys_msg},
                {"role": "user", "content": f"Begin. Reason for this run: {reason}. Take the first useful step."}]
    schema = schema_for(list(agent.get("tools") or []))
    summary, err, steps = "", "", 0
    try:
        for step in range(1, max_steps + 1):
            if stop_evt.is_set() or store.settings()["kill"] or agent.get("status") == "stopping":
                err = "stopped"
                break
            hits = policy.blocked(agent.get("goal", "") + " " + agent.get("instructions", ""),
                                  getattr(mgr, "brain_root", None))
            if hits:
                err = "goal blocked: " + ", ".join(hits)
                break

            def on_status(s, step=step):
                store.update(agent["id"], status_detail=s)
                store.log(agent["id"], "status", run=run_id, step=step, text=s)

            try:
                act = llm.step(mgr.ctx, store, messages, schema, model, stop_evt,
                               list(agent.get("tools") or []) + ["remember", "note", "finish"],
                               max_tokens=320, on_status=on_status, fake=mgr.fake_llm)
            except llm.Stopped:
                err = "stopped"
                break
            except llm.Yielded as e:
                err = str(e)
                break
            except Exception as e:
                err = f"LLM error: {e}"
                store.log(agent["id"], "error", run=run_id, error=err, tb=traceback.format_exc()[-800:])
                break
            steps = step
            thought = str(act.get("thought") or "")[:300]
            tool = str(act.get("tool") or "")
            args = act.get("args") if isinstance(act.get("args"), dict) else {}
            label = act.get("label") or ""
            if not tool:
                # repair: ask again for JSON / a tool
                messages.append({"role": "assistant", "content": (act.get("raw") or "")[:1500]})
                messages.append({"role": "user", "content":
                    "Reply with a tool call. Prefer JSON "
                    '{"thought":"...","tool":"finish","args":{"summary":"..."}}'})
                continue
            store.log(agent["id"], "thought", run=run_id, step=step, text=thought, model=label,
                      provider=act.get("provider"))
            store.log(agent["id"], "tool", run=run_id, step=step, tool=tool, args=_safe_args(args))
            store.update(agent["id"], status_detail=f"step {step}: {tool}", last_model=label)

            if tool == "finish":
                summary = str(args.get("summary") or thought or "(done)")[:2000]
                store.log(agent["id"], "finish", run=run_id, summary=summary)
                traj_steps.append({"thought": thought, "tool": tool, "args": _safe_args(args),
                                   "obs": summary, "t": time.time()})
                break

            obs = tools.run(tool, args)
            store.log(agent["id"], "obs", run=run_id, step=step, tool=tool, text=obs[:1500])
            traj_steps.append({"thought": thought, "tool": tool, "args": _safe_args(args),
                               "obs": obs[:1500], "t": time.time()})
            messages.append({"role": "assistant", "content": json.dumps(
                {"thought": thought, "tool": tool, "args": _safe_args(args)}, ensure_ascii=False)})
            messages.append({"role": "user", "content": f"Observation from {tool}:\n{obs}\n\nContinue. "
                             "Reply with the next JSON action (or finish)."})
            if len(messages) > 30:
                messages = messages[:2] + messages[-20:]
        else:
            summary = summary or f"Hit the step limit ({max_steps}) without finishing."
    finally:
        tools.close()
    status = "error" if err and err != "stopped" else ("stopped" if err == "stopped" else "idle")
    if status == "idle" and not summary and not err:
        summary = f"Stopped after {steps} steps with no finish()."
    store.update(agent["id"], status=status, status_detail=summary or err,
                 last_finished=time.time(), last_summary=summary, last_error=err,
                 last_steps=steps, runs=int(agent.get("runs") or 0) + 1)
    # schedule next interval / daily run
    if status == "idle" and (agent.get("schedule") or {}).get("kind") in ("interval", "daily"):
        store.update(agent["id"], next_run=_next_run(agent.get("schedule") or {}))
    result = {"run": run_id, "status": status, "summary": summary, "error": err, "steps": steps}
    store.log(agent["id"], "end", **{k:v for k,v in result.items() if k != "run"}, run=run_id)
    if summary and status == "idle":
        try:
            mgr.notify_text(f"[agent:{agent['name']}] done — {summary[:240]}")
        except Exception:
            pass
    try:
        from . import trajectories
        trajectories.record(mgr, agent, run_id, traj_steps, success=(status == "idle" and not err),
                            summary=summary, error=err, model_id=model)
    except Exception as e:
        store.log(agent["id"], "error", run=run_id, error=f"trajectory: {e}")
    return result


def _safe_args(args: dict) -> dict:
    out = {}
    for k, v in (args or {}).items():
        s = str(v)
        if len(s) > 400:
            s = s[:400] + "…"
        out[k] = policy.redact(s)
    return out


def _next_run(sched: dict) -> float:
    kind = sched.get("kind")
    now = time.time()
    if kind == "interval":
        return now + max(60, int(sched.get("every_sec") or 3600))
    if kind == "daily":
        # HH:MM in America/New_York
        hh, mm = 9, 0
        try:
            parts = str(sched.get("at") or "09:00").split(":")
            hh, mm = int(parts[0]), int(parts[1])
        except Exception:
            pass
        try:
            from zoneinfo import ZoneInfo
            from datetime import datetime, timedelta
            tz = ZoneInfo("America/New_York")
            now_l = datetime.now(tz)
            nxt = now_l.replace(hour=hh, minute=mm, second=0, microsecond=0)
            if nxt <= now_l:
                nxt += timedelta(days=1)
            return nxt.timestamp()
        except Exception:
            return now + 86400
    return 0
