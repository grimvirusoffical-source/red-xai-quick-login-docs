const $ = id => document.getElementById(id) || (window.LumiBoundary ? LumiBoundary.missing(id) : document.createElement("div"));
const esc = s => String(s ?? "").replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
async function api(path, body, method) {
  const r = await fetch(path, { method: method || (body === undefined ? "GET" : "POST"),
    headers: Object.assign(body !== undefined && !(body instanceof FormData) ? { "Content-Type": "application/json" } : {}, LumiProgress.headers()),
    body: body === undefined ? undefined : body instanceof FormData ? body : JSON.stringify(body) });
  const j = await r.json().catch(() => ({})); if (!r.ok) throw new Error(j.detail || r.statusText); return j;
}
const btn = (id, label, fn) => { const el = $(id); el.onclick = () => LumiProgress.run(el, label, fn).catch(e => alert(e.message)); };
const when = t => t ? new Date(t * 1000).toLocaleString() : "";

// ---- planning chat (text or hold-to-talk)
const HIST = [];
function chatAdd(who, text) { HIST.push({ who, text }); $("chatLog").insertAdjacentHTML("beforeend", `<div class="m ${who === "grim" ? "" : "them"}"><b>${who === "grim" ? "you" : "Lumi"}:</b> ${esc(text)}</div>`); $("chatLog").scrollTop = 1e9; }
async function say(text) {
  if (!text.trim()) return; chatAdd("grim", text);
  const r = await api("/api/vtuber/calls/chat", { text, history: HIST.slice(0, -1) }); chatAdd("lumi", r.reply);
}
btn("chatSend", "Lumi is thinking", async () => { const t = $("chatIn").value; $("chatIn").value = ""; await say(t); });
$("chatIn").onkeydown = e => { if (e.key === "Enter") $("chatSend").click(); };
let rec = null, chunks = [];
$("chatMic").onpointerdown = async () => {
  try { const s = await navigator.mediaDevices.getUserMedia({ audio: true }); chunks = []; rec = new MediaRecorder(s);
    rec.ondataavailable = e => chunks.push(e.data); rec.start(); $("chatMic").textContent = "● Listening"; } catch (e) { alert("Mic: " + e.message); }
};
$("chatMic").onpointerup = $("chatMic").onpointerleave = () => {
  if (!rec || rec.state !== "recording") return;
  rec.onstop = () => { rec.stream.getTracks().forEach(t => t.stop()); $("chatMic").textContent = "🎙 Hold";
    const fd = new FormData(); fd.append("audio", new Blob(chunks, { type: rec.mimeType }), "talk.webm");
    LumiProgress.run($("chatMic"), "Listening", async () => { const r = await api("/api/vtuber/calls/hear", fd); await say(r.text || ""); }).catch(e => alert(e.message)); };
  rec.stop();
};

// ---- state
let CUR = null, poll = null;
async function state() {
  const s = await api("/api/vtuber/calls");
  const st = s.settings;
  $("setState").innerHTML = st.configured ? `<span class="ok">Ready</span> · from ${esc(st.from_number)} · ${st.api_key ? "API key" : "auth token"}${st.public_url ? "" : ' · <span class="err">no public URL</span>'}`
    : `<span class="err">Not set up yet.</span> ${st.account_sid ? "SID ✓ " : ""}${st.auth_token || st.api_key ? "secret ✓ " : ""}${st.from_number ? "number ✓" : ""}`;
  $("sPub").placeholder = st.public_url || "Public https URL to this app (e.g. Cloudflare tunnel)";
  const ph = (id, ok, base) => { $(id).placeholder = ok ? "✓ saved in Keychain (type to replace)" : base; };
  ph("sSid", st.account_sid, "Account SID (AC…)"); ph("sTok", st.auth_token, "Auth token");
  ph("sKey", st.api_key, "API key SID (SK…) – optional"); ph("sSec", st.api_key, "API key secret – optional");
  $("sFrom").placeholder = st.from_number ? `✓ saved: ${st.from_number} (type to replace)` : "From number (your Twilio number, +1…)";
  $("dnc").innerHTML = s.dnc.map(n => `<li>${esc(n)} <button class="ghost" data-rm="${esc(n)}" style="padding:1px 6px">remove</button></li>`).join("") || "<li>Empty.</li>";
  $("hist").innerHTML = s.history.map(h => `<div>${esc(h.to)} · ${esc(h.status)}${h.end_reason ? " (" + esc(h.end_reason) + ")" : ""} · ${when(h.started)}</div>`).join("") || "No calls yet.";
  if (!CUR && s.active.length) follow(s.active[0].id);
}
// ---- animated phone: rings until answered, off the hook on pickup, handset shakes with their voice, hang-up slam
const Phone = {
  st: "idle", lv: 0, el: document.getElementById("phone"),
  set(st, label) {
    if (label) $("phoneLbl").textContent = label;
    if (st === this.st) return;
    this.st = st;
    if (!this.el) return;
    this.el.setAttribute("class", st);
    if (st === "hangup") { $("partial").textContent = ""; }
    if (st === "hangup") setTimeout(() => { if (this.st === "hangup") this.set("idle", "Call ended."); }, 1600);
  },
  fromStatus(c) {
    const s = c.status;
    if (s === "ended" || s === "failed") return this.set(this.st === "idle" ? "idle" : "hangup", `Call ended${c.end_reason ? " – " + c.end_reason : ""}`);
    if (["dialing", "queued", "initiated", "ringing"].includes(s)) return this.set("ringing", `Ringing ${c.to}…`);
    this.set("offhook", `On the phone with ${c.to}`);
  },
};
(function shake() {
  const top = document.getElementById("hsTop"), t = performance.now() / 1000;
  Phone.lv *= 0.9;
  if (top) {
    const a = (Phone.st === "offhook" || Phone.st === "talking") ? Phone.lv : 0;
    top.setAttribute("transform", a > 0.02 ? `translate(${(Math.sin(t * 53) * 2.2 * a).toFixed(2)} ${(Math.cos(t * 47) * 1.6 * a).toFixed(2)}) rotate(${(Math.sin(t * 41) * 5 * a).toFixed(2)} 75 32)` : "");
  }
  requestAnimationFrame(shake);
})();
window.LumiPhone = Phone;

// ---- live call audio in the app (WebAudio). Skipped when it's already on the Mac speakers (ev.monitor).
let AC = null, playAt = 0;
function playPcm(b64, rate) {
  AC = AC || new (window.AudioContext || window.webkitAudioContext)();
  const bin = atob(b64), n = bin.length >> 1, buf = AC.createBuffer(1, n, rate), ch = buf.getChannelData(0);
  for (let i = 0; i < n; i++) { let v = bin.charCodeAt(2 * i) | (bin.charCodeAt(2 * i + 1) << 8); if (v > 32767) v -= 65536; ch[i] = v / 32768; }
  const src = AC.createBufferSource(); src.buffer = buf; src.connect(AC.destination);
  playAt = Math.max(playAt, AC.currentTime + 0.05); src.start(playAt); playAt += buf.duration;
}
try {
  const es = new EventSource("/api/vtuber/events");
  es.onmessage = m => {
    let ev; try { ev = JSON.parse(m.data); } catch (e) { return; }
    if (!ev || !ev.call || (CUR && ev.call !== CUR)) return;
    if (ev.type === "call_audio") { Phone.lv = Math.max(Phone.lv, ev.level || 0); if (!ev.monitor) playPcm(ev.pcm, ev.rate || 8000); }
    else if (ev.type === "call_state") {
      if (ev.state === "ringing") Phone.set("ringing");
      else if (ev.state === "answered" || ev.state === "in-progress") Phone.set("offhook", "Connected – live");
      else if (ev.state === "ended") Phone.set("hangup", `Call ended${ev.reason ? " – " + ev.reason : ""}`);
      else if (ev.state === "barge_in") $("partial").textContent = "(they cut in – she stopped)";
    } else if (ev.type === "call_partial") $("partial").textContent = "… " + ev.text;
    else if (ev.type === "call_heard") $("partial").textContent = "";
  };
} catch (e) {}

function render(c) {
  Phone.fromStatus(c);
  $("callState").textContent = `${c.to} · ${c.status}${c.end_reason ? " – " + c.end_reason : ""}`;
  $("tx").innerHTML = (c.transcript || []).map(t => `<div class="m ${t.who === "them" ? "them" : t.who.startsWith("grim") ? "note" : t.who === "system" ? "sys" : ""}"><b>${esc(t.who === "lumi" ? "Lumi" : t.who)}:</b> ${esc(t.text)}</div>`).join("");
  $("tx").scrollTop = 1e9;
  const live = c.status !== "ended" && c.status !== "failed";
  $("hangBtn").disabled = $("noteBtn").disabled = !live; $("callBtn").disabled = live;
  if (!live) { clearInterval(poll); poll = null; CUR = null; state(); }
}
function follow(id) {
  CUR = id; clearInterval(poll);
  const tick = async () => { try { render(await api(`/api/vtuber/calls/${id}`)); } catch (e) { clearInterval(poll); } };
  tick(); poll = setInterval(tick, 1500);
}
btn("callBtn", "Dialing", async () => {
  const to = $("to").value.trim(); if (!to) throw new Error("Enter a number.");
  if (!confirm(`Call ${to}? She opens by saying she's an AI and hangs up if they ask her to stop.`)) return;
  const c = await api("/api/vtuber/calls/start", { to, goal: $("goal").value }); follow(c.id);
});
btn("hangBtn", "Hanging up", async () => { if (CUR) render(await api(`/api/vtuber/calls/${CUR}/hangup`, {})); });
btn("noteBtn", "Whispering", async () => { if (!CUR) return; render(await api(`/api/vtuber/calls/${CUR}/instruct`, { text: $("note").value })); $("note").value = ""; });
btn("sSave", "Saving to Keychain", async () => {
  const b = { account_sid: $("sSid").value, auth_token: $("sTok").value, api_key_sid: $("sKey").value, api_key_secret: $("sSec").value, from_number: $("sFrom").value, public_url: $("sPub").value };
  if (!Object.values(b).some(v => String(v || "").trim())) throw new Error("Nothing new to save - your Twilio settings are already in the Keychain.");
  await api("/api/vtuber/calls/settings", b, "PUT"); ["sSid", "sTok", "sKey", "sSec", "sFrom", "sPub"].forEach(i => $(i).value = ""); await state();
  const c = await api("/api/vtuber/sms/check").catch(() => null);
  $("setState").insertAdjacentHTML("beforeend", c ? (c.auth_ok ? ' · <span class="ok">✓ saved &amp; Twilio login works</span>' : ` · <span class="err">saved, but Twilio rejected it: ${esc((c.problems || [])[0] || "")}</span>`) : "");
});
async function tunState() {
  const t = await api("/api/vtuber/calls/tunnel").catch(() => null); if (!t) return;
  $("tunState").innerHTML = t.status === "up" ? `<span class="ok">● Tunnel up</span> ${esc(t.url)} · via ${esc(t.via || "")} · Twilio number webhook: ${esc(t.webhook || "-")}${t.restarts ? ` · restarted ${t.restarts}×` : ""}`
    : t.status === "off" ? "Tunnel off. It only lets Twilio's webhooks in (signature-checked); the rest of the app stays private."
    : `<span class="${t.status === "failed" ? "err" : ""}">${esc(t.status)}</span> ${esc(t.error || "")}`;
}
btn("tunStart", "Setting up public URL", async () => { await api("/api/vtuber/calls/tunnel/start", {}); await tunState(); await state(); });
btn("tunStop", "Stopping tunnel", async () => { await api("/api/vtuber/calls/tunnel/stop", {}); await tunState(); });
tunState(); setInterval(tunState, 5000);
btn("dncAdd", "Adding", async () => { await api("/api/vtuber/calls/dnc", { number: $("dncIn").value }); $("dncIn").value = ""; await state(); });
$("dnc").onclick = e => { const n = e.target.dataset.rm; if (n && confirm(`Remove ${n} from do-not-call?`)) api("/api/vtuber/calls/dnc", { remove: n }).then(state); };
state();
