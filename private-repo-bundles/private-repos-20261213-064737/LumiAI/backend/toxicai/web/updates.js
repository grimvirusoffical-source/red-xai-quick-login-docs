/* Settings → Updates. Talks only to /api/updates; the token never comes back from the server. */
"use strict";
(function () {
  const warn = $("#updTokenWarn"), pill = $("#updVersionPill"), state = $("#updTokenState");
  const line = $("#updStatusLine"), notes = $("#updNotes");

  const pretty = text => String(text || "").replace(/^(UpdateError|ChecksumError|BusyError):\s*/, "");

  async function post(path, body) {
    const headers = { "Content-Type": "application/json" };
    if (TOKEN) { headers["X-Lumi-Token"] = TOKEN; headers["X-Toxic-Token"] = TOKEN; }
    const r = await fetch(SERVER + path, { method: "POST", headers, body: JSON.stringify(body || {}) });
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const detail = typeof data.detail === "string" ? data.detail : (data.message || r.statusText);
      throw new Error(pretty(detail));
    }
    return data;
  }

  function render(s) {
    if (!s) return;
    pill.textContent = "v" + (s.current || "?");
    warn.classList.toggle("hidden", !!s.token_set);
    state.textContent = s.token_set ? "Saved in Keychain" : "No token";
    state.classList.toggle("ok", !!s.token_set);
    $("#updCheck").disabled = !s.token_set;
    $("#updClearToken").disabled = !s.token_set;
    line.textContent = s.status || "";
    const showNotes = !!(s.token_set && s.update_available && s.latest && s.latest.notes);
    notes.textContent = showNotes ? s.latest.notes : "";
    notes.classList.toggle("hidden", !showNotes);
  }

  async function loadUpdates() {
    try { render(await api("/api/updates")); }
    catch (e) { if (line && !line.textContent) line.textContent = e.message; }
  }
  window.loadUpdates = loadUpdates;

  $("#updSaveToken").onclick = async () => {
    const token = $("#updToken").value.trim();
    if (!token) { line.textContent = "Paste a token first."; return; }
    try {
      await jsonPost("/api/updates/token", { token }, "PUT");
      $("#updToken").value = "";
      render(await post("/api/updates/check", {}));
    } catch (e) { line.textContent = e.message; }
  };
  $("#updClearToken").onclick = async () => {
    if (!confirm("Remove the GitHub token from the Keychain?")) return;
    try {
      await jsonPost("/api/updates/token", { token: "" }, "PUT");
      loadUpdates();
    } catch (e) { line.textContent = e.message; }
  };
  $("#updCheck").onclick = async () => {
    if ($("#updCheck").disabled) return;
    line.textContent = "Checking…";
    try { render(await post("/api/updates/check", {})); }
    catch (e) { line.textContent = e.message; }
  };

  const prev = window.lumiTab;
  window.lumiTab = tab => { prev?.(tab); if (tab === "settings") loadUpdates(); };
  loadUpdates();
  setInterval(loadUpdates, 1500);
})();
