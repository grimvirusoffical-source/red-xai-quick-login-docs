/* Red Secrets Portal: thin JS wrapper over the unmodified rsx C ABI compiled to WebAssembly (rsx.wasm).
   All cryptography (Argon2id, ChaCha20-Poly1305, HKDF, Shamir, PHC) runs inside rsx; this file only
   moves bytes in and out and frames the RXAI v2 container ("RXAI"|2|flags|kxai_len|name_len|kxai|name|RSX3),
   byte-compatible with the Red-SecretsXAI SDKs and the iOS app. */
(function (root) {
  "use strict";
  var M = null, ready = null, sessions = new Map(), seq = 0;
  var enc = new TextEncoder(), dec = new TextDecoder();
  var FLAG_PASSWORD = 1, FLAG_TEXT = 2;

  function load(base) {
    if (ready) return ready;
    base = base || (root.RSX_BASE || "/rsx/");
    var factory = root.createRSX || (typeof require === "function" ? require("./rsx.js") : null);
    ready = factory({ locateFile: function (p) { return base + p; } }).then(function (m) {
      M = m;
      try { M.FS.mkdir("/km"); } catch (e) {}
      return M;
    });
    return ready;
  }
  function need() { if (!M) throw new Error("rsx is still loading"); return M; }
  function put(bytes) {
    var p = M._malloc(Math.max(1, bytes.length));
    M.HEAPU8.set(bytes, p);
    return p;
  }
  function wipeFree(p, n) { if (p) { M._rsx_wipe(p, n); M._free(p); } }
  function u32(p) { return M.HEAPU32[p >> 2]; }
  function err(code, what) {
    var msg = { "-2": "Wrong password or damaged message", "-3": "Damaged or not a Red Secrets message" }[code];
    var e = new Error((what || "rsx") + " failed" + (msg ? ": " + msg : " (code " + code + ")"));
    e.code = code; return e;
  }
  function concat(list) {
    var n = 0, i; for (i = 0; i < list.length; i++) n += list[i].length;
    var out = new Uint8Array(n), o = 0;
    for (i = 0; i < list.length; i++) { out.set(list[i], o); o += list[i].length; }
    return out;
  }

  /* An unlocked rsx keymap (one Argon2id run). Path in the in-memory filesystem only. */
  function sessionFor(pw, kxai) {
    need();
    var key = pw + "\u0000" + (kxai ? hex(sha256(kxai)) : "new");
    if (!kxai && sessions.has(pw + "\u0000new")) return sessions.get(pw + "\u0000new");
    if (kxai && sessions.has(key)) return sessions.get(key);
    var path = "/km/s" + (++seq) + ".kxai";
    if (kxai) M.FS.writeFile(path, kxai);
    var pwb = enc.encode(pw), pp = put(pwb), ep = M._malloc(4);
    var plen = M.lengthBytesUTF8(path) + 1, pathp = M._malloc(plen);
    M.stringToUTF8(path, pathp, plen);
    M.HEAPU32[ep >> 2] = 0;
    var s = M._rsx_session_open(pp, pwb.length, pathp, ep);
    var code = M.HEAP32 ? M.HEAP32[ep >> 2] : (u32(ep) | 0);
    wipeFree(pp, pwb.length); M._free(pathp); M._free(ep);
    if (!s) { try { M.FS.unlink(path); } catch (e) {} throw err(code, "Unlock"); }
    var km = M.FS.readFile(path);
    try { M.FS.unlink(path); } catch (e) {}
    var entry = { s: s, kxai: new Uint8Array(km) };
    sessions.set(kxai ? key : pw + "\u0000new", entry);
    if (!kxai) sessions.set(pw + "\u0000" + hex(sha256(entry.kxai)), entry);
    return entry;
  }
  function header(flags, kxai, name) {
    var nb = enc.encode(name || "");
    var h = new Uint8Array(10);
    h.set([0x52, 0x58, 0x41, 0x49, 2, flags, kxai.length >> 8, kxai.length & 255, nb.length >> 8, nb.length & 255]);
    return concat([h, kxai, nb]);
  }
  function seal3(s, aad, pt) {
    var ap = put(aad), tp = put(pt), op = M._malloc(4), lp = M._malloc(4);
    var rc = M._rsx_seal3(s, ap, aad.length, tp, pt.length, op, lp);
    M._free(ap); wipeFree(tp, pt.length);
    if (rc !== 0) { M._free(op); M._free(lp); throw err(rc, "Seal"); }
    var p = u32(op), n = u32(lp), out = new Uint8Array(M.HEAPU8.subarray(p, p + n));
    M._rsx_free(p); M._free(op); M._free(lp);
    return out;
  }
  function open3(s, aad, blob) {
    var ap = put(aad), bp = put(blob), op = M._malloc(4), lp = M._malloc(4);
    var rc = M._rsx_open3(s, ap, aad.length, bp, blob.length, op, lp);
    M._free(ap); M._free(bp);
    if (rc !== 0) { M._free(op); M._free(lp); throw err(rc, "Open"); }
    var p = u32(op), n = u32(lp), out = new Uint8Array(M.HEAPU8.subarray(p, p + n));
    M._rsx_wipe(p, n); M._rsx_free(p); M._free(op); M._free(lp);
    return out;
  }
  function parse(data) {
    if (data.length >= 8 && data[0] === 0x89 && data[1] === 0x50) throw new Error("This is a red-X image; read it as an image.");
    if (data.length < 10 || data[0] !== 0x52 || data[1] !== 0x58 || data[2] !== 0x41 || data[3] !== 0x49) throw new Error("Not a Red Secrets message");
    if (data[4] !== 2) throw new Error("Unsupported Red Secrets container version " + data[4]);
    var flags = data[5], kl = (data[6] << 8) | data[7], nl = (data[8] << 8) | data[9], off = 10;
    if (data.length < off + kl + nl + 4) throw new Error("Not a Red Secrets message");
    var kxai = data.subarray(off, off + kl); off += kl;
    var name = dec.decode(data.subarray(off, off + nl)); off += nl;
    var rsx3 = data.subarray(off);
    if (!(rsx3[0] === 0x52 && rsx3[1] === 0x53 && rsx3[2] === 0x58 && rsx3[3] === 0x33)) throw new Error("Not a Red Secrets message");
    return { flags: flags, kxai: kxai, name: name, rsx3: rsx3, aad: data.subarray(0, off) };
  }
  /* Password mode: the keymap rides inside the container, unlocked by Argon2id under the password. */
  function sealPassword(pw, payload, opts) {
    opts = opts || {};
    var e = sessionFor(pw, null);
    var flags = FLAG_PASSWORD | (opts.text ? FLAG_TEXT : 0);
    var aad = header(flags, e.kxai, opts.name == null ? (opts.text ? "text" : "data") : opts.name);
    return concat([aad, seal3(e.s, aad, payload)]);
  }
  function openPassword(pw, data) {
    var c = parse(data);
    if (!(c.flags & FLAG_PASSWORD)) throw new Error("This message was sealed for a paired chat, not with a password.");
    var e = sessionFor(pw, new Uint8Array(c.kxai));
    return { text: !!(c.flags & FLAG_TEXT), name: c.name, bytes: open3(e.s, c.aad, c.rsx3) };
  }
  function b64(bytes) { var s = ""; for (var i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000)); return btoa(s); }
  function unb64(s) { s = s.replace(/-/g, "+").replace(/_/g, "/").replace(/\s+/g, ""); while (s.length % 4) s += "="; var b = atob(s), o = new Uint8Array(b.length); for (var i = 0; i < b.length; i++) o[i] = b.charCodeAt(i); return o; }
  function toToken(bytes) { return "RXAI2." + b64(bytes); }
  function fromToken(t) { t = String(t || "").trim(); if (t.indexOf("RXAI2.") !== 0) throw new Error("Not an RXAI2. token"); return unb64(t.slice(6)); }
  function encryptText(pw, text) { return toToken(sealPassword(pw, enc.encode(text), { text: true, name: "text" })); }
  function decryptText(pw, token) { var r = openPassword(pw, fromToken(token)); return dec.decode(r.bytes); }
  function random(n) { need(); var p = M._malloc(n); var rc = M._rsx_random(p, n); var o = new Uint8Array(M.HEAPU8.subarray(p, p + n)); M._free(p); if (rc !== 0) throw err(rc, "Random"); return o; }
  function sha256(bytes) { need(); var p = put(bytes), o = M._malloc(32); M._rsx_sha256(p, bytes.length, o); var r = new Uint8Array(M.HEAPU8.subarray(o, o + 32)); M._free(p); M._free(o); return r; }
  function hex(b) { var s = ""; for (var i = 0; i < b.length; i++) s += (b[i] < 16 ? "0" : "") + b[i].toString(16); return s; }
  /* k-of-n Shamir over GF(256), done by rsx. Each share is rsx_shamir_share_len(secret) bytes. */
  function shamirSplit(secret, k, n) {
    need();
    var sl = M._rsx_shamir_share_len(secret.length);
    if (sl <= 0) throw err(sl, "Split");
    var sp = put(secret), op = M._malloc(sl * n);
    var rc = M._rsx_shamir_split(sp, secret.length, k, n, op);
    wipeFree(sp, secret.length);
    if (rc !== 0) { M._free(op); throw err(rc, "Split"); }
    var shares = [];
    for (var i = 0; i < n; i++) shares.push(new Uint8Array(M.HEAPU8.subarray(op + i * sl, op + (i + 1) * sl)));
    wipeFree(op, sl * n);
    return shares;
  }
  function shamirCombine(shares) {
    need();
    var sl = shares[0].length, ptrs = M._malloc(4 * shares.length), held = [];
    for (var i = 0; i < shares.length; i++) { var p = put(shares[i]); held.push(p); M.HEAPU32[(ptrs >> 2) + i] = p; }
    var cap = sl, out = M._malloc(cap), lp = M._malloc(4);
    var rc = M._rsx_shamir_combine(ptrs, shares.length, sl, out, cap, lp);
    held.forEach(function (p) { M._free(p); }); M._free(ptrs);
    if (rc !== 0) { M._free(out); M._free(lp); throw err(rc, "Join"); }
    var n = u32(lp), r = new Uint8Array(M.HEAPU8.subarray(out, out + n));
    wipeFree(out, cap); M._free(lp);
    return r;
  }
  /* Password hashes for local accounts: rsx PHC Argon2id string. */
  function phcHash(pw, opts) {
    need(); opts = opts || {};
    var pwb = enc.encode(pw), pp = put(pwb), cap = 256, op = M._malloc(cap), lp = M._malloc(4);
    var rc = M._rsx_phc_hash_password(pp, pwb.length, opts.t || 3, opts.m || 19456, opts.p || 1, op, cap, lp);
    wipeFree(pp, pwb.length);
    if (rc !== 0) { M._free(op); M._free(lp); throw err(rc, "Hash"); }
    var s = M.UTF8ToString(op, u32(lp)); M._free(op); M._free(lp); return s;
  }
  function phcVerify(pw, phc) {
    need();
    var pwb = enc.encode(pw), pp = put(pwb), hb = enc.encode(phc), hp = put(hb);
    var rc = M._rsx_phc_verify_password(pp, pwb.length, hp, hb.length);
    wipeFree(pp, pwb.length); M._free(hp);
    return rc === 0;
  }
  /* rsx red-X image decoder (C++ rsxi_decode_image): PNG bytes -> carried bytes. */
  function decodeImage(png) {
    need();
    var pp = put(png), op = M._malloc(4), lp = M._malloc(4);
    var rc = M._rsxi_decode_image(pp, png.length, op, lp);
    M._free(pp);
    if (rc !== 0) { M._free(op); M._free(lp); var e = new Error("Could not read that red-X image (" + (M._rsxi_strerror ? M.UTF8ToString(M._rsxi_strerror(rc)) : rc) + ")"); e.code = rc; throw e; }
    var p = u32(op), n = u32(lp), r = new Uint8Array(M.HEAPU8.subarray(p, p + n));
    M._rsxi_free(p); M._free(op); M._free(lp);
    return r;
  }
  function forget() {
    sessions.forEach(function (e) { try { M._rsx_session_close(e.s); } catch (x) {} });
    sessions.clear();
  }
  var api = { load: load, sealPassword: sealPassword, openPassword: openPassword, parse: parse,
    toToken: toToken, fromToken: fromToken, encryptText: encryptText, decryptText: decryptText,
    random: random, sha256: sha256, hex: hex, shamirSplit: shamirSplit, shamirCombine: shamirCombine,
    phcHash: phcHash, phcVerify: phcVerify, decodeImage: decodeImage, forget: forget,
    abi: function () { need(); return M._rsx_abi_version(); }, b64: b64, unb64: unb64 };
  root.RSX = api;
  if (typeof module !== "undefined") module.exports = api;
})(typeof self !== "undefined" ? self : globalThis);
