from types import SimpleNamespace

from conftest import FakeProgress, FakeResp, FakeSession

from toxicai.models import REGISTRY, download, is_downloaded, select_files


def sib(*names):
    return [{"rfilename": n, "size": 10} for n in names]


def test_select_diffusers_prefers_fp16_safetensors():
    files = select_files(sib("model_index.json", "big.safetensors", "README.md", "unet/config.json",
                             "unet/diffusion_pytorch_model.safetensors", "unet/diffusion_pytorch_model.fp16.safetensors",
                             "unet/diffusion_pytorch_model.bin", "vae/diffusion_pytorch_model.safetensors",
                             "tokenizer/vocab.json", "text_encoder/model.fp16.safetensors", "text_encoder/pytorch_model.bin"))
    names = sorted(f["rfilename"] for f in files)
    assert names == ["model_index.json", "text_encoder/model.fp16.safetensors", "tokenizer/vocab.json",
                     "unet/config.json", "unet/diffusion_pytorch_model.fp16.safetensors",
                     "vae/diffusion_pytorch_model.safetensors"]


def test_download_with_progress_and_resume(tmp_path):
    spec = next(m for m in REGISTRY if m.key == "tagger")
    api = SimpleNamespace(model_info=lambda repo, files_metadata: SimpleNamespace(siblings=[
        SimpleNamespace(rfilename="model.onnx", size=6), SimpleNamespace(rfilename="selected_tags.csv", size=4),
        SimpleNamespace(rfilename="README.md", size=1)]))
    base = "https://huggingface.co/x/tag/resolve/main/"
    s = FakeSession({base + "model.onnx": FakeResp(206, b"456", "application/octet-stream"),
                     base + "selected_tags.csv": FakeResp(200, b"a,b\n", "text/csv")})
    part = tmp_path / "x--tag" / "model.onnx.part"
    part.parent.mkdir(parents=True)
    part.write_bytes(b"123")                     # simulate interrupted download
    prog = FakeProgress()
    d = download(spec, "x/tag", tmp_path, prog, session=s, api=api)
    assert (d / "model.onnx").read_bytes() == b"123456"
    assert s.calls[0][2]["headers"]["Range"] == "bytes=3-"
    assert prog.stages[0][1] == 10 and prog.updates[-1] == 10
    assert is_downloaded(tmp_path, "x/tag")


def test_download_recovers_from_oversized_part_and_serializes(tmp_path):
    """Duplicate jobs on Windows left a .part larger than the file; it must restart, not 416 forever."""
    import threading
    from toxicai.models import ModelSpec, download

    payload = b"abcdefghij" * 100

    class R:
        def __init__(self, status, data):
            self.status_code, self._d = status, data
        def __enter__(self): return self
        def __exit__(self, *a): return False
        def iter_content(self, n):
            for i in range(0, len(self._d), 37):
                yield self._d[i:i + 37]

    class S:
        calls = 0
        def get(self, url, headers=None, **kw):
            S.calls += 1
            rng = (headers or {}).get("Range")
            if rng:
                start = int(rng.split("=")[1].rstrip("-"))
                if start >= len(payload):
                    return R(416, b"")
                return R(206, payload[start:])
            return R(200, payload)

    class Api:
        def model_info(self, repo, files_metadata=True):
            class Sib:
                rfilename, size = "w.safetensors", len(payload)
            class I:
                siblings = [Sib()]
            return I()

    class P:
        def stage(self, *a): pass
        def __call__(self, *a): pass

    spec = ModelSpec("t", "image_model", "T", include=("w.safetensors",))
    dest = tmp_path / "x--y"
    dest.mkdir()
    (dest / "w.safetensors.part").write_bytes(payload + b"garbage")
    errors = []

    def run():
        try:
            download(spec, "x/y", tmp_path, P(), session=S(), api=Api())
        except Exception as e:  # pragma: no cover
            errors.append(e)

    ts = [threading.Thread(target=run) for _ in range(3)]
    [t.start() for t in ts]
    [t.join() for t in ts]
    assert not errors
    assert (dest / "w.safetensors").read_bytes() == payload
    assert (dest / ".complete").exists()


def test_chat_model_plan_picks_single_quant():
    from toxicai.models import REGISTRY, plan
    spec = next(m for m in REGISTRY if m.key == "chat")

    class Api:
        def model_info(self, repo, files_metadata=True):
            names = ["qwen2.5-7b-instruct-q4_k_m-00001-of-00002.gguf", "qwen2.5-7b-instruct-q4_k_m-00002-of-00002.gguf",
                     "qwen2.5-7b-instruct-q8_0-00001-of-00003.gguf", "qwen2.5-7b-instruct-fp16-00001-of-00004.gguf",
                     "README.md"]

            class I:
                siblings = [type("S", (), {"rfilename": n, "size": 1})() for n in names]
            return I()

    got = [f["rfilename"] for f in plan(spec, "Qwen/Qwen2.5-7B-Instruct-GGUF", Api())]
    assert got == ["qwen2.5-7b-instruct-q4_k_m-00001-of-00002.gguf", "qwen2.5-7b-instruct-q4_k_m-00002-of-00002.gguf"]
