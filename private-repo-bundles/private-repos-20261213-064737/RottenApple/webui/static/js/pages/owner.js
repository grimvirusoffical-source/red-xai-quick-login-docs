import { html, raw } from '../lib/html.js';
import { field, input, select, table, stateBadge, btn, empty, badge, has } from '../lib/ui.js';
import { money, parseDollars, dateTime } from '../lib/fmt.js';
import { modForm, actionsTable, accountsView, staffActions } from '../lib/staff.js';

const TABS = [['admins', 'Admins'], ['approvals', 'Approvals'], ['moderation', 'Moderation'], ['pricing', 'Pricing'], ['discounts', 'Qualifying-app discounts'], ['audit', 'Audit log']];

// The approvals config comes back with Go field names (no JSON tags on that struct); normalize it.
export function normApprovals(a) {
  return { mode: a.mode ?? a.Mode ?? 'off', selectedAdmins: a.selectedAdmins ?? a.SelectedAdmins ?? [], commands: a.commands ?? a.Commands ?? [] };
}

export function priceInputValue(item) {
  return item.unit === 'cents' ? (item.value / 100).toFixed(2) : String(item.value);
}

// priceUpdates compares the form with the book and returns only what changed (or an error string).
export function priceUpdates(items, values) {
  const ups = [];
  for (const it of items) {
    const raw = values[`p:${it.key}`];
    if (raw === undefined || raw === null) continue;
    let n;
    if (it.unit === 'cents') {
      n = parseDollars(raw);
      if (n === null) return { error: `"${raw}" is not a price for ${it.label}. Use dollars and cents, like 12.50.` };
    } else {
      if (!/^\d{1,3}$/.test(String(raw).trim())) return { error: `"${raw}" is not a percentage for ${it.label}.` };
      n = Number(raw);
    }
    if (n !== it.value) ups.push({ key: it.key, value: n });
  }
  return { updates: ups };
}

function tabs(cur) {
  return html`<div class="tabs" role="tablist">${TABS.map(([k, l]) => html`<a href="#/owner?tab=${k}" aria-current="${cur === k ? 'true' : 'false'}" data-testid="tab-${k}">${l}</a>`)}</div>`;
}

export function view(d) {
  let body;
  switch (d.tab) {
    case 'approvals': body = approvalsView(d); break;
    case 'moderation': body = html`<div class="grid cols-2">${modForm()}<div class="card"><h3>Recent actions</h3>${actionsTable(d.actions || [])}</div></div>${accountsView(d)}`; break;
    case 'pricing': body = pricingView(d); break;
    case 'discounts': body = discountsView(d); break;
    case 'audit': body = html`<div class="card"><h3>Audit log (your actions and the actions you oversee)</h3>${table(['When', 'Actor', 'What', 'Subject', 'Detail'], (d.audit || []).slice(-60).reverse().map((e) => [dateTime(e.ms), e.actor, e.kind, e.subject, e.detail]), { empty: 'Empty.' })}</div>`; break;
    default: body = adminsView(d);
  }
  return html`<h1>Owner</h1>${d.config.payments.fakeMoney ? html`<div class="notice warn">Payments are the <strong>test stub (fake money)</strong>.</div>` : ''}${tabs(d.tab)}${body}`;
}

function adminsView(d) {
  return html`<div class="grid cols-2"><div class="card"><h3>Admins</h3>${table(['Id', 'Email', 'Status', ''], d.admins.map((a) => [a.id, a.email, stateBadge(a.status),
    html`<span class="row">${btn('adminSuspend', a.status === 'suspended' ? 'Resume' : 'Suspend', { id: a.id, suspended: a.status === 'suspended' ? '' : '1' })}${btn('adminRevoke', 'Remove', { id: a.id }, 'danger')}</span>`]), { empty: 'No admins yet.' })}</div>
    <div class="card"><h3>Make someone an admin</h3><p class="muted small">The person must have an account. Admins must set up two-factor sign-in.</p>
      <form class="stack" data-action="adminGrant">${field('Account id or email', input('who', { required: true }))}<button class="primary" type="submit">Make admin</button></form></div></div>
    <section class="block"><h2>Find an account</h2>${accountsView(d)}</section>`;
}

function approvalsView(d) {
  const a = d.approvals;
  return html`<div class="grid cols-2"><form class="card stack" data-action="approvalsSave" data-testid="approvals-form"><h3>Approvals mode</h3>
    <p class="muted small">When on, admin commands wait here until you approve them (within 24 hours).</p>
    ${field('Mode', select('mode', [['off', 'Off — admins act directly'], ['all', 'All admins need approval'], ['selected', 'Only selected admins']], a.mode))}
    ${field('Selected admin ids (comma separated)', input('selected', { value: a.selectedAdmins.join(', ') }))}
    ${field('Only these commands (empty = all)', input('commands', { value: a.commands.join(', '), placeholder: 'ban, ip-ban' }))}
    <button class="primary" type="submit">Save</button></form>
    <div class="card"><h3>Waiting for you</h3>${actionsTable(d.pending || [], { deciding: true })}</div></div>`;
}

function pricingView(d) {
  const items = d.pricing.book.items;
  return html`<form class="card stack" data-action="pricingSave" data-testid="pricing-form"><h3>Prices and tiers</h3>
    <p class="muted small">Changes apply to new purchases. Existing subscriptions keep the price they started at. Saving asks for a fresh two-factor code. “Proposal” means the number is a suggestion, not something you stated.</p>
    ${table(['Item', 'Value', 'Per', ''], items.map((it) => [html`${it.label}<div class="small muted">${it.note}</div>`,
      html`<span class="row">${it.unit === 'cents' ? '$' : ''}<input name="p:${it.key}" value="${priceInputValue(it)}" aria-label="${it.label}" data-testid="price-${it.key}">${it.unit === 'percent' ? '%' : ''}</span>`, it.period, it.proposal ? badge('proposal', 'warn') : '']))}
    <div><button class="primary" type="submit">Save prices</button></div></form>`;
}

function discountsView(d) {
  const cur = new Map((d.pricing.discountApps || []).map((x) => [x.app, x.tiers]));
  return html`<div class="card"><h3>Qualifying apps</h3><p class="muted small">Subscribers get a percentage off these apps: ${d.pricing.plans.filter((p) => p.key === 'spore' || p.key === 'blight').map((p) => `${p.name}`).join(' and ')}. Tick the tiers each app takes part in.</p>
    ${table(['App', 'Price', 'Spore (tier 1)', 'Blight (tier 2)', ''], d.apps.map((a) => {
      const t = cur.get(a.id) || [];
      return [a.name, money(a.priceCents), html`<input form="disc-${a.id}" type="checkbox" name="spore" ${t.includes('spore') ? raw('checked') : ''}>`,
        html`<input form="disc-${a.id}" type="checkbox" name="blight" ${t.includes('blight') ? raw('checked') : ''}>`,
        html`<form id="disc-${a.id}" class="inline" data-action="discountSave" data-id="${a.id}"><button type="submit">Save</button></form>`];
    }), { empty: 'No apps are live.' })}</div>`;
}

export default {
  name: 'owner',
  title: 'Owner',
  access: (me) => (!me ? 'signin' : has(me, 'owner') ? true : 'forbidden'),
  async load(ctx) {
    const tab = TABS.some(([k]) => k === ctx.route.query.tab) ? ctx.route.query.tab : 'admins';
    const d = { tab, config: ctx.config, aq: ctx.route.query.aq || '' };
    const { api } = ctx;
    if (tab === 'admins') {
      d.admins = (await api.get('/v1/staff/accounts?role=admin&limit=100')).accounts;
      d.accounts = (await api.get(`/v1/staff/accounts?limit=25&q=${encodeURIComponent(d.aq)}`)).accounts;
    } else if (tab === 'approvals') {
      d.approvals = normApprovals(await api.get('/v1/mod/approvals'));
      d.pending = await api.get('/v1/mod/actions?pending=1');
    } else if (tab === 'moderation') {
      d.actions = (await api.get('/v1/mod/actions')).slice(-30).reverse();
      d.accounts = (await api.get(`/v1/staff/accounts?limit=25&q=${encodeURIComponent(d.aq)}`)).accounts;
    } else if (tab === 'pricing') {
      d.pricing = await api.get('/v1/pricing');
    } else if (tab === 'discounts') {
      d.pricing = await api.get('/v1/pricing');
      d.apps = await api.get('/v1/catalog/apps?limit=100');
    } else if (tab === 'audit') {
      d.audit = await api.get('/v1/audit');
    }
    return d;
  },
  view,
  actions: {
    ...staffActions,
    adminGrant: async (ctx, ds, v) => {
      let id = Number(v.who);
      if (!Number.isInteger(id) || id < 1) {
        const r = await ctx.api.get(`/v1/staff/accounts?q=${encodeURIComponent(v.who.trim())}&limit=5`);
        const m = r.accounts.filter((a) => a.email.toLowerCase() === v.who.trim().toLowerCase());
        if (m.length !== 1) throw new Error('No account has exactly that email.');
        id = m[0].id;
      }
      await ctx.api.post('/v1/admins', { account: id });
      ctx.toast('Admin added', 'ok');
      ctx.reload();
    },
    adminRevoke: async (ctx, ds) => { await ctx.api.del(`/v1/admins/${ds.id}`); ctx.toast('Admin removed', 'ok'); ctx.reload(); },
    adminSuspend: async (ctx, ds) => { await ctx.api.post(`/v1/admins/${ds.id}/suspend`, { suspended: !!ds.suspended }); ctx.reload(); },
    approvalsSave: async (ctx, ds, v) => {
      const ids = v.selected.split(',').map((s) => s.trim()).filter(Boolean).map(Number);
      if (ids.some((n) => !Number.isInteger(n) || n < 1)) throw new Error('Selected admins must be account ids.');
      await ctx.api.put('/v1/mod/approvals', { mode: v.mode, selectedAdmins: ids, commands: v.commands.split(',').map((s) => s.trim()).filter(Boolean) });
      ctx.toast('Approvals settings saved', 'ok');
      ctx.reload();
    },
    pricingSave: async (ctx, ds, v) => {
      const pricing = await ctx.api.get('/v1/pricing');
      const r = priceUpdates(pricing.book.items, v);
      if (r.error) throw new Error(r.error);
      if (!r.updates.length) { ctx.toast('Nothing changed'); return; }
      await ctx.api.put('/v1/owner/pricing', { updates: r.updates });
      ctx.toast(`Saved ${r.updates.length} price${r.updates.length === 1 ? '' : 's'}`, 'ok');
      ctx.reload();
    },
    discountSave: async (ctx, ds, v) => {
      const tiers = ['spore', 'blight'].filter((t) => v[t]);
      await ctx.api.put(`/v1/owner/discount-apps/${ds.id}`, { tiers });
      ctx.toast('Saved', 'ok');
      ctx.reload();
    },
  },
};
