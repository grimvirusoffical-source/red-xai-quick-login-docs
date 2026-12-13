import robotsParser from "robots-parser";
import { hostKey } from "./normalize.js";

export class HostRateLimiter {
  private nextAt = new Map<string, number>();
  constructor(private ratePerHost: number) {}

  async wait(url: string, crawlDelaySec?: number | null): Promise<void> {
    const host = hostKey(url);
    const minGap = crawlDelaySec && crawlDelaySec > 0
      ? crawlDelaySec * 1000
      : 1000 / Math.max(0.05, this.ratePerHost);
    const now = Date.now();
    const due = this.nextAt.get(host) ?? 0;
    const wait = Math.max(0, due - now);
    this.nextAt.set(host, Math.max(now, due) + minGap);
    if (wait > 0) await new Promise((r) => setTimeout(r, wait));
  }
}

export class RobotsCache {
  private cache = new Map<string, { parser: ReturnType<typeof robotsParser> | null; fetched: number }>();
  constructor(private ua: string, private fetchFn: (url: string) => Promise<{ ok: boolean; text: string; status: number }>) {}

  private origin(url: string): string {
    const u = new URL(url);
    return `${u.protocol}//${u.host}`;
  }

  async get(url: string) {
    const o = this.origin(url);
    const hit = this.cache.get(o);
    if (hit && Date.now() - hit.fetched < 3600_000) return hit.parser;
    try {
      const r = await this.fetchFn(o + "/robots.txt");
      const parser = r.ok ? robotsParser(o + "/robots.txt", r.text) : null;
      this.cache.set(o, { parser, fetched: Date.now() });
      return parser;
    } catch {
      this.cache.set(o, { parser: null, fetched: Date.now() });
      return null;
    }
  }

  async allowed(url: string): Promise<boolean> {
    const p = await this.get(url);
    if (!p) return true;
    return p.isAllowed(url, this.ua) !== false;
  }

  async crawlDelay(url: string): Promise<number | null> {
    const p = await this.get(url);
    if (!p) return null;
    const d = p.getCrawlDelay?.(this.ua);
    return typeof d === "number" ? d : null;
  }

  async sitemaps(url: string): Promise<string[]> {
    const p = await this.get(url);
    return p?.getSitemaps?.() ?? [];
  }
}

export async function withRetry<T>(
  fn: () => Promise<T>,
  opts: { retries?: number; isRetryable?: (e: unknown, status?: number) => boolean } = {},
): Promise<T> {
  const retries = opts.retries ?? 4;
  let last: unknown;
  for (let i = 0; i <= retries; i++) {
    try {
      return await fn();
    } catch (e: any) {
      last = e;
      const status = e?.status ?? e?.statusCode;
      const retryable = opts.isRetryable?.(e, status) ?? (status === 429 || (status >= 500 && status < 600) || e?.code === "ECONNRESET");
      if (!retryable || i === retries) throw e;
      const backoff = Math.min(60_000, 500 * 2 ** i) + Math.random() * 200;
      await new Promise((r) => setTimeout(r, backoff));
    }
  }
  throw last;
}
