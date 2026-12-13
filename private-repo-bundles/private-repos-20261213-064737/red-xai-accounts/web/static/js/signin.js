import { $, api, app, showError, safeReturn, showAppName } from './common.js';

let challenge = '';

function rememberChoice() {
  const mode = $('remember').value;
  const customDays = mode === 'custom' ? Number($('custom-days').value || 0) : 0;
  return { remember: mode, customDays };
}

$('remember').addEventListener('change', () => {
  $('remember-custom').hidden = $('remember').value !== 'custom';
});

function next(r) {
  if (r.pending && r.pending.length) { location.assign('/account?app=' + encodeURIComponent(app) + (safeReturn() ? '&return=' + encodeURIComponent(safeReturn()) : '')); return; }
  location.assign(safeReturn() || '/account');
}

$('signin').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  showError(null);
  try {
    const r = await api('/v1/login', { app, login: $('login').value, password: $('password').value, ...rememberChoice() });
    if (r.step === '2fa') {
      challenge = r.challenge;
      $('signin').hidden = true;
      $('twofa').hidden = false;
      if (r.method === 'phone') {
        $('twofa-msg').textContent = 'We sent a code to ' + (r.phoneMasked || 'your phone') + '.';
        $('resend').hidden = false;
      }
      $('code').focus();
      return;
    }
    next(r);
  } catch (e) { showError(e); }
});

$('twofa').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  showError(null);
  try { next(await api('/v1/login/2fa', { challenge, code: $('code').value.trim() })); } catch (e) { showError(e); }
});

$('resend').addEventListener('click', async () => {
  try { await api('/v1/login/2fa/resend', { challenge }); } catch (e) { showError(e); }
});

const ret = safeReturn();
if (ret) $('signup-link').href = '/signup?app=' + encodeURIComponent(app) + '&return=' + encodeURIComponent(ret);
showAppName();
