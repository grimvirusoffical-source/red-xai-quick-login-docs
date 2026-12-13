"""Lumi model families: audio slicing/analysis, data quality, registry, training harness, routing, switcher,
compare/history, planner, recipes. Real model weights are never loaded here (tiny smoke scripts cover that)."""
import json
import math
import zipfile
from pathlib import Path

import numpy as np
import pytest
from conftest import FakeProgress

SR = 32000
WORDS = ("phonk drill trap kick snare hihat cowbell bass synth pad melody chord tempo swing groove sample chop vocal "
         "reverb delay sidechain compressor mixing mastering loudness stereo width arrangement verse hook bridge intro "
         "outro drop riser texture vinyl crackle tape saturation distortion filter envelope attack release").split()


def VARIED(seed: int, n: int = 160) -> str:
    """Natural-ish varied prose (passes the repetition / length filters)."""
    rng = np.random.default_rng(seed)
    sents = []
    for _ in range(n // 8):
        w = list(rng.choice(WORDS, 7))
        sents.append(f"The {w[0]} and the {w[1]} shape the {w[2]} while a {w[3]} adds {w[4]} to the {w[5]} {w[6]}.")
    return " ".join(sents)


def beat(bpm=120.0, seconds=45.0, sr=SR, freq=220.0):
    """Kick-like clicks on every beat + a sustained A-minor-ish tone so slicing / BPM / key have something real."""
    t = np.arange(int(seconds * sr)) / sr
    y = 0.15 * (np.sin(2 * np.pi * freq * t) + 0.6 * np.sin(2 * np.pi * freq * 1.189 * t) + 0.5 * np.sin(2 * np.pi * freq * 1.498 * t))
    period = 60.0 / bpm
    for k in range(int(seconds / period)):
        i = int(k * period * sr)
        n = min(len(y) - i, int(0.06 * sr))
        y[i:i + n] += 0.8 * np.exp(-np.arange(n) / (0.01 * sr)) * np.sin(2 * np.pi * 60 * np.arange(n) / sr)
    return (y / np.abs(y).max() * 0.8).astype(np.float32)


# ------------------------------------------------------------------ audio data
def test_plan_slices_and_snap():
    from toxicai.lumi.audio_data import plan_slices, snap_boundaries
    for total in (12, 30, 31, 47, 95, 200):
        sl = plan_slices(total)
        assert all(10 - 1e-6 <= d <= 30 + 1e-6 for _, d in sl), (total, sl)
        assert abs(sum(d for _, d in sl) - total) < 1e-2
    assert plan_slices(4) == [(0.0, 4)] or plan_slices(4)[0][1] == pytest.approx(4)
    y = beat(seconds=47)
    snapped = snap_boundaries(y, SR, plan_slices(47))
    assert all(9 <= d <= 31.6 for _, d in snapped)
    assert snapped[0][0] == 0


def test_bpm_and_key_estimates():
    from toxicai.lumi.audio_data import estimate_bpm, estimate_key
    for bpm in (90, 120, 140):
        est, conf = estimate_bpm(beat(bpm, 20), SR)
        assert est is not None and abs(est - bpm) < 2.5, (bpm, est)
    t = np.arange(SR * 6) / SR
    c_major = sum(np.sin(2 * np.pi * f * t) for f in (261.63, 329.63, 392.0, 523.25))
    key, _ = estimate_key(c_major.astype(np.float32), SR)
    assert key == "C major"


def test_ingest_audio_slices_captions_dedupes(ctx, tmp_path):
    from toxicai.lumi.audio_data import write_wav
    src = write_wav(tmp_path / "phonk_beat.wav", beat(140, 47), SR)
    lumi = ctx.lumi()
    r = lumi.ingest_audio(src, hint="phonk beat")
    assert r["clips"] == 2 and r["kind"] == "music"
    clips = lumi.store.clips()
    assert len(clips) == 2 and all(10 <= c["duration"] <= 31.6 for c in clips)
    assert all("bpm" in c["caption"].lower() or "140" in c["caption"] for c in clips)
    side = json.loads(Path(clips[0]["path"] + ".json").read_text())
    assert side["kind"] == "dataset_audio" and side["parent_file"] == "phonk_beat.wav" and side["bpm"]
    assert lumi.ingest_audio(src)["skipped"] == "duplicate"
    # an all-but-silent file is rejected by the quality filter (not turned into training clips)
    quiet = write_wav(tmp_path / "quiet.wav", (beat(100, 20) * 0.003).astype(np.float32), SR)
    q = lumi.ingest_audio(quiet)
    assert q.get("clips", 0) == 0


def test_short_sfx_kept_whole(ctx, tmp_path):
    from toxicai.lumi.audio_data import write_wav
    t = np.arange(int(SR * 1.2)) / SR
    boom = (np.exp(-t * 3) * np.sin(2 * np.pi * 50 * t) * 0.9).astype(np.float32)
    r = ctx.lumi().ingest_audio(write_wav(tmp_path / "boom.wav", boom, SR))
    assert r["clips"] == 1 and r["kind"] == "sfx"


def test_delay_pattern():
    from toxicai.lumi.train_audio import delay_pattern
    codes = np.arange(12).reshape(4, 3)            # K=4 codebooks, T=3 frames
    inp, lab = delay_pattern(codes, bos=99, pad=-1)
    assert inp.shape[0] == 4
    # codebook k is shifted right by k frames
    for k in range(4):
        row = list(lab[k])
        assert row[k:k + 3] == list(codes[k])


# ------------------------------------------------------------------ data quality
def test_image_quality_and_near_dups():
    from PIL import Image, ImageFilter
    from toxicai.lumi.quality import NearDupIndex, image_quality
    rng = np.random.default_rng(0)
    sharp = Image.fromarray(rng.integers(0, 255, (640, 512, 3), dtype=np.uint8))
    assert image_quality(sharp)["ok"]
    small = image_quality(sharp.resize((200, 160)))
    assert not small["ok"] and "too small" in small["reasons"][0]
    blurry = image_quality(sharp.filter(ImageFilter.GaussianBlur(12)))
    assert not blurry["ok"] and any("blurry" in r for r in blurry["reasons"])
    idx = NearDupIndex()
    h = image_quality(sharp)["dhash"]
    idx.add(h)
    assert idx.seen(image_quality(sharp.resize((600, 480)))["dhash"])    # resized copy = near-dup
    other = Image.fromarray(rng.integers(0, 255, (640, 512, 3), dtype=np.uint8))
    assert not idx.seen(image_quality(other)["dhash"])


def test_audio_and_text_quality():
    from toxicai.lumi.quality import audio_quality, detect_language, repeated_lines, strip_boilerplate, text_quality
    assert audio_quality(beat(120, 12), SR)["ok"]
    assert not audio_quality(np.zeros(SR * 12, np.float32), SR)["ok"]
    clipped = np.clip(beat(120, 12) * 20, -1, 1)
    assert any("clipped" in r for r in audio_quality(clipped, SR)["reasons"])
    assert detect_language("The quick brown fox is jumping over the lazy dog and it was not tired at all.")[0] == "en"
    assert detect_language("これは日本語の文章です。アニメが好きです。")[0] == "ja"
    page = "Home | About | Blog | Contact\nAccept all cookies\nThe real article text explains how drill beats use sliding 808s.\n© 2026 Site"
    clean = strip_boilerplate(page)
    assert "cookies" not in clean and "Home |" not in clean and "sliding 808s" in clean
    common = repeated_lines(["menu line\nA", "menu line\nB", "menu line\nC"])
    assert "menu line" in common
    tq = text_quality("short", ["en"])
    assert not tq["ok"]
    long_ja = "これは日本語の文章です。" * 30
    assert not text_quality(long_ja, ["en"])["ok"] and text_quality(long_ja, ["ja"])["ok"]


# ------------------------------------------------------------------ text datasets
def test_text_chunks_heldout_and_chat_dataset(ctx, tmp_path):
    from toxicai.lumi.text_data import chunk_text, is_heldout, pack, parse_chat_jsonl
    text = "\n\n".join(f"Paragraph {i} " + "about phonk production and mixing. " * 12 for i in range(20))
    chunks = chunk_text(text, max_chars=1000)
    assert all(len(c) <= 1100 for c in chunks) and len(chunks) > 5
    assert is_heldout("00000000" + "f" * 56) and not is_heldout("00000001" + "f" * 56)
    conv = parse_chat_jsonl('{"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"yo"}]}\n'
                            '{"prompt":"a","response":"b"}\n{"instruction":"c","output":"d"}\n')
    assert len(conv) == 3 and conv[1][-1] == {"role": "assistant", "content": "b"}
    packed = pack([([1] * 300, [1] * 300)] * 7, 1024)
    assert len(packed) == 3 and all(len(i) <= 1024 for i, _ in packed)
    lumi = ctx.lumi()
    for i in range(30):
        lumi.ingest_text(VARIED(i), source="user", title=f"d{i}")
    lumi.ingest_text('{"messages":[{"role":"user","content":"who are you"},{"role":"assistant","content":"LumiChat"}]}',
                     source="user", kind="chat")
    info = lumi._manifest("LumiChat", tmp_path / "chatds")[0]
    assert info["chat_samples"] == 1 and info["text_samples"] > 0 and info["items"] >= 30
    recs = [json.loads(l) for l in (tmp_path / "chatds" / "train.jsonl").read_text().splitlines() if l.strip()]
    first = next(r for r in recs if "messages" in r)
    assert first["messages"][0]["role"] == "system" and "LumiChat" in first["messages"][0]["content"]


def test_perplexity_and_cosine():
    from toxicai.lumi.metrics import cosine_score
    from toxicai.lumi.train_chat import perplexity_from_logits
    V = 5
    logits = np.full((4, V), -10.0)
    toks = [1, 2, 3, 4]
    for i in range(3):
        logits[i, toks[i + 1]] = 10.0            # perfect next-token predictions
    nll, n = perplexity_from_logits(logits, toks)
    assert n == 3 and math.exp(nll / n) == pytest.approx(1.0, abs=1e-3)
    assert cosine_score(np.array([1.0, 0]), np.array([1.0, 0])) == pytest.approx(100.0)   # CLIPScore scale
    assert cosine_score(np.array([1.0, 0]), np.array([0, 1.0])) == pytest.approx(0.0)
    assert cosine_score(np.array([1.0, 0]), np.array([-1.0, 0])) == 0.0


# ------------------------------------------------------------------ registry
def _art(tmp_path, name="lumi_lora.safetensors", data=b"x" * 10):
    p = tmp_path / name
    p.write_bytes(data)
    return p


def test_registry_versions_active_import(ctx, tmp_path):
    reg = ctx.lumi().registry
    v1 = reg.register("LumiImageGen", base="animagine-xl-3.1", base_repo="cagliostrolab/animagine-xl-3.1", method="lora",
                      files={"lora": _art(tmp_path)}, dataset={"items": 4, "hash": "h1"}, metrics={"final_loss": 0.1})
    v2 = reg.register("LumiImageGen", base="animagine-xl-3.1", base_repo="cagliostrolab/animagine-xl-3.1", method="lora",
                      files={"lora": _art(tmp_path)}, dataset={"items": 6, "hash": "h2"})
    assert (v1.name, v2.name) == ("LumiImageGen-v1", "LumiImageGen-v2")
    assert reg.active("LumiImageGen").name == "LumiImageGen-v2"
    reg.set_active("LumiImageGen", "LumiImageGen-v1")
    assert reg.active("LumiImageGen").name == "LumiImageGen-v1"
    meta = json.loads((v1.path / "model.json").read_text())
    assert meta["schema"] == "lumiai.model/v1" and meta["dataset"]["items"] == 4 and meta["created"]
    # cloud zip import renumbers + keeps provenance
    zp = tmp_path / "cloud.zip"
    with zipfile.ZipFile(zp, "w") as z:
        z.writestr("model.json", json.dumps({**meta, "name": "LumiImageGen-cloud", "version": 0,
                                             "artifacts": [{"kind": "lora", "path": "lumi_lora.safetensors", "bytes": 3}]}))
        z.writestr("lumi_lora.safetensors", b"abc")
    v3 = reg.import_zip(zp)
    assert v3.name == "LumiImageGen-v3" and v3.meta["imported_from"]["zip"] == "cloud.zip"
    # unsafe paths are refused
    evil = tmp_path / "evil.zip"
    with zipfile.ZipFile(evil, "w") as z:
        z.writestr("model.json", json.dumps({**meta, "artifacts": [{"kind": "lora", "path": "../../x", "bytes": 1}]}))
        z.writestr("../../escape.txt", "no")
    with pytest.raises(ValueError):
        reg.import_zip(evil)
    assert not (tmp_path.parent / "escape.txt").exists()
    assert reg.delete("LumiImageGen-v2") and reg.get("LumiImageGen-v2") is None


# ------------------------------------------------------------------ training harness
class FakeTrainer:
    total_steps = 10

    def __init__(self, cancel_at=None):
        self.cancel_at, self.loaded, self.steps = cancel_at, None, []

    def prepare(self, rep):
        pass

    def train_step(self, step):
        if self.cancel_at is not None and step == self.cancel_at:
            from toxicai.jobs import JobCancelled
            raise JobCancelled()
        self.steps.append(step)
        return 1.0 / (step + 1)

    def save_checkpoint(self, path):
        (Path(path) / "w.txt").write_text(str(len(self.steps)))

    def load_checkpoint(self, path):
        self.loaded = (Path(path) / "w.txt").read_text()

    def export(self, out, rep):
        f = Path(out) / "adapter"
        f.mkdir()
        (f / "adapter_model.safetensors").write_bytes(b"1")
        return {"files": {"adapter": f}, "method": "lora", "metrics": {"clips": 3}}

    def close(self):
        pass


def test_run_training_cancel_resume_register(ctx):
    from toxicai.jobs import JobCancelled
    from toxicai.lumi.runs import TrainingRun, list_runs, run_training
    lumi = ctx.lumi()
    run = TrainingRun.create(lumi.root / "runs", "LumiAudio", "musicgen-small", {"steps": 10}, {"items": 3})
    reg = lambda exp, r: lumi.registry.register("LumiAudio", base="musicgen-small", base_repo="facebook/musicgen-small",
                                                method="lora", files=exp["files"], metrics=exp["metrics"])
    prog = FakeProgress()
    with pytest.raises(JobCancelled):
        run_training(prog, run, FakeTrainer(cancel_at=6), reg, checkpoint_every=4)
    run = TrainingRun.load(lumi.root / "runs", run.id)
    assert run.status == "paused" and run.data["step"] == 6
    assert list_runs(lumi.root / "runs")[0].to_dict()["resumable"]
    t2 = FakeTrainer()
    prog2 = FakeProgress()
    res = run_training(prog2, run, t2, reg, checkpoint_every=4)
    assert t2.loaded is not None and t2.steps[0] == 6                  # resumed, not restarted
    assert ("LumiAudio: training", 10) in prog2.stages
    assert res["model"] == "LumiAudio-v1" and res["steps"] == 10
    v = lumi.registry.get("LumiAudio-v1")
    assert v.meta["metrics"]["final_loss"] is not None and v.artifact("adapter")
    assert not (run.path / "checkpoint").exists()


def test_progress_stage_start_resume_eta():
    """Resuming at step 50/100 starts the bar at 50% and the ETA baseline there (not at 0)."""
    from toxicai.jobs import Job, ProgressReporter
    job = Job(id="j", kind="train", title="t")
    rep = ProgressReporter(job)
    rep.stage("train", 100, start=50)
    assert job.done == 50 and job.percent == 50.0
    rep(60)
    assert job.done == 60


def test_manager_incremental_continue_target(ctx, tmp_path):
    lumi = ctx.lumi()
    assert lumi.continue_target("LumiChat", "qwen2.5-1.5b", "latest") is None
    ad = tmp_path / "adapter"
    ad.mkdir()
    (ad / "adapter_model.safetensors").write_bytes(b"1")
    v = lumi.registry.register("LumiChat", base="qwen2.5-1.5b", base_repo="Qwen/Qwen2.5-1.5B-Instruct", method="qlora",
                               files={"adapter": ad})
    assert lumi.continue_target("LumiChat", "qwen2.5-1.5b", "latest").name == v.name
    assert lumi.continue_target("LumiChat", "qwen2.5-3b", "latest") is None      # different base: start fresh
    with pytest.raises(ValueError, match="trained on"):
        lumi.continue_target("LumiChat", "qwen2.5-3b", v.name)
    assert lumi.continue_target("LumiChat", "qwen2.5-1.5b", "fresh") is None


# ------------------------------------------------------------------ planner + recipes
def test_planner_for_6gb_laptop():
    from toxicai.lumi.families import FAMILIES, plan_compute
    hw = {"device": "cuda", "vram_gb": 6.0, "gpu_name": "NVIDIA GeForce RTX 4050 Laptop GPU"}
    img = FAMILIES["LumiImageGen"]
    p = plan_compute(img, img.base("animagine-xl-3.1"), hw)
    assert p["where"] == "local" and p["config"]["resolution"] <= 768 and p["est_total_seconds"]
    assert "min-SNR" in p["recipe"] and p["config"]["min_snr_gamma"] == 5.0
    full = plan_compute(img, img.base("sdxl-base-1.0"), hw, {"method": "full"})
    assert full["where"] == "cloud"
    chat = FAMILIES["LumiChat"]
    assert plan_compute(chat, chat.base("qwen2.5-7b"), hw)["where"] == "cloud"
    assert plan_compute(chat, chat.base("qwen2.5-1.5b"), hw)["config"]["packing"] is True
    aud = FAMILIES["LumiAudio"]
    assert plan_compute(aud, aud.base("musicgen-small"), hw)["where"] == "local"
    assert plan_compute(aud, aud.base("musicgen-melody"), hw)["where"] == "none"
    assert aud.base("musicgen-small").non_commercial and chat.base("qwen2.5-3b").non_commercial
    assert not chat.base("qwen2.5-1.5b").non_commercial


def test_sdxl_recipe_pieces():
    torch = pytest.importorskip("torch")
    from toxicai.lumi.train_image import bucket_for, make_buckets, min_snr_weights
    b = make_buckets(1024)
    assert (1024, 1024) in b and (832, 1216) in b and (1216, 832) in b
    assert all(w % 64 == 0 and h % 64 == 0 and w * h <= 1024 * 1024 for w, h in b)
    assert bucket_for(1920, 1080, b)[0] > bucket_for(1920, 1080, b)[1]
    assert bucket_for(800, 1200, b) == (832, 1216)
    ac = torch.linspace(0.9999, 0.0001, 1000)
    t = torch.tensor([0, 500, 999])
    w = min_snr_weights(ac, t, 5.0)
    snr = ac[t] / (1 - ac[t])
    assert torch.allclose(w, torch.clamp(snr, max=5.0) / snr)
    assert w[0] < 1 and w[2] == pytest.approx(1.0)      # high-SNR (low-noise) steps are down-weighted
    wv = min_snr_weights(ac, t, 5.0, v_pred=True)
    assert torch.all(wv <= 1.0)


# ------------------------------------------------------------------ routing
def test_route_manifest_by_media_type(ctx, tmp_path):
    import hashlib
    from PIL import Image
    from toxicai.hunt import import_manifest
    from toxicai.lumi.audio_data import write_wav
    out = tmp_path / "hunt"
    (out / "media").mkdir(parents=True)
    rng = np.random.default_rng(3)
    img = out / "media" / "pic.png"
    Image.fromarray(rng.integers(0, 255, (600, 480, 3), dtype=np.uint8)).save(img)
    song = write_wav(out / "media" / "song.wav", beat(128, 35), SR)
    page = out / "media" / "page.txt"
    page.write_text(VARIED(1))
    items = [{"url": "http://x/pic.png", "type": "image", "localPath": "media/pic.png"},
             {"url": "http://x/song.wav", "type": "audio", "localPath": "media/song.wav"},
             {"url": "http://x/page", "type": "text", "localPath": "media/page.txt", "pageTitle": "Trap"}]
    for it in items:
        it["sha256"] = hashlib.sha256((out / it["localPath"]).read_bytes()).hexdigest()
    (out / "manifest.jsonl").write_text("".join(json.dumps(i) + "\n" for i in items))
    res = import_manifest(ctx, out, train=True)
    assert res["LumiImageGen"] == 1 and res["LumiAudio"] >= 1 and res["LumiChat"] == 1
    lumi = ctx.lumi()
    assert ctx.db.count_images(True) == 1                 # train=True marks crawled media for training
    assert all(c["use_for_training"] for c in lumi.store.clips())
    assert lumi.store.docs()[0]["use_for_training"]


# ------------------------------------------------------------------ switcher, compare, history, auto-compare
def _fake_installed(ctx, *repos):
    from toxicai.models import local_dir
    for r in repos:
        d = local_dir(ctx.paths.models, r)
        d.mkdir(parents=True, exist_ok=True)
        (d / ".complete").write_text("1")
        (d / "model.gguf").write_bytes(b"GGUF")


def test_switcher_options_and_persistence(ctx, tmp_path):
    from toxicai.lumi import catalog
    lumi = ctx.lumi()
    opts = catalog.options(ctx, lumi, "music")
    ids = [o["id"] for o in opts]
    assert "base:musicgen-small" in ids and all(o["non_commercial"] for o in opts if "musicgen" in o["id"])
    ad = tmp_path / "adapter"
    ad.mkdir()
    (ad / "adapter_model.safetensors").write_bytes(b"1")
    v = lumi.registry.register("LumiAudio", base="musicgen-small", base_repo="facebook/musicgen-small", method="lora",
                               files={"adapter": ad})
    assert catalog.get_selection(ctx, lumi, "music") == f"lumi:{v.name}"          # active Lumi version by default
    catalog.set_selection(ctx, lumi, "music", "base:musicgen-small")
    assert catalog.get_selection(ctx, lumi, "music") == "base:musicgen-small"
    assert json.loads((lumi.root / "selection.json").read_text())["music"] == "base:musicgen-small"
    with pytest.raises(ValueError):
        catalog.set_selection(ctx, lumi, "music", "lumi:LumiChat-v9")
    with pytest.raises(RuntimeError, match="not downloaded"):
        catalog.resolve(ctx, lumi, "music", "base:musicgen-small")
    _fake_installed(ctx, "facebook/musicgen-small")
    spec = catalog.resolve(ctx, lumi, "music", f"lumi:{v.name}")
    assert spec["adapter"].endswith("adapter") and spec["engine"] == "musicgen"


def test_compare_record_and_history(ctx, monkeypatch, tmp_path):
    from toxicai.lumi import compare
    lumi = ctx.lumi()
    _fake_installed(ctx, "facebook/musicgen-small")
    ad = tmp_path / "adapter"
    ad.mkdir()
    (ad / "adapter_model.safetensors").write_bytes(b"1")
    v = lumi.registry.register("LumiAudio", base="musicgen-small", base_repo="facebook/musicgen-small", method="lora",
                               files={"adapter": ad}, dataset={"items": 5, "seconds": 120})
    calls = []

    def fake_gen(ctx_, lumi_, tab, spec, prompt, seed, params, rep):
        calls.append((spec["id"], seed))
        p = tmp_path / f"out_{len(calls)}.wav"
        from toxicai.lumi.audio_data import write_wav
        write_wav(p, beat(120, 2), SR)
        (Path(str(p) + ".json")).write_text(json.dumps({"seed": seed, "model": spec["id"]}))
        return {"outputs": [str(p)]}
    monkeypatch.setattr(compare, "generate_once", fake_gen)

    class FakeScorers:
        n = 0

        def score(self, kind, path, prompt):
            FakeScorers.n += 1
            return {"clap_score": 0.5 if FakeScorers.n == 1 else 0.25}
    monkeypatch.setattr(compare, "Scorers", lambda ctx_, lumi_: FakeScorers())
    rec = compare.run_compare(ctx, lumi, "music", [f"lumi:{v.name}", "base:musicgen-small"], "dark phonk", 7, {},
                              FakeProgress())
    assert [c[1] for c in calls] == [7, 7]                          # same seed on every model
    assert len(rec["entries"]) == 2 and all(e["outputs"] for e in rec["entries"])
    folder = lumi.root / "compare" / rec["id"]
    assert (folder / "compare.json").exists() and len(list(folder.glob("*.wav.json"))) == 2
    h = compare.history(ctx, lumi, "LumiAudio")
    row = h["versions"][0]
    assert row["name"] == v.name and row["dataset_items"] == 5 and row["mean_compare_score"] == 0.5
    assert h["metric"] == "CLAP score" and rec["id"] in row["compares"]
    # an error on one model is recorded, the other still runs
    def flaky(ctx_, lumi_, tab, spec, prompt, seed, params, rep):
        if spec["id"].startswith("base:"):
            raise RuntimeError("boom")
        return fake_gen(ctx_, lumi_, tab, spec, prompt, seed, params, rep)
    monkeypatch.setattr(compare, "generate_once", flaky)
    rec2 = compare.run_compare(ctx, lumi, "music", [f"lumi:{v.name}", "base:musicgen-small"], "x", 1, {}, FakeProgress())
    assert rec2["entries"][1]["error"] and rec2["entries"][0]["outputs"]


def test_auto_compare_after_register(ctx, monkeypatch, tmp_path):
    from toxicai.lumi import compare
    lumi = ctx.lumi()
    started = []
    monkeypatch.setattr(compare, "start_suite", lambda c, l, fam, newest: started.append((fam, newest)))
    lumi.update_config({"auto_compare": {"LumiAudio": True}})
    ad = tmp_path / "a"
    ad.mkdir()
    (ad / "adapter_model.safetensors").write_bytes(b"1")
    v = lumi.registry.register("LumiAudio", base="musicgen-small", base_repo="facebook/musicgen-small", method="lora",
                               files={"adapter": ad})
    lumi.after_train(v.name)
    assert started == [("LumiAudio", v.name)]
    assert compare.suite_models(lumi, "LumiAudio", v.name) == [("music", [f"lumi:{v.name}", "base:musicgen-small"])]


# ------------------------------------------------------------------ API
def test_lumi_api(ctx, tmp_path):
    from fastapi.testclient import TestClient
    from toxicai.lumi.audio_data import write_wav
    from toxicai.server import create_app
    c = TestClient(create_app(ctx))
    m = c.get("/api/lumi/models").json()
    assert [f["name"] for f in m["families"]] == ["LumiAudio", "LumiImageGen", "LumiChat"]
    assert m["families"][0]["next_version"] == "LumiAudio-v1"
    for tab in ("chat", "image", "anime", "video", "music", "sfx"):
        d = c.get(f"/api/lumi/switcher/{tab}").json()
        assert d["options"] and d["selected"]
    assert c.get("/api/lumi/switcher/nope").status_code == 404
    assert c.put("/api/lumi/switcher/music", json={"model": "base:musicgen-medium"}).json()["selected"] == "base:musicgen-medium"
    wav = write_wav(tmp_path / "loop.wav", beat(120, 25), SR)
    r = c.post("/api/lumi/datasets/upload", files=[("files", ("loop.wav", wav.read_bytes(), "audio/wav")),
                                                     ("files", ("notes.txt", VARIED(2).encode(), "text/plain"))])
    assert r.status_code == 200, r.text
    assert r.json()["LumiAudio"] >= 1 and r.json()["LumiChat"] == 1
    ds = c.get("/api/lumi/datasets").json()
    assert ds["stats"]["LumiAudio"]["clips"] >= 1 and ds["clips"][0]["url"].startswith("/files/lumi/")
    assert c.get(ds["clips"][0]["url"]).status_code == 200
    assert c.get("/files/lumi/../../etc/passwd").status_code == 404
    p = c.post("/api/lumi/plan", json={"family": "LumiChat", "base": "qwen2.5-7b"}).json()
    assert p["where"] in ("cloud", "local") and p["family"] == "LumiChat"
    r = c.post("/api/lumi/train", json={"family": "LumiAudio", "base": "musicgen-small", "where": "cloud", "steps": 10})
    assert r.status_code == 200, r.text
    j = r.json()
    assert j["where"] == "cloud" and j["download_url"].startswith("/files/lumi/cloud_jobs/")
    with zipfile.ZipFile(lumi_zip := Path(j["package"])) as z:
        names = z.namelist()
        assert "job.json" in names and any(n.startswith("data/audio/") for n in names)
        assert "code/toxicai/lumi/cloud_train.py" in names
    assert c.post("/api/lumi/train", json={"family": "LumiAudio", "base": "musicgen-melody"}).status_code == 400
    assert c.put("/api/lumi/config", json={"persona": "You are LumiChat, grim's assistant."}).json()["persona"].startswith("You are")
    assert c.put("/api/lumi/config", json={"bogus": 1}).status_code == 400
    assert c.post("/api/lumi/compare", json={"tab": "music", "models": ["base:nope"], "prompt": "x"}).status_code == 400
    assert c.get("/api/lumi/history/LumiAudio").json()["family"] == "LumiAudio"
    assert c.post("/api/lumi/audio", data={"params": json.dumps({"prompt": ""})}).status_code == 400
    r = c.post("/api/lumi/audio", data={"params": json.dumps({"prompt": "lofi", "kind": "music", "duration": 2})},
               files={"reference": ("ref.wav", wav.read_bytes(), "audio/wav")})
    assert r.status_code == 200 and r.json()["kind"] == "audio"
    h = c.get("/api/health").json()
    assert {"models", "compare", "cloud"} <= set(h["modes"])
