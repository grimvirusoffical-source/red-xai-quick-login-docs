// LumiAI VTuber avatar: three.js + @pixiv/three-vrm. Idle motion, blinking, eye/head tracking, sentiment
// expressions, audio-viseme lip sync, footwear toggles. Talks to /api/vtuber/* (SSE for events).
import * as THREE from "three";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";
import { VRMLoaderPlugin, VRMUtils } from "@pixiv/three-vrm";
import { attachViewport, animateBackground } from "./viewport.js";

const qs = new URLSearchParams(location.search);
const MODEL_DIR = "ui/vtuber/models/";
let MODEL = qs.get("model") || MODEL_DIR + "Tentari.vrm";   // live mode: replaced by persona.outfit.model before loading
const PREVIEW = qs.get("preview");               // front | threequarter | face | face34 (deterministic stills)
const OBS = qs.has("obs");
if (OBS) document.body.classList.add("obs");
if (PREVIEW) document.body.classList.add("preview");
if (qs.get("bg")) document.body.classList.add("bg-" + qs.get("bg"));

const VISEMES = ["aa", "ih", "ou", "ee", "oh"];
const EXPRESSIONS = ["happy", "angry", "sad", "relaxed", "surprised", "fun"];   // fun = custom VRM expression
const FOOTWEAR = { boots: ["Footwear_Boots"], socks: ["Footwear_Socks"], barefoot: [] };
const BOTTOMS = { skirt: ["Bottom_Skirt"], shorts: [] };   // shorts are part of the body mesh; the skirt layers over them

const canvas = document.getElementById("stage");
const renderer = new THREE.WebGLRenderer({ canvas, alpha: true, antialias: true, preserveDrawingBuffer: !!PREVIEW });
renderer.setPixelRatio(Math.min(2, window.devicePixelRatio || 1));
renderer.setClearColor(0x000000, 0);
renderer.outputColorSpace = THREE.SRGBColorSpace;
const scene = new THREE.Scene();
const camera = new THREE.PerspectiveCamera(28, 1, 0.05, 400);
const light = new THREE.DirectionalLight(0xffffff, Math.PI);
light.position.set(0.6, 1.6, 2.0);
scene.add(light, new THREE.AmbientLight(0xffffff, 0.6));
const lookTarget = new THREE.Object3D();
scene.add(lookTarget);

let HEAD_DY = 0, VIEW = "bust";
const HEAD_REF = 1.303;                            // head-bone height of the v1 model the views were tuned on
function frame(kind) {
  VIEW = kind;
  const views = {
    full: [[0, 0.82, 4.3], [0, 0.78, 0]], threequarter: [[2.6, 0.95, 3.4], [0, 0.78, 0]],
    face: [[0, 1.36, 0.62], [0, 1.34, 0]], face34: [[0.42, 1.38, 0.48], [0, 1.34, 0]],
    bust: [[0, 1.22, 1.9], [0, 1.18, 0]], feet: [[0, 0.32, 0.75], [0, 0.04, 0.02]], legs: [[0.9, 0.55, 1.6], [0, 0.42, 0]],
    hand: [[-0.5, 1.05, 0.55], [-0.3, 0.72, 0.05]], toes: [[0.05, 0.10, 0.34], [0.0, 0.02, 0.10]],
    eyes: [[0, 1.36, 0.30], [0, 1.355, 0]],
  };
  let [p, t] = views[kind] || views.bust;
  if (["face", "face34", "eyes", "bust"].includes(kind)) {          // follow the model's actual head height
    p = [p[0], p[1] + HEAD_DY, p[2]]; t = [t[0], t[1] + HEAD_DY, t[2]];
  }
  if (vpCtl && vpCtl.userCam && !PREVIEW) return;          // the user's saved camera wins until they Reset view
  const off = new THREE.Vector3(...p).sub(new THREE.Vector3(...t));
  orbit.target.set(...t); orbit.distance = off.length();
  orbit.yaw = Math.atan2(off.x, off.z); orbit.pitch = Math.asin(off.y / orbit.distance);
  applyOrbit();
}
// orbit rig: target + yaw/pitch/distance. Panning moves the camera target, never the model, so her feet stay on the floor.
const orbit = { target: new THREE.Vector3(0, 1.18, 0), yaw: 0, pitch: 0.02, distance: 1.9 };
let vpCtl = null;
function applyOrbit() {
  const cp = Math.cos(orbit.pitch), d = orbit.distance, tg = orbit.target;
  camera.position.set(tg.x + Math.sin(orbit.yaw) * cp * d, tg.y + Math.sin(orbit.pitch) * d, tg.z + Math.cos(orbit.yaw) * cp * d);
  camera.lookAt(tg); camera.userData.target = tg.clone();
}
const rig = {
  rotate(dx, dy) { orbit.yaw -= dx * 0.01; orbit.pitch = Math.max(-0.6, Math.min(1.2, orbit.pitch + dy * 0.005)); applyOrbit(); },
  pan(dx, dy) {
    const s = orbit.distance * 0.0016;
    orbit.target.x -= Math.cos(orbit.yaw) * dx * s; orbit.target.z += Math.sin(orbit.yaw) * dx * s;
    orbit.target.y = Math.max(-1, Math.min(3, orbit.target.y + dy * s)); applyOrbit();
  },
  zoom(f) { orbit.distance = Math.max(0.15, Math.min(60, orbit.distance / f)); applyOrbit(); },
  reset() { frame(VIEW); },
  get() { return { target: orbit.target.toArray(), yaw: orbit.yaw, pitch: orbit.pitch, distance: orbit.distance, view: VIEW }; },
  setLocked(c) {   // global lock from Looks: same angle/direction/distance around her
    if (c.world_target && c.world_position) {
      orbit.target.fromArray(c.world_target);
      // same vertical framing as the Looks camera (fov 30 there) + a little headroom for the stage UI overlays
      const k = Math.tan(THREE.MathUtils.degToRad(15)) / Math.tan(THREE.MathUtils.degToRad(camera.fov / 2)) * 1.15;
      orbit.distance = Math.max(0.15, Math.min(60, new THREE.Vector3(...c.world_position).distanceTo(orbit.target) * k));
    }
    if (typeof c.yaw === "number") orbit.yaw = c.yaw; if (typeof c.pitch === "number") orbit.pitch = c.pitch;
    applyOrbit();
  },
  set(c) { if (c.target) orbit.target.fromArray(c.target); ["yaw", "pitch", "distance"].forEach(k => { if (typeof c[k] === "number") orbit[k] = c[k]; }); applyOrbit(); },
};
function resize() {
  const w = window.innerWidth, h = window.innerHeight;
  renderer.setSize(w, h, false);
  camera.aspect = w / h;
  // keep her centred in the free stage area (sidebar left, panel right; streaming box pushes her right)
  const st = typeof stateRef === "function" ? stateRef() : null;
  const ui = !(OBS || PREVIEW) && w > 900;
  const left = ui ? 190 + (st && st.boxOpen ? Math.min(w * 0.46, 780) + 16 : 0) : (OBS && st && st.boxOpen ? w * 0.5 : 0);
  const right = ui ? 352 : 0;
  const off = Math.max(-170, (right - left) / 2);
  if (off) camera.setViewOffset(w, h, off, 0, w, h); else camera.clearViewOffset();
  camera.updateProjectionMatrix();
}
window.addEventListener("resize", resize);
resize();
vpCtl = attachViewport({ name: "vtuber", canvas, scene, renderer, rig, controlsParent: document.body, interactive: !(OBS || PREVIEW),
  persist: !PREVIEW, background: !PREVIEW || !!qs.get("bg3d"), controlsStyle: "position:fixed;left:206px;top:46px;max-width:calc(100vw - 600px)" });
if (qs.get("bg3d")) vpCtl.handlers.setBackground(qs.get("bg3d"));
window.__viewport = { rig, ctl: vpCtl, orbit };
frame({ front: "full", threequarter: "threequarter", face: "face", face34: "face34", feet: "feet", hand: "hand", legs: "legs", toes: "toes", eyes: "eyes", bust: "bust", full: "full" }[PREVIEW] || qs.get("view") || "bust");

let vrm = null, collab = null;
function stateRef() { try { return state; } catch (e) { return null; } }
const state = { blinkT: 1.5, blink: 0, blinkLen: 0.14, blinkQueue: 0, expr: "neutral", exprW: 0, exprTarget: 0, speaking: null,
  footwear: "boots", bottom: "skirt", mood: "curious", evil: false, boxOpen: false,
  saccade: new THREE.Vector3(), saccadeT: 0.8, gesture: null };

function setFootwear(kind) {
  state.footwear = FOOTWEAR[kind] ? kind : "boots";
  if (!vrm) return;
  const show = new Set(FOOTWEAR[state.footwear]);
  vrm.scene.traverse(o => { if (/^Footwear_/.test(o.name)) o.visible = show.has(o.name) || [...show].some(n => o.name.startsWith(n)); });
  vrm.scene.traverse(o => { if (/^Feet_/.test(o.name)) o.visible = kind === "barefoot"; });   // toenail plates
  const em = vrm.expressionManager;                  // Lumi AI v2: bare feet live in the body mesh -> tuck/hide them
  if (em && em.getExpression && em.getExpression("feetHide")) {
    em.setValue("feetHide", kind === "boots" ? 1 : 0);
    em.setValue("feetTuck", kind === "socks" ? 1 : 0);
    em.update && em.update();
  }
  const sel = document.getElementById("footwear");
  if (sel) sel.value = state.footwear;
}

function setBottom(kind) {
  state.bottom = BOTTOMS[kind] ? kind : "skirt";
  if (!vrm) return;
  const show = new Set(BOTTOMS[state.bottom]);
  vrm.scene.traverse(o => { if (/^Bottom_/.test(o.name)) o.visible = [...show].some(n => o.name.startsWith(n)); });
  const sel = document.getElementById("bottom");
  if (sel) sel.value = state.bottom;
}

function relaxPose(v) {
  const h = v.humanoid;
  const set = (bone, x, y, z) => { const n = h.getNormalizedBoneNode(bone); if (n) n.rotation.set(x, y, z); };
  set("leftUpperArm", 0, 0, -1.2); set("rightUpperArm", 0, 0, 1.2);
  set("leftLowerArm", 0, -0.25, 0); set("rightLowerArm", 0, 0.25, 0);
  set("leftHand", 0, 0, -0.1); set("rightHand", 0, 0, 0.1);
}

function loadModel() { new GLTFLoader().register(p => new VRMLoaderPlugin(p)).load(MODEL, gltf => {
  if (vrm) { scene.remove(vrm.scene); try { VRMUtils.deepDispose(vrm.scene); } catch (e) {} }   // hot-swap: keep camera + bg
  vrm = gltf.userData.vrm;
  VRMUtils.removeUnnecessaryVertices(gltf.scene);
  VRMUtils.combineSkeletons ? VRMUtils.combineSkeletons(gltf.scene) : null;
  if (vrm.meta && vrm.meta.metaVersion === "0") VRMUtils.rotateVRM0(vrm);
  vrm.scene.traverse(o => { o.frustumCulled = false; });
  scene.add(vrm.scene);
  if (vrm.lookAt) vrm.lookAt.target = lookTarget;
  relaxPose(vrm);
  vrm.scene.updateMatrixWorld(true);
  const hb = vrm.humanoid.getRawBoneNode("head");
  if (hb) { const w = new THREE.Vector3(); hb.getWorldPosition(w); HEAD_DY = w.y - HEAD_REF; window.__headY = w.y; frame(VIEW); }
  if (PREVIEW === "threequarter" || PREVIEW === "face34") { /* camera does the 3/4 */ }
  setFootwear(qs.get("footwear") || state.footwear);
  setBottom(qs.get("bottom") || state.bottom);
  if (PREVIEW) {                                  // settle springs, then mark ready for the screenshotter
    lookTarget.position.copy(camera.position);
    if (qs.get("expr") && vrm.expressionManager) vrm.expressionManager.setValue(qs.get("expr"), Number(qs.get("w") || 1));
    for (let i = 0; i < 90; i++) vrm.update(1 / 60);
    renderer.render(scene, camera);
    window.__ready = true;
  }
}, undefined, e => { console.error(e); window.__error = String(e); }); }
if (PREVIEW || qs.get("model")) loadModel();
else fetch("/api/vtuber/persona").then(r => r.json()).then(p => {
  const m = (p.outfit || {}).model;
  if (m && /^[\w.-]+\.vrm$/.test(m)) { MODEL = MODEL_DIR + m; const s = document.getElementById("model"); if (s) s.value = m; }
}).catch(() => {}).finally(loadModel);

// ---- eye / head tracking: follow the mouse, fall back to the camera
const mouse = new THREE.Vector2(0, 0);
let lastMouse = 0;
window.addEventListener("pointermove", e => {
  mouse.set((e.clientX / innerWidth) * 2 - 1, -(e.clientY / innerHeight) * 2 + 1);
  lastMouse = performance.now();
});

// ---- speech / lip sync
const audio = new Audio();
audio.crossOrigin = "anonymous";
const caption = document.getElementById("caption");
function onSay(ev) {
  state.expr = EXPRESSIONS.includes(ev.expression) ? ev.expression : "neutral";
  state.exprTarget = state.expr === "neutral" ? 0 : Math.max(0.35, ev.intensity || 0.6);
  caption.textContent = ev.text; caption.classList.add("on");
  if (ev.mood) setMood(ev.mood);
  const gname = /\b(hi|hello|hey|bye)\b/i.test(ev.text) ? "wave" : /\?$/.test(ev.text.trim()) ? "tilt" : EXPR_GESTURE[state.expr];
  if (gname && Math.random() < 0.8) gesture(gname, gname === "wave" ? 1.8 : 1.1);
  state.speaking = { ev, start: performance.now(), audio: !!ev.audio };
  if (ev.audio) { audio.muted = !!ev.monitor; audio.src = ev.audio; audio.play().catch(() => { state.speaking.audio = false; state.speaking.start = performance.now(); }); }
}
function visemeFrame() {
  const s = state.speaking;
  if (!s || !s.ev.visemes) return null;
  const tl = s.ev.visemes;
  const t = s.audio ? audio.currentTime : (performance.now() - s.start) / 1000;
  const i = Math.floor(t * tl.fps);
  if ((s.audio && audio.ended) || i >= tl.frames.length) {
    state.speaking = null; caption.classList.remove("on");
    setTimeout(() => { if (!state.speaking) state.exprTarget = 0; }, 1500);
    return null;
  }
  return tl.frames[Math.max(0, i)];
}

// ---- main loop
const clock = new THREE.Clock();
let t = 0;
const smoothV = [0, 0, 0, 0, 0];
function tick() {
  requestAnimationFrame(tick);
  if (!vrm || PREVIEW) return;
  const dt = Math.min(clock.getDelta(), 0.1);
  animateBackground(vpCtl.background, t);
  animate(dt);
}
// value noise for organic micro-motion
function noise(x) { const i = Math.floor(x), f = x - i, u = f * f * (3 - 2 * f); const r = n => { const v = Math.sin(n * 127.1 + 311.7) * 43758.5453; return v - Math.floor(v); }; return (r(i) * (1 - u) + r(i + 1) * u) * 2 - 1; }
const MOOD_IDLE = { curious: [1, 1], giddy: [1.35, 1.4], mischievous: [1.1, 1.2], eerie: [0.6, 0.5], sulky: [0.8, 0.7], irritated: [1.3, 1.1], sleepy: [0.45, 0.4] };
const GESTURES = {   // name -> (bone targets over a 0..1 envelope)
  nod: g => ({ head: [0.18 * Math.sin(g * Math.PI * 2), 0, 0] }),
  tilt: g => ({ head: [0, 0, 0.22 * Math.sin(g * Math.PI)] }),
  shake: g => ({ head: [0, 0.2 * Math.sin(g * Math.PI * 4), 0] }),
  wave: g => ({ rightUpperArm: [0, 0, 1.2 - 2.3 * Math.sin(g * Math.PI)], rightLowerArm: [0, 0.25 + 0.5 * Math.sin(g * Math.PI * 6) * Math.sin(g * Math.PI), 0] }),
  shrug: g => ({ leftUpperArm: [0, 0, -1.2 + 0.25 * Math.sin(g * Math.PI)], rightUpperArm: [0, 0, 1.2 - 0.25 * Math.sin(g * Math.PI)], head: [0, 0, 0.08 * Math.sin(g * Math.PI)] }),
  lean: g => ({ spine: [0.12 * Math.sin(g * Math.PI), 0, 0] }),
};
const EXPR_GESTURE = { happy: "nod", fun: "tilt", surprised: "lean", sad: "tilt", angry: "shake", relaxed: null };
function gesture(name, dur = 1.2) { if (GESTURES[name]) state.gesture = { name, t: 0, dur }; }
function idleBody(v, dt, phase, speed) {
  const h = v.humanoid;
  const n = b => h.getNormalizedBoneNode(b);
  const spine = n("spine"), chest = n("chest") || n("upperChest"), neck = n("neck"), head = n("head");
  const br = Math.sin(phase * 1.6 * speed);                                     // breathing ~15/min
  if (spine) spine.rotation.set(0.012 * br + noise(phase * 0.2) * 0.01, noise(phase * 0.13 + 7) * 0.035 * speed, noise(phase * 0.17 + 3) * 0.02);
  if (chest) { chest.rotation.x = 0.018 * br; chest.scale.setScalar(1 + 0.006 * (br + 1)); }
  const sh = [n("leftShoulder"), n("rightShoulder")];
  sh.forEach((s, i) => { if (s) s.rotation.z = (i ? -1 : 1) * 0.02 * (br + 1); });
  return { neck, head };
}
function animate(dt) {
  t += dt;
  const [amp, spd] = MOOD_IDLE[state.mood] || [1, 1];
  const { neck, head } = idleBody(vrm, dt, t, spd);
  // look target: mouse if recently moved, else drift around the camera + saccades
  const aim = new THREE.Vector3();
  if (performance.now() - lastMouse < 4000) aim.set(mouse.x * 1.2, 1.35 + mouse.y * 0.6, 1.5);
  else aim.copy(camera.position).add(new THREE.Vector3(Math.sin(t * 0.3) * 0.25, Math.sin(t * 0.47) * 0.12, 0));
  state.saccadeT -= dt;
  if (state.saccadeT <= 0) {                                    // quick eye jumps, longer fixations when calm
    state.saccade.set((Math.random() - 0.5) * 0.35, (Math.random() - 0.5) * 0.18, 0);
    if (Math.random() < 0.35) state.saccade.set(0, 0, 0);       // back to the viewer
    state.saccadeT = (0.4 + Math.random() * 2.6) / spd;
  }
  lookTarget.position.lerp(aim.add(state.saccade), 0.35);       // fast = saccade-like
  const rel = lookTarget.position.clone().sub(new THREE.Vector3(0, 1.35, 0));
  const yaw = THREE.MathUtils.clamp(Math.atan2(rel.x, rel.z), -0.6, 0.6), pitch = THREE.MathUtils.clamp(-Math.atan2(rel.y, Math.hypot(rel.x, rel.z)), -0.4, 0.4);
  // head micro-motion (smooth noise) + slower head follow than the eyes
  const mx = noise(t * 0.8 * spd) * 0.025 * amp, my = noise(t * 0.6 * spd + 11) * 0.03 * amp, mz = noise(t * 0.5 + 23) * 0.025 * amp;
  state.headYaw = (state.headYaw || 0) + (yaw - (state.headYaw || 0)) * Math.min(1, dt * 3);
  state.headPitch = (state.headPitch || 0) + (pitch - (state.headPitch || 0)) * Math.min(1, dt * 3);
  if (neck) neck.rotation.set(state.headPitch * 0.25 + mx * 0.5, state.headYaw * 0.3 + my * 0.5, mz);
  if (head) head.rotation.set(state.headPitch * 0.35 + mx, state.headYaw * 0.4 + my, mz + (state.mood === "eerie" ? 0.12 : 0));
  // gestures (layered on top of idle)
  relaxPose(vrm);
  if (state.gesture) {
    const g = state.gesture; g.t += dt; const u = Math.min(1, g.t / g.dur);
    const tgt = GESTURES[g.name](u);
    for (const [bone, r] of Object.entries(tgt)) { const nd = vrm.humanoid.getNormalizedBoneNode(bone); if (nd) { nd.rotation.x += r[0]; nd.rotation.y += r[1]; bone.endsWith("UpperArm") ? nd.rotation.z = r[2] : nd.rotation.z += r[2]; } }
    if (u >= 1) state.gesture = null;
  }
  // blink with variance: random interval, speed, occasional double blink; sleepy = slow & frequent
  state.blinkT -= dt;
  if (state.blinkT <= 0 && state.blink <= 0) {
    state.blinkLen = (state.mood === "sleepy" ? 0.32 : 0.1 + Math.random() * 0.08);
    state.blink = state.blinkLen;
    if (state.blinkQueue > 0) { state.blinkQueue--; state.blinkT = 0.18; }
    else { state.blinkT = (state.mood === "eerie" ? 5 + Math.random() * 6 : 1.2 + Math.random() * 4.5); if (Math.random() < 0.18) state.blinkQueue = 1; }
  }
  const em = vrm.expressionManager;
  if (em) {
    let b = 0;
    if (state.blink > 0) { state.blink -= dt; b = Math.sin(Math.max(0, state.blink) / state.blinkLen * Math.PI); }
    if (state.mood === "sleepy") b = Math.max(b, 0.35 + 0.1 * Math.sin(t * 0.7));
    state.exprW += (state.exprTarget - state.exprW) * Math.min(1, dt * 6);
    for (const e of EXPRESSIONS) em.setValue(e, e === state.expr ? state.exprW : 0);
    em.setValue("blink", state.expr === "happy" ? Math.max(b, 0) * (1 - state.exprW) : b);
    const f = visemeFrame();
    VISEMES.forEach((v, i) => { const target = f ? f[i] : 0; smoothV[i] += (target - smoothV[i]) * Math.min(1, dt * 25); em.setValue(v, smoothV[i]); });
  }
  vrm.update(dt);
  if (collab) { idleBody(collab, dt, t + 3.1, 1); collab.update(dt); }
  renderer.render(scene, camera);
}
tick();
// offline stepping for turntable/idle video capture: fixed dt, model yaw in radians
function step(dt, yaw) { if (!vrm) return; vrm.scene.rotation.y = yaw; animate(dt); }

// ---- backend wiring (skipped in preview stills)
async function api(path, body, method = "POST") {
  const r = await fetch(path, { method, headers: Object.assign({ "Content-Type": "application/json" }, window.LumiProgress ? LumiProgress.headers() : {}), body: body ? JSON.stringify(body) : undefined });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.detail || r.statusText);
  return j;
}
async function refresh() {
  try { const s = await api("/api/vtuber/status", null, "GET"); document.getElementById("status").textContent = JSON.stringify(s, null, 1); } catch (e) { /* offline */ }
}
if (!PREVIEW) {
  const es = new EventSource("/api/vtuber/events");
  es.onmessage = m => {
    const ev = JSON.parse(m.data);
    if (ev.type === "say") onSay(ev);
    else if (ev.type === "outfit") { if (ev.model && MODEL_DIR + ev.model !== MODEL && !qs.get("model") && /^[\w.-]+\.vrm$/.test(ev.model)) { MODEL = MODEL_DIR + ev.model; loadModel(); } if (ev.footwear) setFootwear(ev.footwear); if (ev.bottom) setBottom(ev.bottom); }
    else if (ev.type === "review") onReview(ev);
    else if (ev.type === "mood") setMood(ev.mood);
    else if (ev.type === "mode") { setEvil(ev.evil); if (ev.mood) setMood(ev.mood.mood); }
    else if (ev.type === "collab") loadCollab(ev.model);
  };
  api("/api/vtuber/persona", null, "GET").then(p => { setFootwear((p.outfit || {}).footwear || "boots"); setBottom((p.outfit || {}).bottom || "skirt"); }).catch(() => {});
  document.getElementById("obsUrl").textContent = location.origin + "/vtuber?obs";
  document.getElementById("talk").addEventListener("submit", async e => {
    e.preventDefault();
    const box = document.getElementById("msg"); const text = box.value.trim(); if (!text) return; box.value = "";
    try { await api("/api/vtuber/say", { text, user: "grim", source: "local" }); } catch (err) { alert(err.message); }
  });
  document.getElementById("footwear").addEventListener("change", e => api("/api/vtuber/outfit", { footwear: e.target.value }).catch(err => alert(err.message)));
  document.getElementById("bottom").addEventListener("change", e => api("/api/vtuber/outfit", { bottom: e.target.value }).catch(err => alert(err.message)));
  const msel = document.getElementById("model");
  if (msel) { msel.value = MODEL.split("/").pop(); msel.addEventListener("change", e => api("/api/vtuber/outfit", { model: e.target.value }).catch(err => alert(err.message))); }
  document.getElementById("twitchGo").onclick = () => api("/api/vtuber/chat/start", { platform: "twitch", channel: document.getElementById("twitch").value.trim() }).then(refresh).catch(e => alert(e.message));
  document.getElementById("ytGo").onclick = () => api("/api/vtuber/chat/start", { platform: "youtube", video_id: document.getElementById("ytVideo").value.trim(), api_key: document.getElementById("ytKey").value.trim() }).then(refresh).catch(e => alert(e.message));
  document.getElementById("chatStop").onclick = () => api("/api/vtuber/chat/stop", {}).then(refresh);
  // push-to-talk mic -> /api/vtuber/stt (faster-whisper) -> Lumi AI replies
  const mic = document.getElementById("mic"), micState = document.getElementById("micState");
  let rec = null, chunks = [];
  mic.addEventListener("pointerdown", async () => {
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      rec = new MediaRecorder(stream); chunks = [];
      rec.ondataavailable = e => chunks.push(e.data);
      rec.onstop = async () => {
        stream.getTracks().forEach(tr => tr.stop());
        const fd = new FormData(); fd.append("audio", new Blob(chunks, { type: rec.mimeType }), "mic.webm");
        micState.textContent = "transcribing…";
        const r = await fetch("/api/vtuber/stt", { method: "POST", body: fd }); const j = await r.json();
        micState.textContent = r.ok ? `“${j.text}”` : (j.detail || "STT failed");
      };
      rec.start(); micState.textContent = "listening…";
    } catch (e) { micState.textContent = "mic unavailable: " + e.message; }
  });
  const stop = () => { if (rec && rec.state === "recording") rec.stop(); };
  mic.addEventListener("pointerup", stop); mic.addEventListener("pointerleave", stop);
  refresh(); setInterval(refresh, 5000);
}

// ---- mood / evil visuals
function setMood(m) { if (!m) return; state.mood = m; const tag = document.getElementById("moodTag"); if (tag) tag.textContent = (state.evil ? "evil · " : "") + m; }
function setEvil(on) { state.evil = !!on; document.body.classList.toggle("evil", state.evil); const c = document.getElementById("evil"); if (c) c.checked = state.evil; setMood(state.mood);
  light.color.set(state.evil ? 0xffb0b0 : 0xffffff); }

// ---- collab: a second VRM next to Lumi AI
function loadCollab(url) {
  if (collab) { scene.remove(collab.scene); collab = null; }
  if (vrm) vrm.scene.position.x = 0;
  if (!url) { frame(VIEW); return; }
  new GLTFLoader().register(p => new VRMLoaderPlugin(p)).load(url, gltf => {
    collab = gltf.userData.vrm;
    if (collab.meta && collab.meta.metaVersion === "0") VRMUtils.rotateVRM0(collab);
    collab.scene.traverse(o => { o.frustumCulled = false; });
    relaxPose(collab);
    collab.scene.position.x = 0.42; collab.scene.rotation.y = -0.25;
    if (vrm) { vrm.scene.position.x = -0.38; vrm.scene.rotation.y = 0.2; }
    scene.add(collab.scene);
    if (!vpCtl.userCam) rig.set({ target: [0, 1.05 + HEAD_DY, 0], yaw: 0, pitch: Math.atan2(0.1, 2.9), distance: 2.9 });
  }, undefined, e => alert("collab model failed: " + e));
}
if (qs.get("collab")) setTimeout(() => loadCollab(qs.get("collab")), 1500);

// ---- streaming box (reviewer)
const box = document.getElementById("box");
const isElectron = /Electron/.test(navigator.userAgent);
let boxView = null, review = null;
function boxEl() {
  if (boxView) return boxView;
  if (isElectron && !OBS) {                    // real browser surface: scrollable + capturable
    const wv = document.createElement("webview");
    wv.setAttribute("partition", "persist:tentari-box"); wv.id = "boxWeb";
    document.getElementById("boxView").appendChild(wv);
    document.getElementById("boxFrame").remove();
    boxView = wv;
  } else boxView = document.getElementById("boxFrame");
  return boxView;
}
function openBox(ev) {
  if (!box) return;
  box.hidden = false; state.boxOpen = true; resize();
  document.getElementById("boxTitle").textContent = ev.title || ev.url;
  const shot = document.getElementById("boxShot");
  shot.src = `/api/vtuber/review/${ev.id}/page.png`; shot.style.transform = "translateY(0)";
  shot.onerror = () => box.classList.remove("snap");
  const el = boxEl();
  box.classList.toggle("snap", !isElectron || OBS);   // most sites refuse iframes -> snapshot by default in browsers/OBS
  el.src = ev.url;
  document.getElementById("score").hidden = true;
  if (!OBS) captureStills();
}
function scrollBox(f) {
  const shot = document.getElementById("boxShot"), view = document.getElementById("boxView");
  if (shot.naturalHeight) { const h = shot.clientHeight - view.clientHeight; shot.style.transform = `translateY(${-Math.max(0, h) * f}px)`; }
  if (boxView && boxView.tagName === "WEBVIEW") boxView.executeJavaScript(`window.scrollTo({top:(document.body.scrollHeight-innerHeight)*${f},behavior:"smooth"})`).catch(() => {});
}
function onReview(ev) {
  if (ev.phase === "open") { review = ev; openBox(ev); }
  else if (ev.phase === "segment") { scrollBox(ev.scroll || 0); document.getElementById("boxCaption").textContent = ev.caption || ""; }
  else if (ev.phase === "score") {
    document.getElementById("scoreNum").textContent = ev.score; document.getElementById("scoreVerdict").textContent = ev.verdict || "";
    document.getElementById("score").hidden = false;
  }
}
const closeBox = () => { box.hidden = true; state.boxOpen = false; document.getElementById("score").hidden = true; resize(); };
if (box) { document.getElementById("boxClose").onclick = closeBox; document.getElementById("boxMode").onclick = () => box.classList.toggle("snap"); }
// avatar stills (one per expression) for the YouTube-video composer
let stillsDone = false;
async function captureStills() {
  if (stillsDone || !vrm || !vrm.expressionManager) return; stillsDone = true;
  const em = vrm.expressionManager, keep = [state.expr, state.exprW];
  for (const e of ["neutral", ...EXPRESSIONS]) {
    for (const x of EXPRESSIONS) em.setValue(x, x === e ? 1 : 0);
    vrm.update(0); renderer.render(scene, camera);
    const blob = await new Promise(r => canvas.toBlob(r, "image/png"));
    if (blob) { const fd = new FormData(); fd.append("image", blob, e + ".png"); fetch(`/api/vtuber/review/avatar?expression=${e}`, { method: "POST", body: fd }).catch(() => {}); }
  }
  [state.expr, state.exprW] = keep;
}

window.__vt2 = { setMood, setEvil, gesture, loadCollab, onReview, get state() { return state; } };

// ---- sidebar panes + dashboard wiring
if (!PREVIEW && !OBS) {
  const $ = id => document.getElementById(id);
  const say = (el, txt) => { if ($(el)) $(el).textContent = typeof txt === "string" ? txt : JSON.stringify(txt, null, 1); };
  document.querySelectorAll("#side button[data-tab]").forEach(b => b.onclick = () => {
    document.querySelectorAll("#side button[data-tab]").forEach(x => x.classList.toggle("on", x === b));
    document.querySelectorAll("#panel section").forEach(x => x.classList.toggle("on", x.dataset.pane === b.dataset.tab));
    if (b.dataset.tab === "persona") loadCfg();
    if (b.dataset.tab === "learn") loadLearn();
  });
  $("evil").onchange = e => api("/api/vtuber/mode", { evil: e.target.checked }).then(m => setEvil(m.evil)).catch(err => alert(err.message));
  const dash = async () => {
    try {
      const s = await api("/api/vtuber/status", null, "GET");
      say("cMood", s.mood.mood); say("cMode", (s.mode.evil ? "evil" : "normal") + (s.mode.cohost ? " + co-host" : ""));
      say("cLearn", (s.learning.enabled ? "on" : "off") + ` · ${s.learning.since_train} new`); say("cQueue", String(s.queued));
      setEvil(s.mode.evil); setMood(s.mood.mood);
      const v = await api("/api/vtuber/vts", null, "GET"); say("cVts", v.authenticated ? "connected" : (v.error ? "error" : "off"));
    } catch (e) { /* backend restarting */ }
  };
  dash(); setInterval(dash, 5000);
  // co-host: hands-free mic with a simple energy VAD -> /api/vtuber/stt?cohost=true
  let vad = null;
  async function startCohost() {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true } });
    const ac = new AudioContext(), src = ac.createMediaStreamSource(stream), an = ac.createAnalyser(); an.fftSize = 1024; src.connect(an);
    const buf = new Float32Array(an.fftSize);
    let rec = null, chunks = [], quiet = 0, voiced = 0;
    vad = { stream, ac, timer: setInterval(() => {
      an.getFloatTimeDomainData(buf);
      const rms = Math.sqrt(buf.reduce((a, x) => a + x * x, 0) / buf.length), thr = Number($("vadThr").value);
      const talking = rms > thr && !(state.speaking && state.speaking.audio);     // don't record her own voice
      if (talking) { quiet = 0; voiced += 50; if (!rec) { rec = new MediaRecorder(stream); chunks = []; rec.ondataavailable = e => chunks.push(e.data); rec.onstop = send; rec.start(); say("cohostState", "hearing you…"); } }
      else if (rec) { quiet += 50; if (quiet > 900) { const r = rec; rec = null; r.stop(); } }
      async function send() {
        if (voiced < 350) { voiced = 0; say("cohostState", "listening"); return; } voiced = 0;
        const fd = new FormData(); fd.append("audio", new Blob(chunks, { type: "audio/webm" }), "cohost.webm");
        say("cohostState", "thinking…");
        const r = await fetch("/api/vtuber/stt?cohost=true", { method: "POST", body: fd }); const j = await r.json().catch(() => ({}));
        say("cohostState", r.ok ? `you: “${j.text}”` : (j.detail || "STT failed"));
      }
    }, 50) };
  }
  function stopCohost() { if (!vad) return; clearInterval(vad.timer); vad.stream.getTracks().forEach(t => t.stop()); vad.ac.close(); vad = null; say("cohostState", "off"); }
  $("cohost").onchange = async e => {
    try { await api("/api/vtuber/mode", { cohost: e.target.checked }); if (e.target.checked) { await startCohost(); say("cohostState", "listening"); } else stopCohost(); }
    catch (err) { e.target.checked = false; say("cohostState", "mic unavailable: " + err.message); }
  };
  // reviewer
  let lastReview = null;
  $("revGo").onclick = async () => {
    say("revOut", "opening the page and writing her review…");
    try { const r = await api("/api/vtuber/review", { url: $("revUrl").value.trim(), kind: $("revKind").value }); lastReview = r.id; say("revOut", `Score ${r.script.score}/10 · ${r.script.verdict}`); }
    catch (e) { say("revOut", e.message); }
  };
  $("revVideo").onclick = async () => {
    try {
      if (!lastReview) { await $("revGo").onclick(); }
      if (!lastReview) return;
      say("revOut", "waiting for her to finish talking, then rendering…");
      for (let i = 0; i < 120; i++) { const s = await api(`/api/vtuber/review/${lastReview}`, null, "GET"); if (s.state === "done") break; await new Promise(r => setTimeout(r, 1000)); }
      const v = await api(`/api/vtuber/review/${lastReview}/video?autocut=${$("revCut").checked}`, {});
      $("revOut").innerHTML = `MP4 ready: <a href="${v.video}" download>download</a><br><code>${v.path}</code>`;
    } catch (e) { say("revOut", e.message); }
  };
  // personality / config
  async function loadCfg() { try { $("cfg").value = JSON.stringify(await api("/api/vtuber/config", null, "GET"), null, 2); const m = await api("/api/vtuber/mood", null, "GET"); $("moodSel").value = m.mood; } catch (e) { say("cfgState", e.message); } }
  $("cfgSave").onclick = async () => { try { await api("/api/vtuber/config", JSON.parse($("cfg").value), "PUT"); say("cfgState", "saved"); loadCfg(); } catch (e) { say("cfgState", e.message); } };
  $("moodSet").onclick = () => api("/api/vtuber/mood", { mood: $("moodSel").value }).then(m => setMood(m.mood)).catch(e => alert(e.message));
  // learning
  async function loadLearn() {
    try {
      const s = await api("/api/vtuber/learning", null, "GET"); $("learnOn").checked = s.enabled; say("learnOut", `${s.memories} memories · ${s.since_train}/${s.min_new_for_train} new before auto-train`);
      const cs = await api("/api/cloud/connections", null, "GET").catch(() => []);
      $("learnConn").innerHTML = cs.length ? cs.map(c => `<option value="${c.id}">${c.label || c.provider_label}</option>`).join("") : "<option value=''>no Data & Cloud connections</option>";
    } catch (e) { say("learnOut", e.message); }
  }
  $("learnOn").onchange = e => api("/api/vtuber/learning", { enabled: e.target.checked }).then(r => { say("learnOut", r.train ? `learning off · training: ${r.train.started ? "started" : r.train.reason}` : (r.enabled ? "learning on" : "learning off")); }).catch(err => alert(err.message));
  $("learnUp").onclick = async () => {
    const fd = new FormData(); for (const f of $("learnFiles").files) fd.append("files", f, f.name);
    const r = await fetch("/api/vtuber/learning/upload", { method: "POST", body: fd }); const j = await r.json();
    say("learnOut", (j.results || []).map(x => `${x.file}: ${x.stored || 0} new, ${x.duplicates || 0} dup ${x.reason || x.error || ""}`).join("\n"));
  };
  $("learnCloud").onclick = () => api("/api/vtuber/learning/cloud", { connection: $("learnConn").value }).then(r => say("learnOut", r)).catch(e => say("learnOut", e.message));
  $("learnTrain").onclick = () => api("/api/vtuber/learning/train", {}).then(r => say("learnOut", r)).catch(e => say("learnOut", e.message));
  // VTube Studio
  $("vtsGo").onclick = () => { say("vtsOut", "connecting… click Allow inside VTube Studio"); api("/api/vtuber/vts", { url: $("vtsUrl").value.trim() }).then(r => say("vtsOut", r)).catch(e => say("vtsOut", e.message)); };
  $("vtsOff").onclick = () => api("/api/vtuber/vts", { disconnect: true }).then(r => say("vtsOut", r));
  // collab
  $("collabUp").onclick = async () => { const f = $("collabFile").files[0]; if (!f) return; const fd = new FormData(); fd.append("model", f, f.name); const r = await fetch("/api/vtuber/collab", { method: "POST", body: fd }); if (!r.ok) alert((await r.json()).detail); };
  $("collabOff").onclick = () => loadCollab(null);
  // RTMP
  $("rtmpGo").onclick = () => api("/api/vtuber/rtmp", { server: $("rtmpServer").value.trim(), key: $("rtmpKey").value }).then(() => say("cRtmp", "live")).catch(e => alert(e.message));
  $("rtmpStop").onclick = () => api("/api/vtuber/rtmp", { stop: true }).then(() => say("cRtmp", "off"));
}
window.__vt = { setFootwear, setBottom, onSay, state, step, get vrm() { return vrm; } };

// every action button on this page gets the shared progress bar
setTimeout(() => document.querySelectorAll("button[id]").forEach(el => {
  const f = el.onclick; if (!f || !window.LumiProgress || el.dataset.noProgress !== undefined) return;
  const label = (el.textContent || el.title || "Working").replace(/[^\w &'-]/g, "").trim() || "Working";
  el.onclick = ev => LumiProgress.run(el, label, () => f.call(el, ev)).catch(() => {});
}), 0);
