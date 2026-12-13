import { html } from '../lib/html.js';
import { field, input } from '../lib/ui.js';
import { errorText } from '../lib/api.js';

// Sign in with email + password, then the second step: authenticator code (or first-time setup).
// The page keeps its own small state in ctx.state.auth: {step, secret, uri, codes}.

export function view(data, ctx) {
  const a = (ctx && ctx.state && ctx.state.auth) || data.auth || {};
  const err = a.error ? html`<div class="notice bad" role="alert">${a.error}</div>` : '';
  if (a.step === 'codes') {
    return html`<div class="card accent stack" data-testid="recovery-codes"><h1>Save your recovery codes</h1>
      <p>Each code works once if you lose your authenticator. They are shown only now. Store them somewhere safe, not in this browser.</p>
      <div class="codes">${a.codes.map((c) => html`<div>${c}</div>`)}</div>
      <button class="primary" data-action="codesDone">I saved them</button></div>`;
  }
  if (a.step === 'enroll') {
    return html`<form class="card accent stack" data-action="confirm" data-testid="enroll"><h1>Set up two-factor sign-in</h1>${err}
      <p>Add this key to an authenticator app (Apple Passwords, 1Password, Authy, Google Authenticator), then enter the 6-digit code it shows.</p>
      <dl class="kv"><dt>Key</dt><dd class="mono" data-testid="totp-secret">${a.secret}</dd><dt>Link</dt><dd class="mono small">${a.uri}</dd></dl>
      ${field('6-digit code', input('code', { required: true, attrs: 'inputmode="numeric" autocomplete="one-time-code" maxlength="8"' }))}
      <button class="primary" type="submit">Confirm</button></form>`;
  }
  if (a.step === 'totp') {
    return html`<form class="card accent stack" data-action="verify" data-testid="totp"><h1>Two-factor code</h1>${err}
      <p>Enter the 6-digit code from your authenticator app.</p>
      ${field('Code', input('code', { required: true, attrs: 'inputmode="numeric" autocomplete="one-time-code" maxlength="8" autofocus' }))}
      <div class="row"><button class="primary" type="submit">Verify</button><button type="button" class="link" data-action="useRecovery">Use a recovery code</button></div></form>`;
  }
  if (a.step === 'recovery') {
    return html`<form class="card accent stack" data-action="recovery"><h1>Recovery code</h1>${err}
      <p>A recovery code signs you in, then you must set up a new authenticator.</p>
      ${field('Recovery code', input('code', { required: true }))}
      <div class="row"><button class="primary" type="submit">Continue</button><button type="button" class="link" data-action="useRecovery" data-off="1">Back</button></div></form>`;
  }
  if (a.mode === 'forgot') {
    return html`<div class="stack" data-testid="forgot"><form class="card accent stack" data-action="forgot"><h1>Forgot your password?</h1>${err}${a.info ? html`<div class="notice ok" role="status">${a.info}</div>` : ''}
      <p>We email a reset code to the address of your account. The code works once, for 30 minutes.</p>
      ${field('Email', input('email', { type: 'email', required: true, attrs: 'autocomplete="username"' }))}
      <button class="primary" type="submit">Email me a code</button></form>
      <form class="card stack" data-action="reset"><h2>I have a code</h2>
      ${field('Reset code', input('code', { required: true, attrs: 'autocomplete="one-time-code"' }))}
      ${field('New password', input('password', { type: 'password', required: true, attrs: 'autocomplete="new-password"' }), 'At least 10 characters. Every device is signed out.')}
      <div class="row"><button class="primary" type="submit">Set new password</button><button type="button" class="link" data-action="toggleMode" data-to="signin">Back to sign in</button></div></form></div>`;
  }
  const signup = a.mode === 'signup';
  return html`<form class="card accent stack" data-action="${signup ? 'signup' : 'signin'}" data-testid="signin"><h1>${signup ? 'Create a Red-XAI Account' : 'Sign in with your Red-XAI Account'}</h1>${err}
    ${field('Email', input('email', { type: 'email', required: true, attrs: 'autocomplete="username"' }))}
    ${field('Password', input('password', { type: 'password', required: true, attrs: `autocomplete="${signup ? 'new-password' : 'current-password'}"` }), signup ? 'At least 10 characters.' : '')}
    ${signup ? field('Date of birth', input('birthDate', { type: 'date', required: true }), 'You must be 13 or older. Used once to set what you can see: we keep only an age group (13 to 17, or 18 and over), not your birthday. 18+ apps need an ID check.') : ''}
    ${signup ? html`<input type="hidden" name="termsVersion" value="${data.termsVersion || ''}">
      <label class="inline-check" data-testid="terms-check"><input type="checkbox" name="acceptTerms" required> I have read and accept the <a href="#/terms" target="_blank" rel="noopener">Terms of Service and Privacy Notice</a>.</label>` : ''}
    <div class="row"><button class="primary" type="submit">${signup ? 'Create Red-XAI Account' : 'Sign in'}</button>
      <button type="button" class="link" data-action="toggleMode">${signup ? 'I already have a Red-XAI Account' : 'Create a Red-XAI Account'}</button></div>
    ${signup ? '' : html`<p class="small"><button type="button" class="link" data-action="toggleMode" data-to="forgot" data-testid="forgot-link">Forgot your password?</button></p>`}
    ${signup ? '' : html`<p class="small muted">Limited or banned? <a href="#/appeal" data-testid="appeal-link">Appeal a decision</a>.</p>`}</form>`;
}

async function finish(ctx) {
  await ctx.refreshMe();
  ctx.state.auth = {};
  ctx.go(ctx.state.returnTo || '#/store');
  ctx.state.returnTo = null;
}

async function afterLogin(ctx, res) {
  ctx.setToken(res.token);
  if (res.step === 'enroll') {
    const e = await ctx.api.post('/v1/2fa/enroll');
    ctx.state.auth = { step: 'enroll', secret: e.secret, uri: e.uri };
    return ctx.rerender();
  }
  if (res.step === 'totp') { ctx.state.auth = { step: 'totp' }; return ctx.rerender(); }
  return finish(ctx);
}

const wrap = (fn) => async (ctx, ds, v, el) => {
  try { await fn(ctx, ds, v, el); } catch (e) { ctx.state.auth = { ...(ctx.state.auth || {}), error: errorText(e) }; ctx.rerender(); }
};

export default {
  name: 'signin',
  title: 'Sign in',
  access: () => true,
  async load(ctx) {
    let termsVersion = '';
    try { const l = await ctx.api.get('/v1/legal'); const t = l.docs.find((x) => x.required); termsVersion = t ? t.version : ''; } catch { /* sign-up will say so */ }
    return { auth: ctx.state.auth || {}, termsVersion };
  },
  view,
  actions: {
    toggleMode: async (ctx, ds) => { const a = ctx.state.auth || {}; ctx.state.auth = { mode: ds && ds.to ? ds.to : a.mode === 'signup' ? 'signin' : 'signup' }; ctx.reload(); },
    forgot: wrap(async (ctx, ds, v) => { const r = await ctx.api.post('/v1/password/forgot', { email: v.email }, { token: null, noAuthRedirect: true }); ctx.state.auth = { mode: 'forgot', info: r.message }; ctx.rerender(); }),
    reset: wrap(async (ctx, ds, v) => { const r = await ctx.api.post('/v1/password/reset', { code: v.code.trim(), password: v.password }, { token: null, noAuthRedirect: true }); ctx.state.auth = { mode: 'signin', error: '' }; ctx.toast(r.message, 'ok'); ctx.rerender(); }),
    signin: wrap(async (ctx, ds, v) => { await afterLogin(ctx, await ctx.api.post('/v1/login', { email: v.email, password: v.password }, { token: null, noAuthRedirect: true })); }),
    signup: wrap(async (ctx, ds, v) => {
      await ctx.api.post('/v1/signup', { email: v.email, password: v.password, birthDate: v.birthDate, acceptTerms: v.acceptTerms ? v.termsVersion : '' }, { token: null });
      await afterLogin(ctx, await ctx.api.post('/v1/login', { email: v.email, password: v.password }, { token: null }));
    }),
    verify: wrap(async (ctx, ds, v) => { await ctx.api.post('/v1/2fa/verify', { code: v.code.trim() }, { noAuthRedirect: true }); await finish(ctx); }),
    confirm: wrap(async (ctx, ds, v) => {
      const r = await ctx.api.post('/v1/2fa/confirm', { code: v.code.trim() }, { noAuthRedirect: true });
      ctx.state.auth = { step: 'codes', codes: r.recoveryCodes || [] };
      ctx.rerender();
    }),
    codesDone: async (ctx) => finish(ctx),
    useRecovery: async (ctx, ds) => { ctx.state.auth = { step: ds.off ? 'totp' : 'recovery' }; ctx.rerender(); },
    recovery: wrap(async (ctx, ds, v) => {
      await ctx.api.post('/v1/2fa/recovery-code', { code: v.code.trim() }, { noAuthRedirect: true });
      const e = await ctx.api.post('/v1/2fa/enroll');
      ctx.state.auth = { step: 'enroll', secret: e.secret, uri: e.uri };
      ctx.rerender();
    }),
  },
};
