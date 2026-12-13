// Store access and listing presentation for the extension. Pure functions: the browser glue is in popup.js.
// Everything that comes from the store is untrusted text: it is length-limited here and escaped when drawn.
import { APP_ID, validStoreOrigin, buildDeepLink } from './deeplink.js';

export const MAX_LISTINGS = 30;

// normalizeListing keeps only what the popup shows and drops anything malformed.
export function normalizeListing(x) {
  if (!x || typeof x !== 'object') return null;
  const appId = typeof x.appId === 'string' ? x.appId : '';
  if (!APP_ID.test(appId) || appId.length > 120) return null;
  const s = (v, n) => (typeof v === 'string' ? v.slice(0, n) : '');
  const price = Number.isSafeInteger(x.priceCents) && x.priceCents >= 0 ? x.priceCents : null;
  if (price === null) return null;
  return {
    id: Number.isSafeInteger(x.id) && x.id > 0 ? x.id : 0,
    appId, name: s(x.name, 80) || appId, tagline: s(x.tagline, 160), version: s(x.version, 24),
    ageRating: ['everyone', '13+', '18+'].includes(x.ageRating) ? x.ageRating : '', priceCents: price,
    corePlayers: x.corePlayers === true,
  };
}

export function money(cents) { return cents === 0 ? 'Free' : '$' + (cents / 100).toFixed(2); }

// searchListings asks the store. fetchFn is injected so the tests need no network.
export async function searchListings(fetchFn, store, q = '') {
  if (!validStoreOrigin(store)) throw new Error('That is not a valid store address (https, or http on this computer).');
  const u = new URL('/v1/catalog/apps', store);
  if (q) u.searchParams.set('q', String(q).slice(0, 80));
  u.searchParams.set('limit', String(MAX_LISTINGS));
  let res;
  try { res = await fetchFn(u.toString(), { credentials: 'omit', redirect: 'error', headers: { Accept: 'application/json' } }); }
  catch { throw new Error('Could not reach the store.'); }
  if (!res.ok) throw new Error(`The store answered ${res.status}.`);
  let body;
  try { body = await res.json(); } catch { throw new Error('The store sent something that is not a listing.'); }
  if (!Array.isArray(body)) throw new Error('The store sent something that is not a listing.');
  return body.slice(0, 200).map(normalizeListing).filter(Boolean).slice(0, MAX_LISTINGS);
}

const ESC = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
export const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ESC[c]);

// listingsHtml draws the result list. The install control is a plain link to a rottenapple:// URL: the
// browser asks permission to open the launcher, and the launcher then shows its own confirmation.
export function listingsHtml(listings, store) {
  if (!listings.length) return '<p class="muted" data-testid="empty">Nothing matches.</p>';
  return '<ul class="list">' + listings.map((l) => {
    const link = buildDeepLink('install', l.appId, store);
    const page = l.id ? `${store}/#/app/${l.id}` : '';
    return `<li data-testid="listing"><div class="top"><strong>${esc(l.name)}</strong><span class="price">${esc(money(l.priceCents))}</span></div>`
      + `<div class="muted">${esc(l.tagline)}</div>`
      + `<div class="meta small muted">${esc(l.version ? 'v' + l.version : '')}${l.ageRating ? ' · ' + esc(l.ageRating) : ''}${l.corePlayers ? ' · Core Players' : ''}</div>`
      + `<div class="row">${link ? `<a class="btn primary" data-testid="install" href="${esc(link)}">Install in launcher</a>` : '<span class="muted small">Cannot be installed from here</span>'}`
      + `${page ? `<a class="btn" target="_blank" rel="noopener noreferrer" href="${esc(page)}">Store page</a>` : ''}</div></li>`;
  }).join('') + '</ul>';
}
