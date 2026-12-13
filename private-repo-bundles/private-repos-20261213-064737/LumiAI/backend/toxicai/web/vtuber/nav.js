// Shared LumiAI sidebar for the Lumi AI pages (Reviews, Looks & voice, Connections): one nav for the whole app.
// Error boundary for every Lumi page: a JS error in one feature shows a small banner instead of silently
// killing the rest of the page; a missing element returns a detached stub so later wiring still runs.
window.LumiBoundary = window.LumiBoundary || (function () {
  let box = null;
  function show(msg) {
    if (!document.body) return;
    if (!box) { box = document.createElement("div"); box.id = "lumiErr";
      box.style.cssText = "position:fixed;right:12px;bottom:12px;z-index:9999;max-width:420px;background:#2a0f18;border:1px solid #c0123c;color:#ffd0da;border-radius:10px;padding:8px 12px;font:12.5px system-ui;box-shadow:0 6px 24px #0008";
      box.onclick = () => { box.remove(); box = null; }; document.body.appendChild(box); }
    box.insertAdjacentHTML("beforeend", `<div>⚠ ${String(msg).replace(/[<>&]/g, "")}</div>`);
    while (box.children.length > 4) box.firstChild.remove();
  }
  window.addEventListener("error", e => show((e.message || "error") + (e.filename ? " (" + e.filename.split("/").pop() + ":" + e.lineno + ")" : "")));
  window.addEventListener("unhandledrejection", e => show("Unhandled: " + ((e.reason && e.reason.message) || e.reason)));
  return { show, missing(id) { console.warn("missing #" + id); return document.createElement("div"); } };
})();
(function () {
  const I = n => `<svg class="ic"><use href="/ui/vtuber/icons.svg#i-${n}"/></svg>`;
  const here = location.pathname.replace(/\/$/, "");
  const L = (href, label, icon) => `<a href="${href}" class="${here === href ? "active" : ""}">${I(icon)}<span>${label}</span></a>`;
  const aside = document.createElement("aside");
  aside.className = "sidebar";
  aside.innerHTML = `<div class="brand"><img src="/ui/icons/icon-192.png" alt=""><div><b>LumiAI</b><small>with Lumi AI</small></div></div>
    ${L("/#dashboard", "Dashboard", "home")}
    <div class="navgroup">Create</div>${L("/#chat", "Chat", "chat")}${L("/#image", "Image", "image")}${L("/#anime", "Anime", "spark")}${L("/#video", "Video", "video")}${L("/#audio", "Audio", "audio")}
    <div class="navgroup">Lumi AI</div>${L("/vtuber", "VTuber", "mic")}${L("/vtuber/reviews", "Reviews", "play")}${L("/vtuber/looks", "Looks &amp; voice", "shirt")}${L("/vtuber/calls", "Prank calls", "chat")}${L("/vtuber/private", "Lumi Private", "chat")}${L("/vtuber/agents", "Agents", "chip")}${L("/vtuber/connections", "Connections", "link")}
    <div class="navgroup">Train</div>${L("/#crawl", "Datasets &amp; crawl", "globe")}${L("/#train", "Train", "train")}${L("/vtuber/training", "Training", "train")}${L("/#models", "Models", "cube")}${L("/#compare", "Compare", "compare")}
    <div class="navgroup">Data</div>${L("/#library", "Library", "grid")}${L("/#cloud", "Data &amp; Cloud", "cloud")}${L("/#storage", "Storage", "drive")}
    <div class="navgroup"></div>${L("/#settings", "Settings", "gear")}`;
  aside.insertAdjacentHTML("beforeend", `<div id="health" title="Feature health" style="margin-top:auto;padding:8px 12px;font-size:12px;cursor:pointer;opacity:.85">● checking…</div>`);
  const main = document.createElement("div");
  main.className = "sub-main";
  while (document.body.firstChild) main.appendChild(document.body.firstChild);
  document.body.classList.add("sub");
  document.body.append(aside, main);
  // VTuber opens in its own window in the desktop app
  aside.querySelector('a[href="/vtuber"]').onclick = e => { if (window.toxic && window.toxic.openVtuber) { e.preventDefault(); window.toxic.openVtuber({}); } };
})();
// Health panel: per-feature status from /api/health; a broken feature is listed, the rest keep working.
(function () {
  const el = () => document.getElementById("health");
  let open = false, last = null;
  async function tick() {
    try {
      const r = await fetch("/api/health", { cache: "no-store" }); last = await r.json();
      const bad = (last.features || []).filter(f => f.status !== "ok");
      el().innerHTML = bad.length ? `<span style="color:#ff8aa8">● ${bad.length} feature${bad.length > 1 ? "s" : ""} down</span>` : `<span style="color:#7ee2a8">●</span> All systems OK`;
    } catch (e) { el().innerHTML = `<span style="color:#ff8aa8">● Engine offline – restarting…</span>`; }
    if (open) render();
  }
  function render() {
    let p = document.getElementById("healthPanel");
    if (!open) { if (p) p.remove(); return; }
    if (!p) { p = document.createElement("div"); p.id = "healthPanel";
      p.style.cssText = "position:fixed;left:12px;bottom:44px;z-index:9998;width:320px;max-height:60vh;overflow:auto;background:#140d1f;border:1px solid #3a2a55;border-radius:10px;padding:10px 12px;font:12.5px system-ui;color:#e8e0f5;box-shadow:0 6px 24px #0008";
      document.body.appendChild(p); }
    const fs = (last && last.features) || [];
    p.innerHTML = `<b>Feature health</b>` + (fs.map(f => `<div style="margin:5px 0"><span style="color:${f.status === "ok" ? "#7ee2a8" : "#ff8aa8"}">●</span> ${f.name} – ${f.status}${f.error ? `<div style="color:#ff8aa8">${String(f.error).replace(/[<>&]/g, "")}</div>` : ""}${f.last_error ? `<div style="opacity:.7">last error: ${String(f.last_error).replace(/[<>&]/g, "")}</div>` : ""}</div>`).join("") || "<div>No data.</div>");
  }
  document.addEventListener("click", e => { if (e.target.closest && e.target.closest("#health")) { open = !open; render(); } });
  tick(); setInterval(tick, 10000);
})();

