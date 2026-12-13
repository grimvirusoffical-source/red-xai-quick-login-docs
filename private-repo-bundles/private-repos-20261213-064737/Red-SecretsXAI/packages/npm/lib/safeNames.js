'use strict';
const path = require('path');
const fs = require('fs');

const RESERVED = new Set([
  'CON','PRN','AUX','NUL','CONIN$','CONOUT$',
  ...'123456789'.split('').flatMap(i => [`COM${i}`, `LPT${i}`]),
]);

class UnsafeNameError extends Error {
  constructor(name, why) {
    super(`Refusing unsafe filename stored in the encrypted file (${why}): ${JSON.stringify(name)}`);
    this.name = 'UnsafeNameError';
    this.why = why;
    this.filename = name;
  }
}
class OutputExistsError extends Error {
  constructor(p) {
    super(`${p} already exists — not overwriting. Move it away or pass overwrite:true.`);
    this.name = 'OutputExistsError';
    this.path = p;
  }
}

function safeOutputName(name) {
  if (typeof name !== 'string' || name === '') throw new UnsafeNameError(name, 'empty');
  for (let i = 0; i < name.length; i++) {
    const c = name.charCodeAt(i);
    if (c < 32 || c === 127) throw new UnsafeNameError(name, 'NUL/control character');
  }
  if (name.includes('/') || name.includes('\\')) throw new UnsafeNameError(name, 'path separator');
  if (name === '.' || name === '..' || name.includes('..')) throw new UnsafeNameError(name, "'..' / '.'");
  if (name.includes(':')) throw new UnsafeNameError(name, 'drive letter / stream \':\'');
  if (path.isAbsolute(name)) throw new UnsafeNameError(name, 'absolute path');
  if (/^\.+$/.test(name)) throw new UnsafeNameError(name, 'dot-only name');
  if (name.endsWith('.') || name.endsWith(' ')) throw new UnsafeNameError(name, 'trailing dot/space');
  const stem = name.split('.')[0].replace(/\s+$/,'').toUpperCase();
  if (RESERVED.has(stem)) throw new UnsafeNameError(name, 'Windows reserved name');
  if (Buffer.byteLength(name, 'utf8') > 255) throw new UnsafeNameError(name, 'too long');
  return name;
}

function resolveOutput(outDir, name, overwrite) {
  const safe = safeOutputName(name);
  const dir = path.resolve(outDir || '.');
  const out = path.join(dir, safe);
  if (path.dirname(out) !== dir) throw new UnsafeNameError(name, 'escapes output directory');
  if (fs.existsSync(out) && !overwrite) throw new OutputExistsError(out);
  try {
    if (fs.lstatSync(out).isSymbolicLink()) throw new UnsafeNameError(name, 'output path is a symlink');
  } catch (e) {
    if (e.code !== 'ENOENT') throw e;
  }
  return out;
}

module.exports = { safeOutputName, resolveOutput, UnsafeNameError, OutputExistsError };
