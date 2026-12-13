'use strict';
const fs = require('fs');
const path = require('path');
const koffi = require('koffi');
const PreviewEntry = koffi.struct('rsx_preview_entry', { path: koffi.array('char', 4096, 'String'), type: 'uint8_t', mode: 'uint32_t', size: 'uint64_t', mtime: 'uint64_t' });
const DiagReport = koffi.struct('rsx_diag_report', { code: 'int', entries: 'uint64_t', files: 'uint64_t', dirs: 'uint64_t', symlinks: 'uint64_t', total_bytes: 'uint64_t', message: koffi.array('char', 128, 'String') });
const PREVIEW_REJECTED = 0xFF, PREVIEW_MAX_CAP = 1 << 20;

function findLib() {
  if (process.env.RSX_LIB && fs.existsSync(process.env.RSX_LIB)) return process.env.RSX_LIB;
  const plat = process.platform;
  const arch = process.arch;
  let dir, name;
  if (plat === 'linux' && arch === 'x64') { dir = 'linux-x64'; name = 'librsx.so'; }
  else if (plat === 'linux' && arch === 'arm64') { dir = 'linux-arm64'; name = 'librsx.so'; }
  else if (plat === 'win32' && arch === 'x64') { dir = 'win32-x64'; name = 'librsx.dll'; }
  else if (plat === 'darwin' && arch === 'arm64') { dir = 'darwin-arm64'; name = 'librsx.dylib'; }
  else if (plat === 'darwin') { dir = 'darwin-x64'; name = 'librsx.dylib'; }
  else throw new Error('Red-XAI native library (librsx) is missing or failed to load');
  const candidates = [
    path.join(__dirname, '..', 'prebuilds', dir, name),
    path.join(__dirname, '..', '..', '..', 'core', 'build', name),
  ];
  for (const c of candidates) if (fs.existsSync(c)) return c;
  throw new Error('Red-XAI native library (librsx) is missing or failed to load');
}

let api;
function load() {
  if (api) return api;
  const so = findLib();
  const lib = koffi.load(so);
  // Lazy-safe binding: a symbol this build does not export (e.g. drive mode on
  // Windows) binds to a stub that throws code -15 (RSX_E_UNSUPPORTED) when called.
  const fn = (sig) => {
    try { return lib.func(sig); } catch (e) {
      const m = /\b(rsx_\w+)\s*\(/.exec(sig); const name = m ? m[1] : sig;
      const stub = () => { const err = new Error(name + ': not supported on this platform'); err.code = -15; throw err; };
      stub.unsupported = true; return stub;
    }
  };
  // Use uintptr for size_t / pointers to avoid redefining size_t
  api = {
    abi: fn('uint32_t rsx_abi_version(void)'),
    session_open: fn('void *rsx_session_open(_In_ const uint8_t *pw, uintptr_t pl, _In_ const char *path, _Out_ int *err)'),
    session_close: fn('void rsx_session_close(void *s)'),
    seal3: fn('int rsx_seal3(void *s, const uint8_t *aad, uintptr_t aadl, const uint8_t *pt, uintptr_t ptl, _Out_ void **out, _Out_ uintptr_t *out_len)'),
    open3: fn('int rsx_open3(void *s, const uint8_t *aad, uintptr_t aadl, const uint8_t *blob, uintptr_t bl, _Out_ void **out, _Out_ uintptr_t *out_len)'),
    free: fn('void rsx_free(void *p)'),
    encrypt_folder: fn('int rsx_encrypt_folder(void *s, const char *src, const char *dst, const uint8_t *aad, uintptr_t aadl, uint32_t flags, void *progress, void *ud, const int *cancel)'),
    decrypt_folder: fn('int rsx_decrypt_folder(void *s, const char *src, const char *dst, const uint8_t *aad, uintptr_t aadl, uint32_t flags, void *progress, void *ud, const int *cancel)'),
    encrypt_drive: fn('int rsx_encrypt_drive(void *s, const char *src, const char *dst, const uint8_t *aad, uintptr_t aadl, uint32_t flags, void *progress, void *ud, const int *cancel)'),
    decrypt_drive: fn('int rsx_decrypt_drive(void *s, const char *src, const char *dst, const uint8_t *aad, uintptr_t aadl, uint32_t flags, const char *confirm, void *progress, void *ud, const int *cancel)'),
    outer_wrap: fn('int rsx_outer_wrap(void *s, const uint8_t *inner, uintptr_t n, _Out_ void **out, _Out_ uintptr_t *out_len)'),
    outer_unwrap: fn('int rsx_outer_unwrap(void *s, const uint8_t *blob, uintptr_t n, _Out_ void **out, _Out_ uintptr_t *out_len)'),
    session_open_readonly: fn('void *rsx_session_open_readonly(_In_ const uint8_t *pw, uintptr_t pl, _In_ const char *path, _Out_ uint32_t *warn, _Out_ int *err)'),
    hw_token: fn('int rsx_hw_token(_Out_ uint8_t *out)'),
    hw_token_ex: fn('int rsx_hw_token_ex(_Out_ uint8_t *out, _Out_ uint32_t *flags)'),
    hw_provider_name: fn('const char *rsx_hw_provider_name(void)'),
    hw_provider_strength: fn('int rsx_hw_provider_strength(void)'),
    session_create_hw: fn('void *rsx_session_create_hw(_In_ const uint8_t *pw, uintptr_t pl, _In_ const char *path, _In_ const uint8_t *tok, _Out_ uint32_t *warn, _Out_ int *err)'),
    session_open_hw: fn('void *rsx_session_open_hw(_In_ const uint8_t *pw, uintptr_t pl, _In_ const char *path, _In_ const uint8_t *tok, uint64_t min_gen, _Out_ uint32_t *warn, _Out_ int *err)'),
    duress_size: fn('uint64_t rsx_duress_size(uint32_t band, uint32_t n_slots)'),
    duress_open: fn('int rsx_duress_open(const uint8_t *pw, uintptr_t pl, const uint8_t *blob, uintptr_t bl, uint32_t n_slots, _Out_ void **out, _Out_ uintptr_t *out_len)'),
    duress_seal: fn('int rsx_duress_seal(const uint8_t **pw, const uintptr_t *pl, const uint8_t **pt, const uintptr_t *ptl, uint32_t nk, uint32_t ns, uint32_t band, _Out_ void **out, _Out_ uintptr_t *ol)'),
    duress_open: fn('int rsx_duress_open(const uint8_t *pw, uintptr_t pl, const uint8_t *b, uintptr_t bl, uint32_t ns, _Out_ void **out, _Out_ uintptr_t *ol)'),
    archive_preview: fn('int rsx_archive_preview(void *s, const char *path, const uint8_t *aad, uintptr_t aadl, _Out_ rsx_preview_entry *entries, uintptr_t cap, _Out_ uintptr_t *count, _Out_ rsx_diag_report *diag)'),
    ratchet_create: fn('void *rsx_ratchet_create(const uint8_t *master, const uint8_t *salt, _Out_ int *err)'),
    ratchet_close: fn('void rsx_ratchet_close(void *r)'),
    ratchet_seal: fn('int rsx_ratchet_seal(void *r, const uint8_t *aad, uintptr_t aadl, const uint8_t *pt, uintptr_t ptl, _Out_ void **out, _Out_ uintptr_t *out_len)'),
    ratchet_open: fn('int rsx_ratchet_open(void *r, const uint8_t *aad, uintptr_t aadl, const uint8_t *blob, uintptr_t bl, _Out_ void **out, _Out_ uintptr_t *out_len)'),
  };
  return api;
}

function sessionOpen(password, keymapPath) {
  const N = load();
  const pw = Buffer.isBuffer(password) ? password : Buffer.from(String(password), 'utf8');
  const err = [0];
  const s = N.session_open(pw, pw.length, keymapPath, err);
  if (!s || err[0] !== 0) {
    const e = new Error(err[0] === -1 ? 'Wrong password or the file was changed' : `session_open failed (${err[0]})`);
    e.code = err[0];
    throw e;
  }
  return s;
}

function steal(outPtr, outLen) {
  const N = load();
  const n = Number(outLen);
  const buf = Buffer.from(koffi.decode(outPtr, koffi.array('uint8_t', n)));
  N.free(outPtr);
  return buf;
}

function reqBuf(v, what) {
  if (v === null || v === undefined) throw new TypeError(`${what} must be a Buffer, not ${v}`);
  if (Buffer.isBuffer(v)) return v;
  if (v instanceof Uint8Array) return Buffer.from(v.buffer, v.byteOffset, v.byteLength);
  throw new TypeError(`${what} must be a Buffer or Uint8Array`);
}
function optBuf(v, what) { return (v === null || v === undefined) ? Buffer.alloc(0) : reqBuf(v, what); }
function rcError(op, rc) {
  const m = rc === -1 ? 'Wrong password or the file was changed' : rc === -2 ? 'Not a Red-SecretXAI file'
    : rc === -12 ? 'Output already exists and is never replaced' : rc === -6 ? 'A size or parameter is out of the allowed range'
    : rc === -9 ? 'Cancelled' : `${op} failed (${rc})`;
  const e = new Error(m); e.code = rc; return e;
}
function seal3(sess, pt, aad) {
  const N = load();
  const ptBuf = reqBuf(pt, 'plaintext');
  const aadBuf = optBuf(aad, 'aad');
  const outPtr = [null];
  const outLen = [0];
  const rc = N.seal3(sess, aadBuf.length ? aadBuf : null, aadBuf.length, ptBuf, ptBuf.length, outPtr, outLen);
  if (rc !== 0) throw rcError('seal3', rc);
  return steal(outPtr[0], outLen[0]);
}

function open3(sess, blob, aad) {
  const N = load();
  const blobBuf = reqBuf(blob, 'blob');
  const aadBuf = optBuf(aad, 'aad');
  const outPtr = [null];
  const outLen = [0];
  const rc = N.open3(sess, aadBuf.length ? aadBuf : null, aadBuf.length, blobBuf, blobBuf.length, outPtr, outLen);
  if (rc !== 0) throw rcError('open3', rc);
  return steal(outPtr[0], outLen[0]);
}

function sessionClose(s) { if (s) load().session_close(s); }


const ARCH_COMPRESS = 1, ARCH_ALLOW_SYMLINKS = 2, ARCH_ALLOW_SETUID = 4, ARCH_WRITE_DEVICE = 8;

// Registered once per process: koffi refuses a second proto with the same name.
let ProgressProto = null;
function progressProto() {
  if (!ProgressProto) ProgressProto = koffi.proto('void rsx_progress_cb(uint64_t done, uint64_t total, void *ud)');
  return ProgressProto;
}
function withProgress(progress, signal) {
  const cancelBuf = Buffer.alloc(4); // int32 the native side polls
  cancelBuf.writeInt32LE(signal && signal.aborted ? 1 : 0, 0);
  const Proto = progressProto();
  let cb = null;
  const keep = [];
  if (progress || signal) {
    cb = koffi.register((done, total, _ud) => {
      if (signal && signal.aborted) cancelBuf.writeInt32LE(1, 0);
      if (progress) try { progress(Number(done), Number(total)); } catch (_) {}
    }, koffi.pointer(Proto));
    keep.push(cb);
  }
  const done = () => { if (cb) { try { koffi.unregister(cb); } catch (_) {} cb = null; } };
  return { cb, cancelBuf, keep, done };
}

function encryptFolder(sess, src, dst, opts = {}) {
  const N = load();
  const { cb, cancelBuf, keep, done } = withProgress(opts.progress, opts.signal);
  const flags = opts.flags != null ? opts.flags : ARCH_COMPRESS;
  const rc = N.encrypt_folder(sess, src, dst, null, 0, flags, cb, null, cancelBuf);
  done();
  keep.length = keep.length; // retain
  if (rc !== 0) {
    const e = new Error(rc === -9 ? 'Cancelled' : `encrypt_folder failed (${rc})`);
    e.code = rc; throw e;
  }
  return dst;
}
function decryptFolder(sess, src, dst, opts = {}) {
  const N = load();
  const { cb, cancelBuf, keep, done } = withProgress(opts.progress, opts.signal);
  const rc = N.decrypt_folder(sess, src, dst, null, 0, opts.flags || 0, cb, null, cancelBuf);
  done();
  void keep;
  if (rc !== 0) { const e = new Error(rc === -9 ? 'Cancelled' : `decrypt_folder failed (${rc})`); e.code = rc; throw e; }
  return dst;
}
function encryptDrive(sess, src, dst, opts = {}) {
  const N = load();
  const { cb, cancelBuf, keep, done } = withProgress(opts.progress, opts.signal);
  const rc = N.encrypt_drive(sess, src, dst, null, 0, opts.flags != null ? opts.flags : ARCH_COMPRESS, cb, null, cancelBuf);
  done();
  void keep;
  if (rc !== 0) { const e = new Error(rc === -9 ? 'Cancelled' : `encrypt_drive failed (${rc})`); e.code = rc; throw e; }
  return dst;
}
function decryptDrive(sess, src, dst, opts = {}) {
  const N = load();
  const { cb, cancelBuf, keep, done } = withProgress(opts.progress, opts.signal);
  const rc = N.decrypt_drive(sess, src, dst, null, 0, opts.flags || 0, opts.confirmDeviceName || null, cb, null, cancelBuf);
  done();
  void keep;
  if (rc !== 0) { const e = new Error(rc === -9 ? 'Cancelled' : `decrypt_drive failed (${rc})`); e.code = rc; throw e; }
  return dst;
}


const WARN_HW_BOUND = 0x20, WARN_HW_WEAK = 0x40;
const WARN_HW_BINDING_ONLY = 0x80, WARN_NO_DUMP_GUARD = 0x100, DURESS_SLOTS = 8;
const DUMP_GUARD_NOTE = 'Memory dump protection could not be enabled on this system; secrets may appear in a crash dump.';
function warningMessages(warn) {
  const v = []; if (warn & (0x40 | WARN_HW_BINDING_ONLY)) v.push(HW_WEAK_NOTE); if (warn & WARN_NO_DUMP_GUARD) v.push(DUMP_GUARD_NOTE); return v;
}
const HW_WEAK_NOTE = 'This hardware lock binds the file to this machine but adds no secrecy or copy protection.';
function hwTokenEx() {
  const N = load(); const out = Buffer.alloc(32); const fl = [0];
  const rc = N.hw_token_ex(out, fl); if (rc !== 0) { const e = new Error('hw_token_ex '+rc); e.code=rc; throw e; }
  return { token: out, flags: fl[0], weak: (fl[0] & 0x1) !== 0 };
}
function hwProviderStrength() { return load().hw_provider_strength(); }
function hwProviderName() { return load().hw_provider_name() || ''; }
function hwToken() {
  const N = load(); const out = Buffer.alloc(32);
  const rc = N.hw_token(out); if (rc !== 0) { const e = new Error('hw_token '+rc); e.code=rc; throw e; }
  return out;
}
function ratchetCreate(master, salt) {
  const N = load(); const err = [0];
  const r = N.ratchet_create(reqBuf(master, 'master'), salt == null ? null : reqBuf(salt, 'salt'), err);
  if (!r) throw rcError('ratchet_create', err[0]);
  let closed = false;
  const call = (fn, op, data, aad, what) => {
    if (closed) throw new Error('ratchet is closed');
    const d = reqBuf(data, what), a = optBuf(aad, 'aad'); const outPtr = [null], outLen = [0];
    const rc = fn(r, a.length ? a : null, a.length, d, d.length, outPtr, outLen);
    if (rc !== 0) throw rcError(op, rc);
    return steal(outPtr[0], outLen[0]);
  };
  return {
    close() { if (!closed) { closed = true; N.ratchet_close(r); } },
    seal(pt, aad) { return call(N.ratchet_seal, 'ratchet_seal', pt, aad, 'plaintext'); },
    open(blob, aad) { return call(N.ratchet_open, 'ratchet_open', blob, aad, 'blob'); },
  };
}

function duressSeal(passwords, payloads, opts = {}) {
  const N = load();
  if (!Array.isArray(passwords) || !Array.isArray(payloads) || passwords.length !== payloads.length || !passwords.length)
    throw new TypeError('duressSeal(passwords[], payloads[]) needs two arrays of the same non-zero length');
  const pw = passwords.map(p => typeof p === 'string' ? Buffer.from(p, 'utf8') : reqBuf(p, 'password'));
  const pt = payloads.map(p => typeof p === 'string' ? Buffer.from(p, 'utf8') : reqBuf(p, 'payload'));
  const out = [null], ol = [0];
  const rc = N.duress_seal(pw, pw.map(b => b.length), pt, pt.map(b => b.length), pw.length, opts.slots || DURESS_SLOTS, opts.band || 0, out, ol);
  if (rc !== 0) throw rcError('duress_seal', rc);
  return steal(out[0], ol[0]);
}
function duressOpen(password, blob, opts = {}) {
  const N = load();
  const pw = typeof password === 'string' ? Buffer.from(password, 'utf8') : reqBuf(password, 'password');
  const b = reqBuf(blob, 'blob'); const out = [null], ol = [0];
  const rc = N.duress_open(pw, pw.length, b, b.length, opts.slots || DURESS_SLOTS, out, ol);
  if (rc !== 0) throw rcError('duress_open', rc);
  return steal(out[0], ol[0]);
}
function archivePreview(sess, archivePath, opts = {}) {
  const N = load(); const cap = opts.cap || 4096;
  if (!(cap > 0 && cap <= PREVIEW_MAX_CAP)) throw new RangeError('cap must be 1..' + PREVIEW_MAX_CAP);
  const a = optBuf(opts.aad, 'aad');
  const entries = new Array(cap); const count = [0]; const diag = {};
  const rc = N.archive_preview(sess, archivePath, a.length ? a : null, a.length, entries, cap, count, diag);
  if (rc !== 0) throw rcError('archive_preview', rc);
  const list = entries.slice(0, Number(count[0])).map(e => ({ path: e.path, type: e.type, mode: e.mode,
    size: Number(e.size), mtime: Number(e.mtime), rejected: e.type === PREVIEW_REJECTED }));
  return { entries: list, summary: { code: diag.code, entries: Number(diag.entries), files: Number(diag.files),
    dirs: Number(diag.dirs), symlinks: Number(diag.symlinks), totalBytes: Number(diag.total_bytes), message: diag.message } };
}

module.exports = { load, sessionOpen, sessionClose, seal3, open3, findLib, encryptFolder, decryptFolder, encryptDrive, decryptDrive, ARCH_COMPRESS, ARCH_ALLOW_SYMLINKS, ARCH_ALLOW_SETUID, ARCH_WRITE_DEVICE, hwToken, hwTokenEx, hwProviderName, hwProviderStrength, HW_WEAK_NOTE, WARN_HW_BOUND, WARN_HW_WEAK, ratchetCreate, warningMessages, WARN_HW_BINDING_ONLY, WARN_NO_DUMP_GUARD, DURESS_SLOTS, DUMP_GUARD_NOTE, duressSeal, duressOpen, archivePreview, PREVIEW_REJECTED };
