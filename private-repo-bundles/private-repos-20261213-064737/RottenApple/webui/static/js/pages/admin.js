import { html, raw } from '../lib/html.js';
import { field, input, select, table, stateBadge, btn, empty, badge, has, isStaff, linkText } from '../lib/ui.js';
import { money, dateTime, bytes } from '../lib/fmt.js';
import { modForm, actionsTable, accountsView, staffActions } from '../lib/staff.js';
import { mountMedia } from '../lib/media.js';

const TABS = [['certs', 'Developer IDs'], ['apps', 'App review'], ['ads', 'Ads'], ['artists', 'Artists'], ['moderation', 'Moderation'], ['accounts', 'Accounts']];
const DECISION_CODES = ['policy', 'malware', 'listing', 'age_rating', 'quality', 'other'];

function tabs(cur) {
  return html`<div class="tabs" role="tablist">${TABS.map(([k, l]) => html`<a href="#/admin?tab=${k}" aria-current="${cur === k ? 'true' : 'false'}" data-testid="tab-${k}">${l}</a>`)}</div>`;
}

function certs(d) {
  return html`<p class="muted">An ID check is done by a verification vendor. You see the vendor's result and the name on the document — never the ID image.</p>
  ${table(['Who', 'Certificate name', 'ID name', 'Checks', 'State', ''], d.certs.map((c) => [c.email, c.profileName, c.idName || '—',
    html`<span class="row">${badge(c.idStatus, c.idStatus === 'verified' ? 'ok' : 'warn')}${badge(c.over18 ? '18+' : 'under 18 / unknown', c.over18 ? 'ok' : 'bad')}${badge(c.nameMatch ? 'name matches' : 'name differs', c.nameMatch ? 'ok' : 'bad')}</span>`,
    stateBadge(c.state),
    c.state === 'ready' ? html`<form class="inline" data-action="certDecide" data-id="${c.id}"><input name="note" placeholder="note"><button class="primary" name="verdict" value="approve" type="submit">Approve</button><button class="danger" name="verdict" value="deny" type="submit">Deny</button></form>` : c.note]),
    { empty: 'Nobody is waiting.' })}`;
}

function appsQueue(d) {
  return table(['App', 'Version', 'Scan', 'Flags', 'Submitted', 'Decision'], d.queue.map((q) => [html`${q.appName}<div class="small muted">${q.appId}</div>`, `${q.version.version} (#${q.version.buildNum})`,
    html`${badge(q.version.scanVerdict || 'pending', q.version.scanVerdict === 'clean' ? 'ok' : 'warn')}<div class="small muted">${q.version.scanHigh} high · ${q.version.scanMedium} med · ${q.version.scanLow} low</div>`,
    html`${q.version.expedited ? badge('expedited', 'poison') : (q.version.fastReview ? badge('fast review', 'poison') : '')}${q.overdue ? badge('overdue', 'bad') : ''}${q.resubmission ? badge('resubmission') : ''}`, dateTime(q.version.submittedMs),
    html`<form class="stack" data-action="versionDecide" data-id="${q.version.id}"><div class="row">${select('result', [['approve', 'Approve'], ['reject', 'Reject'], ['changes_requested', 'Ask for changes']], 'approve')}${select('code', DECISION_CODES, 'other')}</div><label class="small"><input type="checkbox" name="ratingChecked" value="yes"> I checked the app against its <strong>${q.ageRating || 'unrated'}</strong> rating (required to approve)</label><input name="reason" placeholder="reason (sent to the developer)"><input type="hidden" name="rating" value="${q.ageRating || ''}"><button class="primary" type="submit">Decide</button></form>`]),
    { empty: 'No builds are waiting for review.' });
}

function adCard(a) {
  const media = a.mediaKind === 'video'
    ? html`<video class="ad-media" controls muted data-media="/v1/ads/${a.id}/media"></video>`
    : html`<img class="ad-media" alt="Ad media" data-media="/v1/ads/${a.id}/media">`;
  return html`<div class="card stack" data-testid="ad-${a.id}"><div class="row"><h3>${a.title || '(no title)'}</h3>${stateBadge(a.state)}${badge(a.placement)}</div>
    ${media}<p>${a.about}</p><div class="small">Link: ${linkText(a.link)} · ${a.mediaW}×${a.mediaH} · ${bytes(a.mediaBytes)} · ${money(a.authCents)} held</div>
    <form class="stack" data-action="adDecide" data-id="${a.id}">${field('Reason (shown to the advertiser)', input('reason'))}
      <div class="row"><button class="primary" name="verdict" value="approve" type="submit">Approve & charge</button><button class="danger" name="verdict" value="reject" type="submit">Reject (no charge)</button></div></form></div>`;
}

function artists(d) {
  return html`<p class="muted">Check that the ID name and the distributor account name agree, and read the proof. If they differ you need a reason to override.</p>
  ${d.artists.length ? d.artists.map((a) => html`<div class="card stack" data-testid="artist-${a.id}"><div class="row"><h3>${a.name}</h3>${stateBadge(a.state)}${a.nameFlag ? badge('names differ', 'bad') : badge('names agree', 'ok')}</div>
    <dl class="kv"><dt>ID check</dt><dd>${a.idStatus} (${a.idName || '—'})</dd><dt>Selfie</dt><dd>${a.selfieStatus}</dd><dt>Distributor</dt><dd>${a.distributorName || '—'}</dd><dt>Rights warranted</dt><dd>${a.rights ? 'yes' : 'no'}</dd></dl>
    ${a.proofState === 'submitted' ? html`<a data-media="/v1/music/artists/${a.id}/proof" data-filename="proof-${a.id}" href="#/admin?tab=artists" class="btn">Open proof</a>` : html`<span class="muted">No proof yet.</span>`}
    <form class="stack" data-action="artistDecide" data-id="${a.id}">${field('Note', input('note'))}${a.nameFlag ? html`<label class="inline-check"><input type="checkbox" name="override"> Override the name difference</label>` : ''}
      <div class="row"><button class="primary" name="verdict" value="approve" type="submit">Verify artist</button><button class="danger" name="verdict" value="reject" type="submit">Reject</button></div></form></div>`) : empty('No artists are waiting.')}`;
}

export function view(d) {
  let body;
  switch (d.tab) {
    case 'apps': body = appsQueue(d); break;
    case 'ads': body = d.ads.length ? html`<div class="grid cols-2">${d.ads.map(adCard)}</div>` : empty('No ads are waiting.'); break;
    case 'artists': body = artists(d); break;
    case 'moderation': body = html`<div class="grid cols-2">${modForm()}<div class="card"><h3>Your recent actions</h3>${actionsTable(d.actions)}</div></div>`; break;
    case 'accounts': body = accountsView(d); break;
    default: body = certs(d);
  }
  return html`<h1>Admin</h1>${tabs(d.tab)}${body}`;
}

export default {
  name: 'admin',
  title: 'Admin',
  access: (me) => (!me ? 'signin' : isStaff(me) ? true : 'forbidden'),
  async load(ctx) {
    const tab = TABS.some(([k]) => k === ctx.route.query.tab) ? ctx.route.query.tab : 'certs';
    const { api } = ctx;
    const d = { tab, aq: ctx.route.query.aq || '' };
    if (tab === 'certs') d.certs = (await api.get('/v1/certs')).requests;
    else if (tab === 'apps') d.queue = await api.get('/v1/review/queue');
    else if (tab === 'ads') d.ads = (await api.get('/v1/ads/queue')).ads;
    else if (tab === 'artists') d.artists = (await api.get('/v1/music/artists/queue')).artists;
    else if (tab === 'moderation') d.actions = (await api.get('/v1/mod/actions')).slice(-30).reverse();
    else if (tab === 'accounts') d.accounts = (await api.get(`/v1/staff/accounts?limit=50&q=${encodeURIComponent(d.aq)}`)).accounts;
    return d;
  },
  view,
  mount: (root, ctx) => mountMedia(root, ctx.api),
  actions: {
    ...staffActions,
    certDecide: async (ctx, ds, v, el, ev) => {
      const approve = (ev && ev.submitter ? ev.submitter.value : 'approve') === 'approve';
      const c = await ctx.api.post(`/v1/certs/${ds.id}/decision`, { approve, note: v.note || '' });
      ctx.toast(c.state === 'awaiting_owner' ? 'Sent to the owner for approval' : approve ? 'Approved' : 'Denied', 'ok');
      ctx.reload();
    },
    versionDecide: async (ctx, ds, v) => {
      await ctx.api.post(`/v1/review/versions/${ds.id}/decision`, { result: v.result, code: v.code, reason: v.reason || '', ratingConfirmed: v.ratingChecked === 'yes' ? v.rating || '' : '' });
      ctx.toast('Decision recorded', 'ok');
      ctx.reload();
    },
    adDecide: async (ctx, ds, v, el, ev) => {
      const approve = (ev && ev.submitter ? ev.submitter.value : '') === 'approve';
      if (!approve && !(v.reason || '').trim()) throw new Error('Give the advertiser a reason.');
      await ctx.api.post(`/v1/ads/${ds.id}/decision`, { approve, reason: v.reason || '' });
      ctx.toast(approve ? 'Approved and charged' : 'Rejected, no charge', 'ok');
      ctx.reload();
    },
    artistDecide: async (ctx, ds, v, el, ev) => {
      const approve = (ev && ev.submitter ? ev.submitter.value : '') === 'approve';
      await ctx.api.post(`/v1/music/artists/${ds.id}/decision`, { approve, note: v.note || '', overrideMismatch: !!v.override });
      ctx.toast(approve ? 'Artist verified' : 'Rejected', 'ok');
      ctx.reload();
    },
  },
};
