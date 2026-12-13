// usage: node render_turntable.mjs <base_url> <frames_dir>   -> PNG frames of a 360° turntable with live idle motion
// (blink, breathing, sway, spring bones). Encode with: ffmpeg -framerate 24 -i dir/f%04d.png -pix_fmt yuv420p out.mp4
import { chromium } from "playwright-core";
import fs from "node:fs";
const [base = "http://127.0.0.1:7860", out = "frames", n = "144"] = process.argv.slice(2);
fs.mkdirSync(out, { recursive: true });
const browser = await chromium.launch({ executablePath: process.env.CHROME_PATH || "/usr/bin/google-chrome",
  args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"] });
const page = await browser.newPage({ viewport: { width: 720, height: 1280 } });
await page.goto(`${base}/vtuber?preview=front&footwear=boots${process.argv[5] ? "&model=" + process.argv[5] : ""}`);
await page.waitForFunction(() => window.__ready || window.__error, null, { timeout: 120000 });
for (let i = 0; i < +n; i++) {
  await page.evaluate(a => window.__vt.step(1 / 24, a), (i / +n) * Math.PI * 2);
  await page.screenshot({ path: `${out}/f${String(i).padStart(4, "0")}.png` });
}
await browser.close();
