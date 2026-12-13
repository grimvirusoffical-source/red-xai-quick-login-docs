"""Lumi Agents: agents Lumi creates for grim, running only on her local models (Qwen2.5 GGUFs / LumiChat).

store.py      agent specs, per-agent memory / scratchpad / logs, settings (kill switch, PC control)
llm.py        one agent LLM call at a time, through the process-wide LLM lock; yields to stream + chat
policy.py     risk classification, filters.json + safety floor, secret redaction
approvals.py  approval cards (Lumi Private + Mac app) for risky actions
tools.py      web, browser, files sandbox, shell, PC control, image, TTS, notify, sub-agents
runner.py     ReAct / JSON tool-calling loop
manager.py    queue, scheduler, triggers, sub-agent limits
intents.py    "make an agent that..." from chat
api.py        /api/agents/* + /vtuber/agents page (mounted with feature_guard: failure = 503 only)
"""
