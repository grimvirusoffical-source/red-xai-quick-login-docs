// QuickLaunch desktop: a thin window around the local QuickLaunch engine.
// The engine (Go) does everything; this shell starts it, reads the one-time UI
// link from a private pipe and shows the UI. No remote content is loaded.
"use strict";
const { app, BrowserWindow, shell, nativeTheme, ipcMain, Menu, clipboard } = require("electron");
const crypto = require("crypto");
const { spawn } = require("child_process");
const path = require("path");
const fs = require("fs");

const exe = process.platform === "win32" ? "quicklaunch.exe" : "quicklaunch";

function enginePath() {
  if (process.env.QUICKLAUNCH_ENGINE) return process.env.QUICKLAUNCH_ENGINE;
  const packed = path.join(process.resourcesPath || "", "engine", exe);
  if (fs.existsSync(packed)) return packed;
  return path.join(__dirname, "..", "bin", exe); // running from the source tree
}

// Chromium's profile must not land in QuickLaunch's own data folder (same product name on Linux)
app.setPath("userData", path.join(app.getPath("appData"), "QuickLaunch Desktop Shell"));

let engine = null;
let uiURL = null;
let win = null;

function startEngine() {
  return new Promise((resolve, reject) => {
    engine = spawn(enginePath(), ["serve", "--desktop"], { stdio: ["pipe", "pipe", "pipe"], windowsHide: true });
    let buf = "";
    const timer = setTimeout(() => reject(new Error("the QuickLaunch engine did not start in 20 s")), 20000);
    engine.stdout.on("data", (d) => {
      buf += d.toString();
      const m = /QUICKLAUNCH_UI (\S+)/.exec(buf);
      if (m) { clearTimeout(timer); resolve(m[1]); }
    });
    engine.stderr.on("data", (d) => process.stderr.write("[engine] " + d.toString().replace(/qlui_[A-Za-z0-9_]+/g, "qlui_…")));
    engine.on("error", (e) => { clearTimeout(timer); reject(e); });
    engine.on("exit", (code) => { if (!uiURL) { clearTimeout(timer); reject(new Error("engine exited with " + code)); } else if (!app.isQuitting) app.quit(); });
  });
}

function origin(u) { try { return new URL(u).origin; } catch (_) { return ""; } }

function createWindow() {
  win = new BrowserWindow({
    width: 1200, height: 820, minWidth: 820, minHeight: 560,
    title: "QuickLaunch",
    backgroundColor: "#0b0b12", // night theme while loading
    icon: path.join(__dirname, "build", process.platform === "win32" ? "icon.ico" : "icon.png"),
    webPreferences: { contextIsolation: true, nodeIntegration: false, sandbox: true, preload: path.join(__dirname, "preload.js") },
  });
  const own = origin(uiURL);
  // only the local engine is ever shown; everything else opens in the real browser
  win.webContents.setWindowOpenHandler(({ url }) => { if (/^https?:/.test(url)) shell.openExternal(url); return { action: "deny" }; });
  win.webContents.on("will-navigate", (e, url) => { if (origin(url) !== own) { e.preventDefault(); if (/^https?:/.test(url)) shell.openExternal(url); } });
  win.loadURL(uiURL);
  return win;
}

// the UI's Dark / System / Light switch also drives the native title bar
// clipboard auto-clear: only a hash of the copied value is kept, and the clipboard is cleared only
// if it still holds that value (so something the user copied since is left alone)
let clipHash = null, clipTimer = null;
const sha = (t) => crypto.createHash("sha256").update(t).digest("hex");
function clearOurClip() { if (clipHash && sha(clipboard.readText()) === clipHash) clipboard.clear(); clipHash = null; }
ipcMain.on("ql-copy-secret", (_e, text, seconds) => {
  clipboard.writeText(text);
  clipHash = sha(text);
  clearTimeout(clipTimer);
  clipTimer = setTimeout(clearOurClip, Math.min(Math.max(seconds, 5), 300) * 1000);
});
app.on("before-quit", clearOurClip);
ipcMain.on("ql-theme", (_e, t) => { nativeTheme.themeSource = t === "light" ? "light" : t === "system" ? "system" : "dark"; });

app.on("before-quit", () => { app.isQuitting = true; if (engine) { try { engine.stdin.end(); } catch (_) {} } });
app.on("window-all-closed", () => app.quit());

if (!app.requestSingleInstanceLock()) {
  app.quit();
} else {
  app.on("second-instance", () => { if (win) { if (win.isMinimized()) win.restore(); win.focus(); } });
  nativeTheme.themeSource = "dark";
  // native About panel (macOS app menu, Linux/Windows when shown): same copy as the About page
  app.setAboutPanelOptions({
    applicationName: "QuickLaunch", applicationVersion: app.getVersion(), copyright: "© Red-XAI LLC. All rights reserved.",
    credits: "QuickLaunch is developed and maintained by Red-XAI LLC. Red-XAI LLC is wholly owned by GRIM-VIRUS, an independent recording artist who leads development under the alias MainDirectory. © Red-XAI LLC. All rights reserved.",
  });
  app.whenReady().then(async () => {
    if (process.platform !== "darwin") Menu.setApplicationMenu(null);
    try {
      uiURL = await startEngine();
    } catch (e) {
      const { dialog } = require("electron");
      dialog.showErrorBox("QuickLaunch", "Could not start the QuickLaunch engine: " + e.message);
      app.quit();
      return;
    }
    createWindow();
    if (process.env.QUICKLAUNCH_SMOKE) {
      // test hook: report what loaded, then quit (used by test/smoke.js)
      win.webContents.once("did-finish-load", async () => {
        setTimeout(async () => {
          const r = await win.webContents.executeJavaScript("({title: document.title, theme: document.documentElement.dataset.theme, nav: [...document.querySelectorAll('nav button')].map(b => b.textContent), bridge: typeof window.quicklaunchDesktop})");
          r.about = await win.webContents.executeJavaScript("(async () => { [...document.querySelectorAll('nav button')].find(b => b.textContent === 'About').click(); for (let i = 0; i < 40 && !/build \\d/.test((document.getElementById('about-build') || {}).textContent || ''); i++) await new Promise(r => setTimeout(r, 100)); return {text: (document.getElementById('about-text') || {}).textContent, build: (document.getElementById('about-build') || {}).textContent}; })()");
          process.stdout.write("SMOKE " + JSON.stringify(r) + "\n");
          app.quit();
        }, 1500);
      });
    }
    app.on("activate", () => { if (BrowserWindow.getAllWindows().length === 0) createWindow(); });
  });
}
