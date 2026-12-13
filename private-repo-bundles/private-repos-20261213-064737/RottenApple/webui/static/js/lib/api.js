// API client. It takes fetch and the token store as arguments so it runs in node tests too.
export class ApiError extends Error {
  constructor(status, code, message, body) {
    super(message || code || `HTTP ${status}`);
    this.name = 'ApiError';
    this.status = status;
    this.code = code || '';
    this.body = body;
  }
}

let idemCounter = 0;
// idem makes a fresh idempotency key. One key per user intent: the UI makes it when a form is
// drawn and reuses it on a retry, so a double click or a flaky network cannot charge twice.
export function idem(prefix = 'ui', rnd = Math.random) {
  idemCounter += 1;
  const t = Date.now().toString(36);
  const r = Math.floor(rnd() * 36 ** 6).toString(36).padStart(6, '0');
  return `${prefix}-${t}-${idemCounter}-${r}`.slice(0, 80);
}

export function createApi({ base = '', fetchImpl, getToken = () => null, onUnauthorized = () => {}, onStepUp = null } = {}) {
  const f = fetchImpl || ((...a) => globalThis.fetch(...a));

  async function raw(method, path, body, opts = {}) {
    const headers = { Accept: 'application/json' };
    const tok = opts.token !== undefined ? opts.token : getToken();
    if (tok) headers.Authorization = `Bearer ${tok}`;
    let payload;
    if (body instanceof FormData) payload = body;
    else if (body !== undefined && body !== null) { headers['Content-Type'] = 'application/json'; payload = JSON.stringify(body); }
    const res = await f(base + path, { method, headers, body: payload });
    if (opts.blob && res.ok) return res.blob();
    let data = null;
    const text = await res.text();
    if (text) { try { data = JSON.parse(text); } catch { data = { raw: text }; } }
    if (!res.ok) {
      const err = new ApiError(res.status, data && data.error, data && data.message, data);
      err.retryAfter = Number(res.headers && res.headers.get && res.headers.get('Retry-After')) || 0;
      throw err;
    }
    return data;
  }

  async function call(method, path, body, opts = {}) {
    try {
      return await raw(method, path, body, opts);
    } catch (e) {
      if (e instanceof ApiError && e.status === 401 && !opts.noAuthRedirect) onUnauthorized(e);
      if (e instanceof ApiError && e.status === 403 && e.code === 'step_up_required' && onStepUp && !opts.retried) {
        if (await onStepUp()) return call(method, path, body, { ...opts, retried: true });
      }
      throw e;
    }
  }

  return {
    call,
    get: (p, o) => call('GET', p, undefined, o),
    post: (p, b, o) => call('POST', p, b ?? {}, o),
    put: (p, b, o) => call('PUT', p, b ?? {}, o),
    del: (p, o) => call('DELETE', p, undefined, o),
    // upload sends a multipart form: fields plus one file.
    upload(path, fields, fileField, file, filename = 'upload') {
      const fd = new FormData();
      for (const [k, v] of Object.entries(fields || {})) fd.append(k, v);
      fd.append(fileField, file, filename);
      return call('POST', path, fd);
    },
    blob: (p) => call('GET', p, undefined, { blob: true }),
  };
}

export function errorText(e) {
  if (!(e instanceof ApiError)) return String(e && e.message ? e.message : e);
  if (e.status === 429 && e.retryAfter) return `Too many attempts. Try again in ${e.retryAfter} seconds.`;
  if (e.status === 501) return e.message || 'This feature is not set up on this server.';
  return e.message || e.code || `Request failed (${e.status})`;
}
