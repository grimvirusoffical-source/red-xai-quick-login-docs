import { $, api } from './common.js';
$('forgot').addEventListener('submit', async (ev) => {
  ev.preventDefault();
  try { const r = await api('/v1/password/forgot', { email: $('email').value }); $('msg').textContent = r.message; } catch (e) { $('msg').textContent = e.message; }
});
