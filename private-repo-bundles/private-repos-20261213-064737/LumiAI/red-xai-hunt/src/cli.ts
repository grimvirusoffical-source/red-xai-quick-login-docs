#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import http from "node:http";
import { hunt } from "./crawler.js";
import type { ProgressEvent } from "./types.js";

function usage() {
  console.error(`Red-XAI-Hunt — full-site crawler for LumiAI

Usage:
  red-xai-hunt --url <seed> --out <dir> [options]
  red-xai-hunt serve --port 7788          # optional HTTP/SSE progress proxy (stdin not used)

Options:
  --url <url>              Seed URL (required)
  --out <dir>              Output directory (required)
  --scope same-origin|subdomain|any   (default same-origin)
  --depth <n>              Max link depth (default 5)
  --max-pages <n>          Max HTML pages (default 500)
  --concurrency <n>        Parallel fetches (default 4)
  --rate <n>               Requests/sec per host (default 1)
  --ua <string>            User-Agent
  --no-robots              Ignore robots.txt (not recommended)
  --no-sitemap             Skip sitemap discovery
  --playwright             Use headless Chromium for JS sites
  --no-resume              Fresh crawl (ignore state)
  --quiet                  Suppress JSONL progress on stdout (still writes manifest)
`);
  process.exit(2);
}

function arg(name: string, argv: string[]): string | undefined {
  const i = argv.indexOf(name);
  return i >= 0 ? argv[i + 1] : undefined;
}
function has(name: string, argv: string[]) { return argv.includes(name); }

async function main() {
  const argv = process.argv.slice(2);
  if (!argv.length || argv.includes("-h") || argv.includes("--help")) usage();

  if (argv[0] === "serve") {
    const port = Number(arg("--port", argv) || 7788);
    startSseServer(port);
    return;
  }

  const url = arg("--url", argv);
  const out = arg("--out", argv);
  if (!url || !out) usage();

  const quiet = has("--quiet", argv);
  const result = await hunt({
    seedUrl: url!,
    outDir: path.resolve(out!),
    scope: (arg("--scope", argv) as any) || "same-origin",
    maxDepth: Number(arg("--depth", argv) || 5),
    maxPages: Number(arg("--max-pages", argv) || 500),
    concurrency: Number(arg("--concurrency", argv) || 4),
    ratePerHost: Number(arg("--rate", argv) || 1),
    userAgent: arg("--ua", argv),
    respectRobots: !has("--no-robots", argv),
    useSitemap: !has("--no-sitemap", argv),
    usePlaywright: has("--playwright", argv),
    resume: !has("--no-resume", argv),
    jsonl: !quiet,
  });

  process.stderr.write(`Red-XAI-Hunt done: ${result.pagesVisited} pages, ${result.mediaSaved} media, ${result.bytesDownloaded} bytes → ${result.outDir}\n`);
  // write result.json
  fs.writeFileSync(path.join(result.outDir, "result.json"), JSON.stringify(result, null, 2));
}

function startSseServer(port: number) {
  // Tiny helper: POST /crawl with JSON body starts a hunt; GET /events?id= SSE streams progress.
  const jobs = new Map<string, { events: ProgressEvent[]; clients: Set<http.ServerResponse>; done?: boolean }>();
  const server = http.createServer(async (req, res) => {
    if (req.method === "POST" && req.url === "/crawl") {
      let body = "";
      for await (const c of req) body += c;
      const opts = JSON.parse(body || "{}");
      const id = Math.random().toString(36).slice(2, 10);
      const slot = { events: [] as ProgressEvent[], clients: new Set<http.ServerResponse>() };
      jobs.set(id, slot);
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify({ id }));
      hunt({
        ...opts,
        onProgress: (ev) => {
          slot.events.push(ev);
          for (const c of slot.clients) c.write(`data: ${JSON.stringify(ev)}\n\n`);
          if (ev.type === "done" || ev.type === "error") slot.done = true;
        },
      }).catch((e) => {
        const ev = { type: "error" as const, error: String(e) };
        slot.events.push(ev);
        for (const c of slot.clients) c.write(`data: ${JSON.stringify(ev)}\n\n`);
        slot.done = true;
      });
      return;
    }
    if (req.method === "GET" && req.url?.startsWith("/events")) {
      const id = new URL(req.url, "http://x").searchParams.get("id") || "";
      const slot = jobs.get(id);
      if (!slot) { res.writeHead(404); res.end("no job"); return; }
      res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache", Connection: "keep-alive" });
      for (const ev of slot.events) res.write(`data: ${JSON.stringify(ev)}\n\n`);
      slot.clients.add(res);
      req.on("close", () => slot.clients.delete(res));
      return;
    }
    res.writeHead(200, { "Content-Type": "text/plain" });
    res.end("Red-XAI-Hunt SSE server. POST /crawl  GET /events?id=");
  });
  server.listen(port, "127.0.0.1", () => {
    process.stderr.write(`Red-XAI-Hunt SSE on http://127.0.0.1:${port}\n`);
  });
}

main().catch((e) => {
  console.error(e);
  process.exit(1);
});
