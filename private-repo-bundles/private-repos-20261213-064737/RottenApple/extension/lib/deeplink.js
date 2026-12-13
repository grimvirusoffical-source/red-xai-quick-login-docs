// rottenapple:// deep links. The grammar and the test vectors (launcher/testdata/deeplinks.json) are
// shared with the Go launcher and the browser extension; keep them in step.
//
//   rottenapple://install?app=<reverse-dns app id>&store=<origin of the store that lists it>
//   rottenapple://open?app=<app id>
//   rottenapple://connect?service=<redx|gendragoon>[&request=<id>][&host=<origin>[&pin=<sha256 hex>]][&invite=<token>]
//   rottenapple://<redx|gendragoon>-callback?code=<code>&state=<state>[&host=<origin>[&pin=<sha256 hex>]]
//
// A link only ASKS the launcher; the launcher shows its own confirmation and verifies everything.

export const APP_ID = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?){1,8}$/;

export function validStoreOrigin(o) {
  let u;
  try { u = new URL(o); } catch { return false; }
  if (u.origin !== o) return false; // origin only: no path, query, credentials
  if (u.protocol === 'https:') return true;
  // plain http only for a store on this machine (the demo and local development)
  return u.protocol === 'http:' && (u.hostname === '127.0.0.1' || u.hostname === 'localhost' || u.hostname === '[::1]');
}

export const CONNECT_SERVICES = ['redx', 'gendragoon'];
const REQUEST_ID = /^[A-Za-z0-9_-]{8,64}$/;
const INVITE_ID = /^[A-Za-z0-9_-]{8,128}$/;
const PAIR_CODE = /^[A-Za-z0-9-]{6,64}$/;
const STATE = /^[A-Za-z0-9_-]{16,128}$/;
const PIN = /^[0-9a-f]{64}$/;

// buildConnectLink makes the link a page uses to ask the launcher to connect a service.
export function buildConnectLink(service, request) {
  if (!CONNECT_SERVICES.includes(service)) return null;
  if (request === undefined) return `rottenapple://connect?service=${service}`;
  if (!REQUEST_ID.test(request)) return null;
  return `rottenapple://connect?service=${service}&request=${request}`;
}

export function buildDeepLink(action, appId, storeOrigin) {
  if (!['install', 'open'].includes(action) || !APP_ID.test(appId) || appId.length > 120) return null;
  if (action === 'open') return `rottenapple://open?app=${encodeURIComponent(appId)}`;
  if (!validStoreOrigin(storeOrigin)) return null;
  return `rottenapple://install?app=${encodeURIComponent(appId)}&store=${encodeURIComponent(storeOrigin)}`;
}

// parseDeepLink returns {action, app, store} or null. It is strict: unknown parameters, repeated
// parameters, credentials and anything but the two actions are refused.
export function parseDeepLink(link) {
  if (typeof link !== 'string' || link.length > 400 || /[\u0000-\u001f\u007f\s]/.test(link)) return null;
  const m = /^rottenapple:\/\/(install|open|connect|redx-callback|gendragoon-callback)\?(.*)$/.exec(link);
  if (!m) return null;
  const params = new Map();
  for (const kv of m[2].split('&')) {
    const i = kv.indexOf('=');
    if (i < 1) return null;
    let k, v;
    try { k = decodeURIComponent(kv.slice(0, i)); v = decodeURIComponent(kv.slice(i + 1)); } catch { return null; }
    if (params.has(k)) return null;
    params.set(k, v);
  }
  if (m[1] === 'connect' || m[1].endsWith('-callback')) return parseConnect(m[1], params);
  const allowed = m[1] === 'install' ? ['app', 'store'] : ['app'];
  for (const k of params.keys()) if (!allowed.includes(k)) return null;
  const app = params.get('app');
  if (!app || !APP_ID.test(app) || app.length > 120) return null;
  if (m[1] === 'open') return { action: 'open', app, store: '' };
  const store = params.get('store');
  if (!store || !validStoreOrigin(store)) return null;
  return { action: 'install', app, store };
}

function parseConnect(kind, params) {
  const get = (k) => (params.has(k) ? params.get(k) : undefined);
  const out = {};
  let allowed;
  if (kind === 'connect') {
    allowed = ['service', 'request', 'host', 'pin', 'invite'];
    if (!CONNECT_SERVICES.includes(get('service'))) return null;
    out.action = 'connect'; out.service = get('service');
    if (params.has('request')) { if (!REQUEST_ID.test(get('request'))) return null; out.request = get('request'); }
    if (params.has('invite')) {
      if (!INVITE_ID.test(get('invite')) || !params.has('host') || params.has('request')) return null;
      out.invite = get('invite');
    }
  } else {
    allowed = ['code', 'state', 'host', 'pin'];
    out.action = 'callback'; out.service = kind.replace('-callback', '');
    if (!PAIR_CODE.test(get('code') || '') || !STATE.test(get('state') || '')) return null;
    out.code = get('code'); out.state = get('state');
  }
  for (const k of params.keys()) if (!allowed.includes(k)) return null;
  if (params.has('host')) { if (!validStoreOrigin(get('host'))) return null; out.host = get('host'); }
  if (params.has('pin')) { if (!params.has('host') || !PIN.test(get('pin'))) return null; out.pin = get('pin'); }
  return out;
}
