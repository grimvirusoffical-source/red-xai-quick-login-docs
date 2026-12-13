import { html, raw, esc, safeUrl } from './html.js';
import { money, dateTime } from './fmt.js';

export const has = (me, role) => !!(me && me.roles && me.roles.includes(role));
export const isStaff = (me) => has(me, 'admin') || has(me, 'owner');

export function badge(text, kind = '') { return html`<span class="badge ${kind}">${text}</span>`; }

const STATE_KIND = {
  approved: 'ok', live: 'ok', active: 'ok', paid: 'ok', verified: 'ok', ready: 'ok', running: 'ok', executed: 'ok',
  rejected: 'bad', denied: 'bad', failed: 'bad', ended: 'bad', refunded: 'warn', past_due: 'warn', taken_down: 'bad', id_failed: 'bad',
  submitted: 'warn', in_review: 'warn', scanning: 'warn', pending: 'warn', pending_id: 'warn', awaiting_owner: 'warn', changes_requested: 'warn', unverified: 'warn', draft: '',
};
export function stateBadge(state) { return badge(String(state || '').replace(/_/g, ' '), STATE_KIND[state] || ''); }

export function empty(msg) { return html`<div class="empty">${msg}</div>`; }

export function field(label, control, hint) {
  return html`<div class="field"><label>${label}</label>${control}${hint ? html`<div class="small muted">${hint}</div>` : ''}</div>`;
}

export function input(name, { type = 'text', value = '', required = false, placeholder = '', attrs = '' } = {}) {
  return html`<input name="${name}" type="${type}" value="${value}" ${required ? raw('required') : ''} placeholder="${placeholder}" ${raw(attrs)}>`;
}

export function select(name, options, selected) {
  return html`<select name="${name}">${options.map((o) => {
    const [v, l] = Array.isArray(o) ? o : [o, o];
    return html`<option value="${v}" ${String(v) === String(selected) ? raw('selected') : ''}>${l}</option>`;
  })}</select>`;
}

export function table(heads, rows, { empty: emptyMsg = 'Nothing here yet.' } = {}) {
  if (!rows.length) return empty(emptyMsg);
  return html`<div class="tablewrap"><table><thead><tr>${heads.map((h) => html`<th>${h}</th>`)}</tr></thead><tbody>${rows.map((r) => html`<tr>${r.map((c) => html`<td>${c}</td>`)}</tr>`)}</tbody></table></div>`;
}

export function btn(action, label, data = {}, cls = '') {
  const attrs = Object.entries(data).map(([k, v]) => `data-${k.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase())}="${esc(v)}"`).join(' ');
  return html`<button type="button" class="${cls}" data-action="${action}" ${raw(attrs)}>${label}</button>`;
}

// A payment-method chooser. With the stub provider the choices are the fake test tokens and the
// form says loudly that the money is fake; with no provider it says payments are off.
export function payChooser(config, idemKey) {
  const pay = (config && config.payments) || {};
  if (!pay.enabled) return html`<div class="notice warn">Payments are not set up on this server, so nothing can be bought yet.</div>`;
  if (pay.fakeMoney) {
    const toks = (config.testPaymentTokens || []);
    return html`<div class="notice warn"><strong>FAKE MONEY.</strong> This server uses a test payment stub. No card is charged.</div>
      <input type="hidden" name="idem" value="${idemKey}">
      <div class="field"><label>Test payment method</label><select name="method">${toks.map((t) => html`<option value="${t}">${t}</option>`)}</select></div>`;
  }
  return html`<input type="hidden" name="idem" value="${idemKey}"><div class="notice">A card form from the payment provider would appear here. It is not built yet.</div>`;
}

export function appCard(a, { quote } = {}) {
  const price = a.priceCents ? money(a.priceCents) : 'Free';
  return html`<a class="card app-card" href="#/app/${a.id}">
    <div class="row"><div class="app-icon" aria-hidden="true">${(a.name || '?').slice(0, 1).toUpperCase()}</div>
      <div><h3>${a.name}</h3><div class="muted small">${(a.genres || []).join(' · ')}</div></div></div>
    <div class="muted">${a.tagline}</div>
    <div class="row"><span class="price">${price}</span>${a.ageRating && a.ageRating !== 'everyone' ? badge(a.ageRating, 'warn') : ''}${a.corePlayers ? badge('Core Players', 'poison') : ''}</div>
  </a>`;
}

export function linkText(u) { return html`<a href="${safeUrl(u)}" rel="noopener noreferrer nofollow" target="_blank">${u}</a>`; }

export const logo = raw(`<svg viewBox="0 0 32 32" aria-hidden="true"><g fill="none" stroke-linecap="round"><path d="M6 6 L26 26" stroke="#d7263d" stroke-width="3.4"/><path d="M26 6 L6 26" stroke="#d7263d" stroke-width="3.4"/><path d="M4 11 Q9 4 15 8" stroke="#8b3dff" stroke-width="2"/><path d="M28 11 Q23 4 17 8" stroke="#8b3dff" stroke-width="2"/></g></svg>`);

export { money, dateTime };
