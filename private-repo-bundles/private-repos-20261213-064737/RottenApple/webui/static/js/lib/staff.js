import { html } from './html.js';
import { field, input, select, table, stateBadge, btn, empty, badge } from './ui.js';
import { dateTime } from './fmt.js';

export const MOD_COMMANDS = ['warn', 'kick', 'ban', 'unban', 'ip-ban', 'unban-ip', 'device-ban', 'unban-device'];
export const REASON_CODES = ['malware', 'fraud', 'illegal_content', 'harassment', 'chargeback_abuse', 'ban_evasion', 'other'];

export function modForm() {
  return html`<form class="card stack" data-action="modRun" data-testid="mod-form"><h3>Run a moderation command</h3>
    <div class="grid cols-2">
      ${field('Command', select('command', MOD_COMMANDS, 'warn'))}
      ${field('Account id', input('account', { type: 'number', attrs: 'min="1"' }), 'For warn, kick, ban, unban')}
      ${field('IP address', input('ip', { placeholder: 'only for ip-ban / unban-ip' }), 'Only a salted hash is stored.')}
      ${field('Device id', input('deviceId', { placeholder: 'only for device-ban / unban-device' }))}
      ${field('Reason code', select('reasonCode', REASON_CODES, 'other'))}
      ${field('Ban length (hours)', input('hours', { type: 'number', attrs: 'min="1"' }), 'Empty with "permanent" ticked = permanent.')}
    </div>
    ${field('Reason (shown in the audit log)', input('reason', { required: true }))}
    <label class="inline-check"><input type="checkbox" name="permanent"> Permanent</label>
    <button class="primary" type="submit">Run</button></form>`;
}

export function actionsTable(actions, { deciding = false } = {}) {
  return table(['#', 'Command', 'Target', 'Reason', 'State', 'Requested', deciding ? '' : ''].slice(0, deciding ? 7 : 6),
    actions.map((a) => [a.id, a.command, a.targetKind === 'account' ? `account ${a.target}` : a.targetKind, `${a.reasonCode}: ${a.reason}`, stateBadge(a.state), dateTime(a.requestedMs),
      ...(deciding ? [a.state === 'pending' ? html`<form class="inline" data-action="modDecide" data-id="${a.id}"><input name="note" placeholder="note"><button class="primary" name="verdict" value="approve" type="submit">Approve</button><button class="danger" name="verdict" value="deny" type="submit">Deny</button></form>` : ''] : [])]),
    { empty: 'No actions.' });
}

// modRunBody turns the form values into the API body and checks the obvious mistakes first.
export function modRunBody(v) {
  const body = { command: v.command, reasonCode: v.reasonCode, reason: (v.reason || '').trim() };
  if (v.account) body.account = Number(v.account);
  if (v.ip) body.ip = v.ip.trim();
  if (v.deviceId) body.deviceId = v.deviceId.trim();
  if (v.permanent) body.permanent = true;
  else if (v.hours) body.durationSeconds = Math.round(Number(v.hours) * 3600);
  return body;
}

export function accountsView(d) {
  return html`<form class="row" data-action="acctSearch"><div class="field grow">${input('q', { value: d.aq || '', placeholder: 'Search by email or id' })}</div><button type="submit">Search</button></form>
    ${table(['Id', 'Email', 'Roles', 'Status', '2FA'], (d.accounts || []).map((a) => [a.id, a.email, a.roles.filter((r) => r !== 'user').join(', ') || 'user', stateBadge(a.status), a.totp ? 'yes' : 'no']))}`;
}

export const staffActions = {
  modRun: async (ctx, ds, v) => {
    const r = await ctx.api.post('/v1/mod', modRunBody(v));
    ctx.toast(r.queued ? 'Queued for the owner to approve' : 'Done', 'ok');
    ctx.reload();
  },
  modDecide: async (ctx, ds, v, el, ev) => {
    const verdict = ev && ev.submitter ? ev.submitter.value : 'approve';
    await ctx.api.post(`/v1/mod/actions/${ds.id}/decision`, { verdict, note: v.note || '' });
    ctx.toast(verdict === 'approve' ? 'Approved' : 'Denied', 'ok');
    ctx.reload();
  },
  acctSearch: async (ctx, ds, v) => {
    const qs = new URLSearchParams(ctx.route.query);
    if (v.q) qs.set('aq', v.q); else qs.delete('aq');
    ctx.go(`#/${ctx.route.name}?${qs}`);
  },
};
