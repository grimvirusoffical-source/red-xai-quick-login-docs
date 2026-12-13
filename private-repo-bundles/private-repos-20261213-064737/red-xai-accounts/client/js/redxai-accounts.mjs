// Red-XAI Accounts JS client (contract docs/API.md v1.1). ESM, no dependencies; runs in browsers and Node 18+.
// Public apps only: never put a client secret in browser, desktop, mobile or extension code.

export const SAFE_SPECIALS = '!#$%&()*+,-./:;=?@[]^_{|}~';

/** Mirrors the server's username rules (hints only; the server decides). */
export function usernameChecks(u) {
  const chars = [...u];
  const sep = (c) => c === '_' || c === '-' || c === '.';
  let letters = 0, ok = chars.length > 0;
  for (const c of chars) {
    if (/[A-Za-z]/.test(c)) letters++;
    else if (!/[0-9_.-]/.test(c)) ok = false;
  }
  return { length: chars.length >= 8 && chars.length <= 32, chars: ok, letters: letters >= 3,
    edges: chars.length > 0 && !sep(chars[0]) && !sep(chars[chars.length - 1]) };
}

/** Mirrors the server's password rules (hints only). */
export function passwordChecks(p) {
  const chars = [...p];
  let upper = false, lower = false, digit = false, special = false, ok = chars.length > 0;
  for (const c of chars) {
    if (c >= 'A' && c <= 'Z') upper = true;
    else if (c >= 'a' && c <= 'z') lower = true;
    else if (c >= '0' && c <= '9') digit = true;
    else if (SAFE_SPECIALS.includes(c)) special = true;
    else ok = false;
  }
  return { length: chars.length >= 12 && chars.length <= 665, upper, lower, digit, special, chars: ok };
}

const b64url = (bytes) => {
  let s = '';
  for (const b of new Uint8Array(bytes)) s += String.fromCharCode(b);
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
};

/** PKCE S256 pair: { verifier, challenge } (verifier is 43 chars). */
export async function createPKCE() {
  const raw = crypto.getRandomValues(new Uint8Array(32));
  const verifier = b64url(raw);
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(verifier));
  return { verifier, challenge: b64url(digest) };
}

export function randomState() { return b64url(crypto.getRandomValues(new Uint8Array(16))); }

export class RedXAIAccountsError extends Error {
  constructor(status, body) {
    super(body.message || body.error_description || body.error || `HTTP ${status}`);
    this.status = status;
    this.code = body.error;
    this.field = body.field;
  }
}

export class RedXAIAccounts {
  /** @param {{issuer: string, clientId: string, fetch?: typeof fetch}} opts */
  constructor({ issuer, clientId, fetch: f }) {
    this.issuer = issuer.replace(/\/+$/, '');
    this.clientId = clientId;
    this.fetch = f || globalThis.fetch.bind(globalThis);
  }

  async #json(method, path, body, session) {
    const headers = {};
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    if (session) headers.Authorization = 'Bearer ' + session;
    const res = await this.fetch(this.issuer + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
    const text = await res.text();
    const data = text ? JSON.parse(text) : {};
    if (!res.ok) throw new RedXAIAccountsError(res.status, data);
    return data;
  }

  async #form(path, params) {
    const body = new URLSearchParams({ client_id: this.clientId, ...params });
    const res = await this.fetch(this.issuer + path, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body });
    const text = await res.text();
    const data = text ? JSON.parse(text) : {};
    if (!res.ok) throw new RedXAIAccountsError(res.status, data);
    return data;
  }

  rules() { return this.#json('GET', '/v1/rules?app=' + encodeURIComponent(this.clientId)); }
  terms() { return this.#json('GET', '/v1/tos?app=' + encodeURIComponent(this.clientId)); }
  /** Call after the user scrolled to the end and pressed "Read ToS". */
  async tosRead(terms) {
    return (await this.#json('POST', '/v1/tos/read', { app: this.clientId, version: terms.version, appVersion: terms.appVersion || '' })).grant;
  }
  /** Call when the user presses "Agree to ToS". */
  tosAgree(grant) { return this.#json('POST', '/v1/tos/agree', { grant }); }
  signup(input) { return this.#json('POST', '/v1/signup', { app: this.clientId, ...input }); }
  login(login, password) { return this.#json('POST', '/v1/login', { app: this.clientId, login, password }); }
  login2fa(challenge, code) { return this.#json('POST', '/v1/login/2fa', { challenge, code }); }
  resendLoginSMS(challenge) { return this.#json('POST', '/v1/login/2fa/resend', { challenge }); }
  resendSignupSMS(session) { return this.#json('POST', '/v1/signup/resend-sms', {}, session); }
  confirm2fa(session, code) { return this.#json('POST', '/v1/me/2fa/confirm', { code }, session); }
  me(session) { return this.#json('GET', '/v1/me', undefined, session); }
  acceptTos(session, grant) { return this.#json('POST', '/v1/me/tos', { grant }, session); }
  logout(session) { return this.#json('POST', '/v1/logout', {}, session); }
  verifyEmail(token) { return this.#json('POST', '/v1/email/verify', { token }); }
  forgotPassword(email) { return this.#json('POST', '/v1/password/forgot', { email }); }

  /** Builds the hosted sign-in URL (add screen_hint: 'signup' to open sign-up). */
  authorizeUrl({ redirectUri, scope = 'openid profile email', state, nonce, challenge, extra = {} }) {
    const q = new URLSearchParams({ client_id: this.clientId, redirect_uri: redirectUri, response_type: 'code', scope,
      state, code_challenge: challenge, code_challenge_method: 'S256', ...extra });
    if (nonce) q.set('nonce', nonce);
    return this.issuer + '/oauth2/authorize?' + q.toString();
  }
  exchangeCode({ code, redirectUri, verifier }) {
    return this.#form('/oauth2/token', { grant_type: 'authorization_code', code, redirect_uri: redirectUri, code_verifier: verifier });
  }
  /** Rotates the refresh token: always keep the new one (reuse revokes the family). */
  refresh(refreshToken) { return this.#form('/oauth2/token', { grant_type: 'refresh_token', refresh_token: refreshToken }); }
  /** First-party apps: trade a fresh rxa_s_ session (≤10 min old, once) for tokens. */
  exchangeSession(session, scope = 'openid profile email') {
    return this.#form('/oauth2/token', { grant_type: 'urn:red-xai:grant-type:session', subject_token: session, scope });
  }
  revoke(refreshToken) { return this.#form('/oauth2/revoke', { token: refreshToken }); }
  userinfo(accessToken) { return this.#json('GET', '/oauth2/userinfo', undefined, accessToken); }
}

/** Decodes (does NOT verify) a JWT payload; verify access tokens on your backend against JWKS. */
export function decodeJwt(token) {
  const p = token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/');
  return JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(p + '==='.slice((p.length + 3) % 4)), (c) => c.charCodeAt(0))));
}
