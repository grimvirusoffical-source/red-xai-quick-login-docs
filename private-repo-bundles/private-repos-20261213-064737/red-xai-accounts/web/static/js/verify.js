import { $, api } from './common.js';
const token = new URLSearchParams(location.hash.slice(1)).get('token') || '';
history.replaceState(null, '', location.pathname);
api('/v1/email/verify', { token })
  .then(() => { $('msg').textContent = 'Thanks, your email is confirmed.'; })
  .catch((e) => { $('msg').textContent = e.message; });
