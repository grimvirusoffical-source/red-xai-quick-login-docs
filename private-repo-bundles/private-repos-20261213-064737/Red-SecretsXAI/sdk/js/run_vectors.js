'use strict';
const fs = require('fs');
const path = require('path');
const os = require('os');
process.env.RSX_ARGON2_M_KIB = process.env.RSX_ARGON2_M_KIB || '32';
process.env.RSX_ARGON2_T = process.env.RSX_ARGON2_T || '1';
process.env.RSX_ARGON2_P = process.env.RSX_ARGON2_P || '1';
const root = process.env.RSX_ROOT || path.resolve(__dirname, '../..');
const rsx = require('./index.js');
const VEC = path.join(root, 'vectors');
let fails = 0;
const pass = n => console.log('PASS', n);
const fail = (n, d='') => { console.log('FAIL', n, d); fails++; };
const H = s => Buffer.from(s || '', 'hex');
const load = n => JSON.parse(fs.readFileSync(path.join(VEC, n), 'utf8'));
const eq = (a, b) => Buffer.compare(Buffer.from(a), Buffer.from(b)) === 0;
const ptRule = n => {
  const o = Buffer.alloc(n);
  for (let i = 0; i < n; i++) o[i] = (i * 31 + 7) & 255;
  return o;
};

const abi = rsx.abiVersion();
console.log('abi', abi);
if (abi !== 2) { fail('abi', 'want 2'); process.exit(1); }

for (const v of load('sha256.json').vectors) {
  const msg = v.msg_hex !== undefined ? H(v.msg_hex) : Buffer.from(v.msg || '', 'utf8');
  eq(rsx.sha256(msg), H(v.hash)) ? pass('sha256/' + v.name) : fail('sha256/' + v.name);
}
for (const v of load('hmac_sha256.json').vectors) {
  eq(rsx.hmac(H(v.key_hex), H(v.msg_hex)), H(v.mac)) ? pass('hmac/' + v.name) : fail('hmac/' + v.name);
}
for (const v of load('hkdf_sha256.json').vectors) {
  eq(rsx.hkdf(H(v.ikm), H(v.salt), H(v.info), v.L), H(v.okm)) ? pass('hkdf/' + v.name) : fail('hkdf/' + v.name);
}
for (const v of load('chacha20_poly1305.json').vectors) {
  const pt = v.plaintext_ascii ? Buffer.from(v.plaintext_ascii, 'ascii') : H(v.plaintext);
  const { ct, tag } = rsx.aeadEncrypt(H(v.key), H(v.nonce), H(v.aad), pt);
  (eq(ct, H(v.ciphertext)) && eq(tag, H(v.tag))) ? pass('aead/' + v.name) : fail('aead/' + v.name);
}
for (const v of load('argon2id.json').vectors) {
  const got = rsx.argon2Ext(H(v.password_hex), H(v.salt_hex), H(v.secret_hex), H(v.ad_hex), v.t, v.m_kib, v.p, H(v.tag).length);
  eq(got, H(v.tag)) ? pass('argon2/' + v.name) : fail('argon2/' + v.name);
}
for (const v of load('rsx1.json').vectors) {
  const pw = Buffer.from(v.password || 'vector-password');
  const r = rsx.open1(pw, H(v.blob_hex));
  if (v.expect === 'OK') {
    (r.rc === 0 && eq(r.out, H(v.plaintext_hex))) ? pass('rsx1/' + v.name) : fail('rsx1/' + v.name, String(r.rc));
  } else {
    r.rc !== 0 ? pass('rsx1/' + v.name) : fail('rsx1/' + v.name, 'accepted');
  }
}
for (const v of load('rsx2.json').vectors) {
  const pw = Buffer.from(v.password || 'vector-password');
  const sk = H(v.server_key_hex || '20'.repeat(32));
  const r = rsx.open2(pw, sk, H(v.blob_hex));
  if (v.expect === 'OK') {
    (r.rc === 0 && eq(r.out, H(v.plaintext_hex))) ? pass('rsx2/' + v.name) : fail('rsx2/' + v.name, String(r.rc));
  } else {
    r.rc !== 0 ? pass('rsx2/' + v.name) : fail('rsx2/' + v.name, 'accepted');
  }
}

const r3 = load('rsx3.json');
const kxai = H(r3.session.kxai_hex);
(kxai.length === 87 && kxai[4] === 2) ? pass('rsx3/kxai_v2') : fail('rsx3/kxai_v2');
const km = path.join(os.tmpdir(), 'rsx_js_v2.kxai');
fs.writeFileSync(km, kxai);
const aad = Buffer.from(r3.user_aad, 'utf8');
const sess = new rsx.Session(Buffer.from(r3.session.password), km);
for (const v of r3.vectors) {
  const blob = H(v.blob_hex);
  if (v.expect === 'OK') {
    try {
      const got = sess.open3(aad, blob);
      eq(got, ptRule(v.plaintext_len)) ? pass('rsx3/' + v.name) : fail('rsx3/' + v.name);
    } catch (e) { fail('rsx3/' + v.name, e.message); }
  } else {
    try {
      sess.open3(aad, blob);
      fail('rsx3/' + v.name, 'accepted');
    } catch (_) { pass('rsx3/' + v.name); }
  }
}
// binding regressions (real lib)
try { sess.seal3(Buffer.alloc(0), null); fail('regress/null_pt', 'accepted'); } catch (e) { (e instanceof TypeError) ? pass('regress/null_pt') : fail('regress/null_pt', String(e)); }
try { sess.seal3(Buffer.alloc(0), 5); fail('regress/int_pt', 'accepted'); } catch (e) { (e instanceof TypeError) ? pass('regress/int_pt') : fail('regress/int_pt', String(e)); }
{
  const bl = sess.seal3(Buffer.from('a'), Buffer.from('x')); const tam = Buffer.from(bl); tam[tam.length - 1] ^= 1;
  try { sess.open3(Buffer.from('a'), tam); fail('regress/auth_map', 'accepted'); } catch (e) { e.code === -1 ? pass('regress/auth_map') : fail('regress/auth_map', String(e)); }
  try { sess.open3(Buffer.from('a'), Buffer.from('garbage-not-rsx')); fail('regress/format_map', 'accepted'); } catch (e) { e.code === -2 ? pass('regress/format_map') : fail('regress/format_map', String(e)); }
}
sess.close();

const decl = path.join(os.tmpdir(), 'rsx_js_declined.kxai');
try { fs.unlinkSync(decl); } catch (_) {}
const g = rsx.getMapSession(decl, Buffer.from('pw'), () => false);
(!g && !fs.existsSync(decl)) ? pass('getmap/setup_decline') : fail('getmap/setup_decline');
console.log(fails + ' failures');
process.exit(fails ? 1 : 0);
