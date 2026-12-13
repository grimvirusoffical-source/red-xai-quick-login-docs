import { html } from '../lib/html.js';
import { badge, stateBadge, table, btn, empty, payChooser, field, input, select, linkText } from '../lib/ui.js';
import { money, dateTime, bytes } from '../lib/fmt.js';
import { idem } from '../lib/api.js';
import { payGuard } from '../lib/forms.js';
import { mountMedia } from '../lib/media.js';

const PLACEMENTS = [['side', 'ad.side'], ['top', 'ad.top'], ['both', 'ad.both']];
export const LIMITS = { title: 40, about: 300, image: 2 << 20, video: 25 << 20 };

// checkAdForm catches the mistakes the server would refuse anyway, so the person hears it sooner.
export function checkAdForm(v, file) {
  if (!v.title || v.title.length > LIMITS.title) return `The title needs 1 to ${LIMITS.title} characters.`;
  if (!v.about || v.about.length > LIMITS.about) return `The description needs 1 to ${LIMITS.about} characters.`;
  if (!/^https:\/\//i.test(v.link || '')) return 'The link must start with https://';
  if (!file || !file.size) return 'Choose an image or a short video.';
  const isVideo = /^video\//.test(file.type);
  if (file.size > (isVideo ? LIMITS.video : LIMITS.image)) return `That file is too big (${isVideo ? '25 MB for video' : '2 MB for an image'}).`;
  return '';
}

export function view(d) {
  const price = (k) => (d.pricing.book.items.find((i) => i.key === k) || { value: 0 }).value;
  return html`<h1>Advertise</h1>
  <p>Ads appear on the free tier, never to people with a no-ads plan. Every ad is reviewed first. Your card is only held until a person approves it; a rejected ad is never charged. A renewal adds 30 days to whatever time is left.</p>
  ${d.config.payments.fakeMoney ? html`<div class="notice warn"><strong>FAKE MONEY.</strong> This server uses a test payment stub.</div>` : ''}
  <div class="grid cols-2"><form class="card stack" data-action="submitAd" data-testid="ad-form"><h2>New ad</h2>
    ${field('Where', select('placement', PLACEMENTS.map(([k, pk]) => [k, `${k} — ${money(price(pk))} / 30 days`]), 'side'))}
    ${field('Title', input('title', { required: true, attrs: 'maxlength="40"' }))}
    ${field('Description', input('about', { required: true, attrs: 'maxlength="300"' }))}
    ${field('Link', input('link', { type: 'url', required: true, placeholder: 'https://' }), 'https only.')}
    <div class="field"><label>Image (2 MB) or video (25 MB, 30 s)</label><input type="file" name="media" accept="image/png,image/jpeg,image/gif,image/webp,video/mp4" required></div>
    ${payChooser(d.config, d.idem)}<button class="buy" type="submit">Submit for review</button></form>
   <div class="card stack"><h2>Templates</h2><p class="muted small">Starter artwork you can download and edit.</p>
    <ul>${d.templates.map((t) => html`<li><a href="/v1/ad-templates/${t.name}" download>${t.title}</a> <span class="small muted">${t.w}×${t.h} — ${t.description}</span></li>`)}</ul></div></div>
  <section class="block"><h2>Your ads</h2>${d.ads.length ? d.ads.map((a) => adRow(a, d)) : empty('You have no ads yet.')}</section>`;
}

function adRow(a, d) {
  const r = d.reports[a.id];
  const left = a.endsMs ? Math.max(0, Math.ceil((a.endsMs - d.nowMs) / 86400000)) : 0;
  return html`<div class="card stack" data-testid="ad-${a.id}"><div class="row"><h3>${a.title}</h3>${stateBadge(a.state)}${badge(a.placement)}</div>
    ${a.mediaKind === 'video' ? html`<video class="ad-media" controls muted data-media="/v1/ads/${a.id}/media"></video>` : html`<img class="ad-media" alt="" data-media="/v1/ads/${a.id}/media">`}
    <div class="small">${linkText(a.link)} · ${a.mediaW}×${a.mediaH} · ${bytes(a.mediaBytes)}</div>
    ${a.state === 'approved' ? html`<div>Runs until ${dateTime(a.endsMs)} (${left} days left). ${r ? html`<strong>${r.impressions}</strong> impressions · <strong>${r.clicks}</strong> clicks` : ''}</div>
      <form class="inline" data-action="renewAd" data-id="${a.id}"><input type="hidden" name="idem" value="${d.renewIdem[a.id]}">${select('method', d.config.testPaymentTokens || [], 'tok_ok')}<button type="submit">Add 30 days</button></form>` : ''}
    ${a.state === 'submitted' ? html`<p class="muted small">In review. Your card is held, not charged.</p>` : ''}</div>`;
}

export default {
  name: 'ads',
  title: 'Advertise',
  access: (me) => (me ? true : 'signin'),
  async load(ctx) {
    const { api } = ctx;
    const [pricing, mine, tpl] = await Promise.all([api.get('/v1/pricing'), api.get('/v1/ads/mine'), api.get('/v1/ad-templates')]);
    const ads = mine.ads.slice().reverse();
    const reports = {};
    await Promise.all(ads.filter((a) => a.state === 'approved').map(async (a) => { try { reports[a.id] = await api.get(`/v1/ads/${a.id}/report`); } catch { /* none yet */ } }));
    const renewIdem = {};
    for (const a of ads) renewIdem[a.id] = idem('renew');
    return { config: ctx.config, pricing, ads, reports, templates: tpl.templates || tpl, idem: idem('ad'), renewIdem, nowMs: Date.now() };
  },
  view,
  mount: (root, ctx) => mountMedia(root, ctx.api),
  actions: {
    submitAd: payGuard('ad', idem, async (ctx, ds, v, el) => {
      const file = el.querySelector('input[type=file]').files[0];
      const bad = checkAdForm(v, file);
      if (bad) throw new Error(bad);
      await ctx.api.upload('/v1/ads', { placement: v.placement, title: v.title, about: v.about, link: v.link, method: v.method, idem: v.idem }, 'media', file, file.name);
      ctx.toast('Submitted for review', 'ok');
      ctx.reload();
    }),
    renewAd: payGuard('renew', idem, async (ctx, ds, v) => { await ctx.api.post(`/v1/ads/${ds.id}/renew`, { method: v.method, idem: v.idem }); ctx.toast('30 days added', 'ok'); ctx.reload(); }),
  },
};
