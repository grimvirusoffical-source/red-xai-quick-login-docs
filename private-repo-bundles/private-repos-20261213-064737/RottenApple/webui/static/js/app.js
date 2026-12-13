import { html, raw } from './lib/html.js';
import { createApi, errorText, ApiError } from './lib/api.js';
import { matchRoute, safeNext } from './lib/router.js';
import { applyTheme, loadPref, savePref, THEMES } from './lib/theme.js';
import { navItems } from './lib/nav.js';
import { formValues } from './lib/forms.js';
import { logo, empty, field, input } from './lib/ui.js';
import store from './pages/store.js';
import appPage from './pages/appPage.js';
import coreplayers from './pages/coreplayers.js';
import music from './pages/music.js';
import ads from './pages/ads.js';
import account from './pages/account.js';
import dev from './pages/dev.js';
import admin from './pages/admin.js';
import owner from './pages/owner.js';
import ownerPanel from './pages/ownerPanel.js';
import appeal from './pages/appeal.js';
import terms from './pages/terms.js';
import about from './pages/about.js';
import { supportLinks } from './lib/legal.js';
import signin from './pages/auth.js';

const PAGES = Object.fromEntries([store, appPage, coreplayers, music, ads, account, dev, admin, owner, ownerPanel, appeal, terms, about, signin].map((p) => [p.name, p]));
const TOKEN_KEY = 'ra_token';

const root = document.getElementById('root');
const modalEl = document.getElementById('modal');
const toastEl = document.getElementById('toast');
const mq = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : { matches: true, addEventListener() {} };

const S = { me: null, config: null, token: null, state: {}, page: null, data: null, route: null, nav: 0, cleanup: null, themePref: loadPref(localStorage) };
try { S.token = sessionStorage.getItem(TOKEN_KEY); } catch { /* storage blocked */ }

const setToken = (t) => { S.token = t || null; try { t ? sessionStorage.setItem(TOKEN_KEY, t) : sessionStorage.removeItem(TOKEN_KEY); } catch { /* ignore */ } };

const api = createApi({
  getToken: () => S.token,
  onUnauthorized: () => { if (S.token) { setToken(null); S.me = null; } },
  onStepUp: () => stepUp(),
});

function toast(msg, kind = '') {
  toastEl.innerHTML = String(html`<div class="toast ${kind}">${msg}</div>`);
  clearTimeout(toast.t);
  toast.t = setTimeout(() => { toastEl.innerHTML = ''; }, kind === 'error' ? 8000 : 3500);
}

// The step-up dialog: a sensitive action needs a fresh authenticator code. Resolves true once
// the server accepts one, false if the person cancels.
function stepUp() {
  return new Promise((resolve) => {
    modalEl.innerHTML = String(html`<div class="overlay"><form class="modal stack" data-modal="stepup" role="dialog" aria-modal="true" aria-label="Confirm">
      <h2>Confirm it's you</h2><p class="muted">Enter a fresh code from your authenticator app to continue.</p><div id="stepup-error" class="notice bad hidden" role="alert"></div>
      ${field('6-digit code', input('code', { required: true, attrs: 'inputmode="numeric" autocomplete="one-time-code" maxlength="8"' }))}
      <div class="row"><button class="primary" type="submit">Confirm</button><button type="button" data-modal-cancel>Cancel</button></div></form></div>`);
    const form = modalEl.querySelector('form');
    const close = (ok) => { modalEl.innerHTML = ''; resolve(ok); };
    form.querySelector('input').focus();
    form.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      try {
        await api.post('/v1/2fa/step-up', { code: form.code.value.trim() }, { retried: true, noAuthRedirect: true });
        close(true);
      } catch (e) {
        const box = form.querySelector('#stepup-error');
        box.textContent = errorText(e);
        box.classList.remove('hidden');
      }
    });
    form.querySelector('[data-modal-cancel]').addEventListener('click', () => close(false));
  });
}

async function refreshMe() {
  if (!S.token) { S.me = null; return null; }
  try {
    const r = await api.get('/v1/me', { noAuthRedirect: true });
    S.me = r.step === 'ok' ? { ...r.account, termsRequired: !!(r.terms && r.terms.required), termsAccepted: (r.terms && r.terms.accepted) || '',
      under13Closed: !!r.under13Closed, maxRating: r.maxRating || 'everyone', emailVerified: !!r.emailVerified, deletion: r.deletion || null } : null; // a half-finished sign-in (password but no code yet) is not signed in
  } catch { setToken(null); S.me = null; }
  return S.me;
}

const ctx = () => ({
  api, me: S.me, config: S.config, route: S.route, origin: location.origin, state: S.state, getToken: () => S.token,
  go, toast, reload: () => navigate(true), rerender: () => render(), refreshMe: async () => { await refreshMe(); renderShell(); return S.me; },
  setToken, stepUp,
});

function go(hash) {
  if (safeNext(hash)) { location.assign(hash); return; } // a checkout page outside the SPA (sign-in return-to)
  if (location.hash === hash) navigate(true); else location.hash = hash;
}

function shell(content) {
  const items = navItems(S.me);
  const cur = S.route ? S.route.name : '';
  const fake = S.config && S.config.payments && S.config.payments.fakeMoney;
  const off = S.config && S.config.payments && !S.config.payments.enabled;
  return html`${fake ? html`<div class="banner fake" data-testid="fake-money">FAKE MONEY — this server uses a test payment stub. Nothing here is real.</div>` : ''}
    ${off ? html`<div class="banner info">Payments are not set up on this server yet.</div>` : ''}
    <header class="top"><a class="brand" href="#/store">${logo}<span>Rotten Apple</span></a>
      <nav class="main" aria-label="Main">${items.map(([n, l, h]) => html`<a href="${h}" ${n === cur ? raw('aria-current="page"') : ''}>${l}</a>`)}</nav>
      <div class="userbar"><select class="theme" data-action="theme" aria-label="Theme">${THEMES.map((t) => html`<option value="${t}" ${t === S.themePref ? raw('selected') : ''}>${t[0].toUpperCase() + t.slice(1)}</option>`)}</select>
        ${S.me ? html`<span class="small muted" data-testid="who">${S.me.email}</span><button type="button" data-action="signout">Sign out</button>` : html`<a class="btn primary" href="#/signin">Sign in</a>`}</div></header>
    <main id="main" tabindex="-1">${content}</main><footer class="foot" data-testid="footer"><div>Rotten Apple, a product of Red-XAI LLC. <a href="#/about" data-testid="link-about">About</a></div><div>${supportLinks({ appeal: true })}</div></footer>`;
}

function renderShell() {
  const main = document.getElementById('main');
  // QA B10: the browser (autofill, extensions, test drivers) can leave style="" on inputs; copying that
  // markup back through innerHTML trips the CSP (style-src 'self'). The app never uses inline styles.
  if (main) main.querySelectorAll('[style]').forEach((e) => e.removeAttribute('style'));
  const keep = main ? main.innerHTML : '';
  root.innerHTML = String(shell(raw(keep)));
}

function render() {
  if (S.cleanup) { try { S.cleanup(); } catch { /* ignore */ } S.cleanup = null; }
  const c = ctx();
  let body;
  try { body = S.page.view(S.data, c); } catch (e) { body = html`<div class="notice bad">This page could not be drawn: ${errorText(e)}</div>`; }
  root.innerHTML = String(shell(body));
  document.title = `${S.page.title || 'Rotten Apple'} — Rotten Apple`;
  if (S.page.mount) { try { Promise.resolve(S.page.mount(document.getElementById('main'), c)).then((f) => { if (typeof f === 'function') S.cleanup = f; }); } catch { /* ignore */ } }
}

async function navigate(keepScroll = false) {
  const n = ++S.nav;
  S.route = matchRoute(location.hash);
  const page = PAGES[S.route.name];
  if (!page) { S.page = { title: 'Not found', view: () => empty('There is nothing here.') }; S.data = {}; render(); return; }
  if (S.route.name === 'signin' && safeNext(S.route.query && S.route.query.next)) {
    if (S.me) { location.assign(safeNext(S.route.query.next)); return; } // already signed in: straight back to the plan
    S.state.returnTo = safeNext(S.route.query.next);
  }
  const c = ctx();
  // Terms owed: until the new text is accepted, only the Terms, the appeal page and sign-in stay open.
  if (S.me && S.me.termsRequired && !['terms', 'appeal', 'signin'].includes(S.route.name)) { S.state.returnTo = location.hash; location.hash = '#/terms'; return; }
  const acc = page.access(S.me);
  if (acc === 'signin') { S.state.returnTo = location.hash; S.state.auth = {}; location.hash = '#/signin'; return; }
  if (acc === 'forbidden') { S.page = { title: 'Not allowed', view: () => html`<div class="notice bad" data-testid="forbidden">You do not have access to this page.</div>` }; S.data = {}; render(); return; }
  try {
    const data = await page.load(c);
    if (n !== S.nav) return; // a newer navigation won
    S.page = page; S.data = data;
    render();
  } catch (e) {
    if (n !== S.nav) return;
    if (e instanceof ApiError && e.status === 401) { S.state.returnTo = location.hash; location.hash = '#/signin'; return; }
    S.page = { title: 'Error', view: () => html`<div class="notice bad" role="alert" data-testid="load-error">${errorText(e)}</div>` };
    S.data = {};
    render();
  }
  if (!keepScroll) window.scrollTo(0, 0);
}

async function runAction(el, ev) {
  const name = el.dataset.action;
  const page = S.page;
  const handler = page && page.actions && page.actions[name];
  const builtin = BUILTIN[name];
  if (!handler && !builtin) return;
  if (el.dataset.busy) return;
  el.dataset.busy = '1';
  const submit = el.tagName === 'FORM' ? el.querySelectorAll('button[type=submit]') : [];
  submit.forEach((b) => { b.disabled = true; });
  try {
    if (builtin) await builtin(el);
    else await handler(ctx(), { ...el.dataset }, el.tagName === 'FORM' ? formValues(el) : {}, el, ev);
  } catch (e) {
    toast(errorText(e), 'error');
  } finally {
    delete el.dataset.busy;
    submit.forEach((b) => { b.disabled = false; });
  }
}

const BUILTIN = {
  theme: async (el) => { S.themePref = el.value; savePref(localStorage, el.value); applyTheme(document, el.value, mq.matches); },
  signout: async () => {
    try { await api.post('/v1/logout', {}, { noAuthRedirect: true }); } catch { /* the token is gone either way */ }
    setToken(null); S.me = null; S.state = {};
    go('#/store');
    renderShell();
  },
};

document.addEventListener('click', (ev) => {
  const el = ev.target.closest('[data-action]');
  if (!el || el.tagName === 'FORM' || el.tagName === 'SELECT' || (el.tagName === 'BUTTON' && el.type === 'submit' && el.form)) return;
  ev.preventDefault();
  runAction(el, ev);
});
document.addEventListener('submit', (ev) => {
  const form = ev.target.closest('form[data-action]');
  if (!form) return;
  ev.preventDefault();
  runAction(form, ev);
});
document.addEventListener('change', (ev) => {
  const el = ev.target.closest('select[data-action]');
  if (el) runAction(el, ev);
});
window.addEventListener('hashchange', () => navigate());
mq.addEventListener && mq.addEventListener('change', () => { if (S.themePref === 'system') applyTheme(document, 'system', mq.matches); });

(async function boot() {
  applyTheme(document, S.themePref, mq.matches);
  try { S.config = await api.get('/v1/config'); } catch { S.config = { payments: { enabled: false, fakeMoney: false }, testPaymentTokens: [] }; }
  await refreshMe();
  if (!location.hash) location.hash = '#/store'; else navigate();
})();
