// Shared helpers for the hosted pages. The server enforces every rule; these only mirror them as hints.
export const $ = (id) => document.getElementById(id);
export const params = new URLSearchParams(location.search);
export const app = (params.get('app') || 'accounts').replace(/[^a-z0-9-]/g, '');

export const SAFE_SPECIALS = '!#$%&()*+,-./:;=?@[]^_{|}~';

export async function api(path, body, method) {
  const opts = { method: method || (body === undefined ? 'GET' : 'POST'), credentials: 'same-origin', headers: {} };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  let data = {};
  try { data = await res.json(); } catch (_) { /* empty */ }
  if (!res.ok) {
    const err = new Error(data.message || 'Something went wrong.');
    err.code = data.error; err.field = data.field; err.status = res.status;
    throw err;
  }
  return data;
}

export function usernameChecks(u) {
  const n = [...u].length;
  let letters = 0, chars = n > 0;
  for (const c of u) {
    if (/[A-Za-z]/.test(c)) letters++;
    else if (!/[0-9_.-]/.test(c)) chars = false;
  }
  const sep = (c) => c === '_' || c === '-' || c === '.';
  return { length: n >= 8 && n <= 32, chars, letters: letters >= 3, edges: n > 0 && !sep(u[0]) && !sep(u[u.length - 1]) };
}

export function passwordChecks(p) {
  const n = [...p].length;
  let upper = false, lower = false, digit = false, special = false, chars = n > 0;
  for (const c of p) {
    if (c >= 'A' && c <= 'Z') upper = true;
    else if (c >= 'a' && c <= 'z') lower = true;
    else if (c >= '0' && c <= '9') digit = true;
    else if (SAFE_SPECIALS.includes(c)) special = true;
    else chars = false;
  }
  return { length: n >= 12 && n <= 665, upper, lower, digit, special, chars };
}

// paint sets each <li data-req> to green (ok) or red (bad).
export function paint(listId, checks) {
  let all = true;
  for (const li of $(listId).querySelectorAll('li[data-req]')) {
    const ok = !!checks[li.dataset.req];
    all = all && ok;
    li.classList.toggle('ok', ok);
    li.classList.toggle('bad', !ok);
    li.setAttribute('aria-label', (ok ? 'Met: ' : 'Not met: ') + li.textContent);
  }
  return all;
}

export function status(id, text, ok) {
  const el = $(id);
  el.textContent = text || '';
  el.classList.toggle('ok', ok === true);
  el.classList.toggle('bad', ok === false);
}

export function showError(err) {
  const el = $('form-error');
  if (!el) return;
  if (!err) { el.hidden = true; el.textContent = ''; return; }
  el.textContent = err.message || String(err);
  el.hidden = false;
  el.focus?.();
}

export function debounce(fn, ms) {
  let t;
  return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
}

// copyArrow wires an up/down arrow button that copies a field into its confirm field.
export function copyArrow(buttonId, fromId, toId, after) {
  $(buttonId).addEventListener('click', () => {
    $(toId).value = $(fromId).value;
    $(toId).dispatchEvent(new Event('input', { bubbles: true }));
    if (after) after();
  });
}

// tosGate renders the ToS and wires "Read ToS" (enabled only at the bottom of the scroll box) then
// "Agree to ToS". onAgreed receives the agreed grant.
export async function tosGate(appId, onAgreed) {
  const box = $('tos-box'), read = $('tos-read'), agree = $('tos-agree');
  const t = await api('/v1/tos?app=' + encodeURIComponent(appId));
  let text = t.title + '\nVersion ' + t.version + '\n\n' + t.text;
  if (t.appVersion) text += '\n\n' + (t.appTitle || (t.appName + ' Terms')) + '\nVersion ' + t.appVersion + '\n\n' + t.appText;
  if (t.privacyText) text += '\n\n' + t.privacyText;
  box.textContent = text;
  let grant = '';
  const atBottom = () => box.scrollTop + box.clientHeight >= box.scrollHeight - 4;
  const check = () => {
    if (!grant && atBottom()) {
      read.disabled = false;
      status('tos-status', 'You reached the end. Click Read ToS.', null);
    }
  };
  box.addEventListener('scroll', check);
  check();
  read.addEventListener('click', async () => {
    if (!atBottom()) return;
    try {
      const r = await api('/v1/tos/read', { app: appId, version: t.version, appVersion: t.appVersion || '' });
      grant = r.grant;
      read.disabled = true;
      agree.disabled = false;
      status('tos-status', 'Now click Agree to ToS.', null);
    } catch (e) { status('tos-status', e.message, false); }
  });
  agree.addEventListener('click', async () => {
    try {
      await api('/v1/tos/agree', { grant });
      agree.disabled = true;
      status('tos-status', 'You agreed to the Terms of Service.', true);
      onAgreed(grant);
    } catch (e) { status('tos-status', e.message, false); }
  });
}

export function safeReturn() {
  const r = params.get('return') || '';
  return r.startsWith('/oauth2/authorize?') ? r : '';
}

export async function showAppName() {
  if (app === 'accounts') return;
  try {
    const r = await api('/v1/rules?app=' + encodeURIComponent(app));
    const el = $('app-name');
    if (el) el.textContent = ' — continuing to ' + r.app.name;
  } catch (_) { /* unknown app: the server refuses it */ }
}
