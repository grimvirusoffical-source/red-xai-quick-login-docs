'use strict';
// Release regressions, run against the real librsx (no mocks).
const assert = require('assert'), fs = require('fs'), os = require('os'), path = require('path');
const R = require('../lib/index.js'); const N = require('../lib/native.js');
const d = fs.mkdtempSync(path.join(os.tmpdir(), 'rsx-js-reg-')); process.chdir(d);
process.env.RSX_PORT_PATH = path.join(d, '.red-xai-port');
// encryptFile / encryptText used to throw a readBigUInt64LE error (a second steal() shadowed the real one)
fs.writeFileSync('n.txt', 'hi');
const enc = R.encryptFile('n.txt', 'password', { onSetupPrompt: () => true }); fs.unlinkSync('n.txt');
assert.strictEqual(fs.readFileSync(R.decryptFile(enc, 'password'), 'utf8'), 'hi');
assert.strictEqual(R.decryptText(R.encryptText('hello', 'password', { mode: 'password' }), 'password'), 'hello');
// two folder calls in one process (koffi "Duplicate type name progress_cb")
fs.mkdirSync('src/s', { recursive: true }); fs.writeFileSync('src/s/a.txt', 'A');
for (const i of [1, 2]) {
  let seen = 0;
  R.encryptFolder('src', 'password', `f${i}.Red_SecretXAI`, { progress: () => { seen++; } });
  R.decryptFolder(`f${i}.Red_SecretXAI`, 'password', `out${i}`, { progress: () => {} });
  assert.strictEqual(fs.readFileSync(`out${i}/s/a.txt`, 'utf8'), 'A');
}
// cancel via AbortSignal
{ const ac = new AbortController(); ac.abort();
  assert.throws(() => R.encryptFolder('src', 'password', 'c.Red_SecretXAI', { signal: ac.signal })); }
// preview
const pv = R.archivePreview('f1.Red_SecretXAI', 'password');
assert.ok(pv.entries.some(e => e.path.endsWith('a.txt'))); assert.ok(pv.summary.files >= 1);
// decoy
const blob = R.duressSeal(['real', 'decoy'], ['R', 'D'], { slots: 8 });
assert.strictEqual(R.duressOpen('decoy', blob, { slots: 8 }).toString(), 'D');
assert.strictEqual(R.duressOpen('real', blob, { slots: 8 }).toString(), 'R');
// ratchet
{ const m = Buffer.alloc(32, 7), s = Buffer.alloc(16, 1); const tx = new R.Ratchet(m, s), rx = new R.Ratchet(m, s);
  assert.strictEqual(rx.open(tx.seal(Buffer.from('m1'))).toString(), 'm1'); tx.close(); tx.close(); rx.close(); }
// null / non-buffer plaintext
const sess = N.sessionOpen ? null : null; void sess;
assert.throws(() => N.seal3(null, null), TypeError);
// Python-only features fail clearly
for (const f of ['toImage', 'toBinary', 'rerender', 'splitImages', 'joinImages', 'splitPortKey', 'restoreFromCards', 'createPort', 'unlockPort'])
  assert.throws(() => R[f]('x', 'y'), /Python SDK only/, f);
console.log('JS regress OK');
