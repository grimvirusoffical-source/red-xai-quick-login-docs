// Connections hub: YouTube, Twitch, X, Instagram, Threads, TikTok, Kik.
const $ = id => document.getElementById(id) || (window.LumiBoundary ? LumiBoundary.missing(id) : document.createElement("div"));
const esc = s => String(s ?? "").replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
async function api(path, body) {
  const r = await fetch(path, { method: body === undefined ? "GET" : "POST", headers: Object.assign({ "Content-Type": "application/json" }, window.LumiProgress ? LumiProgress.headers() : {}),
    body: body === undefined ? undefined : JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.detail || r.statusText);
  return j;
}
const ID_LABEL = { tiktok: "Client key", x: "OAuth 2.0 Client ID", instagram: "Instagram app ID", threads: "Threads app ID", twitch: "Client ID" };
function card(p, s) {
  const ok = s.connected, sess = s.manual_session || {};
  const acct = s.account && s.account.name ? " · @" + esc(s.account.name) : (s.channel && s.channel.title ? " · " + esc(s.channel.title) : "");
  let h = `<div class="card" data-p="${p}"><h3>${esc(s.name)} <span class="pill ${ok ? "ok" : ""}">${ok ? "API connected" + acct : s.api ? "API not connected" : "browser only"}</span></h3>`;
  h += `<div class="feat">${esc((s.features || []).join(" · "))}</div>`;
  h += `<div class="feat">Manual login: ${sess.exists ? "signed in (since " + esc(sess.since) + ")" : "not signed in"}</div>`;
  h += `<div class="row">`;
  if (p === "youtube") h += `<a class="btn" href="/vtuber/reviews">Connect on Reviews</a>`;
  else if (s.api) h += `<button data-a="connect">Connect (API)</button>${ok ? `<button class="ghost" data-a="disconnect">Disconnect</button>` : ""}`;
  h += `<button class="ghost" data-a="login">Manual login</button><button class="ghost" data-a="loginLumi" title="Lumi AI's own window: the session is kept for posting/streaming">Log in (Lumi window)</button>${sess.exists ? `<button class="ghost" data-a="forget">Forget session</button>` : ""}</div>`;
  h += `<details><summary>Save username/password for autofill ${s.login_saved ? "· saved" : ""}</summary><input data-f="lu" placeholder="Username / email" autocomplete="off">
      <input data-f="lp" type="password" placeholder="Password" autocomplete="new-password"><button class="ghost" data-a="cred">Save to Keychain</button>${s.login_saved ? `<button class="ghost" data-a="credForget">Forget</button>` : ""}</details>`;
  if (s.api === "oauth") {
    h += `<details ${s.configured ? "" : "open"}><summary class="hint">Developer app ${s.configured ? "(saved)" : "(needed for API)"}</summary>
      <input data-f="cid" placeholder="${ID_LABEL[p] || "Client ID"}" autocomplete="off"><input data-f="sec" type="password" placeholder="Client secret" autocomplete="off">
      <button class="ghost" data-a="client">Save to Keychain</button></details>`;
    if (s.paste_token) h += `<details><summary class="hint">…or paste a long-lived token from the Meta dashboard</summary>
      <input data-f="tok" type="password" placeholder="Access token" autocomplete="off"><button class="ghost" data-a="token">Save token</button></details>`;
  }
  if (p === "twitch") h += `<details><summary class="hint">Go live / chat</summary>
      <input data-f="key" type="password" placeholder="Stream key (live_…) ${s.stream_key_saved ? "· saved" : ""}" autocomplete="off"><button class="ghost" data-a="key">Save stream key</button>
      <p class="hint">OBS / encoder server: rtmp://live.twitch.tv/app/</p>
      <input data-f="title" placeholder="Stream title"><button class="ghost" data-a="title">Set title</button>
      <button class="ghost" data-a="listen">Let Lumi AI read my chat</button><button class="ghost" data-a="clip">Clip that</button></details>`;
  if (s.last_error) h += `<div class="err">${esc(s.last_error)}</div>`;
  return h + `</div>`;
}
async function load() {
  const d = await api("/api/vtuber/social");
  $("redir").textContent = d.redirect_uri;
  $("grid").innerHTML = Object.entries(d.platforms).map(([p, s]) => card(p, s)).join("");
}
$("grid").onclick = async e => {
  const b = e.target.closest("button[data-a]"); if (!b) return;
  const c = b.closest(".card"), p = c.dataset.p, a = b.dataset.a, f = k => (c.querySelector(`[data-f="${k}"]`) || {}).value || "";
  const base = `/api/vtuber/social/${p}`;
  const label = { connect: "Connecting", login: "Opening sign-in", loginLumi: "Opening Lumi's sign-in window", cred: "Saving to Keychain", credForget: "Forgetting login", client: "Saving app", token: "Saving token", disconnect: "Disconnecting",
    forget: "Forgetting session", key: "Saving stream key", title: "Updating stream title", listen: "Joining chat", clip: "Clipping" }[a] || "Working";
  await LumiProgress.run(b, label, async () => {
    if (a === "connect") {
      const r = await api(base + "/connect", {});
      if (!r.opened) window.open(r.auth_url, "lumi-social", "popup,width=560,height=760");
      const t = setInterval(load, 2500); setTimeout(() => clearInterval(t), 300000);
    } else if (a === "login") { b.textContent = "Sign in in the window that opened…"; const r = await api(base + "/login", {}); alert(r.opened_in ? "Opened the sign-in page in your browser. Sign in there yourself." : r.signed_in ? "Signed in. Session saved in Lumi AI's private browser." : "Not signed in (window closed or timed out)."); }
    else if (a === "loginLumi") { b.textContent = "Sign in in Lumi's window…"; const r = await api(base + "/login?private=true", {}); alert(r.signed_in ? "Signed in. Session kept in Lumi AI's window for posting." : "Not signed in (window closed or timed out)."); }
    else if (a === "cred") { await api(base + "/credentials", { username: f("lu"), password: f("lp") }); c.querySelector('[data-f="lp"]').value = ""; }
    else if (a === "credForget") await api(base + "/credentials", { forget: true });
    else if (a === "client") await api(base + "/client", { client_id: f("cid"), client_secret: f("sec") });
    else if (a === "token") await api(base + "/token", { access_token: f("tok") });
    else if (a === "disconnect") await api(base + "/disconnect", {});
    else if (a === "forget") await api(base + "/forget", {});
    else if (a === "key") await api("/api/vtuber/social/twitch/stream-key", { key: f("key") });
    else if (a === "title") await api("/api/vtuber/social/twitch/stream-info", { title: f("title") });
    else if (a === "listen") { await api("/api/vtuber/social/twitch/chat", { listen: true }); alert("Lumi AI is reading your Twitch chat."); }
    else if (a === "clip") { const r = await api("/api/vtuber/social/twitch/clip", {}); alert("Clip: " + (r.edit_url || r.id)); }
  }).catch(err => alert(err.message));
  setTimeout(load, 1500);
};
load();

// ---- Choose browser
async function loadBrowsers() {
  const d = await api("/api/vtuber/browsers");
  const opts = [...d.installed, d.private_option];
  $("browserSel").innerHTML = opts.map(b => `<option value="${esc(b.id)}" ${b.id === d.browser ? "selected" : ""}>${esc(b.name)}${b.version ? " " + esc(b.version.split(".")[0]) : ""}</option>`).join("");
  $("browserMsg").textContent = d.installed.length ? `${d.installed.length} browsers found${d.saved ? "" : " · default"}` : "No browsers found";
}
$("browserSel").onchange = async () => {
  const r = await fetch("/api/vtuber/browsers", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ browser: $("browserSel").value }) });
  $("browserMsg").textContent = r.ok ? "Saved" : "Couldn't save";
};
loadBrowsers().catch(() => {});

// ---- Find my socials
const LBL = { waiting: "waiting", signing_in: "signing in…", confirm: "", connected: "✔ connected", skipped: "skipped", opened: "opened", error: "error" };
function renderFind(f) {
  $("findBox").hidden = false;
  $("findStep").textContent = f.running ? f.step : "Done";
  $("findProg").style.width = (f.running ? f.progress : 100) + "%";
  $("findItems").innerHTML = Object.entries(f.items).map(([p, it]) => {
    const who = it.account && it.account.name ? "@" + esc(it.account.name) : "";
    let act = "";
    if (it.state === "confirm") act = `<span>Is <b>${who || "this account"}</b> Lumi's account?</span> <button data-f="yes" data-p="${p}">Connect</button><button class="ghost" data-f="no" data-p="${p}">Skip</button>`;
    else if (it.state === "signing_in" || it.state === "waiting") act = `<button class="ghost" data-f="skip" data-p="${p}">Skip</button>`;
    return `<div class="it"><b>${esc(it.name)}</b><span class="st">${esc(LBL[it.state] ?? it.state)} ${it.state === "connected" ? who : ""} ${esc(it.msg && it.state !== "confirm" ? "– " + it.msg : "")}</span>${act}</div>`;
  }).join("");
}
let findT = null;
async function pollFind() { const f = await api("/api/vtuber/social/find"); renderFind(f); if (!f.running) { clearInterval(findT); findT = null; load(); } }
$("findBtn").onclick = () => LumiProgress.run($("findBtn"), "Finding your socials", async () => {
  renderFind(await api("/api/vtuber/social/find", {}));
  findT = findT || setInterval(pollFind, 1000);
  while (findT) await new Promise(r => setTimeout(r, 1000));
}).catch(e => alert(e.message));
$("findItems").onclick = async e => {
  const b = e.target.closest("button[data-f]"); if (!b) return;
  const f = b.dataset.f, body = f === "skip" ? { skip: true } : { yes: f === "yes" };
  renderFind(await api(`/api/vtuber/social/find/${b.dataset.p}`, body));
};
