import { html, raw } from '../lib/html.js';
import { field, input, select, table, stateBadge, btn, empty, badge, has } from '../lib/ui.js';
import { money, parseDollars, dateTime, bytes } from '../lib/fmt.js';

const TABS = [['team', 'Team'], ['devices', 'Devices'], ['apps', 'Apps'], ['builds', 'Builds'], ['keys', 'API keys'], ['tokens', 'Profile tokens']];
const PLATFORM = { macos: 'Mac', windows: 'Windows PC' };
export const platformLabel = (p) => PLATFORM[p || 'macos'] || p;
export const seatRole = (r) => (r === 'team-admin' ? 'admin' : r);
const csv = (s) => String(s || '').split(',').map((x) => x.trim()).filter(Boolean);
export const NEVER_PHRASE = 'never expires';

function tabs(cur) {
  return html`<div class="tabs" role="tablist">${TABS.map(([k, l]) => html`<a href="#/dev?tab=${k}" aria-current="${cur === k ? 'true' : 'false'}" data-testid="tab-${k}">${l}</a>`)}</div>`;
}

function becomeDev(d) {
  const c = d.cert;
  const state = c ? c.state : '';
  return html`<div class="card stack" data-testid="become-dev"><h2>Become a developer</h2>
    <p>Developers are verified adults. A verification vendor checks your photo ID — we never see the image — and the name on it must match the name on your certificate. An admin then approves you.</p>
    ${c ? html`<p>Your request: ${stateBadge(c.state)} <span class="muted">for “${c.profileName}”</span></p>${c.note ? html`<p class="small">Note: ${c.note}</p>` : ''}
      ${state === 'pending_id' ? html`<p class="muted">Waiting for the ID check…</p>` : ''}${state === 'awaiting_owner' ? html`<p class="muted">An admin approved; the owner has the final say.</p>` : ''}` : ''}
    ${!c || state === 'denied' || state === 'id_failed' ? html`<form class="stack" data-action="certRequest">${field('Name on your certificate (must match your ID)', input('profileName', { required: true }))}<button class="primary" type="submit">Request a developer certificate</button></form>` : ''}</div>`;
}

function myInvites(d) {
  const mine = (d.hub && d.hub.myInvites) || [];
  if (!mine.length) return '';
  return html`<div class="card stack" data-testid="my-invites"><h2>Invites for you</h2>
    ${table(['Team', 'Role', 'Expires', ''], mine.map((v) => [v.teamName, v.role, dateTime(v.expiresMs), btn('inviteAccept', 'Join', { id: v.id }, 'primary')]))}</div>`;
}

function rulesCard(d) {
  const r = (d.hub && d.hub.review) || {};
  return html`<div class="card stack small" data-testid="dev-rules"><h3>Your developer account</h3><ul>
    <li>Developers are ID-verified with Didit; Red-XAI Accounts are for people ${r.minAge || 13} and older.</li>
    <li>Review: Mega license — one free expedited review (≤${r.expeditedHours || 6}h) each week; or a paid review (${money(r.paidCents || 1000)}, ${Math.round((r.paidHours || 72) / 24)}-day decision); or an expedited review (${money(r.expeditedCents || 5000)}, ≤${r.expeditedHours || 6}h); or ${r.testHours || 15} hours of test data.</li>
    ${d.hub && d.hub.staff ? html`<li>${badge('owner/admin', 'ok')} You are exempt: unlimited free uploads, no SDK limits.</li>` : ''}
  </ul></div>`;
}

function teamTab(d) {
  if (!d.team) {
    return html`${myInvites(d)}<div class="card stack" data-testid="dev-setup"><h2>Set up your developer account</h2>
      <p class="muted">Everything you build with lives here: your signing devices, build API keys, team and the SDKs each app uses.</p>
      <form class="stack" data-action="hubSetup">
        <div class="field"><label>Account type</label>
          <label class="inline-check"><input type="radio" name="kind" value="individual" checked> Individual — just me</label>
          <label class="inline-check"><input type="radio" name="kind" value="team"> Team — invite people by their Red-XAI Accounts email</label></div>
        <div class="grid cols-2">${field('Name', input('name', { required: true }))}${field('Seats (teams only)', input('seats', { type: 'number', value: '3', attrs: 'min="2" max="10"' }), 'Seat changes are limited per week.')}</div>
        <button class="primary" type="submit">Create</button></form></div>${rulesCard(d)}`;
  }
  const t = d.team;
  const role = (d.hub && d.hub.role) || '';
  const manage = role === 'owner' || role === 'admin';
  const invites = (d.hub && d.hub.invites) || [];
  return html`${myInvites(d)}<div class="card stack"><h2>${t.name}</h2><div class="row">${badge(t.kind === 'individual' ? 'individual' : 'team')}${badge('level ' + t.level)}${badge(t.seatsMax + ' seats')}${badge(t.seatChangesThisWeek + ' seat changes this week')}${role ? badge('you: ' + role, 'poison') : ''}${d.hub && d.hub.mega ? badge('Mega', 'ok') : ''}</div>
    ${table(['Slot', 'Account', 'Role', ''], (t.seats || []).map((s) => {
      const isOwner = s.account && s.account === t.ownerAccount;
      const actions = s.account && manage && !isOwner
        ? html`<form class="inline" data-action="seatRole" data-slot="${s.slot}" data-account="${s.account}">${select('role', [['team-admin', 'Admin'], ['developer', 'Developer'], ['viewer', 'Viewer']], s.role)}<button type="submit">Change role</button></form> ${btn('seatRemove', 'Remove', { slot: s.slot }, 'danger')}`
        : '';
      return [s.slot, s.account || '— empty —', s.account ? (isOwner ? badge('owner', 'poison') : seatRole(s.role)) : '', actions];
    }))}
    <p class="small muted">People join only by accepting an invite. Making someone an admin or developer needs a fresh authenticator code, and they must be ID-verified.</p></div>
    ${manage && t.kind !== 'individual' ? html`<div class="card stack" data-testid="invites"><h3>Invites</h3>
      ${table(['Email', 'Role', 'Expires', ''], invites.map((v) => [v.email, v.role, dateTime(v.expiresMs), btn('inviteRevoke', 'Withdraw', { id: v.id }, 'danger')]), { empty: 'No open invites.' })}
      <form class="inline" data-action="inviteSend">${input('email', { type: 'email', required: true, placeholder: 'name@example.com' })}${select('role', [['developer', 'Developer'], ['admin', 'Admin'], ['viewer', 'Viewer']], 'developer')}<button class="primary" type="submit">Invite</button></form>
      <p class="small muted">Admins manage the team, devices and keys. Developers build and upload (they must be ID-verified). Viewers can only look.</p></div>` : ''}
    ${rulesCard(d)}`;
}

function devicesTab(d) {
  const h = d.hub || {};
  const devs = h.devices || [];
  const certs = h.certs || [];
  const t = h.targets || {};
  const p = d.pairing;
  return html`<div class="card stack" data-testid="pair-card"><h2>Pair a signing device</h2>
      <p class="muted">Open RottenCore on the Mac or Windows PC you build on. It makes the device key on that machine and shows a code. Enter the code here.</p>
      <p class="small">A <strong>Mac</strong> builds and signs ${(t.macos || ['macos', 'ios']).join(', ')} apps. A <strong>Windows PC</strong> builds and signs ${(t.windows || ['windows', 'android']).join(', ')} apps.</p>
      ${p ? html`<div class="notice" data-testid="pairing"><strong>${p.name}</strong> — ${platformLabel(p.platform)} <span class="small muted">(${p.fingerprint})</span><br>
          Signs: ${(p.targets || []).join(', ')}
          <form class="inline" data-action="pairApprove"><input type="hidden" name="code" value="${p.code}">${input('name', { value: p.name, required: true })}<button class="primary" type="submit">Approve device</button>${btn('pairDeny', 'Deny', { code: p.code }, 'danger')}</form>
          <div class="small muted">Approving asks for a fresh authenticator code.</div></div>`
        : html`<form class="inline" data-action="pairLookup">${input('code', { required: true, placeholder: 'ABCD-EFGH', attrs: 'maxlength="9" autocomplete="off"' })}<button class="primary" type="submit">Find device</button></form>`}
    </div>
    <div class="card"><h2>Devices</h2>${table(['Name', 'Platform', 'Signs', 'Last seen', 'Status', ''], devs.map((x) => [x.name, platformLabel(x.platform), (t[x.platform || 'macos'] || []).join(', '), x.lastUsedMs ? dateTime(x.lastUsedMs) : 'never',
      x.revokedMs ? badge('revoked', 'bad') : badge('active', 'ok'), x.revokedMs ? '' : btn('deviceRevoke', 'Revoke', { id: x.id }, 'danger')]), { empty: 'No devices yet. Pair one with RottenCore.' })}
      <p class="small muted">Revoking a device also revokes every signing certificate issued for it, on every Mac and PC that checks the store's revocation list.</p></div>
    <div class="card"><h3>Signing certificates</h3>${table(['Device', 'Signs', 'Fingerprint', 'Expires', 'Status'], certs.map((c) => [(devs.find((x) => x.id === c.device) || {}).name || c.device, (c.platforms || []).join(', '), html`<code class="small">${String(c.fingerprint).slice(0, 23)}…</code>`, (c.notAfterMs >= 253402300799000 ? badge('never', 'ok') : dateTime(c.notAfterMs)),
      c.revokedMs ? badge('revoked', 'bad') : badge('active', 'ok')]), { empty: 'RottenCore asks for a certificate once the device is paired.' })}</div>`;
}

function sdkCard(d) {
  const s = d.sdks;
  if (!s) return '';
  const row = (x) => html`<label class="inline-check ${x.unlocked ? '' : 'muted'}"><input type="checkbox" name="sdk:${x.id}" ${x.selected ? raw('checked') : ''} ${x.unlocked || x.selected ? '' : raw('disabled')}>
    <strong>${x.name}</strong> ${badge('L' + x.level, x.level >= 3 ? 'warn' : '')} ${x.unlocked ? '' : badge('locked', 'bad')} <span class="small muted">${x.about}</span></label>`;
  const dev = s.sdks.filter((x) => x.kind === 'developer');
  const inapp = s.sdks.filter((x) => x.kind !== 'developer');
  return html`<form class="card stack" data-action="sdkSave" data-testid="sdk-form"><h3>SDKs this app uses</h3>
    <p class="small muted">Riskier SDKs unlock as your developer level grows (you are level ${s.level}). Your choice goes into the signed build manifest, and uploads using anything else are refused.</p>
    <div class="field"><label>Developer tools</label>${dev.map(row)}</div><div class="field"><label>In the app</label>${inapp.map(row)}</div>
    <div class="small muted">Manifest: <code>${JSON.stringify(s.manifest)}</code></div>
    <button class="primary" type="submit">Save SDKs</button></form>`;
}

function appsTab(d) {
  const list = html`<div class="card"><h2>Your apps</h2>${table(['Name', 'Bundle id', 'Status', 'Price', ''], d.apps.map((a) => [a.name, a.appId, stateBadge(a.status), money(a.priceCents), html`<a class="btn" href="#/dev?tab=apps&app=${a.id}">Edit</a>`]), { empty: 'No apps yet.' })}</div>
    <form class="card stack" data-action="appCreate"><h3>New app</h3><div class="grid cols-2">${field('Bundle id', input('appId', { required: true, placeholder: 'com.example.game' }), 'Letters, digits and dots. First to claim it keeps it.')}${field('Name', input('name', { required: true }))}</div><button class="primary" type="submit">Create</button></form>`;
  if (!d.app) return list;
  const a = d.app;
  const g = d.genres;
  return html`${list}<form class="card stack" data-action="listingSave" data-testid="listing-form"><h2>${a.name} — listing</h2>
    <div class="grid cols-2">${field('Name', input('name', { value: a.name, required: true }))}${field('Tagline', input('tagline', { value: a.tagline }))}</div>
    <div class="field"><label>Description</label><textarea name="description" rows="5">${a.description}</textarea></div>
    <div class="grid cols-3">${field('Genres (comma separated)', input('genres', { value: (a.genres || []).join(', ') }), `Choose from: ${g.genres.join(', ')}`)}${field('Age rating', select('ageRating', g.ageRatings, a.ageRating || 'everyone'))}${field('Content flags', input('contentFlags', { value: (a.contentFlags || []).join(', ') }), g.contentFlags.join(', '))}</div>
    <div class="grid cols-3">${field('Core Players', select('corePlayers', [['', 'Default for my genre'], ['in', 'Use Core Players'], ['out', 'Do not use']], a.corePlayers))}${field('Needs macOS', input('minOS', { value: a.minOS, placeholder: '13.0' }))}${field('Memory (MB)', input('minRamMB', { type: 'number', value: a.minRamMB || '' }))}</div>
    <div class="grid cols-2">${field('Chips (comma separated)', input('archs', { value: (a.archs || []).join(', '), placeholder: 'arm64, x86_64' }))}${field('Price (USD, 0 = free)', input('price', { value: (a.priceCents / 100).toFixed(2) }))}</div>
    <button class="primary" type="submit">Save listing</button></form>
    <div class="card"><h3>Versions and review</h3>${table(['Version', 'State', 'Scan', 'Decision', ''], d.versions.map((v) => [`${v.version} (#${v.buildNum})`, stateBadge(v.state), v.scanVerdict || '—', v.decisionReason ? `${v.decisionCode}: ${v.decisionReason}` : '',
      v.state === 'in_review' || v.state === 'scanning' || v.state === 'submitted' ? btn('withdraw', 'Withdraw', { id: v.id }) : '']), { empty: 'Nothing submitted yet.' })}
      <form class="inline" data-action="submitBuild" data-testid="submit-form"><label>Submit build</label>${select('buildId', d.builds.filter((b) => b.appId === a.appId).map((b) => [b.id, `${b.version} (#${b.buildNum})`]), '')}<button class="primary" type="submit">Submit for review</button></form>
      <p class="small muted">Review is free for the first resubmissions; a paid review is a CLI option${d.config && d.config.payments && d.config.payments.stripeCheckout ? html` or <a href="/billing/checkout?product=review" data-testid="buy-review">buy a paid review ($10, 3-day)</a> or <a href="/billing/checkout?product=expedited_review" data-testid="buy-expedited">an expedited review ($50, ≤6h)</a>` : ''}.</p>
      ${d.config && d.config.payments && d.config.payments.stripeCheckout ? html`<p class="small"><a class="btn" href="/billing/checkout?plan=license_regular">Developer license</a> <a class="btn" href="/billing/checkout?plan=license_mega" data-testid="buy-mega">Mega license</a></p>` : ''}</div>
    <div class="card"><h3>In-app products</h3>${table(['Key', 'Name', 'Kind', 'Price', 'Active'], d.products.map((p) => [p.key, p.name, p.kind, money(p.priceCents), p.active ? 'yes' : 'no']), { empty: 'No products.' })}
      <form class="stack" data-action="productSave"><div class="grid cols-3">${field('Key', input('key', { required: true, placeholder: 'gems.100' }))}${field('Name', input('name', { required: true }))}${field('Price (USD)', input('price', { required: true, placeholder: '0.99' }))}</div>
      <div class="row">${select('kind', ['consumable', 'non_consumable'], 'consumable')}<label class="inline-check"><input type="checkbox" name="active" checked> Active</label><button type="submit">Save product</button></div></form></div>
    ${sdkCard(d)}`;
}

function buildsTab(d) {
  return html`<div class="card"><h2>Builds</h2><p class="muted small">Builds are uploaded with the command-line tool and an API key; the web page only lists them.</p>
    ${table(['App', 'Version', 'Channel', 'Size', 'Services', 'State'], d.builds.map((b) => [b.appId, `${b.version} (#${b.buildNum})`, b.channel, bytes(b.size), (b.declared || []).join(', ') || '—', stateBadge(b.state)]), { empty: 'No builds uploaded yet.' })}</div>`;
}

function keysTab(d) {
  const audit = d.audit || [];
  return html`${d.newSecret ? html`<div class="notice ok" data-testid="new-secret"><strong>Copy this now — it is shown once.</strong> The store keeps only a hash of it.<pre class="secret">${d.newSecret}</pre></div>` : ''}
  <div class="card"><h2>Build API keys</h2><p class="muted small">RottenCore and QuickLaunch need a build key to build and upload. A key only works together with the signature of a device registered on the Devices tab, and never until your account has two-factor sign-in on.</p>
    ${table(['Name', 'Kind', 'Scope', 'Apps', 'Env', 'Status', 'Last used', ''], d.keys.map((k) => [k.name, k.kind === 'build' ? badge('build', 'poison') : k.kind === 'accounts' ? badge('Red-XAI Accounts key', 'poison') : 'general', k.scope || 'team', (k.apps || []).length ? k.apps.join(', ') : 'all apps', k.env, stateBadge(k.status), k.lastUsedMs ? dateTime(k.lastUsedMs) : 'never', k.status === 'active' ? btn('keyRevoke', 'Revoke', { id: k.id }, 'danger') : '']), { empty: 'No keys yet. Create one below, then give it to RottenCore.' })}</div>
  <form class="card stack" data-action="keyCreate" data-testid="key-form"><h3>New build key</h3><div class="grid cols-3">${field('Name', input('name', { required: true }))}${field('For', select('scope', [['team', 'the team (any team device)'], ['individual', 'me only (my devices)']], 'team'))}${field('Expires in (days)', input('expiresDays', { type: 'number', value: '90', attrs: 'min="1"' }))}</div>
    <div class="grid cols-2">${field('Only these apps (bundle ids, comma separated; empty = all)', input('apps', { placeholder: 'com.example.game' }))}${field('Environment', select('env', ['live', 'test'], 'live'))}</div>
    ${field('Limit to services (comma separated, empty = everything unlocked)', input('services'))}<button class="primary" type="submit">Create key</button></form>
  <form class="card stack" data-action="accountsKeyCreate" data-testid="accounts-key-form"><h3>Red-XAI Accounts key</h3><p class="muted small">RottenCore asks for this key at a hidden prompt when it pairs a device and when it signs. It proves the request is yours (your Red-XAI Accounts id is the developer id in your signing certificate) and gives no other access. Your account must be linked to Red-XAI Accounts.</p><div class="grid cols-2">${field('Name', input('name', { required: true, value: 'RottenCore' }))}${field('Expires in (days)', input('expiresDays', { type: 'number', value: '30', attrs: 'min="1"' }))}</div><button class="primary" type="submit">Create Accounts key</button></form>
  ${d.audit ? html`<div class="card" data-testid="hub-audit"><h3>Activity</h3>${table(['When', 'What', 'Who', 'Detail'], audit.slice(0, 50).map((e) => [dateTime(e.ms), e.kind, e.actor, e.detail]), { empty: 'Nothing yet.' })}</div>` : ''}`;
}

function tokensTab(d) {
  const apps = Object.keys(d.scopes.apps || {});
  const scopes = (d.scopes.apps || {}).store || [];
  return html`${d.newSecret ? html`<div class="notice ok" data-testid="new-secret"><strong>Copy this now — it is shown once.</strong><pre class="secret">${d.newSecret}</pre></div>` : ''}
  <div class="card"><h2>Profile tokens</h2><p class="muted small">A token lets a tool read or edit your account with only the powers you pick. A token can never spend money.</p>
    ${table(['Name', 'Scopes', 'Expires', 'Status', ''], d.tokens.map((t) => [t.name, t.scopes.join(', '), t.neverExpires ? badge('never', 'bad') : dateTime(t.expiresMs), stateBadge(t.status), t.status === 'active' ? btn('tokenRevoke', 'Revoke', { id: t.id }, 'danger') : '']), { empty: 'No tokens.' })}</div>
  <form class="card stack" data-action="tokenCreate" data-testid="token-form"><h3>New token</h3>${field('Name', input('name', { required: true }))}
    <div class="field"><label>Powers</label>${scopes.map((s) => html`<label class="inline-check"><input type="checkbox" name="scope:${s.name}"> <code>${s.name}</code> ${s.write ? badge('write', 'warn') : ''} <span class="small muted">${s.about}</span></label>`)}</div>
    ${field('Expires in (days)', input('days', { type: 'number', value: '30', attrs: 'min="1"' }), 'Over a year is flagged as risky.')}
    <button class="primary" type="submit">Create token</button></form>`;
}

export function view(d) {
  const isDev = has(d.me, 'dev') || has(d.me, 'owner');
  let body;
  if (!isDev) body = becomeDev(d);
  else if (d.tab === 'apps') body = appsTab(d);
  else if (d.tab === 'builds') body = buildsTab(d);
  else if (d.tab === 'keys') body = keysTab(d);
  else if (d.tab === 'devices') body = devicesTab(d);
  else if (d.tab === 'tokens') body = tokensTab(d);
  else body = teamTab(d);
  return html`<h1>Developer</h1>${isDev ? tabs(d.tab) : ''}${body}`;
}

// listingBody turns the editor's text fields into the API body.
export function listingBody(v) {
  const price = parseDollars(v.price);
  if (price === null) throw new Error('The price must be dollars and cents, like 4.99.');
  const b = { name: v.name, tagline: v.tagline, description: v.description, genres: csv(v.genres), ageRating: v.ageRating, contentFlags: csv(v.contentFlags),
    corePlayers: v.corePlayers, minOS: v.minOS || '', archs: csv(v.archs), priceCents: price };
  if (v.minRamMB) b.minRamMB = Number(v.minRamMB);
  return b;
}

export default {
  name: 'dev',
  title: 'Developer',
  access: (me) => (me ? true : 'signin'),
  async load(ctx) {
    const { api, me } = ctx;
    const tab = TABS.some(([k]) => k === ctx.route.query.tab) ? ctx.route.query.tab : 'team';
    const d = { me, tab, config: ctx.config, newSecret: ctx.state.newSecret || '' };
    ctx.state.newSecret = '';
    if (!(has(me, 'dev') || has(me, 'owner'))) {
      d.cert = await api.get('/v1/certs/mine').catch((e) => { if (e.status === 404) return null; throw e; });
      return d;
    }
    d.hub = await api.get('/v1/dev/hub').catch(() => null);
    if (tab === 'team') d.team = await api.get('/v1/team').catch((e) => { if (e.status === 404 || e.status === 409) return null; throw e; });
    else if (tab === 'devices') {
      const code = ctx.state.pairCode || ctx.route.query.pair || '';
      ctx.state.pairCode = '';
      if (code) d.pairing = await api.get(`/v1/dev/devices/pairings/${encodeURIComponent(code)}`).catch((e) => { if (e.status === 404) { ctx.toast('No pending device with that code. Codes last 10 minutes.', 'error'); return null; } throw e; });
    }
    else if (tab === 'apps') {
      d.apps = await api.get('/v1/dev/apps');
      d.builds = (await api.get('/v1/dev/builds')).builds;
      d.genres = await api.get('/v1/catalog/genres');
      const id = Number(ctx.route.query.app);
      if (id) {
        d.app = await api.get(`/v1/dev/apps/${id}`);
        d.versions = await api.get(`/v1/dev/apps/${id}/versions`);
        d.products = (await api.get(`/v1/dev/apps/${id}/products`)).products;
        d.sdks = await api.get(`/v1/dev/apps/${id}/sdks`).catch(() => null);
      }
    } else if (tab === 'builds') d.builds = (await api.get('/v1/dev/builds')).builds;
    else if (tab === 'keys') {
      d.keys = d.hub && d.hub.keys ? d.hub.keys : await api.get('/v1/keys');
      if (d.hub && (d.hub.role === 'owner' || d.hub.role === 'admin')) d.audit = (await api.get('/v1/dev/hub/audit').catch(() => ({ entries: null }))).entries;
    }
    else if (tab === 'tokens') { d.tokens = await api.get('/v1/tokens'); d.scopes = await api.get('/v1/token-scopes'); }
    return d;
  },
  view,
  actions: {
    certRequest: async (ctx, ds, v) => { await ctx.api.post('/v1/certs', { profileName: v.profileName.trim() }); ctx.toast('Request sent', 'ok'); ctx.reload(); },
    hubSetup: async (ctx, ds, v) => { await ctx.api.post('/v1/dev/hub/setup', { kind: v.kind || 'individual', name: v.name.trim(), seats: v.kind === 'team' ? Number(v.seats) : 1 }); ctx.toast('Developer account ready', 'ok'); ctx.reload(); },
    inviteSend: async (ctx, ds, v) => { await ctx.api.post('/v1/dev/hub/invites', { email: v.email.trim(), role: v.role }); ctx.toast('Invite sent', 'ok'); ctx.reload(); },
    inviteRevoke: async (ctx, ds) => { await ctx.api.del(`/v1/dev/hub/invites/${ds.id}`); ctx.toast('Invite withdrawn', 'ok'); ctx.reload(); },
    inviteAccept: async (ctx, ds) => { await ctx.api.post(`/v1/dev/hub/my-invites/${ds.id}/accept`); ctx.toast('You joined the team', 'ok'); ctx.reload(); },
    pairLookup: async (ctx, ds, v) => { ctx.state.pairCode = v.code.trim(); ctx.reload(); },
    pairApprove: async (ctx, ds, v) => { await ctx.api.post(`/v1/dev/devices/pairings/${encodeURIComponent(v.code)}/approve`, { name: v.name.trim() }); ctx.toast('Device paired', 'ok'); ctx.go('#/dev?tab=devices'); },
    pairDeny: async (ctx, ds) => { await ctx.api.post(`/v1/dev/devices/pairings/${encodeURIComponent(ds.code)}/deny`, {}); ctx.toast('Device denied', 'ok'); ctx.go('#/dev?tab=devices'); },
    deviceRevoke: async (ctx, ds) => { await ctx.api.del(`/v1/dev/devices/${ds.id}`); ctx.toast('Device and its certificates revoked', 'ok'); ctx.reload(); },
    sdkSave: async (ctx, ds, v) => {
      const sdks = Object.keys(v).filter((k) => k.startsWith('sdk:') && v[k]).map((k) => k.slice(4));
      await ctx.api.put(`/v1/dev/apps/${ctx.route.query.app}/sdks`, { sdks });
      ctx.toast('SDKs saved', 'ok');
      ctx.reload();
    },
    teamCreate: async (ctx, ds, v) => { await ctx.api.post('/v1/teams', { name: v.name.trim(), seats: Number(v.seats) }); ctx.toast('Team created', 'ok'); ctx.reload(); },
    // role of a current member only: new people join through an invite (QA B1)
    seatRole: async (ctx, ds, v) => {
      const t = await ctx.api.get('/v1/team');
      await ctx.api.put(`/v1/teams/${t.id}/seats/${Number(ds.slot)}`, { account: Number(ds.account), role: v.role });
      ctx.toast('Role changed', 'ok');
      ctx.reload();
    },
    seatRemove: async (ctx, ds) => { const t = await ctx.api.get('/v1/team'); await ctx.api.del(`/v1/teams/${t.id}/seats/${ds.slot}`); ctx.toast('Seat emptied', 'ok'); ctx.reload(); },
    appCreate: async (ctx, ds, v) => { const a = await ctx.api.post('/v1/dev/apps', { appId: v.appId.trim(), name: v.name.trim() }); ctx.go(`#/dev?tab=apps&app=${a.id}`); },
    listingSave: async (ctx, ds, v) => { await ctx.api.put(`/v1/dev/apps/${ctx.route.query.app}/listing`, listingBody(v)); ctx.toast('Listing saved', 'ok'); ctx.reload(); },
    productSave: async (ctx, ds, v) => {
      const price = parseDollars(v.price);
      if (price === null) throw new Error('The price must be dollars and cents.');
      await ctx.api.put(`/v1/dev/apps/${ctx.route.query.app}/products`, { key: v.key.trim(), name: v.name.trim(), kind: v.kind, priceCents: price, active: !!v.active });
      ctx.toast('Product saved', 'ok');
      ctx.reload();
    },
    submitBuild: async (ctx, ds, v) => {
      if (!v.buildId) throw new Error('Upload a build first (with the command-line tool).');
      await ctx.api.post(`/v1/dev/apps/${ctx.route.query.app}/submit`, { buildId: Number(v.buildId) });
      ctx.toast('Submitted for review', 'ok');
      ctx.reload();
    },
    withdraw: async (ctx, ds) => { await ctx.api.post(`/v1/dev/versions/${ds.id}/withdraw`); ctx.toast('Withdrawn', 'ok'); ctx.reload(); },
    keyCreate: async (ctx, ds, v) => {
      const body = { name: v.name.trim(), env: v.env, expiresDays: Number(v.expiresDays), build: true, scope: v.scope || 'team' };
      if (csv(v.services).length) body.services = csv(v.services);
      if (csv(v.apps).length) body.apps = csv(v.apps);
      const r = await ctx.api.post('/v1/keys', body);
      ctx.state.newSecret = r.key + (r.inert ? '\n(inert until you turn on two-factor sign-in)' : '');
      ctx.reload();
    },
    accountsKeyCreate: async (ctx, ds, v) => {
      const r = await ctx.api.post('/v1/keys', { name: v.name.trim(), env: 'live', expiresDays: Number(v.expiresDays), accounts: true });
      ctx.state.newSecret = r.key;
      ctx.reload();
    },
    keyRevoke: async (ctx, ds) => { await ctx.api.del(`/v1/keys/${ds.id}`); ctx.toast('Revoked', 'ok'); ctx.reload(); },
    tokenCreate: async (ctx, ds, v) => {
      const scopes = Object.keys(v).filter((k) => k.startsWith('scope:') && v[k]).map((k) => k.slice(6));
      if (!scopes.length) throw new Error('Pick at least one power.');
      const exp = new Date(Date.now() + Number(v.days) * 86400000).toISOString().replace(/\.\d+Z$/, 'Z');
      const r = await ctx.api.post('/v1/tokens', { name: v.name.trim(), app: 'store', scopes, expiresAt: exp });
      ctx.state.newSecret = r.token;
      ctx.reload();
    },
    tokenRevoke: async (ctx, ds) => { await ctx.api.del(`/v1/tokens/${ds.id}`); ctx.toast('Revoked', 'ok'); ctx.reload(); },
  },
};
