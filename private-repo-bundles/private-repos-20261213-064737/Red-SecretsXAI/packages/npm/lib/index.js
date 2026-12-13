'use strict';
const fs = require('fs');
const path = require('path');
const os = require('os');
const readline = require('readline');
const native = require('./native');
const { safeOutputName, resolveOutput, UnsafeNameError, OutputExistsError } = require('./safeNames');

const FILE_EXT = '.Red_SecretXAI';
const TEXT_PREFIX = 'RXAI2.';
const MAGIC = Buffer.from('RXAI');
const VER = 2;
const F_PASSWORD = 1;
const F_TEXT = 2;
const PNG_SIG = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const PORT_DIR = '.red-xai-port';
const PORT_KXAI = 'session.kxai';
const IMAGE_ERR =
  'This .Red_SecretXAI is a red-X image (PNG). Image encrypt/decrypt needs the Python package red-xai-encrypt, or wait for v0.4 when the C++ image layer lands.';

class RedXAIError extends Error { constructor(m){ super(m); this.name='RedXAIError'; } }
class WrongPasswordError extends RedXAIError {
  constructor(m='Wrong password or the file was changed'){ super(m); this.name='WrongPasswordError'; }
}
class NotRedSecretError extends RedXAIError {
  constructor(m='Not a Red-SecretXAI file'){ super(m); this.name='NotRedSecretError'; }
}
class NativeLibraryError extends RedXAIError {
  constructor(m='Red-XAI native library (librsx) is missing or failed to load'){ super(m); this.name='NativeLibraryError'; }
}
class SetupDeclinedError extends RedXAIError {
  constructor(m="Keymap setup was declined, so nothing was encrypted. Run again and accept, or use { mode: 'password' }."){
    super(m); this.name='SetupDeclinedError';
  }
}
class UnsafeFilenameError extends RedXAIError { constructor(m){ super(m); this.name='UnsafeFilenameError'; } }
class FileExistsRedXAIError extends RedXAIError { constructor(m){ super(m); this.name='FileExistsRedXAIError'; } }

function mapErr(e) {
  if (e instanceof RedXAIError) throw e;
  if (e instanceof UnsafeNameError) throw new UnsafeFilenameError(e.message);
  if (e instanceof OutputExistsError) throw new FileExistsRedXAIError(e.message);
  if (e && e.code === -1) throw new WrongPasswordError();
  if (e && e.code === -2) throw new NotRedSecretError();
  if (e && e.code === -15) throw new RedXAIError(e.message || 'Not supported on this platform');
  if (e && /native library|librsx|Cannot find module|koffi/i.test(String(e.message||e)))
    throw new NativeLibraryError(e.message);
  throw new RedXAIError(e.message || String(e));
}

function pack(flags, kxai, name) {
  const nb = Buffer.from(name, 'utf8');
  if (nb.length > 255) throw new RedXAIError('Filename is too long');
  const hdr = Buffer.alloc(10);
  MAGIC.copy(hdr, 0);
  hdr[4] = VER;
  hdr[5] = flags;
  hdr.writeUInt16BE(kxai.length, 6);
  hdr.writeUInt16BE(nb.length, 8);
  return Buffer.concat([hdr, kxai, nb]);
}

function unpack(data) {
  if (!Buffer.isBuffer(data)) data = Buffer.from(data);
  if (data.length >= 8 && data.subarray(0, 8).equals(PNG_SIG)) throw new NotRedSecretError(IMAGE_ERR);
  if (data.length < 10 || data.subarray(0, 4).toString() !== 'RXAI') throw new NotRedSecretError();
  if (data[4] !== VER) throw new NotRedSecretError('Unsupported Red-SecretXAI container version ' + data[4]);
  const flags = data[5];
  const klen = data.readUInt16BE(6);
  const nlen = data.readUInt16BE(8);
  let off = 10;
  if (data.length < off + klen + nlen + 4) throw new NotRedSecretError();
  const kxai = data.subarray(off, off + klen); off += klen;
  const name = data.subarray(off, off + nlen).toString('utf8'); off += nlen;
  const aad = data.subarray(0, off);
  const rsx3 = data.subarray(off);
  if (rsx3.subarray(0, 4).toString() !== 'RSX3') throw new NotRedSecretError();
  return { flags, kxai, name, aad, rsx3 };
}

function defaultPortPath(base) {
  if (base) {
    const b = path.resolve(base);
    if (path.basename(b) === PORT_DIR) return b;
    return path.join(b, PORT_DIR);
  }
  if (process.env.RSX_PORT_PATH) return defaultPortPath(process.env.RSX_PORT_PATH);
  return path.resolve(process.cwd(), PORT_DIR);
}

function defaultSetupPromptSync() {
  // Console prompt (sync via readline-sync style: use spawn? Node has no sync stdin easily.
  // Use fs read of /dev/tty when available, else decline for non-TTY).
  if (!process.stdin.isTTY) {
    process.stderr.write('Red-SecretsXAI: no TTY for setup prompt; declining. Pass onSetupPrompt or mode:"password".\n');
    return false;
  }
  process.stderr.write('\nRed-SecretsXAI — first-time keymap setup\n');
  process.stderr.write('Create a local .red-xai-port keymap so you can encrypt without embedding the key?\n');
  process.stderr.write('Create .red-xai-port? [yes/no]: ');
  const buf = Buffer.alloc(32);
  const n = fs.readSync(0, buf, 0, 32, null);
  const line = buf.subarray(0, n).toString('utf8').trim().toLowerCase();
  return line === 'yes' || line === 'y';
}

function openPortSession(password, { portPath, onSetupPrompt, create }) {
  let N;
  try { N = native.load(); } catch (e) { throw new NativeLibraryError(e.message); }
  const port = defaultPortPath(portPath);
  const km = path.join(port, PORT_KXAI);
  if (fs.existsSync(km)) {
    try { return { sess: native.sessionOpen(password, km), td: null, kxai: Buffer.alloc(0) }; }
    catch (e) { mapErr(e); }
  }
  if (!create) throw new RedXAIError("No .red-xai-port keymap here yet. Encrypt once to create it, or use { mode: 'password' }.");
  const prompt = onSetupPrompt || defaultSetupPromptSync;
  const ok = !!prompt();
  if (!ok) throw new SetupDeclinedError();
  fs.mkdirSync(port, { recursive: true });
  try {
    const sess = native.sessionOpen(password, km);
    return { sess, td: null, kxai: Buffer.alloc(0) };
  } catch (e) { mapErr(e); }
}

function openPasswordSession(password) {
  try { native.load(); } catch (e) { throw new NativeLibraryError(e.message); }
  const td = fs.mkdtempSync(path.join(os.tmpdir(), 'redxai-'));
  const km = path.join(td, 'session.kxai');
  try {
    const sess = native.sessionOpen(password, km);
    const kxai = fs.readFileSync(km);
    return { sess, td, kxai };
  } catch (e) {
    try { fs.rmSync(td, { recursive: true, force: true }); } catch (_) {}
    mapErr(e);
  }
}

function closeSess(sess, td) {
  try { if (sess) native.sessionClose(sess); } catch (_) {}
  if (td) try { fs.rmSync(td, { recursive: true, force: true }); } catch (_) {}
}

function rejectImage(buf) {
  if (buf.length >= 8 && buf.subarray(0, 8).equals(PNG_SIG)) throw new NotRedSecretError(IMAGE_ERR);
}

function encryptFile(filePath, password, opts = {}) {
  const mode = opts.mode || 'port';
  const overwrite = !!opts.overwrite;
  if (!fs.existsSync(filePath)) throw new RedXAIError('File not found: ' + filePath);
  const out = filePath + FILE_EXT;
  if (fs.existsSync(out) && !overwrite) throw new FileExistsRedXAIError(out + ' already exists — not overwriting. Move it away or pass overwrite:true.');
  const name = path.basename(filePath);
  const data = fs.readFileSync(filePath);
  let sess, td, kxai, flags;
  try {
    if (mode === 'password') {
      ({ sess, td, kxai } = openPasswordSession(password));
      flags = F_PASSWORD;
    } else if (mode === 'port') {
      ({ sess, td, kxai } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: true }));
      flags = 0;
    } else throw new RedXAIError("mode must be 'port' or 'password'");
    const hdr = pack(flags, kxai, name);
    const blob = native.seal3(sess, data, hdr);
    const container = Buffer.concat([hdr, blob]);
    // Non-Python SDKs: binary container until A4/v0.4 image layer
    if (overwrite) fs.writeFileSync(out, container);
    else fs.writeFileSync(out, container, { flag: 'wx' });
    return out;
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}

function decryptFile(filePath, password, opts = {}) {
  const overwrite = !!opts.overwrite;
  if (!fs.existsSync(filePath)) throw new RedXAIError('File not found: ' + filePath);
  const raw = fs.readFileSync(filePath);
  rejectImage(raw);
  let flags, kxai, name, aad, rsx3;
  try { ({ flags, kxai, name, aad, rsx3 } = unpack(raw)); } catch (e) { mapErr(e); }
  const destDir = opts.outDir || path.dirname(path.resolve(filePath)) || '.';
  let outPath;
  try { outPath = resolveOutput(destDir, name, overwrite); }
  catch (e) { mapErr(e); }
  let sess = null, td = null;
  try {
    if (flags & F_PASSWORD) {
      td = fs.mkdtempSync(path.join(os.tmpdir(), 'redxai-'));
      const km = path.join(td, 'session.kxai');
      fs.writeFileSync(km, kxai);
      sess = native.sessionOpen(password, km);
    } else {
      ({ sess, td } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: false }));
    }
    const plain = native.open3(sess, rsx3, aad);
    if (overwrite) fs.writeFileSync(outPath, plain);
    else fs.writeFileSync(outPath, plain, { flag: 'wx' });
    return outPath;
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}

function encryptText(text, password, opts = {}) {
  if (typeof text !== 'string') throw new RedXAIError('text must be a string');
  const mode = opts.mode || 'port';
  let sess, td, kxai, flags;
  try {
    if (mode === 'password') {
      ({ sess, td, kxai } = openPasswordSession(password));
      flags = F_PASSWORD | F_TEXT;
    } else {
      ({ sess, td, kxai } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: true }));
      flags = F_TEXT;
    }
    const hdr = pack(flags, kxai, 'text');
    const blob = native.seal3(sess, Buffer.from(text, 'utf8'), hdr);
    return TEXT_PREFIX + Buffer.concat([hdr, blob]).toString('base64');
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}

function decryptText(blobOrStr, password, opts = {}) {
  let raw;
  try {
    const s = Buffer.isBuffer(blobOrStr) ? blobOrStr.toString('utf8').trim() : String(blobOrStr).trim();
    if (s.startsWith(TEXT_PREFIX)) raw = Buffer.from(s.slice(TEXT_PREFIX.length), 'base64');
    else if (s.startsWith('RXAI1.')) throw new NotRedSecretError('Older RXAI1 text; re-encrypt with 0.3.1+.');
    else raw = Buffer.from(s, 'base64');
  } catch (e) {
    if (e instanceof NotRedSecretError) throw e;
    throw new NotRedSecretError();
  }
  const { flags, kxai, aad, rsx3 } = unpack(raw);
  let sess = null, td = null;
  try {
    if (flags & F_PASSWORD) {
      td = fs.mkdtempSync(path.join(os.tmpdir(), 'redxai-'));
      const km = path.join(td, 'session.kxai');
      fs.writeFileSync(km, kxai);
      sess = native.sessionOpen(password, km);
    } else {
      ({ sess, td } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: false }));
    }
    return native.open3(sess, rsx3, aad).toString('utf8');
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}


function encryptFolder(srcDir, password, outPath, opts = {}) {
  if (opts.output === 'image') throw new RedXAIError('PNG archive output is available in the Python SDK only (v0.4 for other languages)');
  let sess, td;
  try {
    ({ sess, td } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: true }));
    return native.encryptFolder(sess, srcDir, outPath, opts);
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}
function decryptFolder(archivePath, password, destDir, opts = {}) {
  let sess, td;
  try {
    ({ sess, td } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: false }));
    require('fs').mkdirSync(destDir, { recursive: true });   // the core extracts into an existing directory
    return native.decryptFolder(sess, archivePath, destDir, opts);
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}
function encryptDrive(deviceOrImage, password, outPath, opts = {}) {
  if (opts.output === 'image') throw new RedXAIError('PNG archive output is available in the Python SDK only (v0.4 for other languages)');
  let sess, td;
  try {
    ({ sess, td } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: true }));
    return native.encryptDrive(sess, deviceOrImage, outPath, opts);
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}
function decryptDrive(archivePath, password, destPath, opts = {}) {
  let sess, td;
  try {
    ({ sess, td } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: false }));
    return native.decryptDrive(sess, archivePath, destPath, opts);
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}

// ---- parity with docs/api-js.md --------------------------------------------
const PY_ONLY = (what) => () => { throw new RedXAIError(`${what} is available in the Python SDK only (red-xai-encrypt on PyPI) until v0.4`); };
const toImage = PY_ONLY('toImage (red-X image output)');
const toBinary = PY_ONLY('toBinary (red-X image input)');
const rerender = PY_ONLY('rerender (red-X image re-render)');
const splitImages = PY_ONLY('splitImages (multi-image packages)');
const joinImages = PY_ONLY('joinImages (multi-image packages)');
const splitPortKey = PY_ONLY('splitPortKey (red-X key cards)');
const restoreFromCards = PY_ONLY('restoreFromCards (red-X key cards)');
const createPort = PY_ONLY('createPort (recovery-key port setup)');
const unlockPort = PY_ONLY('unlockPort (recovery-key unlock)');
const duressSeal = (passwords, payloads, opts) => native.duressSeal(passwords, payloads, opts);
const duressOpen = (password, blob, opts) => native.duressOpen(password, blob, opts);
class Ratchet {
  constructor(master32, salt16) { this._r = native.ratchetCreate(master32, salt16); }
  seal(buf, aad) { return this._r.seal(buf, aad); }
  open(buf, aad) { return this._r.open(buf, aad); }
  close() { this._r.close(); }
}
function archivePreview(archivePath, password, opts = {}) {
  let sess, td;
  try {
    ({ sess, td } = openPortSession(password, { portPath: opts.portPath, onSetupPrompt: opts.onSetupPrompt, create: false }));
    return native.archivePreview(sess, archivePath, opts);
  } catch (e) { mapErr(e); }
  finally { closeSess(sess, td); }
}

module.exports = {
  toImage, toBinary, rerender, splitImages, joinImages, splitPortKey, restoreFromCards, createPort, unlockPort,
  duressSeal, duressOpen, Ratchet, archivePreview,
  encryptFile, decryptFile, encryptText, decryptText, encryptFolder, decryptFolder, encryptDrive, decryptDrive,
  RedXAIError, WrongPasswordError, NotRedSecretError, NativeLibraryError,
  SetupDeclinedError, UnsafeFilenameError, FileExistsRedXAIError,
  UnsafeNameError, OutputExistsError, safeOutputName, resolveOutput,
  FILE_EXT, TEXT_PREFIX, IMAGE_ERR, defaultPortPath,
};
