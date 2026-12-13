import { $, api, paint, passwordChecks, copyArrow } from './common.js';
const token = new URLSearchParams(location.hash.slice(1)).get('token') || '';
history.replaceState(null, '', location.pathname);
$('password').addEventListener('input', () => paint('password-reqs', passwordChecks($('password').value)));
copyArrow('copy-password', 'password', 'passwordConfirm');
$('reset').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  try {
    await api('/v1/password/reset', { token, password: $('password').value, passwordConfirm: $('passwordConfirm').value });
    $('msg').textContent = 'Your password is set. You can sign in now.';
    $('reset').hidden = true;
  } catch (e) { $('msg').textContent = e.message; }
});
