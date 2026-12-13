const { test } = require("node:test");
const assert = require("node:assert/strict");
const http = require("node:http");
const fs = require("node:fs");
const path = require("node:path");
const { hunt, normalizeUrl, sameScope, sha256, extractPage } = require("../dist/index.cjs");

const FIXTURE = path.join(__dirname, "fixture-site");

function startFixture() {
  return new Promise((resolve) => {
    const server = http.createServer((req, res) => {
      let urlPath = decodeURIComponent((req.url || "/").split("?")[0]);
      if (urlPath === "/") urlPath = "/index.html";
      let file = path.join(FIXTURE, urlPath);
      if (!fs.existsSync(file) && urlPath.endsWith("/")) file = path.join(file, "index.html");
      if (!fs.existsSync(file)) { res.writeHead(404); res.end("nope"); return; }
      let body = fs.readFileSync(file);
      const port = server.address().port;
      if (urlPath.endsWith(".xml") || urlPath.endsWith("robots.txt")) {
        body = Buffer.from(body.toString("utf8").replace(/PORT/g, String(port)));
      }
      const ext = path.extname(file).toLowerCase();
      const types = { ".html": "text/html", ".txt": "text/plain", ".xml": "application/xml",
        ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".mp4": "video/mp4", ".wav": "audio/wav" };
      res.writeHead(200, { "Content-Type": types[ext] || "application/octet-stream" });
      res.end(body);
    });
    server.listen(0, "127.0.0.1", () => resolve(server));
  });
}

test("normalizeUrl strips tracking + hash", () => {
  assert.equal(
    normalizeUrl("https://Ex.com/Path/?utm_source=x&b=2&a=1#frag"),
    "https://ex.com/Path?a=1&b=2",
  );
});

test("sameScope respects modes", () => {
  assert.equal(sameScope("https://a.com/x", "https://a.com/y", "same-origin"), true);
  assert.equal(sameScope("https://a.com/x", "https://b.com/y", "same-origin"), false);
  assert.equal(sameScope("https://a.com/x", "https://sub.a.com/y", "subdomain"), true);
  assert.equal(sameScope("https://a.com/x", "https://b.com/y", "any"), true);
});

test("extractPage pulls media + text + license", () => {
  const html = fs.readFileSync(path.join(FIXTURE, "index.html"), "utf8");
  const ex = extractPage(html, "http://127.0.0.1:9/");
  assert.match(ex.title, /Hunt Fixture/);
  assert.ok(ex.images.length >= 2);
  assert.ok(ex.videos.length >= 1);
  assert.ok(ex.audios.length >= 1);
  assert.ok(ex.text.includes("local fixture"));
  assert.ok(ex.license && ex.license.includes("creativecommons"), "license=" + ex.license);
  assert.equal(ex.author, "Fixture Author");
});

test("full site crawl saves media + text + manifest with resume state", async () => {
  const server = await startFixture();
  const port = server.address().port;
  const out = path.join(__dirname, "out-" + process.pid);
  fs.rmSync(out, { recursive: true, force: true });
  try {
    const events = [];
    const result = await hunt({
      seedUrl: `http://127.0.0.1:${port}/`,
      outDir: out,
      maxPages: 20,
      maxDepth: 3,
      concurrency: 2,
      ratePerHost: 100,
      respectRobots: true,
      useSitemap: true,
      resume: false,
      jsonl: false,
      onProgress: (ev) => events.push(ev),
    });

    assert.ok(result.pagesVisited >= 3, `pages ${result.pagesVisited}`);
    assert.ok(result.mediaSaved >= 3, `media ${result.mediaSaved}`);
    assert.ok(fs.existsSync(result.manifestPath));
    const lines = fs.readFileSync(result.manifestPath, "utf8").trim().split("\n").map(JSON.parse);
    assert.ok(lines.some((l) => l.type === "image"));
    assert.ok(lines.some((l) => l.type === "text"));
    assert.ok(lines.some((l) => l.license), "expected license on some items");
    const imageHashes = lines.filter((l) => l.type === "image").map((l) => l.sha256);
    assert.equal(new Set(imageHashes).size, imageHashes.length);
    assert.ok(events.some((e) => e.type === "done" || e.percent != null));
    assert.ok(fs.existsSync(path.join(out, ".hunt-state", "hunt-state.json")));

    const result2 = await hunt({
      seedUrl: `http://127.0.0.1:${port}/`,
      outDir: out,
      maxPages: 20,
      ratePerHost: 100,
      resume: true,
      jsonl: false,
      onProgress: () => {},
    });
    assert.ok(result2.pagesVisited >= 0);
  } finally {
    server.closeAllConnections?.();
    await new Promise((r) => server.close(r));
    fs.rmSync(out, { recursive: true, force: true });
  }
});

test("sha256 stable", () => {
  assert.equal(sha256("abc"), sha256(Buffer.from("abc")));
});
