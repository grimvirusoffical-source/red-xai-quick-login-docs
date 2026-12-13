"""Reviews: user-supplied sitemaps (parse/resolve/clean/tree + real Playwright after login) and creator knowledge
(GRIM-VIRUS / MainDirectory)."""
import base64
import gzip
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs

import pytest

from toxicai.vtuber import creator, sitemap as sm
from toxicai.vtuber.site_review import build_tree, crawlable, normalize_url

FX = Path(__file__).parent / "fixtures" / "sitemaps"
ROOT = "https://example.com"


def _clean(urls, root=ROOT):
    return sm.clean(urls, root, normalize_url, lambda u, _r: crawlable(u, root))


def _resolve(first, files, root=ROOT):
    return sm.resolve(first, lambda u: files[u], root, normalize_url, lambda u, _r: crawlable(u, root))


def test_parse_urlset_filters_dedupes_and_strips_tracking():
    d = sm.parse((FX / "sitemap.xml").read_bytes(), "sitemap.xml")
    assert d["kind"] == "urlset" and len(d["pages"]) == 10
    r = _clean(d["pages"])
    paths = [u.replace(ROOT, "") or "/" for u in r["urls"]]
    assert paths == ["/", "/docs", "/docs/start", "/docs/guides/v2/auth"]
    assert r["skipped"]["dupes"] == 1                       # www + utm_ + trailing slash collapse
    assert r["skipped"]["offsite"] == 1                     # evil.com
    assert r["skipped"]["unsafe"] == 4                      # logout, delete, checkout, .pdf


def test_parse_gz_txt_csv_json():
    assert sm.parse((FX / "sitemap.xml.gz").read_bytes(), "sitemap.xml.gz")["kind"] == "urlset"
    t = sm.parse((FX / "urls.txt").read_bytes(), "urls.txt")
    assert _clean(t["pages"])["urls"] == [f"{ROOT}/pricing", f"{ROOT}/about", f"{ROOT}/blog/hello-world"]
    c = sm.parse((FX / "urls.csv").read_bytes(), "urls.csv")
    assert _clean(c["pages"])["urls"] == [f"{ROOT}/team", f"{ROOT}/team/grim"]
    j = sm.parse((FX / "urls.json").read_bytes(), "urls.json")
    assert _clean(j["pages"])["urls"] == [f"{ROOT}/a", f"{ROOT}/a/b", f"{ROOT}/c"]
    assert sm.parse(b'["https://example.com/x"]', "")["pages"] == ["https://example.com/x"]


def test_index_resolves_recursively_same_site_only():
    blog = gzip.compress(b'<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>'
                         b'https://example.com/blog/post-1</loc></url></urlset>')
    nested = (b'<sitemapindex><sitemap><loc>https://example.com/sitemaps/deep.xml</loc></sitemap>'
              b'<sitemap><loc>https://example.com/sitemaps/pages.xml</loc></sitemap></sitemapindex>')  # loop
    files = {"https://example.com/sitemaps/pages.xml": nested,
             "https://example.com/sitemaps/blog.xml.gz": blog,
             "https://example.com/sitemaps/deep.xml": (FX / "sitemap.xml").read_bytes()}
    first = sm.parse((FX / "sitemap_index.xml").read_bytes(), "sitemap_index.xml")
    assert first["kind"] == "index"
    r = _resolve(first, files)
    assert f"{ROOT}/blog/post-1" in r["urls"] and f"{ROOT}/docs/guides/v2/auth" in r["urls"]
    assert r["sitemaps_read"] == 4
    assert any("other.com" in e for e in r["errors"])       # off-site child sitemap not fetched


def test_validation_errors():
    with pytest.raises(sm.SitemapError, match="DOCTYPE"):
        sm.parse((FX / "evil_entity.xml").read_bytes(), "x.xml")
    with pytest.raises(sm.SitemapError, match="HTML page"):
        sm.parse(b"<html><body><p>Please log in<br></body></html>", "sitemap.xml")
    with pytest.raises(sm.SitemapError, match="empty"):
        sm.parse(b"   ", "s.txt")
    with pytest.raises(sm.SitemapError, match="no URLs"):
        sm.parse(b"hello\nworld", "s.txt")
    with pytest.raises(sm.SitemapError, match="isn't gzip"):
        sm.parse(b"https://example.com/", "s.xml.gz")
    with pytest.raises(sm.SitemapError, match="too big"):
        sm.parse(b"x" * (sm.MAX_BYTES + 1), "s.txt")
    many = "\n".join(f"https://example.com/p{i}" for i in range(sm.MAX_RAW_URLS + 1)).encode()
    with pytest.raises(sm.SitemapError, match="more than"):
        sm.parse(many, "s.txt")
    with pytest.raises(sm.SitemapError, match="unknown XML root"):
        sm.parse(b"<foo><loc>https://example.com/</loc></foo>", "s.xml")


def test_page_cap_truncates():
    r = _clean([f"https://example.com/p{i}" for i in range(sm.MAX_PAGES + 5)])
    assert len(r["urls"]) == sm.MAX_PAGES and r["truncated"] and r["total"] == sm.MAX_PAGES + 5


def test_tree_from_paths():
    urls = [f"{ROOT}/", f"{ROOT}/docs", f"{ROOT}/docs/guides/v2/auth", f"{ROOT}/blog/x"]
    known = set(urls)
    pages = [{"url": u, "parent": sm.path_parent(u, known, f"{ROOT}/")} for u in urls]
    assert pages[2]["parent"] == f"{ROOT}/docs"             # skips missing /docs/guides, /docs/guides/v2
    assert pages[3]["parent"] == f"{ROOT}/"                 # no /blog -> home
    assert pages[0]["parent"] is None
    t = build_tree(pages)
    assert len(t) == 1 and {c["url"] for c in t[0]["children"]} == {f"{ROOT}/docs", f"{ROOT}/blog/x"}
    assert sm.title_from_path(f"{ROOT}/blog/hello-world.html") == "Hello world"


# ---------------- real browser: sitemap applied after login ----------------
LOGIN = """<html><head><title>Sign in</title></head><body><form id="login" action="/login" method="post">
<input name="username" type="text"><input name="password" type="password"><button type="submit">Log in</button></form>
</body></html>"""


class Site(BaseHTTPRequestHandler):
    log = []

    def log_message(self, *a):
        pass

    def _send(self, body, code=200, ctype="text/html", headers=None):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(body if isinstance(body, bytes) else body.encode())

    def do_GET(self):
        Site.log.append(("GET", self.path))
        path = self.path.split("?")[0]
        host = f"http://{self.headers['Host']}"
        if "sess=ok" not in (self.headers.get("Cookie") or ""):
            if path.endswith(".xml"):
                return self._send("forbidden", 403)          # protected sitemap
            return self._send(LOGIN)
        if path == "/sitemap_index.xml":
            return self._send(f"<sitemapindex><sitemap><loc>{host}/members.xml</loc></sitemap></sitemapindex>",
                              ctype="application/xml")
        if path == "/members.xml":
            return self._send(f"<urlset><url><loc>{host}/members/secret-area</loc></url>"
                              f"<url><loc>{host}/members/secret-area/vip?utm_campaign=x</loc></url>"
                              f"<url><loc>{host}/logout</loc></url><url><loc>https://evil.example/x</loc></url>"
                              "</urlset>", ctype="application/xml")
        if path == "/":
            return self._send("<title>Home</title><a href='/visible'>Visible</a>")
        if path in ("/visible", "/members/secret-area", "/members/secret-area/vip"):
            return self._send(f"<title>{path}</title><footer>Built by Main Directory</footer>")
        self._send("<title>gone</title>", 404)

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        q = parse_qs(self.rfile.read(n).decode())
        Site.log.append(("POST", self.path))
        if self.path == "/login" and q.get("password") == ["pw-once"]:
            return self._send("", 302, headers={"Location": "/", "Set-Cookie": "sess=ok; Path=/"})
        self._send(LOGIN)


@pytest.fixture
def site():
    Site.log = []
    srv = ThreadingHTTPServer(("127.0.0.1", 0), Site)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    yield f"http://127.0.0.1:{srv.server_address[1]}"
    srv.shutdown()


@pytest.fixture
def b(tmp_path):
    from toxicai.context import AppContext
    from toxicai.vtuber.brain import VTuberBrain
    ctx = AppContext(tmp_path / "home")
    ctx._vtuber = VTuberBrain(ctx, llm=lambda m, n: "not json", tts=None)
    return ctx._vtuber


def _chromium_ok():
    try:
        from playwright.sync_api import sync_playwright
        with sync_playwright() as p:
            p.chromium.launch(headless=True).close()
        return True
    except Exception:
        return False


CHROMIUM = _chromium_ok()


@pytest.mark.skipif(not CHROMIUM, reason="needs playwright chromium")
def test_protected_sitemap_after_login_merge_and_only(b, site):
    sr = b.site_reviewer()
    sid = sr.run(sr.start, site + "/")["id"]
    with pytest.raises(sm.SitemapError, match="403"):          # before login the sitemap is protected
        sr.run(sr.apply_sitemap, sid, None, "", "/sitemap_index.xml", "merge")
    sr.run(sr.login, sid, "grim", "pw-once")
    sr.run(sr.crawl, sid)
    out = sr.run(sr.apply_sitemap, sid, None, "", "/sitemap_index.xml", "merge")
    urls = {p["url"].replace(site, "") for p in out["pages"]}
    assert {"/", "/visible", "/members/secret-area", "/members/secret-area/vip"} <= urls
    assert not any("logout" in u or "evil" in u for u in urls)
    vip = next(p for p in out["pages"] if p["url"].endswith("/vip"))
    assert vip["parent"].endswith("/members/secret-area") and vip["source"] == "sitemap"
    assert out["sitemap"]["sitemaps_read"] == 2 and out["sitemap"]["added"] == 2
    assert not any(g[1].startswith("/logout") for g in Site.log if g[0] == "GET")
    # uploaded file, sitemap-only mode
    up = f"{site}/visible\n{site}/members/secret-area\n".encode()
    out = sr.run(sr.apply_sitemap, sid, up, "urls.txt", "", "only")
    assert {p["url"].replace(site, "") for p in out["pages"]} == {"/visible", "/members/secret-area"}
    assert len(sr.select(sid, "all")["selected"]) == 2
    with pytest.raises(sm.SitemapError, match="same site"):
        sr.run(sr.apply_sitemap, sid, None, "", "https://evil.example/sitemap.xml", "merge")
    sr.run(sr.close)


@pytest.mark.skipif(not CHROMIUM, reason="needs playwright chromium")
def test_start_api_with_sitemap_only(b, site):
    from fastapi.testclient import TestClient
    from toxicai.server import create_app
    import time
    app = create_app(b.ctx) if "ctx" in create_app.__code__.co_varnames else None
    if app is None:
        pytest.skip("create_app signature")
    c = TestClient(app)
    sm_arg = {"mode": "only", "name": "urls.txt",
              "data_b64": base64.b64encode(f"{site}/members/secret-area\n".encode()).decode()}
    s = c.post("/api/vtuber/site/start", json={"url": site + "/", "username": "grim", "password": "pw-once",
                                               "sitemap": sm_arg, "creator_work": True}).json()
    for _ in range(60):
        st = c.get(f"/api/vtuber/site/{s['id']}").json()
        if st["status"] in ("picking", "error"):
            break
        time.sleep(0.5)
    assert st["status"] == "picking", st
    assert [p["url"] for p in st["pages"]] == [f"{site}/members/secret-area"] and st["creator_work"]
    assert c.post("/api/vtuber/site/start", json={"url": site, "sitemap": {"mode": "x", "url": "/s.xml"}}).status_code == 400
    r = c.post(f"/api/vtuber/site/{s['id']}/sitemap", files={"file": ("bad.xml", b"<foo/>")}, data={"mode": "merge"})
    assert r.status_code == 400 and "XML" in r.json()["detail"]
    b.site_reviewer().run(b.site_reviewer().close)


# ---------------- creator knowledge ----------------
NAMES = creator.DEFAULT_ALIASES


@pytest.mark.parametrize("text", ["Made by GRIM-VIRUS", "grim virus", "© 2026 GrimVirus", "grim_virus records",
                                  "by MainDirectory", "Main Directory", "main-directory dev", "MAINDIRECTORY"])
def test_alias_matching(text):
    assert creator.find(text, NAMES)


@pytest.mark.parametrize("text", ["grimvirusx", "a virus from grimsby", "the main directory listing"[:4], ""])
def test_alias_non_matching(text):
    assert not creator.find(text, NAMES)


def test_detect_sources():
    assert creator.detect({"url": "https://x.com", "author": "GRIM-VIRUS"}, NAMES)["evidence"] == \
        ["meta author credits GRIM-VIRUS"]
    assert creator.detect({"url": "https://maindirectory.dev"}, NAMES)["aliases"] == ["MainDirectory"]
    assert creator.detect({"url": "https://grim-virus.com"}, NAMES)["is_creator"]
    assert creator.detect({"url": "https://x.com", "footer": "site by grim virus"}, NAMES)["is_creator"]
    assert creator.detect({"url": "https://x.com"}, NAMES, user_flag=True)["is_creator"]
    assert not creator.detect({"url": "https://acme.com", "text": "Acme"}, NAMES)["is_creator"]


def test_config_system_prompt_and_review_ack(b):
    cfg = b.config.get()
    assert cfg["creator_aliases"] == {"GRIM-VIRUS": "his rapper artist name", "MainDirectory": "his programmer alias"}
    on_disk = json.loads(b.config.file.read_text())
    assert "creator_aliases" in on_disk and "creator_aliases" in on_disk["_doc"]
    sp = b.system_prompt([])
    assert "GRIM-VIRUS (his rapper artist name)" in sp and "MainDirectory (his programmer alias)" in sp
    assert "honestly" in sp
    seen = []
    b._generate = lambda msgs, n: (seen.append(msgs) or "not json", "fake")
    sess = b.reviewer().plan("https://x.com", page={"url": "https://x.com", "title": "Beat store",
                                                    "description": "", "text": "beats", "footer": "© GRIM-VIRUS"},
                             shot=False)
    assert "your creator's work" in seen[-1][1]["content"] and "HONEST" in seen[-1][1]["content"]
    says = " ".join(s["say"] for s in sess["script"]["segments"])
    assert "my creator" in says and "honestly" in says
    sess = b.reviewer().plan("https://acme.com", page={"url": "https://acme.com", "title": "Acme",
                                                       "description": "", "text": "widgets"}, shot=False)
    assert "creator" not in seen[-1][1]["content"].split("Be honest")[1]
    assert "my creator" not in " ".join(s["say"] for s in sess["script"]["segments"])


def test_custom_aliases_list_form(b):
    d = b.config.get()
    d["creator_aliases"] = ["DJ Grim"]
    b.config.save(d)
    assert creator.aliases(b.config.get()) == {"DJ Grim": ""}
    assert creator.find("produced by dj-grim", creator.aliases(b.config.get()))
