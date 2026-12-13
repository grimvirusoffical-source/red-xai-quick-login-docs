import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseDeepLink, buildDeepLink, validStoreOrigin } from '../lib/deeplink.js';
import { normalizeListing, searchListings, listingsHtml, money, esc, MAX_LISTINGS } from '../lib/store.js';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.join(here, '..');
const read = (p) => fs.readFileSync(path.join(root, p), 'utf8');

test('deeplink.js is byte-identical to the web UI copy (one grammar, three parsers)', () => {
  assert.equal(read('lib/deeplink.js'), fs.readFileSync(path.join(root, '..', 'webui/static/js/lib/deeplink.js'), 'utf8'));
});

test('shared deep-link vectors (the Go launcher runs the same file)', () => {
  const { vectors } = JSON.parse(fs.readFileSync(path.join(root, '..', 'launcher/testdata/deeplinks.json'), 'utf8'));
  assert.ok(vectors.length >= 40);
  for (const v of vectors) {
    const got = parseDeepLink(v.link);
    if (v.want === null) assert.equal(got, null, v.name);
    else assert.deepEqual({ ...got, store: got?.store || '' }, { ...v.want, store: v.want.store || '' }, v.name);
  }
});

const good = { id: 7, appId: 'com.acme.stardrift', name: 'Star Drift', tagline: 'Drift', version: '1.0.0', ageRating: 'everyone', priceCents: 999, corePlayers: true };

test('normalizeListing keeps shown fields and drops junk', () => {
  assert.deepEqual(normalizeListing(good), { id: 7, appId: 'com.acme.stardrift', name: 'Star Drift', tagline: 'Drift', version: '1.0.0', ageRating: 'everyone', priceCents: 999, corePlayers: true });
  for (const bad of [null, 5, 'x', [], {}, { ...good, appId: 'NOT AN ID' }, { ...good, appId: 'com.acme.x"><script>' }, { ...good, priceCents: -1 }, { ...good, priceCents: '5' }, { ...good, priceCents: 1.5 }]) assert.equal(normalizeListing(bad), null, JSON.stringify(bad));
  const long = normalizeListing({ ...good, name: 'n'.repeat(500), tagline: 't'.repeat(500), ageRating: 'adults only', corePlayers: 'yes', id: -3 });
  assert.equal(long.name.length, 80); assert.equal(long.tagline.length, 160); assert.equal(long.ageRating, ''); assert.equal(long.corePlayers, false); assert.equal(long.id, 0);
  assert.equal(normalizeListing({ ...good, name: 5 }).name, good.appId);
});

test('money', () => { assert.equal(money(0), 'Free'); assert.equal(money(999), '$9.99'); assert.equal(money(5), '$0.05'); });

const store = 'https://store.example';
const resp = (status, body, ok = status >= 200 && status < 300) => ({ ok, status, json: async () => { if (body instanceof Error) throw body; return body; } });

test('searchListings builds the request, filters, and caps', async () => {
  let seen;
  const f = async (url, opts) => { seen = { url, opts }; return resp(200, [good, { appId: 'bad id' }, ...Array.from({ length: 60 }, (_, i) => ({ ...good, id: i + 1, appId: `com.acme.a${i}` }))]); };
  const out = await searchListings(f, store, 'star & drift');
  assert.equal(seen.url, 'https://store.example/v1/catalog/apps?q=star+%26+drift&limit=30');
  assert.equal(seen.opts.credentials, 'omit'); assert.equal(seen.opts.redirect, 'error');
  assert.equal(out.length, MAX_LISTINGS);
  assert.equal(out[0].name, 'Star Drift');
  const noq = []; await searchListings(async (u) => { noq.push(u); return resp(200, []); }, store);
  assert.equal(noq[0], 'https://store.example/v1/catalog/apps?limit=30');
});

test('searchListings errors are plain and specific', async () => {
  await assert.rejects(searchListings(async () => resp(200, []), 'http://evil.example'), /valid store/);
  await assert.rejects(searchListings(async () => resp(200, []), 'https://store.example/path'), /valid store/);
  await assert.rejects(searchListings(async () => { throw new TypeError('x'); }, store), /Could not reach/);
  await assert.rejects(searchListings(async () => resp(503, {}), store), /503/);
  await assert.rejects(searchListings(async () => resp(200, new SyntaxError('bad')), store), /not a listing/);
  await assert.rejects(searchListings(async () => resp(200, { apps: [] }), store), /not a listing/);
  assert.deepEqual(await searchListings(async () => resp(200, []), 'http://127.0.0.1:8080'), []);
});

test('listingsHtml: install links round-trip through the strict parser', () => {
  const l = normalizeListing(good);
  const h = listingsHtml([l], 'http://127.0.0.1:8080');
  const m = /data-testid="install" href="([^"]+)"/.exec(h);
  assert.ok(m);
  const link = m[1].replaceAll('&amp;', '&');
  assert.deepEqual(parseDeepLink(link), { action: 'install', app: 'com.acme.stardrift', store: 'http://127.0.0.1:8080' });
  assert.match(h, /href="http:\/\/127\.0\.0\.1:8080\/#\/app\/7"/);
  assert.match(h, /Star Drift/); assert.match(h, /\$9\.99/); assert.match(h, /Core Players/);
  assert.match(listingsHtml([], store), /Nothing matches/);
});

test('listingsHtml escapes everything the store sent', () => {
  const evil = '<img src=x onerror=alert(1)>"\'&';
  const h = listingsHtml([{ id: 1, appId: 'com.acme.ok', name: evil, tagline: evil, version: evil, ageRating: '', priceCents: 0, corePlayers: false }], store);
  assert.ok(!h.includes('<img'), h);
  assert.ok(!/onerror=alert\(1\)>/.test(h.replace(/&lt;img[^]*?&gt;/g, '')));
  assert.equal(esc('<>&"\''), '&lt;&gt;&amp;&quot;&#39;');
  // a listing that bypassed normalizeListing still cannot make a link from a bad app id
  const h2 = listingsHtml([{ id: 1, appId: 'x"onmouseover="alert(1)', name: 'n', tagline: '', version: '', ageRating: '', priceCents: 1, corePlayers: false }], store);
  assert.ok(!h2.includes('rottenapple://') && /Cannot be installed/.test(h2));
});

test('buildDeepLink refuses a bad store origin even for a good app', () => {
  assert.equal(buildDeepLink('install', 'com.acme.ok', 'http://evil.example'), null);
  assert.equal(buildDeepLink('install', 'com.acme.ok', 'https://store.example/'), null);
  assert.ok(buildDeepLink('install', 'com.acme.ok', 'https://store.example'));
  assert.ok(validStoreOrigin('http://localhost:3000'));
});

// ---- the manifest is part of the product: lock the permissions down

test('manifest is MV3 with minimal permissions and no content scripts', () => {
  const m = JSON.parse(read('manifest.json'));
  assert.equal(m.manifest_version, 3);
  assert.deepEqual(m.permissions, ['storage']);
  assert.deepEqual(m.host_permissions, ['http://127.0.0.1/*', 'http://localhost/*']);
  assert.deepEqual(m.optional_host_permissions, ['https://*/*']);
  assert.equal(m.content_scripts, undefined);
  assert.equal(m.web_accessible_resources, undefined);
  assert.equal(m.externally_connectable, undefined);
  assert.ok(!JSON.stringify(m).includes('<all_urls>'));
  assert.match(m.version, /^\d+\.\d+\.\d+$/);
  assert.match(m.content_security_policy.extension_pages, /script-src 'self'/);
  assert.ok(!/unsafe-/.test(m.content_security_policy.extension_pages));
  for (const f of [m.action.default_popup, m.options_page, m.background.service_worker, ...Object.values(m.icons), ...Object.values(m.action.default_icon)]) assert.ok(fs.existsSync(path.join(root, f)), f);
});

test('extension pages have no inline script, inline handlers or style attributes', () => {
  for (const f of ['popup.html', 'options.html']) {
    const h = read(f);
    for (const tag of h.match(/<script\b[^>]*>/g) || []) assert.match(tag, /\bsrc="/, `${f}: ${tag}`);
    assert.ok(!/\son[a-z]+\s*=/i.test(h), `${f}: inline handler`);
    assert.ok(!/\sstyle\s*=/i.test(h), `${f}: style attribute`);
    assert.ok(!/<script[^>]*>[^<]+<\/script>/.test(h), `${f}: inline script body`);
  }
});

test('source never evals, never writes innerHTML from raw store text', () => {
  for (const f of ['popup.js', 'options.js', 'background.js', 'lib/store.js']) {
    const s = read(f);
    assert.ok(!/\beval\s*\(|new Function\s*\(|document\.write/.test(s), f);
  }
  const popup = read('popup.js');
  // the only innerHTML in the popup is the output of listingsHtml(), which escapes
  const writes = popup.match(/innerHTML\s*=\s*[^;]+;/g) || [];
  assert.equal(writes.length, 1); assert.match(writes[0], /listingsHtml\(/);
});
