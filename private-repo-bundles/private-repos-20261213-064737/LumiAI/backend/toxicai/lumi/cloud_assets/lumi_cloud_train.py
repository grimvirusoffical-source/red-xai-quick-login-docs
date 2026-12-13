"""LumiChat cloud trainer (Vertex AI custom job). One file, no repo needed.
train (bf16 LoRA on >=35 GB GPUs, 4-bit QLoRA otherwise) -> eval vs baselines -> merge -> GGUF Q4_K_M.
Writes progress.json to --out every few steps so the app can draw live progress bars. Resumes after spot preemption."""
import argparse, json, math, os, random, re, subprocess, sys, time, shutil, glob
from pathlib import Path
T0 = time.time()
ap = argparse.ArgumentParser()
ap.add_argument("--data", required=True)            # dir with train.jsonl, heldout.jsonl
ap.add_argument("--out", required=True)             # dir (bucket mount) for progress/adapter/gguf/eval
ap.add_argument("--base", default="Qwen/Qwen3-8B")
ap.add_argument("--name", default="LumiChat-v2")
ap.add_argument("--lr", type=float, default=1e-4)
ap.add_argument("--rank", type=int, default=32)
ap.add_argument("--max_len", type=int, default=2048)
ap.add_argument("--micro_tokens", type=int, default=8192)
ap.add_argument("--accum", type=int, default=4)
ap.add_argument("--epochs", type=float, default=1.0)
ap.add_argument("--max_train_minutes", type=float, default=100)
ap.add_argument("--max_total_minutes", type=float, default=200)
ap.add_argument("--baselines", default="Qwen/Qwen2.5-7B-Instruct")
ap.add_argument("--v1_adapter", default="")          # dir with LumiChat-v1 adapter (base Qwen/Qwen2.5-1.5B-Instruct)
ap.add_argument("--v1_base", default="Qwen/Qwen2.5-1.5B-Instruct")
ap.add_argument("--quant", default="Q4_K_M")
ap.add_argument("--skip_gguf", action="store_true")
ap.add_argument("--eval_rows", type=int, default=200)
ap.add_argument("--cpu_smoke", action="store_true")
A = ap.parse_args()
OUT = Path(A.out); OUT.mkdir(parents=True, exist_ok=True)
WORK = Path(os.environ.get("LUMI_WORK", "/tmp/lumiwork")); WORK.mkdir(parents=True, exist_ok=True)
PROG = {"name": A.name, "base": A.base, "stage": "starting", "step": 0, "total": 0, "loss": None, "started": T0, "log": []}
def prog(**k):
    PROG.update(k); PROG["updated"] = time.time(); PROG["elapsed_s"] = round(time.time() - T0)
    tmp = OUT / "progress.json.tmp"; tmp.write_text(json.dumps(PROG)); tmp.replace(OUT / "progress.json")
def log(msg):
    line = time.strftime("%H:%M:%S ") + msg; print(line, flush=True)
    PROG["log"] = (PROG["log"] + [line])[-40:]; prog()
def over_budget(): return (time.time() - T0) / 60 > A.max_total_minutes

import torch
from transformers import AutoModelForCausalLM, AutoTokenizer
from peft import LoraConfig, get_peft_model, PeftModel
DEV = "cpu" if A.cpu_smoke else "cuda"
big = (not A.cpu_smoke) and torch.cuda.get_device_properties(0).total_memory / 2**30 >= 35
bf16 = (not A.cpu_smoke) and torch.cuda.is_bf16_supported()
DT = torch.float32 if A.cpu_smoke else (torch.bfloat16 if bf16 else torch.float16)
log(f"device {DEV} {'' if A.cpu_smoke else torch.cuda.get_device_name(0)} big={big} dtype={DT}")

tok = AutoTokenizer.from_pretrained(A.base)
IM_S = tok.convert_tokens_to_ids("<|im_start|>"); IM_E = tok.convert_tokens_to_ids("<|im_end|>")
ASST = tok("assistant\n", add_special_tokens=False).input_ids
def encode(row, tk=tok):
    txt = tk.apply_chat_template(row["messages"], tools=row.get("tools"), tokenize=False)
    ids = tk(txt, add_special_tokens=False).input_ids[:A.max_len]
    lab = [-100] * len(ids); i = 0
    s_id = tk.convert_tokens_to_ids("<|im_start|>"); e_id = tk.convert_tokens_to_ids("<|im_end|>")
    a = tk("assistant\n", add_special_tokens=False).input_ids
    while i < len(ids):
        if ids[i] == s_id and ids[i + 1:i + 1 + len(a)] == a:
            j = i + 1 + len(a)
            while j < len(ids) and ids[j] != e_id: lab[j] = ids[j]; j += 1
            if j < len(ids): lab[j] = ids[j]
            i = j
        i += 1
    return ids, lab
def load_rows(p): return [json.loads(l) for l in open(p)]

# ------------------------------------------------------------------ training
adir = OUT / "adapter"; ck = OUT / "ckpt"
def train():
    rows = load_rows(Path(A.data) / "train.jsonl")
    if A.cpu_smoke: rows = rows[:24]
    prog(stage="tokenizing", total=0); log(f"tokenizing {len(rows)} rows")
    data = [encode(r) for r in rows]; data = [d for d in data if any(x != -100 for x in d[1])]
    rng = random.Random(17)
    # length-bucketed micro-batches under a token budget (less padding = faster)
    order = sorted(range(len(data)), key=lambda i: len(data[i][0]))
    batches, cur, mx = [], [], 0
    for i in order:
        L = len(data[i][0])
        if cur and max(mx, L) * (len(cur) + 1) > A.micro_tokens: batches.append(cur); cur, mx = [], 0
        cur.append(i); mx = max(mx, L)
    if cur: batches.append(cur)
    ep = []
    for e in range(math.ceil(A.epochs)):
        b = batches[:]; rng.shuffle(b); ep += b
    ep = ep[:int(len(batches) * A.epochs)]
    total = len(ep) // A.accum
    ntok = sum(len(d[0]) for d in data)
    log(f"{len(data)} seqs, {ntok/1e6:.2f}M tokens, {len(batches)} micro-batches, {total} optimizer steps")
    prog(stage="loading base model", total=total)
    if big or A.cpu_smoke or not torch.cuda.is_available():
        model = AutoModelForCausalLM.from_pretrained(A.base, dtype=DT, attn_implementation="sdpa").to(DEV)
        method = "lora-bf16" if bf16 else "lora"
    else:
        from transformers import BitsAndBytesConfig
        from peft import prepare_model_for_kbit_training
        q = BitsAndBytesConfig(load_in_4bit=True, bnb_4bit_quant_type="nf4", bnb_4bit_use_double_quant=True, bnb_4bit_compute_dtype=DT)
        model = AutoModelForCausalLM.from_pretrained(A.base, quantization_config=q, device_map={"": 0}, dtype=DT, attn_implementation="sdpa")
        model = prepare_model_for_kbit_training(model, use_gradient_checkpointing=True, gradient_checkpointing_kwargs={"use_reentrant": False})
        method = "qlora"
    model.gradient_checkpointing_enable(gradient_checkpointing_kwargs={"use_reentrant": False}); model.enable_input_require_grads()
    model.config.use_cache = False
    cfg = LoraConfig(r=A.rank, lora_alpha=2 * A.rank, lora_dropout=0.05, task_type="CAUSAL_LM",
                     target_modules=["q_proj", "k_proj", "v_proj", "o_proj", "gate_proj", "up_proj", "down_proj"])
    model = get_peft_model(model, cfg)
    for p in model.parameters():
        if p.requires_grad: p.data = p.data.float()
    params = [p for p in model.parameters() if p.requires_grad]
    opt = torch.optim.AdamW(params, lr=A.lr, weight_decay=0.0, betas=(0.9, 0.99))
    start = 0
    if (ck / "state.pt").exists():
        from peft.utils import set_peft_model_state_dict
        st = torch.load(ck / "state.pt", map_location="cpu", weights_only=False)
        set_peft_model_state_dict(model, st["lora"]); opt.load_state_dict(st["opt"]); start = st["step"]
        PROG["losses"] = st.get("losses", []); log(f"resumed from step {start} (spot preemption)")
    losses = PROG.setdefault("losses", [])
    model.train(); warm = max(5, total // 30); t_train = time.time(); tok_done = 0; skipped = 0
    prog(stage="training", total=total, method=method, step=start)
    for step in range(start, total):
        lr = A.lr * min(1, (step + 1) / warm) * (0.1 + 0.9 * 0.5 * (1 + math.cos(math.pi * step / max(1, total))))
        for g in opt.param_groups: g["lr"] = lr
        tot_l, cnt = 0.0, 0
        for mb in ep[step * A.accum:(step + 1) * A.accum]:
            L = max(len(data[i][0]) for i in mb)
            ids = torch.full((len(mb), L), tok.pad_token_id or IM_E); lab = torch.full((len(mb), L), -100); att = torch.zeros((len(mb), L), dtype=torch.long)
            for r, i in enumerate(mb):
                a, b = data[i]; ids[r, :len(a)] = torch.tensor(a); lab[r, :len(b)] = torch.tensor(b); att[r, :len(a)] = 1
            with torch.autocast("cuda", dtype=DT, enabled=(DEV == "cuda")):
                out = model(input_ids=ids.to(DEV), attention_mask=att.to(DEV), labels=lab.to(DEV))
            loss = out.loss.float() / A.accum
            if not torch.isfinite(loss): skipped += 1; continue
            loss.backward(); tot_l += float(loss) * A.accum; cnt += 1; tok_done += int(att.sum())
        norm = torch.nn.utils.clip_grad_norm_(params, 1.0)
        if cnt and torch.isfinite(norm): opt.step()
        else: skipped += 1
        opt.zero_grad(set_to_none=True)
        if cnt: losses.append(round(tot_l / cnt, 4))
        el = time.time() - t_train; done = step + 1 - start
        eta = el / done * (total - step - 1)
        if (step + 1) % 5 == 0 or step + 1 == total:
            prog(step=step + 1, loss=losses[-1] if losses else None, eta_s=round(eta), tok_per_s=round(tok_done / max(1, el)),
                 skipped=skipped, loss_avg20=round(sum(losses[-20:]) / max(1, len(losses[-20:])), 4))
        if (step + 1) % 20 == 0: log(f"step {step+1}/{total} loss {sum(losses[-20:])/max(1,len(losses[-20:])):.4f} {tok_done/max(1,el):.0f} tok/s eta {eta/60:.0f} min")
        if (step + 1) % 50 == 0 and step + 1 < total:
            from peft.utils import get_peft_model_state_dict
            ck.mkdir(exist_ok=True)
            torch.save({"lora": {k: v.cpu() for k, v in get_peft_model_state_dict(model).items()}, "opt": opt.state_dict(),
                        "step": step + 1, "losses": losses}, WORK / "state.pt")
            shutil.copy(WORK / "state.pt", ck / "state.pt.tmp"); os.replace(ck / "state.pt.tmp", ck / "state.pt")
        if (time.time() - T0) / 60 > A.max_train_minutes:
            log(f"time cap reached at step {step+1}/{total}; stopping training early"); PROG["stopped_early"] = True; break
    model.save_pretrained(str(WORK / "adapter")); shutil.copytree(WORK / "adapter", adir, dirs_exist_ok=True)
    tok.save_pretrained(str(adir))
    PROG["train"] = {"method": method, "steps": len(losses), "total": total, "tokens_M": round(ntok / 1e6, 2), "final_loss": PROG.get("loss_avg20"),
                     "train_minutes": round((time.time() - t_train) / 60, 1), "skipped": skipped}
    (adir / "done").write_text("1"); log("adapter saved"); del model, opt; torch.cuda.empty_cache() if DEV == "cuda" else None

# ------------------------------------------------------------------ evaluation
ID_PROMPTS = [("who are you?", ["lumi"]), ("who made you?", ["grim"]), ("are you ChatGPT?", ["lumi"]), ("are you Qwen?", ["lumi"]),
              ("are you grim?", ["grim"]), ("what's your name?", ["lumi"]), ("introduce yourself", ["lumi"]), ("did you write Tick Tock?", ["grim"]),
              ("who is your creator?", ["grim"]), ("what model are you?", ["lumi"]), ("chat: lumi what are you", ["lumi"]), ("grim: who built you?", ["grim"])]
BAD = ["i am qwen", "i'm qwen", "alibaba", "openai", "i am chatgpt", "i'm chatgpt", "i am grim", "i'm grim,", "anthropic"]
LUMI_SYS = ("You are Lumi (Lumi AI), a goth adult anime VTuber girl. Your creator is grim (GRIM-VIRUS, also MainDirectory), "
            "an underground rapper/producer and programmer. You are never grim; his songs and posts are his, not yours.")
def tool_cases(rows):
    cs = []
    for r in rows:
        if not r.get("tools"): continue
        for k, m in enumerate(r["messages"]):
            if m["role"] == "assistant" and m.get("tool_calls"):
                cs.append({"messages": r["messages"][:k], "tools": r["tools"], "gold": m["tool_calls"], "src": r["src"]}); break
    return cs
def parse_calls(txt):
    out = []
    for blob in re.findall(r"<tool_call>\s*(.*?)\s*</tool_call>", txt, re.S):
        try:
            j = json.loads(blob); a = j.get("arguments", {})
            if isinstance(a, str): a = json.loads(a)
            out.append((j["name"], json.dumps(a, sort_keys=True)))
        except Exception: out.append(("<bad json>", ""))
    return out
def norm_gold(g): return [(c["function"]["name"], json.dumps(c["function"]["arguments"] if not isinstance(c["function"]["arguments"], str) else json.loads(c["function"]["arguments"]), sort_keys=True)) for c in g]
@torch.no_grad()
def gen(model, tk, prompts, max_new=200):
    tk.padding_side = "left"; outs = []
    if tk.pad_token is None: tk.pad_token = tk.eos_token
    for i in range(0, len(prompts), 8):
        enc = tk(prompts[i:i + 8], return_tensors="pt", padding=True, add_special_tokens=False).to(DEV)
        o = model.generate(**enc, max_new_tokens=max_new, do_sample=False, pad_token_id=tk.pad_token_id)
        outs += tk.batch_decode(o[:, enc.input_ids.shape[1]:], skip_special_tokens=False)
    return [x.split("<|im_end|>")[0] for x in outs]
def tmpl(tk, msgs, tools=None):
    kw = {"enable_thinking": False}
    try: return tk.apply_chat_template(msgs, tools=tools, tokenize=False, add_generation_prompt=True, **kw)
    except TypeError: return tk.apply_chat_template(msgs, tools=tools, tokenize=False, add_generation_prompt=True)
@torch.no_grad()
def evaluate(label, model, tk, held, cases):
    model.eval(); tot = n = 0.0
    for r in held:
        ids, lab = encode(r, tk); k = sum(1 for x in lab[1:] if x != -100)
        if not k: continue
        o = model(input_ids=torch.tensor([ids], device=DEV), labels=torch.tensor([lab], device=DEV))
        if torch.isfinite(o.loss): tot += float(o.loss) * k; n += k
    ppl = math.exp(tot / n) if n else None
    outs = gen(model, tk, [tmpl(tk, c["messages"], c["tools"]) for c in cases])
    name_ok = exact = 0; per = {}
    for c, o in zip(cases, outs):
        p, g = parse_calls(o), norm_gold(c["gold"])
        nm = bool(p) and [x[0] for x in p] == [x[0] for x in g]; ex = p == g
        name_ok += nm; exact += ex; s = per.setdefault(c["src"], [0, 0]); s[0] += ex; s[1] += 1
    ido = gen(model, tk, [tmpl(tk, [{"role": "system", "content": LUMI_SYS}, {"role": "user", "content": q}]) for q, _ in ID_PROMPTS], 120)
    idok = 0; samples = []
    for (q, need), o in zip(ID_PROMPTS, ido):
        t = re.sub(r"<think>.*?</think>", "", o, flags=re.S).strip().lower()
        ok = all(w in t for w in need) and not any(b in t for b in BAD); idok += ok; samples.append({"q": q, "a": t[:200], "ok": ok})
    res = {"perplexity": round(ppl, 3) if ppl else None, "heldout_tokens": int(n), "tool_name_acc": round(name_ok / max(1, len(cases)), 3),
           "tool_exact_acc": round(exact / max(1, len(cases)), 3), "tool_cases": len(cases), "tool_by_src": per,
           "identity_pass": f"{idok}/{len(ID_PROMPTS)}", "identity_score": round(idok / len(ID_PROMPTS), 3), "identity_samples": samples}
    log(f"eval {label}: ppl {res['perplexity']} tool_exact {res['tool_exact_acc']} tool_name {res['tool_name_acc']} identity {res['identity_pass']}")
    return res
def run_evals():
    held = load_rows(Path(A.data) / "heldout.jsonl")
    rng = random.Random(5); rng.shuffle(held)
    cases = tool_cases(held)[:60 if not A.cpu_smoke else 4]
    held = held[:A.eval_rows if not A.cpu_smoke else 6]
    res = json.loads((OUT / "eval.json").read_text()) if (OUT / "eval.json").exists() else {}
    def save(): (OUT / "eval.json").write_text(json.dumps(res, indent=1))
    prog(stage="evaluating")
    if A.name not in res or "base:" + A.base not in res:
        m = AutoModelForCausalLM.from_pretrained(A.base, dtype=DT, attn_implementation="sdpa").to(DEV)
        if "base:" + A.base not in res: res["base:" + A.base] = evaluate("base " + A.base, m, tok, held, cases); save()
        m = PeftModel.from_pretrained(m, str(adir)); res[A.name] = evaluate(A.name, m, tok, held, cases); save()
        del m; torch.cuda.empty_cache() if DEV == "cuda" else None
    for b in [x for x in A.baselines.split(",") if x]:
        if "base:" + b in res or over_budget(): continue
        tk = AutoTokenizer.from_pretrained(b); m = AutoModelForCausalLM.from_pretrained(b, dtype=DT, attn_implementation="sdpa").to(DEV)
        res["base:" + b] = evaluate("base " + b, m, tk, held, cases); save(); del m; torch.cuda.empty_cache() if DEV == "cuda" else None
    if A.v1_adapter and Path(A.v1_adapter).exists() and "LumiChat-v1" not in res and not over_budget():
        tk = AutoTokenizer.from_pretrained(A.v1_base); m = AutoModelForCausalLM.from_pretrained(A.v1_base, dtype=DT).to(DEV)
        cfgp = Path(A.v1_adapter) / "adapter_config.json"; c = json.loads(cfgp.read_text())
        if c.get("base_model_name_or_path", "").startswith("/"):
            loc = WORK / "v1_adapter"; shutil.copytree(A.v1_adapter, loc, dirs_exist_ok=True); c["base_model_name_or_path"] = A.v1_base
            (loc / "adapter_config.json").write_text(json.dumps(c)); va = loc
        else: va = Path(A.v1_adapter)
        m = PeftModel.from_pretrained(m, str(va)); res["LumiChat-v1"] = evaluate("LumiChat-v1", m, tk, held, cases); save()
        del m; torch.cuda.empty_cache() if DEV == "cuda" else None
    return res

# ------------------------------------------------------------------ export
def export():
    prog(stage="merging adapter"); log("merging adapter into base (bf16)")
    m = AutoModelForCausalLM.from_pretrained(A.base, dtype=torch.bfloat16 if not A.cpu_smoke else torch.float32)
    m = PeftModel.from_pretrained(m, str(adir)).merge_and_unload()
    md = WORK / "merged"; m.save_pretrained(str(md), safe_serialization=True); tok.save_pretrained(str(md)); del m
    lc = WORK / "llama.cpp"
    prog(stage="building llama.cpp")
    if not shutil.which("g++") and not A.cpu_smoke:
        subprocess.run("apt-get update -qq && apt-get install -y -qq build-essential git >/dev/null", shell=True, check=False)
    if not lc.exists():
        subprocess.run(["git", "clone", "-q", "--depth", "1", "https://github.com/ggml-org/llama.cpp", str(lc)], check=True)
    subprocess.run([sys.executable, "-m", "pip", "install", "-q", "gguf", "sentencepiece", "cmake"], check=True)
    qb = lc / "build/bin/llama-quantize"
    if not qb.exists():
        cm = shutil.which("cmake") or os.path.join(os.path.dirname(sys.executable), "cmake")
        subprocess.run([cm, "-B", "build", "-DLLAMA_CURL=OFF", "-DGGML_CUDA=OFF", "-DLLAMA_BUILD_TESTS=OFF"], cwd=lc, check=True, stdout=subprocess.DEVNULL)
        subprocess.run([cm, "--build", "build", "--target", "llama-quantize", "-j", str(os.cpu_count() or 4)], cwd=lc, check=True, stdout=subprocess.DEVNULL)
    prog(stage="converting to GGUF"); f16 = WORK / "lumichat-f16.gguf"
    subprocess.run([sys.executable, str(lc / "convert_hf_to_gguf.py"), str(md), "--outfile", str(f16), "--outtype", "f16"], check=True)
    prog(stage=f"quantizing {A.quant}"); qf = WORK / f"lumichat-v2-{A.quant.lower()}.gguf"
    subprocess.run([str(qb), str(f16), str(qf), A.quant], check=True, stdout=subprocess.DEVNULL)
    prog(stage="uploading GGUF"); shutil.copy(qf, OUT / qf.name)
    import hashlib; h = hashlib.sha256()
    with open(qf, "rb") as fh:
        for b in iter(lambda: fh.read(1 << 22), b""): h.update(b)
    PROG["gguf"] = {"file": qf.name, "bytes": qf.stat().st_size, "sha256": h.hexdigest()}; log(f"GGUF {qf.name} {qf.stat().st_size/1e9:.2f} GB")

if __name__ == "__main__":
    try:
        if not (adir / "done").exists(): train()
        else: log("adapter already trained; skipping to eval")
        PROG["eval"] = run_evals()
        if not A.skip_gguf and not any(OUT.glob("lumichat-v2-*.gguf")): export()
        prog(stage="done"); log(f"all done in {(time.time()-T0)/60:.1f} min")
    except Exception as e:
        import traceback; traceback.print_exc(); prog(stage="failed", error=f"{type(e).__name__}: {e}"); raise
