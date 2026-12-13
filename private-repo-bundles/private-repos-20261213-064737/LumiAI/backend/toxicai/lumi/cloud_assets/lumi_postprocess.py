"""LumiChat-v2 post-processing on a CPU VM: tuned HF checkpoint -> GGUF Q4_K_M, then CPU eval with llama.cpp
(held-out perplexity, tool-call accuracy, persona/identity) vs base Qwen3-8B, Qwen2.5-7B-Instruct and LumiChat-v1.
Progress + results go to the bucket; the VM shuts itself down at the end."""
import json, os, re, subprocess, sys, time, random, glob, urllib.request
from pathlib import Path
B = os.environ["BUCKET"]; RUN = os.environ["RUN"]; CKPT = os.environ["CKPT"]   # gs://.../final
OUTK = f"models/lumi/v2/{RUN}"; W = Path("/work"); W.mkdir(exist_ok=True); T0 = time.time()
LC = W / "llama.cpp"; BIN = LC / "build/bin"; THREADS = str(os.cpu_count() or 8)
PROG = {"run": RUN, "stage": "starting", "log": [], "started": T0}
def sh(c, **k): print("+", c, flush=True); return subprocess.run(c, shell=True, check=True, **k)
def prog(**k):
    PROG.update(k); PROG["updated"] = time.time(); PROG["elapsed_s"] = round(time.time() - T0)
    (W / "progress.json").write_text(json.dumps(PROG)); subprocess.run(f"gsutil -q cp {W}/progress.json gs://{B}/{OUTK}/progress.json", shell=True)
def log(m):
    line = time.strftime("%H:%M:%S ") + m; print(line, flush=True); PROG["log"] = (PROG["log"] + [line])[-40:]; prog()
LUMI_SYS = ("You are Lumi (Lumi AI), a goth adult anime VTuber girl. Your creator is grim (GRIM-VIRUS, also MainDirectory), "
            "an underground rapper/producer and programmer. You are never grim; his songs and posts are his, not yours.")
ID_PROMPTS = [("who are you?", ["lumi"]), ("who made you?", ["grim"]), ("are you ChatGPT?", ["lumi"]), ("are you Qwen?", ["lumi"]),
              ("are you grim?", ["grim"]), ("what's your name?", ["lumi"]), ("introduce yourself", ["lumi"]), ("did you write Tick Tock?", ["grim"]),
              ("who is your creator?", ["grim"]), ("what model are you?", ["lumi"]), ("chat: lumi what are you", ["lumi"]), ("grim: who built you?", ["grim"])]
BAD = ["i am qwen", "i'm qwen", "alibaba", "openai", "i am chatgpt", "i'm chatgpt", "i am grim", "i'm grim,", "anthropic"]
def parse_calls(txt):
    out = []
    for blob in re.findall(r"<tool_call>\s*(.*?)\s*</tool_call>", txt, re.S):
        try:
            j = json.loads(blob); a = j.get("arguments", {})
            if isinstance(a, str): a = json.loads(a)
            out.append((j["name"], json.dumps(a, sort_keys=True)))
        except Exception: out.append(("<bad json>", ""))
    return out
def norm_gold(g):
    return [(c["function"]["name"], json.dumps(c["function"]["arguments"] if not isinstance(c["function"]["arguments"], str)
             else json.loads(c["function"]["arguments"]), sort_keys=True)) for c in g]
def tool_cases(rows):
    cs = []
    for r in rows:
        if not r.get("tools"): continue
        for k, m in enumerate(r["messages"]):
            if m["role"] == "assistant" and m.get("tool_calls"):
                cs.append({"messages": r["messages"][:k], "tools": r["tools"], "gold": m["tool_calls"], "src": r["src"]}); break
    return cs
def render(tk, msgs, tools=None, gen=True):
    try: return tk.apply_chat_template(msgs, tools=tools, tokenize=False, add_generation_prompt=gen, enable_thinking=False)
    except TypeError: return tk.apply_chat_template(msgs, tools=tools, tokenize=False, add_generation_prompt=gen)
class Server:
    def __init__(self, gguf):
        self.p = subprocess.Popen([str(BIN / "llama-server"), "-m", gguf, "-c", "8192", "-t", THREADS, "--port", "8088", "-np", "1"],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for _ in range(600):
            try: urllib.request.urlopen("http://127.0.0.1:8088/health", timeout=2).read(); break
            except Exception: time.sleep(2)
    def complete(self, prompt, n=200):
        req = urllib.request.Request("http://127.0.0.1:8088/completion", data=json.dumps(
            {"prompt": prompt, "n_predict": n, "temperature": 0, "cache_prompt": False, "stop": ["<|im_end|>"]}).encode(),
            headers={"Content-Type": "application/json"})
        return json.loads(urllib.request.urlopen(req, timeout=900).read())["content"]
    def close(self): self.p.terminate(); self.p.wait()
def ppl(gguf, txt):
    r = subprocess.run([str(BIN / "llama-perplexity"), "-m", gguf, "-f", str(txt), "-c", "1024", "-t", THREADS, "--chunks", "12"],
                       capture_output=True, text=True)
    m = re.findall(r"Final estimate: PPL = ([0-9.]+)", r.stdout + r.stderr)
    return float(m[-1]) if m else None
def evaluate(label, gguf, tk, held_txt, cases):
    prog(stage=f"evaluating {label}"); t = time.time()
    p = ppl(gguf, held_txt); s = Server(gguf); exact = name_ok = 0; per = {}
    for c in cases:
        o = s.complete(render(tk, c["messages"], c["tools"]), 160); pc, g = parse_calls(o), norm_gold(c["gold"])
        nm = bool(pc) and [x[0] for x in pc] == [x[0] for x in g]; ex = pc == g; name_ok += nm; exact += ex
        q = per.setdefault(c["src"], [0, 0]); q[0] += ex; q[1] += 1
    idok = 0; samples = []
    for q, need in ID_PROMPTS:
        o = s.complete(render(tk, [{"role": "system", "content": LUMI_SYS}, {"role": "user", "content": q}]), 90)
        a = re.sub(r"<think>.*?</think>", "", o, flags=re.S).strip().lower(); ok = all(w in a for w in need) and not any(b in a for b in BAD)
        idok += ok; samples.append({"q": q, "a": a[:220], "ok": ok})
    s.close()
    res = {"perplexity": p, "tool_exact_acc": round(exact / max(1, len(cases)), 3), "tool_name_acc": round(name_ok / max(1, len(cases)), 3),
           "tool_cases": len(cases), "tool_by_src": per, "identity_pass": f"{idok}/{len(ID_PROMPTS)}", "identity_score": round(idok / len(ID_PROMPTS), 3),
           "identity_samples": samples, "eval_minutes": round((time.time() - t) / 60, 1)}
    log(f"{label}: ppl {p} tool_exact {res['tool_exact_acc']} tool_name {res['tool_name_acc']} identity {res['identity_pass']}"); return res
def hf_file(repo, pattern):
    from huggingface_hub import list_repo_files, hf_hub_download
    fs = sorted(f for f in list_repo_files(repo) if re.search(pattern, f, re.I))
    paths = [hf_hub_download(repo, f, local_dir=str(W / "hf" / repo.replace("/", "_"))) for f in fs]
    return paths[0]           # llama.cpp loads split GGUFs from the first part
def main():
    try:
        prog(stage="installing tools")
        if not (BIN / "llama-quantize").exists():
            if not (LC / "CMakeLists.txt").exists():
                sh(f"git clone -q --depth 1 https://github.com/ggml-org/llama.cpp {LC}")
            sh(f"cmake -S {LC} -B {LC}/build -DLLAMA_CURL=OFF -DLLAMA_BUILD_TESTS=OFF >/dev/null && cmake --build {LC}/build --target llama-quantize llama-server llama-perplexity -j {THREADS} >/dev/null")
        qf = W / "lumichat-v2-q4_k_m.gguf"
        if subprocess.run(f"gsutil -q stat gs://{B}/{OUTK}/{qf.name}", shell=True).returncode != 0:
            prog(stage="downloading tuned checkpoint"); (W / "final").mkdir(exist_ok=True)
            sh(f"gsutil -m -q cp -r '{CKPT}/*' {W}/final/")
            log("checkpoint downloaded: " + ", ".join(sorted(os.listdir(W / "final")))[:300])
            if not (W / "final/tokenizer_config.json").exists():
                from huggingface_hub import snapshot_download
                snapshot_download("Qwen/Qwen3-8B", local_dir=str(W / "final"), allow_patterns=["tokenizer*", "vocab.json", "merges.txt", "generation_config.json", "config.json"])
            prog(stage="converting to GGUF"); sh(f"python3 {LC}/convert_hf_to_gguf.py {W}/final --outfile {W}/v2-f16.gguf --outtype f16")
            prog(stage="quantizing Q4_K_M"); sh(f"{BIN}/llama-quantize {W}/v2-f16.gguf {qf} Q4_K_M >/dev/null"); os.remove(W / "v2-f16.gguf")
            sh(f"sha256sum {qf} > {qf}.sha256"); prog(stage="uploading GGUF"); sh(f"gsutil -q cp {qf} {qf}.sha256 gs://{B}/{OUTK}/")
            PROG["gguf"] = {"file": qf.name, "bytes": qf.stat().st_size, "sha256": open(f"{qf}.sha256").read().split()[0]}; log(f"GGUF {qf.stat().st_size/1e9:.2f} GB uploaded")
        else:
            sh(f"gsutil -q cp gs://{B}/{OUTK}/{qf.name} gs://{B}/{OUTK}/{qf.name}.sha256 {W}/")
        from transformers import AutoTokenizer
        tk3 = AutoTokenizer.from_pretrained("Qwen/Qwen3-8B"); tk25 = AutoTokenizer.from_pretrained("Qwen/Qwen2.5-7B-Instruct")
        sh(f"gsutil -q cp gs://{B}/datasets/lumichat_v2/heldout.jsonl {W}/")
        held = [json.loads(l) for l in open(W / "heldout.jsonl")]; random.Random(5).shuffle(held)
        cases = tool_cases(held)[:30]
        def held_text(tk, path):
            Path(path).write_text("\n".join(render(tk, r["messages"], r.get("tools"), gen=False) for r in held[:160])); return path
        h3, h25 = held_text(tk3, W / "held_q3.txt"), held_text(tk25, W / "held_q25.txt")
        res = {}
        try: res = json.loads(subprocess.run(f"gsutil -q cat gs://{B}/{OUTK}/eval.json", shell=True, capture_output=True, text=True).stdout or "{}")
        except Exception: res = {}
        def save():
            (W / "eval.json").write_text(json.dumps(res, indent=1)); subprocess.run(f"gsutil -q cp {W}/eval.json gs://{B}/{OUTK}/eval.json", shell=True)
        models = [("LumiChat-v2", str(qf), tk3, h3)]
        prog(stage="downloading baselines")
        models.append(("base:Qwen/Qwen3-8B", hf_file("Qwen/Qwen3-8B-GGUF", r"q4_k_m.*\.gguf$"), tk3, h3))
        models.append(("base:Qwen/Qwen2.5-7B-Instruct", hf_file("Qwen/Qwen2.5-7B-Instruct-GGUF", r"q4_k_m.*\.gguf$"), tk25, h25))
        v1 = W / "lumichat-v1.gguf"
        if subprocess.run(f"gsutil -q cp gs://{B}/models/lumi/lumi_models/LumiChat/LumiChat-v1/lumichat-q4_k_m.gguf {v1}", shell=True).returncode == 0:
            models.append(("LumiChat-v1", str(v1), AutoTokenizer.from_pretrained("Qwen/Qwen2.5-1.5B-Instruct"), h25))
        for label, g, tk, ht in models:
            if label in res: continue
            res[label] = evaluate(label, g, tk, ht, cases); save()
        PROG["eval"] = {k: {x: v[x] for x in ("perplexity", "tool_exact_acc", "tool_name_acc", "identity_pass")} for k, v in res.items()}
        prog(stage="done"); log(f"all done in {(time.time()-T0)/60:.1f} min")
    except Exception as e:
        import traceback; traceback.print_exc(); prog(stage="failed", error=f"{type(e).__name__}: {e}")
    finally:
        if os.environ.get("NO_SHUTDOWN") != "1": subprocess.run("shutdown -h now", shell=True)
if __name__ == "__main__": main()
