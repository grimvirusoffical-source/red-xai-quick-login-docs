import test from 'node:test';
import assert from 'node:assert/strict';
import { view as storeView, adBar } from '../static/js/pages/store.js';
import { view as appView, quoteLines } from '../static/js/pages/appPage.js';
import { view as ownerView, priceUpdates, priceInputValue, normApprovals } from '../static/js/pages/owner.js';
import { view as adminView } from '../static/js/pages/admin.js';
import { view as devView, listingBody } from '../static/js/pages/dev.js';
import { view as accountView, ageSection } from '../static/js/pages/account.js';
import { ageNote } from '../static/js/pages/store.js';
import { view as adsView, checkAdForm } from '../static/js/pages/ads.js';
import { view as musicView, playerBar } from '../static/js/pages/music.js';
import { view as cpView } from '../static/js/pages/coreplayers.js';
import { view as authView } from '../static/js/pages/auth.js';
import owner from '../static/js/pages/owner.js';
import admin from '../static/js/pages/admin.js';
import dev from '../static/js/pages/dev.js';
import account from '../static/js/pages/account.js';
import { view as aboutView } from '../static/js/pages/about.js';
import { modRunBody } from '../static/js/lib/staff.js';

const X = '<script>alert(1)</script>';
const noScript = (s) => assert.ok(!String(s).includes('<script>'), 'unescaped markup in output');
const cfgFake = { payments: { provider: 'stub', enabled: true, fakeMoney: true }, testPaymentTokens: ['tok_ok', 'tok_declined'] };
const app = { id: 1, appId: 'com.acme.game', name: X, tagline: X, description: X, genres: [X], ageRating: '18+', contentFlags: [X], corePlayers: true, minOS: '13', minRamMB: 512, archs: ['arm64'], priceCents: 999, version: '1.0.0' };

test('store page escapes hostile app data and shows a count', () => {
  noScript(storeView({ q: X, genre: '', genres: ['games'], apps: [app], me: null, ad: null }));
  assert.match(String(storeView({ q: '', genre: '', genres: [], apps: [], me: null })), /No apps match/);
  noScript(adBar({ id: 1, mediaKind: 'image', mediaUrl: '/v1/ads/1/media', title: X }));
  assert.equal(String(adBar(null)), '');
});

test('app page: guest, buyer, owner-of-app and free variants', () => {
  const base = { app, quote: { listCents: 999, payCents: 999, discountCents: 0, free: false, owned: false }, products: [], config: cfgFake, origin: 'https://store.example.com', idem: 'buy-1234567890' };
  const guest = String(appView({ ...base, me: null }));
  assert.match(guest, /signin-to-buy/); assert.ok(!guest.includes('data-testid="buy"'));
  const buyer = String(appView({ ...base, me: { id: 5 } }));
  assert.match(buyer, /data-testid="buy-form"/); assert.match(buyer, /FAKE MONEY/); assert.match(buyer, /\$9\.99/);
  noScript(buyer);
  const owned = String(appView({ ...base, me: { id: 5 }, quote: { ...base.quote, owned: true } }));
  assert.match(owned, /rottenapple:\/\/install\?app=com\.acme\.game&amp;store=https%3A%2F%2Fstore\.example\.com/);
  assert.ok(!owned.includes('buy-form'));
  const free = String(appView({ ...base, me: { id: 5 }, quote: { ...base.quote, free: true, payCents: 0 } }));
  assert.match(free, /data-action="claim"/);
  const nolink = String(appView({ ...base, origin: 'http://evil.example', me: { id: 5 }, quote: { ...base.quote, owned: true } }));
  assert.ok(!nolink.includes('rottenapple://'), 'no install link for an untrusted store origin');
  const disc = String(quoteLines({ listCents: 1000, discountCents: 100, discountPct: 10, tier: 'Blight', payCents: 900 }));
  assert.match(disc, /Blight/); assert.match(disc, /\$9\.00/);
  const off = String(appView({ ...base, me: { id: 5 }, config: { payments: { enabled: false } } }));
  assert.match(off, /not set up/);
});

test('owner pricing helpers: dollars to cents, percent, only changes', () => {
  const items = [{ key: 'a', label: 'A', unit: 'cents', value: 500 }, { key: 'p', label: 'P', unit: 'percent', value: 5 }];
  assert.equal(priceInputValue(items[0]), '5.00'); assert.equal(priceInputValue(items[1]), '5');
  assert.deepEqual(priceUpdates(items, { 'p:a': '6.50', 'p:p': '5' }), { updates: [{ key: 'a', value: 650 }] });
  assert.deepEqual(priceUpdates(items, { 'p:a': '5.00' }), { updates: [] });
  assert.match(priceUpdates(items, { 'p:a': 'six' }).error, /not a price/);
  assert.match(priceUpdates(items, { 'p:p': '5.5' }).error, /not a percentage/);
  assert.deepEqual(normApprovals({ Mode: 'all', SelectedAdmins: [2], Commands: ['ban'] }), { mode: 'all', selectedAdmins: [2], commands: ['ban'] });
  assert.deepEqual(normApprovals({ mode: 'off' }), { mode: 'off', selectedAdmins: [], commands: [] });
});

test('page access rules by role', () => {
  const user = { roles: ['user'] }, adm = { roles: ['user', 'admin'] }, own = { roles: ['owner'] };
  assert.equal(owner.access(null), 'signin'); assert.equal(owner.access(user), 'forbidden'); assert.equal(owner.access(adm), 'forbidden'); assert.equal(owner.access(own), true);
  assert.equal(admin.access(null), 'signin'); assert.equal(admin.access(user), 'forbidden'); assert.equal(admin.access(adm), true); assert.equal(admin.access(own), true);
  assert.equal(dev.access(null), 'signin'); assert.equal(dev.access(user), true);
  assert.equal(account.access(null), 'signin');
});

test('owner, admin, dev, account, ads, music and core players views escape hostile data', () => {
  const cfg = cfgFake;
  const pricing = { book: { items: [{ key: 'k', label: X, note: X, unit: 'cents', value: 100, period: 'once', proposal: true }] }, plans: [{ key: 'spore', name: X, period: 'month', cents: 500, grants: [X] }], discountApps: [{ app: 1, tiers: ['spore'] }] };
  for (const tab of ['admins', 'approvals', 'moderation', 'pricing', 'discounts', 'audit']) {
    const d = { tab, config: cfg, admins: [{ id: 2, email: X, status: 'active' }], accounts: [{ id: 1, email: X, roles: ['user'], status: 'active', totp: false }], approvals: { mode: 'all', selectedAdmins: [], commands: [] }, pending: [{ id: 1, command: X, targetKind: 'account', target: 1, reasonCode: 'other', reason: X, state: 'pending', requestedMs: 0 }], actions: [], pricing, apps: [{ id: 1, name: X, priceCents: 100 }], audit: [{ ms: 0, actor: 1, kind: X, subject: X, detail: X }], aq: X };
    noScript(ownerView(d));
  }
  const q = [{ version: { id: 1, version: X, buildNum: 1, scanVerdict: 'clean', scanHigh: 0, scanMedium: 0, scanLow: 0, submittedMs: 0 }, appName: X, appId: X }];
  for (const tab of ['certs', 'apps', 'ads', 'artists', 'moderation', 'accounts']) {
    noScript(adminView({ tab, certs: [{ id: 1, email: X, profileName: X, idName: X, idStatus: 'verified', over18: true, nameMatch: true, state: 'ready', note: X }], queue: q, ads: [{ id: 1, title: X, about: X, link: 'https://x.example', placement: 'side', state: 'submitted', mediaKind: 'image', mediaW: 1, mediaH: 1, mediaBytes: 1, authCents: 1 }], artists: [{ id: 1, name: X, state: 'unverified', idStatus: 'verified', idName: X, selfieStatus: 'verified', distributorName: X, rights: true, proofState: 'submitted', nameFlag: true, note: X }], actions: [], accounts: [], aq: '' }));
  }
  const me = { id: 1, email: X, roles: ['user'] };
  assert.match(String(devView({ me, tab: 'team', cert: null, config: cfg })), /Become a developer/);
  assert.match(String(devView({ me, tab: 'team', cert: { state: 'pending_id', profileName: X, note: X }, config: cfg })), /Waiting for the ID check/);
  noScript(devView({ me, tab: 'team', cert: { state: 'denied', profileName: X, note: X }, config: cfg }));
  const dme = { ...me, roles: ['user', 'dev'] };
  noScript(devView({ me: dme, tab: 'team', team: { id: 1, name: X, level: 1, seatsMax: 3, seatChangesThisWeek: 0, seats: [{ slot: 1, account: 1, role: 'team-admin' }] }, config: cfg }));
  noScript(devView({ me: dme, tab: 'keys', keys: [{ id: 1, name: X, env: 'live', allServices: true, services: [], status: 'active', lastUsedMs: 0 }], newSecret: X, config: cfg }));
  noScript(devView({ me: dme, tab: 'tokens', tokens: [{ id: 1, name: X, scopes: [X], neverExpires: false, expiresMs: 0, status: 'active' }], scopes: { apps: { store: [{ name: X, write: true, about: X }] } }, config: cfg }));
  noScript(devView({ me: dme, tab: 'builds', builds: [{ appId: X, version: X, buildNum: 1, channel: 'x', size: 1, declared: [X], state: 'uploaded' }], config: cfg }));
  noScript(devView({ me: dme, tab: 'apps', apps: [{ id: 1, name: X, appId: X, status: 'live', priceCents: 0 }], app, versions: [], products: [{ key: X, name: X, kind: 'consumable', priceCents: 99, active: true }], builds: [], genres: { genres: [X], contentFlags: [X], ageRatings: ['everyone'] }, config: cfg }));
  noScript(accountView({ me, config: cfg, origin: 'https://s.example', subs: [{ id: 1, plan: 'spore', state: 'active', periodEndMs: 0, priceCents: 500, cancelAtEnd: true, pendingPlan: '' }], orders: [{ id: 1, kind: X, amountCents: 1, state: 'paid', createdMs: 0 }], ents: [{ key: X }], library: [{ id: 1, appId: 'com.a.b', name: X, priceCents: 0 }], plans: pricing.plans, idems: { spore: 'sub-12345678' } }));
  noScript(adsView({ config: cfg, pricing: { book: { items: [] } }, ads: [{ id: 1, title: X, state: 'approved', placement: 'side', link: 'https://x.example', mediaKind: 'image', mediaW: 1, mediaH: 1, mediaBytes: 1, endsMs: 86400000 * 3 }], reports: { 1: { impressions: 3, clicks: 1 } }, templates: [{ name: 'a', title: X, w: 1, h: 1, description: X }], idem: 'ad-12345678', renewIdem: { 1: 'renew-123456' }, nowMs: 0 }));
  noScript(musicView({ me, tab: 'listen', q: X, premium: false, likes: [], playlists: [], results: [{ id: 1, title: X, artistName: X, durationMs: 1000 }], likedIds: new Set() }, { state: {} }));
  for (const tab of ['playlists', 'rooms', 'artist']) noScript(musicView({ me, tab, q: '', premium: true, likes: [], playlists: [{ id: 1, name: X, tracks: [] }], results: [], likedIds: new Set(), playlist: { id: 1, name: X, owner: 1, canEdit: true, shareToken: X, items: [{ track: 1, title: X, artist: X, available: true }] }, artist: { name: X, state: 'unverified', idStatus: 'verified', selfieStatus: 'none', proofState: 'none', note: X } }, { state: { roomMsg: X } }));
  noScript(playerBar({ status: 'adbreak', adBreak: { minWaitMs: 15000, ad: { mediaKind: 'image', mediaUrl: '/x', title: X, about: X } }, message: X }, 5000));
  assert.match(String(cpView({ apps: [] })), /Not built yet/);
  noScript(cpView({ apps: [app] }));
  for (const a of [{}, { step: 'totp', error: X }, { step: 'enroll', secret: X, uri: X }, { step: 'codes', codes: [X] }, { step: 'recovery' }, { mode: 'signup' }]) noScript(authView({ auth: a }));
});

test('ad form checks and moderation body', () => {
  const ok = { title: 'T', about: 'A', link: 'https://x.example' };
  const png = { size: 100, type: 'image/png' };
  assert.equal(checkAdForm(ok, png), '');
  assert.match(checkAdForm({ ...ok, link: 'http://x.example' }, png), /https/);
  assert.match(checkAdForm({ ...ok, link: 'javascript:alert(1)' }, png), /https/);
  assert.match(checkAdForm({ ...ok, title: 'x'.repeat(41) }, png), /title/);
  assert.match(checkAdForm(ok, { size: 3 << 20, type: 'image/png' }), /too big/);
  assert.match(checkAdForm(ok, null), /Choose/);
  assert.equal(checkAdForm(ok, { size: 20 << 20, type: 'video/mp4' }), '');
  assert.deepEqual(modRunBody({ command: 'ban', account: '7', reasonCode: 'fraud', reason: ' x ', hours: '2' }), { command: 'ban', reasonCode: 'fraud', reason: 'x', account: 7, durationSeconds: 7200 });
  assert.equal(modRunBody({ command: 'ban', account: '7', reasonCode: 'fraud', reason: 'x', permanent: 'on', hours: '2' }).permanent, true);
  assert.deepEqual(listingBody({ name: 'N', tagline: 't', description: 'd', genres: 'games, racing', ageRating: 'everyone', contentFlags: '', corePlayers: '', minOS: '', archs: 'arm64', price: '4.99', minRamMB: '512' }).priceCents, 499);
  assert.throws(() => listingBody({ price: 'free' }), /dollars/);
});

test('age group notes: what each group sees; legacy under-13 accounts are closed', () => {
  assert.match(String(ageNote(null)), /all ages/);
  assert.match(String(ageNote({ ageBand: 'under13' })), /hidden for your age group/);
  assert.match(String(ageNote({ ageBand: '13to17' })), /13\+/);
  assert.equal(String(ageNote({ ageBand: '18plus' })), '');
  const kid = String(ageSection({ ageBand: 'under13', flags: [] }));
  assert.match(kid, /13 and older/);
  assert.doesNotMatch(kid, /parentConsent/); // the consent flow is gone (accounts are 13+)
  const adult = String(ageSection({ ageBand: '18plus', flags: [] }));
  assert.match(adult, /Not verified/);
  assert.match(adult, /fake/);
  assert.doesNotMatch(adult, /declareAge/); // an adult cannot lower the group
  assert.match(String(ageSection({ ageBand: '', flags: [] })), /not told us/);
  assert.match(String(ageSection({ ageBand: '18plus', flags: ['age_verified'] })), /Verified 18\+/);
  noScript(ageSection({ ageBand: X, flags: [X] }));
  assert.match(String(authView({ auth: { mode: 'signup' } })), /name="birthDate"/);
});

test('email and account section: verify, delete, pending deletion with cancel', async () => {
  const { securitySection } = await import('../static/js/pages/account.js');
  const fresh = String(securitySection({ emailVerified: false, deletion: null }));
  for (const n of ['data-action="sendVerify"', 'data-action="verifyEmail"', 'data-action="deleteAccount"', '7-day grace']) assert.ok(fresh.includes(n), n);
  const pending = String(securitySection({ emailVerified: true, deletion: { deleteAtMs: 1 } }));
  assert.ok(pending.includes('data-action="deleteCancel"'));
  assert.ok(!pending.includes('data-action="sendVerify"'));
});

test('about page shows the owner statement verbatim', () => {
  assert.ok(String(aboutView()).includes('The Rotten Apple store is a product of Red-XAI LLC. Red-XAI LLC is wholly owned by GRIM-VIRUS, an independent recording artist who leads development under the alias MainDirectory. © Red-XAI LLC. All rights reserved.'));
});

test('dev hub: setup, devices, pairing, keys and SDKs render and escape hostile data', () => {
  const dme = { id: 1, email: X, roles: ['user', 'dev'] };
  const cfg = cfgFake;
  const targets = { macos: ['ios', 'linux', 'macos', 'web'], windows: ['android', 'linux', 'web', 'windows'] };
  const hub = { role: 'owner', mega: true, staff: false, review: { megaDays: 3, paidCents: 1000, testHours: 15, minAge: 13 }, targets,
    devices: [{ id: 1, name: X, platform: 'windows', lastUsedMs: 0, revokedMs: 0 }, { id: 2, name: X, platform: '', lastUsedMs: 5, revokedMs: 9 }],
    certs: [{ device: 1, platforms: targets.windows, fingerprint: 'sha256:' + 'a'.repeat(64), notAfterMs: 0, revokedMs: 0 }],
    keys: [], invites: [{ id: 3, email: X, role: 'developer', expiresMs: 0 }], myInvites: [{ id: 4, teamName: X, role: X, expiresMs: 0 }] };
  // no team yet: individual or team setup, plus invites waiting for me
  const setup = String(devView({ me: dme, tab: 'team', team: null, hub, config: cfg }));
  assert.match(setup, /data-testid="dev-setup"/); assert.match(setup, /value="individual" checked/); assert.match(setup, /value="team"/);
  assert.match(setup, /data-testid="my-invites"/); assert.match(setup, /\$10\.00/); assert.match(setup, /13 and older/); assert.match(setup, /Didit/);
  noScript(setup);
  const team = { id: 1, name: X, kind: 'team', level: 1, seatsMax: 3, seatChangesThisWeek: 0, ownerAccount: 1, seats: [{ slot: 1, account: 1, role: 'team-admin' }, { slot: 2, account: 7, role: 'developer' }, { slot: 3, account: 0, role: 'viewer' }] };
  const tt = String(devView({ me: dme, tab: 'team', team, hub, config: cfg }));
  assert.match(tt, /data-testid="invites"/); assert.match(tt, /you: owner/); assert.match(tt, />owner</);
  // QA B1: no way to seat an account id; members join by invite; only a member's role can change, never the owner's
  assert.ok(!tt.includes('seatSet') && !tt.includes('Fill a seat') && !tt.includes('Account id'), 'seat-fill form is gone');
  assert.equal((tt.match(/data-action="seatRole"/g) || []).length, 1, 'role form for the developer only, not the owner or the empty slot');
  assert.match(tt, /data-slot="2" data-account="7"/);
  assert.equal((tt.match(/data-action="seatRemove"/g) || []).length, 1, 'the owner seat has no remove button');
  noScript(tt);
  // a viewer sees no management forms
  const vt = String(devView({ me: dme, tab: 'team', team, hub: { ...hub, role: 'viewer' }, config: cfg }));
  assert.ok(!vt.includes('data-action="inviteSend"') && !vt.includes('data-action="seatSet"'));
  // devices: platform, what it signs, last seen, revoke; a pending pairing to approve
  const dv = String(devView({ me: dme, tab: 'devices', hub, config: cfg }));
  assert.match(dv, /Windows PC/); assert.match(dv, /android, linux, web, windows/); assert.match(dv, /data-action="deviceRevoke"/); assert.match(dv, /data-action="pairLookup"/);
  assert.equal((dv.match(/data-action="deviceRevoke"/g) || []).length, 1, 'a revoked device has no revoke button');
  noScript(dv);
  const pv = String(devView({ me: dme, tab: 'devices', hub, pairing: { code: 'ABCD-EFGH', name: X, platform: 'macos', targets: targets.macos, fingerprint: X }, config: cfg }));
  assert.match(pv, /data-testid="pairing"/); assert.match(pv, /data-action="pairApprove"/); assert.match(pv, /ios, linux, macos, web/);
  noScript(pv);
  // keys: build keys with scope and apps, shown-once secret, audit
  const kv = String(devView({ me: dme, tab: 'keys', hub, keys: [{ id: 1, name: X, kind: 'build', scope: 'individual', apps: [X], env: 'live', status: 'active', lastUsedMs: 0 }], audit: [{ ms: 0, kind: 'key.use', actor: 1, detail: X }], newSecret: X, config: cfg }));
  assert.match(kv, /Build API keys/); assert.match(kv, /name="scope"/); assert.match(kv, /data-testid="hub-audit"/); assert.match(kv, /shown once/);
  noScript(kv);
  // SDKs on the app page: locked ones are disabled
  const sdks = { level: 1, manifest: { sdks: ['redx'] }, sdks: [
    { id: 'quicklaunch', name: X, kind: 'developer', level: 1, unlocked: true, selected: false, about: X },
    { id: 'redx', name: 'RedX', kind: 'inapp', level: 1, unlocked: true, selected: true, about: X },
    { id: 'corepay', name: 'Core Pay', kind: 'inapp', level: 3, unlocked: false, selected: false, about: X }] };
  const av = String(devView({ me: dme, tab: 'apps', apps: [], app, versions: [], products: [], builds: [], genres: { genres: [], contentFlags: [], ageRatings: ['everyone'] }, sdks, config: cfg }));
  assert.match(av, /data-testid="sdk-form"/); assert.match(av, /name="sdk:redx" checked/); assert.match(av, /name="sdk:corepay"\s+disabled/); assert.match(av, /locked/);
  noScript(av);
});
