import pytest
from PIL import Image, ImageDraw

from toxicai.media import MAX_REFERENCES, Reference, ReferenceError_, load_references, looks_like_drawing, merged_tags
from toxicai.pipelines.common import build_prompt, resolve_lora, sample_evenly, sketch_to_control


def sketch():
    im = Image.new("RGB", (256, 256), "white")
    ImageDraw.Draw(im).ellipse([40, 40, 200, 220], outline="black", width=3)
    return im


def test_drawing_detection(tmp_path):
    assert looks_like_drawing(sketch())
    assert not looks_like_drawing(Image.new("RGB", (64, 64), (200, 30, 60)))
    sketch().save(tmp_path / "s.png")
    Image.new("RGB", (64, 64), (200, 30, 60)).save(tmp_path / "c.png")
    refs = load_references([tmp_path / "s.png", tmp_path / "c.png"], {"c.png": "drawing"})
    assert [r.kind for r in refs] == ["drawing", "drawing"]


def test_reference_limit(tmp_path):
    with pytest.raises(ReferenceError_):
        load_references([tmp_path / f"{i}.png" for i in range(MAX_REFERENCES + 1)])
    with pytest.raises(ReferenceError_):
        load_references([tmp_path / "x.txt"])


def test_sketch_control_is_white_on_black():
    c = sketch_to_control(sketch(), 128, 160)
    assert c.size == (128, 160)
    px = list(c.convert("L").getdata())
    assert sum(p == 0 for p in px) > sum(p == 255 for p in px) > 0


def test_prompt_and_tags():
    refs = [Reference(None, "image", tags=["1girl", "green hair", "rating:general"]),
            Reference(None, "image", tags=["green hair", "hood"])]
    assert merged_tags(refs)[0] == "green hair"
    p = build_prompt("1girl, smile", merged_tags(refs))
    assert p.startswith("1girl, smile, green hair") and p.count("1girl") == 1 and "masterpiece" in p
    assert sample_evenly(list(range(10)), 3) == [0, 4, 9] or sample_evenly(list(range(10)), 3) == [0, 5, 9]


def test_resolve_lora(tmp_path):
    assert resolve_lora(tmp_path, "") is None
    (tmp_path / "a.safetensors").write_bytes(b"1")
    assert resolve_lora(tmp_path, "").name == "a.safetensors"
    assert resolve_lora(tmp_path, "none") is None
