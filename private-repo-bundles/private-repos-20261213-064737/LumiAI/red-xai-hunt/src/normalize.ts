/** URL canonicalization + content-hash helpers. */
import { createHash } from "node:crypto";

export function normalizeUrl(raw: string, base?: string): string | null {
  let u: URL;
  try {
    u = base ? new URL(raw, base) : new URL(raw);
  } catch {
    return null;
  }
  if (!/^https?:$/i.test(u.protocol)) return null;
  u.hash = "";
  // drop common tracking params
  const drop = ["utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content", "fbclid", "gclid", "ref", "ref_"];
  for (const k of [...u.searchParams.keys()]) {
    if (drop.includes(k.toLowerCase()) || k.toLowerCase().startsWith("utm_")) u.searchParams.delete(k);
  }
  // sort query
  const entries = [...u.searchParams.entries()].sort((a, b) => a[0].localeCompare(b[0]) || a[1].localeCompare(b[1]));
  u.search = "";
  for (const [k, v] of entries) u.searchParams.append(k, v);
  // strip trailing slash on non-root path (keep query)
  if (u.pathname.length > 1 && u.pathname.endsWith("/")) {
    u.pathname = u.pathname.replace(/\/+$/, "");
  }
  return u.href;
}

export function sameScope(seed: string, candidate: string, scope: "same-origin" | "subdomain" | "any"): boolean {
  if (scope === "any") return true;
  const a = new URL(seed);
  const b = new URL(candidate);
  if (scope === "same-origin") return a.origin === b.origin;
  // subdomain: candidate host ends with seed host
  const hostA = a.hostname.replace(/^\./, "").toLowerCase();
  const hostB = b.hostname.replace(/^\./, "").toLowerCase();
  return hostB === hostA || hostB.endsWith("." + hostA);
}

export function sha256(buf: Buffer | string): string {
  return createHash("sha256").update(buf).digest("hex");
}

export function hostKey(url: string): string {
  try { return new URL(url).host.toLowerCase(); } catch { return "unknown"; }
}
