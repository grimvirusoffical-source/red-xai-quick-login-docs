// usage: node render_previews_v2.mjs <base_url> <out_dir>  -> Tentari v2 (Tripo) stills
import { chromium } from "playwright-core";
import fs from "node:fs";
const [base = "http://127.0.0.1:7860", out = "."] = process.argv.slice(2);
fs.mkdirSync(out, { recursive: true });
const M = "model=ui/vtuber/models/Tentari_v2.vrm&";
const shots = [
  ["Tentari_v2_front.png", "preview=front&footwear=boots", 900, 1400], ["Tentari_v2_three_quarter.png", "preview=threequarter&footwear=boots", 900, 1400],
  ["Tentari_v2_face.png", "preview=face", 1000, 1000], ["Tentari_v2_face_blink.png", "preview=face&expr=blink", 1000, 1000],
  ["Tentari_v2_face_aa.png", "preview=face&expr=aa", 1000, 1000], ["Tentari_v2_face_happy.png", "preview=face&expr=happy", 1000, 1000],
  ["Tentari_v2_barefoot.png", "preview=front&footwear=barefoot", 900, 1400], ["Tentari_v2_barefoot_feet.png", "preview=feet&footwear=barefoot", 900, 700],
  ["Tentari_v2_socks.png", "preview=front&footwear=socks", 900, 1400], ["Tentari_v2_boots_closeup.png", "preview=feet&footwear=boots", 900, 700],
];
const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || "/usr/bin/google-chrome",
  args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"] });
for (const [name, q, w, h] of shots) {
  const page = await browser.newPage({ viewport: { width: w, height: h } });
  await page.goto(`${base}/vtuber?${M}${q}`);
  await page.waitForFunction(() => window.__ready || window.__error, null, { timeout: 240000 });
  const err = await page.evaluate(() => window.__error);
  if (err) throw new Error(err);
  await page.screenshot({ path: `${out}/${name}`, omitBackground: true });
  console.log("wrote", name);
  await page.close();
}
await browser.close();
