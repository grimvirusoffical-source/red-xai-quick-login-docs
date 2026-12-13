import { searchListings, listingsHtml } from './lib/store.js';
import { validStoreOrigin } from './lib/deeplink.js';

const $ = (id) => document.getElementById(id);
const say = (t, bad) => { const m = $('msg'); m.textContent = t || ''; m.classList.toggle('hidden', !t); m.classList.toggle('error', !!bad); };

async function load(q = '') {
  const { store } = await chrome.storage.local.get('store');
  if (!store || !validStoreOrigin(store)) {
    $('search').classList.add('hidden');
    say('Choose a store first: open Store settings.');
    return;
  }
  $('search').classList.remove('hidden');
  $('terms').href = store + '/#/terms'; $('terms').classList.remove('hidden');
  say('');
  $('results').textContent = 'Loading…';
  try {
    $('results').innerHTML = listingsHtml(await searchListings(fetch.bind(globalThis), store, q), store);
  } catch (e) {
    $('results').textContent = '';
    say(e.message, true);
  }
}
$('search').addEventListener('submit', (e) => { e.preventDefault(); load(e.target.q.value.trim()); });
load();
