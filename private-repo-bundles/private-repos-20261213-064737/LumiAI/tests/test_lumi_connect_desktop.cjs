"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const { EventEmitter } = require("node:events");
const { createConnectBridge, trustedSender, validatedRequest, validatedSettings, publicStatus } = require("../desktop/lumi-connect");
const SETTINGS = { connect_mode: "local_only", connect_model: "", connect_account_id: "", connect_plan_consent: false,
  connect_cloud_consent: false, connect_share_history: false, connect_share_memory: false };
const STATUS = { active_account: "account_one", connected: true,
  accounts: [{ id: "account_one", label: "Personal", connected: true }], settings: SETTINGS };
function fixture() {
  const frame = { url: "http://127.0.0.1:7860/#settings" };
  const contents = { mainFrame: frame };
  const window = { webContents: contents, isDestroyed: () => false };
  const event = { sender: contents, senderFrame: frame };
  const spawns = [], timers = [], writes = [], files = [], opens = [], requests = [];
  const fs = { readFileSync: () => { throw new Error("not present"); }, writeFileSync: (...args) => files.push(args) };
  const spawn = (...args) => {
    const child = new EventEmitter();
    child.stdout = new EventEmitter(); child.stderr = new EventEmitter(); child.stdin = new EventEmitter();
    child.stdin.write = data => writes.push(data); child.kill = () => { child.killed = true; };
    spawns.push({ args, child }); return child;
  };
  const requestHttp = (options, callback) => {
    const req = new EventEmitter(); req.end = data => { req.body = data; }; req.destroy = () => { req.destroyed = true; };
    requests.push({ options, callback, req }); return req;
  };
  const bridge = createConnectBridge({ spawn, fs, shell: { openExternal: async url => opens.push(url) }, python: "/private/python", backend: "/private/backend",
    home: "/private/data", getWindow: () => window, getPort: () => 7860, capability: "test-capability-kept-main-only".repeat(2), requestHttp,
    environment: {}, setTimer: fn => { timers.push(fn); return timers.length; }, clearTimer: () => {} });
  return { bridge, event, frame, window, spawns, timers, writes, files, opens, requests, fs };
}
function finish(child, result = STATUS) { child.stdout.emit("data", Buffer.from(JSON.stringify({ ok: true, result }))); child.emit("close", 0); }
function httpFinish(item, status, result) { const response = new EventEmitter(); response.statusCode = status; item.callback(response);
  response.emit("data", Buffer.from(JSON.stringify(result))); response.emit("end"); }

test("trusted main root only; rejects iframe, sibling, bootstrap, remote and missing port", () => {
  const f = fixture(); assert.equal(trustedSender(f.event, f.window, 7860), true);
  assert.equal(trustedSender({ ...f.event, senderFrame: { url: f.frame.url } }, f.window, 7860), false);
  assert.equal(trustedSender({ ...f.event, sender: {} }, f.window, 7860), false);
  for (const url of ["file:///bootstrap.html", "http://evil.test:7860/", "http://127.0.0.1:9999/", "http://127.0.0.1:7860/vtuber", "http://user@127.0.0.1:7860/"]) {
    f.frame.url = url; assert.equal(trustedSender(f.event, f.window, 7860), false, url);
  }
  f.frame.url = "http://127.0.0.1:7860/"; assert.equal(trustedSender(f.event, f.window, null), false);
});
test("invalid sender and unknown action never spawn or make native request", async () => {
  const f = fixture();
  assert.equal((await f.bridge.invoke({ ...f.event, sender: {} }, "sign_in")).ok, false);
  assert.equal((await f.bridge.invoke(f.event, "execute", { command: "anything" })).ok, false);
  assert.equal(f.spawns.length, 0); assert.equal(f.requests.length, 0);
});
test("OAuth uses fixed subprocess and stdin; masks tokens, ignores stderr and repeated requests", async () => {
  const f = fixture(); const pending = f.bridge.invoke(f.event, "sign_in", { account_id: null });
  assert.deepEqual(f.spawns[0].args.slice(0, 2), ["/private/python", ["-m", "toxicai.lumi_connect_cli", "--home", "/private/data"]]);
  assert.deepEqual(JSON.parse(f.writes[0]), { action: "sign_in", account_id: null });
  assert.equal((await f.bridge.invoke(f.event, "status")).ok, false);
  f.spawns[0].child.stderr.emit("data", Buffer.from("secret-token-do-not-display"));
  finish(f.spawns[0].child, { ...STATUS, access_token: "secret-token", accounts: [{ ...STATUS.accounts[0], refresh_token: "secret-refresh" }] });
  const response = await pending; assert.equal(response.ok, true); assert.equal(response.result.welcome_required, true);
  assert.equal(JSON.stringify(response).includes("secret"), false);
});
test("cancel targets pending signin only and disconnect includes selected identity", async () => {
  const f = fixture(); const pending = f.bridge.invoke(f.event, "sign_in", { account_id: null });
  assert.equal((await f.bridge.invoke(f.event, "cancel")).result.cancelling, true);
  assert.deepEqual(JSON.parse(f.writes[1]), { cancel: true });
  finish(f.spawns[0].child); await pending;
  const disconnect = f.bridge.invoke(f.event, "disconnect", { account_id: "account_one" });
  assert.equal(JSON.parse(f.writes[2]).account_id, "account_one");
  assert.equal((await f.bridge.invoke(f.event, "cancel")).result.cancelling, false);
  finish(f.spawns[1].child); await disconnect;
});
test("timeout, malformed output and oversized output fail closed without automatic retry", async () => {
  for (const kind of ["timeout", "malformed", "oversize"]) {
    const f = fixture(); const pending = f.bridge.invoke(f.event, "status"); const child = f.spawns[0].child;
    if (kind === "timeout") f.timers[0]();
    if (kind === "malformed") { child.stdout.emit("data", Buffer.from("secret-unparseable")); child.emit("close", 0); }
    if (kind === "oversize") child.stdout.emit("data", Buffer.alloc(2 * 1024 * 1024 + 1, "a"));
    const response = await pending; assert.equal(response.ok, false); assert.equal(JSON.stringify(response).includes("secret-unparseable"), false);
    assert.equal(f.spawns.length, 1);
  }
});
test("configure enforces booleans, known fields and account IDs", () => {
  assert.deepEqual(validatedSettings(SETTINGS), SETTINGS);
  for (const input of [{ ...SETTINGS, connect_plan_consent: "true" }, { ...SETTINGS, access_token: "secret" },
    { ...SETTINGS, connect_account_id: "../other" }, { ...SETTINGS, connect_mode: "api-paid" }]) assert.throws(() => validatedSettings(input));
  const out = publicStatus({ ...STATUS, settings: { ...SETTINGS, access_token: "secret" } }); assert.equal(JSON.stringify(out).includes("secret"), false);
});
test("native requests allow only bounded chat/history/jobs routes; no host/header/URL injection", () => {
  for (const input of [{ method: "POST", path: "/api/chat", body: { prompt: "hello", lumi_connect: true } },
    { path: "/api/chat/history?limit=50" }, { path: "/api/jobs" }, { path: "/api/jobs/abcdef" },
    { method: "POST", path: "/api/jobs/abcdef/cancel", body: {} }]) assert.ok(validatedRequest(input));
  for (const input of [{ path: "https://evil.test/api/chat" }, { path: "/api/settings" }, { path: "/api/jobs/../settings" },
    { path: "/api/jobs/a?url=http://evil.test" }, { path: "/api/chat/history?limit=10&x=1" }, { method: "DELETE", path: "/api/jobs/a" },
    { path: "/api/jobs", headers: { "X-Lumi-Connect-Native": "attacker" } }, { path: "/api/jobs", host: "evil.test" },
    { method: "POST", path: "/api/chat", body: { prompt: "a".repeat(100001) } },
    { method: "POST", path: "/api/chat", body: { prompt: "hi", endpoint: "evil.test" } }]) assert.throws(() => validatedRequest(input));
});
test("main alone adds capability to fixed loopback request; redirect is not followed", async () => {
  const f = fixture(); const pending = f.bridge.invoke(f.event, "request", { method: "POST", path: "/api/chat", body: { prompt: "hello", lumi_connect: true } });
  const call = f.requests[0]; assert.equal(call.options.hostname, "127.0.0.1"); assert.equal(call.options.port, 7860);
  assert.ok(call.options.headers["X-Lumi-Connect-Native"]); assert.equal(call.options.timeout, 30000);
  assert.deepEqual(JSON.parse(call.req.body), { prompt: "hello", lumi_connect: true });
  httpFinish(call, 200, { id: "job_one", kind: "lumi-connect" });
  const response = await pending; assert.equal(response.ok, true); assert.equal(JSON.stringify(response).includes("test-capability"), false);
  const redirect = f.bridge.invoke(f.event, "request", { path: "/api/jobs" }); httpFinish(f.requests[1], 302, {});
  assert.equal((await redirect).ok, false); assert.equal(f.requests.length, 2);
});
test("welcome marker contains only UI preference and usage URL is fixed", async () => {
  const f = fixture(); assert.equal((await f.bridge.invoke(f.event, "acknowledge_welcome")).ok, true);
  assert.deepEqual(JSON.parse(f.files[0][1]), { welcome_seen: true });
  await f.bridge.invoke(f.event, "manage_usage", { url: "https://evil.test" });
  assert.deepEqual(f.opens, ["https://chatgpt.com/settings/usage"]);
});
