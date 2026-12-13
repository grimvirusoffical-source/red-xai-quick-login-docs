import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { safeNext, signinHref, matchRoute } from '../static/js/lib/router.js';
import { offersFrom } from '../static/js/billing/main.js';

test('RA-1: signed-out buyers go to #/signin with a return-to the plan', () => {
  assert.equal(signinHref('/billing/checkout?plan=spore'), '/#/signin?next=%2Fbilling%2Fcheckout%3Fplan%3Dspore');
  const r = matchRoute(signinHref('/billing/checkout?plan=spore').slice(1));
  assert.equal(r.name, 'signin');
  assert.equal(safeNext(r.query.next), '/billing/checkout?plan=spore');
  assert.equal(safeNext('/billing/return?session_id=cs_live_abc'), '/billing/return?session_id=cs_live_abc');
  for (const bad of ['https://evil.example/billing/checkout', '//evil.example/billing/checkout', '/billing/checkout?plan=a#x', 'javascript:alert(1)',
    '/account', '/billing/checkoutx', '/billing/checkout?plan=<x>', '', null, '/billing/checkout?' + 'a'.repeat(400)]) {
    assert.equal(safeNext(bad), '', String(bad));
  }
  assert.equal(signinHref('https://evil.example'), '/#/signin');
  const main = readFileSync(new URL('../static/js/billing/main.js', import.meta.url), 'utf8');
  assert.ok(!main.includes('#/login'), 'no link to the old #/login route');
  const app = readFileSync(new URL('../static/js/app.js', import.meta.url), 'utf8');
  assert.match(app, /S\.route\.name === 'signin' && safeNext\(/, 'the SPA keeps next as the return-to');
});

const cfg = {
  plans: [
    { key: 'spore', name: 'Spore', period: 'month', amountCents: 500, grants: ['no_ads'], available: true },
    { key: 'license_regular', name: 'Developer license', period: 'year', amountCents: 4000, grants: ['dev:license'], needsDev: true, available: true },
    { key: 'license_mega', name: 'Mega', period: 'year', amountCents: 10000, grants: ['dev:license', 'dev:mega'], needsDev: true, available: true },
    { key: 'music', name: 'Music', period: 'month', amountCents: 1500, grants: [], available: false },
  ],
  products: [{ key: 'review', name: 'Paid review', period: 'once', amountCents: 1000, needsDev: true, available: true }],
};

test('RA-3: developer-only tiles are hidden from non-developers', () => {
  const keys = (items) => items.map((i) => i.key).join(',');
  assert.equal(keys(offersFrom(cfg)), 'spore');
  assert.equal(keys(offersFrom(cfg, null, false)), 'spore');
  assert.equal(keys(offersFrom(cfg, null, true)), 'spore,license_regular,license_mega,review');
  // a direct link (from the developer page) still opens that one item, so the page can explain the refusal
  assert.equal(keys(offersFrom(cfg, null, false, 'license_mega')), 'spore,license_mega');
  // unavailable stays hidden either way
  assert.ok(!keys(offersFrom(cfg, null, true)).includes('music'));
});
