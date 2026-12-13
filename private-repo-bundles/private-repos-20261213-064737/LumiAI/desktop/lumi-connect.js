"use strict";
// Native-only OAuth bridge. Never expose tokens, arbitrary commands, or HTTP auth routes.
const path = require("path");
const http = require("http");
const USAGE_URL = "https://chatgpt.com/settings/usage";
const ACTIONS = new Set(["status", "sign_in", "select_account", "list_models", "disconnect", "configure"]);
const BOOLS = ["connect_plan_consent", "connect_cloud_consent", "connect_share_memory", "connect_share_history"];
const SETTINGS = ["connect_mode", "connect_model", "connect_account_id", ...BOOLS];
const FAILURE = "Lumi Connect could not complete this action. Check the local runtime and OS credential storage, then try again.";

function trustedSender(event, window, port) {
  if (!window || window.isDestroyed() || !port || event.sender !== window.webContents ||
      !event.senderFrame || event.senderFrame !== window.webContents.mainFrame) return false;
  try {
    const url = new URL(event.senderFrame.url);
    return url.origin === `http://127.0.0.1:${port}` && url.pathname === "/" && !url.username && !url.password;
  } catch (_) { return false; }
}

function accountId(value, nullable = false) {
  if (nullable && (value === null || value === undefined || value === "")) return null;
  if (typeof value !== "string" || !/^[a-zA-Z0-9_-]{1,64}$/.test(value)) throw new Error("Choose a saved ChatGPT account.");
  return value;
}

function validatedSettings(value) {
  if (!value || typeof value !== "object" || Array.isArray(value) || Object.keys(value).some(k => !SETTINGS.includes(k)))
    throw new Error("Invalid Lumi Connect settings.");
  if (!["local_only", "local_first", "backup"].includes(value.connect_mode) ||
      typeof value.connect_model !== "string" || value.connect_model.length > 200 ||
      BOOLS.some(k => typeof value[k] !== "boolean")) throw new Error("Invalid Lumi Connect settings.");
  return { connect_mode: value.connect_mode, connect_model: value.connect_model,
    connect_account_id: accountId(value.connect_account_id, true) || "",
    ...Object.fromEntries(BOOLS.map(k => [k, value[k]])) };
}

function publicStatus(value) {
  if (!value || typeof value !== "object") throw new Error(FAILURE);
  const accounts = (Array.isArray(value.accounts) ? value.accounts : []).slice(0, 100).map(a => ({
    id: accountId(a.id), label: String(a.label || "ChatGPT account").slice(0, 200), connected: a.connected === true,
  }));
  const source = value.settings || {};
  const settings = {
    connect_mode: ["local_only", "local_first", "backup"].includes(source.connect_mode) ? source.connect_mode : "local_only",
    connect_model: typeof source.connect_model === "string" ? source.connect_model.slice(0, 200) : "",
    connect_account_id: accountId(source.connect_account_id, true) || "",
    ...Object.fromEntries(BOOLS.map(k => [k, source[k] === true])),
  };
  return { active_account: accountId(value.active_account, true) || "", accounts, connected: value.connected === true,
    settings, ...(typeof value.warning === "string" ? { warning: value.warning.slice(0, 1000) } : {}) };
}

function publicModels(value) {
  if (!Array.isArray(value)) throw new Error(FAILURE);
  return value.slice(0, 500).filter(m => m && typeof m.slug === "string" && m.slug.length > 0 && m.slug.length <= 200)
    .map(m => ({ slug: m.slug, display_name: String(m.display_name || m.slug).slice(0, 200) }));
}

function validatedRequest(payload) {
  if (!payload || typeof payload !== "object" || Array.isArray(payload) ||
      Object.keys(payload).some(key => !["method", "path", "body"].includes(key))) throw new Error("Invalid native request.");
  const method = payload?.method || "GET", route = payload?.path;
  if (typeof route !== "string" || !["GET", "POST"].includes(method)) throw new Error("Invalid native request.");
  if (method === "GET" && payload.body === undefined && (/^\/api\/chat\/history(?:\?limit=[1-9][0-9]{0,2})?$/.test(route) ||
      route === "/api/jobs" || /^\/api\/jobs\/[a-zA-Z0-9_-]{1,64}$/.test(route))) return { method, path: route };
  if (method === "POST" && /^\/api\/jobs\/[a-zA-Z0-9_-]{1,64}\/cancel$/.test(route)) return { method, path: route, body: {} };
  const body = payload?.body;
  if (method !== "POST" || route !== "/api/chat" || !body || typeof body !== "object" || Array.isArray(body) ||
      Object.keys(body).some(key => !["prompt", "use_rag", "model", "lumi_connect"].includes(key)) ||
      typeof body.prompt !== "string" || body.prompt.length > 100000 ||
      (body.model !== undefined && (typeof body.model !== "string" || body.model.length > 512)) ||
      (body.use_rag !== undefined && typeof body.use_rag !== "boolean") ||
      (body.lumi_connect !== undefined && typeof body.lumi_connect !== "boolean")) throw new Error("Invalid native chat request.");
  return { method, path: route, body };
}

function createConnectBridge({ spawn, fs, shell, python, backend, home, getWindow, getPort,
                               capability, requestHttp = http.request,
                               environment = process.env, setTimer = setTimeout, clearTimer = clearTimeout }) {
  let pending = null;
  const marker = path.join(home, "lumi-connect-ui.json");
  const welcomeSeen = () => { try { return JSON.parse(fs.readFileSync(marker, "utf8")).welcome_seen === true; } catch (_) { return false; } };
  const withWelcome = result => ({ ...publicStatus(result), welcome_required: result.connected === true && !welcomeSeen() });

  function cancel() {
    if (!pending || pending.action !== "sign_in") return false;
    try { pending.child.stdin.write(JSON.stringify({ cancel: true }) + "\n"); } catch (_) { pending.child.kill(); }
    return true;
  }
  function stop() {
    if (pending) { cancel(); pending.child.kill(); }
  }
  function nativeRequest(input) {
    const request = validatedRequest(input);
    if (typeof capability !== "string" || capability.length < 32) throw new Error(FAILURE);
    const port = getPort(), body = request.body === undefined ? null : JSON.stringify(request.body);
    return new Promise(resolve => {
      let settled = false;
      const finish = result => { if (!settled) { settled = true; resolve(result); } };
      let req;
      try {
        req = requestHttp({ hostname: "127.0.0.1", port, method: request.method, path: request.path,
          timeout: 30000, headers: { "X-Lumi-Connect-Native": capability,
            ...(body === null ? {} : { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(body) }) } }, response => {
          let result = "";
          response.on("data", data => {
            result += data.toString();
            if (result.length > 8 * 1024 * 1024) { req.destroy(); finish({ ok: false, error: "The local response was too large." }); }
          });
          response.on("error", () => finish({ ok: false, error: "The local Lumi response was interrupted." }));
          response.on("end", () => {
            try {
              const data = JSON.parse(result);
              finish(response.statusCode >= 200 && response.statusCode < 300 ? { ok: true, result: data }
                : { ok: false, error: typeof data.detail === "string" ? data.detail : "The local Lumi request failed." });
            } catch (_) { finish({ ok: false, error: "The local Lumi response could not be read." }); }
          });
        });
        req.on("error", () => finish({ ok: false, error: "The local Lumi engine could not be reached." }));
        req.on("timeout", () => { req.destroy(); finish({ ok: false, error: "The local Lumi request timed out. No request was retried." }); });
        req.end(body || undefined);
      } catch (_) { finish({ ok: false, error: "The local Lumi engine could not be reached." }); }
    });
  }
  function run(request) {
    if (pending) return Promise.resolve({ ok: false, error: "A Lumi Connect action is already running. Finish or cancel it first." });
    return new Promise(resolve => {
      let child;
      try {
        child = spawn(python, ["-m", "toxicai.lumi_connect_cli", "--home", home], {
          cwd: backend, windowsHide: true, stdio: ["pipe", "pipe", "pipe"],
          env: { ...environment, PYTHONPATH: backend, PYTHONUNBUFFERED: "1" },
        });
      } catch (_) { resolve({ ok: false, error: FAILURE }); return; }
      const operation = { child, action: request.action, timer: null };
      pending = operation;
      let output = "", finished = false;
      const finish = response => {
        if (finished) return;
        finished = true;
        clearTimer(operation.timer);
        if (pending === operation) pending = null;
        resolve(response);
      };
      operation.timer = setTimer(() => {
        child.kill();
        finish({ ok: false, error: "Lumi Connect timed out. No request was retried. Check your connection and try again." });
      }, request.action === "sign_in" ? 360000 : 180000);
      child.stdout.on("data", chunk => {
        output += chunk.toString();
        if (output.length > 2 * 1024 * 1024) { child.kill(); finish({ ok: false, error: FAILURE }); }
      });
      // Python's safe JSON envelope is the only output accepted; never log OAuth stderr.
      child.stderr.on("data", () => {});
      for (const stream of [child.stdin, child.stdout, child.stderr]) stream.on("error", () => { child.kill(); finish({ ok: false, error: FAILURE }); });
      child.on("error", () => finish({ ok: false, error: FAILURE }));
      child.on("close", code => {
        if (finished) return;
        try {
          const reply = JSON.parse(output.trim());
          if (code !== 0 || reply.ok !== true) {
            finish({ ok: false, error: typeof reply.error === "string" ? reply.error.slice(0, 1000) : FAILURE });
            return;
          }
          finish({ ok: true, result: request.action === "list_models" ? publicModels(reply.result) : withWelcome(reply.result) });
        } catch (_) { finish({ ok: false, error: FAILURE }); }
      });
      try { child.stdin.write(JSON.stringify(request) + "\n"); } catch (_) { child.kill(); finish({ ok: false, error: FAILURE }); }
    });
  }

  async function invoke(event, action, payload = {}) {
    if (!trustedSender(event, getWindow(), getPort())) return { ok: false, error: "Open Lumi Connect in the native LumiAI app on this computer." };
    try {
      if (action === "request") return await nativeRequest(payload);
      if (action === "cancel") return { ok: true, result: { cancelling: cancel() } };
      if (action === "manage_usage") { await shell.openExternal(USAGE_URL); return { ok: true, result: {} }; }
      if (action === "acknowledge_welcome") {
        fs.writeFileSync(marker, JSON.stringify({ welcome_seen: true }) + "\n", { mode: 0o600 });
        return { ok: true, result: {} };
      }
      if (!ACTIONS.has(action) || !payload || typeof payload !== "object" || Array.isArray(payload))
        return { ok: false, error: "Unknown Lumi Connect action." };
      const request = { action };
      if (action === "sign_in") request.account_id = accountId(payload.account_id, true);
      if (["select_account", "list_models", "disconnect"].includes(action)) request.account_id = accountId(payload.account_id);
      if (action === "configure") request.settings = validatedSettings(payload.settings);
      return await run(request);
    } catch (_) { return { ok: false, error: FAILURE }; }
  }
  return { invoke, cancel, stop };
}
module.exports = { USAGE_URL, trustedSender, validatedSettings, validatedRequest, publicStatus, publicModels, createConnectBridge };
