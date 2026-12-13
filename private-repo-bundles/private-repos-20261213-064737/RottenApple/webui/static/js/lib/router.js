// Hash router: "#/app/12?x=1" -> { name: "app", params: { id: "12" }, query: { x: "1" } }.
export const ROUTES = [
  { name: 'store', pattern: '/store' },
  { name: 'app', pattern: '/app/:id' },
  { name: 'coreplayers', pattern: '/core-players' },
  { name: 'music', pattern: '/music' },
  { name: 'ads', pattern: '/ads' },
  { name: 'account', pattern: '/account' },
  { name: 'dev', pattern: '/dev' },
  { name: 'admin', pattern: '/admin' },
  { name: 'owner', pattern: '/owner' },
  { name: 'ownerPanel', pattern: '/owner-panel' },
  { name: 'appeal', pattern: '/appeal' },
  { name: 'terms', pattern: '/terms' },
  { name: 'about', pattern: '/about' },
  { name: 'signin', pattern: '/signin' },
];

export function parseHash(hash) {
  let h = String(hash || '').replace(/^#/, '');
  if (!h.startsWith('/')) h = '/' + h;
  const [path, qs = ''] = h.split('?', 2);
  const query = {};
  for (const kv of qs.split('&')) {
    if (!kv) continue;
    const [k, v = ''] = kv.split('=');
    try { query[decodeURIComponent(k)] = decodeURIComponent(v.replace(/\+/g, ' ')); } catch { /* ignore bad escapes */ }
  }
  return { path: path.replace(/\/+$/, '') || '/', query };
}

export function matchRoute(hash, routes = ROUTES) {
  const { path, query } = parseHash(hash);
  if (path === '/') return { name: 'store', params: {}, query };
  const segs = path.split('/').filter(Boolean);
  for (const r of routes) {
    const ps = r.pattern.split('/').filter(Boolean);
    if (ps.length !== segs.length) continue;
    const params = {};
    let ok = true;
    for (let i = 0; i < ps.length; i++) {
      if (ps[i].startsWith(':')) {
        let v;
        try { v = decodeURIComponent(segs[i]); } catch { ok = false; break; }
        params[ps[i].slice(1)] = v;
      } else if (ps[i] !== segs[i]) { ok = false; break; }
    }
    if (ok) return { name: r.name, params, query };
  }
  return { name: 'notfound', params: {}, query };
}

export function href(name, params = {}) {
  const r = ROUTES.find((x) => x.name === name);
  if (!r) return '#/store';
  return '#' + r.pattern.replace(/:(\w+)/g, (_, k) => encodeURIComponent(params[k] ?? ''));
}

// safeNext accepts only the store's own checkout pages as a post-sign-in destination (no other paths,
// no other origins, no scheme tricks), so #/signin?next=… cannot become an open redirect.
const NEXT_RE = /^\/billing\/(checkout|return)(\?[A-Za-z0-9_\-.=&%]*)?$/;
export function safeNext(v) {
  return typeof v === 'string' && v.length <= 300 && NEXT_RE.test(v) ? v : '';
}

/** The sign-in route with a return-to for a checkout page. */
export function signinHref(next) {
  const n = safeNext(next);
  return '/#/signin' + (n ? '?next=' + encodeURIComponent(n) : '');
}
