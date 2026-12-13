import { html } from '../lib/html.js';
import { badge, stateBadge, table, btn, empty, payChooser, field, select, has } from '../lib/ui.js';
import { money, dateTime } from '../lib/fmt.js';
import { idem } from '../lib/api.js';
import { payGuard } from '../lib/forms.js';
import { buildDeepLink } from '../lib/deeplink.js';

const BAND_LABEL = { under13: 'under 13', '13to17': '13 to 17', '18plus': '18 or over', '': 'not set' };

export function ageSection(me) {
  const band = me.ageBand || '';
  const limits = band === 'under13'
    ? html`<p data-testid="under13-closed">${badge('Closed', 'warn')} Red-XAI Accounts are for people 13 and older. This account was made before that rule and is locked: it cannot install or buy anything. A parent or guardian can ask support to delete it.</p>`
    : band === '13to17' ? html`<p>You can see apps rated for all ages and 13+. Apps, music and ads for adults are hidden.</p>`
    : band === '18plus' ? html`<p>Apps and music marked 18+ and ads need a verified adult account. ${(me.flags || []).includes('age_verified') ? badge('Verified 18+', 'ok') : html`${badge('Not verified', 'warn')} Verification is only available with the demo ID vendor (a fake).`}</p>`
    : html`<p>You have not told us your age group, so only apps for all ages are shown.</p>`;
  return html`<section class="block" data-testid="age-section"><h2>Age group</h2><p>${badge(BAND_LABEL[band] || band)} <span class="small muted">Self-declared. We keep the group, not your birthday.</span></p>${limits}
    ${band === '18plus' ? '' : html`<form class="inline" data-action="declareAge"><label class="small">Date of birth <input name="birthDate" type="date" required></label><button type="submit">${band ? 'Update' : 'Set'} age group</button></form><p class="small muted">An age group can be raised, not lowered.</p>`}</section>`;
}

// With Stripe on, plans are bought on the themed Stripe checkout page and managed in Stripe's portal.
export const stripeCheckout = (config) => !!(config && config.payments && config.payments.stripeCheckout);

export function billingButton(config) {
  return stripeCheckout(config) ? html`<button type="button" data-action="billingPortal" data-testid="billing-portal">Manage billing (cards, invoices, cancel)</button>` : '';
}

const perPeriod = (p) => (p === 'year' ? '/ year' : '/ month');

export function planCards(d) {
  const owned = new Set(d.subs.filter((s) => s.state === 'active' || s.state === 'past_due').map((s) => s.plan));
  return d.plans.filter((p) => !/^license_/.test(p.key)).map((p) => html`<div class="card stack" data-testid="plan-${p.key}"><h3>${p.name}</h3>
    <div class="price">${money(p.cents)} <span class="small muted">${perPeriod(p.period)}</span></div>
    <ul class="small">${p.grants.map((g) => html`<li>${g.replace(/[._]/g, ' ')}</li>`)}</ul>
    ${owned.has(p.key) ? badge('You have this', 'ok') : d.me && d.me.ageBand === 'under13' ? html`<p class="small muted">Not available for your age group.</p>` : stripeCheckout(d.config) ? html`<a class="btn buy" data-testid="checkout-${p.key}" href="/billing/checkout?plan=${p.key}">Subscribe</a>`
      : html`<form class="stack" data-action="subscribe" data-plan="${p.key}">${payChooser(d.config, d.idems[p.key])}<button class="buy" type="submit">Subscribe</button></form>`}</div>`);
}

export function securitySection(me) {
  const del = me.deletion;
  return html`<section class="block" data-testid="security-section"><h2>Email and account</h2>
    <p>Email ${me.emailVerified ? badge('confirmed', 'ok') : html`${badge('not confirmed', 'warn')}`}</p>
    ${me.emailVerified ? '' : html`<div class="row"><button type="button" data-action="sendVerify">Email me a code</button></div>
      <form class="inline" data-action="verifyEmail"><input name="code" placeholder="code from the email" required><button type="submit">Confirm email</button></form>`}
    <h3>Delete my account</h3>
    ${del ? html`<div class="notice warn" data-testid="deletion-pending">Your account will be deleted on ${dateTime(del.deleteAtMs)}. <button type="button" data-action="deleteCancel">Keep my account</button></div>`
      : html`<p class="small muted">Your account and personal data are deleted after a 7-day grace period; sign in before then to cancel. Orders stay for tax records without your name. Questions: support@infected-nation.com.</p>
      <form class="inline" data-action="deleteAccount"><input name="password" type="password" placeholder="your password" required autocomplete="current-password"><input name="reason" placeholder="why (optional)"><button type="submit" class="danger">Delete my account</button></form>`}
  </section>`;
}

export function view(d) {
  const planName = (k) => (d.plans.find((p) => p.key === k) || { name: k }).name;
  return html`<h1>Your account</h1><p class="muted">${d.me.email}</p>
  ${d.config.payments.fakeMoney ? html`<div class="notice warn"><strong>FAKE MONEY.</strong> Payments here use a test stub.</div>` : ''}
  ${ageSection(d.me)}
  ${securitySection(d.me)}
  <section class="block"><h2>Subscriptions</h2>${table(['Plan', 'State', 'Renews / ends', 'Price', ''], d.subs.map((s) => [planName(s.plan), stateBadge(s.state),
    html`${dateTime(s.periodEndMs)}${s.cancelAtEnd ? html` ${badge('ends then', 'warn')}` : ''}${s.pendingPlan ? html` ${badge('then ' + planName(s.pendingPlan))}` : ''}`, money(s.priceCents),
    s.state === 'ended' ? '' : s.cancelAtEnd ? btn('subResume', 'Keep it', { id: s.id }) : btn('subCancel', 'Cancel at period end', { id: s.id }, 'danger')]), { empty: 'No subscriptions.' })}</section>
  <section class="block"><h2>Plans</h2><div class="grid cols-3">${planCards(d)}</div>${billingButton(d.config)}</section>
  <section class="block"><h2>What you have</h2>${d.ents.length ? html`<div class="row">${d.ents.map((e) => badge(e.key.replace(/[._]/g, ' '), 'ok'))}</div>` : empty('Nothing yet.')}</section>
  <section class="block"><h2>Library</h2>${table(['App', 'Price', ''], d.library.map((a) => [html`<a href="#/app/${a.id}">${a.name}</a>`, money(a.priceCents),
    html`<a class="btn" href="${buildDeepLink('install', a.appId, d.origin) || '#/account'}">Install</a>`]), { empty: 'You do not own any apps.' })}</section>
  <section class="block"><h2>Orders</h2>${table(['#', 'What', 'Amount', 'State', 'Date', ''], d.orders.map((o) => [o.id, o.kind, money(o.amountCents), stateBadge(o.state), dateTime(o.createdMs),
    o.state === 'paid' && (o.kind === 'app' || o.kind === 'iap') ? btn('refund', 'Refund', { id: o.id }) : '']), { empty: 'No orders.' })}
    <p class="small muted">Apps can be refunded within 14 days. Subscriptions are not refunded automatically.</p></section>`;
}

export default {
  name: 'account',
  title: 'Account',
  access: (me) => (me ? true : 'signin'),
  async load(ctx) {
    const { api } = ctx;
    const [subs, orders, ents, lib, pricing] = await Promise.all([api.get('/v1/me/subscriptions'), api.get('/v1/me/orders'), api.get('/v1/me/entitlements'), api.get('/v1/me/library'), api.get('/v1/pricing')]);
    const idems = {};
    for (const p of pricing.plans) idems[p.key] = idem('sub');
    return { me: ctx.me, config: ctx.config, origin: ctx.origin, subs: subs.subscriptions, orders: orders.orders.slice().reverse(), ents: ents.entitlements, library: lib.apps, plans: pricing.plans, idems };
  },
  view,
  actions: {
    declareAge: async (ctx, ds, v) => { await ctx.api.post('/v1/account/age', { birthDate: v.birthDate }); await ctx.refreshMe(); ctx.toast('Age group saved', 'ok'); ctx.reload(); },
    sendVerify: async (ctx) => { const r = await ctx.api.post('/v1/email/verify/send'); ctx.toast(r.message, 'ok'); },
    verifyEmail: async (ctx, ds, v) => { await ctx.api.post('/v1/email/verify', { code: v.code.trim() }); await ctx.refreshMe(); ctx.toast('Email confirmed', 'ok'); ctx.reload(); },
    deleteAccount: async (ctx, ds, v) => {
      if (!confirm('Delete your account? It is deleted in 7 days unless you sign in and cancel.')) return;
      await ctx.api.post('/v1/account/delete', { password: v.password, reason: v.reason }); await ctx.refreshMe(); ctx.toast('Deletion scheduled', 'warn'); ctx.reload();
    },
    deleteCancel: async (ctx) => { await ctx.api.post('/v1/account/delete/cancel'); await ctx.refreshMe(); ctx.toast('Your account stays', 'ok'); ctx.reload(); },
    subscribe: payGuard('sub', idem, async (ctx, ds, v) => { await ctx.api.post('/v1/subscriptions', { plan: ds.plan, method: v.method, idem: v.idem }); ctx.toast('Subscribed', 'ok'); ctx.reload(); }),
    billingPortal: async (ctx) => { const r = await ctx.api.post('/v1/billing/portal'); location.href = r.url; },
    subCancel: async (ctx, ds) => { await ctx.api.post(`/v1/subscriptions/${ds.id}/cancel`); ctx.toast('It will end at the end of the period', 'ok'); ctx.reload(); },
    subResume: async (ctx, ds) => { await ctx.api.post(`/v1/subscriptions/${ds.id}/resume`); ctx.toast('Kept', 'ok'); ctx.reload(); },
    refund: async (ctx, ds) => { await ctx.api.post(`/v1/orders/${ds.id}/refund`, { reason: 'requested by buyer' }); ctx.toast('Refunded', 'ok'); ctx.reload(); },
  },
};
