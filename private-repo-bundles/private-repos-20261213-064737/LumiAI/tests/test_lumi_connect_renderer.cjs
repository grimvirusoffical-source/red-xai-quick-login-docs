"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");
const script = fs.readFileSync(path.join(__dirname, "../backend/toxicai/web/lumi-connect.js"), "utf8");
const defaults = { connect_mode: "local_only", connect_model: "", connect_account_id: "", connect_cloud_consent: false,
  connect_plan_consent: false, connect_share_history: false, connect_share_memory: false };
const tick = () => new Promise(resolve => setImmediate(resolve));
function element() {
  return { value: "", checked: false, disabled: false, hidden: false, textContent: "", children: [], open: false, listeners: {},
    replaceChildren(...children) { this.children = children; this.value = children[0]?.value || ""; },
    addEventListener(name, handler) { this.listeners[name] = handler; }, showModal() { this.open = true; }, close() { this.open = false; } };
}
function setup({ native = true, remote = false, connected = false, overrides = {} } = {}) {
  const ids = ["lcAccount", "lcSignIn", "lcModels", "lcDisconnect", "lcModel", "lcMode", "lcCloudConsent", "lcPlanConsent", "lcShareHistory",
    "lcShareMemory", "lcSave", "lcStatus", "lcControls", "lcCancel", "chatConnect", "chatProvider", "chatManageUsage", "lcManageUsage", "lcNativeNote", "lcWelcome", "lcGotIt"];
  const elements = Object.fromEntries(ids.map(id => [id, element()]));
  let state = { active_account: connected ? "account_one" : "", connected,
    accounts: connected ? [{ id: "account_one", label: "Personal", connected: true }] : [], settings: { ...defaults }, welcome_required: false };
  const calls = [];
  const ok = result => ({ ok: true, result: structuredClone(result) });
  const bridge = {
    status: async () => ok(state), listModels: async id => { calls.push(["models", id]); return ok([{ slug: "eligible-only", display_name: "Eligible model" }]); },
    configure: async settings => { calls.push(["configure", settings]); state.settings = { ...settings }; return ok(state); },
    signIn: async id => { calls.push(["signIn", id]); state = { ...state, connected: true, active_account: "account_one", accounts: [{ id: "account_one", label: "Personal", connected: true }], welcome_required: true }; return ok(state); },
    selectAccount: async id => { calls.push(["select", id]); state = { ...state, active_account: id, settings: { ...defaults } }; return ok(state); },
    disconnect: async id => { calls.push(["disconnect", id]); state = { ...state, connected: false, active_account: "", settings: { ...defaults } }; return ok(state); },
    cancel: async () => { calls.push(["cancel"]); return ok({ cancelling: true }); },
    manageUsage: async () => { calls.push(["usage"]); return ok({}); },
    acknowledgeWelcome: async () => { calls.push(["welcome"]); state.welcome_required = false; return ok({}); },
    ...overrides,
  };
  const window = { toxic: native ? { lumiConnect: bridge } : undefined };
  const context = vm.createContext({ window, document: { getElementById: id => elements[id], createElement: () => element() },
    location: { origin: "http://127.0.0.1:7860" }, SERVER: remote ? "https://remote.test" : "http://127.0.0.1:7860" });
  vm.runInContext(script, context);
  return { elements, window, calls, bridge, state: () => state };
}

test("browser and remote-server views remain unable to configure or use Connect", async () => {
  for (const options of [{ native: false }, { remote: true }]) {
    const f = setup(options); await tick();
    assert.equal(f.elements.lcControls.disabled, true); assert.equal(f.elements.chatConnect.disabled, true);
    f.elements.chatConnect.checked = true; assert.equal(f.window.lumiConnectChatEnabled(), false);
    f.elements.lcSignIn.onclick(); await tick(); assert.equal(f.calls.length, 0);
  }
});
test("default native route and all sharing consents are off; models never invented", async () => {
  const f = setup({ connected: true }); await tick();
  assert.equal(f.elements.lcMode.value, "local_only"); assert.equal(f.elements.chatConnect.checked, false);
  for (const id of ["lcCloudConsent", "lcPlanConsent", "lcShareHistory", "lcShareMemory"]) assert.equal(f.elements[id].checked, false);
  assert.equal(f.elements.lcModel.disabled, true); assert.equal(f.elements.lcModel.children.length, 1);
  await f.elements.lcModels.onclick(); await tick();
  assert.deepEqual(f.elements.lcModel.children.map(item => item.value), ["", "eligible-only"]);
});
test("backup save requires separate consent and account catalog; binds account without sharing extras", async () => {
  const f = setup({ connected: true }); await tick(); f.elements.lcMode.value = "backup";
  f.elements.lcSave.onclick(); assert.equal(f.calls.length, 0); assert.match(f.elements.lcStatus.textContent, /consent/);
  f.elements.lcCloudConsent.checked = true; f.elements.lcPlanConsent.checked = true;
  f.elements.lcSave.onclick(); assert.equal(f.calls.length, 0); assert.match(f.elements.lcStatus.textContent, /Load models/);
  await f.elements.lcModels.onclick(); await tick(); f.elements.lcModel.value = "eligible-only";
  f.elements.lcSave.onclick(); await tick();
  const settings = f.calls.find(call => call[0] === "configure")[1];
  assert.equal(settings.connect_account_id, "account_one"); assert.equal(settings.connect_mode, "backup");
  assert.equal(settings.connect_share_history, false); assert.equal(settings.connect_share_memory, false);
  f.elements.chatConnect.checked = true; f.elements.chatConnect.onchange();
  assert.equal(f.elements.chatProvider.textContent, "Using ChatGPT plan"); assert.equal(f.elements.chatManageUsage.hidden, false);
});
test("repeated sign-in clicks share one flow and Cancel preserves safe status", async () => {
  let resolveSignIn; let starts = 0;
  const f = setup({ overrides: { signIn: () => { starts++; return new Promise(resolve => { resolveSignIn = resolve; }); } } });
  await tick(); f.elements.lcSignIn.onclick(); f.elements.lcSignIn.onclick();
  assert.equal(starts, 1); assert.equal(f.elements.lcSignIn.disabled, true); assert.equal(f.elements.lcCancel.disabled, false);
  await f.elements.lcCancel.onclick(); assert.equal(f.calls.filter(call => call[0] === "cancel").length, 1);
  resolveSignIn({ ok: false, error: "Sign-in cancelled." }); await tick(); await tick();
  assert.equal(f.elements.lcSignIn.disabled, false); assert.equal(f.elements.lcCancel.disabled, true);
  assert.equal(f.elements.lcStatus.textContent, "Sign-in cancelled.");
});
test("account switch discards old catalog and disconnect is bound to selected account", async () => {
  const f = setup({ connected: true }); await tick(); await f.elements.lcModels.onclick(); await tick();
  f.state().accounts.push({ id: "account_two", label: "Work", connected: true });
  f.elements.lcAccount.value = "account_two"; f.elements.lcAccount.onchange(); await tick();
  assert.equal(f.elements.lcModel.children.length, 1); assert.equal(f.elements.lcModel.disabled, true);
  assert.equal(f.elements.lcMode.value, "local_only");
  await f.elements.lcDisconnect.onclick(); await tick();
  assert.deepEqual(f.calls.find(call => call[0] === "disconnect"), ["disconnect", "account_two"]);
});
test("welcome dismissal persists acknowledgement and provider badge uses actual response", async () => {
  const f = setup(); await tick(); await f.elements.lcSignIn.onclick(); await tick(); assert.equal(f.elements.lcWelcome.open, true);
  let prevented = false; f.elements.lcWelcome.listeners.cancel({ preventDefault: () => { prevented = true; } }); await tick();
  assert.equal(prevented, true); assert.equal(f.elements.lcWelcome.open, false); assert.ok(f.calls.some(call => call[0] === "welcome"));
  f.window.lumiConnectChatResult({ provider_label: "Using ChatGPT plan", model: "eligible-only" });
  assert.equal(f.elements.chatProvider.textContent, "Using ChatGPT plan · eligible-only"); assert.equal(f.elements.chatManageUsage.hidden, false);
  f.window.lumiConnectChatResult({ provider_label: "Local Lumi", model: "local" }); assert.equal(f.elements.chatManageUsage.hidden, true);
  f.window.lumiConnectChatError("ChatGPT plan usage is unavailable"); assert.equal(f.elements.chatManageUsage.hidden, false);
});
