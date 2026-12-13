/* LumiAI 0.4.0: per-tab model switchers, Audio (LumiAudio), Models, Compare, Data & Cloud.
   Uses helpers from app.js ($, $$, api, jsonPost, esc, watch, fileUrl, num, showResults, fmtTime). */
"use strict";
const SEL = {};
const nc = o => o.non_commercial ? ` <span class="nc" title="${esc(o.license || "")}">NON-COMMERCIAL</span>` : "";
const lumiFile = (rel) => fileUrl("/files/lumi/" + rel);
const fmtDate = s => s ? String(s).replace("T", " ").slice(0, 16) : "";
const round = (x, n = 3) => x == null ? "—" : Number(x).toFixed(n);

/* ------------------------------------------------ per-tab model switcher */
async function loadSwitcher(tab) {
  const el = document.querySelector(`.switcher[data-sw="${tab}"]`);
  if (!el) return;
  try {
    const d = await api(`/api/lumi/switcher/${tab}`);
    SEL[tab] = d.selected;
    el.innerHTML = `<label>Model <select>${d.options.map(o => `<option value="${esc(o.id)}" ${o.id === d.selected ? "selected" : ""}>
      ${esc(o.label)}${o.installed ? "" : " (not downloaded)"}${o.non_commercial ? " [non-commercial]" : ""}</option>`).join("")}</select></label>
      <div class="muted lic"></div>`;
    const sel = el.querySelector("select");
    const info = () => { const o = d.options.find(x => x.id === sel.value) || {};
      el.querySelector(".lic").innerHTML = `Licence: ${esc(o.license || "?")}${nc(o)}${o.installed ? "" : " — download it in Models → Downloads first"}`;
      if (tab === "music" || tab === "sfx") $("#audLicense").innerHTML = el.querySelector(".lic").innerHTML; };
    info();
    sel.onchange = async () => { SEL[tab] = sel.value; info(); await jsonPost(`/api/lumi/switcher/${tab}`, { model: sel.value }, "PUT"); };
  } catch (e) { el.innerHTML = `<div class="muted">model list unavailable: ${esc(e.message)}</div>`; }
}
window.lumiSelected = tab => SEL[tab];

/* ------------------------------------------------ audio */
let audKind = "music", audRefFile = null;
const KEYS = ["C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"];
$("#audKey").innerHTML = `<option value="">any</option>` + KEYS.flatMap(k => [`<option>${k} major</option>`, `<option>${k} minor</option>`]).join("");
$$("#audioKind button").forEach(b => b.onclick = () => {
  audKind = b.dataset.k; $$("#audioKind button").forEach(x => x.classList.toggle("active", x === b));
  $("#swMusic").classList.toggle("hidden", audKind === "sfx"); $("#swSfx").classList.toggle("hidden", audKind !== "sfx");
  loadSwitcher(audKind === "sfx" ? "sfx" : "music");
});
$("#audRefDrop").onclick = () => $("#audRef").click();
$("#audRef").onchange = e => { audRefFile = e.target.files[0] || null; $("#audRefName").innerHTML = audRefFile ? `reference: ${esc(audRefFile.name)} <button id="audRefX">remove</button>` : "";
  if (audRefFile) $("#audRefX").onclick = () => { audRefFile = null; $("#audRef").value = ""; $("#audRefName").textContent = ""; }; };
["dragenter", "dragover"].forEach(ev => $("#audRefDrop").addEventListener(ev, e => { e.preventDefault(); $("#audRefDrop").classList.add("over"); }));
["dragleave", "drop"].forEach(ev => $("#audRefDrop").addEventListener(ev, e => { e.preventDefault(); $("#audRefDrop").classList.remove("over"); }));
$("#audRefDrop").addEventListener("drop", e => { if (e.dataTransfer.files[0]) { audRefFile = e.dataTransfer.files[0]; $("#audRefName").textContent = "reference: " + audRefFile.name; } });
$("#audGo").onclick = async () => {
  const prompt = $("#audPrompt").value.trim();
  if (!prompt) return alert("Describe the sound or track");
  const tab = audKind === "sfx" ? "sfx" : "music";
  const params = { prompt, kind: audKind, bpm: num("#audBpm"), key: $("#audKey").value || undefined, duration: num("#audDur"),
    seed: num("#audSeed"), stems: $("#audStems").checked, bpm_lock: $("#audLock").checked,
    formats: $("#audMp3").checked ? ["wav", "mp3"] : ["wav"], model: SEL[tab] };
  const fd = new FormData(); fd.append("params", JSON.stringify(params));
  if (audRefFile) fd.append("reference", audRefFile, audRefFile.name);
  $("#audGo").disabled = true;
  try {
    const job = await api("/api/lumi/audio", { method: "POST", body: fd });
    await watch(job, "#audJob", j => showResults(j.result?.outputs || [], "#audResults"));
  } catch (e) { $("#audJob").innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  $("#audGo").disabled = false;
};

/* ------------------------------------------------ Models tab */
let MD = null;
function metricsLine(v) {
  const m = v.metrics || {}, out = [];
  if (m.final_loss != null) out.push("loss " + round(m.final_loss));
  if (m.eval_perplexity != null) out.push("eval ppl " + round(m.eval_perplexity, 2));
  if (m.optimizer) out.push(m.optimizer);
  if (v.parent) out.push("continued from " + esc(v.parent));
  return out.join(" · ");
}
function famCard(f) {
  const bases = Object.values(f.bases);
  const p = f.plan || {};
  const ds = f.dataset || {};
  const dsLine = f.name === "LumiAudio" ? `${ds.clips || 0} clips (${Math.round((ds.seconds || 0) / 60)} min), ${ds.training || 0} marked for training`
    : f.name === "LumiImageGen" ? `${ds.images || 0} images, ${ds.training || 0} marked for training`
    : `${ds.docs || 0} docs (${Math.round((ds.chars || 0) / 1000)}k chars), ${ds.heldout || 0} held out for eval, ${ds.rag_chunks || 0} RAG chunks`;
  const vers = f.versions.map(v => `<tr><td><label class="chk"><input type="radio" name="act-${f.name}" value="${esc(v.name)}" ${v.name === f.active ? "checked" : ""}> <b>${esc(v.name)}</b></label></td>
     <td>${fmtDate(v.created)}</td><td>${esc(v.base)}</td><td>${esc(v.method)}</td><td>${v.dataset?.items ?? "?"}</td>
     <td class="muted">${metricsLine(v)}${v.imported_from ? " · imported" : ""}</td><td>${v.non_commercial ? '<span class="nc">NC</span>' : ""}</td>
     <td><button class="mini" data-del="${esc(v.name)}">delete</button></td></tr>`).join("");
  return `<div class="fam" data-fam="${f.name}">
   <div class="famhead"><h3>${f.name}</h3><span class="muted">${esc(f.summary)}</span></div>
   <div class="muted">Data: ${dsLine}</div>
   <table class="vt"><tr><th>active</th><th>date</th><th>base</th><th>method</th><th>items</th><th>metrics</th><th></th><th></th></tr>
     <tr><td><label class="chk"><input type="radio" name="act-${f.name}" value="" ${!f.active ? "checked" : ""}> base model</label></td><td colspan="7"></td></tr>${vers}</table>
   <details><summary>Train ${esc(f.next_version)}</summary>
    <div class="row">
     <label>Base <select class="tBase">${bases.map(b => `<option value="${b.key}" ${b.key === f.default_base ? "selected" : ""} ${b.trainable ? "" : "disabled"}>${esc(b.label)}${b.trainable ? "" : " (inference only)"}${b.non_commercial ? " [NC]" : ""}</option>`).join("")}</select></label>
     <label>Where <select class="tWhere"><option value="auto">auto</option><option value="local">this PC</option><option value="cloud">free cloud (Colab/Kaggle)</option></select></label>
     <label>Continue from <select class="tCont"><option value="latest">latest version (incremental)</option><option value="fresh">fresh</option>
       ${f.versions.map(v => `<option value="${esc(v.name)}">${esc(v.name)}</option>`).join("")}</select></label>
    </div>
    <div class="row">
     <label>Steps <input class="tSteps" type="number" placeholder="${p.config?.steps ?? ""}"></label>
     <label>Rank <input class="tRank" type="number" placeholder="${p.config?.rank ?? ""}"></label>
     ${f.name === "LumiImageGen" ? `<label>Resolution <input class="tRes" type="number" placeholder="${p.config?.resolution ?? ""}"></label>
       <label>Method <select class="tMethod"><option value="lora">LoRA</option><option value="full">full UNet (24 GB+, cloud)</option></select></label>
       <label>Optimizer <select class="tOpt"><option value="auto">AdamW8bit</option><option value="prodigy">Prodigy</option></select></label>` : ""}
     ${f.name === "LumiChat" ? `<label>Quant <select class="tQuant"><option>Q4_K_M</option><option>Q5_K_M</option><option>Q8_0</option></select></label>` : ""}
    </div>
    <button class="tPlan">Estimate</button> <button class="primary tGo">Train</button>
    <div class="tOut muted"></div>
   </details>
   <div class="muted">Licences: ${bases.map(b => `${esc(b.label)}: ${esc(b.license)}${b.non_commercial ? ' <span class="nc">NON-COMMERCIAL</span>' : ""}`).join(" · ")}</div>
  </div>`;
}
function trainBody(card, fam) {
  const v = sel => card.querySelector(sel)?.value;
  const n = sel => { const x = v(sel); return x === "" || x == null ? undefined : Number(x); };
  return { family: fam, base: v(".tBase"), where: v(".tWhere"), continue_from: v(".tCont"), steps: n(".tSteps"), rank: n(".tRank"),
    resolution: n(".tRes"), method: v(".tMethod"), optimizer: v(".tOpt"), quant: v(".tQuant") };
}
function planHtml(p) {
  return `<div class="plan"><b>${p.where === "local" ? "Runs on this PC" : p.where === "cloud" ? "Recommended: free cloud GPU" : "Not trainable"}</b> — ${esc(p.reason)}<br>
   ${p.est_total_seconds ? `Estimated time: ~${fmtTime(p.est_total_seconds)} (${p.est_seconds_per_step}s/step, rough estimate from the RTX 4050 6 GB timings)<br>` : ""}
   VRAM: need ~${p.need_gb ?? "?"} GB, this PC has ${p.vram_gb || 0} GB<br>Recipe: ${esc(p.recipe || "")}
   ${(p.notes || []).map(x => `<br>• ${esc(x)}`).join("")}${p.non_commercial ? `<br><span class="nc">Base licence is NON-COMMERCIAL: ${esc(p.license)}</span>` : ""}</div>`;
}
async function loadModels() {
  try { MD = await api("/api/lumi/models"); } catch (e) { $("#mdFamilies").innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
  const h = MD.hardware;
  $("#mdHw").textContent = `This PC: ${h.gpu_name || "CPU"} ${h.vram_gb ? h.vram_gb + " GB VRAM" : ""}. Jobs bigger than this GPU are packaged for the free Colab/Kaggle notebooks.`;
  $("#mdFamilies").innerHTML = MD.families.map(famCard).join("");
  $$("#mdFamilies .fam").forEach(card => {
    const fam = card.dataset.fam;
    card.querySelectorAll(`input[name="act-${fam}"]`).forEach(r => r.onchange = () => jsonPost(`/api/lumi/models/${fam}/active`, { name: r.value }).then(() => ["chat", "image", "anime", "music", "sfx"].forEach(loadSwitcher)));
    card.querySelectorAll("[data-del]").forEach(b => b.onclick = async () => { if (!confirm(`Delete ${b.dataset.del}? Its files are removed from this PC.`)) return;
      await api(`/api/lumi/models/version/${encodeURIComponent(b.dataset.del)}`, { method: "DELETE" }); loadModels(); });
    card.querySelector(".tPlan").onclick = async () => {
      const b = trainBody(card, fam);
      try { card.querySelector(".tOut").innerHTML = planHtml(await jsonPost("/api/lumi/plan", { family: fam, base: b.base, where: b.where,
        config: Object.fromEntries(Object.entries(b).filter(([k, x]) => x !== undefined && !["family", "base", "where", "continue_from"].includes(k))) })); }
      catch (e) { card.querySelector(".tOut").innerHTML = `<span class="err">${esc(e.message)}</span>`; }
    };
    card.querySelector(".tGo").onclick = async () => {
      const out = card.querySelector(".tOut");
      try {
        const r = await jsonPost("/api/lumi/train", trainBody(card, fam));
        if (r.where === "cloud") {
          out.innerHTML = planHtml(r.plan) + `<div class="plan"><b>Cloud job packaged.</b> <a href="${fileUrl(r.download_url)}" download>Download job zip</a>,
            open <code>${esc(r.notebook)}</code> on Colab or Kaggle, run all cells, then import the result zip here.<br>${esc(r.next)}</div>`;
        } else {
          out.innerHTML = planHtml(r.plan) + (r.continues ? `<div class="muted">Continuing from ${esc(r.continues)}</div>` : "");
          watch(r.job, "#mdTrainJob", loadModels);
        }
      } catch (e) { out.innerHTML = `<span class="err">${esc(e.message)}</span>`; }
    };
  });
  $("#mdRuns").innerHTML = MD.runs.slice(0, 12).map(r => `<div class="job"><div class="t"><span>${esc(r.family)} on ${esc(r.base)} (${esc(r.id)})</span><span>${esc(r.status)}</span></div>
    <div class="bar"><i style="width:${r.percent}%"></i></div><div class="muted">step ${r.step}/${r.total_steps}${r.result ? " → " + esc(r.result) : ""}
    ${r.error ? `<span class="err">${esc(r.error)}</span>` : ""}</div>${r.resumable ? `<button data-resume="${esc(r.id)}">Resume</button>` : ""}</div>`).join("") || `<div class="muted">No runs yet.</div>`;
  $$("[data-resume]").forEach(b => b.onclick = async () => { try { const r = await jsonPost(`/api/lumi/runs/${b.dataset.resume}/resume`, {}); watch(r.job, "#mdTrainJob", loadModels); } catch (e) { alert(e.message); } });
  const c = MD.config;
  $("#mdPersona").value = c.persona || "";
  $("#mdLangs").value = (c.text_languages || []).join(", ");
  $("#mdMinSide").value = c.min_image_side; $("#mdAesth").value = c.aesthetic_min;
  $("#mdCrawlTrain").checked = !!c.train_on_crawl;
  $("#mdAuto").innerHTML = Object.keys(c.auto_compare || {}).map(k => `<label class="chk"><input type="checkbox" data-auto="${k}" ${c.auto_compare[k] ? "checked" : ""}> Auto eval + Compare after each ${k} run</label>`).join("");
  const loras = MD.families.find(f => f.name === "LumiImageGen").versions.filter(v => v.method === "lora");
  $("#mdMerge").innerHTML = loras.map(v => `<div class="row"><label class="chk"><input type="checkbox" data-merge="${esc(v.name)}"> ${esc(v.name)} (${esc(v.base)})</label>
     <label>weight <input type="number" step="0.05" value="1" data-w="${esc(v.name)}"></label></div>`).join("") || `<div class="muted">Train a LumiImageGen LoRA first.</div>`;
  $("#mdDownloads").innerHTML = MD.downloads.map(d => `<div class="model"><span>${esc(d.label)}${d.non_commercial ? ' <span class="nc">NC</span>' : ""}<br><span class="muted">${esc(d.repo)} · ${esc(d.license)}${d.gated ? " · gated: accept the licence on Hugging Face and log in first" : ""}</span></span>
    <span class="${d.downloaded ? "ok" : "no"}">${d.downloaded ? "ready" : `<button data-dl="${esc(d.repo)}">Download</button>`}</span></div>`).join("");
  $$("[data-dl]").forEach(b => b.onclick = async () => { try { watch(await jsonPost("/api/lumi/download", { repos: [b.dataset.dl] }), "#mdDlJob", loadModels); } catch (e) { alert(e.message); } });
  const rj = MD.rejected || {};
  if (Object.keys(rj).length) $("#mdUpMsg").textContent = "Filtered out so far: " + Object.entries(rj).map(([k, v]) => `${v} ${k}`).join(", ");
  loadHistory();
}
$("#mdSaveCfg").onclick = async () => {
  const auto = {}; $$("[data-auto]").forEach(x => auto[x.dataset.auto] = x.checked);
  try {
    await jsonPost("/api/lumi/config", { persona: $("#mdPersona").value, text_languages: $("#mdLangs").value.split(",").map(s => s.trim()).filter(Boolean),
      min_image_side: Number($("#mdMinSide").value || 384), aesthetic_min: Number($("#mdAesth").value || 0), train_on_crawl: $("#mdCrawlTrain").checked, auto_compare: auto }, "PUT");
    $("#mdCfgMsg").textContent = "saved";
  } catch (e) { $("#mdCfgMsg").textContent = e.message; }
};
$("#mdDrop").onclick = () => $("#mdFiles").click();
["dragenter", "dragover"].forEach(ev => $("#mdDrop").addEventListener(ev, e => { e.preventDefault(); $("#mdDrop").classList.add("over"); }));
["dragleave", "drop"].forEach(ev => $("#mdDrop").addEventListener(ev, e => { e.preventDefault(); $("#mdDrop").classList.remove("over"); }));
$("#mdDrop").addEventListener("drop", e => uploadLumi(e.dataTransfer.files));
$("#mdFiles").onchange = e => uploadLumi(e.target.files);
async function uploadLumi(list) {
  const fd = new FormData(); [...list].forEach(f => fd.append("files", f, f.name));
  $("#mdUpMsg").textContent = `uploading ${list.length} file(s) — audio is sliced + captioned, this can take a while…`;
  try { const r = await api("/api/lumi/datasets/upload", { method: "POST", body: fd });
    $("#mdUpMsg").textContent = `added: ${r.LumiImageGen} images, ${r.LumiAudio} audio clips, ${r.LumiChat} text docs` + (r.skipped.length ? ` — skipped: ${r.skipped.join("; ")}` : "");
    loadModels(); } catch (e) { $("#mdUpMsg").textContent = "Error: " + e.message; }
}
$("#mdImport").onchange = async e => {
  const f = e.target.files[0]; if (!f) return;
  const fd = new FormData(); fd.append("file", f, f.name);
  $("#mdImportMsg").textContent = "importing…";
  try { const v = await api("/api/lumi/models/import", { method: "POST", body: fd }); $("#mdImportMsg").textContent = `imported as ${v.name}`; loadModels(); }
  catch (err) { $("#mdImportMsg").textContent = "Error: " + err.message; }
};
$("#mdMergeGo").onclick = async () => {
  const items = $$("[data-merge]").filter(x => x.checked).map(x => ({ lora: x.dataset.merge, weight: Number(document.querySelector(`[data-w="${x.dataset.merge}"]`).value || 1) }));
  try { watch(await jsonPost("/api/lumi/image/merge", { items }), "#mdMergeJob", loadModels); } catch (e) { $("#mdMergeJob").innerHTML = `<div class="err">${esc(e.message)}</div>`; }
};
async function loadHistory() {
  const fam = $("#mdHistFam").value;
  try {
    const h = await api(`/api/lumi/history/${fam}`);
    $("#mdHist").innerHTML = `<div class="muted">Metric: ${esc(h.metric)}${Object.keys(h.base_perplexity || {}).length ? " · base perplexity: " + Object.entries(h.base_perplexity).map(([k, v]) => `${esc(k)} ${round(v, 2)}`).join(", ") : ""}</div>
      <table class="vt"><tr><th>version</th><th>date</th><th>base</th><th>data</th><th>final loss</th><th>${fam === "LumiChat" ? "held-out ppl" : "mean compare score"}</th><th>compares</th></tr>
      ${h.versions.map(v => `<tr><td>${esc(v.name)}</td><td>${fmtDate(v.created)}</td><td>${esc(v.base)}</td>
        <td>${v.dataset_items ?? "?"} items${v.dataset_seconds ? `, ${Math.round(v.dataset_seconds / 60)} min` : ""}${v.dataset_chars ? `, ${Math.round(v.dataset_chars / 1000)}k chars` : ""}</td>
        <td>${round(v.final_loss)}</td><td>${fam === "LumiChat" ? round(v.heldout_perplexity ?? v.eval_perplexity, 2) : round(v.mean_compare_score)}</td><td>${v.compares.length}</td></tr>`).join("")}</table>
      <button id="mdEval">Run eval now</button><span id="mdEvalJob"></span>`;
    $("#mdEval").onclick = async () => { try { watch(await jsonPost(`/api/lumi/evaluate/${fam}`, {}), "#mdTrainJob", loadHistory); } catch (e) { alert(e.message); } };
  } catch (e) { $("#mdHist").innerHTML = `<div class="muted">${esc(e.message)}</div>`; }
}
$("#mdHistFam").onchange = loadHistory;

/* ------------------------------------------------ Compare */
async function loadCompare() {
  const tab = $("#cmpTab").value;
  try {
    const d = await api(`/api/lumi/switcher/${tab}`);
    $("#cmpModels").innerHTML = `<div class="muted">Pick 2–4 models</div>` + d.options.map(o => `<label class="chk"><input type="checkbox" value="${esc(o.id)}" ${o.installed ? "" : "disabled"}>
      ${esc(o.label)}${o.installed ? "" : " (not downloaded)"}${nc(o)}</label><br>`).join("");
  } catch (e) { $("#cmpModels").innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  const list = await api("/api/lumi/compare?limit=30").catch(() => []);
  $("#cmpList").innerHTML = list.map(c => `<div class="job"><div class="t"><span>${esc(c.tab)} · ${esc(c.prompt).slice(0, 80)}${c.suite ? " · auto eval" : ""}</span>
    <span>${fmtDate(c.created)}</span></div><button data-cmp="${esc(c.id)}">open</button></div>`).join("") || `<div class="muted">No comparisons yet.</div>`;
  $$("[data-cmp]").forEach(b => b.onclick = () => showCompare(list.find(c => c.id === b.dataset.cmp)));
}
function showCompare(c) {
  $("#cmpResult").innerHTML = `<div class="muted">seed ${c.seed} · ${esc(c.prompt)}</div><div class="gallery">${c.entries.map(e => {
    const m = e.metrics || {};
    const media = e.outputs.filter(o => !o.endsWith(".txt")).map(o => mediaTag("/files/lumi/compare/" + c.id + "/" + o)).join("");
    const score = m.clip_score != null ? `CLIP ${round(m.clip_score)}` : m.clap_score != null ? `CLAP ${round(m.clap_score)}` : m.perplexity != null ? `ppl ${round(m.perplexity, 2)}` : "";
    return `<div class="card">${media}${e.text ? `<pre>${esc(e.text)}</pre>` : ""}<div class="m"><b>${esc(e.label)}</b>${e.non_commercial ? ' <span class="nc">NC</span>' : ""}<br>${score}
      ${e.error ? `<span class="err">${esc(e.error)}</span>` : ""}</div></div>`; }).join("")}</div>`;
}
$("#cmpTab").onchange = loadCompare;
$("#cmpGo").onclick = async () => {
  const models = $$("#cmpModels input:checked").map(x => x.value);
  if (models.length < 2 || models.length > 4) return alert("Pick 2–4 models");
  const prompt = $("#cmpPrompt").value.trim(); if (!prompt) return alert("Prompt required");
  try {
    const job = await jsonPost("/api/lumi/compare", { tab: $("#cmpTab").value, models, prompt, seed: num("#cmpSeed"), params: { duration: num("#cmpDur") } });
    await watch(job, "#cmpJob", async j => { const list = await api("/api/lumi/compare?limit=30"); const rec = list.find(c => c.id === j.result?.id) || list[0]; if (rec) showCompare(rec); loadCompare(); });
  } catch (e) { $("#cmpJob").innerHTML = `<div class="err">${esc(e.message)}</div>`; }
};

/* ------------------------------------------------ Data & Cloud */
let CL = null, clSetup = "gcp";
async function loadCloud() {
  try { CL = await api("/api/cloud/providers"); } catch (e) { $("#clProviders").innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
  $("#clKeyring").innerHTML = CL.keyring ? `Secret storage: ${esc(CL.keyring_detail)} ✔` : `<span class="err">Secret storage unavailable: ${esc(CL.keyring_detail)} — connections can't be saved until it's fixed.</span>`;
  const cats = { storage: "Storage", database: "Databases", vector: "Vector stores", hub: "Hub" };
  $("#clProviders").innerHTML = Object.entries(cats).map(([k, label]) => `<div class="muted">${label}</div>` +
    CL.providers.filter(p => p.category === k).map(p => `<button class="prov" data-prov="${p.id}">${esc(p.label)}</button>`).join("")).join("");
  $$("[data-prov]").forEach(b => b.onclick = () => showProviderForm(b.dataset.prov));
  renderSetup(); loadConns();
}
function fieldsHtml(fields) {
  return fields.map(f => `<label>${esc(f.label)}${f.required ? "" : " (optional)"}
    ${f.kind === "textarea" ? `<textarea data-f="${f.key}" rows="3" placeholder="${esc(f.placeholder)}"></textarea>`
      : f.kind === "select" ? `<select data-f="${f.key}">${f.options.map(o => `<option>${esc(o)}</option>`).join("")}</select>`
      : `<input data-f="${f.key}" type="${f.secret ? "password" : "text"}" autocomplete="off" placeholder="${esc(f.placeholder)}">`}
    ${f.help ? `<span class="muted">${esc(f.help)}</span>` : ""}</label>`).join("");
}
function showProviderForm(pid, connId) {
  const p = CL.providers.find(x => x.id === pid);
  const modes = p.auth_modes;
  let mode = modes[0];
  const render = () => {
    const fields = mode === "oauth" ? p.oauth_fields : mode === "form" ? p.fields : p.manual;
    $("#clForm").innerHTML = `<div class="plan"><h3>${esc(p.label)}</h3>${p.notes ? `<div class="muted">${esc(p.notes)}</div>` : ""}
      <div class="seg">${modes.map(m => `<button data-mode="${m}" class="${m === mode ? "active" : ""}">${{ oauth: "Sign in (OAuth)", form: "Keys / URL", manual: "Manual API token / connection string" }[m]}</button>`).join("")}</div>
      <label>Name <input data-f="__label" value="${esc(p.label)}"></label>
      ${mode === "oauth" ? `<div class="muted">${esc(p.oauth_info.client_help)}<br>Redirect URI: <code>${esc(CL.redirect_uri)}</code></div>
        <label>OAuth client ID <input data-f="__client_id"></label>${p.oauth === "google" ? `<label>Client secret (Google desktop clients) <input data-f="__client_secret" type="password"></label>` : ""}` : ""}
      ${fieldsHtml(fields)}
      ${p.docs ? `<div class="muted"><a href="${esc(p.docs)}" target="_blank" rel="noopener">provider docs</a></div>` : ""}
      <button class="primary" id="clSave">${mode === "oauth" ? "Connect" : "Save + test connection"}</button> <span id="clMsg" class="muted"></span></div>`;
    $$("#clForm [data-mode]").forEach(b => b.onclick = () => { mode = b.dataset.mode; render(); });
    $("#clSave").onclick = async () => {
      const vals = {}; $$("#clForm [data-f]").forEach(x => { if (!x.dataset.f.startsWith("__") && x.value) vals[x.dataset.f] = x.value; });
      const label = $("#clForm [data-f=__label]").value;
      try {
        if (mode === "oauth") {
          const st = await jsonPost("/api/cloud/oauth/start", { provider: pid, client_id: $("#clForm [data-f=__client_id]").value.trim(),
            client_secret: $("#clForm [data-f=__client_secret]")?.value || "", values: vals, label, conn_id: connId });
          if (!st.opened) window.open(st.auth_url, "_blank");
          $("#clMsg").textContent = "Finish signing in in the private window…";
          pollOAuth(st.state, "#clMsg");
        } else {
          const c = connId ? await jsonPost(`/api/cloud/connections/${connId}`, { mode, values: vals, label }, "PUT")
            : await jsonPost("/api/cloud/connections", { provider: pid, mode, values: vals, label });
          $("#clMsg").innerHTML = c.last_test ? (c.last_test.ok ? `✔ ${esc(c.last_test.detail)}` : `<span class="err">saved, but the test failed: ${esc(c.last_test.detail)}</span>`) : "saved";
          $$("#clForm input[type=password], #clForm textarea").forEach(x => x.value = "");
          loadConns();
        }
      } catch (e) { $("#clMsg").innerHTML = `<span class="err">${esc(e.message)}</span>`; }
    };
  };
  render();
}
async function pollOAuth(state, target, then) {
  for (let i = 0; i < 300; i++) {
    await new Promise(r => setTimeout(r, 2000));
    const s = await api(`/api/cloud/oauth/status/${state}`).catch(() => ({}));
    if (s.status === "done") { $(target).textContent = "✔ connected"; loadConns(); then && then(s.result); return; }
    if (s.status === "error") { $(target).innerHTML = `<span class="err">${esc(s.error)}</span>`; return; }
  }
}
async function loadConns() {
  const conns = await api("/api/cloud/connections").catch(() => []);
  $("#clConns").innerHTML = conns.map(c => `<div class="job"><div class="t"><span>${esc(c.label)} <span class="muted">(${esc(c.provider_label)}, ${esc(c.mode)})</span></span>
     <span class="${c.last_test?.ok ? "ok" : c.last_test ? "err" : "muted"}">${c.last_test ? (c.last_test.ok ? "OK" : "failed") : "untested"}</span></div>
     <div class="muted">${c.last_test ? esc(c.last_test.detail) : ""}${c.last_sync ? ` · last sync: ${c.last_sync.uploaded} files, ${c.last_sync.records} rows, ${c.last_sync.vectors} vectors` : ""}</div>
     <div class="muted">syncs: ${c.stores.map(esc).join(", ")} · secrets in keychain: ${Object.entries(c.secrets_set).map(([k, v]) => `${esc(k)} ${v ? "✔" : "✗"}`).join(", ") || "none"}</div>
     ${c.pending_setup ? `<div class="muted">Waiting for guided setup (${esc(c.pending_setup)}).</div>` : ""}
     <button data-test="${c.id}">Test connection</button>
     <button data-sync="${c.id}">Sync now</button>
     ${c.stores.some(s => ["models"].includes(s)) ? `<button data-pull="${c.id}">Pull models</button>` : ""}
     <button data-edit="${c.id}" data-p="${c.provider}">Edit</button>
     <button data-rm="${c.id}">Remove</button></div>`).join("") || `<div class="muted">No connections yet.</div>`;
  $$("[data-test]").forEach(b => b.onclick = async () => { b.disabled = true; await jsonPost(`/api/cloud/connections/${b.dataset.test}/test`, {}).catch(e => alert(e.message)); loadConns(); });
  $$("[data-sync]").forEach(b => b.onclick = async () => { try { watch(await jsonPost(`/api/cloud/connections/${b.dataset.sync}/sync`, {}), "#clJob", loadConns); } catch (e) { alert(e.message); } });
  $$("[data-pull]").forEach(b => b.onclick = async () => { try { watch(await jsonPost(`/api/cloud/connections/${b.dataset.pull}/pull`, {}), "#clJob", loadConns); } catch (e) { alert(e.message); } });
  $$("[data-edit]").forEach(b => b.onclick = () => showProviderForm(b.dataset.p, b.dataset.edit));
  $$("[data-rm]").forEach(b => b.onclick = async () => { if (!confirm("Remove this connection and delete its secrets from the keychain? Cloud data is not touched.")) return;
    await api(`/api/cloud/connections/${b.dataset.rm}`, { method: "DELETE" }); loadConns(); });
}
$$("#clSetupSeg button").forEach(b => b.onclick = () => { clSetup = b.dataset.s; $$("#clSetupSeg button").forEach(x => x.classList.toggle("active", x === b)); renderSetup(); });
function renderSetup() {
  if (clSetup === "gcp") {
    $("#clSetup").innerHTML = `<p class="muted">Signs in with your Google account using your own OAuth desktop client, then enables the APIs and creates a
      private Cloud Storage bucket plus a Firestore database in your project. Billing has to be enabled on that project.</p>
      <label>OAuth client ID <input id="gsClient"></label><label>Client secret <input id="gsSecret" type="password"></label>
      <div class="row"><label>Project ID <input id="gsProject" placeholder="my-lumiai"></label><label>Bucket <input id="gsBucket" placeholder="(project)-lumiai"></label>
      <label>Location <input id="gsLoc" value="us-central1"></label></div>
      <label class="chk"><input type="checkbox" id="gsCreate"> Create this project (otherwise use an existing one)</label>
      <div class="muted">Redirect URI: <code>${esc(CL?.redirect_uri || "")}</code></div>
      <button class="primary" id="gsGo">Sign in with Google and set up</button> <span id="gsMsg" class="muted"></span>`;
    $("#gsGo").onclick = async () => {
      try {
        const st = await jsonPost("/api/cloud/oauth/start", { provider: "gcs", client_id: $("#gsClient").value.trim(), client_secret: $("#gsSecret").value,
          values: {}, label: "GCS (setup)", setup: "gcp" });
        if (!st.opened) window.open(st.auth_url, "_blank"); $("#gsMsg").textContent = "Finish signing in in the private window…";
        pollOAuth(st.state, "#gsMsg", async res => {
          const job = await jsonPost("/api/cloud/setup/gcp", { conn_id: res.conn_id, project: $("#gsProject").value.trim(), bucket: $("#gsBucket").value.trim(),
            location: $("#gsLoc").value.trim(), create_project: $("#gsCreate").checked });
          watch(job, "#clSetupJob", j => { $("#gsMsg").textContent = (j.result?.steps || []).join(" · "); loadConns(); });
        });
      } catch (e) { $("#gsMsg").innerHTML = `<span class="err">${esc(e.message)}</span>`; }
    };
  } else {
    $("#clSetup").innerHTML = `<p class="muted">Uses your Supabase personal access token (dashboard → Account → Access tokens) once to create a project
      or reuse one, then creates a private 'lumiai' bucket and the lumi_records and lumi_vectors (pgvector) tables. The project keys are stored in the keychain.</p>
      <label>Personal access token <input id="sbTok" type="password" placeholder="sbp_..."></label>
      <div class="row"><label>New project name <input id="sbName" value="lumiai"></label><label>Region <input id="sbRegion" value="us-east-1"></label>
      <label>…or existing project ref <input id="sbRef"></label></div>
      <button class="primary" id="sbGo">Set up Supabase</button> <span id="sbMsg" class="muted"></span>`;
    $("#sbGo").onclick = async () => {
      try { const job = await jsonPost("/api/cloud/setup/supabase", { access_token: $("#sbTok").value.trim(), name: $("#sbName").value.trim(), region: $("#sbRegion").value.trim(), project_ref: $("#sbRef").value.trim() });
        $("#sbTok").value = ""; watch(job, "#clSetupJob", j => { $("#sbMsg").textContent = (j.result?.steps || []).join(" · "); loadConns(); }); }
      catch (e) { $("#sbMsg").innerHTML = `<span class="err">${esc(e.message)}</span>`; }
    };
  }
}

/* ------------------------------------------------ tab hooks */
window.lumiTab = tab => {
  if (["chat", "image", "anime", "video"].includes(tab)) loadSwitcher(tab);
  if (tab === "audio") loadSwitcher(audKind === "sfx" ? "sfx" : "music");
  if (tab === "models") loadModels();
  if (tab === "compare") loadCompare();
  if (tab === "cloud") loadCloud();
};
setTimeout(() => loadSwitcher("chat"), 500);
