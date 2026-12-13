import * as cheerio from "cheerio";
import { normalizeUrl } from "./normalize.js";

const IMG_EXT = /\.(png|jpe?g|gif|webp|bmp|svg|avif)(\?|$)/i;
const VID_EXT = /\.(mp4|webm|mov|mkv|m4v|ogv)(\?|$)/i;
const AUD_EXT = /\.(mp3|wav|ogg|flac|m4a|aac|opus)(\?|$)/i;

export interface Extracted {
  title: string;
  text: string;
  headings: string[];
  links: string[];
  images: { url: string; alt: string; caption: string }[];
  videos: { url: string; caption: string }[];
  audios: { url: string; caption: string }[];
  license?: string;
  author?: string;
  ogVideo?: string[];
}

function abs(href: string | undefined, base: string): string | null {
  if (!href || href.startsWith("data:") || href.startsWith("javascript:")) return null;
  return normalizeUrl(href, base);
}

export function extractPage(html: string, pageUrl: string): Extracted {
  const $ = cheerio.load(html);
  $("script, style, noscript, svg, iframe").remove();
  const title = ($("title").first().text() || $("meta[property='og:title']").attr("content") || "").trim();

  const headings: string[] = [];
  $("h1,h2,h3").each((_, el) => {
    const t = $(el).text().replace(/\s+/g, " ").trim();
    if (t) headings.push(t);
  });

  // readable text: prefer article/main
  const root = $("article").length ? $("article") : $("main").length ? $("main") : $("body");
  const text = root.text().replace(/\s+/g, " ").trim().slice(0, 50_000);

  const links: string[] = [];
  $("a[href]").each((_, el) => {
    const u = abs($(el).attr("href"), pageUrl);
    if (u) links.push(u);
  });
  $("link[rel='canonical']").each((_, el) => {
    const u = abs($(el).attr("href"), pageUrl);
    if (u) links.push(u);
  });

  const images: Extracted["images"] = [];
  $("img[src], img[data-src]").each((_, el) => {
    const src = $(el).attr("src") || $(el).attr("data-src");
    const u = abs(src, pageUrl);
    if (!u) return;
    const alt = ($(el).attr("alt") || "").trim();
    const fig = $(el).closest("figure").find("figcaption").text().replace(/\s+/g, " ").trim();
    images.push({ url: u, alt, caption: fig });
  });
  $("meta[property='og:image'], meta[name='twitter:image']").each((_, el) => {
    const u = abs($(el).attr("content"), pageUrl);
    if (u) images.push({ url: u, alt: "", caption: "og:image" });
  });

  const videos: Extracted["videos"] = [];
  $("video[src], video source[src]").each((_, el) => {
    const u = abs($(el).attr("src"), pageUrl);
    if (u) videos.push({ url: u, caption: "" });
  });
  $("meta[property='og:video'], meta[property='og:video:url'], meta[property='og:video:secure_url']").each((_, el) => {
    const u = abs($(el).attr("content"), pageUrl);
    if (u) videos.push({ url: u, caption: "og:video" });
  });
  $("a[href]").each((_, el) => {
    const u = abs($(el).attr("href"), pageUrl);
    if (u && VID_EXT.test(u)) videos.push({ url: u, caption: $(el).text().trim() });
    if (u && AUD_EXT.test(u)) { /* handled below */ }
    if (u && IMG_EXT.test(u) && !images.some((i) => i.url === u)) images.push({ url: u, alt: $(el).text().trim(), caption: "link" });
  });

  const audios: Extracted["audios"] = [];
  $("audio[src], audio source[src]").each((_, el) => {
    const u = abs($(el).attr("src"), pageUrl);
    if (u) audios.push({ url: u, caption: "" });
  });
  $("a[href]").each((_, el) => {
    const u = abs($(el).attr("href"), pageUrl);
    if (u && AUD_EXT.test(u)) audios.push({ url: u, caption: $(el).text().trim() });
  });

  const license =
    $("link[rel='license']").attr("href") ||
    $("a[rel='license']").attr("href") ||
    $("meta[name='license']").attr("content") ||
    $("[itemprop='license']").attr("href") ||
    undefined;
  const author =
    $("meta[name='author']").attr("content") ||
    $("[itemprop='author']").text().trim() ||
    $("meta[property='article:author']").attr("content") ||
    undefined;

  const ogVideo = videos.filter((v) => v.caption === "og:video").map((v) => v.url);

  return { title, text, headings, links: [...new Set(links)], images, videos, audios, license, author, ogVideo };
}

export function guessType(url: string, mime?: string): "image" | "video" | "audio" | null {
  if (mime?.startsWith("image/")) return "image";
  if (mime?.startsWith("video/")) return "video";
  if (mime?.startsWith("audio/")) return "audio";
  if (IMG_EXT.test(url)) return "image";
  if (VID_EXT.test(url)) return "video";
  if (AUD_EXT.test(url)) return "audio";
  return null;
}
