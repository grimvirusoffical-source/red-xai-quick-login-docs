// Rotten Apple plan checkout: /billing/checkout?plan=<key> (or ?product=review), /billing/return?session_id=…
// Signed in with the same session token as the store page (sessionStorage ra_token).
import { mountCheckout } from './engine.js';
import { signinHref } from '../lib/router.js';

const LOGO = '<svg viewBox="0 0 32 32" aria-hidden="true"><g fill="none" stroke-linecap="round"><path d="M6 6 L26 26" stroke="#d7263d" stroke-width="3.4"/><path d="M26 6 L6 26" stroke="#d7263d" stroke-width="3.4"/><path d="M4 11 Q9 4 15 8" stroke="#8b3dff" stroke-width="2"/><path d="M28 11 Q23 4 17 8" stroke="#8b3dff" stroke-width="2"/></g></svg>';

const FEATURES = {
  'no_ads': 'No ads anywhere in the store', 'discount:spore': '5% off qualifying apps', 'discount:blight': '10% off qualifying apps',
  'music:premium': 'Rotten Apple Music, ad-free', 'quickpost:silver': 'Quick Post Silver', 'quickpost:gold': 'Quick Post Gold',
  'quicklaunch:full': 'QuickLaunch, every feature', 'gendragoon:storage-100gb': 'Gendragoon 100 GB storage', 'gendragoon:performance-mid': 'Gendragoon performance boost',
  'official-apps:2x5-or-1x10': 'Official app subscriptions included', 'dev:license': 'Publish on the Rotten Apple store (teams up to 10)',
  'dev:mega': 'Custom or skipped launch splash + review decision within 3 days',
};
const NAMES = { spore: 'Spore', blight: 'Blight', music: 'Rotten Apple Music', qp_silver: 'Quick Post Silver', qp_gold: 'Quick Post Gold',
  bundle: 'Get It All', license_regular: 'Developer License', license_mega: 'Mega License', review: 'Paid Review' };
const BADGES = { bundle: 'Best value', license_mega: 'For pros', blight: 'Most popular' };
const BLURBS = {
  spore: 'Tier 1 of the store. Clean, ad-free browsing with a discount on qualifying apps.',
  blight: 'Tier 2. Everything in Spore, a bigger discount and Rotten Apple Music.',
  bundle: 'Everything Rotten Apple sells in one yearly plan.',
  license_mega: 'The developer license with your own splash and one free expedited (≤6-hour) review each week.',
  license_regular: 'Your team\'s licence to publish apps on the store.',
  review: 'Skip the 15 test hours: one review of your build with a 3-day decision.',
  expedited_review: 'A fast lane: one review of your build with a decision in 6 hours or less.',
};

export const RA_THEME = {
  name: 'Rotten Apple', logoSvg: LOGO, homeHref: '/#/account', homeLabel: 'Back to the store', thanks: 'Welcome to the rot',
  pickTitle: 'Rotten Apple plans',
  legal: 'By paying you agree to the Rotten Apple Terms. Questions: support@infected-nation.com',
  appearance: {
    theme: 'night', labels: 'floating',
    variables: { colorPrimary: '#8b3dff', colorBackground: '#0f0a15', colorText: '#f2eaf7', colorTextSecondary: '#a394b3', colorDanger: '#ff5c6c',
      fontFamily: '-apple-system, "SF Pro Text", Inter, "Segoe UI", system-ui, sans-serif', borderRadius: '12px', spacingUnit: '4px', fontSizeBase: '15px' },
    rules: {
      '.Input': { border: '1px solid #2b2138', boxShadow: 'none' },
      '.Input:focus': { border: '1px solid #8b3dff', boxShadow: '0 0 0 1px #8b3dff, 0 0 18px rgba(139,61,255,.45)' },
      '.Tab': { border: '1px solid #2b2138', backgroundColor: '#0f0a15' },
      '.Tab--selected': { border: '1px solid #8b3dff', boxShadow: '0 0 0 1px #8b3dff, 0 0 16px rgba(139,61,255,.4)' },
      '.Label': { color: '#a394b3' },
    },
  },
};

const token = () => { try { return sessionStorage.getItem('ra_token') || ''; } catch { return ''; } };
async function call(method, path, body) {
  const headers = { Accept: 'application/json' };
  if (token()) headers.Authorization = 'Bearer ' + token();
  if (body) headers['Content-Type'] = 'application/json';
  const r = await fetch(path, { method, headers, body: body ? JSON.stringify(body) : undefined });
  const d = await r.json().catch(() => ({}));
  if (r.status === 401) { location.href = signinHref(location.pathname + location.search); throw new Error('Please sign in first.'); }
  if (!r.ok) throw new Error(d.message || d.error || ('HTTP ' + r.status));
  return d;
}

// isDev: the signed-in account is an approved developer. Developer-only offers (licences, Mega, the paid
// review) are left out of the picker for everyone else; the API refuses them anyway. A direct link to
// one (want) still opens it, so the page can say why it cannot be bought.
export function offersFrom(cfg, only, isDev = false, want = '') {
  const all = [...(cfg.plans || []), ...(cfg.products || [])].filter((p) => p.available !== false || only)
    .filter((p) => isDev || !p.needsDev || p.key === want);
  return all.filter((p) => !only || only.includes(p.key)).map((p) => ({
    key: p.key, name: NAMES[p.key] || p.name, amountCents: p.amountCents, currency: p.currency || 'usd', period: p.period,
    badge: BADGES[p.key], blurb: BLURBS[p.key], features: p.period === 'once' ? ['A reviewer tests your build', 'Decision within 3 days', 'One credit for your team'] : (p.grants || []).map((g) => FEATURES[g] || g),
  }));
}

export const raBackend = (opts = {}) => ({
  async load() {
    const cfg = await call('GET', '/v1/billing/plans');
    let isDev = false;
    if (token()) {
      // quietly: an expired session just means "not a developer" here, not a bounce to sign-in
      try { const r = await fetch('/v1/me', { headers: { Accept: 'application/json', Authorization: 'Bearer ' + token() } }); if (r.ok) isDev = (((await r.json()).account || {}).roles || []).includes('dev'); } catch { /* offline */ }
    }
    return { publishableKey: cfg.publishableKey, items: offersFrom(cfg, opts.only, isDev, opts.want || '') };
  },
  start(item, key) {
    const body = { idempotencyKey: key, ...(opts.returnTo ? { returnTo: opts.returnTo } : {}) };
    return item.period === 'once' ? call('POST', '/v1/billing/product-checkout', { product: item.key, ...body }) : call('POST', '/v1/billing/checkout', { plan: item.key, ...body });
  },
  status(session) { return call('GET', '/v1/billing/checkout/' + encodeURIComponent(session)); },
});

const q = new URLSearchParams(typeof location === 'undefined' ? '' : location.search); // importable by the node tests
const preview = q.get('preview') === '1';
const demo = preview ? {
  async load() {
    return { publishableKey: '', items: offersFrom({ plans: [
      { key: 'spore', name: 'Spore', period: 'month', amountCents: 500, grants: ['no_ads', 'discount:spore'] },
      { key: 'blight', name: 'Blight', period: 'month', amountCents: 2500, grants: ['no_ads', 'discount:blight', 'music:premium'] },
      { key: 'music', name: 'Music', period: 'month', amountCents: 1500, grants: ['music:premium'] },
      { key: 'qp_silver', name: 'Quick Post Silver', period: 'month', amountCents: 2000, grants: ['quickpost:silver'] },
      { key: 'qp_gold', name: 'Quick Post Gold', period: 'month', amountCents: 3000, grants: ['quickpost:silver', 'quickpost:gold'] },
      { key: 'bundle', name: 'Get It All', period: 'year', amountCents: 24900, grants: ['no_ads', 'discount:blight', 'music:premium', 'quickpost:silver', 'quicklaunch:full', 'gendragoon:storage-100gb', 'gendragoon:performance-mid', 'official-apps:2x5-or-1x10'] },
      { key: 'license_regular', name: 'Developer license', period: 'year', amountCents: 4000, grants: ['dev:license'], needsDev: true },
      { key: 'license_mega', name: 'Mega', period: 'year', amountCents: 10000, grants: ['dev:license', 'dev:mega'], needsDev: true },
    ], products: [{ key: 'review', name: 'Paid review', period: 'once', amountCents: 1000, needsDev: true }] }, null, true) };
  },
} : null;

if (typeof document !== 'undefined' && document.getElementById('root')) {
  mountCheckout({
    root: document.getElementById('root'), theme: RA_THEME, backend: demo || raBackend({ want: q.get('plan') || q.get('product') || '' }), preview,
    item: q.get('plan') || q.get('product') || '', returnPage: location.pathname.startsWith('/billing/return'), session: q.get('session_id') || '',
  });
}
