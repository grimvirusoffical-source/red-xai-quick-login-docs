"""HF checkpoint -> GGUF (llama.cpp's own converter, pinned tag) -> quantized GGUF (llama-cpp-python's bundled
llama_model_quantize), so LumiChat-vN runs in the same llama.cpp engine as the base chat model."""
from __future__ import annotations

import io
import os
import subprocess
import sys
import tarfile
from pathlib import Path

LLAMA_CPP_TAG = "b6000"
TARBALL = f"https://codeload.github.com/ggml-org/llama.cpp/tar.gz/refs/tags/{LLAMA_CPP_TAG}"
QTYPES = {"Q4_K_M": 15, "Q5_K_M": 17, "Q8_0": 7, "F16": 1}


def ensure_converter(tools_dir: Path, session=None) -> Path:
    """Download convert_hf_to_gguf.py + gguf-py from the pinned llama.cpp tag (once, ~25 MB tarball)."""
    root = Path(tools_dir) / f"llama.cpp-{LLAMA_CPP_TAG}"
    script = root / "convert_hf_to_gguf.py"
    if script.exists() and (root / "gguf-py" / "gguf").exists():
        return root
    import requests
    s = session or requests
    r = s.get(TARBALL, timeout=300)
    if r.status_code != 200:
        raise RuntimeError(f"could not download llama.cpp converter ({r.status_code})")
    root.mkdir(parents=True, exist_ok=True)
    with tarfile.open(fileobj=io.BytesIO(r.content), mode="r:gz") as t:
        for m in t.getmembers():
            parts = m.name.split("/", 1)
            if len(parts) < 2 or not m.isfile():
                continue
            rel = parts[1]
            if rel == "convert_hf_to_gguf.py" or rel.startswith("gguf-py/") or rel.startswith("models/") \
                    and rel.endswith(".py") or rel == "requirements/requirements-convert_hf_to_gguf.txt":
                dest = root / rel
                if ".." in Path(rel).parts:
                    continue
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_bytes(t.extractfile(m).read())
    if not script.exists():
        raise RuntimeError("converter missing from llama.cpp tarball")
    return root


def convert_to_gguf(hf_dir: Path, out_file: Path, tools_dir: Path, outtype: str = "f16", log=print) -> Path:
    root = ensure_converter(tools_dir)
    env = dict(os.environ, PYTHONPATH=str(root / "gguf-py") + os.pathsep + os.environ.get("PYTHONPATH", ""),
               NO_LOCAL_GGUF="")
    cmd = [sys.executable, str(root / "convert_hf_to_gguf.py"), str(hf_dir), "--outfile", str(out_file),
           "--outtype", outtype]
    r = subprocess.run(cmd, env=env, capture_output=True, text=True, encoding="utf-8", errors="replace")
    if r.returncode or not Path(out_file).exists():
        raise RuntimeError("GGUF conversion failed: " + (r.stderr or r.stdout)[-1500:])
    log(f"converted to {Path(out_file).name} ({Path(out_file).stat().st_size / 1e6:.0f} MB)")
    return Path(out_file)


def quantize(src: Path, dest: Path, qtype: str = "Q4_K_M", threads: int = 0) -> Path:
    import llama_cpp
    if qtype.upper() == "F16":
        Path(src).replace(dest)
        return Path(dest)
    params = llama_cpp.llama_model_quantize_default_params()
    params.ftype = QTYPES[qtype.upper()]
    params.nthread = threads or max(1, (os.cpu_count() or 4) - 1)
    rc = llama_cpp.llama_model_quantize(str(src).encode(), str(dest).encode(), params)
    if rc != 0 or not Path(dest).exists():
        raise RuntimeError(f"llama_model_quantize failed (rc={rc})")
    return Path(dest)
