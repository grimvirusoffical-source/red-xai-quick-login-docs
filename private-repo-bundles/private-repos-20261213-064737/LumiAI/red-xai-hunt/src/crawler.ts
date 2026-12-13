import fs from "node:fs";
import path from "node:path";
import { extractPage, guessType } from "./extract.js";
import { normalizeUrl, sameScope, sha256, hostKey } from "./normalize.js";
import { HostRateLimiter, RobotsCache, withRetry } from "./politeness.js";
import { ProgressBus } from "./progress.js";
import { StateStore } from "./state.js";
import type { HuntOptions, HuntResult, ManifestItem } from "./types.js";

const DEFAULT_UA = "Red-XAI-Hunt/1.0 (+LumiAI local training library; respects robots.txt)";

interface QueueItem { url: string; depth: number }

export class RedXaiHunt {
  private opts: Required<Omit<HuntOptions, "onProgress" | "stateDir" | "jsonl">> & { stateDir: string; onProgress?: HuntOptions["onProgress"]; jsonl: boolean };
  private bus: ProgressBus;
  private limiter: HostRateLimiter;
  private robots: RobotsCache;
  private state!: StateStore;
  private queue: QueueItem[] = [];
  private active = 0;
  private stats = { pages: 0, media: 0, text: 0, bytes: 0, dupes: 0, robots: 0, errors: 0 };
  private manifestPath = "";
  private started = 0;
  private playwright: any = null;

  constructor(options: HuntOptions) {
    const seed = normalizeUrl(options.seedUrl);
    if (!seed) throw new Error("invalid seedUrl");
    this.opts = {
      seedUrl: seed,
      outDir: options.outDir,
      scope: options.scope ?? "same-origin",
      maxDepth: options.maxDepth ?? 5,
      maxPages: options.maxPages ?? 500,
      concurrency: options.concurrency ?? 4,
      ratePerHost: options.ratePerHost ?? 1,
      userAgent: options.userAgent ?? DEFAULT_UA,
      respectRobots: options.respectRobots ?? true,
      useSitemap: options.useSitemap ?? true,
      usePlaywright: options.usePlaywright ?? false,
      resume: options.resume ?? true,
      stateDir: options.stateDir ?? path.join(options.outDir, ".hunt-state"),
      timeoutMs: options.timeoutMs ?? 30_000,
      maxMediaBytes: options.maxMediaBytes ?? 100 * 1024 * 1024,
      onProgress: options.onProgress,
      jsonl: options.jsonl ?? (options.onProgress == null),
    };
    this.bus = new ProgressBus(options.onProgress, options.jsonl ?? (options.onProgress == null));
    this.limiter = new HostRateLimiter(this.opts.ratePerHost);
    this.robots = new RobotsCache(this.opts.userAgent, (u) => this.rawFetch(u).then(async (r) => ({
      ok: r.status >= 200 && r.status < 300,
      text: await r.text(),
      status: r.status,
    })));
  }

  async run(): Promise<HuntResult> {
    this.started = Date.now();
    const mediaDir = path.join(this.opts.outDir, "media");
    const textDir = path.join(this.opts.outDir, "text");
    fs.mkdirSync(mediaDir, { recursive: true });
    fs.mkdirSync(textDir, { recursive: true });
    this.manifestPath = path.join(this.opts.outDir, "manifest.jsonl");
    this.state = new StateStore(this.opts.stateDir, this.opts.seedUrl, this.opts.resume);

    if (this.opts.usePlaywright) {
      try {
        const pw = await import("playwright");
        this.playwright = await pw.chromium.launch({ headless: true });
        this.bus.log("Playwright enabled for JS-rendered pages");
      } catch {
        this.bus.log("Playwright not available — using fetch+cheerio");
        this.playwright = null;
      }
    }

    this.bus.setStage("discovering");
    if (this.state.state.queue.length) {
      this.queue = this.state.state.queue.slice();
      this.bus.log(`resuming with ${this.queue.length} queued URLs`);
    } else {
      this.enqueue(this.opts.seedUrl, 0);
      if (this.opts.useSitemap) await this.seedFromSitemap();
    }

    this.bus.setStage("crawling");
    await this.pump();

    if (this.playwright) await this.playwright.close().catch(() => {});
    this.state.save();

    const result: HuntResult = {
      pagesVisited: this.stats.pages,
      mediaSaved: this.stats.media,
      textPages: this.stats.text,
      bytesDownloaded: this.stats.bytes,
      duplicates: this.stats.dupes,
      skippedRobots: this.stats.robots,
      errors: this.stats.errors,
      manifestPath: this.manifestPath,
      outDir: this.opts.outDir,
      durationSeconds: (Date.now() - this.started) / 1000,
    };
    this.bus.done(result);
    return result;
  }

  private enqueue(url: string, depth: number) {
    const n = normalizeUrl(url);
    if (!n) return;
    if (!sameScope(this.opts.seedUrl, n, this.opts.scope)) return;
    if (this.state.isVisited(n)) return;
    if (this.queue.some((q) => q.url === n)) return;
    if (this.stats.pages + this.queue.length >= this.opts.maxPages * 3) return; // soft cap on queue growth
    this.queue.push({ url: n, depth });
    this.broadcastQueue();
  }

  private broadcastQueue() {
    this.bus.setQueue(this.stats.pages, this.queue.length, this.stats.pages + this.queue.length);
    this.state.setQueue(this.queue);
  }

  private async seedFromSitemap() {
    try {
      const maps = await this.robots.sitemaps(this.opts.seedUrl);
      const candidates = maps.length ? maps : [new URL("/sitemap.xml", this.opts.seedUrl).href];
      for (const sm of candidates.slice(0, 3)) {
        if (this.opts.respectRobots && !(await this.robots.allowed(sm))) continue;
        await this.limiter.wait(sm, await this.robots.crawlDelay(sm));
        const r = await this.rawFetch(sm);
        if (!r.ok) continue;
        const xml = await r.text();
        const locs = [...xml.matchAll(/<loc>\s*([^<\s]+)\s*<\/loc>/gi)].map((m) => m[1]);
        for (const loc of locs.slice(0, this.opts.maxPages)) this.enqueue(loc, 0);
        this.bus.log(`sitemap ${sm}: ${locs.length} URLs`);
      }
    } catch (e: any) {
      this.bus.log(`sitemap skipped: ${e.message || e}`);
    }
  }

  private async pump() {
    const self = this;
    async function worker() {
      for (;;) {
        if (self.stats.pages >= self.opts.maxPages) return;
        const item = self.queue.shift();
        if (!item) {
          // wait briefly for other workers to enqueue more links
          if (self.active === 0) return;
          await new Promise((r) => setTimeout(r, 25));
          if (self.queue.length === 0 && self.active === 0) return;
          continue;
        }
        self.active++;
        try {
          await self.visit(item);
        } finally {
          self.active--;
          self.broadcastQueue();
          if (self.stats.pages % 5 === 0) self.state.save();
        }
      }
    }
    await Promise.all(Array.from({ length: this.opts.concurrency }, () => worker()));
    this.state.save();
  }

  private async visit(item: QueueItem) {
    const { url, depth } = item;
    if (this.state.isVisited(url)) return;
    if (this.stats.pages >= this.opts.maxPages) return;

    if (this.opts.respectRobots && !(await this.robots.allowed(url))) {
      this.stats.robots++;
      this.state.markVisited(url, 0);
      this.bus.log(`robots deny ${url}`);
      return;
    }

    const delay = await this.robots.crawlDelay(url);
    await this.limiter.wait(url, delay);

    let status = 0;
    let html = "";
    let finalUrl = url;
    try {
      const fetched = await withRetry(async () => {
        const r = await this.fetchHtml(url);
        if (r.status === 429 || r.status >= 500) {
          const err: any = new Error(`HTTP ${r.status}`);
          err.status = r.status;
          throw err;
        }
        return r;
      });
      status = fetched.status;
      html = fetched.html;
      finalUrl = fetched.finalUrl;
    } catch (e: any) {
      this.stats.errors++;
      this.state.markVisited(url, status || -1);
      this.bus.log(`error ${url}: ${e.message || e}`);
      return;
    }

    this.state.markVisited(url, status);
    if (status < 200 || status >= 300 || !html) {
      this.stats.errors++;
      return;
    }

    this.stats.pages++;
    const extracted = extractPage(html, finalUrl);

    // save page text as AI-ready item
    if (extracted.text.length > 40) {
      await this.saveText(finalUrl, extracted);
    }

    // enqueue links
    if (depth < this.opts.maxDepth) {
      for (const link of extracted.links) this.enqueue(link, depth + 1);
    }

    // media
    for (const img of extracted.images) await this.saveMedia(img.url, "image", finalUrl, extracted, img.alt, img.caption);
    for (const v of extracted.videos) await this.saveMedia(v.url, "video", finalUrl, extracted, "", v.caption);
    for (const a of extracted.audios) await this.saveMedia(a.url, "audio", finalUrl, extracted, "", a.caption);

    this.broadcastQueue();
  }

  private async saveText(pageUrl: string, extracted: ReturnType<typeof extractPage>) {
    const body = [
      extracted.title,
      ...extracted.headings,
      extracted.text,
    ].filter(Boolean).join("\n\n");
    const hash = sha256(body);
    if (this.state.hasContentHash(hash)) {
      this.stats.dupes++;
      return;
    }
    this.state.addContentHash(hash);
    const rel = path.join("text", hash.slice(0, 2), `${hash}.txt`);
    const full = path.join(this.opts.outDir, rel);
    fs.mkdirSync(path.dirname(full), { recursive: true });
    fs.writeFileSync(full, body, "utf8");
    const item: ManifestItem = {
      id: hash,
      url: pageUrl,
      type: "text",
      localPath: rel.replace(/\\/g, "/"),
      sha256: hash,
      mime: "text/plain",
      bytes: Buffer.byteLength(body),
      textContext: body.slice(0, 2000),
      pageTitle: extracted.title,
      pageUrl,
      license: extracted.license,
      author: extracted.author,
      crawledAt: new Date().toISOString(),
    };
    this.appendManifest(item);
    this.stats.text++;
    this.stats.media++; // count as saved item
    this.bus.addMedia(item.bytes || 0);
    this.bus.item(item);
  }

  private async saveMedia(
    mediaUrl: string,
    hinted: "image" | "video" | "audio",
    pageUrl: string,
    extracted: ReturnType<typeof extractPage>,
    alt: string,
    caption: string,
  ) {
    const n = normalizeUrl(mediaUrl);
    if (!n) return;
    if (this.state.isVisited("media:" + n)) return;

    if (this.opts.respectRobots && !(await this.robots.allowed(n))) {
      this.stats.robots++;
      this.state.markVisited("media:" + n, 0);
      return;
    }
    await this.limiter.wait(n, await this.robots.crawlDelay(n));

    try {
      const buf = await withRetry(async () => {
        const r = await this.rawFetch(n);
        if (r.status === 429 || r.status >= 500) {
          const err: any = new Error(`HTTP ${r.status}`);
          err.status = r.status;
          throw err;
        }
        if (!r.ok) {
          const err: any = new Error(`HTTP ${r.status}`);
          err.status = r.status;
          throw err;
        }
        const ab = await r.arrayBuffer();
        if (ab.byteLength > this.opts.maxMediaBytes) throw Object.assign(new Error("too large"), { status: 413 });
        return { buf: Buffer.from(ab), mime: r.headers.get("content-type") || "" };
      });

      const type = guessType(n, buf.mime) || hinted;
      const hash = sha256(buf.buf);
      this.state.markVisited("media:" + n, 200);
      if (this.state.hasContentHash(hash)) {
        this.stats.dupes++;
        return;
      }
      this.state.addContentHash(hash);

      const ext = extFor(type, n, buf.mime);
      const rel = path.join("media", type, hash.slice(0, 2), `${hash}${ext}`);
      const full = path.join(this.opts.outDir, rel);
      fs.mkdirSync(path.dirname(full), { recursive: true });
      fs.writeFileSync(full, buf.buf);

      let width: number | null = null;
      let height: number | null = null;
      if (type === "image") {
        const dim = peekImageSize(buf.buf);
        width = dim?.w ?? null;
        height = dim?.h ?? null;
      }

      const item: ManifestItem = {
        id: hash,
        url: n,
        type,
        localPath: rel.replace(/\\/g, "/"),
        sha256: hash,
        mime: buf.mime || undefined,
        bytes: buf.buf.length,
        width,
        height,
        duration: null,
        textContext: extracted.text.slice(0, 500),
        alt,
        caption,
        pageTitle: extracted.title,
        pageUrl,
        license: extracted.license,
        author: extracted.author,
        crawledAt: new Date().toISOString(),
      };
      // sidecar next to file
      fs.writeFileSync(full + ".json", JSON.stringify(item, null, 2));
      this.appendManifest(item);
      this.stats.media++;
      this.stats.bytes += buf.buf.length;
      this.bus.addMedia(buf.buf.length);
      this.bus.item(item);
    } catch (e: any) {
      this.stats.errors++;
      this.state.markVisited("media:" + n, e.status || -1);
    }
  }

  private appendManifest(item: ManifestItem) {
    fs.appendFileSync(this.manifestPath, JSON.stringify(item) + "\n");
  }

  private async fetchHtml(url: string): Promise<{ status: number; html: string; finalUrl: string }> {
    if (this.playwright) {
      try {
        const page = await this.playwright.newPage();
        const resp = await page.goto(url, { waitUntil: "networkidle", timeout: this.opts.timeoutMs });
        const html = await page.content();
        const finalUrl = page.url();
        await page.close();
        return { status: resp?.status() ?? 200, html, finalUrl };
      } catch {
        // fall through to fetch
      }
    }
    const r = await this.rawFetch(url);
    const ctype = r.headers.get("content-type") || "";
    if (!ctype.includes("text/html") && !ctype.includes("application/xhtml")) {
      return { status: r.status, html: "", finalUrl: r.url };
    }
    return { status: r.status, html: await r.text(), finalUrl: r.url };
  }

  private async rawFetch(url: string): Promise<Response> {
    const ctrl = new AbortController();
    const t = setTimeout(() => ctrl.abort(), this.opts.timeoutMs);
    try {
      return await fetch(url, {
        redirect: "follow",
        signal: ctrl.signal,
        headers: {
          "User-Agent": this.opts.userAgent,
          Accept: "text/html,application/xhtml+xml,application/xml;q=0.9,image/*,video/*,audio/*,*/*;q=0.8",
        },
      });
    } finally {
      clearTimeout(t);
    }
  }
}

function extFor(type: string, url: string, mime: string): string {
  try {
    const p = new URL(url).pathname;
    const m = p.match(/(\.[a-z0-9]{2,5})$/i);
    if (m) return m[1].toLowerCase();
  } catch { /* */ }
  if (mime.includes("png")) return ".png";
  if (mime.includes("jpeg") || mime.includes("jpg")) return ".jpg";
  if (mime.includes("webp")) return ".webp";
  if (mime.includes("gif")) return ".gif";
  if (mime.includes("mp4")) return ".mp4";
  if (mime.includes("webm")) return ".webm";
  if (mime.includes("mpeg") || mime.includes("mp3")) return ".mp3";
  if (mime.includes("wav")) return ".wav";
  return type === "image" ? ".bin" : type === "video" ? ".mp4" : type === "audio" ? ".bin" : ".bin";
}

/** Minimal PNG/JPEG/GIF/WEBP dimension peek — no deps. */
function peekImageSize(buf: Buffer): { w: number; h: number } | null {
  try {
    if (buf.length > 24 && buf[0] === 0x89 && buf[1] === 0x50) {
      return { w: buf.readUInt32BE(16), h: buf.readUInt32BE(20) };
    }
    if (buf.length > 10 && buf[0] === 0xff && buf[1] === 0xd8) {
      let i = 2;
      while (i < buf.length - 8) {
        if (buf[i] !== 0xff) break;
        const marker = buf[i + 1];
        const len = buf.readUInt16BE(i + 2);
        if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc) {
          return { h: buf.readUInt16BE(i + 5), w: buf.readUInt16BE(i + 7) };
        }
        i += 2 + len;
      }
    }
    if (buf.length > 10 && buf[0] === 0x47 && buf[1] === 0x49 && buf[2] === 0x46) {
      return { w: buf.readUInt16LE(6), h: buf.readUInt16LE(8) };
    }
    if (buf.length > 30 && buf.toString("ascii", 0, 4) === "RIFF" && buf.toString("ascii", 8, 12) === "WEBP") {
      if (buf.toString("ascii", 12, 16) === "VP8 " && buf.length > 30) {
        return { w: buf.readUInt16LE(26) & 0x3fff, h: buf.readUInt16LE(28) & 0x3fff };
      }
    }
  } catch { /* */ }
  return null;
}

export async function hunt(options: HuntOptions): Promise<HuntResult> {
  return new RedXaiHunt(options).run();
}
