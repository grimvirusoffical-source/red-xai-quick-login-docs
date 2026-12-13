// Lumi Private client: X25519 pairing + ChaCha20-Poly1305 envelopes (same scheme as vtuber/private_chat.py).
(function () {
  const LC = window.LumiCrypto, te = new TextEncoder(), td = new TextDecoder();
  const b64e = u => { let s = ""; const a = u instanceof Uint8Array ? u : new Uint8Array(u); for (let i = 0; i < a.length; i += 0x8000) s += String.fromCharCode.apply(null, a.subarray(i, i + 0x8000)); return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, ""); };
  const b64d = s => { s = String(s || "").replace(/-/g, "+").replace(/_/g, "/"); while (s.length % 4) s += "="; const b = atob(s), u = new Uint8Array(b.length); for (let i = 0; i < b.length; i++) u[i] = b.charCodeAt(i); return u; };
  const cat = (...xs) => { const n = xs.reduce((a, x) => a + x.length, 0), o = new Uint8Array(n); let i = 0; for (const x of xs) { o.set(x, i); i += x.length; } return o; };
  const KEY = "lumiPrivate.v1";
  class Client {
    constructor(base = "") { this.base = base; this.st = null; try { this.st = JSON.parse(localStorage.getItem(KEY) || "null"); } catch (e) { } if (this.st) this._derive(); }
    get paired() { return !!(this.st && this.st.did); }
    _derive() {
      const sk = b64d(this.st.sk), pk = b64d(this.st.pk), mac = b64d(this.st.macPk);
      const shared = LC.x25519.getSharedSecret(sk, mac);
      const k = LC.hkdf(LC.sha256, shared, te.encode("lumi-private-v1"), cat(te.encode("c2s|s2c|"), pk, mac), 64);
      this.tx = k.slice(0, 32); this.rx = k.slice(32, 64);
    }
    seal(obj) { const n = LC.randomBytes(12); const pt = te.encode(JSON.stringify({ ts: Date.now() / 1000, p: obj })); return { n: b64e(n), c: b64e(LC.chacha20poly1305(this.tx, n).encrypt(pt)) }; }
    open(env) { const pt = LC.chacha20poly1305(this.rx, b64d(env.n)).decrypt(b64d(env.c)); return JSON.parse(td.decode(pt)).p; }
    async _claim(url, body, macPkExpected) {
      const r = await fetch(this.base + url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
      const j = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(j.detail || ("pairing failed (" + r.status + ")"));
      if (macPkExpected && j.mac_pk !== macPkExpected) throw new Error("Mac key mismatch - pairing refused (possible interception)");
      return j;
    }
    async pair(token, macPk, name) {
      const sk = LC.x25519.utils.randomPrivateKey(), pk = LC.x25519.getPublicKey(sk);
      const j = await this._claim("/api/private/pair/claim", { token, device_pk: b64e(pk), name }, macPk);
      return this._finish(sk, pk, j);
    }
    async pairLocal() {
      const sk = LC.x25519.utils.randomPrivateKey(), pk = LC.x25519.getPublicKey(sk);
      const j = await this._claim("/api/private/admin/pair_local", { device_pk: b64e(pk) });
      return this._finish(sk, pk, j);
    }
    _finish(sk, pk, j) {
      const st = { sk: b64e(sk), pk: b64e(pk), macPk: j.mac_pk, did: j.device_id, at: Date.now() };
      const prev = this.st; this.st = st; this._derive();
      let ok = false; try { ok = this.open(j.proof).paired === j.device_id; } catch (e) { }
      if (!ok) { this.st = prev; if (prev) this._derive(); throw new Error("Mac proof didn't verify - pairing refused"); }
      localStorage.setItem(KEY, JSON.stringify(st)); return st;
    }
    forget() { localStorage.removeItem(KEY); this.st = null; }
    async rpc(p) {
      const r = await fetch(this.base + "/api/private/rpc", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ d: this.st.did, ...this.seal(p) }) });
      if (r.status === 403) { const e = new Error("This device was unpaired on the Mac"); e.revoked = true; throw e; }
      if (!r.ok) throw new Error("request failed (" + r.status + ")");
      const out = this.open(await r.json());
      if (out && out.error) throw new Error(out.error);
      return out;
    }
    async listen(onEv, onState) {
      // encrypted long-poll: works through the public-URL gate (no streaming needed) and over LAN
      const cid = this.cid = Math.random().toString(36).slice(2, 12); let fails = 0;
      while (this.cid === cid) {
        try {
          const r = await this.rpc({ t: "poll", cid, wait: 20 });
          if (fails || !this._up) { fails = 0; this._up = true; onState && onState(true); }
          for (const e of r.events || []) { try { onEv(e); } catch (x) { console.warn(x); } if (e.t === "revoked") return; }
        } catch (e) {
          this._up = false; onState && onState(false, e); if (e.revoked) { onEv({ t: "revoked" }); return; }
          fails++; await new Promise(r => setTimeout(r, Math.min(15000, 1000 * fails)));
        }
      }
    }
  }
  window.LumiPrivate = { Client, b64e, b64d };
})();
