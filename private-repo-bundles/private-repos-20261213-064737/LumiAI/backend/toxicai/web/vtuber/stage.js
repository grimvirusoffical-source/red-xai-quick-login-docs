// Stream stage: renders her real three.js avatar (current look, transparent background) and feeds frames to the
// live compositor (POST /api/vtuber/live/avatar, WebP with alpha). Opened hidden by the backend while she's live.
// Mouth + expression follow the stream's audio mixer (/api/vtuber/live/level), so lips match what viewers hear.
import { createAvatar, lookUrl } from "/ui/vtuber/avatar3d.js";
const q = new URLSearchParams(location.search);
const FPS = Math.min(30, +q.get("fps") || 30);
const OBS = q.get("obs") === "1";          // OBS/Streamlabs Browser Source: just show her, don't feed the encoder
const cv = document.getElementById("stage");
if (OBS) { cv.style.width = "100vw"; cv.style.height = "100vh"; cv.width = innerWidth; cv.height = innerHeight; }
else { cv.width = 1280; cv.height = 720; cv.style.width = "1280px"; cv.style.height = "720px"; }   // 16:9 = the stream frame
if (OBS && q.get("audio") === "1") {       // her voice as an OBS audio track ("Control audio via OBS")
  const a = new Audio(); const es = new EventSource("/api/vtuber/events");
  es.onmessage = m => { try { const ev = JSON.parse(m.data); if (ev.type === "say" && ev.audio && !ev.phone_call) { a.src = ev.audio; a.play().catch(() => {}); } } catch {} };
}
const av = createAvatar(cv, { framing: "full", viewport: "stream", interactive: false, background: !OBS, persistViewport: false });   // follows the Looks camera lock
window.__stage = { av, sent: 0, errors: 0, loaded: false };
// every request has a deadline: a hung request must never freeze the frame loop (that was the live "stall")
async function j(u) { const r = await fetch(u, { signal: AbortSignal.timeout(2000) }); if (!r.ok) throw new Error(r.status); return r.json(); }
async function load() {
  const set = await j("/api/vtuber/reviews/settings"), lib = await j("/api/vtuber/library");
  const look = lib.looks.find(l => l.id === set.look) || lib.looks[0];
  if (!look) return;
  av.setFraming(set.framing === "full" && look.kind === "full" ? "full" : "upper");
  await av.load(lookUrl(look), look.kind);
  await applyCamera();
  window.__stage.loaded = true; window.__stage.look = look.id; window.__stage.evil = null;   // re-apply evil tint on the new model
}
load().catch(e => { window.__stage.error = String(e); });
// Camera = exactly what grim framed in the app: the global lock if set, else the Looks viewer's saved camera.
async function applyCamera() {
  try {
    const g = await j("/api/vtuber/viewport/global");
    const cam = (g.locked && g.camera) ? g.camera : (await j("/api/vtuber/viewport/looks")).camera || g.camera;
    if (cam) av.rig.set(cam); else av.focus && av.focus();
    window.__stage.camera = cam || "focus";
  } catch { try { av.focus && av.focus(); } catch {} }
}
setInterval(() => { if (window.__stage.loaded) applyCamera(); }, 3000);
// Background: her stream room when no web page is on screen; transparent over the page otherwise.
function applyBg(pageOn) {
  const vp = av.viewport; if (!vp || !vp.handlers) return;
  const want = pageOn ? "none" : (window.__stage.bg || "emo_bedroom");
  if (vp.backgroundId !== want) vp.handlers.setBackground(want);
  const g = vp.background, h = av.state && av.state.height;       // rooms are built for a 1.6 m girl: scale to her
  if (g && h) g.scale.setScalar(h / 1.6);
  if (g && window.__stage.camera && typeof window.__stage.camera.yaw === "number") g.rotation.y = window.__stage.camera.yaw;  // room faces the camera
  window.__stage.bgId = vp.backgroundId;
}
j("/api/vtuber/live/stage_bg").then(r => { window.__stage.bg = r.background; }).catch(() => {});
let lastExpr = "", lastMood = "";
setInterval(async () => {
  try {
    const s = await j("/api/vtuber/live/level" + (OBS ? "?any=1" : ""));
    if (s.level > 0.04) av.talk(0.25);
    if (!OBS) applyBg(!!s.page);
    if (s.expression && s.expression !== lastExpr) { lastExpr = s.expression; av.setExpression(s.expression, 0.75); }
    const mood = s.expression && s.expression !== "neutral" ? s.expression : s.mood;     // line emotion beats base mood
    if (mood && mood !== lastMood && av.anim && av.anim.mood) { lastMood = mood; av.anim.mood(mood); }
    if (av.setEvil && !!s.evil !== !!window.__stage.evil) { window.__stage.evil = !!s.evil; av.setEvil(!!s.evil); }
    if (s.look && window.__stage.loaded && s.look !== window.__stage.look) { window.__stage.loaded = false; load(); }
  } catch { /* backend busy */ }
}, 90);
let inflight = 0;
const half = document.createElement("canvas");
setInterval(() => {
  if (OBS || inflight >= 2 || !window.__stage.loaded) return;   // up to 2 frames in flight (pipelined)
  inflight++;
  const opaque = !av.viewport || av.viewport.backgroundId !== "none";
  // transparent (page shown behind her): WebP-with-alpha at 1280x720 took ~100-200 ms per frame on a busy Mac and
  // capped the stream at ~4 fps. Encode at half size; the compositor scales it back up (she's small over the page).
  let src = cv;
  if (!opaque) {
    half.width = cv.width >> 1; half.height = cv.height >> 1;
    const hx = half.getContext("2d"); hx.clearRect(0, 0, half.width, half.height); hx.drawImage(cv, 0, 0, half.width, half.height);
    src = half;
  }
  src.toBlob(async b => {
    try {
      if (b) {
        await fetch("/api/vtuber/live/avatar", { method: "POST", body: b, signal: AbortSignal.timeout(2000),
          headers: { "Content-Type": opaque ? "image/jpeg" : "image/webp" } });
        window.__stage.sent++;
      }
    } catch { window.__stage.errors++; } finally { inflight--; }
  }, opaque ? "image/jpeg" : "image/webp", opaque ? 0.88 : 0.85);    // JPEG is much faster when there's no alpha
}, 1000 / FPS);
