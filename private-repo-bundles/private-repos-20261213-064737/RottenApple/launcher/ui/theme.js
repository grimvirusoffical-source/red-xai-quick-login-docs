// Applies the user's appearance (dark by default; system and light are options) and the app's style to
// the current page. Loaded by every launcher page; pages call RATheme.apply() again after a change.
window.RATheme = (function () {
  'use strict';
  var app = new URLSearchParams(location.search).get('app') || '';
  function apply() {
    return fetch('api/ui' + (app ? '?app=' + encodeURIComponent(app) : ''), { credentials: 'same-origin', headers: { 'X-RA-UI': '1' } })
      .then(function (r) { return r.json(); }).then(function (u) {
        var t = u.appearance === 'system' ? (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark') : (u.appearance || 'dark');
        document.documentElement.setAttribute('data-theme', t);
        if (u.style) document.documentElement.setAttribute('data-style', u.style);
        document.documentElement.toggleAttribute('data-large-text', !!u.largeText);
        document.documentElement.toggleAttribute('data-reduce-motion', !!u.reduceMotion);
        return u;
      }).catch(function () {});
  }
  apply();
  window.addEventListener('message', function (e) { if (e.origin === location.origin && e.data === 'ra-theme-changed') { apply(); var f = document.getElementById('frame'); if (f && f.contentWindow) f.contentWindow.postMessage('ra-theme-changed', location.origin); } });
  return { apply: apply };
})();
