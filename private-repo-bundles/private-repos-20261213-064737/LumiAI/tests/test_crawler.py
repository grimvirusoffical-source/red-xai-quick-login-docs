from conftest import FakeProgress, FakeResp, FakeSession, png_bytes

from toxicai.crawler import Crawler
from toxicai.crawler.polite import HostRateLimiter, RobotsCache
from toxicai.db import Database
from toxicai.metadata import read_sidecar

ROBOTS = "User-agent: *\nDisallow: /private/\n"
WIKI_API = "https://commons.wikimedia.org/w/api.php"


def wiki_page(urls):
    return {"query": {"pages": {str(i): {"imageinfo": [{
        "url": u, "thumburl": u, "mime": "image/png", "descriptionurl": f"https://commons.wikimedia.org/wiki/File:{i}",
        "extmetadata": {"LicenseShortName": {"value": "CC BY-SA 4.0"}, "Artist": {"value": "<a href='x'>Ann</a>"},
                        "Categories": {"value": "Anime characters|Manga"}}}]} for i, u in enumerate(urls)}}}


def make_session(extra=None):
    routes = {
        "https://commons.wikimedia.org/robots.txt": FakeResp(200, ROBOTS, "text/plain"),
        "https://upload.wikimedia.org/robots.txt": FakeResp(200, ROBOTS, "text/plain"),
        "https://danbooru.donmai.us/robots.txt": FakeResp(404, "", "text/plain"),
        WIKI_API: FakeResp(200, wiki_page(["https://upload.wikimedia.org/a.png", "https://upload.wikimedia.org/b.png",
                             "https://upload.wikimedia.org/private/c.png", "https://upload.wikimedia.org/small.png",
                             "https://upload.wikimedia.org/dup.png"])),
        "https://upload.wikimedia.org/a.png": FakeResp(200, png_bytes(color=(1, 2, 3)), "image/png"),
        "https://upload.wikimedia.org/b.png": FakeResp(200, png_bytes(color=(4, 5, 6)), "image/png"),
        "https://upload.wikimedia.org/private/c.png": FakeResp(200, png_bytes(color=(7, 8, 9)), "image/png"),
        "https://upload.wikimedia.org/small.png": FakeResp(200, png_bytes(64, 64), "image/png"),
        "https://upload.wikimedia.org/dup.png": FakeResp(200, png_bytes(color=(1, 2, 3)), "image/png"),
    }
    routes.update(extra or {})
    return FakeSession(routes)


def fake_limiter():
    t = [0.0]
    slept = []

    def sleep(d):
        slept.append(d)
        t[0] += d
    return HostRateLimiter(2.0, clock=lambda: t[0], sleep=sleep), slept


def test_robots_cache():
    s = make_session()
    rc = RobotsCache(s, "ToxicAI")
    assert rc.allowed("https://upload.wikimedia.org/a.png")
    assert not rc.allowed("https://upload.wikimedia.org/private/x.png")
    assert rc.allowed("https://danbooru.donmai.us/posts.json")    # 404 robots -> allowed
    forbidden = FakeSession({"https://x.test/robots.txt": FakeResp(403, "", "text/plain")})
    assert not RobotsCache(forbidden, "ToxicAI").allowed("https://x.test/a")
    robots_calls = [c for c in s.calls if c[1].endswith("robots.txt")]
    assert len(robots_calls) == 2       # cached per host


def test_rate_limiter_spacing():
    lim, slept = fake_limiter()
    lim.wait("https://a.test/1")
    lim.wait("https://a.test/2")
    lim.wait("https://b.test/1")        # other host not delayed
    lim.wait("https://a.test/3")
    assert slept == [0.5, 0.5]


def test_crawl_wikimedia_end_to_end(tmp_path):
    db = Database(tmp_path / "db.sqlite")
    lim, _ = fake_limiter()
    cr = Crawler(db, tmp_path / "imgs", session=make_session(), limiter=lim)
    prog = FakeProgress()
    stats = cr.run(prog, ["wikimedia"], ["anime character"], [], [], max_images=10)
    assert stats["saved"] == 2
    assert stats["skipped_robots"] == 1 and stats["too_small"] == 1 and stats["duplicates"] == 1
    assert prog.stages[0][1] == 10 and prog.updates == [1, 2]
    rows = db.images()
    assert len(rows) == 2
    r = rows[0]
    assert r["license"] == "CC BY-SA 4.0" and r["author"] == "Ann" and "anime_characters" in r["tags"]
    sc = read_sidecar(__import__("pathlib").Path(r["path"]))
    assert sc["kind"] == "dataset_image" and sc["sha256"] == r["sha256"] and sc["license"] == "CC BY-SA 4.0"
    # every request carried our user agent
    assert all(c[2]["headers"]["User-Agent"].startswith("ToxicAI") for c in cr.session.calls)


def test_danbooru_safe_filter_and_tags(tmp_path):
    posts = [
        {"id": 1, "rating": "g", "file_ext": "png", "large_file_url": "https://cdn.donmai.us/1.png",
         "tag_string_general": "1girl solo green_hair", "tag_string_character": "", "tag_string_copyright": "original",
         "tag_string_artist": "someone"},
        {"id": 2, "rating": "e", "file_ext": "png", "large_file_url": "https://cdn.donmai.us/2.png",
         "tag_string_general": "x"},
        {"id": 3, "rating": "g", "file_ext": "mp4", "large_file_url": "https://cdn.donmai.us/3.mp4"},
    ]
    s = make_session({
        "https://danbooru.donmai.us/posts.json?tags=1girl&limit=100&page=1": FakeResp(200, posts),
        "https://danbooru.donmai.us/posts.json?tags=1girl&limit=100&page=2": FakeResp(200, []),
        "https://cdn.donmai.us/robots.txt": FakeResp(404, "", "text/plain"),
        "https://cdn.donmai.us/1.png": FakeResp(200, png_bytes(color=(9, 9, 9)), "image/png"),
    })
    db = Database(tmp_path / "db.sqlite")
    lim, _ = fake_limiter()
    cr = Crawler(db, tmp_path / "imgs", session=s, limiter=lim)
    stats = cr.run(FakeProgress(), ["danbooru"], [], ["1girl"], [], 5)
    assert stats["saved"] == 1
    row = db.images()[0]
    assert row["tags"] == ["original", "1girl", "solo", "green_hair"] and row["rating"] == "g"
    assert not any("2.png" in c[1] for c in s.calls)


def test_seed_page_source(tmp_path):
    html = '<html><img src="/art/a.png" alt="girl with green hair"><a href="/page2">n</a></html>'
    s = make_session({
        "https://fan.test/robots.txt": FakeResp(404, "", "text/plain"),
        "https://fan.test/gallery": FakeResp(200, html, "text/html"),
        "https://fan.test/page2": FakeResp(200, '<img src="https://fan.test/art/b.png">', "text/html"),
        "https://fan.test/art/a.png": FakeResp(200, png_bytes(color=(10, 0, 0)), "image/png"),
        "https://fan.test/art/b.png": FakeResp(200, png_bytes(color=(0, 10, 0)), "image/png"),
    })
    db = Database(tmp_path / "db.sqlite")
    lim, _ = fake_limiter()
    stats = Crawler(db, tmp_path / "i", session=s, limiter=lim).run(FakeProgress(), [], [], [], ["https://fan.test/gallery"], 5)
    assert stats["saved"] == 2
    assert any("green" in r["tags"] for r in db.images())


def test_tagger_hook_merges_tags(tmp_path):
    db = Database(tmp_path / "db.sqlite")
    lim, _ = fake_limiter()
    cr = Crawler(db, tmp_path / "imgs", session=make_session(), limiter=lim,
                 tagger=lambda img: (["1girl", "smile"], "1girl, smile"))
    cr.run(FakeProgress(), ["wikimedia"], ["q"], [], [], 1)
    assert db.images()[0]["tags"][:2] == ["1girl", "smile"]


def test_crawled_images_are_library_only_by_default(tmp_path):
    db = Database(tmp_path / "db.sqlite")
    lim, _ = fake_limiter()
    Crawler(db, tmp_path / "imgs", session=make_session(), limiter=lim).run(FakeProgress(), ["wikimedia"], ["q"], [], [], 5)
    assert db.count_images() == 2 and db.count_images(training_only=True) == 0


def test_official_api_allowed_but_robots_still_gate_files_and_danbooru(tmp_path):
    s = make_session({
        "https://commons.wikimedia.org/robots.txt": FakeResp(200, "User-agent: *\nDisallow: /w/\n", "text/plain"),
        "https://danbooru.donmai.us/robots.txt": FakeResp(200, "User-agent: *\nDisallow: /\n", "text/plain"),
        "https://danbooru.donmai.us/posts.json": FakeResp(200, []),
    })
    db = Database(tmp_path / "db.sqlite")
    lim, _ = fake_limiter()
    cr = Crawler(db, tmp_path / "imgs", session=s, limiter=lim)
    stats = cr.run(FakeProgress(), ["wikimedia", "danbooru"], ["q"], ["1girl"], [], 10)
    assert stats["saved"] == 2                          # Wikimedia API used; private file still blocked
    assert not any("posts.json" in c[1] for c in s.calls)   # Danbooru blocked by its robots.txt
    assert not cr.robots.allowed("https://commons.wikimedia.org/w/index.php?search=x")
