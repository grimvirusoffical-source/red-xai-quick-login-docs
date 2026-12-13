import { html, raw } from '../lib/html.js';
import { field, input, select, table, stateBadge, btn, empty, badge, has } from '../lib/ui.js';
import { dateTime, money } from '../lib/fmt.js';
import { mountMedia } from '../lib/media.js';
import { CLOCKS, untilFromForm, calendarToTyped, typedToCalendar, canApply } from '../lib/until.js';

// The owner panel (docs/MODERATION.md). The server enforces everything: owner role, the email allowlist, the
// authenticator, a short session, and a fresh authenticator code for every change. Hiding this page from other
// people is only a courtesy.

const TABS = [['overview', 'Overview'], ['users', 'Users'], ['queue', 'Review queue'], ['appeals', 'Appeals'], ['apps', 'Apps'], ['bans', 'Bans'], ['audit', 'Audit log'], ['wallets', 'Wallets & payouts'], ['system', 'Kill switches & revocation'], ['rules', 'Rules']];
const KINDS = [['kick', 'Kick (end sessions once)'], ['ip', 'IP ban'], ['device', 'Device ban'], ['full', 'Full ban (account, IPs, devices)'], ['terminate', 'Terminate (delete the account)']];

const tz = () => { try { return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'; } catch { return 'UTC'; } };

function tabs(cur) {
  return html`<div class="tabs" role="tablist">${TABS.map(([k, l]) => html`<a href="#/owner-panel?tab=${k}" aria-current="${cur === k ? 'true' : 'false'}" data-testid="tab-${k}">${l}</a>`)}</div>`;
}

function endText(ms) { return ms ? dateTime(ms) : 'forever'; }

// The date/time controls. The calendar box and the typed box stay in sync (see mount). The time has its own
// 24-hour / AM-PM selector; the AM/PM box is only used in AM/PM mode.
export function untilFields(prefix = '', def = {}) {
  const zone = def.tz || tz();
  const zones = [...new Set(['UTC', zone])];
  return html`<fieldset class="stack until" data-until><legend>How long</legend>
    <label class="inline-check"><input type="radio" name="duration" value="until" ${def.forever ? '' : raw('checked')}> Until a date and time</label>
    <div class="row until-when">
      ${field('Date (type it or use the calendar)', html`<span class="row"><input name="date" value="${def.date || ''}" placeholder="MM/DD/YYYY" autocomplete="off" data-testid="until-date" aria-label="Date, typed"><input type="date" name="calendar" aria-label="Date, calendar" data-testid="until-calendar"></span>`)}
      ${field('Time', input('time', { value: def.time || '', placeholder: '17:30 or 5:30', attrs: 'autocomplete="off" data-testid="until-time"' }))}
      ${field('Clock', select('clock', CLOCKS, def.clock || '24h'))}
      ${field('AM / PM', select('meridiem', [['AM', 'AM'], ['PM', 'PM']], def.meridiem || 'PM'))}
      ${field('Time zone', select('tz', zones, zone))}
    </div>
    <label class="inline-check"><input type="radio" name="duration" value="forever" ${def.forever ? raw('checked') : ''}> Forever (until an owner lifts it)</label>
  </fieldset>`;
}

function banForm(d, prefill = {}) {
  const st = d.ban;
  return html`<form class="card stack" data-action="banPreview" data-testid="ban-form"><h3>Apply a sanction</h3>
    <p class="muted small">Nothing happens until you have read the preview and confirmed it. Every action needs a reason, is shown to the person, and goes into the audit log.</p>
    ${field('Account id', input('account', { value: prefill.account || (st && st.body.account) || '', required: true, attrs: 'inputmode="numeric"' }))}
    ${field('Action', select('kind', KINDS, (st && st.body.kind) || prefill.kind || 'full'))}
    ${untilFields('', st && st.input ? { ...st.input } : {})}
    ${field('Reason (the person sees this)', html`<textarea name="reason" required minlength="3" maxlength="500" rows="3">${(st && st.body.reason) || ''}</textarea>`)}
    <label class="inline-check"><input type="checkbox" name="immediate"> Terminate: delete now instead of after the grace period</label>
    <button class="primary" type="submit">Preview</button></form>
  ${st ? confirmCard(st) : ''}`;
}

function confirmCard(st) {
  const p = st.plan;
  return html`<div class="card stack" data-testid="ban-confirm"><h3>Confirm</h3>
    <dl class="kv"><dt>Account</dt><dd>${p.email} (#${p.account})</dd><dt>Action</dt><dd>${st.body.kind}</dd>
      <dt>Ends</dt><dd data-testid="ban-ends"><strong>${st.preview.human}</strong></dd>
      <dt>Addresses</dt><dd>${p.ips.length} known (${p.sharedIps} shared with other accounts)</dd><dt>Devices</dt><dd>${p.devices} known</dd></dl>
    ${p.warning ? html`<div class="notice warn" data-testid="ban-shared-warning">${p.warning}${p.suggest ? html`<div class="small">${p.suggest}</div>` : ''}</div>` : ''}
    <form class="stack" data-action="banApply" data-testid="ban-apply">
      <label class="inline-check"><input type="checkbox" name="confirmTime" required> This end time is right: ${st.preview.human}</label>
      ${p.needsConfirm ? html`<label class="inline-check"><input type="checkbox" name="confirmIp" required> I have read the shared-network warning and still want to block these addresses</label>` : ''}
      <div class="row"><button class="danger" type="submit">Apply (asks for a fresh authenticator code)</button>${btn('banCancel', 'Cancel')}</div></form></div>`;
}

function sanctionTable(list) {
  return table(['Ref', 'Account', 'Kind', 'Source', 'Ends', 'State', 'Reason', ''], list.map((s) => [`S-${s.id}`, s.account || 'network', s.kind, s.source + (s.rule ? ` (${s.rule})` : ''), endText(s.endsMs),
    s.active ? badge('in force', 'bad') : badge(s.expired ? 'ended' : 'lifted', 'ok'), s.reason,
    s.active ? html`<form class="inline" data-action="sanctionLift" data-id="${s.id}"><input name="note" placeholder="why lift it" required><button type="submit">Lift</button></form>` : (s.liftNote || '')]),
    { empty: 'No sanctions yet.' });
}

function overview(d) {
  const o = d.overview;
  const c = o.auditChain;
  return html`<div class="grid cols-3">
    ${[['Accounts', o.accounts], ['Apps', o.apps], ['Apps held or removed', o.appsHidden], ['Open appeals', o.openAppeals], ['Review queue', o.openQueue], ['Sanctions in force', o.activeSanctions]].map(([l, n]) => html`<div class="card"><div class="small muted">${l}</div><div class="big">${n}</div></div>`)}</div>
    <div class="card"><h3>Audit chain</h3>${c.ok ? html`<div class="notice ok" data-testid="chain-ok">Intact: ${c.entries} entries, head ${String(c.head || '').slice(0, 16)}</div>` : html`<div class="notice bad" data-testid="chain-bad">BROKEN at entry ${c.badSeq}: ${c.message}</div>`}
      <p class="small muted">The chain can show tampering; it cannot stop someone with direct database access from rewriting the newest entries. Copy the head hash somewhere off this server from time to time.</p></div>`;
}

function usersTab(d) {
  return html`<form class="inline" data-action="userSearch"><input name="q" value="${d.q}" placeholder="email or id" aria-label="Search users"><button type="submit">Search</button></form>
    ${table(['Id', 'Email', 'Roles', 'Status', 'Age band', 'Strikes', ''], d.users.map((u) => [u.id, u.email, (u.roles || []).join(', ') || '—', stateBadge(u.status), u.ageBand || '—', u.strikes, html`<a class="btn" href="#/owner-panel?tab=users&user=${u.id}">Open</a>`]), { empty: 'No accounts match.' })}`;
}

function userDetail(d) {
  const u = d.user;
  const a = u.account;
  return html`<p><a href="#/owner-panel?tab=users">← all users</a></p><h2>${a.email} <small class="muted">#${a.id}</small></h2>
    <div class="row">${stateBadge(a.status)}${badge(a.ageBand || 'no age band')}${(a.roles || []).map((r) => badge(r))}</div>
    <p class="small muted">${u.note}</p>
    <div class="grid cols-2"><div class="card"><h3>Connections</h3><p>${u.ips.length} address(es), ${u.devices.length} device(s) on record.</p>
      ${u.ips.map((i) => html`<div class="small">address ${i.id}… ${i.shared ? badge(`shared with ${i.accounts - 1} other account(s)`, 'warn') : ''}</div>`)}
      ${u.devices.map((x) => html`<div class="small">device ${x}…</div>`)}</div>
      <div class="card"><h3>Strikes</h3>${table(['Rule', 'When', 'Expires', ''], u.strikes.map((s) => [s.rule, dateTime(s.createdMs), dateTime(s.expiresMs), s.cleared ? 'cleared' : '']), { empty: 'None.' })}</div></div>
    <h3>Sanctions</h3>${sanctionTable(u.sanctions)}
    <h3>Their apps</h3>${table(['App', 'Status', 'Moderation', ''], u.apps.map((x) => [x.name, x.status, x.modState || 'normal', btn('appModerate', 'Open in Apps', { id: x.id })]), { empty: 'This account has no apps.' })}
    <form class="inline" data-action="userApps" data-id="${a.id}" data-testid="user-apps"><input name="reason" placeholder="reason" required><button name="state" value="held" type="submit">Hold all their apps</button><button name="state" value="removed" class="danger" type="submit">Remove all</button><button name="state" value="" type="submit">Restore all</button></form>
    ${banForm(d, { account: a.id })}`;
}

function queueTab(d) {
  return table(['Id', 'Kind', 'Account', 'App', 'Rule', 'Detail', 'State', ''], d.queue.map((q) => [q.id, q.kind, q.account || '—', q.app || '—', q.rule, q.detail, stateBadge(q.state),
    q.state === 'open' ? html`<form class="stack" data-action="queueDecide" data-id="${q.id}" data-kind="${q.kind}"><input name="note" placeholder="note (required)" required>
      ${q.kind === 'propose_ban' || q.kind === 'ban_evasion' ? html`<div class="small muted">To ban, use the form on the user's page, then dismiss this item.</div>` : ''}
      <div class="row"><button class="primary" name="approve" value="1" type="submit">Approve</button><button name="approve" value="" type="submit">Dismiss</button></div></form>` : (q.note || '')]),
    { empty: 'Nothing is waiting for you.' });
}

function appealsTab(d) {
  return d.appeals.length ? d.appeals.map((a) => html`<div class="card stack" data-testid="appeal-${a.id}"><div class="row"><h3>S-${a.sanction} · ${a.email}</h3>${stateBadge(a.status)}</div>
    <p>${a.text}</p>
    ${a.attachName ? html`<a class="btn" href="#/owner-panel?tab=appeals" data-media="/v1/owner/panel/appeals/${a.id}/attachment" data-filename="${a.attachName}">Download evidence: ${a.attachName}</a><div class="small muted">Evidence is never opened inside the page.</div>` : ''}
    <div class="grid cols-2"><div><h4>Sanction</h4>${a.sanctionRecord ? html`<div class="small">${a.sanctionRecord.kind}, ${a.sanctionRecord.source}${a.sanctionRecord.rule ? ` (${a.sanctionRecord.rule})` : ''}, ends ${endText(a.sanctionRecord.endsMs)}</div><div class="small">${a.sanctionRecord.reason}</div>` : 'not found'}</div>
      <div><h4>History</h4>${(a.history || []).slice(-6).map((h) => html`<div class="small">S-${h.id} ${h.kind} ${dateTime(h.createdMs)} ${h.active ? '(in force)' : ''}</div>`)}</div></div>
    ${a.status === 'open' ? html`<form class="stack" data-action="appealDecide" data-id="${a.id}"><label>Answer shown to the person</label><textarea name="reason" required rows="3" minlength="3"></textarea>
      <div class="row"><label class="small">Allow another appeal after (days) <input name="days" value="7" size="3"></label></div>
      <div class="row"><button class="primary" name="accept" value="1" type="submit">Accept (lifts the sanction, clears the strike)</button><button class="danger" name="accept" value="" type="submit">Decline</button></div></form>` : html`<div class="small">Decided: ${a.decision}</div>`}</div>`) : empty('No appeals.');
}

function appsTab(d) {
  return html`<form class="inline" data-action="appSearch"><input name="q" value="${d.q}" placeholder="app name or bundle id" aria-label="Search apps"><button type="submit">Search</button></form>
    ${table(['App', 'Status', 'Moderation', 'Reports', 'Rating', ''], d.apps.map((a) => [html`${a.name}<div class="small muted">${a.appId}</div>`, a.status,
      a.modState ? html`${badge(a.modState, 'bad')}<div class="small">${a.modReason || ''} ${a.modUntilMs ? 'until ' + dateTime(a.modUntilMs) : ''} (${a.modSource})</div>` : 'normal', a.reports, a.ageRating || '—',
      html`<form class="stack" data-action="appModerate" data-id="${a.id}"><input name="reason" placeholder="reason (required)" required><div class="row"><button name="state" value="held" type="submit">Hold</button><button name="state" value="removed" class="danger" type="submit">Remove</button><button name="state" value="" type="submit">Restore</button></div></form>`]),
      { empty: 'No apps.' })}`;
}

function auditTab(d) {
  return html`<div class="row"><button type="button" data-action="auditVerify" data-testid="audit-verify">Verify the chain</button></div>
    ${table(['#', 'When', 'Who', 'What', 'Subject', 'Why', 'Detail'], d.audit.map((e) => [e.seq, dateTime(e.ms), e.source + (e.actor ? ` #${e.actor}` : ''), e.kind, e.subject, e.reason, e.detail]), { empty: 'Empty.' })}`;
}

const SWITCH_LABELS = { uploads: 'Uploads', signups: 'Sign-ups', payments: 'Payments', ads: 'Ads', music: 'Music' };

function systemTab(d) {
  const off = new Set((d.kill && d.kill.state && d.kill.state.off) || []);
  const names = (d.kill && d.kill.switches) || Object.keys(SWITCH_LABELS);
  const revs = d.revocations || [];
  return html`<div class="grid cols-2"><div class="card"><h3>Kill switches</h3>
      <p class="small muted">A switched-off feature refuses new actions at once (shown as "paused"). Nothing already done is undone.</p>
      <form class="stack" data-action="killSave" data-testid="kill-form">${names.map((n) => html`<label class="row"><input type="checkbox" name="off_${n}" value="1" ${off.has(n) ? raw('checked') : ''}> Turn off ${SWITCH_LABELS[n] || n} ${off.has(n) ? badge('OFF', 'bad') : badge('on', 'ok')}</label>`)}
        <input name="reason" placeholder="reason (required)" required><button type="submit" class="danger">Save switches</button></form>
      ${d.kill && d.kill.state && d.kill.state.reason ? html`<div class="small muted">Last change: ${d.kill.state.reason} ${d.kill.state.changedMs ? dateTime(d.kill.state.changedMs) : ''}</div>` : ''}</div>
    <div class="card"><h3>Revoke</h3><p class="small muted">Launchers refuse to install or start what is revoked within ${d.ticketTTLHours || 6} hours (the status ticket life). Revoke a developer certificate fingerprint, one build (payload root) or a whole app id.</p>
      <form class="stack" data-action="revoke"><select name="kind"><option value="build">Build (sha256:… payload root)</option><option value="cert">Certificate (sha256:… fingerprint)</option><option value="app">App id</option></select>
        <input name="value" placeholder="sha256:… or com.example.app" required><input name="reason" placeholder="reason (required)" required><button type="submit" class="danger">Revoke</button></form></div></div>
    <h3>Revocations</h3>${table(['Id', 'Kind', 'Value', 'Reason', 'When', 'State', ''], revs.map((r) => [r.id, r.kind, r.value, r.reason, dateTime(r.createdMs),
      r.liftedMs ? badge('lifted', 'ok') : badge('active', 'bad'),
      r.liftedMs ? (r.liftNote || '') : html`<form class="inline" data-action="revokeLift" data-id="${r.id}"><input name="note" placeholder="why lift (required)" required><button type="submit">Lift</button></form>`]), { empty: 'Nothing revoked.' })}`;
}

// Core Wallet (docs/WALLET.md): balances are ledger accounts; this tab reads them, checks the ledger, and can
// freeze a wallet. Payouts move each onboarded team's earnings to its Stripe Connect account.
const cents = (n) => money(n, { free: '$0.00' });

function walletsTab(d) {
  const c = d.walletCheck || {};
  return html`<div class="grid cols-3">
      <div class="card"><div class="small muted">Money held in wallets</div><div class="big" data-testid="wallet-liability">${cents(c.walletLiabilityCents || 0)}</div></div>
      <div class="card"><div class="small muted">Withdrawals in flight</div><div class="big">${cents(c.pendingWithdrawalsCents || 0)}</div></div>
      <div class="card"><div class="small muted">Ledger check</div>${c.ok ? html`<div class="notice ok" data-testid="ledger-ok">Balanced</div>` : html`<div class="notice bad" data-testid="ledger-bad">PROBLEM: ${c.error || (c.negativeWallet ? 'a wallet is below zero' : 'see the server log')}</div>`}</div></div>
    <p class="small muted">Wallet money is a ledger balance, settled through the payment processor; the store never holds card or bank numbers. Withdrawals stay off unless the server turns them on after the legal review (docs/WALLET.md).</p>
    <h3>Wallets</h3>${table(['Account', 'Email', 'Balance', 'State', ''], (d.wallets || []).map((w) => [w.account, w.email || '—', cents(w.balanceCents), w.frozen ? badge('frozen', 'bad') : badge('active', 'ok'),
      html`<a class="btn" href="#/owner-panel?tab=wallets&wallet=${w.account}" data-testid="wallet-open-${w.account}">Open</a>`]), { empty: 'No wallet has any money yet.' })}
    <h3>Developer payouts</h3>
    <p class="small muted">Moves every team's earnings (at least $10) to its Stripe Connect account. Teams set up payouts from their developer page. Asks for a fresh authenticator code.</p>
    <form class="inline" data-action="payoutsRun" data-testid="payouts-run"><button class="primary" type="submit">Run payouts now</button></form>
    ${table(['#', 'Team', 'Amount', 'To', 'State', 'When'], (d.payouts || []).map((p) => [p.id, p.team, cents(p.amountCents), p.recipient, p.state === 'paid' ? badge('paid', 'ok') : p.state === 'failed' ? html`${badge('failed', 'bad')} <span class="small">${p.error || ''}</span>` : badge(p.state, 'warn'), dateTime(p.ms)]), { empty: 'No payouts yet.' })}`;
}

function walletDetail(d) {
  const w = d.wallet.wallet;
  return html`<p><a href="#/owner-panel?tab=wallets">← all wallets</a></p><h2>Wallet of account #${w.account}</h2>
    <div class="row"><span class="big" data-testid="wallet-balance">${cents(w.balanceCents)}</span>${w.frozen ? badge('frozen', 'bad') : badge('active', 'ok')}</div>
    <form class="inline" data-action="walletFreeze" data-id="${w.account}" data-testid="wallet-freeze"><input name="reason" placeholder="reason (required)" required maxlength="300">
      ${w.frozen ? html`<button name="frozen" value="" type="submit">Unfreeze</button>` : html`<button class="danger" name="frozen" value="1" type="submit">Freeze</button>`}</form>
    <div class="grid cols-2"><div class="card"><h3>Movements</h3>${table(['When', 'Transaction', 'Amount'], (w.entries || []).map((e) => [dateTime(e.ms), e.tx, (e.amountCents > 0 ? '+' : '') + cents(e.amountCents)]), { empty: 'None.' })}</div>
      <div class="card"><h3>Payment methods</h3>${table(['Kind', 'Label'], (w.methods || []).map((m) => [m.kind, m.label]), { empty: 'None saved.' })}
        <p class="small muted">Only the processor's token and a label (brand and last 4) are kept.</p></div></div>
    <h3>Audit</h3>${table(['When', 'Who', 'What', 'Detail'], (d.wallet.audit || []).map((e) => [dateTime(e.ms), e.actor ? `#${e.actor}` : 'system', e.kind, e.detail]), { empty: 'Nothing logged.' })}`;
}

function rulesTab(d) {
  return html`<p class="muted">Automatic rules only warn, restrict, suspend (temporary) or block an address for a short time, and every one is appealable. A permanent action is always yours. Rules marked not built do nothing.</p>
    ${table(['Rule', 'Trigger', 'Response', 'Built'], d.rules.map((r) => [r.name, r.trigger, r.response, r.built ? badge('built', 'ok') : badge('NOT BUILT', 'warn')]))}`;
}

export function view(d, ctx) {
  let body;
  switch (d.tab) {
    case 'users': body = d.user ? userDetail(d) : usersTab(d); break;
    case 'queue': body = queueTab(d); break;
    case 'appeals': body = appealsTab(d); break;
    case 'apps': body = appsTab(d); break;
    case 'bans': body = html`<div class="grid cols-2">${banForm(d)}<div class="card"><h3>Signal from RedX or Gendragoon</h3><p class="small muted">Paste a hashed signal from the other app's owner panel. It goes to your review queue; nothing happens until you approve it.</p>
      <form class="stack" data-action="signalImport"><select name="provider"><option value="redx">RedX</option><option value="gendragoon">Gendragoon</option></select><select name="subjectType"><option value="email">email hash</option><option value="device">device hash</option></select><input name="subjectHash" placeholder="64-character hash" required><input name="note" placeholder="note"><button type="submit">Add to queue</button></form></div></div>
      <h3>All sanctions</h3>${sanctionTable(d.sanctions)}`; break;
    case 'audit': body = auditTab(d); break;
    case 'wallets': body = d.wallet ? walletDetail(d) : walletsTab(d); break;
    case 'rules': body = rulesTab(d); break;
    case 'system': body = systemTab(d); break;
    default: body = overview(d);
  }
  return html`<h1>Owner panel</h1><p class="small muted">Signed in as ${d.overviewOwner || 'owner'}. This session is short and every change asks for a fresh authenticator code.</p>${tabs(d.tab)}${body}`;
}

const P = '/v1/owner/panel';

// the value of the button that sent the form (the browser does not put it in the form values)
export const submitted = (ev) => (ev && ev.submitter ? ev.submitter.value : '');

// the kill-switch form: one checkbox per switch (off_<name>) plus the reason
export function killBody(v) {
  return { off: Object.keys(v).filter((k) => k.startsWith('off_') && v[k]).map((k) => k.slice(4)), reason: v.reason || '' };
}

function readInput(v) { return untilFromForm({ ...v, duration: v.duration }); }

export default {
  name: 'ownerPanel',
  title: 'Owner panel',
  access: (me) => (!me ? 'signin' : has(me, 'owner') ? true : 'forbidden'),
  async load(ctx) {
    const tab = TABS.some(([k]) => k === ctx.route.query.tab) ? ctx.route.query.tab : 'overview';
    const { api } = ctx;
    const d = { tab, q: ctx.route.query.q || '', ban: ctx.state.ban || null };
    if (tab === 'overview') { d.overview = await api.get(`${P}/overview`); d.overviewOwner = d.overview.owner; }
    else if (tab === 'users') {
      const uid = Number(ctx.route.query.user);
      if (Number.isInteger(uid) && uid > 0) d.user = await api.get(`${P}/users/${uid}`);
      else d.users = (await api.get(`${P}/users?q=${encodeURIComponent(d.q)}`)).users;
    } else if (tab === 'queue') d.queue = (await api.get(`${P}/queue`)).items;
    else if (tab === 'appeals') d.appeals = (await api.get(`${P}/appeals`)).appeals;
    else if (tab === 'apps') d.apps = (await api.get(`${P}/apps?q=${encodeURIComponent(d.q)}`)).apps;
    else if (tab === 'bans') d.sanctions = (await api.get(`${P}/sanctions`)).sanctions;
    else if (tab === 'audit') d.audit = (await api.get(`${P}/audit?limit=200`)).entries;
    else if (tab === 'rules') d.rules = (await api.get(`${P}/rules`)).rules;
    else if (tab === 'wallets') {
      const wid = Number(ctx.route.query.wallet);
      if (Number.isInteger(wid) && wid > 0) d.wallet = await api.get(`/v1/owner/wallets/${wid}`);
      else {
        const r = await api.get('/v1/owner/wallets');
        d.wallets = r.wallets || []; d.walletCheck = r.check || {};
        d.payouts = (await api.get('/v1/owner/payouts')).payouts || [];
      }
    }
    else if (tab === 'system') {
      d.kill = await api.get(`${P}/kill-switches`);
      const r = await api.get(`${P}/revocations`);
      d.revocations = r.revocations || []; d.ticketTTLHours = r.ticketTTLHours;
    }
    return d;
  },
  view,
  async mount(root, ctx) {
    // keep the typed date and the calendar box in step, and show the AM/PM box only in AM/PM mode
    for (const box of root.querySelectorAll('[data-until]')) {
      const typed = box.querySelector('[name=date]');
      const cal = box.querySelector('[name=calendar]');
      const clock = box.querySelector('[name=clock]');
      const mer = box.querySelector('[name=meridiem]');
      const sync = () => { mer.disabled = clock.value !== 'ampm'; mer.closest('.field').classList.toggle('muted', mer.disabled); };
      cal.addEventListener('change', () => { typed.value = calendarToTyped(cal.value); });
      typed.addEventListener('input', () => { const c = typedToCalendar(typed.value); if (c) cal.value = c; });
      clock.addEventListener('change', sync);
      sync();
    }
    return mountMedia(root, ctx.api);
  },
  actions: {
    userSearch: async (ctx, ds, v) => { ctx.go(`#/owner-panel?tab=users&q=${encodeURIComponent(v.q || '')}`); },
    appSearch: async (ctx, ds, v) => { ctx.go(`#/owner-panel?tab=apps&q=${encodeURIComponent(v.q || '')}`); },
    banPreview: async (ctx, ds, v) => {
      const input = readInput(v);
      const body = { account: Number(v.account), kind: v.kind, until: input, reason: v.reason, immediate: !!v.immediate };
      if (!Number.isInteger(body.account) || body.account < 1) throw new Error('Enter the account id (a number).');
      const r = await ctx.api.post(`${P}/sanctions/plan`, body);
      const forceUntil = v.kind === 'kick' || v.kind === 'terminate';
      const preview = forceUntil ? { forever: v.kind === 'terminate', endsMs: 0, human: v.kind === 'kick' ? 'now (sessions end once)' : (v.immediate ? 'now: the account is deleted immediately' : 'forever: the account is deleted after the grace period') } : r.until;
      ctx.state.ban = { body, plan: r.plan, preview, input: { ...input, date: v.date, time: v.time } };
      ctx.reload();
    },
    banApply: async (ctx, ds, v) => {
      const st = ctx.state.ban;
      if (!st) return;
      if (!v.confirmTime) throw new Error('Tick the box to confirm the end time.');
      const confirmEndsMs = st.preview.endsMs || 0;
      if (!canApply(st.preview, confirmEndsMs)) throw new Error('The preview does not match. Preview again.');
      await ctx.api.post(`${P}/sanctions`, { ...st.body, confirmEndsMs, confirmIp: !!v.confirmIp });
      ctx.state.ban = null;
      ctx.toast('Applied. It is in the audit log.', 'ok');
      ctx.reload();
    },
    banCancel: async (ctx) => { ctx.state.ban = null; ctx.reload(); },
    sanctionLift: async (ctx, ds, v) => { await ctx.api.post(`${P}/sanctions/${ds.id}/lift`, { note: v.note }); ctx.toast('Lifted', 'ok'); ctx.reload(); },
    queueDecide: async (ctx, ds, v, el, ev) => { await ctx.api.post(`${P}/queue/${ds.id}/decision`, { approve: submitted(ev) === '1', note: v.note }); ctx.toast('Done', 'ok'); ctx.reload(); },
    appealDecide: async (ctx, ds, v, el, ev) => {
      const accept = submitted(ev) === '1';
      await ctx.api.post(`${P}/appeals/${ds.id}/decision`, { accept, reason: v.reason, allowAgainDays: Number(v.days) || 0 });
      ctx.toast(accept ? 'Appeal accepted: the sanction is lifted' : 'Appeal declined', 'ok');
      ctx.reload();
    },
    appModerate: async (ctx, ds, v, el, ev) => { await ctx.api.post(`${P}/apps/${ds.id}/moderate`, { state: submitted(ev), reason: v.reason }); ctx.toast('Saved', 'ok'); ctx.reload(); },
    userApps: async (ctx, ds, v, el, ev) => {
      const state = submitted(ev);
      const r = await ctx.api.post(`${P}/users/${ds.id}/apps`, { state, reason: v.reason });
      ctx.toast(`${r.apps} app(s) updated`, 'ok');
      ctx.reload();
    },
    killSave: async (ctx, ds, v) => {
      await ctx.api.put(`${P}/kill-switches`, killBody(v));
      ctx.toast('Switches saved', 'ok'); ctx.reload();
    },
    revoke: async (ctx, ds, v) => { await ctx.api.post(`${P}/revocations`, { kind: v.kind, value: (v.value || '').trim(), reason: v.reason }); ctx.toast('Revoked', 'ok'); ctx.reload(); },
    revokeLift: async (ctx, ds, v) => { await ctx.api.post(`${P}/revocations/${ds.id}/lift`, { note: v.note }); ctx.toast('Lifted', 'ok'); ctx.reload(); },
    signalImport: async (ctx, ds, v) => { await ctx.api.post(`${P}/signals/import`, v); ctx.toast('Added to the review queue', 'ok'); ctx.go('#/owner-panel?tab=queue'); },
    walletFreeze: async (ctx, ds, v, el, ev) => {
      const frozen = submitted(ev) === '1';
      await ctx.api.post(`/v1/owner/wallets/${ds.id}/freeze`, { frozen, reason: v.reason });
      ctx.toast(frozen ? 'Wallet frozen' : 'Wallet unfrozen', 'ok'); ctx.reload();
    },
    payoutsRun: async (ctx) => {
      const r = await ctx.api.post('/v1/owner/payouts/run', {});
      const l = r.payouts || [];
      ctx.toast(l.length ? `${l.filter((p) => p.state === 'paid').length} paid, ${l.filter((p) => p.state === 'failed').length} failed` : 'Nothing to pay out', 'ok');
      ctx.reload();
    },
    auditVerify: async (ctx) => {
      const r = await ctx.api.get(`${P}/audit/verify`);
      ctx.toast(r.ok ? `Chain intact (${r.entries} entries)` : `BROKEN at entry ${r.badSeq}`, r.ok ? 'ok' : 'error');
    },
  },
};
