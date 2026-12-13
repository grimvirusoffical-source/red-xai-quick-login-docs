"""Web search for Lumi Private (owner chats only). DuckDuckGo HTML results + reading public pages, robots.txt
respected, short text extracts only. Sources are kept on her message so grim can ask for citations."""
from __future__ import annotations

import html
import re
import urllib.parse
import urllib.robotparser

UA = "LumiAI-Private/1.0 (+personal assistant; respects robots.txt)"
URL_RE = re.compile(r"https?://[^\s<>\"]+")
ASK_RE = re.compile(r"\b(search|look (it |that )?up|google|find out|latest|news|today|current(ly)?|who won|price of|"
                    r"what('?s| is) (the )?(new|happening)|check (the )?(web|internet|online))\b", re.I)
CITE_RE = re.compile(r"\b(source|sources|citation|citations|cite|where('d| did) you (get|read|find)|link(s)? (to|for) that)\b", re.I)
_robots: dict[str, urllib.robotparser.RobotFileParser | None] = {}


def _get(url: str, timeout=8):
    import requests
    return requests.get(url, headers={"User-Agent": UA}, timeout=timeout)


def allowed(url: str) -> bool:
    p = urllib.parse.urlparse(url)
    if p.scheme not in ("http", "https") or not p.netloc:
        return False
    host = p.hostname or ""
    if host in ("localhost",) or host.startswith(("127.", "10.", "192.168.", "169.254.")) or host.endswith(".local"):
        return False                                   # never let chat point her at the Mac/LAN
    base = f"{p.scheme}://{p.netloc}"
    if base not in _robots:
        rp = urllib.robotparser.RobotFileParser()
        try:
            r = _get(base + "/robots.txt", 5)
            rp.parse(r.text.splitlines() if r.status_code == 200 else [])
            _robots[base] = rp
        except Exception:
            _robots[base] = None
    rp = _robots[base]
    return True if rp is None else rp.can_fetch(UA, url)


def text_of(h: str) -> str:
    h = re.sub(r"(?is)<(script|style|noscript|svg|nav|footer|header)[^>]*>.*?</\1>", " ", h)
    t = html.unescape(re.sub(r"(?s)<[^>]+>", " ", h))
    return re.sub(r"\s+", " ", t).strip()


def read(url: str, limit=1500) -> dict:
    if not allowed(url):
        return {"url": url, "error": "blocked by robots.txt or not a public site"}
    try:
        r = _get(url)
        if "html" not in r.headers.get("content-type", "") and "text" not in r.headers.get("content-type", ""):
            return {"url": url, "error": "not a web page"}
        m = re.search(r"(?is)<title[^>]*>(.*?)</title>", r.text)
        return {"url": url, "title": html.unescape(m.group(1).strip())[:120] if m else url, "text": text_of(r.text)[:limit]}
    except Exception as e:
        return {"url": url, "error": str(e)[:120]}


def search(q: str, n=4) -> list[dict]:
    r = _get("https://html.duckduckgo.com/html/?q=" + urllib.parse.quote(q[:200]))
    out = []
    for m in re.finditer(r'(?s)class="result__a" href="([^"]+)"[^>]*>(.*?)</a>.*?class="result__snippet"[^>]*>(.*?)</a>', r.text):
        u = html.unescape(m.group(1))
        if "uddg=" in u:
            u = urllib.parse.unquote(urllib.parse.parse_qs(urllib.parse.urlparse(u).query).get("uddg", [u])[0])
        out.append({"url": u, "title": text_of(m.group(2))[:120], "snippet": text_of(m.group(3))[:300]})
        if len(out) >= n:
            break
    if not out:      # DuckDuckGo sometimes answers bots with a challenge page: fall back to Wikipedia's search API
        try:
            import requests
            j = requests.get("https://en.wikipedia.org/w/api.php", params={"action": "query", "list": "search",
                             "srsearch": q[:200], "format": "json", "srlimit": n}, headers={"User-Agent": UA}, timeout=8).json()
            for it in j.get("query", {}).get("search", []):
                out.append({"url": "https://en.wikipedia.org/wiki/" + urllib.parse.quote(it["title"].replace(" ", "_")),
                            "title": it["title"], "snippet": text_of(it.get("snippet", ""))})
        except Exception:
            pass
    return out


def research(text: str, fetch=None) -> tuple[str, list[dict]]:
    """-> (prompt block, sources). fetch is injectable for tests."""
    urls = URL_RE.findall(text)[:2]
    srcs = []
    try:
        if urls:
            srcs = [(fetch or read)(u) for u in urls]
        elif ASK_RE.search(text):
            res = search(re.sub(URL_RE, "", text)) if fetch is None else fetch("search:" + text)
            res = res if isinstance(res, list) else [res]
            for i, s in enumerate(res):
                if i < 2 and fetch is None and allowed(s["url"]):
                    s["text"] = read(s["url"], 900).get("text", "")
                srcs.append(s)
    except Exception as e:
        return f"(Web search failed: {str(e)[:80]}. Say you couldn't check online.)", []
    srcs = [s for s in srcs if not s.get("error")]
    if not srcs:
        return "", []
    blk = "Fresh web results for his message (use them, don't invent facts; mention where you read it only if asked):\n"
    for i, s in enumerate(srcs, 1):
        blk += f"[{i}] {s.get('title', '')} ({s['url']}): {(s.get('text') or s.get('snippet') or '')[:700]}\n"
    return blk, [{"title": s.get("title", ""), "url": s["url"]} for s in srcs]
