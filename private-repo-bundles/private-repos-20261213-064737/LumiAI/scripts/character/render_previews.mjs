// Render Tentari preview PNGs through the real VTuber page (three.js + three-vrm) in headless Chrome.
// usage: node render_previews.mjs <base_url> <out_dir>   (needs playwright-core; CHROME_PATH or /usr/bin/google-chrome)
import { chromium } from "playwright-core";
import fs from "node:fs";
const [base = "http://127.0.0.1:7860", out = "."] = process.argv.slice(2);
fs.mkdirSync(out, { recursive: true });
const shots = [
  ["Tentari_front.png", "preview=front", 900, 1400], ["Tentari_three_quarter.png", "preview=threequarter", 900, 1400],
  ["Tentari_face_front.png", "preview=face", 1000, 1000], ["Tentari_face_three_quarter.png", "preview=face34", 1000, 1000],
  ["Tentari_face_talking_aa.png", "preview=face&expr=aa", 1000, 1000], ["Tentari_face_happy.png", "preview=face&expr=happy", 1000, 1000],
  ["Tentari_barefoot_nails.png", "preview=feet&footwear=barefoot", 900, 700], ["Tentari_hand_nails.png", "preview=hand", 800, 800],
  ["Tentari_skirt.png", "preview=legs", 900, 1200], ["Tentari_shorts.png", "preview=front&bottom=shorts", 900, 1400],
  ["Tentari_boots_closeup.png", "preview=feet", 900, 700],
  ["Tentari_toes_closeup.png", "preview=toes&footwear=barefoot", 900, 700], ["Tentari_eyes_closeup.png", "preview=eyes", 1000, 600],
  ["Tentari_face_fun.png", "preview=face&expr=fun", 1000, 1000], ["Tentari_bust_lace.png", "preview=bust", 900, 900],
  ["Tentari_socks.png", "preview=front&footwear=socks", 900, 1400], ["Tentari_barefoot.png", "preview=front&footwear=barefoot", 900, 1400],
];
const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || "/usr/bin/google-chrome",
  args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"] });
for (const [name, q, w, h] of shots) {
  const page = await browser.newPage({ viewport: { width: w, height: h } });
  page.on("console", m => { if (m.type() === "error") console.error("page:", m.text()); });
  await page.goto(`${base}/vtuber?${q}`);
  await page.waitForFunction(() => window.__ready || window.__error, null, { timeout: 120000 });
  const err = await page.evaluate(() => window.__error);
  if (err) throw new Error(err);
  await page.screenshot({ path: `${out}/${name}`, omitBackground: true });
  console.log("wrote", name);
  await page.close();
}
await browser.close();
