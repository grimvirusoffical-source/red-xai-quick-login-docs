import test from 'node:test';
import assert from 'node:assert/strict';
import { untilFromForm, calendarToTyped, typedToCalendar, canApply } from '../static/js/lib/until.js';
import panel, { view as panelView, untilFields, killBody } from '../static/js/pages/ownerPanel.js';
import appeal, { view as appealView } from '../static/js/pages/appeal.js';
import { matchRoute } from '../static/js/lib/router.js';

const X = '<script>alert(1)</script>';
const noScript = (s) => assert.ok(!String(s).includes('<script>'), 'unescaped markup in output');

test('until: forever wins; AM/PM sends the meridiem, 24h does not', () => {
  assert.deepEqual(untilFromForm({ duration: 'forever', date: '01/01/2030' }), { forever: true });
  assert.deepEqual(untilFromForm({ duration: 'until', date: ' 12/31/2026 ', time: '5:30', clock: 'ampm', meridiem: 'pm', tz: 'UTC' }),
    { forever: false, date: '12/31/2026', time: '5:30', clock: 'ampm', tz: 'UTC', meridiem: 'PM' });
  const h = untilFromForm({ duration: 'until', date: '2026-12-31', time: '17:30', clock: '24h', meridiem: 'PM' });
  assert.equal(h.clock, '24h');
  assert.ok(!('meridiem' in h), 'the AM/PM box must be ignored in 24-hour mode');
  assert.equal(untilFromForm({ duration: 'until', clock: 'weird' }).clock, '24h');
});

test('until: calendar and typed date convert both ways and reject impossible dates', () => {
  assert.equal(calendarToTyped('2026-12-31'), '12/31/2026');
  assert.equal(calendarToTyped('nope'), '');
  assert.equal(typedToCalendar('12/31/2026'), '2026-12-31');
  assert.equal(typedToCalendar('1/5/2027'), '2027-01-05');
  assert.equal(typedToCalendar('2027-1-5'), '2027-01-05');
  assert.equal(typedToCalendar('02/30/2027'), '');
  assert.equal(typedToCalendar('13/01/2027'), '');
  assert.equal(typedToCalendar('hello'), '');
});

test('until: apply needs the exact previewed instant', () => {
  assert.ok(canApply({ forever: false, endsMs: 1000 }, 1000));
  assert.ok(!canApply({ forever: false, endsMs: 1000 }, 1001));
  assert.ok(!canApply({ forever: false, endsMs: 1000 }, NaN));
  assert.ok(!canApply(null, 0));
  assert.ok(canApply({ forever: true, endsMs: 0 }, 0));
  assert.ok(!canApply({ forever: true, endsMs: 0 }, 5));
});

test('until fields: date typed and calendar, clock selector with 24h and AM/PM, time zone', () => {
  const s = String(untilFields('', { tz: 'Europe/London' }));
  for (const needle of ['name="date"', 'type="date"', 'name="time"', 'name="clock"', 'value="24h"', 'value="ampm"', 'name="meridiem"', 'value="AM"', 'value="PM"', 'Europe/London', 'value="forever"']) assert.ok(s.includes(needle), needle);
});

test('owner panel tabs escape hostile data and show what is not built', () => {
  const base = { q: '', ban: null };
  noScript(panelView({ ...base, tab: 'overview', overview: { accounts: 1, apps: 1, appsHidden: 0, openAppeals: 0, openQueue: 0, activeSanctions: 0, owner: X, auditChain: { ok: false, entries: 1, badSeq: 1, message: X } }, overviewOwner: X }));
  noScript(panelView({ ...base, tab: 'users', users: [{ id: 1, email: X, roles: [X], status: 'active', ageBand: '18plus', strikes: 0 }] }));
  noScript(panelView({ ...base, tab: 'queue', queue: [{ id: 1, kind: X, account: 1, rule: X, detail: X, state: 'open' }] }));
  noScript(panelView({ ...base, tab: 'appeals', appeals: [{ id: 1, sanction: 1, email: X, text: X, status: 'open', attachName: X, sanctionRecord: { kind: X, source: X, reason: X, endsMs: 0 }, history: [] }] }));
  noScript(panelView({ ...base, tab: 'apps', apps: [{ id: 1, appId: X, name: X, status: 'live', modState: 'held', modReason: X, modSource: 'auto', reports: 5 }] }));
  noScript(panelView({ ...base, tab: 'audit', audit: [{ seq: 1, ms: 1, source: 'owner', actor: 1, kind: X, subject: X, reason: X, detail: X }] }));
  const rules = String(panelView({ ...base, tab: 'rules', rules: [{ name: 'Scraping', trigger: 't', response: 'NOT BUILT', built: false }] }));
  assert.match(rules, /NOT BUILT/);
  noScript(panelView({ ...base, tab: 'bans', sanctions: [{ id: 1, account: 1, kind: 'full', source: 'owner', endsMs: 0, active: true, reason: X }] }));
});

test('the ban confirmation shows the resolved time, and the shared-network warning needs its own tick', () => {
  const ban = { body: { account: 3, kind: 'ip', reason: 'x' }, preview: { forever: false, endsMs: 5, human: 'Wed 20 Jan 2027, 9:15 PM UTC' },
    plan: { account: 3, email: X, ips: [{}], sharedIps: 1, devices: 1, needsConfirm: true, warning: 'shared network', suggest: 'use a device ban' } };
  const s = String(panelView({ tab: 'bans', q: '', ban, sanctions: [] }));
  noScript(s);
  assert.match(s, /9:15 PM UTC/);
  assert.match(s, /name="confirmIp"/);
  assert.match(s, /shared network/);
  const s2 = String(panelView({ tab: 'bans', q: '', ban: { ...ban, plan: { ...ban.plan, needsConfirm: false, warning: '' } }, sanctions: [] }));
  assert.ok(!s2.includes('name="confirmIp"'));
});

test('owner panel: access is owner only; the actions that need a button value read the submitter', async () => {
  assert.equal(panel.access(null), 'signin');
  assert.equal(panel.access({ roles: ['admin'] }), 'forbidden');
  assert.equal(panel.access({ roles: ['owner'] }), true);
  const calls = [];
  const ctx = { api: { post: async (u, b) => { calls.push([u, b]); return {}; } }, toast() {}, reload() {}, state: {} };
  await panel.actions.appealDecide(ctx, { id: '4' }, { reason: 'ok', days: '7' }, null, { submitter: { value: '1' } });
  await panel.actions.appealDecide(ctx, { id: '4' }, { reason: 'no', days: '7' }, null, { submitter: { value: '' } });
  assert.equal(calls[0][1].accept, true);
  assert.equal(calls[1][1].accept, false);
  await assert.rejects(panel.actions.banPreview({ ...ctx, state: {} }, {}, { account: 'abc', kind: 'full', duration: 'forever', reason: 'x' }), /account id/);
});

test('ban apply sends the previewed instant, never one the page invents', async () => {
  const calls = [];
  const ctx = { api: { post: async (u, b) => { calls.push([u, b]); return {}; } }, toast() {}, reload() {}, state: { ban: { body: { account: 3, kind: 'full', reason: 'r' }, preview: { forever: false, endsMs: 12345, human: 'h' }, plan: {} } } };
  await assert.rejects(panel.actions.banApply(ctx, {}, {}), /confirm/i);
  await panel.actions.banApply(ctx, {}, { confirmTime: 'on' });
  assert.equal(calls[0][1].confirmEndsMs, 12345);
  assert.equal(ctx.state.ban, null);
});

test('appeal page: public, escapes, and the routes exist', () => {
  assert.equal(appeal.access(null), true);
  assert.equal(matchRoute('#/appeal').name, 'appeal');
  assert.equal(matchRoute('#/owner-panel?tab=audit').name, 'ownerPanel');
  const s = String(appealView({ sent: X, status: [{ id: 1, sanction: 2, status: 'declined', decision: X, createdMs: 1, allowAgainMs: 99 }] }));
  noScript(s);
  assert.match(s, /type="password"/);
  assert.match(s, /S-2/);
});

test('core players page: profile form for adults, none for under 13, escapes the handle', async () => {
  const cp = (await import('../static/js/pages/coreplayers.js')).default;
  const { view } = await import('../static/js/pages/coreplayers.js');
  assert.match(String(view({ apps: [], me: null, profile: null })), /Sign in to make one/);
  assert.match(String(view({ apps: [], me: { id: 1 }, profile: { available: false } })), /under 13/);
  const s = String(view({ apps: [], me: { id: 1 }, profile: { available: true, avatars: ['moth', 'crow'], profile: { handle: X, avatar: 'crow', hidden: true } } }));
  noScript(s);
  assert.match(s, /data-testid="cp-form"/);
  const calls = [];
  await cp.actions.cpSave({ api: { put: async (u, b) => { calls.push([u, b]); } }, toast() {}, reload() {} }, {}, { handle: ' Moth ', avatar: 'moth' });
  assert.deepEqual(calls[0], ['/v1/coreplayers/profile', { handle: 'Moth', avatar: 'moth', hidden: false }]);
});

test('markdown renderer escapes, limits link schemes and renders the structures the legal texts use', async () => {
  const { renderMarkdown } = await import('../static/js/lib/markdown.js');
  const s = String(renderMarkdown('# Title\n\nHello **bold** <script>alert(1)</script> [x](javascript:alert(1)) [ok](https://a.example/x?y=1&z=2)\n\n1. one\n   more\n2. two\n\n- a\n- b\n\n---\nsupport@infected-nation.com and https://discord.gg/8ESRPHcu2'));
  assert.doesNotMatch(s, /<script|javascript:/i);
  assert.match(s, /<h2>Title<\/h2>/);
  assert.match(s, /<strong>bold<\/strong>/);
  assert.match(s, /<ol><li>one more<\/li><li>two<\/li><\/ol>/);
  assert.match(s, /<ul><li>a<\/li><li>b<\/li><\/ul>/);
  assert.match(s, /<hr>/);
  assert.match(s, /href="mailto:support@infected-nation.com"/);
  assert.match(s, /href="https:\/\/discord.gg\/8ESRPHcu2"/);
  assert.match(s, /href="https:\/\/a.example\/x\?y=1&amp;z=2"/);
});

test('terms page: accept button only when owed, footer links, sign-up checkbox, app page help box', async () => {
  const { view } = await import('../static/js/pages/terms.js');
  const { view: auth } = await import('../static/js/pages/auth.js');
  const { supportLinks, helpBox, termsDocFor } = await import('../static/js/lib/legal.js');
  const doc = { id: 'rotten-apple', title: 'Rotten Apple Terms of Service and Privacy Notice', version: 'v1-abc', markdown: '# Hi\n\nText', required: true };
  const docs = [doc, { id: 'redx', title: 'RedX Terms of Service and Privacy Notice', version: 'v1-r', appId: 'com.redxai.redx' }];
  const owed = String(view({ docs, doc, me: { termsRequired: true, termsAccepted: '' } }));
  assert.match(owed, /data-testid="terms-accept"/);
  assert.match(owed, /data-version="v1-abc"/);
  const ok = String(view({ docs, doc, me: { termsRequired: false, termsAccepted: 'v1-abc' } }));
  assert.doesNotMatch(ok, /terms-accept/);
  assert.match(ok, /you accepted this version/);
  assert.doesNotMatch(String(view({ docs, doc: docs[1], me: { termsRequired: true } })), /terms-accept/, 'an app text is not the store acceptance');
  assert.match(String(view({ docs, doc: null, me: null })), /does not exist/);
  const f = String(supportLinks({ appeal: true }));
  for (const w of ['#/terms', 'mailto:support@infected-nation.com', 'https://discord.gg/8ESRPHcu2', '#/appeal']) assert.ok(f.includes(w), w);
  const su = String(auth({ auth: { mode: 'signup' }, termsVersion: 'v1-abc' }, { state: { auth: { mode: 'signup' } } }));
  assert.match(su, /name="acceptTerms" required/);
  assert.match(su, /name="termsVersion" value="v1-abc"/);
  assert.doesNotMatch(String(auth({ auth: {} }, { state: { auth: {} } })), /acceptTerms/);
  assert.equal(termsDocFor('com.redxai.redx', docs).id, 'redx');
  assert.equal(termsDocFor('x', docs), null);
  assert.match(String(helpBox(docs[1])), /#\/terms\?doc=redx/);
});

test('kill switches and revocation: escaped, current state shown, form body', () => {
  const s = String(panelView({ q: '', ban: null, tab: 'system', kill: { state: { off: ['ads'], reason: X, changedMs: 1 }, switches: ['uploads', 'signups', 'payments', 'ads', 'music'] },
    revocations: [{ id: 1, kind: 'app', value: X, reason: X, createdMs: 1, liftedMs: 0 }, { id: 2, kind: 'build', value: 'sha256:aa', reason: 'r', createdMs: 1, liftedMs: 2, liftNote: X }], ticketTTLHours: 6 }));
  noScript(s);
  for (const n of ['off_uploads', 'off_signups', 'off_payments', 'off_ads', 'off_music', 'data-action="revoke"', 'data-action="revokeLift"', 'within 6 hours']) assert.ok(s.includes(n), n);
  assert.match(s, /name="off_ads" value="1" checked/);
  assert.doesNotMatch(s, /name="off_music" value="1" checked/);
  assert.deepEqual(killBody({ off_ads: '1', off_music: '1', reason: 'incident' }), { off: ['ads', 'music'], reason: 'incident' });
  assert.deepEqual(killBody({ reason: 'all on' }), { off: [], reason: 'all on' });
});

test('owner panel wallets tab: balances, ledger check, payouts, freeze; hostile data escaped', () => {
  const base = { q: '', ban: null, tab: 'wallets' };
  const s = String(panelView({ ...base, wallets: [{ account: 7, email: X, balanceCents: 1234, frozen: true }], walletCheck: { ok: true, walletLiabilityCents: 1234, pendingWithdrawalsCents: 0 },
    payouts: [{ id: 1, team: 2, amountCents: 2550, recipient: X, state: 'failed', error: X, ms: 1 }] }));
  noScript(s);
  for (const needle of ['$12.34', 'data-testid="ledger-ok"', 'frozen', 'wallet-open-7', 'payouts-run', '$25.50']) assert.ok(s.includes(needle), needle);
  const bad = String(panelView({ ...base, wallets: [], walletCheck: { ok: false, error: X }, payouts: [] }));
  noScript(bad);
  assert.ok(bad.includes('ledger-bad'));
  const det = String(panelView({ ...base, wallet: { wallet: { account: 7, balanceCents: 500, frozen: false, entries: [{ tx: X, amountCents: 500, ms: 1 }], methods: [{ kind: 'card', label: X }] }, audit: [{ ms: 1, actor: 1, kind: X, detail: X }] } }));
  noScript(det);
  assert.ok(det.includes('wallet-freeze') && det.includes('Freeze') && det.includes('+$5.00'));
});
