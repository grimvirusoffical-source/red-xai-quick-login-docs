/* Lumi Connect UI. Native Electron IPC is the only account/configuration channel. */
"use strict";
(function () {
  const byId = id => document.getElementById(id);
  const bridge = window.toxic?.lumiConnect;
  const controls = ["lcAccount", "lcSignIn", "lcModels", "lcDisconnect", "lcModel", "lcMode", "lcCloudConsent", "lcPlanConsent", "lcShareHistory", "lcShareMemory", "lcSave"];
  let current = { active_account: "", connected: false, accounts: [], settings: {} };
  let catalog = [], catalogAccount = "", busy = "", revision = 0;
  const localDesktop = () => !!bridge && (typeof SERVER === "undefined" || SERVER === location.origin);
  const note = text => { byId("lcStatus").textContent = text; };
  const option = (label, value) => { const el = document.createElement("option"); el.textContent = label; el.value = value; return el; };

  function renderModels() {
    byId("lcModel").replaceChildren(option(catalog.length ? "Choose a ChatGPT plan model" : "Load eligible models for this account", ""),
      ...catalog.map(model => option(model.display_name || model.slug, model.slug)));
    if (catalog.some(model => model.slug === current.settings.connect_model)) byId("lcModel").value = current.settings.connect_model;
  }
  function enabled() {
    const native = localDesktop();
    byId("lcControls").disabled = !native;
    for (const id of controls) byId(id).disabled = !native || !!busy;
    const selected = byId("lcAccount").value === current.active_account && current.connected;
    byId("lcModels").disabled = !native || !!busy || !selected;
    byId("lcDisconnect").disabled = !native || !!busy || !selected;
    byId("lcModel").disabled = !native || !!busy || !selected || catalogAccount !== current.active_account || !catalog.length;
    byId("lcCancel").disabled = !native || busy !== "signIn";
    byId("chatConnect").disabled = !native || !!busy;
    if (!native) byId("chatConnect").checked = false;
  }
  function routeBadge() {
    if (!byId("chatConnect").checked || !localDesktop()) {
      byId("chatProvider").textContent = "Local Lumi";
      byId("chatManageUsage").hidden = true;
      return;
    }
    const mode = current.settings.connect_mode || "local_only";
    byId("chatProvider").textContent = {
      local_only: "Local Lumi · Lumi Connect",
      local_first: "Local first · ChatGPT plan backup enabled",
      backup: "Using ChatGPT plan",
    }[mode] || "Lumi Connect";
    byId("chatManageUsage").hidden = mode === "local_only";
  }
  function applyStatus(result) {
    if (current.active_account !== result.active_account || !result.connected) { catalog = []; catalogAccount = ""; }
    current = result;
    byId("lcAccount").replaceChildren(
      ...current.accounts.map(account => option(account.label + (account.connected ? "" : " (sign-in required)"), account.id)),
      option("Add another ChatGPT account…", ""),
    );
    byId("lcAccount").value = current.active_account || "";
    byId("lcMode").value = current.settings.connect_mode || "local_only";
    for (const [id, key] of [["lcCloudConsent", "connect_cloud_consent"], ["lcPlanConsent", "connect_plan_consent"],
      ["lcShareHistory", "connect_share_history"], ["lcShareMemory", "connect_share_memory"]]) byId(id).checked = current.settings[key] === true;
    renderModels();
    routeBadge();
    enabled();
    if (result.welcome_required && !byId("lcWelcome").open) byId("lcWelcome").showModal();
  }
  async function refreshStatus(preserveMessage = "") {
    if (!localDesktop() || busy) return;
    busy = "status"; enabled();
    try {
      const response = await bridge.status();
      if (!response.ok) throw new Error(response.error);
      applyStatus(response.result);
      note(preserveMessage || response.result.warning || (current.connected ? "Account connected. Load models to choose an eligible model." : "Local only. No ChatGPT account connected."));
    } catch (error) {
      catalog = []; catalogAccount = "";
      current = { active_account: "", connected: false, accounts: [], settings: {} };
      renderModels(); note(preserveMessage || error.message);
    } finally { busy = ""; enabled(); }
  }
  async function act(method, argument, message) {
    if (!localDesktop() || busy) return;
    const operationRevision = ++revision, account = current.active_account;
    busy = method; enabled(); note(message);
    let errorMessage = "";
    try {
      const response = await bridge[method](argument);
      if (!response.ok) throw new Error(response.error || "Lumi Connect could not complete this action.");
      if (operationRevision !== revision) return;
      if (method === "listModels") {
        if (account !== current.active_account || byId("lcAccount").value !== account) {
          catalog = []; catalogAccount = ""; renderModels(); note("Account changed. Load models again."); return;
        }
        catalog = response.result;
        catalogAccount = account;
        renderModels();
        note(catalog.length ? "Eligible models loaded. Choose a model and route, then save." : "No eligible models were returned for this account.");
      } else {
        if (["signIn", "selectAccount", "disconnect"].includes(method)) { catalog = []; catalogAccount = ""; }
        applyStatus(response.result);
        note(response.result.warning || (method === "configure" ? "Lumi Connect settings saved. Enable Use Lumi Connect route in main Chat when you want to use it."
          : current.connected ? "Account connected. Load models to choose an eligible model." : "Disconnected. Lumi stays local."));
      }
    } catch (error) { errorMessage = error.message; note(errorMessage); }
    finally { busy = ""; enabled(); }
    // A failed refresh/inference may invalidate the session; reread safe local status.
    if (errorMessage) await refreshStatus(errorMessage);
  }

  byId("lcSignIn").onclick = () => act("signIn", byId("lcAccount").value || null, "A private window is open. Finish sign-in there. You can cancel here.");
  byId("lcCancel").onclick = async () => {
    if (busy !== "signIn") return;
    byId("lcCancel").disabled = true;
    try { const response = await bridge.cancel(); if (!response.ok) throw new Error(response.error); note("Cancelling sign-in… You can close the browser sign-in tab."); }
    catch (_) { note("Could not cancel sign-in. Close LumiAI to stop the native sign-in process."); }
  };
  byId("lcModels").onclick = () => act("listModels", current.active_account, "Loading models available to this account…");
  byId("lcDisconnect").onclick = () => act("disconnect", current.active_account, "Disconnecting this account…");
  byId("lcAccount").onchange = () => {
    if (busy) return;
    revision++; catalog = []; catalogAccount = ""; renderModels(); enabled();
    const account = byId("lcAccount").value;
    if (account && account !== current.active_account) act("selectAccount", account, "Switching ChatGPT account…");
    else if (!account) note("Choose Continue with ChatGPT to add another account.");
  };
  byId("lcSave").onclick = () => {
    const mode = byId("lcMode").value;
    if (mode !== "local_only") {
      if (!byId("lcCloudConsent").checked || !byId("lcPlanConsent").checked) return note("Enable cloud requests and ChatGPT plan consent before choosing a backup route.");
      if (!current.connected || byId("lcAccount").value !== current.active_account) return note("Connect or select the ChatGPT account you want to use first.");
      if (catalogAccount !== current.active_account || !catalog.some(model => model.slug === byId("lcModel").value)) return note("Load models for this account and choose an eligible model first.");
    }
    act("configure", {
      connect_mode: mode, connect_model: byId("lcModel").value || (catalogAccount ? "" : current.settings.connect_model || ""),
      connect_account_id: byId("lcPlanConsent").checked ? current.active_account : "",
      connect_cloud_consent: byId("lcCloudConsent").checked, connect_plan_consent: byId("lcPlanConsent").checked,
      connect_share_history: byId("lcShareHistory").checked, connect_share_memory: byId("lcShareMemory").checked,
    }, "Saving Lumi Connect settings…");
  };
  const dismissWelcome = async () => {
    try { const result = await bridge.acknowledgeWelcome(); if (!result.ok) throw new Error(result.error); byId("lcWelcome").close(); }
    catch (_) { note("The welcome preference could not be saved. You can close this message and continue."); byId("lcWelcome").close(); }
  };
  byId("lcGotIt").onclick = dismissWelcome;
  byId("lcWelcome").addEventListener("cancel", event => { event.preventDefault(); dismissWelcome(); });
  byId("chatConnect").onchange = routeBadge;
  for (const id of ["lcManageUsage", "chatManageUsage"]) byId(id).onclick = event => {
    if (localDesktop()) { event.preventDefault(); bridge.manageUsage().then(result => { if (!result.ok) note(result.error); }); }
  };
  window.lumiConnectChatEnabled = () => localDesktop() && byId("chatConnect").checked;
  window.lumiConnectChatResult = result => {
    if (!result?.provider_label) return;
    byId("chatProvider").textContent = result.provider_label + (result.model ? " · " + result.model : "");
    byId("chatManageUsage").hidden = result.provider_label !== "Using ChatGPT plan";
  };
  window.lumiConnectChatError = message => {
    if (/ChatGPT plan usage|usage.limit/i.test(String(message))) {
      byId("chatProvider").textContent = "ChatGPT plan usage unavailable";
      byId("chatManageUsage").hidden = false;
    }
  };
  const previousTab = window.lumiTab;
  window.lumiTab = tab => { previousTab?.(tab); if (tab === "settings") refreshStatus(); if (tab === "chat") { enabled(); routeBadge(); } };
  if (bridge) byId("lcNativeNote").textContent = "Sign-in opens a private window of your default browser. Complete the secure OpenAI sign-in yourself. Your credentials stay in native OS-protected storage.";
  enabled();
  if (localDesktop()) refreshStatus();
})();
