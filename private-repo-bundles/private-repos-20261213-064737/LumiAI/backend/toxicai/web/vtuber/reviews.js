// LumiAI Reviews page: login + crawl + page picker + review, pinned stream box with face bubble, YouTube, creators.
import { createAvatar, lookUrl } from "/ui/vtuber/avatar3d.js";
const $ = id => document.getElementById(id) || (window.LumiBoundary ? LumiBoundary.missing(id) : document.createElement("div"));
const esc = s => String(s ?? "").replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
async function api(path, body, method) {
  const r = await fetch(path, { method: method || (body === undefined ? "GET" : "POST"),
    headers: Object.assign(body !== undefined && !(body instanceof FormData) ? { "Content-Type": "application/json" } : {}, window.LumiProgress ? LumiProgress.headers() : {}),
    body: body === undefined ? undefined : body instanceof FormData ? body : typeof body === "string" ? body : JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.detail || r.statusText);
  return j;
}
let SID = null, PAGES = [], SETTINGS = {}, poll = null, liveT = null;

// ---- face bubble
const av = createAvatar($("bubble"), { framing: "upper", bubble: true });
async function loadLook() {
  SETTINGS = await api("/api/vtuber/reviews/settings");
  const lib = await api("/api/vtuber/library");
  const look = lib.looks.find(l => l.id === SETTINGS.look) || lib.looks[0];
  if (!look) return;
  const framing = SETTINGS.framing === "full" && look.kind === "full" ? "full" : "upper";
  $("framing").value = framing; $("bubbleWrap").classList.toggle("full", framing === "full");
  $("lookName").textContent = look.name;
  av.setFraming(framing);
  try { await av.load(lookUrl(look), look.kind); setTimeout(() => av.stills(true), 800); } catch (e) { $("lookName").textContent = "model failed: " + e.message; }
  $("autoUp").checked = SETTINGS.auto_upload; $("autoShorts").checked = SETTINGS.shorts; $("privacy").value = SETTINGS.privacy;
  renderCreators(SETTINGS.creators);
  document.querySelectorAll(".shareP").forEach(x => { x.checked = (SETTINGS.share_platforms || []).includes(x.value); });
}
$("framing").onchange = async () => { await api("/api/vtuber/reviews/settings", { framing: $("framing").value }, "PUT").catch(e => alert(e.message)); loadLook(); };

// ---- live events (expressions, captions, status)
const es = new EventSource("/api/vtuber/events");
es.onmessage = m => {
  let ev; try { ev = JSON.parse(m.data); } catch { return; }
  if (ev.type === "say") {
    av.setExpression(ev.expression || "neutral", ev.intensity || 0.7);
    if (av.anim && av.anim.mood) av.anim.mood(ev.expression && ev.expression !== "neutral" ? ev.expression : ev.mood);
    av.talk(Math.max(1.5, (ev.text || "").split(/\s+/).length / 2.6));
    $("cap").textContent = ev.text || "";
    if (ev.audio && ev.site_review && !ev.monitor) { const a = new Audio(ev.audio); a.play().catch(() => {}); }
  }
  if (ev.type === "site" && ev.id === SID) { if (ev.page) pageBar(ev.page); if (ev.phase) corner(ev.phase, ev.text); }
};
function pageBar(p) {
  let el = $("pagebar");
  if (!el) { el = document.createElement("div"); el.id = "pagebar"; $("view").prepend(el); }
  if (!p || !p.url) { el.hidden = true; return; }
  el.hidden = false;
  el.innerHTML = `<i></i><b>${esc(p.title || "(untitled)")}</b><span>${esc(p.path || "/")}</span>`;
  el.title = p.url;
}
function corner(phase, text) {
  const live = ["signing_in", "crawling", "sitemap", "recording", "rendering"].includes(phase);
  $("stream").classList.toggle("live", live);
  const lbl = { signing_in: "Signing in", crawling: "Looking", sitemap: "Reading sitemap", recording: "Recording", rendering: "Rendering", picking: "Waiting for your pick", done: "Done", error: "Error", verdict: "Verdict" }[phase] || phase;
  $("corner").textContent = `${lbl}${live ? " in this box" : ""}${text ? " · " + text : ""}`;
  if (live && !liveT) liveT = setInterval(() => { $("live").src = `/api/vtuber/site/${SID}/live.jpg?t=${Date.now()}`; }, 900);
  if (!live && liveT) { clearInterval(liveT); liveT = null; $("live").src = `/api/vtuber/site/${SID}/live.jpg?t=${Date.now()}`; }
}

// ---- sitemap (optional): file or link, applied after log-in in her private browser
const SM_MAX = 10 * 1024 * 1024;
const b64 = buf => { let s = ""; const a = new Uint8Array(buf); for (let i = 0; i < a.length; i += 0x8000) s += String.fromCharCode.apply(null, a.subarray(i, i + 0x8000)); return btoa(s); };
$("smFile").onchange = () => { const f = $("smFile").files[0]; $("smFileName").textContent = f ? `${f.name} · ${(f.size / 1024).toFixed(0)} KB` : "Upload sitemap file";
  if (f && f.size > SM_MAX) { alert("Sitemap file is too big (max 10 MB)."); $("smFile").value = ""; $("smFileName").textContent = "Upload sitemap file"; } };
$("smClear").onclick = () => { $("smFile").value = ""; $("smUrl").value = ""; $("smFileName").textContent = "Upload sitemap file"; };
async function sitemapArg() {
  const f = $("smFile").files[0], url = $("smUrl").value.trim();
  if (!f && !url) return null;
  return { mode: $("smMode").value, url, name: f ? f.name : "", data_b64: f ? b64(await f.arrayBuffer()) : "" };
}
function smInfo(s) {
  const m = s.sitemap; let h = "";
  if (m) { const sk = m.skipped || {};
    h = `Sitemap: <b>${m.added}</b> page(s) added from ${m.sitemaps_read} file(s)${m.mode === "only" ? " (sitemap only)" : ""}` +
      (sk.offsite || sk.unsafe || sk.dupes ? ` · skipped ${sk.offsite || 0} off-site, ${sk.unsafe || 0} unsafe, ${sk.dupes || 0} duplicate` : "") +
      (m.truncated ? ` · <span class="err">capped at 2000 of ${m.listed}</span>` : "") +
      ((m.errors || []).length ? `<br><small class="err">${m.errors.slice(0, 3).map(esc).join("<br>")}</small>` : ""); }
  if (s.sitemap_error) h += `<br><span class="err">Sitemap: ${esc(s.sitemap_error)}</span>`;
  if (s.creator_work) h += `${h ? "<br>" : ""}<span class="creator-flag">Marked as your creator's work - she'll know.</span>`;
  $("smInfo").innerHTML = h;
}
$("smApply").onclick = async () => {
  const f = $("smFile2").files[0], url = $("smUrl2").value.trim();
  if (!f && !url) return alert("Pick a sitemap file or paste its link.");
  if (f && f.size > SM_MAX) return alert("Sitemap file is too big (max 10 MB).");
  const fd = new FormData(); if (f) fd.append("file", f); fd.append("url", url); fd.append("mode", $("smMode2").value);
  $("smApply").disabled = true;
  try { const s = await api(`/api/vtuber/site/${SID}/sitemap`, fd); PAGES = s.pages.filter(p => !p.error); drawTree(s.tree || []); smInfo(s);
    $("s1out").textContent = `${PAGES.length} pages and subpages.`; $("smFile2").value = ""; $("smUrl2").value = ""; }
  catch (e) { alert(e.message); } finally { $("smApply").disabled = false; }
};

// ---- remembered logins (Keychain)
const hostOf = u => { try { const h = new URL(u).host.toLowerCase(); return h.startsWith("www.") ? h.slice(4) : h; } catch { return ""; } };
let SAVED = [];
async function loadLogins() { SAVED = (await api("/api/vtuber/site/logins").catch(() => ({ sites: [] }))).sites; savedState(); }
function savedState() { const h = hostOf($("url").value.trim()), on = !!h && SAVED.includes(h);
  $("forget").hidden = !on; $("savedLogin").textContent = on ? `Saved login for ${h} - leave the password empty to use it.` : "";
  if (on) $("remember").checked = true; }
$("url").addEventListener("input", savedState);
$("forget").onclick = async () => { const h = hostOf($("url").value.trim()); if (!h) return;
  SAVED = (await api(`/api/vtuber/site/logins/${encodeURIComponent(h)}`, undefined, "DELETE")).sites; $("remember").checked = false; savedState(); };
loadLogins();

// ---- 1. login + crawl
$("go").onclick = async () => {
  $("s1out").textContent = ""; $("go").disabled = true;
  let sitemap = null;
  try { sitemap = await sitemapArg(); } catch (e) { $("s1out").innerHTML = `<span class="err">${esc(e.message)}</span>`; $("go").disabled = false; return; }
  const body = { url: $("url").value.trim(), kind: $("kind").value, username: $("user").value, password: $("pass").value, login_url: $("loginUrl").value.trim(),
    creator_work: $("creatorWork").checked, remember: $("remember").checked, sitemap };
  $("pass").value = "";                              // dropped from the page as soon as it's sent
  try { const s = await api("/api/vtuber/site/start", body); SID = s.id; corner(body.username ? "signing_in" : "crawling"); watch(); }
  catch (e) { $("s1out").innerHTML = `<span class="err">${esc(e.message)}</span>`; $("go").disabled = false; }
};
$("goAll").onclick = async () => {
  $("s1out").textContent = ""; $("goAll").disabled = $("go").disabled = true;
  let sitemap = null;
  try { sitemap = await sitemapArg(); } catch (e) { $("s1out").innerHTML = `<span class="err">${esc(e.message)}</span>`; $("goAll").disabled = $("go").disabled = false; return; }
  await liveSave();
  const body = { url: $("url").value.trim(), kind: $("kind").value, username: $("user").value, password: $("pass").value, login_url: $("loginUrl").value.trim(),
    creator_work: $("creatorWork").checked, remember: $("remember").checked, sitemap };
  $("pass").value = "";
  try { const s = await api("/api/vtuber/site/autoreview", body); SID = s.id; AUTO = true; corner(body.username ? "signing_in" : "crawling"); watch();
    $("s3").hidden = false;
    $("result").innerHTML = `<p class="hint">${s.live ? "She's LIVE and reviewing the whole site…" : "Reviewing the whole site…"} watch her in the box on the right.</p>` +
      (s.live_error ? `<p class="err">Couldn't go live: ${esc(s.live_error)}<br>She's still recording the review video.</p>` : "");
    liveState(); }
  catch (e) { $("s1out").innerHTML = `<span class="err">${esc(e.message)}</span>`; }
  $("goAll").disabled = $("go").disabled = false;
};
let AUTO = false;
function watch() {
  clearInterval(poll);
  poll = setInterval(async () => {
    const s = await api(`/api/vtuber/site/${SID}`).catch(() => null); if (!s) return;
    corner(s.status, s.status_text); pageBar(s.current_page);
    if (s.status === "error") { $("s1out").innerHTML = `<span class="err">${esc(s.status_text)}</span>`; $("go").disabled = false; clearInterval(poll); }
    if (s.live_error && !$("result").innerHTML.includes("go live")) $("result").insertAdjacentHTML("afterbegin", `<p class="err">Couldn't go live: ${esc(s.live_error)}</p>`);
    if (s.status === "picking" && $("s2").hidden && !s.autopilot) { PAGES = s.pages.filter(p => !p.error); drawTree(s.tree || []); smInfo(s); $("s2").hidden = false; $("go").disabled = false;
      $("s1out").textContent = `${s.logged_in ? "Signed in. " : ""}${PAGES.length} pages and subpages found.`; }
    if (s.status === "done" || s.render_error) { clearInterval(poll); showResult(s); }
  }, 1200);
}
function drawTree(tree) {
  const node = n => `<li data-u="${esc(n.url)}"><label><input type="checkbox" value="${esc(n.url)}" ${n.error ? "disabled" : ""}> <span>${esc(n.title || n.url)}</span>${n.source === "sitemap" ? '<span class="badge-sm">sitemap</span>' : n.in_sitemap ? '<span class="badge-sm">✓ sitemap</span>' : ""} <small>${esc(new URL(n.url).pathname)}</small></label>${n.children && n.children.length ? `<ul>${n.children.map(node).join("")}</ul>` : ""}</li>`;
  $("tree").innerHTML = `<ul>${tree.map(node).join("")}</ul>`;
  $("tree").onchange = e => { // ticking a page ticks its subpages
    const li = e.target.closest("li"); li.querySelectorAll("input").forEach(i => { if (!i.disabled) i.checked = e.target.checked; }); count(); };
  count();
}
const picked = () => [...$("tree").querySelectorAll("input:checked")].map(i => i.value);
function count() { $("count").textContent = `${picked().length} of ${PAGES.length} selected`; $("review").disabled = !picked().length; }
$("all").onclick = () => { $("tree").querySelectorAll("input:not(:disabled)").forEach(i => i.checked = true); count(); };
$("none").onclick = () => { $("tree").querySelectorAll("input").forEach(i => i.checked = false); count(); };
$("filter").oninput = () => { const q = $("filter").value.toLowerCase(); $("tree").querySelectorAll("li").forEach(li => { li.style.display = !q || li.textContent.toLowerCase().includes(q) ? "" : "none"; }); };

// ---- 2. review
$("review").onclick = async () => {
  const urls = picked(), all = urls.length === PAGES.length;
  try { await api(`/api/vtuber/site/${SID}/select`, all ? { all: true } : { urls }); const rv = await api(`/api/vtuber/site/${SID}/review`, {}); corner("recording"); watch();
    if (rv.live_error) alert("Couldn't go live: " + rv.live_error + "\n\nShe's still recording the review video.");
    $("s3").hidden = false; $("result").innerHTML = `<p class="hint">Recording ${urls.length} page(s)… watch her in the box on the right.</p>`; }
  catch (e) { alert(e.message); }
};
function showResult(s) {
  $("s3").hidden = false;
  if (s.render_error) { $("result").innerHTML = `<p class="err">${esc(s.render_error)}</p>`; return; }
  const o = s.overall || {};
  $("result").innerHTML = `<p><b>${esc(o.title)}</b> · <span class="pill">${o.score}/10</span> ${esc(o.verdict)}</p>
    <video controls src="/api/vtuber/site/${SID}/video.mp4"></video>
    <div class="row"><a class="btn" href="/api/vtuber/site/${SID}/video.mp4" download>Download video</a>
    ${(s.shorts || []).map((_, i) => `<a class="btn ghost" href="/api/vtuber/site/${SID}/short/${i}.mp4" download>Short ${i + 1}</a>`).join("")}
    <button id="upNow" type="button">Upload to YouTube</button></div><div id="upOut" class="hint">${s.uploaded ? "Uploaded: " + esc(s.uploaded.video.url) : ""}</div>`;
  $("upNow").onclick = async () => { $("upOut").textContent = "Uploading…";
    try { const u = await api(`/api/vtuber/site/${SID}/upload`, { privacy: $("privacy").value, shorts: $("autoShorts").checked });
      $("upOut").innerHTML = `Uploaded <a href="${esc(u.video.url)}" target="_blank">${esc(u.video.url)}</a>` + u.shorts.map(x => ` · <a href="${esc(x.url)}" target="_blank">short</a>`).join(""); }
    catch (e) { $("upOut").innerHTML = `<span class="err">${esc(e.message)}</span>`; } };
}

// ---- YouTube
async function ytState() {
  const y = await api("/api/vtuber/youtube").catch(e => ({ error: e.message }));
  let h = y.connected ? `<span class="ok">Connected${y.channel && y.channel.title ? " · " + esc(y.channel.title) : ""}</span>` :
    y.configured ? "Not connected - press Connect YouTube and pick your brand channel in Google's chooser." : "Set up the OAuth client first (below).";
  if (y.connected && (y.channels || []).length > 1)
    h += ` <select id="ytPick">${y.channels.map(c => `<option value="${esc(c.id)}"${y.channel && y.channel.id === c.id ? " selected" : ""}>${esc(c.title || c.id)}</option>`).join("")}</select>`;
  if (y.last_error) h += `<div class="err" style="color:#ff8aa8;margin-top:6px">${esc(y.last_error)}</div>`;
  $("ytState").innerHTML = h;
  const p = document.getElementById("ytPick");
  if (p) p.onchange = () => api("/api/vtuber/youtube/select", { id: p.value }).then(ytState).catch(e => alert(e.message));
  $("ytSetup").open = !y.configured; return y;
}
$("ytSave").onclick = async () => { try { await api("/api/vtuber/youtube/client", $("ytJson").value); $("ytJson").value = ""; ytState(); } catch (e) { alert(e.message); } };
$("ytConnect").onclick = async () => {
  try { const started = await api("/api/vtuber/youtube/connect", {});
    if (!started.opened) window.open(started.auth_url, "lumi-yt", "popup,width=520,height=700");
    const t = setInterval(async () => { const y = await ytState(); if (y.connected || y.last_error) clearInterval(t); }, 2000); setTimeout(() => clearInterval(t), 600000); }
  catch (e) { alert(e.message); }
};
$("ytOff").onclick = async () => { await api("/api/vtuber/youtube/disconnect", {}); ytState(); };
$("ytChannel").onclick = async () => { try { await api("/api/vtuber/youtube/channel", {}); alert("Channel description, keywords and business email updated."); } catch (e) { alert(e.message); } };
const saveSet = p => api("/api/vtuber/reviews/settings", p, "PUT").catch(e => alert(e.message));
$("autoUp").onchange = () => saveSet({ auto_upload: $("autoUp").checked });
$("autoShorts").onchange = () => saveSet({ shorts: $("autoShorts").checked });
$("privacy").onchange = () => saveSet({ privacy: $("privacy").value });
document.querySelectorAll(".shareP").forEach(x => x.onchange = () => saveSet({ share_platforms: [...document.querySelectorAll(".shareP:checked")].map(i => i.value) }));

// ---- creator tags
const NETS = ["x", "instagram", "tiktok", "youtube", "twitch", "github", "website"];
function creatorRow(c = { name: "", socials: {} }) {
  const d = document.createElement("div"); d.className = "creator";
  const first = Object.entries(c.socials || {});
  d.innerHTML = `<input class="cn" placeholder="Creator name" value="${esc(c.name)}">` +
    [0, 1, 2].map(i => `<div style="display:flex;gap:4px"><select class="net">${NETS.map(n => `<option ${first[i] && first[i][0] === n ? "selected" : ""}>${n}</option>`).join("")}</select><input class="hv" placeholder="@handle or link" value="${esc(first[i] ? first[i][1] : "")}"></div>`).join("") +
    `<button class="ghost" type="button">✕</button>`;
  d.querySelector("button").onclick = () => d.remove();
  return d;
}
function renderCreators(list) { $("creators").innerHTML = ""; (list && list.length ? list : [undefined]).forEach(c => $("creators").appendChild(creatorRow(c))); }
$("addCreator").onclick = () => $("creators").appendChild(creatorRow());
$("saveCreators").onclick = async () => {
  const creators = [...$("creators").querySelectorAll(".creator")].map(d => {
    const socials = {}; d.querySelectorAll(".net").forEach((s, i) => { const v = d.querySelectorAll(".hv")[i].value.trim(); if (v) socials[s.value] = v; });
    return { name: d.querySelector(".cn").value.trim(), socials };
  }).filter(c => c.name || Object.keys(c.socials).length);
  await saveSet({ creators }); alert("Creator tags saved.");
};

loadLook(); ytState();

// ---- share to other platforms (Connections hub)
$("shareBtn").onclick = async () => {
  if (!SID) return alert("Make a review first.");
  const platforms = [...document.querySelectorAll(".shareP:checked")].map(x => x.value);
  if (!platforms.length) return alert("Tick at least one platform.");
  try { const r = await api(`/api/vtuber/site/${SID}/share`, { platforms });
    alert(Object.entries(r).map(([p, v]) => `${p}: ${v.error ? "✖ " + v.error : "✔ " + (v.url || v.note || v.id || v.publish_id || "posted")}`).join("\n")); }
  catch (e) { alert(e.message); }
};

// ---- go live
let LIVE = false, PF_BUSY = false, LP_BUSY = false;
async function liveState() {
  const l = await api("/api/vtuber/live").catch(e => ({ error: e.message, settings: {} }));
  const st = l.settings || {};
  LIVE = !!(l.live || l.starting);
  $("liveOn").checked = !!st.enabled;
  if (!PF_BUSY) {
    if (l.live) { $("liveTw").checked = (l.platforms || []).includes("twitch"); $("liveYt").checked = (l.platforms || []).includes("youtube"); }
    else { $("liveTw").checked = !!st.twitch; $("liveYt").checked = !!st.youtube; }
  }
  const outs = l.outputs || {};
  [["twitch", "liveTwSt"], ["youtube", "liveYtSt"]].forEach(([p, id]) => { const o = l.live && outs[p];
    $(id).innerHTML = o ? (o.status === "failed" ? `<span class="err">failed</span>` : o.status === "live" ? `<span class="ok">● on air</span>` : esc(o.status)) : ""; $(id).title = (o && o.error) || ""; });
  // Go Live stays locked ("Live") from click until the stream has fully ended - no double starts
  $("liveStart").dataset.keepDisabled = LIVE ? "1" : "";
  if (!LP_BUSY) { $("liveStart").disabled = LIVE; $("liveStart").textContent = LIVE ? (l.starting ? "Starting…" : "● Live") : "Go live"; }
  $("liveStrict").value = st.strictness || "medium"; $("liveReply").checked = st.reply_chat !== false; $("liveYtPriv").value = st.privacy || "public";
  const onAir = l.live && (l.on_air || !(l.platforms || []).includes("twitch"));
  $("liveDot").textContent = !l.live ? "Offline" : onAir ? `● ON AIR ${Math.floor((l.uptime || 0) / 60)}m` : "Connecting… (waiting for Twitch to confirm)";
  $("liveDot").style.background = onAir ? "#c0123c" : l.live ? "#8a6d1c" : "";
  const yl = l.youtube ? ` · YouTube: ${esc(l.youtube.lifecycle || "")}${l.youtube.stream_status ? " / stream " + esc(l.youtube.stream_status) : ""}` : "";
  $("liveOut").innerHTML = l.live ? `<b>${esc((l.meta || {}).title)}</b> · ${esc((l.platforms || []).join(" + "))}${l.youtube && l.youtube.url ? ` · <a href="${esc(l.youtube.url)}" target="_blank">YouTube</a>` : ""}${yl} · ${l.viewers || 0} chatter(s) · ${l.moderation || 0} mod action(s)` + (l.error ? `<br><span class="err">${esc(l.error)}</span>` : "")
    : (l.error ? `<span class="err">${esc(l.error)}</span>` : "");
  return l;
}
const liveSave = () => api("/api/vtuber/live/settings", { enabled: $("liveOn").checked, twitch: $("liveTw").checked, youtube: $("liveYt").checked,
  strictness: $("liveStrict").value, reply_chat: $("liveReply").checked, privacy: $("liveYtPriv").value }, "PUT").catch(e => alert(e.message));
["liveOn", "liveStrict", "liveReply", "liveYtPriv"].forEach(id => $(id).onchange = liveSave);
// platform boxes: offline = saved preference; live = add/drop that platform on the running stream (own progress bar)
[["liveTw", "twitch", "Twitch"], ["liveYt", "youtube", "YouTube"]].forEach(([id, pf, name]) => $(id).onchange = async () => {
  const el = $(id), on = el.checked;
  if (!LIVE) return liveSave();
  PF_BUSY = true;
  try { await LumiProgress.run(el.closest("label"), on ? `Adding ${name} to the stream` : `Removing ${name}`, () => api("/api/vtuber/live/platform", { platform: pf, on })); }
  catch (e) { el.checked = !on; }
  finally { PF_BUSY = false; liveState(); }
});
$("liveStart").onclick = async () => {
  if (LIVE) return;
  LP_BUSY = true; LIVE = true; $("liveStart").textContent = "Starting…"; $("liveStart").dataset.keepDisabled = "1";
  try { await liveSave(); await api("/api/vtuber/live/start", { site: hostOf($("url").value.trim()) || "a website" }); }
  catch (e) { alert(e.message); throw e; }
  finally { LP_BUSY = false; await liveState(); }
};
$("liveStop").onclick = async () => { await api("/api/vtuber/live/stop", {}); await liveState(); };
$("liveKill").onclick = async () => { await api("/api/vtuber/live/emergency", {}); liveState(); };
document.querySelector("#liveSec details").ontoggle = async e => { if (!e.target.open) return;
  const { log } = await api("/api/vtuber/live/moderation"); $("modLog").innerHTML = log.length ? log.reverse().map(x => `${new Date(x.t * 1000).toLocaleTimeString()} · ${esc(x.platform)} · <b>${esc(x.user)}</b> · ${esc(x.action)}${x.seconds ? " " + x.seconds + "s" : ""} · ${esc(x.reason)}`).join("<br>") : "No actions yet."; };
liveState(); setInterval(liveState, 5000);

// ---- Just Chatting (free stream)
async function jcState() {
  const j = await api("/api/vtuber/justchat").catch(() => null); if (!j) return;
  $("jcDot").textContent = j.running ? (j.live ? "● LIVE" : "On (not live)") : "Off";
  $("jcDot").style.background = j.running && j.live ? "#c0123c" : "";
  if (j.page) pageBar(j.page);
  $("jcLog").innerHTML = (j.error ? `<span class="err">${esc(j.error)}</span><br>` : "") +
    (j.transcript || []).slice(-30).map(r => `<b>${esc(r.who)}</b>: ${esc(r.text)}`).join("<br>");
  $("jcLog").scrollTop = 1e9;
  if (j.running && !liveT) liveT = setInterval(() => { if (SID || j.page) $("live").src = `/api/vtuber/justchat/live.jpg?t=${Date.now()}`; }, 900);
}
$("jcStart").onclick = async () => { await liveSave(); $("jcStart").disabled = true;
  try { await api("/api/vtuber/justchat/start", { live: $("jcLive").checked }); } catch (e) { alert(e.message); }
  $("jcStart").disabled = false; jcState(); liveState(); };
$("jcStop").onclick = async () => { stopMic(); await api("/api/vtuber/justchat/stop", {}).catch(e => alert(e.message)); jcState(); liveState(); };
const jcSend = async () => { const t = $("jcText").value.trim(); if (!t) return; $("jcText").value = "";
  try { await api("/api/vtuber/justchat/say", { text: t }); } catch (e) { alert(e.message); } jcState(); };
$("jcSend").onclick = jcSend; $("jcText").onkeydown = e => { if (e.key === "Enter") jcSend(); };
let micStream = null, rec = null, vadT = null;
async function sendAudio(blob) {
  if (!blob || blob.size < 2000) return;
  const fd = new FormData(); fd.append("audio", blob, "mic.webm"); $("jcMicOut").textContent = "…listening";
  try { const r = await fetch("/api/vtuber/justchat/mic", { method: "POST", body: fd }); const j = await r.json();
    $("jcMicOut").textContent = r.ok ? (j.text ? `heard: "${j.text}"` : "") : (j.detail || "mic error"); } catch (e) { $("jcMicOut").textContent = e.message; }
  jcState();
}
async function getMic() { if (!micStream) micStream = await navigator.mediaDevices.getUserMedia({ audio: true }); return micStream; }
function record(stream) { const chunks = []; const r = new MediaRecorder(stream); r.ondataavailable = e => chunks.push(e.data);
  r.onstop = () => sendAudio(new Blob(chunks, { type: r.mimeType || "audio/webm" })); r.start(); return r; }
$("jcPtt").onmousedown = async () => { try { rec = record(await getMic()); $("jcPtt").textContent = "🔴 Talking…"; } catch (e) { alert("Mic: " + e.message); } };
const pttUp = () => { if (rec && rec.state === "recording") rec.stop(); rec = null; $("jcPtt").textContent = "🎙 Hold to talk"; };
$("jcPtt").onmouseup = pttUp; $("jcPtt").onmouseleave = pttUp;
function stopMic() { clearInterval(vadT); vadT = null; if (rec && rec.state === "recording") rec.stop(); rec = null; $("jcAlways").checked = false; }
$("jcAlways").onchange = async () => {   // simple energy VAD: record while you're talking, send after ~1.2 s of silence
  if (!$("jcAlways").checked) return stopMic();
  const s = await getMic(); const ctx = new AudioContext(); const an = ctx.createAnalyser(); ctx.createMediaStreamSource(s).connect(an);
  const buf = new Uint8Array(an.fftSize); let quiet = 0;
  vadT = setInterval(() => { an.getByteTimeDomainData(buf); let e = 0; for (const v of buf) e = Math.max(e, Math.abs(v - 128));
    if (e > 18) { quiet = 0; if (!rec) rec = record(s); } else if (rec && ++quiet > 12) { rec.stop(); rec = null; } }, 100);
};
jcState(); setInterval(jcState, 2500);

// ---- tabs (Review / Live / Publish); state kept across visits
function tab(name) {
  document.querySelectorAll("#revTabs button").forEach(b => b.classList.toggle("on", b.dataset.tab === name));
  document.querySelectorAll(".col > .tab").forEach(t => t.hidden = t.dataset.tab !== name);
  try { localStorage.setItem("lumi.reviews.tab", name); } catch (e) {}
}
$("revTabs").onclick = e => { const b = e.target.closest("button[data-tab]"); if (b) tab(b.dataset.tab); };
tab((() => { try { return localStorage.getItem("lumi.reviews.tab") || "review"; } catch (e) { return "review"; } })());
// ---- every action button gets the shared progress bar (step text from the backend job API)
[["goAll", "Review whole site"], ["go", "Log in & scan"], ["review", "Reviewing pages"], ["smApply", "Reading sitemap"],
 ["liveStart", "Starting live"], ["liveStop", "Ending stream"], ["jcStart", "Starting Just Chatting"], ["jcStop", "Stopping Just Chatting"],
 ["ytConnect", "Connecting YouTube"], ["ytChannel", "Updating channel info"], ["ytSave", "Saving OAuth client"], ["shareBtn", "Posting review"],
 ["saveCreators", "Saving creator tags"]].forEach(([id, label]) => {
  const el = $(id), f = el && el.onclick; if (!f) return;
  el.onclick = ev => LumiProgress.run(el, label, () => f.call(el, ev)).catch(() => {});
});

// ---- local monitor: her voice on this computer's speakers (reviews, live, Just Chatting)
(async () => {
  const cb = document.getElementById("hearLocal"); if (!cb) return;
  try { cb.checked = (await api("/api/vtuber/monitor")).hear_locally; } catch {}
  cb.onchange = () => api("/api/vtuber/monitor", { hear_locally: cb.checked }, "PUT").catch(e => alert(e.message));
})();

// ---- output modes (built-in RTMP / Streamlabs-OBS / VTube Studio)
(function () {
  const $o = id => document.getElementById(id); if (!$o("outMode")) return;
  const run = (btn, label, fn) => window.LumiProgress ? LumiProgress.run(btn, label, fn) : fn();
  async function refreshOut() {
    const o = await api("/api/vtuber/output").catch(() => null); if (!o) return;
    $o("outMode").value = o.mode; $o("obsUrl").textContent = o.browser_source; $o("obsAud").textContent = o.audio_source;
    $o("outObs").hidden = o.mode !== "obs"; $o("outVts").hidden = o.mode !== "vts";
    $o("obsSecret").placeholder = (o[$o("obsApp").value + "_saved"] ? "Saved in Keychain ✓ - type to replace" : "WebSocket password / API token (saved to Keychain)");
  }
  $o("outMode").onchange = async () => { await api("/api/vtuber/live/settings", { output_mode: $o("outMode").value }, "PUT").catch(e => alert(e.message)); refreshOut(); };
  $o("obsApp").onchange = refreshOut;
  document.querySelectorAll("[data-copy]").forEach(b => b.onclick = () => navigator.clipboard.writeText($o(b.dataset.copy).textContent));
  $o("obsSave").onclick = () => run($o("obsSave"), "Saving to Keychain", async () => {
    const v = $o("obsSecret").value; if (!v) throw new Error("type it first");
    await api("/api/vtuber/output/secret", { app: $o("obsApp").value, value: v }); $o("obsSecret").value = ""; refreshOut(); });
  const test = (btn, app, url) => run(btn, "Connecting", async () => {
    const r = await api("/api/vtuber/output/test", { app, url });
    if (!r.ok) throw new Error(r.error || "couldn't connect");
    if (r.scenes) $o("obsScene").innerHTML = r.scenes.map(s => `<option ${s === r.current ? "selected" : ""}>${esc(s)}</option>`).join("");
  });
  $o("obsTest").onclick = () => test($o("obsTest"), $o("obsApp").value, "");
  $o("vtsTest").onclick = () => test($o("vtsTest"), "vts", $o("vtsUrl").value.trim());
  const ctl = (btn, action) => run(btn, action === "scene" ? "Switching scene" : action === "start" ? "Starting stream in " + $o("obsApp").value : "Stopping", () =>
    api("/api/vtuber/output/control", { app: $o("obsApp").value, action, scene: $o("obsScene").value }));
  $o("obsStart").onclick = () => { if (confirm("Start a PUBLIC stream from " + $o("obsApp").value + "?")) ctl($o("obsStart"), "start"); };
  $o("obsStop").onclick = () => ctl($o("obsStop"), "stop");
  $o("obsSceneGo").onclick = () => ctl($o("obsSceneGo"), "scene");
  $o("liveLocal").onclick = () => run($o("liveLocal"), "Local test stream", async () => {
    await api("/api/vtuber/live/start", { platforms: ["local"], site: "local test" });
    await new Promise(r => setTimeout(r, 20000));
    const s = await api("/api/vtuber/live/stop", {});
    $o("liveOut").textContent = `Local test saved: ${s.recording || "?"} · 3D frames ${s.stage ? s.stage.frames : 0}`;
  });
  refreshOut();
})();
