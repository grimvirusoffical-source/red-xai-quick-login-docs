"""Train in cloud (LumiChat-v2+): one button on the Training page runs the whole pipeline on Google Cloud.

  1. data     fresh Lumi stream rows (datasets/v2/stream_train.jsonl, NEVER private_only.jsonl) + the open-licensed
              base mix already in the bucket -> managed_train_<run>.jsonl in the bucket (nothing big on the Mac)
  2. tune     Vertex AI managed open-model tuning of Qwen3-8B (billed per training token, hard 4 h cap)
  3. post     a small CPU VM: tuned checkpoint -> GGUF Q4_K_M + CPU eval vs base Qwen3-8B, Qwen2.5-7B and the current
              LumiChat; writes progress.json / eval.json to the bucket and deletes itself (maxRunDuration backstop)
  4. install  only if the new model wins: download the GGUF, register LumiChat-vN, make it Lumi's brain

State lives in data/lumi/cloud_v2.json and the watcher resumes after a backend restart. It is NOT a JobManager job,
so hours of cloud work never block a hotfix deploy; only the short local download/register step is a job.
Auth: Application Default Credentials (the project owner), never the bucket's storage-only service-account key."""
from __future__ import annotations

import json
import random
import threading
import time
import urllib.parse
from pathlib import Path

ASSETS = Path(__file__).with_name("cloud_assets")
BASE_MODEL = "qwen/qwen3@qwen3-8b"
USD_PER_M_TOKENS = 4.18            # Vertex open-model tuning, Qwen3-8B, per 1M training tokens (x epochs)
VM_TYPES = {"n2-standard-8": 0.389, "n2-standard-4": 0.194, "e2-standard-8": 0.268}
DISK_GB, DISK_USD_GB_MONTH = 150, 0.10
MAX_USD = 10.0                     # refuse to start a run estimated above this
HARD_CAP_H = 4.0                   # per cloud run (tuning job, and separately the post-process VM)
CHARS_PER_TOKEN = 4.46             # measured on managed_base.jsonl (Qwen3 tokenizer)
STAGES = [("data", "Build + upload training data"), ("tune", "Vertex tuning: Qwen3-8B"),
          ("post", "GGUF export + eval VM"), ("install", "Download, register, promote")]
ACTIVE = ("data", "tune", "post", "install")


def _now() -> float:
    return time.time()


class CloudPipeline:
    def __init__(self, ctx):
        self.ctx = ctx
        self.f = Path(ctx.paths.root) / "lumi" / "cloud_v2.json"
        self._lock = threading.RLock()
        self._thread = None
        self._stop = threading.Event()

    # ------------------------------------------------------------------ state
    def state(self) -> dict:
        try:
            return json.loads(self.f.read_text("utf-8")) if self.f.exists() else {}
        except Exception:
            return {}

    def _save(self, **k) -> dict:
        with self._lock:
            d = self.state()
            d.update(k)
            d["updated"] = _now()
            tmp = self.f.with_suffix(".tmp")
            tmp.write_text(json.dumps(d, indent=1, ensure_ascii=False), "utf-8")
            tmp.replace(self.f)
            return d

    def _log(self, msg: str) -> None:
        d = self.state()
        self._save(log=(d.get("log") or [])[-60:] + [time.strftime("%H:%M:%S ") + msg])

    def settings(self) -> dict:
        d = self.state().get("settings") or {}
        return {"region": d.get("region", "us-central1"), "zone": d.get("zone", "us-central1-a"),
                "vm": d.get("vm", "n2-standard-8"), "epochs": int(d.get("epochs", 1)), "stream_repeat": int(d.get("stream_repeat", 3)),
                "max_usd": float(d.get("max_usd", MAX_USD)), "bucket": d.get("bucket") or self.state().get("bucket") or ""}

    # ------------------------------------------------------------------ Google Cloud plumbing (ADC)
    def _h(self, extra=None) -> dict:
        from ..gcp.features import adc_token
        h = {"Authorization": f"Bearer {adc_token()}"}
        h.update(extra or {})
        return h

    def _s(self):
        import requests
        if not hasattr(self, "_sess"):
            self._sess = requests.Session()
        return self._sess

    def project(self) -> str:
        from ..gcp.features import FeatureStore
        return FeatureStore(self.ctx.paths.root).project

    def bucket(self) -> str:
        b = self.settings()["bucket"]
        if b:
            return b
        from ..storage.api import tiers_for
        b = tiers_for(self.ctx).blob().bucket
        self._save(bucket=b)
        return b

    def gcs_get(self, key: str):
        r = self._s().get(f"https://storage.googleapis.com/storage/v1/b/{self.bucket()}/o/{urllib.parse.quote(key, safe='')}",
                          params={"alt": "media"}, headers=self._h(), timeout=120)
        if r.status_code == 404:
            return None
        r.raise_for_status()
        return r.content

    def gcs_put(self, key: str, data: bytes, ctype="application/octet-stream") -> None:
        r = self._s().post(f"https://storage.googleapis.com/upload/storage/v1/b/{self.bucket()}/o",
                           params={"uploadType": "media", "name": key}, data=data,
                           headers=self._h({"Content-Type": ctype}), timeout=600)
        r.raise_for_status()

    def gcs_list(self, prefix: str) -> list[dict]:
        out, tok = [], None
        while True:
            p = {"prefix": prefix, "fields": "items(name,size),nextPageToken"}
            if tok:
                p["pageToken"] = tok
            r = self._s().get(f"https://storage.googleapis.com/storage/v1/b/{self.bucket()}/o", params=p,
                              headers=self._h(), timeout=60)
            r.raise_for_status()
            j = r.json()
            out += j.get("items", [])
            tok = j.get("nextPageToken")
            if not tok:
                return out

    def gcs_download(self, key: str, dest: Path, on=None) -> None:
        part = dest.with_name(dest.name + ".lumi-dl")
        have = part.stat().st_size if part.exists() else 0
        url = f"https://storage.googleapis.com/storage/v1/b/{self.bucket()}/o/{urllib.parse.quote(key, safe='')}?alt=media"
        with self._s().get(url, headers=self._h({"Range": f"bytes={have}-"} if have else None), stream=True, timeout=3600) as r:
            if r.status_code == 200:
                have = 0
            elif r.status_code != 206:
                r.raise_for_status()
            with open(part, "ab" if have else "wb") as fh:
                got = have
                for b in r.iter_content(4 << 20):
                    fh.write(b)
                    got += len(b)
                    if on:
                        on(got)
        part.replace(dest)

    def _api(self, method: str, url: str, body=None) -> dict:
        r = self._s().request(method, url, json=body, headers=self._h(), timeout=120)
        try:
            j = r.json()
        except Exception:
            j = {"raw": r.text[:300]}
        if r.status_code >= 400:
            raise RuntimeError(f"{r.status_code}: {(j.get('error') or {}).get('message') or j}"[:400])
        return j

    def _aip(self) -> str:
        reg = self.state().get("tune_region") or self.settings()["region"]
        return f"https://{reg}-aiplatform.googleapis.com/v1beta1"

    # ------------------------------------------------------------------ data
    def _stream_rows(self) -> list[dict]:
        """Lumi's cleaned stream rows. private_only.jsonl is never read here (it stays out of the stream model)."""
        f = Path(self.ctx.paths.root) / "lumi" / "datasets" / "v2" / "stream_train.jsonl"
        rows, seen = [], set()
        if f.exists():
            for line in f.read_text("utf-8").splitlines():
                try:
                    r = json.loads(line)
                except Exception:
                    continue
                if r.get("tag") == "private" or r.get("private"):
                    continue
                msgs = [{"role": m["role"], "content": m.get("content") or ""} for m in r.get("messages", [])
                        if m.get("role") in ("system", "user", "assistant")]
                if not msgs or msgs[-1]["role"] != "assistant":
                    continue
                k = json.dumps(msgs, ensure_ascii=False)
                if k not in seen:
                    seen.add(k)
                    rows.append({"messages": msgs})
        return rows

    def _base_meta(self) -> dict:
        b = self.gcs_get("datasets/lumichat_v2/managed_base.meta.json")
        if b is None:
            raise RuntimeError("datasets/lumichat_v2/managed_base.jsonl is missing from the bucket")
        return json.loads(b)

    def estimate(self) -> dict:
        s = self.settings()
        meta = self._base_meta()
        stream = self._stream_rows()
        st_tok = int(sum(len(json.dumps(r["messages"], ensure_ascii=False)) for r in stream) * s["stream_repeat"] / CHARS_PER_TOKEN)
        tokens = (meta["tokens"] + st_tok) * s["epochs"]
        tune_usd = tokens / 1e6 * USD_PER_M_TOKENS
        vm_h = 2.5
        vm_usd = vm_h * VM_TYPES.get(s["vm"], 0.4) + DISK_GB * DISK_USD_GB_MONTH * vm_h / 730
        return {"rows": meta["rows"] + len(stream) * s["stream_repeat"], "stream_rows": len(stream),
                "base_rows": meta["rows"], "tokens": tokens, "epochs": s["epochs"], "tune_usd": round(tune_usd, 2),
                "vm_hours": vm_h, "vm_usd": round(vm_usd, 2), "total_usd": round(tune_usd + vm_usd, 2),
                "max_usd": s["max_usd"], "sources": meta.get("by_source"), "base_model": "Qwen3-8B (Apache-2.0)"}

    # ------------------------------------------------------------------ control
    def active(self) -> bool:
        return self.state().get("stage") in ACTIVE

    def start(self, settings: dict | None = None) -> dict:
        with self._lock:
            if self.active():
                raise RuntimeError(f"a cloud run is already in progress ({self.state().get('run')})")
            if settings:
                self._save(settings={**(self.state().get("settings") or {}), **settings})
            est = self.estimate()
            if est["total_usd"] > est["max_usd"]:
                raise RuntimeError(f"estimated ${est['total_usd']:.2f} is above the ${est['max_usd']:.0f} per-run cap")
            run = time.strftime("v2-%Y%m%d-%H%M%S")
            old = self.state()
            self.f.write_text(json.dumps({"settings": old.get("settings") or {}, "bucket": old.get("bucket", ""),
                                          "history": (old.get("history") or [])[-20:] + ([self._summary(old)] if old.get("run") else [])}))
            self._save(run=run, stage="data", started=_now(), estimate=est, log=[], error="", stage_t={"data": _now()})
            self._log(f"run {run}: ~{est['tokens'] / 1e6:.2f}M tokens, est ${est['total_usd']:.2f}")
        self.resume()
        return self.status()

    def adopt(self, job: str, run: str, tune_region: str, est: dict, submitted: float) -> dict:
        """Take over a tuning job that was submitted by hand (first LumiChat-v2 run)."""
        if self.active():
            raise RuntimeError("a cloud run is already in progress")
        self._save(run=run, stage="tune", started=submitted, tune_job=job, tune_region=tune_region, estimate=est,
                   error="", log=[], stage_t={"data": submitted, "tune": submitted})
        self._log(f"adopted tuning job {job.rsplit('/', 1)[-1]}")
        self.resume()
        return self.status()

    def cancel(self) -> dict:
        d = self.state()
        self._stop.set()
        errs = []
        if d.get("stage") == "tune" and d.get("tune_job"):
            try:
                self._api("POST", f"{self._aip()}/{d['tune_job']}:cancel", {})
            except Exception as e:
                errs.append(str(e))
        if d.get("vm"):
            try:
                self._delete_vm(d["vm"])
            except Exception as e:
                errs.append(str(e))
        self._save(stage="cancelled", ended=_now(), error="; ".join(errs))
        self._log("cancelled by user")
        return self.status()

    def resume(self) -> None:
        if not self.active():
            return
        if self._thread and self._thread.is_alive():
            return
        self._stop.clear()
        self._thread = threading.Thread(target=self._loop, daemon=True, name="lumi-cloud-v2")
        self._thread.start()

    # ------------------------------------------------------------------ the stage machine
    def _loop(self) -> None:
        while not self._stop.is_set():
            d = self.state()
            st = d.get("stage")
            if st not in ACTIVE:
                return
            try:
                nxt = getattr(self, f"_step_{st}")(d)
                if nxt and nxt != st:
                    t = d.get("stage_t") or {}
                    t[nxt] = _now()
                    self._save(stage=nxt, stage_t=t)
                    if nxt not in ACTIVE:
                        self._save(ended=_now())
                    continue
                self._save(net_error="")
            except Exception as e:                # network blips etc: keep watching, but surface the error
                n = int(d.get("net_errors") or 0) + 1
                self._save(net_errors=n, net_error=f"{type(e).__name__}: {e}"[:400])
                if st in ("data",) or n > 60:
                    self._save(stage="failed", error=f"{st}: {type(e).__name__}: {e}"[:400], ended=_now())
                    self._log(f"failed in {st}: {e}")
                    return
            self._stop.wait(60 if st in ("tune", "post") else 2)

    def _step_data(self, d: dict) -> str:
        s, run = self.settings(), d["run"]
        base = self.gcs_get("datasets/lumichat_v2/managed_base.jsonl")
        if base is None:
            raise RuntimeError("managed_base.jsonl missing in the bucket")
        rows = [json.loads(x) for x in base.decode("utf-8").splitlines() if x.strip()]
        stream = self._stream_rows()
        rows += stream * s["stream_repeat"]
        random.Random(run).shuffle(rows)
        key = f"datasets/lumichat_v2/runs/{run}/managed_train.jsonl"
        self.gcs_put(key, "\n".join(json.dumps(r, ensure_ascii=False) for r in rows).encode("utf-8") + b"\n", "application/jsonl")
        self.gcs_put(f"datasets/lumichat_v2/runs/{run}/manifest.json", json.dumps(
            {"run": run, "rows": len(rows), "stream_rows_unique": len(stream), "stream_repeat": s["stream_repeat"],
             "private_only_included": False, "base": "datasets/lumichat_v2/managed_base.jsonl",
             "licenses": "datasets/lumichat_v2/sources.json"}, indent=1).encode(), "application/json")
        self._log(f"uploaded {len(rows)} rows ({len(stream)} Lumi stream x{s['stream_repeat']}, private-only excluded)")
        body = {"baseModel": BASE_MODEL, "tunedModelDisplayName": f"lumichat-{run}",
                "supervisedTuningSpec": {"trainingDatasetUri": f"gs://{self.bucket()}/{key}",
                                         "validationDatasetUri": f"gs://{self.bucket()}/datasets/lumichat_v2/managed_val.jsonl",
                                         "hyperParameters": {"epochCount": str(s["epochs"])}, "tuningMode": "TUNING_MODE_FULL"},
                "outputUri": f"gs://{self.bucket()}/models/lumi/tuning/{run}", "labels": {"app": "lumiai", "run": run.lower()}}
        self._save(tune_region=s["region"])
        j = self._api("POST", f"{self._aip()}/projects/{self.project()}/locations/{s['region']}/tuningJobs", body)
        self._save(tune_job=j["name"], tune_submitted=_now())
        self._log(f"tuning job submitted: {j['name'].rsplit('/', 1)[-1]}")
        return "tune"

    def _step_tune(self, d: dict) -> str | None:
        j = self._api("GET", f"{self._aip()}/{d['tune_job']}")
        stt = j.get("state", "")
        stats = ((j.get("tuningDataStats") or {}).get("supervisedTuningDataStats") or {})
        info = {"state": stt, "start": j.get("startTime"), "end": j.get("endTime"), "output": j.get("outputUri"),
                "examples": stats.get("tuningDatasetExampleCount"), "billable_tokens": stats.get("totalBillableTokenCount")
                or stats.get("totalTuningCharacterCount"), "tuned_model": (j.get("tunedModel") or {}).get("model")}
        try:                                   # Vertex's own phase log: WAITING_FOR_QUOTA / CAPACITY / TRAINING ...
            raw = self.gcs_get(f"models/lumi/tuning/{d['run']}/oss_tuning_job_logs.txt") or b""
            lines = [x for x in raw.decode("utf-8", "replace").splitlines() if "FINE_TUNING_JOB_STATE_" in x]
            if lines:
                info["phase"] = lines[-1].split("FINE_TUNING_JOB_STATE_", 1)[1].split(" ")[0]
        except Exception:
            pass
        ph = info.get("phase") or ""
        if ph and "WAITING" not in ph and "PROCESSING" not in ph and not d.get("train_t"):
            self._save(train_t=_now())
            self._log(f"Vertex phase: {ph}")
        self._save(tune=info)
        if stt == "JOB_STATE_SUCCEEDED":
            ck = self._find_checkpoint(d, j)
            self._save(ckpt=ck)
            self._log(f"tuning finished; checkpoint {ck}")
            return "post"
        if stt in ("JOB_STATE_FAILED", "JOB_STATE_CANCELLED", "JOB_STATE_EXPIRED"):
            self._save(stage="failed", error=f"tuning {stt}: {(j.get('error') or {}).get('message', '')}"[:400], ended=_now())
            return None
        t0 = (d.get("stage_t") or {}).get("tune") or d.get("started") or _now()
        if _now() - t0 > HARD_CAP_H * 3600:
            self._api("POST", f"{self._aip()}/{d['tune_job']}:cancel", {})
            self._save(stage="failed", error=f"tuning hit the {HARD_CAP_H:.0f} h hard cap and was cancelled", ended=_now())
        return None

    def _find_checkpoint(self, d: dict, j: dict) -> str:
        pre = f"models/lumi/tuning/{d['run']}/"
        names = [o["name"] for o in self.gcs_list(pre)]
        dirs = {n.rsplit("/", 1)[0] for n in names if n.endswith("/config.json")}
        dirs = [x for x in dirs if any(n.startswith(x + "/") and n.endswith(".safetensors") for n in names)]
        if dirs:
            best = sorted(dirs, key=lambda x: ("final" not in x, "postprocess" not in x, len(x)))[0]
            return f"gs://{self.bucket()}/{best}"
        tm = (j.get("tunedModel") or {}).get("model")
        if tm:
            m = self._api("GET", f"{self._aip()}/{tm}")
            if m.get("artifactUri"):
                return m["artifactUri"].rstrip("/")
        raise RuntimeError(f"no tuned checkpoint found under gs://{self.bucket()}/{pre}")

    # ---- post-process VM
    def _vm_url(self, name="") -> str:
        z = self.settings()["zone"]
        return f"https://compute.googleapis.com/compute/v1/projects/{self.project()}/zones/{z}/instances" + (f"/{name}" if name else "")

    def _create_vm(self, d: dict) -> str:
        s = self.settings()
        name = f"lumi-post-{d['run'].lower().replace('_', '-')}-{int(d.get('vm_tries') or 0)}"[:60]
        for f in ("lumi_postprocess.py",):
            self.gcs_put(f"models/lumi/vertex/{f}", (ASSETS / f).read_bytes(), "text/x-python")
        project_num_sa = "default"
        body = {"name": name, "machineType": f"zones/{s['zone']}/machineTypes/{s['vm']}",
                "labels": {"app": "lumiai", "run": d["run"].lower()},
                "disks": [{"boot": True, "autoDelete": True, "initializeParams": {
                    "sourceImage": "projects/debian-cloud/global/images/family/debian-12", "diskSizeGb": str(DISK_GB),
                    "diskType": f"zones/{s['zone']}/diskTypes/pd-balanced"}}],
                "networkInterfaces": [{"network": "global/networks/default", "accessConfigs": [{"type": "ONE_TO_ONE_NAT", "name": "nat"}]}],
                "serviceAccounts": [{"email": project_num_sa, "scopes": ["https://www.googleapis.com/auth/devstorage.read_write",
                                                                           "https://www.googleapis.com/auth/compute"]}],
                "scheduling": {"maxRunDuration": {"seconds": str(int(HARD_CAP_H * 3600))}, "instanceTerminationAction": "DELETE",
                               "automaticRestart": False, "onHostMaintenance": "TERMINATE"},
                "metadata": {"items": [{"key": "startup-script", "value": (ASSETS / "lumi_vm_startup.sh").read_text()},
                                       {"key": "lumi-bucket", "value": self.bucket()}, {"key": "lumi-run", "value": d["run"]},
                                       {"key": "lumi-ckpt", "value": d["ckpt"]}]}}
        self._api("POST", self._vm_url(), body)
        self._save(vm=name, vm_started=_now(), vm_tries=int(d.get("vm_tries") or 0) + 1, vm_type=s["vm"])
        self._log(f"post-process VM {name} ({s['vm']}) started")
        return name

    def _delete_vm(self, name: str) -> None:
        r = self._s().delete(self._vm_url(name), headers=self._h(), timeout=60)
        if r.status_code not in (200, 404):
            r.raise_for_status()

    def _vm_status(self, name: str) -> str | None:
        r = self._s().get(self._vm_url(name), headers=self._h(), timeout=60)
        if r.status_code == 404:
            return None
        r.raise_for_status()
        return r.json().get("status")

    def _vm_seconds(self, d: dict) -> float:
        return float(d.get("vm_seconds_done") or 0) + ((_now() - d["vm_started"]) if d.get("vm") and d.get("vm_started") else 0)

    def _step_post(self, d: dict) -> str | None:
        out = f"models/lumi/v2/{d['run']}"
        if not d.get("vm"):
            self._create_vm(d)
            return None
        raw = self.gcs_get(f"{out}/progress.json")
        prog = json.loads(raw) if raw else {}
        self._save(post=prog)
        vm_state = self._vm_status(d["vm"])
        if prog.get("stage") == "done":
            ev = json.loads(self.gcs_get(f"{out}/eval.json") or b"{}")
            if vm_state:
                self._delete_vm(d["vm"])
            self._save(eval=ev, vm="", vm_seconds_done=self._vm_seconds(d))
            dec = self._decide(ev)
            self._save(decision=dec)
            self._log(("v2 wins -> installing: " if dec["promote"] else "kept the current brain: ") + dec["reason"])
            return "install" if dec["promote"] else "done"
        if prog.get("stage") == "failed":
            if vm_state:
                self._delete_vm(d["vm"])
            self._save(stage="failed", error=f"post-process: {prog.get('error')}", vm="", vm_seconds_done=self._vm_seconds(d), ended=_now())
            return None
        if vm_state in (None, "TERMINATED", "STOPPED"):        # preempted / hit maxRunDuration / died: retry once
            self._save(vm_seconds_done=self._vm_seconds(d), vm="")
            if int(d.get("vm_tries") or 0) >= 2:
                self._save(stage="failed", error="post-process VM ended twice without finishing", ended=_now())
            return None
        if _now() - float(d.get("vm_started") or _now()) > HARD_CAP_H * 3600 + 300:
            self._delete_vm(d["vm"])
        return None

    @staticmethod
    def _decide(ev: dict) -> dict:
        """Promote v2 only if it beats every baseline on tool calls and identity, and isn't worse than base Qwen3-8B
        on held-out perplexity."""
        v2 = ev.get("LumiChat-v2") or {}
        others = {k: v for k, v in ev.items() if k != "LumiChat-v2"}
        if not v2 or not others:
            return {"promote": False, "reason": "no eval results"}
        why = []
        for k, v in others.items():
            if v2.get("tool_exact_acc", 0) < v.get("tool_exact_acc", 0):
                why.append(f"tool accuracy {v2.get('tool_exact_acc')} < {k} {v.get('tool_exact_acc')}")
            if v2.get("identity_score", 0) < v.get("identity_score", 0):
                why.append(f"identity {v2.get('identity_pass')} < {k} {v.get('identity_pass')}")
        b3 = (ev.get("base:Qwen/Qwen3-8B") or {}).get("perplexity")
        if b3 and v2.get("perplexity") and v2["perplexity"] > b3:
            why.append(f"held-out perplexity {v2['perplexity']} > base Qwen3-8B {b3}")
        return {"promote": not why, "reason": "; ".join(why) or
                f"tool {v2.get('tool_exact_acc')}, identity {v2.get('identity_pass')}, ppl {v2.get('perplexity')} beat all baselines"}

    # ---- local install (short job)
    def _step_install(self, d: dict) -> str | None:
        if d.get("installed"):
            return "done"
        if d.get("install_error"):
            self._save(stage="failed", error=d["install_error"], ended=_now())
            return None
        jid = d.get("install_job")
        j = self.ctx.jobs.get(jid) if jid else None
        if j is not None:
            if j.status in ("queued", "running"):
                return None
            if j.status == "done":
                return "done" if self.state().get("installed") else None
            self._save(install_error=self.state().get("install_error") or j.error or "install job cancelled")
            return None
        job = self.ctx.jobs.submit("download", f"install LumiChat {d['run']} from the cloud", self._install)
        self._save(install_job=job.id)
        return None

    def _install(self, progress) -> dict:
        import shutil
        d = self.state()
        out = f"models/lumi/v2/{d['run']}"
        gg = (d.get("post") or {}).get("gguf") or {}
        size = int(gg.get("bytes") or 5_100_000_000)
        L = self.ctx.lumi()
        stage_dir = Path(self.ctx.paths.root) / "lumi" / "cloud_dl" / d["run"]
        stage_dir.mkdir(parents=True, exist_ok=True)
        free = shutil.disk_usage(stage_dir).free
        have = (stage_dir / "lumichat-v2-q4_k_m.gguf.lumi-dl")
        need = size - (have.stat().st_size if have.exists() else 0) + 1_500_000_000
        if free < need:
            msg = (f"not enough disk on this Mac: the GGUF needs {size / 1e9:.1f} GB (+1.5 GB headroom), only {free / 1e9:.1f} GB "
                   f"free. It is safe in gs://{self.bucket()}/{out}/ - free some space and press Install again.")
            self._save(install_error=msg)
            raise RuntimeError(msg)
        progress.stage("downloading LumiChat GGUF", size)
        dest = stage_dir / "lumichat-v2-q4_k_m.gguf"
        if not dest.exists():
            self.gcs_download(f"{out}/{dest.name}", dest, on=lambda n: progress(min(n, size)))
        if gg.get("sha256"):
            import hashlib
            progress.stage("verifying sha256")
            h = hashlib.sha256()
            with open(dest, "rb") as fh:
                for b in iter(lambda: fh.read(8 << 20), b""):
                    h.update(b)
            if h.hexdigest() != gg["sha256"]:
                dest.unlink()
                raise RuntimeError("downloaded GGUF failed its sha256 check (deleted the partial copy; press Install again)")
        (stage_dir / "cloud_eval.json").write_text(json.dumps(d.get("eval") or {}, indent=1))
        progress.stage("registering")
        from .families import family
        b = family("LumiChat").base("qwen3-8b")
        ev = (d.get("eval") or {}).get("LumiChat-v2") or {}
        tune = d.get("tune") or {}
        metrics = {"cloud_eval": {k: {x: v.get(x) for x in ("perplexity", "tool_exact_acc", "tool_name_acc", "identity_pass")}
                                  for k, v in (d.get("eval") or {}).items()},
                   "heldout_perplexity_cloud": ev.get("perplexity"), "tool_exact_acc": ev.get("tool_exact_acc"),
                   "identity_pass": ev.get("identity_pass"), "method": "full", "tuning_examples": tune.get("examples")}
        mv = L.registry.register("LumiChat", base=b.key, base_repo=b.repo, method="full",
                                 files={"gguf": dest, "cloud_eval": stage_dir / "cloud_eval.json"},
                                 dataset={"rows": (d.get("estimate") or {}).get("rows"), "private_only_included": False,
                                          "bucket_manifest": f"gs://{self.bucket()}/datasets/lumichat_v2/runs/{d['run']}/manifest.json"},
                                 metrics=metrics, training={"run": d["run"], "tuning_job": d.get("tune_job"), "epochs":
                                                            (d.get("estimate") or {}).get("epochs"), "base_model": BASE_MODEL},
                                 compute="cloud:Vertex AI managed tuning (Qwen3-8B full) + CPU VM export",
                                 base_license=b.license, non_commercial=b.non_commercial, extra={"parent": ""}, activate=False)
        from . import catalog
        L.registry.set_active("LumiChat", mv.name)
        sel_err = ""
        try:
            catalog.set_selection(self.ctx, L, "chat", f"lumi:{mv.name}")
        except Exception as e:
            sel_err = str(e)
        hist_f = L.root / "promotions.json"
        hist = json.loads(hist_f.read_text()) if hist_f.exists() else []
        hist.append({"t": _now(), "name": mv.name, "promoted": True, "source": "cloud_eval", "decision": d.get("decision"),
                     **({"select_error": sel_err} if sel_err else {})})
        hist_f.write_text(json.dumps(hist, indent=1))
        try:
            shutil.rmtree(stage_dir, ignore_errors=True)
        except Exception:
            pass
        self._save(installed=mv.name)
        self._log(f"registered + promoted {mv.name}")
        return {"version": mv.name}

    def install_again(self) -> dict:
        d = self.state()
        if d.get("stage") not in ("failed",) or not d.get("install_error"):
            raise RuntimeError("nothing to install")
        self._save(stage="install", install_error="", install_job="", error="")
        self.resume()
        return self.status()

    # ------------------------------------------------------------------ status for the UI
    def _summary(self, d: dict) -> dict:
        return {k: d.get(k) for k in ("run", "stage", "started", "ended", "error", "installed", "decision")} | {"cost": self._cost(d)}

    def _cost(self, d: dict) -> dict:
        est = d.get("estimate") or {}
        tune = d.get("tune") or {}
        bt = tune.get("billable_tokens")
        tune_usd = (int(bt) * (est.get("epochs") or 1) / 1e6 * USD_PER_M_TOKENS) if bt and str(bt).isdigit() else est.get("tune_usd")
        vm_h = self._vm_seconds(d) / 3600
        vm_usd = vm_h * VM_TYPES.get(d.get("vm_type") or "n2-standard-8", 0.4) + DISK_GB * DISK_USD_GB_MONTH * vm_h / 730
        return {"estimate_usd": est.get("total_usd"), "tune_usd": round(tune_usd or 0, 2), "vm_usd": round(vm_usd, 2),
                "vm_hours": round(vm_h, 2), "so_far_usd": round((tune_usd or 0) * (d.get("stage") not in ("data",)) + vm_usd, 2),
                "note": "list prices; the billing console is the source of truth"}

    def status(self) -> dict:
        d = self.state()
        st = d.get("stage") or "idle"
        order = [k for k, _ in STAGES]
        t = d.get("stage_t") or {}
        stages = []
        for k, label in STAGES:
            pct, detail = 0.0, ""
            if st in order and order.index(k) < order.index(st) or (st == "done" and k in t):
                pct = 100.0
            elif k == st:
                el = _now() - (t.get(k) or _now())
                if k == "data":
                    pct, detail = 50.0, "mixing + uploading"
                elif k == "tune":
                    tune = d.get("tune") or {}
                    tok = (d.get("estimate") or {}).get("tokens") or 1.5e6
                    exp_s = 600 + tok / 1e6 * 1800             # model load + ~30 min per 1M tokens on Vertex
                    ph = (tune.get("phase") or "").lower().replace("_", " ")
                    if d.get("train_t"):
                        tel = _now() - d["train_t"]
                        pct = 5 + min(90.0, 90 * tel / exp_s)
                        detail = f"{ph or 'training'} · {round(tel / 60)} of ~{round(exp_s / 60)} min (time-based estimate)"
                    else:
                        pct = 3.0
                        detail = f"{ph or (tune.get('state') or 'submitting').replace('JOB_STATE_', '').lower()} · {round(el / 60)} min" \
                                 " (queued at Vertex; per-token billing, nothing charged while waiting)"
                elif k == "post":
                    p = d.get("post") or {}
                    steps = ["installing tools", "downloading tuned checkpoint", "converting to GGUF", "quantizing Q4_K_M",
                             "uploading GGUF", "downloading baselines", "evaluating LumiChat-v2", "evaluating base:Qwen/Qwen3-8B",
                             "evaluating base:Qwen/Qwen2.5-7B-Instruct", "evaluating LumiChat-v1", "done"]
                    cur = p.get("stage") or "booting VM"
                    pct = 100 * (steps.index(cur) + 0.5) / len(steps) if cur in steps else 2.0
                    detail = f"{cur} · VM {round(el / 60)} min"
                elif k == "install":
                    j = self.ctx.jobs.get(d["install_job"]) if d.get("install_job") and hasattr(self.ctx.jobs, "get") else None
                    jd = j.to_dict() if j is not None and hasattr(j, "to_dict") else {}
                    pct = float(jd.get("percent") or 0)
                    detail = jd.get("stage") or "starting"
            elif st in ("failed", "cancelled") and k in t and order.index(k) == max(order.index(x) for x in t if x in order):
                detail = st
            stages.append({"key": k, "label": label, "pct": round(pct, 1), "detail": detail})
        try:
            est = self.estimate() if st not in ACTIVE else d.get("estimate")
        except Exception as e:
            est = {"error": str(e)}
        return {"stage": st, "run": d.get("run"), "active": st in ACTIVE, "stages": stages, "started": d.get("started"),
                "ended": d.get("ended"), "error": d.get("error") or d.get("install_error"), "net_error": d.get("net_error"),
                "estimate": est, "cost": self._cost(d) if d.get("run") else None, "eval": d.get("eval"),
                "decision": d.get("decision"), "installed": d.get("installed"), "log": (d.get("log") or [])[-12:],
                "tune": d.get("tune"), "history": (d.get("history") or [])[-5:], "hard_cap_hours": HARD_CAP_H,
                "can_install": bool(d.get("install_error"))}


_PIPE = None
_PIPE_LOCK = threading.Lock()


def pipeline(ctx) -> CloudPipeline:
    global _PIPE
    with _PIPE_LOCK:
        if _PIPE is None:
            _PIPE = CloudPipeline(ctx)
            try:
                _PIPE.resume()
            except Exception:
                pass
        return _PIPE
