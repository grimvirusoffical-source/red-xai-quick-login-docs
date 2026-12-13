// Rotten Apple in-app SDK for JavaScript/TypeScript (Node, Electron main process, Bun, Deno with
// node:net). Newline-delimited JSON-RPC 2.0 over the launcher socket in RA_LAUNCHER_SOCK; the first
// call is ra.hello with the one-launch token in RA_LAUNCH_TOKEN. Types: rasdk.d.ts.
import net from "node:net";
import { EventEmitter } from "node:events";

export const ErrNotDeclared = -32001, ErrBadToken = -32002, ErrForbidden = -32003, ErrNotImplemented = -32004,
  ErrRate = -32005, ErrNotAvailable = -32006, ErrRefused = -32007;

export class LauncherError extends Error {
  constructor(code, message) { super(`launcher error ${code}: ${message}`); this.code = code; }
}

export class NotLaunchedError extends Error {
  constructor() { super("rasdk: not started by the Rotten Apple launcher (RA_LAUNCHER_SOCK is not set)"); }
}

export class Client extends EventEmitter {
  #sock; #next = 1; #pending = new Map(); #buf = "";
  hello = null;

  static async connect(env = process.env) {
    const sock = env.RA_LAUNCHER_SOCK, token = env.RA_LAUNCH_TOKEN;
    if (!sock || !token) throw new NotLaunchedError();
    return Client.dial(sock, token);
  }

  static async dial(path, token) {
    const c = new Client();
    await new Promise((resolve, reject) => {
      c.#sock = net.createConnection(path, resolve);
      c.#sock.once("error", reject);
    });
    c.#sock.setEncoding("utf8");
    c.#sock.on("data", (d) => c.#onData(d));
    c.#sock.on("close", () => {
      for (const [, p] of c.#pending) p.reject(new Error("rasdk: launcher connection closed"));
      c.#pending.clear();
      c.emit("close");
    });
    try {
      c.hello = await c.call("ra.hello", { token });
    } catch (e) { c.close(); throw e; }
    return c;
  }

  #onData(d) {
    this.#buf += d;
    if (this.#buf.length > 4 << 20) { this.close(); return; }
    let i;
    while ((i = this.#buf.indexOf("\n")) >= 0) {
      const line = this.#buf.slice(0, i); this.#buf = this.#buf.slice(i + 1);
      if (!line.trim()) continue;
      let m; try { m = JSON.parse(line); } catch { continue; }
      if (m.id === undefined || m.id === null) { this.emit("event", m.method, m.params); continue; }
      const p = this.#pending.get(String(m.id)); if (!p) continue;
      this.#pending.delete(String(m.id));
      if (m.error) p.reject(new LauncherError(m.error.code, m.error.message)); else p.resolve(m.result);
    }
  }

  call(method, params) {
    const id = String(this.#next++);
    const msg = { jsonrpc: "2.0", id, method };
    if (params !== undefined && params !== null) msg.params = params;
    return new Promise((resolve, reject) => {
      this.#pending.set(id, { resolve, reject });
      this.#sock.write(JSON.stringify(msg) + "\n");
    });
  }

  close() { this.#sock?.destroy(); }

  // settings / window / listing / license / updates
  settings() { return this.call("settings.list"); }
  async setting(id) { return (await this.call("settings.get", { id })).value; }
  setSetting(id, value) { return this.call("settings.set", { id, value }); }
  claimWindow() { return this.call("window.claim"); }
  ackWindow(id) { return this.call("window.ack", { id }); }
  listing() { return this.call("store.listing"); }
  async licensed() { return (await this.call("license.check")).licensed; }
  updates() { return this.call("updates.status"); }
  // crash / analytics (off until the person allows them)
  crash(exception, message, stack = []) { return this.call("crash.report", { exception, message, stack }); }
  breadcrumb(text) { return this.call("crash.breadcrumb", { text }); }
  event(name, props = {}) { return this.call("analytics.event", { name, props }); }
  screen(name) { return this.call("analytics.screen", { name }); }
  flush() { return this.call("analytics.flush"); }
  // notifications (off by default)
  async requestNotifications() { return (await this.call("notifications.request")).granted; }
  notify(id, title, body, atMs = 0) { return this.call("notifications.schedule", { id, title, body, atMs }); }
  cancelNotification(id) { return this.call("notifications.cancel", { id }); }
  // data link (the app never holds the key)
  dataInfo() { return this.call("data.info"); }
  dataGet(key) { return this.call("data.get", { key }); }
  dataPut(key, value) { return this.call("data.put", { key, value }); }
  dataDelete(key) { return this.call("data.delete", { key }); }
  dataQuery(q, params = {}) { return this.call("data.query", { q, params }); }
  // Core Pay / Core Players
  purchase(product) { return this.call("pay.purchase", { product }); }
  restore() { return this.call("pay.restore"); }
  player() { return this.call("coreplayers.profile"); }
}
