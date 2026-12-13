import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { esc, html, raw, safeUrl } from '../static/js/lib/html.js';
import { matchRoute, parseHash, href } from '../static/js/lib/router.js';
import { resolveTheme, normalizeTheme, applyTheme, loadPref, savePref } from '../static/js/lib/theme.js';
import { money, parseDollars, mmss, bytes, plural } from '../static/js/lib/fmt.js';
import { createApi, ApiError, errorText, idem } from '../static/js/lib/api.js';
import { buildDeepLink, parseDeepLink, validStoreOrigin } from '../static/js/lib/deeplink.js';
import { navItems } from '../static/js/lib/nav.js';
import { formValues, rotateIdem, payGuard } from '../static/js/lib/forms.js';

const HOSTILE = `<img src=x onerror=alert(1)>"'\``;

test('html escapes everything interpolated, but not nested html', () => {
  assert.equal(String(html`<p>${HOSTILE}</p>`), '<p>&lt;img src=x onerror=alert(1)&gt;&quot;&#39;&#96;</p>');
  assert.equal(String(html`<b>${html`<i>${'<x>'}</i>`}</b>`), '<b><i>&lt;x&gt;</i></b>');
  assert.equal(String(html`${[html`<a>`, '<b>']}`), '<a>&lt;b&gt;');
  assert.equal(String(html`${false}${null}${undefined}|${0}`), '|0');
  assert.equal(String(html`${raw('<hr>')}`), '<hr>');
  assert.equal(esc(`a&b`), 'a&amp;b');
});

test('an attribute value cannot break out of its quotes', () => {
  const out = String(html`<a title="${'" onmouseover="x'}">`);
  assert.ok(!out.includes('" onmouseover'));
  assert.ok(out.includes('&quot; onmouseover'));
});

test('safeUrl allows http(s), same-site paths and hashes only', () => {
  for (const ok of ['https://a.example/x', 'http://a.example', '/v1/x', '#/store']) assert.equal(safeUrl(ok), ok);
  for (const bad of ['javascript:alert(1)', ' javascript:alert(1)', 'data:text/html,x', '//evil.example', 'vbscript:x', 'file:///etc/passwd', '']) assert.equal(safeUrl(bad), '#', bad);
});

test('router matches routes, params and queries', () => {
  assert.deepEqual(matchRoute('#/app/12?x=1&y=a%20b'), { name: 'app', params: { id: '12' }, query: { x: '1', y: 'a b' } });
  assert.equal(matchRoute('').name, 'store');
  assert.equal(matchRoute('#/store/').name, 'store');
  assert.equal(matchRoute('#/core-players').name, 'coreplayers');
  assert.equal(matchRoute('#/nope').name, 'notfound');
  assert.equal(matchRoute('#/app/%E0%A4%A').name, 'notfound'); // bad escape: no crash
  assert.equal(matchRoute('#/owner?tab=pricing').query.tab, 'pricing');
  assert.deepEqual(parseHash('#/a?%zz=1&b=2').query, { b: '2' });
  assert.equal(href('app', { id: 7 }), '#/app/7');
});

test('theme: dark by default; system follows the OS; light on request', () => {
  assert.equal(normalizeTheme(undefined), 'dark');
  assert.equal(normalizeTheme('purple'), 'dark');
  assert.equal(resolveTheme('system', true), 'dark');
  assert.equal(resolveTheme('system', false), 'light');
  assert.equal(resolveTheme('light', true), 'light');
  const doc = { documentElement: { dataset: {} } };
  assert.equal(applyTheme(doc, 'system', false), 'light');
  assert.equal(doc.documentElement.dataset.themePref, 'system');
  const mem = new Map();
  const st = { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => mem.set(k, v) };
  assert.equal(loadPref(st), 'dark');
  savePref(st, 'light');
  assert.equal(loadPref(st), 'light');
  assert.equal(loadPref({ getItem() { throw new Error('blocked'); } }), 'dark');
});

test('money formats and parses without floating-point surprises', () => {
  assert.equal(money(999), '$9.99');
  assert.equal(money(0), 'Free');
  assert.equal(money(0, { free: '$0.00' }), '$0.00');
  assert.equal(money(10000), '$100.00');
  assert.equal(money(123456789), '$1,234,567.89');
  assert.equal(parseDollars('9.99'), 999);
  assert.equal(parseDollars('$ 12.5'), 1250);
  assert.equal(parseDollars('0.29'), 29);
  assert.equal(parseDollars('1.10'), 110);
  assert.equal(parseDollars('4'), 400);
  for (const bad of ['', 'six', '1.234', '-1', '1,000', '1e3', '.', '12.', null, undefined]) assert.equal(parseDollars(bad), null, String(bad));
  assert.equal(mmss(125000), '2:05');
  assert.equal(bytes(1536), '1.5 KB');
  assert.equal(plural(1, 'skip'), '1 skip');
  assert.equal(plural(2, 'skip'), '2 skips');
});

function fakeFetch(handler) {
  const calls = [];
  const f = async (url, init) => {
    calls.push({ url, init });
    const r = await handler(url, init, calls.length);
    return { ok: r.status < 400, status: r.status, headers: { get: (k) => (r.headers || {})[k] || null }, text: async () => (r.body === undefined ? '' : JSON.stringify(r.body)), blob: async () => 'BLOB' };
  };
  f.calls = calls;
  return f;
}

test('api client sends the token, parses errors and reports 401', async () => {
  let unauthorized = 0;
  const f = fakeFetch(async (url) => (url === '/v1/x' ? { status: 200, body: { ok: 1 } } : url === '/v1/bad' ? { status: 402, body: { error: 'payment_declined', message: 'the payment method was declined' } } : { status: 401, body: { error: 'unauthorized', message: 'sign in' } }));
  const api = createApi({ fetchImpl: f, getToken: () => 'ra_sess_abc', onUnauthorized: () => { unauthorized++; } });
  assert.deepEqual(await api.get('/v1/x'), { ok: 1 });
  assert.equal(f.calls[0].init.headers.Authorization, 'Bearer ra_sess_abc');
  await assert.rejects(api.post('/v1/bad', {}), (e) => e instanceof ApiError && e.status === 402 && e.code === 'payment_declined');
  assert.equal(f.calls[1].init.headers['Content-Type'], 'application/json');
  await assert.rejects(api.get('/v1/me'), (e) => e.status === 401);
  assert.equal(unauthorized, 1);
  await api.get('/v1/x', { token: null });
  assert.equal(f.calls[3].init.headers.Authorization, undefined);
  assert.equal(await api.blob('/v1/x'), 'BLOB');
});

test('api client retries once after the step-up dialog, and not when cancelled', async () => {
  let n = 0;
  const f = fakeFetch(async () => (++n === 1 ? { status: 403, body: { error: 'step_up_required', message: 'code first' } } : { status: 200, body: { ok: true } }));
  let asked = 0;
  const api = createApi({ fetchImpl: f, onStepUp: async () => { asked++; return true; } });
  assert.deepEqual(await api.put('/v1/owner/pricing', {}), { ok: true });
  assert.equal(asked, 1);
  assert.equal(f.calls.length, 2);
  n = 0;
  const api2 = createApi({ fetchImpl: f, onStepUp: async () => false });
  await assert.rejects(api2.put('/v1/owner/pricing', {}), (e) => e.code === 'step_up_required');
  // a second step_up_required after the retry is not asked again (no loop)
  const f3 = fakeFetch(async () => ({ status: 403, body: { error: 'step_up_required' } }));
  let asks = 0;
  const api3 = createApi({ fetchImpl: f3, onStepUp: async () => { asks++; return true; } });
  await assert.rejects(api3.post('/v1/x', {}));
  assert.equal(asks, 1);
  assert.equal(f3.calls.length, 2);
});

test('idempotency keys are valid for the server rule and unique', () => {
  const re = /^[A-Za-z0-9_.:-]{8,80}$/;
  const seen = new Set();
  for (let i = 0; i < 500; i++) { const k = idem('buy'); assert.match(k, re); assert.ok(!seen.has(k)); seen.add(k); }
  assert.match(idem('x'.repeat(200)), re);
});

test('errorText is plain and never throws', () => {
  assert.equal(errorText(new ApiError(402, 'payment_declined', 'declined')), 'declined');
  const e = new ApiError(429, 'rate', ''); e.retryAfter = 12;
  assert.match(errorText(e), /12 seconds/);
  assert.equal(errorText(new ApiError(500, '', '')), 'HTTP 500');
  assert.equal(errorText(new Error('boom')), 'boom');
  assert.equal(errorText(null), 'null');
});

test('deep links: the shared vectors give the same answer as the launcher and extension must', () => {
  const v = JSON.parse(readFileSync(new URL('../../launcher/testdata/deeplinks.json', import.meta.url)));
  assert.ok(v.vectors.length >= 40);
  for (const c of v.vectors) assert.deepEqual(parseDeepLink(c.link), c.want, c.name);
});

test('deep links are built only from validated parts, and round-trip', () => {
  const l = buildDeepLink('install', 'com.acme.game', 'https://store.example.com');
  assert.deepEqual(parseDeepLink(l), { action: 'install', app: 'com.acme.game', store: 'https://store.example.com' });
  assert.equal(buildDeepLink('install', 'Com.Acme', 'https://s.example'), null);
  assert.equal(buildDeepLink('install', 'com.acme.game', 'http://evil.example'), null);
  assert.equal(buildDeepLink('install', 'com.acme.game', 'https://s.example/path'), null);
  assert.equal(buildDeepLink('delete', 'com.acme.game', 'https://s.example'), null);
  assert.equal(buildDeepLink('open', 'com.acme.game'), 'rottenapple://open?app=com.acme.game');
  assert.ok(validStoreOrigin('http://127.0.0.1:18080'));
  assert.ok(!validStoreOrigin('http://127.0.0.1.evil.example'));
  assert.ok(!validStoreOrigin('javascript:alert(1)'));
});

test('nav shows only what a role can use (the server still decides)', () => {
  const names = (me) => navItems(me).map((i) => i[0]);
  assert.deepEqual(names(null), ['store', 'coreplayers']);
  assert.deepEqual(names({ roles: ['user'] }), ['store', 'coreplayers', 'music', 'ads', 'dev', 'account']);
  assert.ok(names({ roles: ['user', 'admin'] }).includes('admin'));
  assert.ok(!names({ roles: ['user', 'admin'] }).includes('owner'));
  assert.ok(names({ roles: ['owner'] }).includes('owner'));
});

test('form values: strings only, unchecked boxes absent; payment keys rotate only on a 402', async () => {
  class FD { constructor(f) { this.f = f; } entries() { return this.f.entries(); } }
  assert.deepEqual(formValues({ entries: () => [['a', '1'], ['file', { name: 'x' }], ['b', 'on']] }, FD), { a: '1', b: 'on' });
  const input = { value: 'old' };
  const el = { querySelector: (s) => (s === 'input[name=idem]' ? input : null) };
  const guarded = payGuard('buy', (p) => `${p}-new-key`, async () => { throw Object.assign(new Error('declined'), { status: 402 }); });
  await assert.rejects(guarded({}, {}, {}, el));
  assert.equal(input.value, 'buy-new-key');
  input.value = 'keep';
  const net = payGuard('buy', (p) => `${p}-new-key`, async () => { throw Object.assign(new Error('network'), { status: 0 }); });
  await assert.rejects(net({}, {}, {}, el));
  assert.equal(input.value, 'keep', 'a network failure keeps the key so a retry cannot charge twice');
  rotateIdem(null, () => 'x'); // no form: no crash
});

test('nav: the moderation page link is for owners only', () => {
  const names = (me) => navItems(me).map((i) => i[0]);
  assert.ok(!names({ roles: ['admin'] }).includes('ownerPanel'));
  assert.ok(names({ roles: ['owner'] }).includes('ownerPanel'));
});
