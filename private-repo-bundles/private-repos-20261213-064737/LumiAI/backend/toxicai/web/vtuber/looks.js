import { createAvatar, lookUrl } from "/ui/vtuber/avatar3d.js";
import { loadAny, prepare, toGLB } from "/ui/vtuber/rerig.js";
const $ = id => document.getElementById(id) || (window.LumiBoundary ? LumiBoundary.missing(id) : document.createElement("div"));
const esc = s => String(s ?? "").replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
async function api(path, body, method) {
  const r = await fetch(path, { method: method || (body === undefined ? "GET" : "POST"),
    headers: Object.assign(body !== undefined && !(body instanceof FormData) ? { "Content-Type": "application/json" } : {}, window.LumiProgress ? LumiProgress.headers() : {}),
    body: body === undefined ? undefined : body instanceof FormData ? body : JSON.stringify(body) });
  const j = await r.json().catch(() => ({})); if (!r.ok) throw new Error(j.detail || r.statusText); return j;
}
const view = createAvatar($("stage3d"), { framing: "full", interactive: true, viewport: "looks", controlsParent: $("viewer") });
window.__looks = view;
let LOOKS = [], SEL = null;
async function refresh() {
  const lib = await api("/api/vtuber/library"); LOOKS = lib.looks;
  $("tkeyState").textContent = lib.tripo_key ? "A Tripo key is saved." : "No Tripo key yet.";
  const set = await api("/api/vtuber/reviews/settings"); $("framing").value = set.framing;
  $("grid").innerHTML = LOOKS.map(l => `<div class="look ${SEL && SEL.id === l.id ? "on" : ""}" data-id="${esc(l.id)}"><b>${esc(l.name)}</b>
    <div class="hint">${l.kind === "upper" ? "Upper body" : "Full body"}${l.body_of ? " · new outfit" : ""}${l.id === set.look ? " · <span class='ok'>in videos</span>" : ""}</div>
    <div class="acts"><button class="ghost" data-act="view">View</button><button class="ghost" data-act="del">Delete for good</button></div></div>`).join("");
  if (!SEL && LOOKS.length) show(LOOKS.find(l => l.id === set.look) || LOOKS[0]);
}
async function show(l) {
  SEL = l; document.querySelectorAll(".look").forEach(d => d.classList.toggle("on", d.dataset.id === l.id));
  $("vinfo").textContent = "Loading " + l.name + "…";
  try { const r = await view.load(lookUrl(l), l.kind); $("vinfo").textContent = `${l.name} · ${r.vrm ? "VRM" : "GLB"} · feet pinned (${r.footBones ? "foot bones" : "mesh floor"})`; }
  catch (e) { $("vinfo").textContent = "Couldn't load: " + e.message; throw e; }
  animList(); await restoreProps();
}
$("grid").onclick = async e => {
  const card = e.target.closest(".look"); if (!card) return;
  const l = LOOKS.find(x => x.id === card.dataset.id);
  if (e.target.dataset.act === "del") {
    if (!confirm(`Delete "${l.name}" for good? The model file is removed from disk and can't be recovered.`)) return;
    await api(`/api/vtuber/library/${encodeURIComponent(l.id)}`, undefined, "DELETE"); if (SEL && SEL.id === l.id) SEL = null; return refresh();
  }
  show(l);
};
$("useLook").onclick = async () => {
  if (!SEL) return;
  let framing = $("framing").value;
  if (framing === "full" && SEL.kind !== "full") { framing = "upper"; $("useOut").textContent = "Full body needs a full-body sculpt; using upper body."; }
  await api("/api/vtuber/reviews/settings", { look: SEL.id, framing }, "PUT"); if (framing === $("framing").value) $("useOut").textContent = `${SEL.name} (${framing}) is in the videos now.`; refresh();
};
$("mode").onchange = () => { const m = $("mode").value; $("imgRow").hidden = !(m === "image" || m === "both"); $("bodyHint").hidden = m !== "outfit"; };
$("gen").onclick = async () => {
  const m = $("mode").value, fd = new FormData();
  fd.append("mode", m); fd.append("prompt", $("prompt").value); fd.append("kind", $("kind").value); fd.append("name", $("lname").value);
  if (m === "outfit") { if (!SEL || SEL.builtin) return alert("Select a Tripo-generated look in the library first."); fd.append("body_of", SEL.id); }
  if (m === "image" || m === "both") {
    const f = $("img").files[0];
    if (!f) return alert("Pick a reference image.");
    if (!/^image\/(jpeg|png|webp)$/.test(f.type)) return alert("JPEG, PNG or WebP only.");
    if (f.size >= 8 * 1024 * 1024) return alert("Reference image must be under 8 MB.");
    fd.append("image", f);
  }
  try { const job = await api("/api/vtuber/library/generate", fd); track(job.id); gens(); } catch (e) { $("genOut").innerHTML = `<span class="err">${esc(e.message)}</span>`; throw e; }
};
function track(id) {
  const t = setInterval(async () => {
    const j = await api(`/api/vtuber/library/job/${id}`).catch(() => null); if (!j) return;
    $("genOut").textContent = `${j.status} ${j.progress || 0}%` + (j.error ? " - " + j.error : "");
    if (j.status === "done") { clearInterval(t); await refresh(); const l = LOOKS.find(x => x.id === j.look); if (l) show(l); }
    if (j.status === "error") clearInterval(t);
  }, 3000);
}
$("tkeySave").onclick = async () => { try { await api("/api/vtuber/library/tripo-key", { key: $("tkey").value }); $("tkey").value = ""; refresh(); } catch (e) { alert(e.message); } };
async function voices() {
  const v = await api("/api/vtuber/voices");
  $("voices").innerHTML = Object.entries(v.voices || {}).map(([n, x]) => `<div>${n === v.active ? "● " : "○ "}<b>${esc(n)}</b> · ${x.takes.length} take(s)${x.voice_id ? " · id " + esc(x.voice_id) : " · no voice id yet"} <button class="ghost" data-v="${esc(n)}" style="padding:2px 6px">use</button></div>`).join("") || "No custom voice yet (built-in Kokoro/Piper voice is used).";
}
$("voices").onclick = async e => { if (e.target.dataset.v) { await api("/api/vtuber/voices/activate", { name: e.target.dataset.v }); voices(); } };
$("vup").onclick = async () => {
  const f = $("vfile").files[0]; if (!f) return alert("Pick an audio file.");
  const fd = new FormData(); fd.append("name", $("vname").value); fd.append("audio", f);
  try { const r = await api("/api/vtuber/voices/take", fd); alert(r.trained ? `Voice trained: ${r.voice_id}` : (r.note || "Take saved.")); voices(); } catch (e) { alert(e.message); }
};
$("vidSave").onclick = async () => { try { await api("/api/vtuber/voices/id", { name: $("vname").value, voice_id: $("vid").value }); voices(); } catch (e) { alert(e.message); } };
$("xkeySave").onclick = async () => { try { await api("/api/vtuber/voices/xai-key", { key: $("xkey").value }); $("xkey").value = ""; alert("Saved to your keychain."); } catch (e) { alert(e.message); } };

// ---- My generations: looks, outfits and backgrounds that persist; pending jobs keep running server-side
let GENS = { items: [], pending: [] }, gensTimer = null;
async function gens() {
  GENS = await api("/api/vtuber/generations").catch(() => GENS);
  const pend = GENS.pending.map(j => `<div class="gen pend"><b>${esc(j.name || j.type || "Generating")}</b><span>${esc(j.step || j.status)}</span>
    <div class="bar"><i style="width:${Math.max(3, j.progress || 0)}%"></i></div>${j.progress || 0}%</div>`).join("");
  $("gens").innerHTML = pend + GENS.items.map(g => `<div class="gen" data-id="${esc(g.id)}" data-type="${g.type}" title="${esc(g.name)}">
    ${g.thumb ? `<img loading="lazy" src="${g.thumb}" alt="">` : ""}<span class="ty">${g.type}</span>
    <button class="del" data-del="1" title="Delete">✕</button><span class="nm">${esc(g.name)}</span></div>`).join("") || (pend ? "" : `<p class="hint">Nothing generated yet.</p>`);
  $("gensFail").innerHTML = (GENS.failed || []).slice(-2).map(j => `<div class="err">Failed: ${esc(j.error || "unknown")}</div>`).join("");
  clearTimeout(gensTimer); if (GENS.pending.length) gensTimer = setTimeout(async () => { const n = GENS.items.length; await gens(); if (GENS.items.length !== n) refresh(); }, 3000);
}
$("gens").onclick = async e => {
  const card = e.target.closest(".gen[data-id]"); if (!card) return;
  const g = GENS.items.find(x => x.id === card.dataset.id); if (!g) return;
  if (e.target.dataset.del) {
    if (!confirm(`Delete "${g.name}" for good? The file is removed from disk and can't be recovered.`)) return;
    await LumiProgress.run(e.target, "Deleting", () => api(g.type === "background" ? `/api/vtuber/backgrounds/${g.id}` : `/api/vtuber/library/${encodeURIComponent(g.id)}`, undefined, "DELETE"))
      .catch(e2 => alert(e2.message));
    if (SEL && SEL.id === g.id) SEL = null; await refresh(); return gens();
  }
  if (g.type === "background") { view.viewport && view.viewport.handlers.setBackground("gen:" + g.id); const bs = document.querySelector("#bgSel"); if (bs) bs.value = "gen:" + g.id; $("vinfo").textContent = `Background: ${g.name}`; }
  else { const l = LOOKS.find(x => x.id === g.id); if (l) show(l); }
};
$("bgGen").onclick = async () => {
  const fd = new FormData(), f = $("bgImg").files[0];
  fd.append("prompt", $("bgPrompt").value); fd.append("name", $("bgName").value);
  if (f) { if (!/^image\/(jpeg|png|webp)$/.test(f.type)) return alert("JPEG, PNG or WebP only."); if (f.size >= 8 * 1024 * 1024) return alert("Image must be under 8 MB."); fd.append("image", f); }
  if (!$("bgPrompt").value.trim() && !f) return alert("Describe the scene or attach an image.");
  setTimeout(gens, 1500);
  await LumiProgress.run($("bgGen"), "Generating background", () => api("/api/vtuber/backgrounds/generate", fd)).then(() => { gens(); $("bgOut").textContent = "Saved to your backgrounds."; })
    .catch(e => { $("bgOut").innerHTML = `<span class="err">${esc(e.message)}</span>`; });
};
const wrap = (id, label) => { const el = $(id), f = el.onclick; el.onclick = ev => LumiProgress.run(el, label, () => f.call(el, ev)).catch(() => {}); };
wrap("gen", "Generating look"); wrap("useLook", "Applying look"); wrap("tkeySave", "Saving key"); wrap("vup", "Uploading take");
wrap("vidSave", "Saving voice id"); wrap("xkeySave", "Saving key");

// ---- viewer tools: clean up, focus, animation player
$("cleanBtn").onclick = () => LumiProgress.run($("cleanBtn"), "Cleaning up workspace", async () => {
  const steps = [];
  const r = await view.cleanup((t, p) => { steps.push(t); $("vinfo").textContent = t + "…"; });
  window.__lastCleanup = { steps, memory: r.info };
  $("vinfo").textContent = `${SEL ? SEL.name : "Scene"} · rebuilt (${r.info.geometries} geometries, ${r.info.textures} textures in GPU)`;
  animList();
}).catch(e => { $("vinfo").textContent = "Clean up failed: " + e.message; });
$("focusBtn").onclick = () => view.focus();
function animList() {
  const L = view.anim.list();
  $("animSel").innerHTML = L.map(c => `<option value="${esc(c.name)}">${c.source === "model" ? "🎞 " : "✦ "}${esc(c.name)} (${c.duration.toFixed(1)}s)</option>`).join("") || "<option value=''>No clips</option>";
  const cur = view.anim.state.current; if (cur) $("animSel").value = cur;
}
$("animPlay").onclick = () => {
  const st = view.anim.state, want = $("animSel").value;
  if (st.current === want && (st.playing || st.paused)) view.anim.pause(); else view.anim.play(want);
};
$("animSel").onchange = () => view.anim.play($("animSel").value);
$("animRest").onclick = () => view.anim.rest();
$("animLoop").onchange = () => view.anim.setLoop($("animLoop").checked);
$("animSpeed").onchange = () => view.anim.setSpeed(+$("animSpeed").value);
let scrubbing = false;
$("animScrub").oninput = () => { scrubbing = true; const st = view.anim.state; view.anim.pause(true); view.anim.seek(st.duration * $("animScrub").value / 1000); };
$("animScrub").onchange = () => { scrubbing = false; };
setInterval(() => { const st = view.anim.state;
  $("animPlay").textContent = st.playing ? "⏸" : "▶";
  $("animTime").textContent = st.rest ? "rest pose" : `${st.time.toFixed(1)} / ${st.duration.toFixed(1)} s`;
  if (!scrubbing && st.duration) $("animScrub").value = Math.round(1000 * (st.time % st.duration) / st.duration); }, 150);

// ---- props: insert, smart placement, plain-words fixes, undo, persistence (per viewer)
const VP = "looks";
async function saveScene(undoable = true) { await api(`/api/vtuber/scene/${VP}`, { items: view.props.serialize(), undoable }, "PUT"); propList(); }
async function restoreProps() { const s = await api(`/api/vtuber/scene/${VP}`).catch(() => ({ items: [] })); await view.props.restore(s.items); propList(); }
function propList() {
  const its = view.props.items, cur = $("propSel").value;
  $("propSel").innerHTML = its.map(p => `<option value="${p.uid}">${esc(p.name)}${p.bone ? " (" + esc(p.slot) + ")" : ""}</option>`).join("") || "<option value=''>No props yet</option>";
  if (its.some(p => p.uid === cur)) $("propSel").value = cur; else if (its.length) $("propSel").value = its[its.length - 1].uid;
}
$("propAdd").onclick = () => LumiProgress.run($("propAdd"), "Placing prop", async () => {
  const f = $("propFile").files[0]; if (!f) throw new Error("pick a GLB/GLTF/FBX/OBJ file");
  let blob = f;
  if (!/\.glb$/i.test(f.name)) blob = await toGLB(await loadAny(f));           // FBX/OBJ/GLTF -> GLB in the browser
  const fd = new FormData(); fd.append("model", blob, f.name.replace(/\.\w+$/, ".glb")); fd.append("name", $("propName").value || f.name.replace(/\.\w+$/, ""));
  const meta = await api("/api/vtuber/props", fd);
  const it = await view.props.add(meta); await saveScene(); $("propSel").value = it.uid;
  $("vinfo").textContent = `${meta.name}: ~${meta.height_m} m, placed ${meta.slot.replace("_", " ")}`;
}).catch(() => {});
async function propCommand() {
  const text = $("propCmd").value.trim(); if (!text) return;
  const r = await api("/api/vtuber/scene/command", { text });
  if (!r.actions.length) throw new Error("didn't get that - try 'smaller', 'in her left hand', 'behind her', 'rotate 90'");
  if (r.actions.some(a => a.op === "undo")) { const u = await api(`/api/vtuber/scene/${VP}/undo`, {}); await view.props.restore(u.items); propList(); $("propCmd").value = ""; return; }
  const it = view.props.items.find(p => p.uid === $("propSel").value); if (!it) throw new Error("insert a prop first");
  for (const a of r.actions) { if (a.op === "delete") view.props.remove(it); else view.props.apply(it, a); }
  await saveScene(); $("propCmd").value = "";
  $("vinfo").textContent = `Did: ${r.actions.map(a => a.op + (a.slot ? " " + a.slot : "") + (a.side ? " " + a.side : "")).join(", ")} (${r.via})`;
}
$("propGo").onclick = () => LumiProgress.run($("propGo"), "Moving it", propCommand).catch(() => {});
$("propCmd").onkeydown = e => { if (e.key === "Enter") $("propGo").click(); };
$("propUndo").onclick = () => LumiProgress.run($("propUndo"), "Undo", async () => { const u = await api(`/api/vtuber/scene/${VP}/undo`, {}); await view.props.restore(u.items); propList(); }).catch(() => {});

// ---- upload model to re-rig: prepare in the browser, preview, then Tripo
let PREP = null;
$("rrPrep").onclick = () => LumiProgress.run($("rrPrep"), "Preparing model", async () => {
  const f = $("rrFile").files[0]; if (!f) throw new Error("pick a GLB, GLTF, VRM, FBX or OBJ file");
  if (f.size > 300 * 1024 * 1024) throw new Error("file is over 300 MB");
  const raw = await loadAny(f);
  const { object, stats } = prepare(raw, { turn: +$("rrTurn").value });
  const blob = await toGLB(object);
  if (blob.size > 150 * 1024 * 1024) throw new Error("still over Tripo's 150 MB after preparing");
  const url = URL.createObjectURL(blob); await view.load(url, "full"); view.focus();
  PREP = { blob, name: $("rrName").value || f.name.replace(/\.\w+$/, ""), source: f.name };
  $("rrSend").disabled = false;
  $("rrInfo").textContent = `Prepared: ${stats.meshes} mesh(es)${stats.skinned ? `, ${stats.skinned} skinned (pose baked)` : ""}, ${stats.dropped} dropped, ${stats.parts} part(s) after merging, ${stats.trisBefore.toLocaleString()} → ${stats.tris.toLocaleString()} triangles, ${(blob.size / 1e6).toFixed(1)} MB. Check she stands upright facing you, then send.`;
}).catch(() => {});
$("rrSend").onclick = () => LumiProgress.run($("rrSend"), "Re-rigging with Tripo", async () => {
  if (!PREP) throw new Error("prepare the model first");
  const thumb = await new Promise(r => view.canvas.toBlob(r, "image/png"));
  const fd = new FormData(); fd.append("model", PREP.blob, "prepared.glb"); fd.append("name", PREP.name); fd.append("source", PREP.source);
  if (thumb) fd.append("thumb", thumb, "thumb.png");
  const job = await api("/api/vtuber/library/rerig", fd); gens(); track(job.id); $("rrSend").disabled = true;
}).catch(() => {});
refresh(); voices(); gens();


for (const k of ["vdLumi", "vdEvil"]) $(k).oninput = () => { $(k + "V").textContent = $(k).value; };
api("/api/vtuber/voices/designed").then(d => { const x = d.designed; if (!x) return;
  $("vdLumi").value = $("vdLumiV").textContent = Math.round(x["Lumi"].design.blend * 100);
  $("vdEvil").value = $("vdEvilV").textContent = Math.round(x["Evil Lumi"].design.blend * 100); }).catch(() => {});
$("vdSave").onclick = async () => { try {
  await api("/api/vtuber/voices/design", { lumi: $("vdLumi").value / 100, evil: $("vdEvil").value / 100, apply: true });
  $("vdOut").textContent = " saved - used from her next line"; } catch (e) { $("vdOut").textContent = " " + e.message; } };
