/* LumiAI front end — Chat / Image / Anime / Video / Audio / Crawl (Red-XAI-Hunt) / Train / Library / Settings */
"use strict";
const $ = s => document.querySelector(s), $$ = s => [...document.querySelectorAll(s)];
const MAX_REFS = 20;
const isRemoteShell = !/^https?:$/.test(location.protocol) || window.Capacitor !== undefined;
let SERVER = localStorage.getItem("lumi.server") || localStorage.getItem("toxic.server") || (isRemoteShell ? "" : location.origin);
let TOKEN = localStorage.getItem("lumi.token") || localStorage.getItem("toxic.token") || "";
let settings = {}, system = {};
const bags = { anime: [], image: [], video: [] };

async function api(path, opts = {}) {
  // Native main-process proxy adds proof of this desktop instance. The proof never enters JS.
  if (window.toxic?.lumiConnect?.request && SERVER === location.origin &&
      (/^\/api\/chat(?:\/history(?:\?limit=\d+)?)?$/.test(path) || /^\/api\/jobs(?:\/[a-zA-Z0-9_-]+(?:\/cancel)?)?$/.test(path))) {
    const response = await window.toxic.lumiConnect.request({ method: opts.method || "GET", path,
      ...(opts.body ? { body: JSON.parse(opts.body) } : {}) });
    if (!response.ok) throw new Error(response.error || "The native Lumi request failed.");
    return response.result;
  }
  const headers = Object.assign({}, opts.headers || {});
  if (TOKEN) { headers["X-Lumi-Token"] = TOKEN; headers["X-Toxic-Token"] = TOKEN; }
  const r = await fetch(SERVER + path, Object.assign({}, opts, { headers }));
  if (!r.ok) { let d = r.statusText; try { d = (await r.json()).detail || d; } catch (e) {} throw new Error(d); }
  return r.json();
}
const jsonPost = (p, body, method = "POST") => api(p, { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
const fileUrl = u => SERVER + u + (TOKEN ? (u.includes("?") ? "&" : "?") + "token=" + encodeURIComponent(TOKEN) : "");
const fmtTime = s => { if (s == null) return "estimating…"; s = Math.round(s); const h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60), x = s % 60;
  return (h ? h + "h " : "") + (h || m ? m + "m " : "") + x + "s"; };
const esc = s => String(s ?? "").replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
const num = id => { const v = $(id)?.value; return v === "" || v == null ? undefined : Number(v); };
const lines = id => ($(id)?.value || "").split("\n").map(s => s.trim()).filter(Boolean);

/* tabs */
$$("#tabs button[data-tab]").forEach(b => b.onclick = () => {
  $$("#tabs button[data-tab]").forEach(x => x.classList.toggle("active", x === b));
  $$("section[id^=tab-]").forEach(s => {
    const show = s.id === "tab-" + b.dataset.tab;
    s.classList.toggle("hidden", !show);
    if (show) void s.offsetWidth;
  });
  ({ library: loadLibrary, crawl: loadDataset, train: loadTrain, settings: loadSettings, chat: loadChat })[b.dataset.tab]?.();
  window.lumiTab?.(b.dataset.tab);
});

/* refs helpers */
function wireDrop(dropSel, inputSel, bagKey, refsSel) {
  const drop = $(dropSel), input = $(inputSel);
  if (!drop || !input) return;
  drop.onclick = () => input.click();
  input.onchange = e => addRefs(bagKey, e.target.files, refsSel);
  ["dragenter", "dragover"].forEach(ev => drop.addEventListener(ev, e => { e.preventDefault(); drop.classList.add("over"); }));
  ["dragleave", "drop"].forEach(ev => drop.addEventListener(ev, e => { e.preventDefault(); drop.classList.remove("over"); }));
  drop.addEventListener("drop", e => addRefs(bagKey, e.dataTransfer.files, refsSel));
}
function addRefs(bagKey, list, refsSel) {
  const bag = bags[bagKey];
  for (const f of list) {
    if (bag.length >= MAX_REFS) { alert("Maximum " + MAX_REFS + " references"); break; }
    if (!/^(image|video)\//.test(f.type)) continue;
    bag.push({ file: f, kind: f.type.startsWith("video") ? "video" : "auto", url: URL.createObjectURL(f) });
  }
  renderRefs(bagKey, refsSel);
}
function renderRefs(bagKey, refsSel) {
  const bag = bags[bagKey];
  const el = $(refsSel);
  el.innerHTML = bag.map((r, i) => `<div class="ref">${r.kind === "video" ? `<video src="${r.url}" muted loop autoplay></video>` : `<img src="${r.url}">`}
    <span class="k" data-i="${i}" data-bag="${bagKey}" data-refs="${refsSel}">${r.kind === "auto" ? "image/auto" : r.kind}</span>
    <button class="x" data-i="${i}" data-bag="${bagKey}" data-refs="${refsSel}">×</button></div>`).join("")
    + (bag.length ? `<div class="muted">${bag.length}/${MAX_REFS}</div>` : "");
  $$("#" + el.id + " .x").forEach(b => b.onclick = () => { bags[b.dataset.bag].splice(+b.dataset.i, 1); renderRefs(b.dataset.bag, "#" + el.id); });
  $$("#" + el.id + " .k").forEach(b => b.onclick = () => { const r = bags[b.dataset.bag][+b.dataset.i]; if (r.kind === "video") return;
    r.kind = { auto: "image", image: "drawing", drawing: "auto" }[r.kind]; renderRefs(b.dataset.bag, "#" + el.id); });
}
wireDrop("#drop", "#files", "anime", "#refs");
wireDrop("#imgDrop", "#imgFiles", "image", "#imgRefs");
wireDrop("#vidDrop", "#vidFiles", "video", "#vidRefs");

/* jobs */
function jobHtml(j) {
  const cls = j.status === "error" ? "err" : "muted";
  return `<div class="job"><div class="t"><span>${esc(j.title)}</span><span>${j.status}</span></div>
   <div class="bar"><i style="width:${j.status === "done" ? 100 : j.percent}%"></i></div>
   <div class="muted">${esc(j.stage)} ${j.total ? `- ${j.percent}% (${Math.round(j.done)}/${Math.round(j.total)})` : ""}
   ${j.status === "running" ? `- ETA ${fmtTime(j.eta_seconds)}` : ""} ${j.elapsed_seconds ? `- elapsed ${fmtTime(j.elapsed_seconds)}` : ""}</div>
   ${j.error ? `<div class="${cls}">${esc(j.error)}</div>` : ""}
   ${["running", "queued"].includes(j.status) ? `<button onclick="cancelJob('${j.id}')">Cancel</button>` : ""}</div>`;
}
window.cancelJob = id => jsonPost(`/api/jobs/${id}/cancel`, {});
async function watch(job, target, onDone) {
  const el = $(target);
  while (true) {
    try { job = await api(`/api/jobs/${job.id}`); } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
    el.innerHTML = jobHtml(job);
    if (!["running", "queued"].includes(job.status)) { onDone && onDone(job); return job; }
    await new Promise(r => setTimeout(r, 1000));
  }
}

function mediaTag(url) {
  if (/\.(mp4|webm)$/i.test(url)) return `<video src="${fileUrl(url)}" controls loop autoplay muted playsinline></video>`;
  if (/\.(wav|mp3|ogg|flac)$/i.test(url)) return `<audio src="${fileUrl(url)}" controls></audio>`;
  return `<img src="${fileUrl(url)}" loading="lazy">`;
}
function cardHtml(i) {
  const m = i.meta || {};
  return `<div class="card">${mediaTag(i.url)}<div class="m">${esc(i.prompt)}<br>seed ${m.seed ?? "?"} - ${esc(m.model || m.kind || "")}
    ${m.lora ? " - LoRA " + esc(m.lora) : ""} - <a href="${fileUrl(i.url)}" download>file</a> - <a href="${fileUrl(i.url)}.json" target="_blank">sidecar</a></div></div>`;
}
function showResults(paths, target) {
  loadLibrary().then(items => {
    const want = new Set(paths.map(p => p.split(/[\\/]/).pop()));
    $(target).innerHTML = items.filter(i => want.has(i.url.split("/").pop())).map(cardHtml).join("");
  });
}

async function genMultipart(bagKey, endpoint, params, jobEl, resultsEl, btn) {
  const bag = bags[bagKey];
  const kinds = {}; bag.forEach(r => { if (r.kind === "image" || r.kind === "drawing") kinds[r.file.name.replace(/[^A-Za-z0-9._-]/g, "_")] = r.kind; });
  params.kinds = kinds;
  const fd = new FormData(); fd.append("params", JSON.stringify(params));
  bag.forEach(r => fd.append("files", r.file, r.file.name));
  if (btn) btn.disabled = true;
  try {
    const job = await api(endpoint, { method: "POST", body: fd });
    await watch(job, jobEl, j => showResults(j.result?.outputs || [], resultsEl));
  } catch (e) { $(jobEl).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  if (btn) btn.disabled = false;
}

/* anime */
$("#go").onclick = () => {
  const prompt = $("#prompt").value.trim();
  if (!prompt && !bags.anime.length) return alert("Type a description and/or add references");
  genMultipart("anime", "/api/generate/image", {
    prompt, negative: $("#negative").value, seed: num("#seed"), steps: num("#steps"), guidance: num("#guidance"),
    ref_strength: num("#refStrength"), count: num("#count"), sketch_strength: num("#sketchStrength"),
    tab: "anime", model: window.lumiSelected?.("anime"),
  }, "#createJob", "#results", $("#go"));
};

/* image (general — same endpoint for now; model switch via settings.general when wired) */
$("#imgGo").onclick = () => {
  const prompt = $("#imgPrompt").value.trim();
  if (!prompt && !bags.image.length) return alert("Prompt and/or references required");
  genMultipart("image", "/api/generate/image", {
    prompt, negative: $("#imgNeg").value, seed: num("#imgSeed"), steps: num("#imgSteps"), count: num("#imgCount"),
    pipeline: "general", tab: "image", model: window.lumiSelected?.("image"),
  }, "#imgJob", "#imgResults", $("#imgGo"));
};

/* video */
$("#vidGo").onclick = () => {
  const prompt = $("#vidPrompt").value.trim();
  if (!prompt && !bags.video.length) return alert("Prompt and/or references required");
  genMultipart("video", "/api/generate/video", {
    prompt, negative: $("#vidNeg").value, seed: num("#vidSeed"), frames: num("#frames"), fps: num("#fps"),
    motion_strength: num("#motion"),
  }, "#vidJob", "#vidResults", $("#vidGo"));
};

/* audio: see lumi.js */

/* chat */
async function loadChat() {
  try {
    const hist = await api("/api/chat/history?limit=50");
    $("#chatLog").innerHTML = hist.map(m => `<div class="msg ${esc(m.role)}"><b>${esc(m.role)}</b>\n${esc(m.content)}</div>`).join("")
      || `<div class="muted">No messages yet. Download the chat model under Models → Downloads first.</div>`;
    $("#chatLog").scrollTop = $("#chatLog").scrollHeight;
  } catch (e) { $("#chatLog").innerHTML = `<div class="muted">${esc(e.message)}</div>`; }
}
$("#chatGo").onclick = async () => {
  const prompt = $("#chatInput").value.trim();
  if (!prompt) return;
  $("#chatLog").innerHTML += `<div class="msg user"><b>user</b>\n${esc(prompt)}</div>`;
  $("#chatInput").value = "";
  $("#chatGo").disabled = true;
  try {
    const job = await jsonPost("/api/chat", { prompt, use_rag: $("#chatRag").checked, model: window.lumiSelected?.("chat"), lumi_connect: window.lumiConnectChatEnabled?.() === true });
    const done = await watch(job, "#chatJob");
    if (done?.status === "error") window.lumiConnectChatError?.(done.error);
    window.lumiConnectChatResult?.(done?.result);
    const text = done?.result?.text || "";
    if (text) $("#chatLog").innerHTML += `<div class="msg assistant"><b>${esc(done?.result?.provider_label || done?.result?.model || "assistant")}</b>\n${esc(text)}</div>`;
    $("#chatLog").scrollTop = $("#chatLog").scrollHeight;
    const src = done?.result?.sources || [];
    $("#chatSources").innerHTML = src.length
      ? src.map(s => `<div class="card"><div class="m">score ${s.score?.toFixed?.(3) ?? s.score}<br>${esc(s.text)}</div></div>`).join("")
      : `<div class="muted">No RAG hits (crawl some sites first).</div>`;
  } catch (e) { window.lumiConnectChatError?.(e.message); $("#chatJob").innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  $("#chatGo").disabled = false;
};

/* library */
async function loadLibrary() {
  const items = await api("/api/library");
  $("#library").innerHTML = items.map(cardHtml).join("") || `<div class="muted">Nothing yet.</div>`;
  const jobs = await api("/api/jobs");
  $("#jobList").innerHTML = jobs.map(jobHtml).join("");
  return items;
}

/* crawl / hunt */
async function loadDataset() {
  await ensureSettings();
  if ($("#huntUrl") && !$("#huntUrl").dataset.ready) {
    $("#huntUrl").value = (settings.crawl_seed_urls || [])[0] || "";
    $("#huntScope").value = settings.hunt_scope || "same-origin";
    $("#huntDepth").value = settings.hunt_max_depth || 5;
    $("#huntPages").value = settings.hunt_max_pages || 200;
    $("#huntConc").value = settings.hunt_concurrency || 4;
    $("#huntRate").value = settings.crawl_rate_per_host || 1;
    $("#huntUrl").dataset.ready = "1";
  }
  if ($("#crawlQueries") && !$("#crawlQueries").value) {
    $("#crawlQueries").value = (settings.crawl_queries || []).join("\n");
    $("#crawlMax").value = settings.crawl_max_images || 500;
    $("#srcWiki").checked = (settings.crawl_sources || []).includes("wikimedia");
    $("#srcDan").checked = (settings.crawl_sources || []).includes("danbooru");
  }
  const d = await api("/api/dataset?limit=120&q=" + encodeURIComponent($("#dsSearch").value || ""));
  system = await api("/api/system");
  $("#dsStats").innerHTML = `${d.total} images — top tags: ${(system.dataset.top_tags || []).slice(0, 12).map(t => esc(t[0])).join(", ")}`;
  $("#dsGrid").innerHTML = d.items.map(r => `<div class="card ${r.use_for_training ? "train" : ""}" data-id="${r.id}" data-use="${r.use_for_training}"
    title="${esc((r.tags||[]).slice(0,20).join(", "))}"><img src="${fileUrl(r.url)}" loading="lazy"></div>`).join("");
  $$("#dsGrid .card").forEach(c => c.onclick = async () => {
    const use = c.dataset.use !== "1";
    await jsonPost(`/api/dataset/${c.dataset.id}/training`, { use });
    c.dataset.use = use ? "1" : "0"; c.classList.toggle("train", use);
  });
}
$("#dsSearch") && ($("#dsSearch").onchange = loadDataset);

$("#huntGo").onclick = async () => {
  const url = $("#huntUrl").value.trim();
  if (!url) return alert("Enter a seed URL");
  await jsonPost("/api/settings", {
    crawl_seed_urls: [url], hunt_scope: $("#huntScope").value,
    hunt_max_depth: num("#huntDepth"), hunt_max_pages: num("#huntPages"),
    hunt_concurrency: num("#huntConc"), crawl_rate_per_host: num("#huntRate"),
    hunt_playwright: $("#huntPw").checked,
  }, "PUT");
  settings = null;
  const job = await jsonPost("/api/crawl", {
    engine: "hunt", url, scope: $("#huntScope").value, max_depth: num("#huntDepth"),
    max_pages: num("#huntPages"), concurrency: num("#huntConc"), rate: num("#huntRate"),
    resume: $("#huntResume").checked, playwright: $("#huntPw").checked, train: $("#huntTrain").checked,
  });
  watch(job, "#crawlJob", loadDataset);
};
$("#crawlGo").onclick = async () => {
  const sources = []; if ($("#srcWiki").checked) sources.push("wikimedia"); if ($("#srcDan").checked) sources.push("danbooru");
  await jsonPost("/api/settings", { crawl_sources: sources, crawl_queries: lines("#crawlQueries"), crawl_max_images: num("#crawlMax") }, "PUT");
  settings = null;
  watch(await jsonPost("/api/crawl", { engine: "legacy" }), "#crawlJob", loadDataset);
};
$("#retagGo").onclick = async () => watch(await jsonPost("/api/dataset/retag", {}), "#crawlJob", loadDataset);

/* train */
async function loadTrain() {
  await ensureSettings(); system = await api("/api/system");
  ["Steps:train_steps", "Rank:train_rank", "Lr:train_lr", "Res:train_resolution"].forEach(x => {
    const [k, s] = x.split(":"); if (!$("#tr" + k).value) $("#tr" + k).value = settings[s];
  });
  $("#trInfo").textContent = `${system.dataset.training} images marked for training — GPU: ${system.hardware.gpu_name} (${system.hardware.vram_gb} GB)`;
  $("#loraList").innerHTML = system.loras.map(l => `<li>${esc(l)}</li>`).join("") || "<li class='muted'>none yet</li>";
}
$("#trDrop").onclick = () => $("#trFiles").click();
["dragenter", "dragover"].forEach(ev => $("#trDrop").addEventListener(ev, e => { e.preventDefault(); $("#trDrop").classList.add("over"); }));
["dragleave", "drop"].forEach(ev => $("#trDrop").addEventListener(ev, e => { e.preventDefault(); $("#trDrop").classList.remove("over"); }));
$("#trDrop").addEventListener("drop", e => uploadTraining(e.dataTransfer.files));
$("#trFiles").onchange = e => uploadTraining(e.target.files);
async function uploadTraining(list) {
  const fd = new FormData(); [...list].slice(0, MAX_REFS).forEach(f => fd.append("files", f, f.name));
  $("#trUpMsg").textContent = "uploading…";
  try {
    const r = await api("/api/dataset/upload", { method: "POST", body: fd });
    $("#trUpMsg").textContent = `added ${r.added} item(s)` + (r.tagged ? " (auto-tagged)" : "");
    loadTrain();
  } catch (e) { $("#trUpMsg").textContent = "Error: " + e.message; }
}
$("#trainGo").onclick = async () => {
  const job = await jsonPost("/api/train", { name: $("#trName").value, trigger: $("#trTrigger").value, steps: num("#trSteps"),
    rank: num("#trRank"), lr: num("#trLr"), resolution: num("#trRes") });
  watch(job, "#trainJob", loadTrain);
};

/* settings */
async function ensureSettings() { if (!settings || !settings.crawl_queries) settings = await api("/api/settings"); return settings; }
async function loadSettings() {
  settings = await api("/api/settings"); system = await api("/api/system");
  $("#hwInfo").textContent = JSON.stringify(system.hardware, null, 2) + "\ndata: " + system.data_dir;
  $("#modelList").innerHTML = system.models.map(m => `<div class="model"><span>${esc(m.label)}<br><span class="muted">${esc(m.repo)} — ${esc(m.license)} — ${esc(m.needed_for||"")}</span></span>
    <span class="${m.downloaded ? "ok" : "no"}">${m.downloaded ? "ready" : `<button onclick="dl('${m.key}')">Download</button>`}</span></div>`).join("");
  setCompute(settings.compute_backend);
  $("#cloudProvider").value = settings.cloud_provider; $("#cloudEndpoint").value = settings.cloud_endpoint; $("#cloudKey").value = settings.cloud_api_key;
  $("#sImage").value = settings.image_model; $("#sGeneral").value = settings.general_image_model || "";
  $("#sVideo").value = settings.video_base_model; $("#sLora").value = settings.active_lora;
  $("#sLoraScale").value = settings.lora_scale; $("#sLan").checked = settings.lan_access; $("#sToken").textContent = settings.access_token;
}
function setCompute(v) { $$("#computeSeg button").forEach(b => b.classList.toggle("active", b.dataset.v === v)); $("#cloudBox").classList.toggle("hidden", v !== "cloud"); }
$$("#computeSeg button").forEach(b => b.onclick = () => setCompute(b.dataset.v));
window.dl = async key => watch(await jsonPost("/api/models/download", { keys: [key] }), "#dlJob", loadSettings);
$("#dlAll").onclick = async () => { const missing = system.models.filter(m => !m.downloaded).map(m => m.key);
  if (missing.length) watch(await jsonPost("/api/models/download", { keys: missing }), "#dlJob", loadSettings); };
$("#saveSettings").onclick = async () => {
  try {
    settings = await jsonPost("/api/settings", {
      compute_backend: $("#computeSeg .active")?.dataset.v || "local",
      cloud_provider: $("#cloudProvider").value, cloud_endpoint: $("#cloudEndpoint").value.trim(), cloud_api_key: $("#cloudKey").value,
      image_model: $("#sImage").value.trim(), general_image_model: $("#sGeneral").value.trim(),
      video_base_model: $("#sVideo").value.trim(), active_lora: $("#sLora").value.trim(),
      lora_scale: Number($("#sLoraScale").value), lan_access: $("#sLan").checked,
    }, "PUT");
    $("#saveMsg").textContent = "Saved."; refreshBadge();
  } catch (e) { $("#saveMsg").textContent = "Error: " + e.message; }
};

function showConnect(msg) {
  $("#connect").classList.remove("hidden"); $$("section[id^=tab-]").forEach(s => s.classList.add("hidden"));
  $("#srvUrl").value = SERVER; $("#srvToken").value = TOKEN; $("#srvMsg").textContent = msg || "";
}
$("#srvSave").onclick = async () => {
  SERVER = $("#srvUrl").value.trim().replace(/\/$/, ""); TOKEN = $("#srvToken").value.trim();
  localStorage.setItem("lumi.server", SERVER); localStorage.setItem("lumi.token", TOKEN);
  try { await api("/api/system"); location.reload(); } catch (e) { $("#srvMsg").textContent = "Could not connect: " + e.message; }
};
$("#changeServer").onclick = () => showConnect();

async function refreshBadge() {
  system = await api("/api/system"); const h = system.hardware;
  $("#hwbadge").textContent = (system.compute_backend === "cloud" ? "☁ cloud + " : "") + (h.device === "cpu" ? "CPU (slow)" : `${h.gpu_name} ${h.vram_gb ? h.vram_gb + "GB" : ""}`);
  $("#hwbadge").title = h.warning || "";
}
(async function init() {
  if (!SERVER) return showConnect();
  try { await refreshBadge(); } catch (e) { return showConnect(e.message); }
  const img = (system.models || []).find(m => m.key === "image");
  if (img && !img.downloaded && system.compute_backend !== "cloud") {
    window.lumiNotice?.("Welcome to LumiAI. Download the models you need under Models → Downloads (with progress and ETA).", "models");
  }
  if (location.protocol.startsWith("http") && "serviceWorker" in navigator) navigator.serviceWorker.register("/sw.js").catch(() => {});
})();
