import { html } from '../lib/html.js';
import { badge, payChooser, table, btn, empty } from '../lib/ui.js';
import { money } from '../lib/fmt.js';
import { idem } from '../lib/api.js';
import { payGuard } from '../lib/forms.js';
import { buildDeepLink } from '../lib/deeplink.js';
import { helpBox, termsDocFor } from '../lib/legal.js';

export function quoteLines(q) {
  if (!q) return '';
  const rows = [html`<tr><td>List price</td><td class="right">${money(q.listCents)}</td></tr>`];
  if (q.discountCents > 0) rows.push(html`<tr><td>${q.tier} subscriber discount (${q.discountPct}%)</td><td class="right">−${money(q.discountCents)}</td></tr>`);
  rows.push(html`<tr><th>You pay</th><th class="right" data-testid="pay-cents">${money(q.payCents)}</th></tr>`);
  return html`<table>${rows}</table>`;
}

export function view(d) {
  const a = d.app;
  const q = d.quote;
  const link = buildDeepLink('install', a.appId, d.origin);
  let buy;
  if (!d.me) {
    buy = html`<p><a class="btn primary" href="#/signin" data-testid="signin-to-buy">Sign in to ${a.priceCents ? 'buy' : 'get'} this app</a></p>`;
  } else if (q && q.owned) {
    buy = html`<p>${badge('In your library', 'ok')}</p>${link ? html`<a class="btn primary" href="${link}" data-testid="install-link">Install with the launcher</a>` : ''}
      <p class="small muted">The launcher checks the signature and asks you before installing anything.</p>`;
  } else if (q && q.free) {
    buy = html`<button class="primary" data-action="claim" data-testid="claim">Get for free</button>`;
  } else {
    buy = d.me && d.me.ageBand === 'under13' ? html`<p class="muted" data-testid="no-purchase">Purchases are not available for your age group.</p>` : html`<form class="stack" data-action="buy" data-testid="buy-form">${quoteLines(q)}${payChooser(d.config, d.idem)}<button class="buy" type="submit" data-testid="buy">Buy for ${money(q ? q.payCents : a.priceCents)}</button></form>`;
  }
  const req = [];
  if (a.minOS) req.push(['macOS', `${a.minOS} or later`]);
  if (a.minRamMB) req.push(['Memory', `${a.minRamMB} MB`]);
  if (a.archs && a.archs.length) req.push(['Chips', a.archs.join(', ')]);
  return html`<p><a href="#/store">← Store</a></p>
  <div class="hero"><div class="app-icon" aria-hidden="true">${a.name.slice(0, 1).toUpperCase()}</div>
    <div><h1>${a.name}</h1><div class="muted">${a.tagline}</div>
      <div class="row">${(a.genres || []).map((g) => badge(g))}${a.ageRating !== 'everyone' ? badge(a.ageRating, 'warn') : ''}${a.corePlayers ? badge('Core Players', 'poison') : ''}</div></div></div>
  <div class="grid cols-2">
    <div class="card stack"><h2>About</h2><p>${a.description}</p>
      ${(a.contentFlags || []).length ? html`<p class="small muted">Content: ${a.contentFlags.join(', ')}</p>` : ''}
      ${req.length ? html`<dl class="kv">${req.map(([k, v]) => html`<dt>${k}</dt><dd>${v}</dd>`)}</dl>` : ''}
      <p class="small muted">Version ${a.version}</p>${helpBox(termsDocFor(a.appId, d.legalDocs))}</div>
    <div class="card accent stack"><h2>${a.priceCents ? money(a.priceCents) : 'Free'}</h2>${buy}</div>
  </div>
  ${d.products.length ? html`<section class="block"><h2>In-app purchases</h2>${table(['Item', 'Kind', 'Price', ''], d.products.map((p) => [p.name, p.kind.replace('_', '-'), money(p.priceCents),
    q && q.owned ? html`<form class="inline" data-action="buyProduct" data-key="${p.key}"><input type="hidden" name="idem" value="${idem('iap')}"><select name="method">${((d.config.testPaymentTokens) || []).map((t) => html`<option>${t}</option>`)}</select><button class="buy" type="submit">Buy</button></form>` : html`<span class="muted small">Get the app first</span>`]))}</section>` : ''}`;
}

export default {
  name: 'app',
  title: 'App',
  access: () => true,
  async load(ctx) {
    const id = ctx.route.params.id;
    const app = await ctx.api.get(`/v1/catalog/apps/${encodeURIComponent(id)}`);
    const [quote, prods, legal] = await Promise.all([
      ctx.api.get(`/v1/catalog/apps/${app.id}/quote`).catch(() => null),
      ctx.api.get(`/v1/catalog/apps/${app.id}/products`).catch(() => ({ products: [] })),
      ctx.api.get('/v1/legal').catch(() => ({ docs: [] })),
    ]);
    return { app, quote, legalDocs: legal.docs || [], products: prods.products || [], config: ctx.config, me: ctx.me, origin: ctx.origin, idem: idem('buy') };
  },
  view,
  actions: {
    buy: payGuard('buy', idem, async (ctx, ds, v) => {
      const id = ctx.route.params.id;
      const r = await ctx.api.post(`/v1/catalog/apps/${id}/purchase`, { method: v.method, idem: v.idem });
      ctx.toast(`Purchased — order ${r.order.state}`, 'ok');
      ctx.reload();
    }),
    claim: async (ctx) => { await ctx.api.post(`/v1/catalog/apps/${ctx.route.params.id}/claim`); ctx.toast('Added to your library', 'ok'); ctx.reload(); },
    buyProduct: payGuard('iap', idem, async (ctx, ds, v) => {
      await ctx.api.post(`/v1/catalog/apps/${ctx.route.params.id}/products/${encodeURIComponent(ds.key)}/purchase`, { method: v.method, idem: v.idem });
      ctx.toast('Purchased', 'ok');
      ctx.reload();
    }),
  },
};
