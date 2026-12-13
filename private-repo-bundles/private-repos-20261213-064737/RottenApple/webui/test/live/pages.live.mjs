// Runs the real page code (load + view) against a live demo server, as each role. It exists to catch
// the UI and the API disagreeing about a field name or shape. Started by webui/live_test.go, which
// sets RA_URL, RA_PASSWORD and RA_SEEDS (a JSON map of email to authenticator seed).
import test from 'node:test';
import assert from 'node:assert/strict';
import { createApi } from '../../static/js/lib/api.js';
import { totp } from '../support/totp.js';
import store from '../../static/js/pages/store.js';
import appPage from '../../static/js/pages/appPage.js';
import coreplayers from '../../static/js/pages/coreplayers.js';
import music from '../../static/js/pages/music.js';
import ads from '../../static/js/pages/ads.js';
import account from '../../static/js/pages/account.js';
import dev from '../../static/js/pages/dev.js';
import admin from '../../static/js/pages/admin.js';
import owner from '../../static/js/pages/owner.js';

const URL_ = process.env.RA_URL;
const PW = process.env.RA_PASSWORD;
const SEEDS = JSON.parse(process.env.RA_SEEDS || '{}');
if (!URL_) { test('live server not configured', { skip: 'RA_URL not set (run via go test ./webui)' }, () => {}); }

let usedAt = {};
async function session(email) {
  let token = null;
  const api = createApi({ base: URL_, getToken: () => token });
  const r = await api.post('/v1/login', { email, password: PW }, { token: null });
  token = r.token;
  if (r.step === 'totp') {
    // one code per 30 s step: wait for the next step if this account already used the current one
    const step = () => Math.floor(Date.now() / 30000);
    while (usedAt[email] === step()) await new Promise((res) => setTimeout(res, 500));
    usedAt[email] = step();
    await api.post('/v1/2fa/verify', { code: totp(SEEDS[email]) });
  }
  const me = (await api.get('/v1/me')).account;
  const config = await api.get('/v1/config');
  return { api, me, config, token: () => token };
}

const ctxFor = (s, name, query = {}, params = {}) => ({ api: s.api, me: s.me, config: s.config, origin: URL_, state: {}, getToken: s.token, route: { name, params, query } });
async function draw(s, page, query, params) {
  const c = ctxFor(s, page.name, query, params);
  assert.equal(page.access(s.me), true, `${page.name} should be open to ${s.me ? s.me.email : "a guest"}`);
  const data = await page.load(c);
  const out = String(page.view(data, c));
  assert.ok(out.length > 50, `${page.name} drew nothing`);
  assert.ok(!/undefined|\[object |NaN|null</.test(out.replace(/data-[a-z-]+="[^"]*"/g, '')), `${page.name} ${JSON.stringify(query)} shows a raw JS value: ${(out.match(/.{40}(undefined|\[object |NaN).{40}/) || [''])[0]}`);
  return out;
}

if (URL_) {
  test('a guest can browse the store and an app page', async () => {
    const api = createApi({ base: URL_ });
    const config = await api.get('/v1/config');
    const s = { api, me: null, config, token: () => null };
    const out = await draw({ ...s, me: null }, { ...store, access: () => true }, {});
    assert.match(out, /Star Drift/);
    const apps = await api.get('/v1/catalog/apps');
    const star = apps.find((a) => a.name === 'Star Drift');
    const page = await draw({ ...s, me: null }, { ...appPage, access: () => true }, {}, { id: String(star.id) });
    assert.match(page, /Sign in to buy/);
    const cp = await draw({ ...s, me: null }, { ...coreplayers, access: () => true }, {});
    assert.match(cp, /Star Drift/);
  });

  test('a customer: store, app, account, ads, music, developer (become a dev)', async () => {
    const s = await session('user@demo.test');
    await draw(s, store, {});
    const apps = await s.api.get('/v1/catalog/apps');
    const star = apps.find((a) => a.name === 'Star Drift');
    assert.match(await draw(s, appPage, {}, { id: String(star.id) }), /Buy for \$9\.99/);
    await draw(s, account, {});
    await draw(s, ads, {});
    for (const tab of ['listen', 'playlists', 'rooms', 'artist']) await draw(s, music, { tab });
    await draw(s, music, { tab: 'listen', q: 'spore' });
    assert.match(await draw(s, dev, {}), /Become a developer/);
    assert.equal(admin.access(s.me), 'forbidden');
    assert.equal(owner.access(s.me), 'forbidden');
  });

  test('the artist sees the artist tab as verified', async () => {
    const s = await session('artist@demo.test');
    assert.match(await draw(s, music, { tab: 'artist' }), /Upload a track/);
  });

  test('the applicant sees the waiting certificate request', async () => {
    const s = await session('applicant@demo.test');
    assert.match(await draw(s, dev, {}), /Pat Applicant/);
  });

  test('the developer: every tab, with the demo team, app and key', async () => {
    const s = await session('dev@demo.test');
    assert.match(await draw(s, dev, { tab: 'team' }), /Acme Games/);
    assert.match(await draw(s, dev, { tab: 'builds' }), /Builds/);
    assert.match(await draw(s, dev, { tab: 'keys' }), /API keys/);
    assert.match(await draw(s, dev, { tab: 'tokens' }), /store\.read/);
    const list = await draw(s, dev, { tab: 'apps' });
    assert.match(list, /Star Drift/);
    const mine = await s.api.get('/v1/dev/apps');
    for (const a of mine) assert.match(await draw(s, dev, { tab: 'apps', app: String(a.id) }), /listing/);
  });

  test('the admin: every tab', async () => {
    const s = await session('admin@demo.test');
    for (const tab of ['certs', 'apps', 'ads', 'artists', 'moderation', 'accounts']) await draw(s, admin, { tab });
    assert.match(await draw(s, admin, { tab: 'certs' }), /applicant@demo\.test/);
    assert.match(await draw(s, admin, { tab: 'apps' }), /Rot Pit/);
  });

  test('the owner: every tab', async () => {
    const s = await session('owner@demo.test');
    for (const tab of ['admins', 'approvals', 'moderation', 'pricing', 'discounts', 'audit']) await draw(s, owner, { tab });
    assert.match(await draw(s, owner, { tab: 'admins' }), /admin@demo\.test/);
    assert.match(await draw(s, owner, { tab: 'discounts' }), /Quiet Notes/);
  });
}
