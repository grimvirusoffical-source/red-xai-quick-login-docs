// LumiAI desktop shell: first-run bootstrap (Python + CUDA/MPS torch + deps via bundled uv) with real
// progress/ETA, then launches the local FastAPI backend and shows the UI.
"use strict";
const { app, BrowserWindow, ipcMain, shell, dialog } = require("electron");
// macOS can skip the first composite until the next click when this occlusion check is on.
if (process.platform === "darwin") app.commandLine.appendSwitch("disable-features", "CalculateNativeWinOcclusion");
const privateBrowser = require("./private-browser");
const { spawn, execFile } = require("child_process");
const fs = require("fs");
const path = require("path");
const os = require("os");
const http = require("http");
const net = require("net");
const crypto = require("crypto");

const HOME = process.env.LUMIAI_ROOT || process.env.TOXICAI_ROOT || path.join(os.homedir(), "LumiAI");
const RUNTIME = path.join(HOME, "runtime");
const VENV = path.join(RUNTIME, "venv");
const DATA = path.join(HOME, "data");
const UV_CACHE = path.join(RUNTIME, "uv-cache");
const IS_WIN = process.platform === "win32";
const RES = app.isPackaged ? process.resourcesPath : path.join(__dirname, "..");
const BACKEND = app.isPackaged ? path.join(RES, "backend") : path.join(RES, "backend");
const REQS = path.join(RES, "requirements.txt");
const plat = require("./platform");
process.env.LUMIAI_ELECTRON = "1";
// Keep .pyc files out of the signed bundle (set before any Python child is spawned; children inherit process.env).
Object.assign(process.env, plat.pythonEnv({ platform: process.platform, home: os.homedir(), userData: app.getPath("userData") }));
const UV = plat.uvPath({ platform: process.platform, arch: process.arch, packaged: app.isPackaged, resources: process.resourcesPath, dir: __dirname });
const PY = IS_WIN ? path.join(VENV, "Scripts", "python.exe") : path.join(VENV, "bin", "python");
const MARKER = path.join(RUNTIME, "ready.json");
const TORCH = { version: "2.7.1", vision: "0.22.1" };

let win, backend, logStream, vtuberWin, backendPort;
const connectCapability = crypto.randomBytes(32).toString("hex");
const connectBridge = require("./lumi-connect").createConnectBridge({
  spawn, fs, shell, python: PY, backend: BACKEND, home: DATA,
  getWindow: () => win, getPort: () => backendPort, capability: connectCapability,
});
fs.mkdirSync(RUNTIME, { recursive: true });
fs.mkdirSync(DATA, { recursive: true });
logStream = fs.createWriteStream(path.join(RUNTIME, "lumiai-desktop.log"), { flags: "a" });
logStream.on("error", () => {});
// One broken pipe (EPIPE on a log/child stream) used to throw an unhandled 'error' and kill the whole app.
process.on("uncaughtException", e => { try { logStream.write(`[${new Date().toISOString()}] uncaught ${e && e.stack || e}\n`); } catch (_) {} });
process.on("unhandledRejection", e => { try { logStream.write(`[${new Date().toISOString()}] unhandled ${e && e.stack || e}\n`); } catch (_) {} });
const log = m => { logStream.write(`[${new Date().toISOString()}] ${m}\n`); send("log", m); };
const send = (ch, d) => { if (win && !win.isDestroyed()) win.webContents.send(ch, d); };

function sh(cmd, args, opts = {}) {
  return new Promise((resolve, reject) => {
    log(`$ ${path.basename(cmd)} ${args.join(" ")}`);
    const p = spawn(cmd, args, { env: Object.assign({}, process.env, { UV_CACHE_DIR: UV_CACHE, UV_PYTHON_INSTALL_DIR: path.join(RUNTIME, "python") }, opts.env || {}), windowsHide: true });
    let out = "";
    const onData = d => { const s = d.toString(); out += s; s.split(/\r?\n/).filter(Boolean).forEach(l => log(l.slice(0, 300))); };
    p.stdout.on("data", onData); p.stderr.on("data", onData);
    p.on("error", reject);
    p.on("close", code => code === 0 ? resolve(out) : reject(new Error(`${path.basename(cmd)} exited with ${code}\n${out.slice(-1500)}`)));
  });
}

function dirSize(dir) {
  let total = 0;
  const stack = [dir];
  while (stack.length) {
    const d = stack.pop();
    let entries;
    try { entries = fs.readdirSync(d, { withFileTypes: true }); } catch (e) { continue; }
    for (const e of entries) {
      const p = path.join(d, e.name);
      if (e.isDirectory()) stack.push(p);
      else { try { total += fs.statSync(p).size; } catch (e2) { /* file in flux */ } }
    }
  }
  return total;
}

// Byte-measured progress: watches the uv cache grow while packages download; ETA from measured throughput.
function watchBytes(stepName, expectedBytes, base, span) {
  const start = dirSize(UV_CACHE);
  let lastT = Date.now(), lastB = 0, rate = null;
  const t = setInterval(() => {
    const got = Math.max(0, dirSize(UV_CACHE) - start);
    const now = Date.now(), dt = (now - lastT) / 1000;
    if (dt > 0 && got > lastB) { const inst = (got - lastB) / dt; rate = rate == null ? inst : 0.3 * inst + 0.7 * rate; lastT = now; lastB = got; }
    const frac = Math.min(0.99, got / expectedBytes);
    const eta = rate ? Math.max(0, (expectedBytes - got) / rate) : null;
    send("progress", { step: stepName, percent: base + span * frac, eta, detail: `${(got / 1e9).toFixed(2)} GB of ~${(expectedBytes / 1e9).toFixed(1)} GB (estimated)` + (rate ? ` - ${(rate / 1e6).toFixed(1)} MB/s` : "") });
  }, 2000);
  return () => clearInterval(t);
}

function gpuInfo() {
  return new Promise(resolve => {
    execFile("nvidia-smi", ["--query-gpu=name,memory.total,compute_cap", "--format=csv,noheader,nounits"], { windowsHide: true }, (err, stdout) => {
      if (err || !stdout.trim()) return resolve(null);
      const [name, mem, cap] = stdout.trim().split("\n")[0].split(",").map(s => s.trim());
      resolve({ name, vramGb: Math.round(Number(mem) / 102.4) / 10, computeCap: Number(cap) });
    });
  });
}

function reqHash() {
  return crypto.createHash("sha256").update(fs.readFileSync(REQS)).update(JSON.stringify(TORCH)).digest("hex").slice(0, 16);
}

async function bootstrap() {
  const want = reqHash();
  try { const m = JSON.parse(fs.readFileSync(MARKER, "utf8")); if (m.hash === want && fs.existsSync(PY)) return m; } catch (e) { /* first run */ }
  const gpu = await gpuInfo();
  log(gpu ? `GPU: ${gpu.name} ${gpu.vramGb} GB (compute ${gpu.computeCap})` : "No NVIDIA GPU found (nvidia-smi unavailable)");
  send("gpu", gpu);
  send("progress", { step: "Installing Python 3.11 (private copy)", percent: 1 });
  await sh(UV, ["python", "install", "3.11"]);
  send("progress", { step: "Creating virtual environment", percent: 5 });
  if (!fs.existsSync(PY)) await sh(UV, ["venv", "--python", "3.11", VENV]);
  const plan = plat.torchPlan({ platform: process.platform, arch: process.arch, gpu, torch: TORCH });
  const index = plan.index;
  const torchArgs = ["pip", "install", "--python", PY, `torch==${plan.version}`, `torchvision==${plan.vision}`, ...plan.extra];
  if (index) torchArgs.push("--index-url", `https://download.pytorch.org/whl/${index}`);
  send("progress", { step: `Downloading PyTorch (${plan.label})`, percent: 6 });
  let stop = watchBytes(`Downloading PyTorch (${plan.label})`, plan.expectedBytes, 6, 59);
  try { await sh(UV, torchArgs); } finally { stop(); }
  send("progress", { step: "Installing AI libraries", percent: 65 });
  stop = watchBytes("Installing AI libraries (diffusers, transformers, onnxruntime...)", 2.0e9, 65, 33);
  try {
    try { await sh(UV, ["pip", "install", "--python", PY, "-r", REQS, ...plat.reqsExtraArgs({ platform: process.platform, arch: process.arch })]); }
    catch (e) {
      const fb = plat.llamaSourceFallback({ platform: process.platform, error: String(e && e.message || e) });
      if (!fb) throw e;
      log("llama-cpp-python wheel failed - building it from source with Metal (a few minutes)");
      send("progress", { step: "Building llama-cpp-python with Metal (from source)", percent: 80 });
      await sh(UV, ["pip", "install", "--python", PY, ...fb.args], { env: fb.env });
      await sh(UV, ["pip", "install", "--python", PY, "-r", REQS, ...plat.reqsExtraArgs({ platform: process.platform, arch: process.arch })]);
    }
  } finally { stop(); }
  send("progress", { step: "Installing the private review browser (Chromium)", percent: 98 });
  try { await sh(PY, ["-m", "playwright", "install", "chromium"]); } catch (e) { log("playwright chromium install failed (site reviewer will try system Chrome): " + e.message); }
  const m = { hash: want, torchIndex: index, torch: plan.label, arch: process.arch, gpu, installed: new Date().toISOString() };
  fs.writeFileSync(MARKER, JSON.stringify(m, null, 2));
  send("progress", { step: "Runtime ready", percent: 100, eta: 0 });
  return m;
}

function freePort(start = 7860) {
  return new Promise(resolve => {
    const s = net.createServer();
    s.once("error", () => resolve(freePort(start + 1)));
    s.once("listening", () => s.close(() => resolve(start)));
    s.listen(start, "127.0.0.1");
  });
}

function waitHealthy(port, timeoutMs = 120000) {
  const end = Date.now() + timeoutMs;
  return new Promise((resolve, reject) => {
    const tick = () => {
      const req = http.get({ host: "127.0.0.1", port, path: "/api/health", timeout: 2000 }, res => {
        if (res.statusCode === 200) return resolve();
        retry();
      });
      req.on("error", retry); req.on("timeout", () => { req.destroy(); retry(); });
    };
    const retry = () => Date.now() > end ? reject(new Error("backend did not start - see " + path.join(RUNTIME, "lumiai-desktop.log"))) : setTimeout(tick, 700);
    tick();
  });
}

let restarts = [];
async function startBackend(fixedPort) {
  const port = fixedPort || await freePort();
  send("progress", { step: "Starting LumiAI engine", percent: 100 });
  const huntDist = app.isPackaged ? path.join(RES, "red-xai-hunt") : path.join(RES, "red-xai-hunt");
  backend = spawn(PY, ["-m", "toxicai", "--port", String(port), "--home", DATA], {
    cwd: BACKEND, env: Object.assign({}, process.env, {
      PYTHONPATH: BACKEND, PYTHONUNBUFFERED: "1", HF_HUB_DISABLE_TELEMETRY: "1",
      LUMIAI_HUNT_ROOT: huntDist, LUMIAI_ELECTRON: "1",
      LUMIAI_CONNECT_NATIVE_CAPABILITY: connectCapability,
    }, plat.backendEnv({ platform: process.platform })), windowsHide: true });
  backend.stdout.on("data", d => logStream.write(d)); backend.stderr.on("data", d => logStream.write(d));
  for (const st of [backend.stdin, backend.stdout, backend.stderr]) if (st) st.on("error", e => log("backend pipe " + e.code));
  backend.on("error", e => log("backend spawn error " + e.message));
  // Supervisor: a crash (e.g. a native segfault) restarts the engine on the same port and reloads the window.
  backend.on("exit", (code, sig) => {
    log(`backend exited (${code}${sig ? " " + sig : ""})`);
    if (app.isQuitting) return;
    const now = Date.now(); restarts = restarts.filter(t => now - t < 600000); restarts.push(now);
    if (restarts.length > 5) { dialog.showErrorBox("LumiAI", "The engine keeps crashing (5 times in 10 min). Log: " + path.join(RUNTIME, "lumiai-desktop.log")); return; }
    setTimeout(() => startBackend(port).then(() => {
      log("backend restarted"); for (const w of BrowserWindow.getAllWindows()) if (!w.isDestroyed()) w.webContents.reload();
    }).catch(e => log("restart failed " + e.message)), 1500 * restarts.length);
  });
  await waitHealthy(port);
  return port;
}

async function main() {
  win = new BrowserWindow({ width: 1400, height: 900, minWidth: 900, minHeight: 600, backgroundColor: "#050805", title: "LumiAI",
    icon: path.join(__dirname, "build", "icon.png"), autoHideMenuBar: true,
    webPreferences: { preload: path.join(__dirname, "preload.js"), contextIsolation: true, nodeIntegration: false, backgroundThrottling: false } });
  privateBrowser.watchEphemeralRequests(RUNTIME, BrowserWindow);
  win.webContents.setWindowOpenHandler(({ url }) => {
    if (privateBrowser.isSignIn(url)) {
      privateBrowser.openSignIn(url, {
        python: fs.existsSync(PY) ? PY : "python3", backend: BACKEND, BrowserWindow,
      }).catch(() => {});
      return { action: "deny" };
    }
    if (!privateBrowser.isLocalApp(url)) shell.openExternal(url);
    return { action: "deny" };
  });
  win.webContents.on("did-start-navigation", (_event, _url, isInPlace, isMainFrame) => {
    if (isMainFrame && !isInPlace) connectBridge.cancel();
  });
  win.on("closed", () => connectBridge.stop());
  await win.loadFile(path.join(__dirname, "bootstrap.html"));
  try {
    await bootstrap();
    const port = await startBackend();
    backendPort = port;
    await win.loadURL(`http://127.0.0.1:${port}/`);
  } catch (e) {
    log("ERROR " + e.stack);
    send("failed", String(e.message || e));
  }
}

// VTuber avatar window: frameless + transparent so it can sit on the desktop or be window-captured by OBS
// (OBS can also use a Browser Source on http://127.0.0.1:<port>/vtuber?obs directly).
function openVtuber(opts = {}) {
  if (!backendPort) return false;
  if (vtuberWin && !vtuberWin.isDestroyed()) { vtuberWin.focus(); return true; }
  const overlay = !!opts.obs || !!opts.overlay;      // transparent avatar-only window vs the full streaming dashboard
  vtuberWin = new BrowserWindow(overlay
    ? { width: 560, height: 820, transparent: true, frame: false, hasShadow: false, backgroundColor: "#00000000",
        alwaysOnTop: !!opts.onTop, title: "Tentari", resizable: true,
        webPreferences: { contextIsolation: true, nodeIntegration: false, webviewTag: true } }
    : { width: 1440, height: 900, minWidth: 1000, minHeight: 640, backgroundColor: "#0a0710", title: "Tentari",
        titleBarStyle: process.platform === "darwin" ? "hiddenInset" : "default", alwaysOnTop: !!opts.onTop,
        webPreferences: { contextIsolation: true, nodeIntegration: false, webviewTag: true } });
  // streaming-box <webview>: no node, no preload, no popups
  vtuberWin.webContents.on("will-attach-webview", (_e, prefs, params) => {
    delete prefs.preload; prefs.nodeIntegration = false; prefs.contextIsolation = true;
    if (!/^https?:/.test(params.src || "")) params.src = "about:blank";
  });
  vtuberWin.webContents.on("did-attach-webview", (_e, wc) => wc.setWindowOpenHandler(({ url }) => { wc.loadURL(url); return { action: "deny" }; }));
  vtuberWin.loadURL(`http://127.0.0.1:${backendPort}/vtuber${overlay ? "?obs" : ""}`);
  vtuberWin.webContents.session.setPermissionRequestHandler((wc, perm, cb) => cb(perm === "media"));
  return true;
}
ipcMain.handle("open-vtuber", (_e, opts) => openVtuber(opts || {}));
ipcMain.handle("lumi-connect", (event, action, payload) => connectBridge.invoke(event, action, payload));
ipcMain.handle("open-logs", () => shell.openPath(RUNTIME));
ipcMain.handle("open-data", () => shell.openPath(DATA));
ipcMain.handle("retry", () => { app.relaunch(); app.exit(0); });
app.whenReady().then(main);
app.on("before-quit", () => { app.isQuitting = true; connectBridge.stop(); if (backend) backend.kill(); });
app.on("window-all-closed", () => app.quit());
