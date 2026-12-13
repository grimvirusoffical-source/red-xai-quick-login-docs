import { $, api, app, params, showError, tosGate, safeReturn } from './common.js';

function msg(t) { $('msg').textContent = t; }

async function load() {
  let me;
  try { me = await api('/v1/me'); } catch (e) {
    if (e.status === 401) { location.assign('/signin?app=' + encodeURIComponent(app)); return; }
    showError(e); return;
  }
  const info = $('info');
  info.textContent = '';
  const lines = [
    ['Username', me.username], ['Email', me.email + (me.emailVerified ? ' (confirmed)' : ' (not confirmed yet)')],
    ['Age group', me.ageBand === '18plus' ? '18+' + (me.adultVerified ? ' (verified)' : '') : '13–17'],
    ['Two-factor', me.twoFactor + ' (' + me.twoFactorState + ')'], ['Roles', me.roles.join(', ')],
  ];
  if (me.owner) lines.push(['Access', 'Owner']);
  const dl = document.createElement('dl');
  for (const [k, v] of lines) {
    const dt = document.createElement('dt'); dt.textContent = k;
    const dd = document.createElement('dd'); dd.textContent = v;
    dl.append(dt, dd);
  }
  info.append(dl);
  const pending = me.pending || [];
  if (pending.includes('tos')) {
    $('pending-tos').hidden = false;
    await tosGate(app, async (grant) => {
      try { await api('/v1/me/tos', { grant }); location.reload(); } catch (e) { showError(e); }
    });
  } else if (pending.includes('2fa_setup')) {
    $('pending-2fa').hidden = false;
  } else {
    if (safeReturn()) { location.assign(safeReturn()); return; }
    $('actions').hidden = false;
    $('resend').hidden = me.emailVerified;
    $('adult').hidden = me.ageBand !== '18plus' || me.adultVerified;
    $('developer').hidden = me.roles.includes('developer');
    const list = await api('/v1/me/sessions');
    const ul = $('sessions'); ul.textContent = '';
    for (const s of list) {
      const li = document.createElement('li');
      li.textContent = s.app + ' — ' + new Date(s.lastSeenMs).toLocaleString() + (s.current ? ' (this browser)' : '');
      ul.append(li);
    }
  }
}

$('setup-app').addEventListener('click', async () => {
  try { const r = await api('/v1/me/2fa/setup', { method: 'app' }); $('totp-secret').hidden = false; $('totp-secret').textContent = r.totp.secret; } catch (e) { showError(e); }
});
$('setup-phone').addEventListener('click', async () => {
  if ($('phone-wrap').hidden) { $('phone-wrap').hidden = false; $('phone').focus(); return; }
  try { await api('/v1/me/2fa/setup', { method: 'phone', phone: $('phone').value }); msg('Code sent.'); } catch (e) { showError(e); }
});
$('confirm-code').addEventListener('click', async () => {
  try { await api('/v1/me/2fa/confirm', { code: $('code').value.trim() }); location.reload(); } catch (e) { showError(e); }
});
$('resend').addEventListener('click', async () => { try { await api('/v1/email/resend', {}); msg('Verification email sent.'); } catch (e) { showError(e); } });
$('adult').addEventListener('click', async () => { try { const r = await api('/v1/me/age-verification', {}); location.assign(r.url); } catch (e) { showError(e); } });
$('developer').addEventListener('click', async () => { try { await api('/v1/me/developer', {}); location.reload(); } catch (e) { showError(e); } });
$('logout').addEventListener('click', async () => { try { await api('/v1/logout', {}); } finally { location.assign('/signin'); } });
$('revoke-all').addEventListener('click', async () => { try { await api('/v1/me/sessions/revoke-all', {}); } finally { location.assign('/signin'); } });
$('delete').addEventListener('click', async () => {
  try {
    await api('/v1/me/delete', { password: $('del-password').value, code: $('del-code').value.trim(), confirm: $('del-confirm').value });
    location.assign('/signin');
  } catch (e) { showError(e); }
});
if (params.get('welcome')) msg('Welcome! Check your email to confirm your address.');
load();
