import { validStoreOrigin } from './lib/deeplink.js';

const f = document.getElementById('f'), msg = document.getElementById('msg');
const say = (t, bad) => { msg.textContent = t; msg.classList.remove('hidden'); msg.classList.toggle('error', !!bad); };

chrome.storage.local.get('store').then(({ store }) => { if (store) f.store.value = store; });

f.addEventListener('submit', async (e) => {
  e.preventDefault();
  const store = f.store.value.trim().replace(/\/$/, '');
  if (!validStoreOrigin(store)) return say('Use an https address (http only for a store on this computer), with no path.', true);
  // loopback stores are covered by the manifest; any other store needs the user's explicit grant
  const u = new URL(store);
  if (u.protocol === 'https:') {
    const ok = await chrome.permissions.request({ origins: [store + '/*'] });
    if (!ok) return say('Permission was not granted, so the store cannot be reached.', true);
  }
  await chrome.storage.local.set({ store });
  say('Saved.');
});
