/* LumiAI shell (UI v2): sidebar routing, page titles, dashboard, Storage tiers, Google Cloud features.
   Runs after app.js + lumi.js and reuses their api()/jsonPost()/watch() helpers. */
"use strict";
(function () {
  const TITLES = { dashboard: "Dashboard", chat: "Chat", image: "Image", anime: "Anime studio", video: "Video", audio: "Audio",
    crawl: "Datasets & crawl", train: "Train", models: "Models", compare: "Compare", cloud: "Data & Cloud",
    storage: "Storage", library: "Library", settings: "Settings" };
  const btn = t => $$("#tabs button[data-tab]").find(b => b.dataset.tab === t);
  const go = t => { const b = btn(t); if (b) b.click(); };
  window.lumiGo = go;

  // extra per-page loaders (pages that gained merged sections)
  const prevHook = window.lumiTab;
  window.lumiTab = tab => {
    prevHook?.(tab);
    $("#pageTitle").textContent = TITLES[tab] || tab;
    document.title = (TITLES[tab] || "LumiAI") + " · LumiAI";
    if (history.replaceState) history.replaceState(null, "", "#" + tab);
    document.body.classList.remove("nav-open");
    if (tab === "models" || tab === "cloud") loadSettings().catch(() => {});   // merged: downloads list + cloud compute
    if (tab === "dashboard") loadDashboard();
    if (tab === "storage") loadStorage();
    if (tab === "settings") loadProviders();
    if (tab === "crawl") api("/api/lumi/config").then(c => { if (!$("#huntTrain").dataset.touched) $("#huntTrain").checked = !!c.train_on_crawl; }).catch(() => {});
    window.scrollTo(0, 0);
  };
  $("#huntTrain")?.addEventListener("change", e => e.target.dataset.touched = "1");
  document.addEventListener("click", e => {
    const g = e.target.closest("[data-go]"); if (g) { e.preventDefault(); go(g.dataset.go); }
  });
  $("#navToggle").onclick = () => document.body.classList.toggle("nav-open");
  const openVt = () => { if (window.toxic && window.toxic.openVtuber) window.toxic.openVtuber({}); else window.open("/vtuber", "lumi-vtuber"); };
  $("#vtuberBtn").onclick = openVt; $("#dashVtuber").onclick = openVt;
  $("#saveCompute").onclick = async () => { $("#saveSettings").click(); setTimeout(() => $("#computeMsg").textContent = $("#saveMsg").textContent, 600); };

  window.lumiNotice = (msg, tab) => {
    let n = $("#notice");
    if (!n) { n = document.createElement("div"); n.id = "notice"; n.className = "notice"; $("main").prepend(n); }
    n.innerHTML = `<span>${esc(msg)}</span>${tab ? `<button class="primary" data-go="${tab}">Open ${esc(TITLES[tab] || tab)}</button>` : ""}<button class="ghost" onclick="this.parentNode.remove()">Dismiss</button>`;
  };

  const gb = b => b >= 1e12 ? (b / 1e12).toFixed(2) + " TB" : b >= 1e9 ? (b / 1e9).toFixed(1) + " GB" : b >= 1e6 ? (b / 1e6).toFixed(0) + " MB" : b >= 1e3 ? (b / 1e3).toFixed(0) + " KB" : (b || 0) + " B";

  /* ------------------------------------------------ dashboard */
  async function loadRoad() {
    try {
      const d = await api("/api/lumi/training/overview");
      const bar = (v, t, c) => `<div style="height:8px;background:var(--bg);border:1px solid var(--border);border-radius:5px;overflow:hidden"><i style="display:block;height:100%;width:${t ? Math.min(100, 100 * v / t) : 0}%;background:${c}"></i></div>`;
      $("#dashRoad").innerHTML = d.models.map(m => m.missing ? `<div class="li"><span class="grow">${esc(m.family)}</span><span class="muted">no model yet</span></div>` :
        `<div style="margin:6px 0"><div class="li" style="padding:0"><span class="grow"><b>${esc(m.family)}</b></span><span class="muted">${m.milestone.done}/${m.milestone.of} criteria · data ${m.dataset.have}/${m.dataset.target}${m.current_run ? " · training " + m.current_run.percent + "%" : ""}</span></div>
        ${bar(m.milestone.done, m.milestone.of, "#7ee2a8")}<div style="height:3px"></div>${bar(m.dataset.have, m.dataset.target, "var(--accent)")}</div>`).join("");
    } catch (e) { $("#dashRoad").innerHTML = `<div class="empty">${esc(e.message)}</div>`; }
  }

  async function loadDashboard() {
    loadRoad();
    try {
      const s = await api("/api/system"); const h = s.hardware || {};
      $("#dEngine").textContent = "Running"; $("#dEngineSub").textContent = (h.device === "cpu" ? "CPU" : h.gpu_name || h.device || "") + (s.version ? " · v" + s.version : "");
      const ms = s.models || []; const ready = ms.filter(m => m.downloaded).length;
      $("#dModels").textContent = `${ready} / ${ms.length}`; $("#dModelsSub").textContent = ready === ms.length ? "all downloaded" : "open Models → Downloads";
    } catch (e) { $("#dEngine").textContent = "Offline"; $("#dEngineSub").textContent = e.message; }
    try {
      const u = await api("/api/storage");
      const loc = u.categories.reduce((a, c) => a + c.local_bytes, 0), cl = u.categories.reduce((a, c) => a + c.cloud_bytes, 0);
      $("#dStorage").textContent = gb(loc); $("#dStorageSub").textContent = u.disk.free ? gb(u.disk.free) + " free on disk" : "";
      $("#dCloud").textContent = u.connection ? gb(cl) : "Not set"; $("#dCloudSub").textContent = u.connection ? "in your bucket" : "pick a bucket on Storage";
    } catch (e) { $("#dStorage").textContent = "–"; }
    try {
      const jobs = await api("/api/jobs");
      const list = (Array.isArray(jobs) ? jobs : jobs.jobs || []).slice(0, 6);
      $("#dashJobs").innerHTML = list.length ? list.map(j => `<div class="li"><span class="dot ${j.status}"></span><span class="grow">${esc(j.title)}</span><span class="muted">${esc(j.status)}${j.status === "running" ? " · " + j.percent + "%" : ""}</span></div>`).join("")
        : `<div class="empty">No jobs yet. Anything you generate, train or download shows up here with progress.</div>`;
    } catch (e) { /* keep empty state */ }
  }

  /* ------------------------------------------------ storage tiers */
  let ST = null;
  async function loadStorage() {
    try { ST = await api("/api/storage"); } catch (e) { $("#stRows").innerHTML = `<tr><td colspan="7" class="err">${esc(e.message)}</td></tr>`; return; }
    const conns = ST.gcs_connections || [];
    const cur = ST.connection || ST.connection_suggested || "";
    $("#stConn").innerHTML = `<option value="">— none (everything stays local) —</option>` + conns.map(c => `<option value="${esc(c.id)}" ${c.id === cur ? "selected" : ""}>${esc(c.label)} · ${esc(c.bucket)}</option>`).join("");
    $("#stDisk").textContent = ST.disk.total ? `Disk: ${gb(ST.disk.free)} free of ${gb(ST.disk.total)}` : "";
    const loc = ST.categories.reduce((a, c) => a + c.local_bytes, 0), cl = ST.categories.reduce((a, c) => a + c.cloud_bytes, 0);
    const tot = Math.max(1, ST.disk.total || loc + cl);
    $("#stUsage").innerHTML = `<i class="u-local" style="width:${Math.max(.5, 100 * loc / tot)}%" title="LumiAI on this Mac: ${gb(loc)}"></i><i class="u-cloud" style="width:${Math.min(100, 100 * cl / tot)}%" title="cloud copies: ${gb(cl)}"></i>`
      + `<span class="u-label">${gb(loc)} on this Mac · ${gb(cl)} in the cloud</span>`;
    $("#stRows").innerHTML = ST.categories.map(c => {
      const capPct = c.cap_gb ? Math.min(100, 100 * c.local_bytes / (c.cap_gb * 1e9)) : 0;
      return `<tr data-k="${c.key}"><td><b>${esc(c.label)}</b>${c.note ? `<div class="muted">${esc(c.note)}</div>` : ""}</td>
      <td><div class="seg mini" data-mode>${["local", "both", "cloud"].map(m => `<button type="button" data-m="${m}" class="${c.mode === m ? "active" : ""}">${m[0].toUpperCase() + m.slice(1)}</button>`).join("")}</div></td>
      <td><input type="number" min="0" step="1" class="cap" value="${c.cap_gb ?? ""}" placeholder="no cap"></td>
      <td>${gb(c.local_bytes)}${c.cap_gb ? `<div class="mbar ${c.over_cap ? "over" : ""}"><i style="width:${capPct}%"></i></div>` : ""}<div class="muted">${c.items} item(s)</div></td>
      <td>${gb(c.cloud_bytes)}${c.offloaded ? `<div class="muted">${c.offloaded} offloaded</div>` : ""}</td>
      <td><code>${esc(c.prefix)}</code></td>
      <td class="acts"><button type="button" class="mini" data-act="offload">Offload</button><button type="button" class="mini ghost" data-act="restore" ${c.offloaded ? "" : "disabled"}>Restore</button></td></tr>`;
    }).join("");
    $$("#stRows [data-mode] button").forEach(b => b.onclick = () => { b.parentNode.querySelectorAll("button").forEach(x => x.classList.toggle("active", x === b)); });
    $$("#stRows [data-act]").forEach(b => b.onclick = async () => {
      const k = b.closest("tr").dataset.k;
      if (b.dataset.act === "offload") { await saveStorage(); watch(await jsonPost("/api/storage/offload", { category: k }), "#stJob", loadStorage); }
      else watch(await jsonPost("/api/storage/restore", { category: k }), "#stJob", loadStorage);
    });
    loadFeatures(); loadCloudFirst();
  }
  async function saveStorage() {
    const categories = {};
    $$("#stRows tr[data-k]").forEach(tr => {
      const cap = tr.querySelector(".cap").value;
      categories[tr.dataset.k] = { mode: tr.querySelector("[data-mode] .active").dataset.m, cap_gb: cap === "" ? null : Number(cap) };
    });
    const needCloud = Object.values(categories).some(c => c.mode !== "local");
    if (needCloud && !$("#stConn").value) { $("#stMsg").textContent = "Pick a bucket connection first (Data & Cloud → Connect → Google Cloud Storage)."; throw new Error("no bucket"); }
    await jsonPost("/api/storage", { connection: $("#stConn").value, categories }, "PUT");
    $("#stMsg").textContent = "Saved.";
  }
  $("#stSave").onclick = () => saveStorage().then(loadStorage).catch(() => {});
  $("#stRefresh").onclick = loadStorage;
  $("#stOffload").onclick = async () => { try { await saveStorage(); watch(await jsonPost("/api/storage/offload", {}), "#stJob", loadStorage); } catch (e) { } };

  /* ------------------------------------------------ cloud-first */
  async function loadCloudFirst() {
    let d; try { d = await api("/api/storage/cloud-first"); } catch (e) { $("#cfRows").innerHTML = `<tr><td colspan="4" class="err">${esc(e.message)}</td></tr>`; return; }
    $("#cfOn").checked = d.cloud_first; $("#cfCap").value = d.cache_cap_gb ?? "";
    $("#cfRows").innerHTML = d.items.map(i => `<tr data-k="${esc(i.key)}" data-c="${esc(i.category)}"><td><b>${esc(i.name)}</b><div class="muted">${esc(i.category)}</div></td>
      <td>${i.cloud_only ? '<span class="pill">☁ cloud</span>' : "This Mac"}${i.cloud && !i.cloud_only ? ' <span class="pill">☁</span>' : ""}</td>
      <td>${gb(i.size)}${i.cloud_only ? '<div class="muted">download size</div>' : ""}</td>
      <td class="acts">${i.cloud_only ? '<button type="button" class="mini" data-cf="fetch">Download</button>' : ""}
      <label class="muted"><input type="checkbox" data-cf="pin" ${i.pinned ? "checked" : ""}> Keep on this Mac</label></td></tr>`).join("") || `<tr><td colspan="4" class="muted">No models yet.</td></tr>`;
    $$("#cfRows [data-cf=fetch]").forEach(b => b.onclick = async () => { const tr = b.closest("tr"); watch(await jsonPost("/api/storage/fetch", { category: tr.dataset.c, key: tr.dataset.k }), "#cfJob", loadCloudFirst); });
    $$("#cfRows [data-cf=pin]").forEach(i => i.onchange = () => jsonPost("/api/storage/pin", { key: i.closest("tr").dataset.k, on: i.checked }));
  }
  $("#cfSave").onclick = async () => { const v = $("#cfCap").value; await jsonPost("/api/storage", { cloud_first: $("#cfOn").checked, cache_cap_gb: v === "" ? null : Number(v) }, "PUT"); loadCloudFirst(); };
  $("#cfMove").onclick = async () => { if (!confirm("Upload every local model to your bucket, verify each one, then free the local copies (pinned ones stay)?")) return;
    watch(await jsonPost("/api/storage/move-all", {}), "#cfJob", () => { loadCloudFirst(); loadStorage(); }); };

  /* ------------------------------------------------ Google Cloud features */
  async function loadFeatures() {
    let d; try { d = await api("/api/storage/gcp/features"); } catch (e) { $("#gcpFeatures").innerHTML = `<div class="empty err">${esc(e.message)}</div>`; return; }
    $("#gcpCreds").textContent = `Project ${d.project}. Credentials: ${d.credentials}`;
    $("#gcpFeatures").innerHTML = d.features.map(f => `<div class="card-s feat ${f.enabled ? "on" : ""}" data-f="${f.key}">
      <div class="feat-h"><h3>${esc(f.label)}</h3><label class="switch"><input type="checkbox" ${f.enabled ? "checked" : ""}><i></i></label></div>
      <p>${esc(f.what)}</p><p class="cost"><b>Cost</b> ${esc(f.cost)}</p>
      <p class="muted">APIs to enable on your project: ${f.apis.map(a => `<code>${esc(a)}</code>`).join(" ")}</p></div>`).join("");
    $$("#gcpFeatures .switch input").forEach(i => i.onchange = async () => {
      const k = i.closest("[data-f]").dataset.f;
      if (i.checked && !confirm("Turn this on? It can cost money on your Google Cloud bill once used (see the cost note). You can turn it off any time.")) { i.checked = false; return; }
      await jsonPost("/api/storage/gcp/features", { features: { [k]: { enabled: i.checked } } }, "PUT");
      i.closest(".feat").classList.toggle("on", i.checked);
    });
  }


  /* ------------------------------------------------ AI Providers */
  async function loadProviders() {
    let d; try { d = await api("/api/agents/providers"); } catch (e) {
      $("#provRows").innerHTML = `<div class="empty err">${esc(e.message)}</div>`; return; }
    const opts = (d.local_models || []).map(m => `<option value="${esc(m.id)}">${esc(m.label)}</option>`).join("")
      + (d.providers || []).filter(p => p.has_key).flatMap(p => (p.models || []).slice(0, 8).map(m =>
        `<option value="${esc(p.id + ":" + m)}">${esc(p.label)} · ${esc(m)}</option>`)).join("");
    $("#provDefault").innerHTML = opts || `<option value="local:auto">Local · Auto</option>`;
    $("#provDefault").value = d.default_model || "local:auto";
    $("#provFallback").checked = d.fallback_local !== false;
    $("#provRows").innerHTML = (d.providers || []).map(p => `<div class="card-s" data-prov="${esc(p.id)}" style="margin:8px 0">
      <div class="row" style="justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap">
        <div><b>${esc(p.label)}</b>
          <span class="muted">${p.has_key ? "🔑 " + esc(p.key_hint) : "no key"}</span>
          ${p.id === "custom" ? `<div class="muted">Base URL</div><input data-base type="url" placeholder="https://…/v1" value="${esc(p.base || "")}" style="min-width:260px">` : ""}
        </div>
        <div class="row" style="gap:6px">
          <input data-key type="password" autocomplete="off" placeholder="${p.has_key ? "•••• (paste to replace)" : "API key"}" style="min-width:200px">
          <button type="button" data-save class="mini">Save key</button>
          <button type="button" data-clear class="mini ghost" ${p.has_key ? "" : "disabled"}>Clear</button>
          <button type="button" data-test class="mini" ${p.has_key || p.id === "custom" ? "" : "disabled"}>Test</button>
        </div>
      </div>
      <label class="muted" style="display:flex;gap:8px;align-items:flex-start;margin-top:8px">
        <input type="checkbox" data-train ${p.train_allow ? "checked" : ""}>
        <span>Use outputs for training
          <span class="muted"> — ${esc(p.train_note)}</span></span>
      </label>
      <div class="muted" data-msg style="min-height:1.2em;margin-top:4px"></div>
    </div>`).join("");
    $$("#provRows [data-save]").forEach(b => b.onclick = () => saveProvKey(b.closest("[data-prov]")));
    $$("#provRows [data-clear]").forEach(b => b.onclick = () => clearProvKey(b.closest("[data-prov]")));
    $$("#provRows [data-test]").forEach(b => b.onclick = () => testProv(b.closest("[data-prov]")));
    $$("#provRows [data-train]").forEach(i => i.onchange = async () => {
      const pid = i.closest("[data-prov]").dataset.prov;
      await jsonPost("/api/agents/providers/settings", { train_allow: { [pid]: i.checked } });
      $("#provMsg").textContent = i.checked
        ? `Training from ${pid} outputs enabled — make sure their terms allow it.`
        : `Training from ${pid} outputs disabled.`;
    });
  }
  async function saveProvKey(row) {
    const pid = row.dataset.prov, key = row.querySelector("[data-key]").value;
    const body = { provider: pid, key };
    if (pid === "custom") body.base = row.querySelector("[data-base]")?.value || "";
    const msg = row.querySelector("[data-msg]");
    try {
      const r = await jsonPost("/api/agents/providers/key", body);
      msg.textContent = r.set ? "Saved in Keychain (" + (r.hint || "") + ")." : "Cleared.";
      row.querySelector("[data-key]").value = "";
      loadProviders();
    } catch (e) { msg.textContent = e.message; }
  }
  async function clearProvKey(row) {
    if (!confirm("Remove this API key from the Keychain?")) return;
    await jsonPost("/api/agents/providers/key", { provider: row.dataset.prov, key: "" });
    loadProviders();
  }
  async function testProv(row) {
    const msg = row.querySelector("[data-msg]"); msg.textContent = "Testing…";
    try {
      const r = await jsonPost("/api/agents/providers/test", { provider: row.dataset.prov });
      msg.textContent = r.ok ? `OK — ${r.model || ""} replied ${JSON.stringify(r.reply || "").slice(0, 60)}` : `Failed: ${r.error || "?"}`;
    } catch (e) { msg.textContent = e.message; }
  }
  $("#provDefault")?.addEventListener("change", async e => {
    await jsonPost("/api/agents/providers/settings", { default_model: e.target.value });
    await jsonPost("/api/agents/settings", { model: e.target.value });
    $("#provMsg").textContent = "Default model saved.";
  });
  $("#provFallback")?.addEventListener("change", e => jsonPost("/api/agents/providers/settings", { fallback_local: e.target.checked }));
  $("#provSwitchLocal")?.addEventListener("click", async () => {
    if (!confirm("Set every agent's model to the local Lumi/Qwen default?")) return;
    const r = await jsonPost("/api/agents/providers/switch-local", { model: "local:auto" });
    $("#provMsg").textContent = `Switched ${r.updated} agent(s) to ${r.model}.`;
    loadProviders();
  });

  // initial route
  const start = (location.hash || "").slice(1);
  setTimeout(() => { if (start && btn(start)) go(start); else { window.lumiTab("dashboard"); } }, 0);
})();
