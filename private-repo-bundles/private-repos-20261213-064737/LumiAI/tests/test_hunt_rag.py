import json
from pathlib import Path


def test_rag_roundtrip(ctx):
    rag = ctx.rag()
    n = rag.add_document("doc1", "Anime character design sheets often show front and side views with color notes.")
    assert n >= 1
    hits = rag.search("character design sheet", k=3)
    assert hits
    assert hits[0]["score"] > 0


def _noise_png(path, w, h, seed):
    import numpy as np
    from PIL import Image
    rng = np.random.default_rng(seed)
    Image.fromarray(rng.integers(0, 255, (h, w, 3), dtype=np.uint8)).save(path)


def test_hunt_import_manifest(ctx, tmp_path):
    """Crawled items are routed by media type into Lumi datasets, with quality filters (size/blur/near-dup)."""
    import hashlib
    from PIL import Image
    from toxicai.hunt import import_manifest

    out = tmp_path / "hunt"
    img_dir = out / "media" / "image" / "ab"
    img_dir.mkdir(parents=True)
    good = img_dir / "good.png"
    _noise_png(good, 512, 640, 1)
    tiny = img_dir / "tiny.png"
    Image.new("RGB", (64, 64), (10, 200, 30)).save(tiny)
    lines = []
    for p, cap in ((good, "hero"), (tiny, "icon")):
        lines.append({"id": p.stem, "url": f"http://x/{p.name}", "type": "image",
                      "localPath": f"media/image/ab/{p.name}", "sha256": hashlib.sha256(p.read_bytes()).hexdigest(),
                      "license": "CC-BY", "author": "x", "pageUrl": "http://x/", "caption": cap,
                      "crawledAt": "2026-01-01T00:00:00Z"})
    text_dir = out / "text" / "cd"
    text_dir.mkdir(parents=True)
    tp = text_dir / "cdef.txt"
    tp.write_text("Home | About | Contact | Shop\n"
                  "Mecha anime designs often start from silhouettes: the designer blocks out the large shapes first, "
                  "then adds panel lines, vents and colour scripts that make the robot readable at a distance. "
                  "Good colour scripts keep the palette small and use one accent colour for the important parts.\n"
                  "Accept all cookies\n")
    lines.append({"id": "cdef", "url": "http://x/page", "type": "text", "localPath": "text/cd/cdef.txt",
                  "sha256": hashlib.sha256(tp.read_bytes()).hexdigest(), "crawledAt": "2026-01-01T00:00:00Z",
                  "pageTitle": "Mecha"})
    (out / "manifest.jsonl").write_text("".join(json.dumps(x) + "\n" for x in lines))
    res = import_manifest(ctx, out)
    assert res["image"] == 1 and res["LumiImageGen"] == 1
    assert res["rejected"] >= 1                       # the 64px flat icon
    assert res["text"] == 1 and res["LumiChat"] == 1
    assert ctx.db.count_images() == 1
    assert ctx.db.count_images(True) == 0             # train_on_crawl is off by default
    assert ctx.rag().count() >= 1
    doc = ctx.lumi().store.docs()[0]
    body = Path(doc["path"]).read_text("utf-8") if doc.get("path") else ""
    assert "cookies" not in body.lower()
    # re-import: nothing new (sha + near-dup dedupe)
    res2 = import_manifest(ctx, out, train=True)
    assert res2["image"] == 0


def test_audio_and_chat_endpoints_queue(ctx):
    from fastapi.testclient import TestClient
    from toxicai.server import create_app
    client = TestClient(create_app(ctx))
    r = client.post("/api/generate/audio", json={"prompt": "soft click", "kind": "sfx", "duration": 1})
    assert r.status_code == 200
    assert r.json()["kind"] == "audio"
    r = client.post("/api/chat", json={"prompt": "hello", "use_rag": False})
    assert r.status_code == 200
    assert r.json()["kind"] == "chat"
    assert client.get("/api/health").json()["app"] == "lumiai"
