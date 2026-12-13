import pytest
from conftest import png_bytes

from toxicai.db import Database
from toxicai.training.dataset import MIN_IMAGES, build_training_set, caption_for, center_crop_box


def fill(db, tmp_path, n):  # user refs (training on)
    for i in range(n):
        p = tmp_path / f"{i}.png"
        p.write_bytes(png_bytes(300, 400, (i, i, i)))
        db.add_image(sha256=f"{i:064d}", path=str(p), source="test", tags=["1girl", f"tag_{i}", "rating:general"])


def test_db_dedupe_search_and_stats(tmp_path):
    db = Database(tmp_path / "d.sqlite")
    assert db.add_image(sha256="a" * 64, path="x", source="s", tags=["1girl"]) is not None
    assert db.add_image(sha256="a" * 64, path="y", source="s") is None
    db.add_image(sha256="b" * 64, path="z", source="s", tags=["1boy"])
    assert db.count_images() == 2
    assert [r["path"] for r in db.images(search="1boy")] == ["z"]
    assert db.tag_stats()[0][1] == 1
    db.set_training(db.images(search="1boy")[0]["id"], False)
    assert db.count_images(training_only=True) == 1


def test_training_set_requires_minimum(tmp_path):
    db = Database(tmp_path / "d.sqlite")
    fill(db, tmp_path, MIN_IMAGES - 1)
    with pytest.raises(ValueError):
        build_training_set(db)


def test_training_set_captions(tmp_path):
    db = Database(tmp_path / "d.sqlite")
    fill(db, tmp_path, 12)
    items = build_training_set(db, trigger="toxicstyle")
    assert len(items) == 12
    for it in items:
        assert it.caption.startswith("toxicstyle, 1girl")
        assert "rating:" not in it.caption and "_" not in it.caption


def test_caption_deterministic():
    row = {"sha256": "abc", "tags": ["1girl", "a", "b", "c", "d"]}
    assert caption_for(row, "t") == caption_for(row, "t")


def test_center_crop():
    assert center_crop_box(300, 400) == (0, 50, 300, 350)
    assert center_crop_box(400, 300) == (50, 0, 350, 300)
