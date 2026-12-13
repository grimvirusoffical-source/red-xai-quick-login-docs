// Shared progress bar for every action button (LumiAI). Usage:
//   LumiProgress.run(button, "Starting live", async () => { await api(...); })
// While fn runs, every api() call carries X-Lumi-Job/X-Lumi-Label so the backend reports steps to
// GET /api/vtuber/jobs/<id>. The bar shows each step and ends in "Loaded ready to use" or "Failed: <reason>".
// Async backend work (crawl, Tripo, uploads) keeps the job open until it really finishes.
(function () {
  let cur = null;
  const css = `.lp{margin:6px 0 2px;font:12px/1.4 system-ui,sans-serif}.lp .bar{height:6px;border-radius:4px;background:rgba(255,255,255,.08);overflow:hidden}
.lp .fill{height:100%;width:0;background:linear-gradient(90deg,#9d5cff,#e04fb0);transition:width .4s}.lp.ok .fill{background:#4fd18b}.lp.err .fill{background:#e0475b}
.lp .txt{margin-top:3px;color:#cdbfe3;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}.lp.ok .txt{color:#7fe0a8}.lp.err .txt{color:#ff8a98;white-space:normal}`;
  const st = document.createElement("style"); st.textContent = css; document.head.appendChild(st);
  function bar(anchor) {
    let el = anchor && anchor.__lp;
    if (!el) {
      el = document.createElement("div"); el.className = "lp"; el.innerHTML = '<div class="bar"><div class="fill"></div></div><div class="txt"></div>';
      if (anchor && anchor.closest) { const row = anchor.closest(".row") || anchor; row.insertAdjacentElement("afterend", el); anchor.__lp = el; }
      else document.body.appendChild(el);
    }
    el.className = "lp"; el.hidden = false; return el;
  }
  function paint(el, pct, text, state) {
    el.querySelector(".fill").style.width = Math.max(3, Math.min(100, pct || 0)) + "%";
    el.querySelector(".txt").textContent = text || "";
    el.classList.toggle("ok", state === "done"); el.classList.toggle("err", state === "error");
  }
  async function poll(id) { try { const r = await fetch("/api/vtuber/jobs/" + encodeURIComponent(id)); return r.ok ? r.json() : null; } catch (e) { return null; } }
  async function track(id, el, { reqDone } = {}) {
    for (;;) {
      const j = await poll(id);
      if (j) {
        paint(el, j.progress, j.text || (j.steps && j.steps.length ? j.steps[j.steps.length - 1].text : "Working…"), j.status);
        if (j.status !== "running" && (!reqDone || reqDone())) return j;
      }
      await new Promise(r => setTimeout(r, 700));
    }
  }
  window.LumiProgress = {
    headers() { return cur ? { "X-Lumi-Job": cur.id, "X-Lumi-Label": cur.label } : {}; },
    async run(anchor, label, fn) {
      const id = "j" + Date.now().toString(36) + Math.random().toString(36).slice(2, 7);
      const el = bar(anchor); paint(el, 3, label + "…");
      if (anchor && "disabled" in anchor) anchor.disabled = true;
      cur = { id, label }; let done = false, err = null, out;
      const tracker = track(id, el, { reqDone: () => done });
      try { out = await fn(); } catch (e) { err = e; } finally { cur = null; done = true; if (anchor && "disabled" in anchor && !anchor.dataset.keepDisabled) anchor.disabled = false; }
      if (err) {                                   // request failed before/without the job API
        const j = await poll(id);
        paint(el, j ? j.progress : 100, j && j.status === "error" ? j.text : "Failed: " + (err.message || err), "error");
        throw err;
      }
      const j = await poll(id);
      if (!j) { paint(el, 100, "Loaded ready to use", "done"); return out; }
      const fin = await tracker; if (fin && fin.status === "error") { const e = new Error(fin.text.replace(/^Failed: /, "")); e.shown = true; throw e; }
      return out;
    },
    follow(anchor, id, label) { const el = bar(anchor); paint(el, 3, (label || "Working") + "…"); return track(id, el); },
  };
})();
