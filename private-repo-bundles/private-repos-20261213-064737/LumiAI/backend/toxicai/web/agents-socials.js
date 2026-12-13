/* Lumi 0.5.0: per-agent Socials tab, Outreach review list and the social Approvals queue.
   Panels show instantly (no fade): the macOS Electron first-frame bug made faded buttons look missing. */
(function () {
  "use strict";
  const $ = s => document.querySelector(s), $$ = s => [...document.querySelectorAll(s)];
  const esc = x => String(x ?? "").replace(/[&<>"]/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;"}[c]));
  async function api(path, opts) {
    const r = await fetch(path, {cache: "no-store", headers: {"Content-Type": "application/json"}, ...opts});
    const j = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(j.detail || r.statusText);
    return j;
  }
  const STATUS = {off: "off", not_signed_up: "not signed up", signup_opened: "sign-up open", needs_human: "needs you",
                  active: "active"};
  const SUBS = {patreon: "Patreon", onlyfans: "OnlyFans", twitch_subs: "Twitch subs", x_subs: "X subs",
                youtube_members: "YT members", kofi: "Ko-fi", bmc: "BMC"};
  let current = null, agents = [];

  // ---------- views ----------
  function show(view) {
    $$("#viewtabs button").forEach(b => b.classList.toggle("on", b.dataset.view === view));
    $("main.ag").hidden = view !== "agents";
    $("#view-outreach").hidden = view !== "outreach";
    $("#view-approvals").hidden = view !== "approvals";
    if (view === "outreach") loadOutreach();
    if (view === "approvals") loadApprovals();
    history.replaceState(null, "", view === "agents" ? location.pathname : "#" + view);
  }
  $$("#viewtabs button").forEach(b => b.onclick = () => show(b.dataset.view));

  function dtab(which) {
    $$(".dtabs button").forEach(b => b.classList.toggle("on", b.dataset.dtab === which));
    $("#paneLog").hidden = which !== "log";
    $("#paneSocials").hidden = which !== "socials";
    if (which === "socials" && window.LUMI_SELECTED) loadSocials(window.LUMI_SELECTED());
  }
  $$(".dtabs button").forEach(b => b.onclick = () => dtab(b.dataset.dtab));

  // ---------- Socials tab ----------
  async function loadSocials(aid) {
    if (!aid) return;
    const d = await api(`/api/socials/${aid}`);
    current = d;
    $("#spName").value = d.display_name || "";
    $("#spHandle").value = d.handle || "";
    $("#spBio").value = d.bio || "";
    $("#spAvatar").value = d.avatar || "";
    $("#spAuto").checked = !!d.auto_approve_posts;
    $("#spSites").innerHTML = Object.entries(d.sites).map(([k, s]) => `
      <div class="site ${s.enabled ? "on" : ""}" data-site="${k}">
        <label class="sw"><input type="checkbox" data-en="${k}" ${s.enabled ? "checked" : ""}> <b>${esc(s.name)}</b></label>
        <span class="pill ${s.status === "active" ? "running" : s.status === "needs_human" ? "queued" : "idle"}">${esc(STATUS[s.status] || s.status)}${s.needs ? " · " + esc(s.needs) : ""}</span>
        <div class="hint">${s.ai_label_info ? "AI label: " + esc(s.ai_label_info.label) + " (" + esc(s.ai_label) + ")" : "no AI label on this site (bio says it)"}${s.has_login ? " · login in Keychain" : ""}</div>
        <div class="row">${s.enabled && s.status !== "active" ? `
          <button data-signup="${k}" data-mode="private">Sign up in private window</button>
          <button data-signup="${k}" data-mode="agent">Let the agent sign up</button>
          <button data-done="${k}">I finished sign-up</button>` : ""}
          ${s.status === "active" && s.profile_url ? `<a class="hint" href="${esc(s.profile_url)}" target="_blank" rel="noopener">${esc(s.profile_url)}</a>` : ""}</div>
      </div>`).join("");
    $$("[data-signup]").forEach(b => b.onclick = async () => {
      $("#spMsg").textContent = "Opening…";
      try {
        const r = await api(`/api/socials/${aid}/${b.dataset.signup}/signup`, {method: "POST", body: JSON.stringify({mode: b.dataset.mode})});
        $("#spMsg").textContent = r.kind === "human_step" ? "Paused: " + r.text + " (see Approvals)" :
          r.mode ? `Opened in a ${r.mode} window${r.browser ? " of " + r.browser : ""}. Never your own profile.` : "Signed up.";
      } catch (e) { $("#spMsg").textContent = e.message; }
      loadSocials(aid);
    });
    $$("[data-done]").forEach(b => b.onclick = async () => {
      await api(`/api/socials/${aid}/${b.dataset.done}/done`, {method: "POST"}); loadSocials(aid);
    });
    $("#spActivity").innerHTML = (d.activity || []).slice().reverse().map(l =>
      `<div><span class="t">${new Date((l.t || 0) * 1000).toLocaleString([], {month: "short", day: "numeric", hour: "numeric", minute: "2-digit"})}</span> ${esc(l.platform || "")} · ${esc(l.action || "")}${l.kind ? " · " + esc(l.kind) : ""}${l.text ? " · " + esc(l.text.slice(0, 90)) : ""}</div>`
    ).join("") || `<div class="hint">No social activity yet.</div>`;
  }

  $("#spSave").onclick = async () => {
    if (!current) return;
    const sites = {};
    $$("[data-en]").forEach(i => sites[i.dataset.en] = {enabled: i.checked});
    try {
      await api(`/api/socials/${current.agent_id}`, {method: "PUT", body: JSON.stringify({
        display_name: $("#spName").value, handle: $("#spHandle").value, bio: $("#spBio").value,
        avatar: $("#spAvatar").value, auto_approve_posts: $("#spAuto").checked, sites})});
      $("#spMsg").textContent = "Saved.";
    } catch (e) { $("#spMsg").textContent = e.message; }
    loadSocials(current.agent_id);
  };
  $("#spAuto").onchange = e => {
    if (e.target.checked && !confirm("Let this agent post and reply without asking? DMs, going live and each account's first post still ask you.")) e.target.checked = false;
  };

  // ---------- Approvals ----------
  async function loadApprovals() {
    const d = await api("/api/social-approvals");
    const n = d.pending.length;
    $("#apcount").textContent = n ? String(n) : "";
    $("#saList").innerHTML = n ? d.pending.map(it => `
      <div class="card ap" style="margin:0 0 10px">
        <div class="row" style="margin:0"><b>${esc(it.kind_label)}</b><span class="hint">${esc(it.platform)} · agent «${esc(it.agent)}» · ${esc(it.reason)}</span></div>
        ${it.meta && it.meta.who ? `<div class="hint">To ${esc(it.meta.who)} · ${esc(it.meta.reason || "")}</div>` : ""}
        ${it.target ? `<div class="hint">${esc(it.target)}</div>` : ""}
        ${it.kind === "human_step" ? `<div>${esc(it.text)}</div>` : `<textarea data-txt="${it.id}" style="min-height:150px">${esc(it.text)}</textarea>`}
        <div class="row"><button class="primary" data-sa="${it.id}" data-ok="1">${it.kind === "human_step" ? "Done" : "Approve"}</button>
          <button data-sa="${it.id}" data-ok="0">Deny</button></div>
      </div>`).join("") : `<div class="hint">Nothing waiting for you.</div>`;
    $$("[data-sa]").forEach(b => b.onclick = async () => {
      const t = $(`[data-txt="${b.dataset.sa}"]`);
      try {
        await api(`/api/social-approvals/${b.dataset.sa}`, {method: "POST", body: JSON.stringify({
          approve: b.dataset.ok === "1", text: t ? t.value : null})});
      } catch (e) { alert(e.message); }
      loadApprovals();
    });
    $("#saRecent").innerHTML = d.recent.filter(i => !["pending", "needs_human"].includes(i.status)).slice(0, 20).map(i =>
      `<div><span class="t">${esc(i.status)}</span> ${esc(i.kind_label)} · ${esc(i.platform)} · «${esc(i.agent)}» ${esc((i.text || i.target || "").slice(0, 80))}</div>`
    ).join("") || `<div class="hint">No history yet.</div>`;
  }
  $("#saRefresh").onclick = loadApprovals;

  // ---------- Outreach ----------
  async function loadOutreach() {
    const [d, ag] = await Promise.all([api("/api/outreach"), api("/api/agents")]);
    agents = ag.agents || [];
    const s = d.settings;
    $("#orInvite").value = s.invite_url || "";
    $("#orMusicians").checked = !!s.include_musicians;
    $("#orCap").value = s.daily_cap;
    $("#orFollowups").checked = !!s.followups_enabled;
    $("#orAgent").innerHTML = agents.map(a => `<option value="${esc(a.id)}">${esc(a.name)}</option>`).join("");
    $("#orStats").textContent = `${d.candidates.length} in review · ${d.dnc_count} on do-not-contact · cap ${s.daily_cap}/day per account`;
    $("#orList").innerHTML = d.candidates.length ? `<table class="ortable"><thead><tr><th>Profile</th><th>Platform</th>
      <th>Why</th><th>Public subs</th><th>Status</th><th></th></tr></thead><tbody>` + d.candidates.map(c => `
      <tr data-c="${c.id}">
        <td><a href="${esc(c.url)}" target="_blank" rel="noopener">${esc(c.display_name)}</a><div class="hint">@${esc(c.handle)}</div></td>
        <td>${esc(c.platform)}${(c.also_on || []).length ? `<div class="hint">also ${esc(c.also_on.join(", "))}</div>` : ""}</td>
        <td>${(c.sub_platforms || []).map(k => `<span class="pill">${esc(SUBS[k] || k)}</span>`).join(" ")}${c.musician ? ' <span class="pill music">musician</span>' : ""}<div class="hint">${esc(c.reason)}</div></td>
        <td>${c.sub_estimate ? esc(c.sub_estimate.count.toLocaleString()) + " " + esc(c.sub_estimate.what) : '<span class="hint">not shown</span>'}</td>
        <td><span class="pill ${c.dnc ? "error" : c.status === "invited" ? "running" : "idle"}">${esc(c.dnc ? "do not contact" : c.status)}</span></td>
        <td class="acts">${c.dnc ? "" : c.status === "new" || c.status === "rejected" ? `<button data-person="${c.id}" data-ok="1">Approve person</button><button data-person="${c.id}" data-ok="0">Skip</button>`
          : c.status === "approved" && !c.contacted ? `<button data-draft="${c.id}">Draft invite</button>`
          : ["invited", "followed_up", "replied"].includes(c.status) ? `<button data-resp="${c.id}" data-k="replied">Replied</button><button data-resp="${c.id}" data-k="declined">Declined</button><button data-resp="${c.id}" data-k="stop">Said stop</button>` : ""}</td>
      </tr>`).join("") + "</tbody></table>" : `<div class="hint">No creators yet. Press Find creators, or an agent adds them while browsing.</div>`;
    $$("[data-person]").forEach(b => b.onclick = async () => {
      await api(`/api/outreach/${b.dataset.person}/person`, {method: "POST", body: JSON.stringify({approve: b.dataset.ok === "1"})});
      loadOutreach();
    });
    $$("[data-resp]").forEach(b => b.onclick = async () => {
      if (b.dataset.k !== "replied" && !confirm("Add them to the permanent do-not-contact list?")) return;
      await api(`/api/outreach/${b.dataset.resp}/response`, {method: "POST", body: JSON.stringify({kind: b.dataset.k})});
      loadOutreach();
    });
    $$("[data-draft]").forEach(b => b.onclick = () => {
      const c = d.candidates.find(x => x.id === b.dataset.draft);
      $("#orDraftFor").textContent = `${c.display_name} (@${c.handle}) · ${c.reason}`;
      $("#orDraftText").value = `Hey ${c.display_name}, `;
      $("#orDraft").dataset.c = c.id;
      $("#orDraft").hidden = false;
      $("#orDraftText").focus();
    });
  }
  $("#orSave").onclick = async () => {
    try {
      await api("/api/outreach/settings", {method: "PUT", body: JSON.stringify({invite_url: $("#orInvite").value,
        include_musicians: $("#orMusicians").checked, daily_cap: +$("#orCap").value, followups_enabled: $("#orFollowups").checked})});
      $("#orMsg").textContent = "Saved.";
    } catch (e) { $("#orMsg").textContent = e.message; }
    loadOutreach();
  };
  $("#orDiscover").onclick = async () => {
    $("#orMsg").textContent = "Searching public pages…";
    try {
      const r = await api("/api/outreach/discover", {method: "POST", body: JSON.stringify({agent: $("#orAgent").value})});
      $("#orMsg").textContent = `Added ${r.added.length} (checked ${r.checked} public pages).`;
    } catch (e) { $("#orMsg").textContent = e.message; }
    loadOutreach();
  };
  $("#orDraftSend").onclick = async () => {
    try {
      await api(`/api/outreach/${$("#orDraft").dataset.c}/draft`, {method: "POST", body: JSON.stringify({
        agent: $("#orAgent").value, platform: $("#orPlatform").value, text: $("#orDraftText").value})});
      $("#orDraft").hidden = true;
      $("#orMsg").textContent = "Draft is in Approvals. Nothing is sent until you approve it there.";
    } catch (e) { $("#orMsg").textContent = e.message; }
    loadOutreach(); loadApprovals();
  };
  $("#orDraftCancel").onclick = () => { $("#orDraft").hidden = true; };

  window.LUMI_SOCIALS = {loadedFor: () => current && current.agent_id, loadSocials, loadApprovals, loadOutreach, show, dtab};
  const start = (location.hash || "").slice(1);
  if (["outreach", "approvals"].includes(start)) show(start);
  loadApprovals().catch(() => {});
  setInterval(() => { if (!$("#view-approvals").hidden || !$("main.ag").hidden) loadApprovals().catch(() => {}); }, 8000);
})();
