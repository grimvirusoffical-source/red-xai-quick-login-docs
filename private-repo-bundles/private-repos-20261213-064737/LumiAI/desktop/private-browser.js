"use strict";
// Sign-in windows. The Python module decides the private-browser command.
// Safari, and any browser without a private flag, uses a non-persistent
// Electron partition. This file does not use the app's shared session.
const { spawn } = require("child_process");
const crypto = require("crypto");
const fs = require("fs");
const path = require("path");

function isSignIn(url) {
  try {
    const parsed = new URL(url);
    if (parsed.protocol !== "https:" && parsed.protocol !== "http:") return false;
    const host = parsed.hostname;
    const path = parsed.pathname + parsed.search;
    if (host === "auth.openai.com" || host === "accounts.google.com" || host === "id.twitch.tv") return true;
    if (host === "dash.cloudflare.com" || host === "login.cloudflareaccess.com" || host.endsWith(".cloudflareaccess.com")) return true;
    // Sign-up pages (agent social accounts in 0.5.0) also open privately, never in the app's shared session.
    return /\/oauth|\/authorize|\/login|\/signin|\/signup|\/emailsignup|\/register/i.test(path);
  } catch (e) {
    return false;
  }
}

function isLocalApp(url) {
  try {
    const parsed = new URL(url);
    return parsed.protocol === "http:" && (parsed.hostname === "127.0.0.1" || parsed.hostname === "localhost" || parsed.hostname === "::1");
  } catch (e) {
    return false;
  }
}

function planSignIn(url, opts) {
  const python = opts.python && fs.existsSync(opts.python) ? opts.python : "python3";
  return new Promise(resolve => {
    let out = "";
    let child;
    try {
      child = spawn(python, ["-m", "toxicai.private_browser", "--plan", url], {
        cwd: opts.backend,
        env: Object.assign({}, process.env, { PYTHONPATH: opts.backend, PYTHONUNBUFFERED: "1", LUMIAI_ELECTRON: "1" }),
        windowsHide: true,
      });
    } catch (e) {
      resolve({ mode: "ephemeral" });
      return;
    }
    child.stdout.on("data", d => { out += d; });
    child.on("error", () => resolve({ mode: "ephemeral" }));
    child.on("close", () => {
      try { resolve(JSON.parse(out)); }
      catch (e) { resolve({ mode: "ephemeral" }); }
    });
  });
}

function openEphemeral(url, BrowserWindow) {
  const partition = "lumi-login-" + crypto.randomBytes(8).toString("hex");
  if (partition.startsWith("persist:")) throw new Error("login session must not persist");
  const win = new BrowserWindow({
    width: 520, height: 760, title: "Sign in", autoHideMenuBar: true, backgroundColor: "#101410",
    webPreferences: { partition, contextIsolation: true, nodeIntegration: false, sandbox: true },
  });
  win.webContents.setWindowOpenHandler(({ url: next }) => {
    if (!isLocalApp(next)) openEphemeral(next, BrowserWindow);
    return { action: "deny" };
  });
  win.loadURL(url);
  return win;
}

async function openSignIn(url, opts) {
  if (isLocalApp(url)) return { mode: "local" };
  const plan = await planSignIn(url, opts);
  if (!plan || plan.mode !== "private" || !Array.isArray(plan.argv) || plan.argv[0] !== "open") {
    if (opts.BrowserWindow) return openEphemeral(url, opts.BrowserWindow);
    return { mode: "ephemeral" };
  }
  const child = spawn(plan.argv[0], plan.argv.slice(1), { detached: true, stdio: "ignore", windowsHide: true });
  child.unref();
  return plan;
}

function watchEphemeralRequests(runtime, BrowserWindow) {
  const file = path.join(runtime, "private-login.json");
  let seen = "";
  fs.watchFile(file, { interval: 400 }, () => {
    let data;
    try { data = JSON.parse(fs.readFileSync(file, "utf8")); }
    catch (e) { return; }
    if (!data || data.id === seen || typeof data.url !== "string" || !data.url.startsWith("https://") || isLocalApp(data.url)) return;
    seen = data.id;
    try { openEphemeral(data.url, BrowserWindow); }
    catch (e) {}
  });
}

module.exports = { isLocalApp, isSignIn, planSignIn, openSignIn, openEphemeral, watchEphemeralRequests };
