// Shared viewport helpers for the VTuber stage, the Looks 3D viewer and the face bubble:
//  - createViewState(name): camera + 3D background persisted per viewport in the backend
//    (/api/vtuber/viewport/<name>, survives cache clears/restarts) with localStorage as fallback.
//    Saves on change (debounced) and on page leave (sendBeacon), restores on return.
//  - bindPointer(): left-drag rotate, middle-drag / shift+drag / right-drag pan, wheel zoom,
//    pinch (ctrl+wheel) zoom, two-finger trackpad drag pan.
//  - mountControls(): on-screen arrows (move), zoom, turn, Reset view and the 3D background picker.
//  - buildBackground(): lightweight procedural 3D environments (original, code-generated = CC0), or "none"
//    which keeps the canvas fully transparent for OBS / VTube Studio alpha.
import * as THREE from "three";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";

export const BACKGROUNDS = [
  ["none", "None (transparent – OBS/VTS alpha)"], ["emo_bedroom", "Emo bedroom (TV glow) – stream default"], ["stream_room", "Stream room"], ["gothic_bedroom", "Gothic bedroom"],
  ["neon_city", "Neon city"], ["night_sky", "Night sky"], ["studio", "Studio"],
];
const LS = n => "lumi.viewport." + n;

export function createViewState(name, { persist = true } = {}) {
  let cur = { camera: null, background: "none" }, timer = null, dirty = false;
  const url = "/api/vtuber/viewport/" + name;
  const local = () => { try { return JSON.parse(localStorage.getItem(LS(name)) || "null"); } catch (e) { return null; } };
  const ready = (async () => {
    if (!persist) return cur;
    let d = null;
    try { const r = await fetch(url); if (r.ok) d = await r.json(); } catch (e) { /* backend down */ }
    const l = local();
    if (!d || (!d.camera && l && l.camera && d.background === "none")) d = Object.assign({}, d || {}, l || {});
    cur = { camera: d.camera || null, background: d.background || "none" };
    return cur;
  })();
  function push(sync) {
    if (!dirty || !persist) return; dirty = false;
    const body = JSON.stringify(cur);
    if (sync && navigator.sendBeacon) { navigator.sendBeacon(url, new Blob([body], { type: "application/json" })); return; }
    fetch(url, { method: "PUT", headers: { "Content-Type": "application/json" }, body, keepalive: true }).catch(() => {});
  }
  function save(patch) {
    if (!persist) return;
    Object.assign(cur, patch); dirty = true;
    try { localStorage.setItem(LS(name), JSON.stringify(cur)); } catch (e) {}
    clearTimeout(timer); timer = setTimeout(() => push(false), 600);
  }
  const leave = () => { clearTimeout(timer); push(true); };
  addEventListener("pagehide", leave);
  document.addEventListener("visibilitychange", () => { if (document.visibilityState === "hidden") leave(); });
  return { ready, save, flush: leave, get current() { return cur; } };
}

export function bindPointer(canvas, h) {
  // h: { rotate(dx,dy), pan(dx,dy), zoom(factor) }   (pixels; factor > 1 = closer)
  let drag = null;
  canvas.addEventListener("contextmenu", e => e.preventDefault());
  canvas.addEventListener("pointerdown", e => {
    const pan = e.button === 1 || e.button === 2 || e.shiftKey;
    if (e.button === 1) e.preventDefault();
    drag = { x: e.clientX, y: e.clientY, pan }; canvas.setPointerCapture(e.pointerId);
    canvas.style.cursor = pan ? "move" : "grabbing";
  });
  canvas.addEventListener("pointermove", e => {
    if (!drag) return;
    const dx = e.clientX - drag.x, dy = e.clientY - drag.y; drag.x = e.clientX; drag.y = e.clientY;
    (drag.pan ? h.pan : h.rotate)(dx, dy);
  });
  const up = () => { if (drag) { drag = null; canvas.style.cursor = ""; h.end && h.end(); } };
  canvas.addEventListener("dblclick", e => { e.preventDefault(); h.focus && h.focus(); });
  canvas.addEventListener("pointerup", up); canvas.addEventListener("pointercancel", up);
  canvas.addEventListener("wheel", e => {
    e.preventDefault();
    if (e.ctrlKey) h.zoom(Math.exp(-e.deltaY * 0.01));                       // trackpad pinch
    else if (e.shiftKey) h.pan(-e.deltaX - e.deltaY, 0);
    else {
      // two-finger trackpad drag = small pixel deltas, often with a deltaX; a mouse wheel = big notches, no deltaX
      const trackpad = e.deltaMode === 0 && (Math.abs(e.deltaX) > 0 || (Math.abs(e.deltaY) < 40 && !Number.isInteger(e.deltaY)));
      if (trackpad) h.pan(-e.deltaX, -e.deltaY);
      else h.zoom(Math.exp(-e.deltaY * 0.0015));
    }
    h.end && h.end();
  }, { passive: false });
}

export function mountControls(parent, h, { background = true, style = "", lockSource = false } = {}) {
  // h: { pan(dx,dy), zoom(f), rotate(dx,dy), reset(), setBackground(id), end() }
  const el = document.createElement("div");
  el.className = "vpControls";
  el.style.cssText = "position:absolute;z-index:5;display:flex;gap:4px;align-items:center;flex-wrap:wrap;padding:6px 8px;" +
    "border-radius:12px;background:rgba(14,10,22,.72);border:1px solid rgba(176,112,255,.35);backdrop-filter:blur(6px);" +
    "font:12px system-ui;color:#e9e2f5;user-select:none;" + style;
  const b = (label, title, fn) => `<button type="button" data-a="${fn}" title="${title}" style="min-width:28px;padding:4px 7px;border-radius:8px;border:1px solid rgba(255,255,255,.14);background:rgba(255,255,255,.06);color:inherit;cursor:pointer">${label}</button>`;
  el.innerHTML = b("←", "Move left", "l") + b("↑", "Move up", "u") + b("↓", "Move down", "d") + b("→", "Move right", "r") +
    b("◎ Focus", "Frame her (F / double-click)", "focus") + b("+", "Zoom in", "zi") + b("−", "Zoom out", "zo") + b("⟲", "Turn left", "tl") + b("⟳", "Turn right", "tr") + b("Reset view", "Reset camera", "reset") +
    (background ? `<select id="bgSel" title="3D background" style="padding:4px;border-radius:8px;background:#151020;color:inherit;border:1px solid rgba(255,255,255,.14)">${BACKGROUNDS.map(([v, n]) => `<option value="${v}">${n}</option>`).join("")}</select>` : "") +
    (lockSource ? `<button type="button" id="lockBtn" aria-pressed="false" title="Lock this camera for every page (Reviews bubble, VTuber stage, OBS)" style="padding:4px 9px;border-radius:8px;border:1px solid rgba(176,112,255,.6);background:rgba(176,112,255,.12);color:inherit;cursor:pointer">🔓 Lock camera</button>`
      : `<span id="lockInd" style="display:none;padding:3px 8px;border-radius:8px;background:rgba(176,112,255,.25);border:1px solid rgba(176,112,255,.6)">🔒 Locked from Looks <button type="button" id="unlockBtn" style="margin-left:4px;padding:1px 6px;border-radius:6px;border:1px solid rgba(255,255,255,.25);background:transparent;color:inherit;cursor:pointer">Unlock</button></span>`) +
    `<span class="hint" style="opacity:.7;margin-left:4px">drag = turn · right/middle/shift-drag or two-finger = move · scroll/pinch = zoom</span>`;
  const step = 24, acts = { l: () => h.pan(-step, 0), r: () => h.pan(step, 0), u: () => h.pan(0, -step), d: () => h.pan(0, step),   // arrows move HER on screen
    zi: () => h.zoom(1.12), zo: () => h.zoom(1 / 1.12), tl: () => h.rotate(-30, 0), tr: () => h.rotate(30, 0), reset: () => h.reset(), focus: () => h.focus && h.focus() };
  let rep = null;
  el.addEventListener("pointerdown", e => {
    const a = e.target.dataset && e.target.dataset.a; if (!a || !acts[a]) return;
    acts[a](); h.end && h.end();
    if (a !== "reset" && a !== "focus") rep = setInterval(() => { acts[a](); h.end && h.end(); }, 90);
  });
  const stop = () => { clearInterval(rep); rep = null; };
  el.addEventListener("pointerup", stop); el.addEventListener("pointerleave", stop);
  const sel = el.querySelector("#bgSel");
  if (sel) fetch("/api/vtuber/backgrounds").then(r => r.json()).then(j => {
    const cur = sel.dataset.want || sel.value;
    for (const b of j.backgrounds || []) { const o = document.createElement("option"); o.value = "gen:" + b.id; o.textContent = "✦ " + b.name; sel.appendChild(o); }
    sel.value = cur;
  }).catch(() => {});
  if (sel) sel.addEventListener("change", () => h.setBackground(sel.value));
  const lockBtn = el.querySelector("#lockBtn"), lockInd = el.querySelector("#lockInd"), unlockBtn = el.querySelector("#unlockBtn");
  let isLocked = false;
  if (lockBtn) lockBtn.addEventListener("click", () => h.lock && h.lock(!isLocked));
  if (unlockBtn) unlockBtn.addEventListener("click", () => h.unlock && h.unlock());
  parent.appendChild(el);
  return { el, setBackgroundValue(v) { if (sel) { sel.dataset.want = v; sel.value = v; } },
    setLocked(on) {
      isLocked = !!on;
      if (lockBtn) { lockBtn.textContent = on ? "🔒 Camera locked" : "🔓 Lock camera"; lockBtn.setAttribute("aria-pressed", String(!!on));
        lockBtn.style.background = on ? "rgba(176,112,255,.55)" : "rgba(176,112,255,.12)"; }
      if (lockInd) lockInd.style.display = on ? "inline-block" : "none";
      el.querySelectorAll("button[data-a]").forEach(b => { if (!lockSource) { b.disabled = !!on; b.style.opacity = on ? ".4" : ""; } });
    } };
}

// ---------------- procedural 3D backgrounds (no textures downloaded; everything is code = CC0) ----------------
function windowsTexture(cols, rows, lit, colors) {
  const c = document.createElement("canvas"); c.width = cols * 8; c.height = rows * 12;
  const g = c.getContext("2d"); g.fillStyle = "#07040e"; g.fillRect(0, 0, c.width, c.height);
  for (let y = 0; y < rows; y++) for (let x = 0; x < cols; x++) if (Math.random() < lit) {
    g.fillStyle = colors[(x * 7 + y * 3) % colors.length]; g.fillRect(x * 8 + 2, y * 12 + 3, 4, 6);
  }
  const t = new THREE.CanvasTexture(c); t.colorSpace = THREE.SRGBColorSpace; t.magFilter = THREE.NearestFilter; return t;
}
const basic = (color, extra = {}) => new THREE.MeshBasicMaterial(Object.assign({ color }, extra));
function box(w, h, d, mat, x, y, z) { const m = new THREE.Mesh(new THREE.BoxGeometry(w, h, d), mat); m.position.set(x, y, z); return m; }
function stars(n, r, size = 0.05) {
  const p = new Float32Array(n * 3);
  for (let i = 0; i < n; i++) { const u = Math.random() * 2 - 1, a = Math.random() * Math.PI * 2, s = Math.sqrt(1 - u * u);
    p.set([Math.cos(a) * s * r, Math.abs(u) * r * 0.9 + 1, Math.sin(a) * s * r], i * 3); }
  const g = new THREE.BufferGeometry(); g.setAttribute("position", new THREE.BufferAttribute(p, 3));
  return new THREE.Points(g, new THREE.PointsMaterial({ color: 0xffffff, size, sizeAttenuation: true }));
}

function posterTex(lines, fg, bg, accent, style) {
  // original stylized type posters (band names only - no official logos or artwork)
  const c = document.createElement("canvas"); c.width = 256; c.height = 360; const x = c.getContext("2d");
  x.fillStyle = bg; x.fillRect(0, 0, 256, 360);
  x.strokeStyle = accent; x.lineWidth = 3;
  if (style === 0) { for (let i = 0; i < 9; i++) { x.beginPath(); x.moveTo(0, 40 + i * 36); x.lineTo(256, 20 + i * 40); x.stroke(); } }
  if (style === 1) { x.beginPath(); x.arc(128, 150, 80, 0, Math.PI * 2); x.stroke(); x.beginPath(); x.arc(128, 150, 50, 0, Math.PI * 2); x.stroke(); }
  if (style === 2) { for (let i = 0; i < 5; i++) x.strokeRect(20 + i * 10, 30 + i * 10, 216 - i * 20, 240 - i * 20); }
  x.fillStyle = fg; x.textAlign = "center";
  lines.forEach((t, i) => { x.font = `bold ${t.length > 9 ? 30 : 40}px Impact, "Arial Black", sans-serif`; x.fillText(t, 128, 260 + i * 38); });
  x.fillStyle = accent; x.fillRect(30, 335, 196, 4);
  const tex = new THREE.CanvasTexture(c); tex.colorSpace = THREE.SRGBColorSpace; return tex;
}

const BUILDERS = {
  // default stream room: an emo girl's dark bedroom lit only by a glowing CRT TV (blue flicker), band-name posters
  emo_bedroom(g) {
    g.userData.bg = 0x030307;
    const dim = k => basic(k);
    const room = new THREE.Mesh(new THREE.BoxGeometry(7, 3.2, 7), dim(0x0b0b14)); room.material.side = THREE.BackSide; room.position.set(0, 1.6, 0.5); g.add(room);
    const floor = new THREE.Mesh(new THREE.PlaneGeometry(7, 7), dim(0x08080d)); floor.rotation.x = -Math.PI / 2; floor.position.set(0, 0.001, 0.5); g.add(floor);
    // TV on a low stand, front-left, screen facing the room; its glow is the only light
    g.add(box(1.1, 0.5, 0.5, dim(0x0d0d12), -1.9, 0.25, -2.2));
    g.add(box(0.9, 0.7, 0.6, dim(0x15151c), -1.9, 0.85, -2.2));
    const scr = box(0.72, 0.52, 0.01, basic(0x6fa8ff), -1.9, 0.87, -1.89); scr.userData.tv = true; g.add(scr);
    const pool = new THREE.Mesh(new THREE.CircleGeometry(2.2, 48), basic(0x2a4f9a, { transparent: true, opacity: 0.22 }));
    pool.rotation.x = -Math.PI / 2; pool.position.set(-1.3, 0.004, -0.9); pool.userData.tv = true; g.add(pool);
    const wash = new THREE.Mesh(new THREE.PlaneGeometry(3.2, 2.4), basic(0x2d58b0, { transparent: true, opacity: 0.12 }));
    wash.position.set(-1.0, 1.4, -2.96); wash.userData.tv = true; g.add(wash);
    const tvLight = new THREE.PointLight(0x7aa8ff, 2.2, 7, 1.6); tvLight.position.set(-1.6, 1.0, -1.4); tvLight.userData.tvLight = true; g.add(tvLight);
    g.add(new THREE.AmbientLight(0x1a1a33, 0.25));
    // posters (stylized band names in original type - no logos/artwork)
    const P = [[["ESCAPE", "THE FATE"], "#e8e8e8", "#160b0b", "#b3122e", 0, 0.2],
               [["MY CHEMICAL", "ROMANCE"], "#f2f2f2", "#0c0c0c", "#8a8a8a", 1, 1.15],
               [["FIVE FINGER", "DEATH PUNCH"], "#e6d3a3", "#120f08", "#8b6b1f", 2, 2.1]];
    P.forEach(([t, fg, bg, ac, st, x]) => {
      const m = new THREE.Mesh(new THREE.PlaneGeometry(0.62, 0.87), new THREE.MeshBasicMaterial({ map: posterTex(t, fg, bg, ac, st), color: 0x5a6a90 }));
      m.position.set(x, 1.85, -2.95); m.rotation.z = (st - 1) * 0.03; g.add(m);
    });
    // bed with dark sheets + band-tee pile, desk chair silhouette, cables
    g.add(box(1.9, 0.42, 2.1, dim(0x12101a), 2.2, 0.21, -1.5)); g.add(box(1.9, 0.08, 2.1, dim(0x1b1626), 2.2, 0.46, -1.5));
    g.add(box(0.6, 0.15, 0.4, dim(0x221a2e), 2.4, 0.56, -2.3));
    g.add(box(0.5, 0.06, 0.5, dim(0x0e0e14), -0.2, 0.45, -2.4)); g.add(box(0.5, 0.6, 0.06, dim(0x0e0e14), -0.2, 0.78, -2.62));
  },

  studio(g) {
    g.userData.bg = 0x24222b;
    const floor = new THREE.Mesh(new THREE.CircleGeometry(9, 64), basic(0x34313c)); floor.rotation.x = -Math.PI / 2; floor.position.y = -0.002; g.add(floor);
    const cyc = new THREE.Mesh(new THREE.CylinderGeometry(6, 6, 7, 64, 1, true, Math.PI * 0.6, Math.PI * 0.8), basic(0x3b3845, { side: THREE.BackSide }));
    cyc.position.set(0, 3.5, 1.5); g.add(cyc);
    [[-2.4, 0xfff1dd], [2.4, 0xdde6ff]].forEach(([x, c]) => { g.add(box(0.9, 1.3, 0.06, basic(c), x, 2.6, -3.2)); g.add(box(0.04, 2.6, 0.04, basic(0x111111), x, 1.3, -3.2)); });
  },
  stream_room(g) {
    g.userData.bg = 0x120a1c;
    const room = new THREE.Mesh(new THREE.BoxGeometry(7, 3.2, 7), basic(0x1d1229, { side: THREE.BackSide })); room.position.set(0, 1.6, 0.5); g.add(room);
    const floor = new THREE.Mesh(new THREE.PlaneGeometry(7, 7), basic(0x140d1d)); floor.rotation.x = -Math.PI / 2; floor.position.set(0, 0.001, 0.5); g.add(floor);
    [[0.25, 0xb070ff], [2.9, 0xff3cac]].forEach(([y, c]) => g.add(box(6.8, 0.04, 0.03, basic(c), 0, y, -2.97)));            // LED strips
    g.add(box(0.05, 2.6, 0.03, basic(0x37e6ff), -3.45, 1.5, -1));
    [[-2.2, 1.9, 0x5b2a86], [-1.2, 2.05, 0x2a6186], [2.1, 1.9, 0x86283f]].forEach(([x, y, c]) => g.add(box(0.7, 0.95, 0.02, basic(c), x, y, -2.96))); // posters
    g.add(box(2.2, 0.06, 0.7, basic(0x2a1f36), 1.9, 0.75, -2.5)); g.add(box(0.9, 0.5, 0.05, basic(0x0e1a2a), 1.9, 1.1, -2.75)); // desk + monitor
    g.add(box(0.86, 0.44, 0.01, basic(0x3c7cff), 1.9, 1.1, -2.72));
    g.add(box(1.6, 0.04, 0.3, basic(0x2a1f36), -2.2, 1.2, -2.85)); for (let i = 0; i < 5; i++) g.add(box(0.12, 0.2 + (i % 3) * 0.06, 0.12, basic([0xb070ff, 0xff3cac, 0x37e6ff][i % 3]), -2.8 + i * 0.3, 1.33, -2.85));
  },
  gothic_bedroom(g) {
    g.userData.bg = 0x0c0608;
    const room = new THREE.Mesh(new THREE.BoxGeometry(7.5, 3.6, 7.5), basic(0x241016, { side: THREE.BackSide })); room.position.set(0, 1.8, 0.5); g.add(room);
    const floor = new THREE.Mesh(new THREE.PlaneGeometry(7.5, 7.5), basic(0x1a0c0e)); floor.rotation.x = -Math.PI / 2; floor.position.set(0, 0.001, 0.5); g.add(floor);
    const rug = new THREE.Mesh(new THREE.CircleGeometry(1.2, 48), basic(0x3a0f22)); rug.rotation.x = -Math.PI / 2; rug.position.y = 0.003; g.add(rug);
    // arched moonlit window
    const win = new THREE.Shape(); win.moveTo(-0.6, 0); win.lineTo(-0.6, 1.2); win.absarc(0, 1.2, 0.6, Math.PI, 0, true); win.lineTo(0.6, 0); win.lineTo(-0.6, 0);
    const wm = new THREE.Mesh(new THREE.ShapeGeometry(win), basic(0x2c3d6e)); wm.position.set(0, 1.1, -3.24); g.add(wm);
    g.add(box(0.04, 1.8, 0.02, basic(0x0b0507), 0, 1.95, -3.23)); g.add(box(1.2, 0.04, 0.02, basic(0x0b0507), 0, 1.75, -3.23));
    const moon = new THREE.Mesh(new THREE.CircleGeometry(0.16, 32), basic(0xe8e6ff)); moon.position.set(0.25, 2.25, -3.22); g.add(moon);
    // four-poster bed
    const wood = basic(0x1a0a10), sheet = basic(0x4a1030);
    g.add(box(2.0, 0.45, 2.2, sheet, -2.3, 0.3, -1.9)); g.add(box(2.1, 1.1, 0.08, wood, -2.3, 0.75, -3.0));
    [[-3.3, -3.0], [-1.3, -3.0], [-3.3, -0.8], [-1.3, -0.8]].forEach(([x, z]) => g.add(box(0.08, 2.4, 0.08, wood, x, 1.2, z)));
    g.add(box(2.1, 0.05, 2.3, basic(0x2b0818, { transparent: true, opacity: 0.85 }), -2.3, 2.4, -1.9));
    // candles
    [[1.6, 0.9, -2.9], [1.9, 0.9, -2.9], [2.2, 0.9, -2.9]].forEach(([x, y, z], i) => {
      g.add(box(0.07, 0.18 + i * 0.05, 0.07, basic(0xe9e2d0), x, y + i * 0.025, z));
      const f = new THREE.Mesh(new THREE.SphereGeometry(0.025, 8, 8), basic(0xffb347)); f.position.set(x, y + 0.13 + i * 0.05, z); f.userData.flicker = true; g.add(f);
    });
    g.add(box(1.0, 0.8, 0.5, wood, 1.9, 0.4, -2.9));
  },
  neon_city(g) {
    g.userData.bg = 0x06020f; g.userData.fog = [0x10052a, 6, 160];
    const grid = new THREE.GridHelper(60, 60, 0xff3cac, 0x5b2a86); grid.position.y = 0.001; g.add(grid);
    const ground = new THREE.Mesh(new THREE.PlaneGeometry(60, 60), basic(0x07030f)); ground.rotation.x = -Math.PI / 2; g.add(ground);
    const cols = [0xff3cac, 0x37e6ff, 0xb070ff, 0xffe066];
    for (let i = 0; i < 46; i++) {
      const a = Math.PI * (0.15 + Math.random() * 0.7) + Math.PI, r = 9 + Math.random() * 14;
      const w = 1 + Math.random() * 2.2, h = 3 + Math.random() * 13;
      const tex = windowsTexture(Math.ceil(w * 4), Math.ceil(h * 2.5), 0.35, ["#ffd27a", "#7af0ff", "#ff7ad9", "#c9a2ff"]);
      const m = box(w, h, w, basic(0xffffff, { map: tex }), Math.cos(a) * r, h / 2, Math.sin(a) * r + 1);
      g.add(m);
      if (i % 3 === 0) g.add(box(w * 0.9, 0.08, 0.02, basic(cols[i % 4]), m.position.x, h * (0.4 + Math.random() * 0.5), m.position.z + w / 2 + 0.02));
    }
    g.add(stars(400, 45, 0.12));
  },
  night_sky(g) {
    g.userData.bg = 0x050818; g.userData.fog = [0x0a0f2a, 10, 200];
    g.add(stars(1600, 40, 0.09));
    const moon = new THREE.Mesh(new THREE.SphereGeometry(1.6, 32, 32), basic(0xf2efe0)); moon.position.set(-9, 11, -24); g.add(moon);
    const glow = new THREE.Mesh(new THREE.SphereGeometry(2.6, 32, 32), basic(0x8a9cff, { transparent: true, opacity: 0.12 })); glow.position.copy(moon.position); g.add(glow);
    const hill = new THREE.Mesh(new THREE.CircleGeometry(30, 64), basic(0x0b0f22)); hill.rotation.x = -Math.PI / 2; g.add(hill);
    for (let i = 0; i < 18; i++) { const a = Math.PI + Math.random() * Math.PI, r = 12 + Math.random() * 10;            // distant hills
      const m = new THREE.Mesh(new THREE.SphereGeometry(3 + Math.random() * 4, 16, 8, 0, Math.PI * 2, 0, Math.PI / 2), basic(0x080b19));
      m.scale.y = 0.4; m.position.set(Math.cos(a) * r, 0, Math.sin(a) * r); g.add(m); }
  },
};

export function buildBackground(scene, renderer, id, prev) {
  if (prev) { scene.remove(prev); prev.traverse(o => { o.geometry && o.geometry.dispose(); if (o.material) { o.material.map && o.material.map.dispose(); o.material.dispose(); } }); }
  scene.background = null; scene.fog = null;
  if (id && id.startsWith("gen:")) return genBackground(scene, id.slice(4));
  if (!id || id === "none" || !BUILDERS[id]) { renderer.setClearColor(0x000000, 0); return null; }   // transparent: OBS/VTS alpha
  const g = new THREE.Group(); g.name = "bg:" + id; BUILDERS[id](g);
  g.traverse(o => { o.frustumCulled = true; o.renderOrder = -1; });
  scene.background = new THREE.Color(g.userData.bg);
  if (g.userData.fog) scene.fog = new THREE.Fog(...g.userData.fog);
  scene.add(g);
  return g;
}

// Tripo-generated 3D backgrounds (Looks > New 3D background): a GLB scaled into a room behind her.
function genBackground(scene, bid) {
  const g = new THREE.Group(); g.name = "bg:gen:" + bid;
  scene.background = new THREE.Color(0x0b0812); scene.add(g);
  const amb = new THREE.HemisphereLight(0xffffff, 0x302040, 1.2); g.add(amb);
  new GLTFLoader().loadAsync(`/api/vtuber/backgrounds/${encodeURIComponent(bid)}/model`).then(gltf => {
    if (!g.parent) return;                                    // switched away while loading
    const m = gltf.scene, box = new THREE.Box3().setFromObject(m), size = box.getSize(new THREE.Vector3()), c = box.getCenter(new THREE.Vector3());
    const k = 14 / Math.max(size.x, size.y, size.z, 1e-3);
    m.scale.setScalar(k); m.position.set(-c.x * k, -box.min.y * k - 0.02, -c.z * k - 6);
    m.traverse(o => { o.renderOrder = -1; });
    g.add(m);
  }).catch(e => console.warn("background load failed", e));
  return g;
}

export function animateBackground(g, t) {
  if (!g) return;
  const tv = 0.75 + 0.18 * Math.sin(t * 7.3) * Math.sin(t * 2.1) + 0.07 * Math.sin(t * 31);
  g.traverse(o => {
    if (o.userData.flicker) o.scale.setScalar(0.85 + 0.25 * Math.abs(Math.sin(t * 9 + o.position.x * 13)));
    if (o.userData.tv && o.material) { o.material.userData.base ??= (o.material.opacity ?? 1); if (o.material.transparent) o.material.opacity = o.material.userData.base * tv; else o.material.color.setRGB(0.42 * tv, 0.62 * tv, 1.0 * tv); }
    if (o.userData.tvLight) o.intensity = 2.2 * tv;
  });
}

// One call to wire a viewport: persistence + pointer + on-screen controls + background.
// rig: { rotate(dx,dy), pan(dx,dy), zoom(f), reset(), get(): cameraObj, set(cameraObj) }
// ---------------- global camera lock (set from the Looks viewer, followed by every viewport) ----------------
const LOCK_URL = "/api/vtuber/viewport/global", LOCK_LS = "lumi.viewport.global";
const lockSubs = new Set();
let lockCur = { locked: false, camera: null }, lockChan = null, lockPoll = null, lockSaveT = null;
function lockEmit(d, from) {
  const n = { locked: !!(d && d.locked), camera: (d && d.camera) || null };
  if (JSON.stringify(n) === JSON.stringify(lockCur)) return;
  lockCur = n; lockSubs.forEach(f => { try { f(lockCur, from); } catch (e) { console.warn(e); } });
}
async function lockFetch() {
  try { const r = await fetch(LOCK_URL); if (r.ok) { lockEmit(await r.json(), "server"); return; } } catch (e) {}
  try { lockEmit(JSON.parse(localStorage.getItem(LOCK_LS) || "null"), "local"); } catch (e) {}
}
export function onLock(fn) {
  if (!lockChan) {
    try { lockChan = new BroadcastChannel("lumi-viewport-lock"); lockChan.onmessage = m => lockEmit(m.data, "bc"); } catch (e) {}
    addEventListener("storage", e => { if (e.key === LOCK_LS) try { lockEmit(JSON.parse(e.newValue || "null"), "storage"); } catch (x) {} });
    lockPoll = setInterval(lockFetch, 1500);                         // separate windows / OBS browser source
    lockFetch();
  }
  lockSubs.add(fn); fn(lockCur, "init"); return () => lockSubs.delete(fn);
}
export function setLock(locked, camera) {
  const d = { locked: !!locked, camera: locked ? camera : (camera || lockCur.camera) };
  lockEmit(d, "self");
  try { localStorage.setItem(LOCK_LS, JSON.stringify(d)); } catch (e) {}
  try { lockChan && lockChan.postMessage(d); } catch (e) {}
  clearTimeout(lockSaveT);
  lockSaveT = setTimeout(() => fetch(LOCK_URL, { method: "PUT", headers: { "Content-Type": "application/json" },
    body: JSON.stringify(d), keepalive: true }).catch(() => {}), locked ? 250 : 0);
}
export const lockState = () => lockCur;

export function attachViewport({ name, canvas, scene, renderer, rig, controlsParent, controlsStyle, interactive = true, persist = true, background = true, lockSource = false }) {
  // lockSource (Looks): shows the Lock camera toggle; while locked its moves update the global lock live.
  // every other viewport: while locked, ignores its own saved camera and follows the global one (rig.setLocked).
  const vs = createViewState(name, { persist });
  let bg = null, bgId = "none", userCam = false, locked = false, own = null;
  const follower = () => locked && !lockSource;
  const changed = () => {
    if (follower()) return;
    userCam = true; vs.save({ camera: rig.get() });
    if (lockSource && locked) setLock(true, rig.get());
  };
  const guard = fn => (...a) => { if (!follower()) fn(...a); };
  const h = {
    rotate: guard((dx, dy) => rig.rotate(dx, dy)), pan: guard((dx, dy) => rig.pan(dx, dy)), zoom: guard(f => rig.zoom(f)), end: changed,
    reset: () => { if (follower()) return; userCam = false; rig.reset(); vs.save({ camera: null }); if (lockSource && locked) setLock(true, rig.get()); },
    setBackground: id => { bgId = id; if (background) bg = buildBackground(scene, renderer, id, bg); vs.save({ background: id }); },
    // Focus: frame by bounding box. A viewport following the global lock ignores it (the lock wins);
    // on Looks while locked, the new framing becomes the locked camera.
    focus: guard(() => { if (rig.focus && rig.focus() !== false) changed(); }),
    lock: on => setLock(on, rig.get()),
    unlock: () => setLock(false),
  };
  let ui = null;
  if (interactive && !window.__lumiFocusKey) {                         // F = focus (ignored while typing)
    window.__lumiFocusKey = true;
    addEventListener("keydown", e => { if ((e.key === "f" || e.key === "F") && !e.metaKey && !e.ctrlKey && !/^(INPUT|TEXTAREA|SELECT)$/.test((e.target.tagName || "")) && !e.target.isContentEditable) (window.__lumiFocusH || (() => {}))(); });
  }
  if (interactive) window.__lumiFocusH = () => h.focus();
  if (interactive) { bindPointer(canvas, h); if (controlsParent) ui = mountControls(controlsParent, h, { background, style: controlsStyle || "", lockSource }); }
  const ready = vs.ready.then(d => {
    own = d.camera || null;
    if (d.camera && !follower()) { userCam = true; rig.set(d.camera); }
    bgId = d.background || "none";
    if (background) bg = buildBackground(scene, renderer, bgId, bg);
    if (ui) ui.setBackgroundValue(bgId);
    onLock((L, from) => {
      const was = locked; locked = !!(L.locked && L.camera);
      if (ui) ui.setLocked(locked);
      if (lockSource) return;                                         // Looks owns the lock; nothing to follow
      if (locked) { (rig.setLocked || rig.set)(L.camera); userCam = true; }
      else if (was) { if (own) { userCam = true; rig.set(own); } else { userCam = false; rig.reset(); } }
    });
    return d;
  });
  vs.ready.then(() => {}).catch(() => {});
  const _save = vs.save; vs.save = p => { if (p && "camera" in p) own = p.camera; _save(p); };
  // after "Clean up workspace" rebuilt the GL context: new canvas/scene/renderer, same camera state + lock
  const rebind = ({ canvas: c, scene: sc, renderer: r }) => {
    canvas = c; scene = sc; renderer = r; bg = null;
    if (interactive) bindPointer(canvas, h);
    if (background) bg = buildBackground(scene, renderer, bgId, null);
  };
  return { ready, rebind, get userCam() { return userCam; }, get locked() { return locked; }, get background() { return bg; }, get backgroundId() { return bgId; }, flush: vs.flush, handlers: h };
}
