// Lumi <-> grim texting widget (Text me button + session status + live thread). Mounts into every [data-lumi-texting].
(() => {
  const esc = s => String(s ?? "").replace(/[&<>"]/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
  const J = async (u, b) => {
    const r = await fetch(u, b === undefined ? {} : { method: "POST", headers: Object.assign({ "Content-Type": "application/json" }, window.LumiProgress ? LumiProgress.headers() : {}), body: JSON.stringify(b) });
    const j = await r.json().catch(() => ({})); if (!r.ok) throw new Error(j.detail || r.statusText); return j;
  };
  const tm = t => t ? new Date(t * 1000).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" }) : "";
  const DLV = { queued: "sending…", accepted: "sending…", sending: "sending…", sent: "sent", delivered: "delivered ✓", undelivered: "NOT delivered", failed: "failed" };
  const CODES = { "21266": "To and From were the same number", "30034": "carrier blocked it: Lumi's number isn't A2P 10DLC registered yet", "30032": "toll-free number not verified", "21610": "your phone sent STOP to this number - text START", "30007": "carrier spam filter", "30003": "phone unreachable", "30005": "unknown number", "30006": "landline / can't get texts" };
  const css = `.lt-row{display:flex;gap:8px;flex-wrap:wrap;align-items:center;margin:8px 0}.lt-btn{font-weight:700}
.lt-st{font-size:13px}.lt-ok{color:#7ee2a8}.lt-err{color:#ff8aa8}.lt-warn{color:#ffcf66}
.lt-thread{max-height:260px;min-height:70px;overflow:auto;border:1px solid var(--border,#333);border-radius:10px;padding:8px;background:var(--bg,#111);display:flex;flex-direction:column;gap:6px;font-size:13.5px}
.lt-m{max-width:85%;padding:6px 10px;border-radius:14px;line-height:1.35}.lt-m small{display:block;opacity:.6;font-size:11px;margin-top:2px}
.lt-m.lumi{align-self:flex-start;background:#3a2b52}.lt-m.grim{align-self:flex-end;background:#1f4d3a}.lt-empty{opacity:.6;font-style:italic}
.lt-probs{font-size:12.5px;margin:6px 0 0;padding-left:18px}`;
  if (!document.getElementById("lt-css")) { const st = document.createElement("style"); st.id = "lt-css"; st.textContent = css; document.head.appendChild(st); }

  function mount(el) {
    const compact = el.dataset.lumiTexting === "compact";
    el.innerHTML = `<div class="row lt-row"><button class="primary lt-btn" type="button" data-a="go">💬 Text me</button><button class="ghost" type="button" data-a="end">End texting</button><button class="ghost" type="button" data-a="check">Check Twilio</button></div>
      ${compact ? "" : `<div class="row lt-row"><label class="lt-st">Lumi texts from <select data-r="sender"><option>loading…</option></select></label><span class="lt-st" data-r="sndmsg"></span></div>`}
      <div class="lt-st" data-r="st">Loading…</div><ul class="lt-probs" data-r="probs"></ul>
      <div class="lt-thread" data-r="th"${compact ? ' style="max-height:160px"' : ""}><div class="lt-empty">No texts yet. Press “Text me” and Lumi texts you first.</div></div>`;
    const q = s => el.querySelector(s), go = q('[data-a="go"]');
    let busy = false;
    const render = d => {
      const s = d.status || {}, t = d.tunnel || {}, ses = s.session || {}, dv = s.delivery || {};
      const tun = t.status === "up" && t.running ? `<span class="lt-ok">● replies route open</span>` : t.status === "starting" || t.status === "restarting" ? `<span class="lt-warn">● opening reply route…</span>` : t.status === "failed" ? `<span class="lt-err">● reply route down</span> <small>${esc((t.error || "").slice(0, 90))}</small>` : `<span>○ reply route off</span>`;
      const code = dv.error_code ? String(dv.error_code) : "";
      const dl = dv.sid ? ` · last text: <b class="${dv.status === "delivered" ? "lt-ok" : (dv.status === "undelivered" || dv.status === "failed") ? "lt-err" : ""}">${esc(DLV[dv.status] || dv.status || "")}</b>${code ? ` <span class="lt-err">(error ${esc(code)}: ${esc(dv.meaning || CODES[code] || "see Twilio error " + code)})</span>` : ""}` : "";
      q('[data-r="st"]').innerHTML = `${ses.active ? `<span class="lt-ok"><b>Texting session on</b></span> since ${tm(ses.started)}` : "Texting session off"} · ${tun}${dl}<br><small>${s.off_record ? "🔒 Don't remember is ON: nothing is saved" : "📝 On the record: saved to her memory"} · only your number (${esc(s.owner_number || "not set")}) gets replies</small>`;
      const ms = d.messages || [];
      const th = q('[data-r="th"]'), atBottom = th.scrollTop + th.clientHeight >= th.scrollHeight - 30;
      th.innerHTML = ms.length ? ms.map(m => `<div class="lt-m ${m.who === "grim" ? "grim" : "lumi"}">${esc(m.text)}<small>${m.who === "grim" ? "you" : "Lumi"} · ${tm(m.t)}${m.status ? ` · <b class="${m.status === "delivered" ? "lt-ok" : (m.status === "undelivered" || m.status === "failed") ? "lt-err" : ""}">${esc(DLV[m.status] || m.status)}</b>` : ""}${m.error_code ? ` <span class="lt-err">· error ${esc(m.error_code)}: ${esc(m.meaning || CODES[m.error_code] || "")}</span>` : ""}${m.off ? " · off the record" : ""}</small></div>`).join("") : `<div class="lt-empty">No texts yet. Press “Text me” and Lumi texts you first.</div>`;
      if (atBottom) th.scrollTop = 1e9;
      q('[data-a="end"]').disabled = !ses.active;
      if (!busy) go.textContent = ses.active ? "💬 Text me again" : "💬 Text me";
    };
    const load = () => J("/api/vtuber/sms/thread").then(render).catch(e => { q('[data-r="st"]').innerHTML = `<span class="lt-err">${esc(e.message)}</span>`; });
    const check = async () => {
      const c = await J("/api/vtuber/sms/check");
      const p = (c.problems || []).slice();
      if (c.auth_ok) p.unshift(`✓ Twilio login works (${esc(c.account_type || "")} account, ${esc(c.number_type || "")} number). Credentials are in your Keychain.`);
      q('[data-r="probs"]').innerHTML = p.map((x, i) => `<li class="${i === 0 && c.auth_ok ? "lt-ok" : "lt-warn"}">${esc(x)}</li>`).join("");
    };
    go.onclick = async () => {
      if (busy) return; busy = true; go.disabled = true; go.textContent = "Getting her ready…";
      const run = async () => { await J("/api/vtuber/sms/text-me", {}); };
      try {
        if (window.LumiProgress && LumiProgress.run) await LumiProgress.run(go, "Lumi is texting you", run); else await run();
        go.textContent = "✓ Sent - check your phone";
      } catch (e) { alert("Text me: " + e.message); }
      finally { busy = false; go.disabled = false; load(); }
    };
    q('[data-a="end"]').onclick = () => J("/api/vtuber/sms/end", {}).then(load).catch(e => alert(e.message));
    q('[data-a="check"]').onclick = () => check().catch(e => alert(e.message));
    const sel = q('[data-r="sender"]');
    const loadNums = () => sel && J("/api/vtuber/sms/numbers").then(d => {
      sel.innerHTML = d.numbers.filter(n => n.sms).map(n => `<option value="${esc(n.sid)}"${n.current ? " selected" : ""}>${esc(n.label)}${n.toll_free ? " (" + esc(String(n.verification).toLowerCase().replace(/_/g, " ")) + ")" : " (10DLC)"}</option>`).join("");
    }).catch(e => { sel.innerHTML = `<option>${esc(e.message)}</option>`; });
    if (sel) sel.onchange = () => J("/api/vtuber/sms/sender", { sid: sel.value }).then(r => { q('[data-r="sndmsg"]').innerHTML = `<span class="lt-ok">✓ now texting from ${esc(r.sender)}</span>`; check(); loadNums(); }).catch(e => alert(e.message));
    loadNums();
    load(); setInterval(load, 4000); check().catch(() => {});
  }
  const boot = () => document.querySelectorAll("[data-lumi-texting]").forEach(el => { if (!el.dataset.ltMounted) { el.dataset.ltMounted = 1; mount(el); } });
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot); else boot();
  window.LumiTexting = { boot };
})();
