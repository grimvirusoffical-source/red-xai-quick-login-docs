import { $, api } from './common.js';
const doc = $('legal').dataset.doc;
api('/v1/tos?app=accounts').then((t) => {
  $('legal').textContent = doc === 'privacy' ? t.privacyText : t.title + '\nVersion ' + t.version + '\n\n' + t.text;
}).catch((e) => { $('legal').textContent = e.message; });
