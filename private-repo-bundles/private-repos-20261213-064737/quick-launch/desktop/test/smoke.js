// Starts the real desktop app against a throwaway home, waits for the UI and checks it.
"use strict";
const { spawn } = require("child_process");
const path = require("path");
const fs = require("fs");
const os = require("os");
const electron = require("electron");

const ABOUT = "QuickLaunch is developed and maintained by Red-XAI LLC. Red-XAI LLC is wholly owned by GRIM-VIRUS, an independent recording artist who leads development under the alias MainDirectory. © Red-XAI LLC. All rights reserved.";
const home = fs.mkdtempSync(path.join(os.tmpdir(), "ql-desktop-"));
const env = Object.assign({}, process.env, { QUICKLAUNCH_SMOKE: "1", QUICKLAUNCH_HOME: home, QUICKLAUNCH_SECRET_BACKEND: "file", QUICKLAUNCH_PASSPHRASE: "smoke-test-only", XDG_CONFIG_HOME: path.join(home, "xdg") });
// QL_DESKTOP_BIN tests a packaged app (its own bundled engine) instead of the source tree
const bin = process.env.QL_DESKTOP_BIN || electron;
const args = (process.env.QL_DESKTOP_BIN ? [] : ["."]).concat(["--no-sandbox", "--disable-gpu"]);
const p = spawn(bin, args, { cwd: path.join(__dirname, ".."), env });
let out = "";
p.stdout.on("data", (d) => (out += d));
p.stderr.on("data", (d) => { if (/qlui_[A-Za-z0-9]{6}/.test(d.toString())) { console.error("FAIL: UI token leaked to logs"); process.exit(1); } });
const t = setTimeout(() => { p.kill(); console.error("FAIL: timeout\n" + out); process.exit(1); }, 45000);
p.on("exit", () => {
  clearTimeout(t);
  const m = /SMOKE (.+)/.exec(out);
  if (!m) { console.error("FAIL: no smoke report\n" + out); process.exit(1); }
  const r = JSON.parse(m[1]);
  const ok = r.title === "QuickLaunch" && r.theme === "dark" && r.nav.includes("Submit for review") && r.nav.includes("Test hours") && r.bridge === "object" &&
    r.about && r.about.text === ABOUT && /^Version 1\.0\.0 · build (\d+|dev)/.test(r.about.build || "");
  // the engine must have stopped with the window
  setTimeout(() => {
    let info = null;
    try { info = JSON.parse(fs.readFileSync(path.join(home, "service.json"))); } catch (_) {}
    let alive = false;
    if (info && info.pid) { try { process.kill(info.pid, 0); alive = true; } catch (_) {} }
    fs.rmSync(home, { recursive: true, force: true });
    if (!ok || alive) { console.error("FAIL", JSON.stringify(r), "engine alive:", alive); process.exit(1); }
    console.log("desktop smoke ok:", JSON.stringify(r));
  }, 1500);
});
