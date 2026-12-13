"""Convert the LumiChat-v2 mix to Vertex managed-tuning JSONL (messages with system/user/assistant only).
Tools and tool calls are rendered exactly like Qwen3's chat template does (Hermes <tool_call> JSON), so the tuned
model speaks the same tool format at inference. Subsamples to a token budget (cost = tokens x epochs)."""
import json, random, sys
from transformers import AutoTokenizer
R = random.Random(23)
tok = AutoTokenizer.from_pretrained("Qwen/Qwen3-8B")
TOOL_HDR = ("\n\n# Tools\n\nYou may call one or more functions to assist with the user query.\n\nYou are provided with function signatures within <tools></tools> XML tags:\n<tools>")
TOOL_FTR = ("\n</tools>\n\nFor each function call, return a json object with function name and arguments within <tool_call></tool_call> XML tags:\n<tool_call>\n{\"name\": <function-name>, \"arguments\": <args-json-object>}\n</tool_call>")
def conv(r):
    msgs = [dict(m) for m in r["messages"]]
    sys_txt = msgs[0]["content"] if msgs and msgs[0]["role"] == "system" else ""
    if msgs and msgs[0]["role"] == "system": msgs = msgs[1:]
    if r.get("tools"):
        sys_txt = (sys_txt + TOOL_HDR if sys_txt else TOOL_HDR.lstrip("\n")) + "".join("\n" + json.dumps(t, ensure_ascii=False) for t in r["tools"]) + TOOL_FTR
    out = ([{"role": "system", "content": sys_txt}] if sys_txt else [])
    for m in msgs:
        if m["role"] == "assistant":
            txt = m.get("content") or ""
            for c in m.get("tool_calls") or []:
                f = c["function"]; a = f["arguments"] if not isinstance(f["arguments"], str) else json.loads(f["arguments"])
                txt += ("\n" if txt else "") + "<tool_call>\n" + json.dumps({"name": f["name"], "arguments": a}, ensure_ascii=False) + "\n</tool_call>"
            out.append({"role": "assistant", "content": txt})
        elif m["role"] == "tool":
            blob = "<tool_response>\n" + m["content"] + "\n</tool_response>"
            if out and out[-1]["role"] == "user" and out[-1]["content"].startswith("<tool_response>"): out[-1]["content"] += "\n" + blob
            else: out.append({"role": "user", "content": blob})
        else: out.append({"role": m["role"], "content": m["content"]})
    if out[-1]["role"] != "assistant": return None
    return {"messages": out}
def ntok(m): return len(tok.apply_chat_template(m["messages"], tokenize=False).split()) * 1.35  # fast approx, checked below
BUDGET = {"lumi_stream_v2": None, "lumi_tools_synth": None, "lumi_identity_synth": None, "NousResearch/hermes-function-calling-v1": 420,
          "glaiveai/glaive-function-calling-v2": 420, "internlm/Agent-FLAN (agent_instruct_react)": 110, "Open-Orca/SlimOrca": 420, "HuggingFaceH4/ultrachat_200k": 140}
rows = [json.loads(l) for l in open(sys.argv[1])]
by = {}
for r in rows: by.setdefault(r["src"], []).append(r)
out = []
for s, lst in by.items():
    R.shuffle(lst); n = BUDGET.get(s, 0)
    if s == "lumi_stream_v2":            # unique rows x3 (was x6 in the full mix)
        seen, u = set(), []
        for r in lst:
            k = json.dumps(r["messages"])
            if k not in seen: seen.add(k); u.append(r)
        lst = u * 3
    elif s == "lumi_tools_synth": lst = lst[:380]
    elif n: lst = lst[:n]
    out += [x for x in (conv(r) for r in lst) if x]
R.shuffle(out)
tot = sum(len(tok(tok.apply_chat_template(m["messages"], tokenize=False)).input_ids) for m in out)
with open(sys.argv[2], "w") as f:
    for m in out: f.write(json.dumps(m, ensure_ascii=False) + "\n")
ev = [x for x in (conv(r) for r in (json.loads(l) for l in open(sys.argv[3]))) if x][:120]
with open(sys.argv[4], "w") as f:
    for m in ev: f.write(json.dumps(m, ensure_ascii=False) + "\n")
print("rows", len(out), "tokens", tot, "est cost $%.2f (Qwen3-8B $4.18/M, 1 epoch)" % (tot * 4.18e-6), "val rows", len(ev))
