'use strict';
const path = require('path');
const fs = require('fs');
const binding = require(path.join(__dirname, 'build/Release/rsx.node'));

/**
 * GetMap setup hook (docs/spec/).
 * @param {string} keymapPath
 * @param {Buffer} passwordBuf
 * @param {() => boolean} [onSetup]  true=accept, false=decline. Decline creates nothing.
 * @returns {object|null} Session, or null if declined
 */
function getMapSession(keymapPath, passwordBuf, onSetup) {
  if (!fs.existsSync(keymapPath)) {
    if (!onSetup || !onSetup()) return null;
  }
  // Session(password, path) — matches N-API ctor; getMapSession(path, password) is the public order
  return new binding.Session(passwordBuf, keymapPath);
}

module.exports = { ...binding, getMapSession };
