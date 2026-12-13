from toxicai.metadata import read_sidecar, sidecar_path, validate, write_sidecar


def test_image_sidecar(tmp_path):
    f = tmp_path / "a.png"
    f.write_bytes(b"x" * 10)
    p = write_sidecar(f, "image", prompt="1girl", seed=5, model="m", tags=["1girl"], lora=None)
    assert p == sidecar_path(f) and p.name == "a.png.json"
    d = read_sidecar(f)
    assert d["prompt"] == "1girl" and d["seed"] == 5 and "lora" not in d
    assert len(d["sha256"]) == 64 and validate(d) == []


def test_video_sidecar_frames(tmp_path):
    f = tmp_path / "v.mp4"
    f.write_bytes(b"vid")
    frames = [{"index": i, "time": i / 8, "file": f"fr/{i}.png"} for i in range(16)]
    write_sidecar(f, "video", fps=8, frames=frames)
    d = read_sidecar(f)
    assert d["frame_count"] == 16 and d["duration_seconds"] == 2.0 and validate(d) == []
    d["frames"][0].pop("time")
    assert validate(d)
