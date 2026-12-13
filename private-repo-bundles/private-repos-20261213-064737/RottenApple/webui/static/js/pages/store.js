import { html } from '../lib/html.js';
import { appCard, empty, field, input, select, badge, stateBadge } from '../lib/ui.js';

export function adBar(ad) {
  if (!ad) return '';
  return html`<div class="adbar" data-testid="adbar">
    <span class="adtag">Ad</span>
    <div class="adtools"><button type="button" data-action="adClick" data-id="${ad.id}">Open</button><button type="button" data-action="adHide" data-id="${ad.id}">Hide</button></div>
    ${ad.mediaKind === 'video'
      ? html`<video src="${ad.mediaUrl}" muted loop playsinline autoplay></video>`
      : html`<img src="${ad.mediaUrl}" alt="${ad.title || 'Advertisement'}">`}
  </div>`;
}

// Everyone may browse. Which apps show depends on the age group; say so instead of leaving people guessing.
export function ageNote(me) {
  if (!me) return html`<p class="small muted" data-testid="age-note">Showing apps for all ages. Sign in with your age group to see more.</p>`;
  const band = me.ageBand || '';
  if (band === 'under13' || band === '') return html`<p class="small muted" data-testid="age-note">Showing apps for all ages. Some apps are hidden for your age group.</p>`;
  if (band === '13to17') return html`<p class="small muted" data-testid="age-note">Showing apps for all ages and 13+.</p>`;
  return '';
}

export function view(d) {
  return html`<h1>Store</h1>
  ${adBar(d.ad)}
  <form class="row card" data-action="search" data-testid="search">
    <div class="field grow">${input('q', { value: d.q, placeholder: 'Search apps' })}</div>
    <div class="field">${select('genre', [['', 'All genres'], ...d.genres.map((g) => [g, g])], d.genre)}</div>
    <button class="primary" type="submit">Search</button>
  </form>
  ${ageNote(d.me)}
  <p class="muted small">${d.apps.length} ${d.apps.length === 1 ? 'app' : 'apps'}${d.me ? '' : ' · Sign in to buy or install'}</p>
  <div class="grid cols-3" data-testid="app-list">${d.apps.length ? d.apps.map((a) => appCard(a)) : empty('No apps match.')}</div>`;
}

export default {
  name: 'store',
  title: 'Store',
  access: () => true,
  async load(ctx) {
    const q = ctx.route.query.q || '';
    const genre = ctx.route.query.genre || '';
    const qs = new URLSearchParams();
    if (q) qs.set('q', q);
    if (genre) qs.set('genre', genre);
    const [g, apps] = await Promise.all([ctx.api.get('/v1/catalog/genres'), ctx.api.get(`/v1/catalog/apps?${qs}`)]);
    let ad = null;
    if (ctx.me) {
      try { ad = (await ctx.api.get('/v1/ads/serve?placement=top')).ad; } catch { /* no ad is fine */ }
    }
    return { q, genre, genres: g.genres, apps: apps || [], ad, me: ctx.me };
  },
  view,
  actions: {
    search: async (ctx, ds, v) => {
      const qs = new URLSearchParams();
      if (v.q) qs.set('q', v.q);
      if (v.genre) qs.set('genre', v.genre);
      ctx.go(`#/store${qs.toString() ? '?' + qs : ''}`);
    },
    adClick: async (ctx, ds) => {
      const r = await ctx.api.post(`/v1/ads/${ds.id}/click`);
      window.open(r.url, '_blank', 'noopener,noreferrer');
    },
    adHide: async (ctx, ds) => { await ctx.api.post(`/v1/ads/${ds.id}/hide`, { reason: 'not interested' }); ctx.toast('Ad hidden', 'ok'); ctx.reload(); },
  },
};
