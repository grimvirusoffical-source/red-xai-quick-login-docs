// Window chrome behaviour. The rail buttons never act on the window themselves when an app has claimed
// the window service: they send a signal through the launcher (POST api/window/<kind>) and wait for the
// app's ack. See launcher/window.go.
(function () {
  'use strict';
  var q = new URLSearchParams(location.search);
  var app = q.get('app') || '';
  var $ = function (id) { return document.getElementById(id); };
  var status = $('status');

  // The silhouette: rail with a notched, curved outline that flows into the frame. Drawn in a 100x100
  // stretched viewBox; stroke is non-scaling, so the curves stay crisp at any height.
  (function drawSilhouette() {
    var svg = $('silhouette'), NS = 'http://www.w3.org/2000/svg', p = document.createElementNS(NS, 'path');
    // top-left corner pommel bulge (0..16), straight rail, then a curved notch back into the frame near the bottom
    p.setAttribute('d', 'M0 0 H84 C 100 0, 100 6, 90 9 C 80 13, 98 18, 98 30 V 90 C 98 96, 100 100, 100 100 H0 Z');
    svg.appendChild(p);
  })();

  function api(path, opts) {
    opts = opts || {};
    opts.method = opts.method || 'POST';
    opts.credentials = 'same-origin';
    opts.headers = Object.assign({ 'X-RA-UI': '1', 'Content-Type': 'application/json' }, opts.headers || {});
    return fetch(path, opts).then(function (r) { return r.json().catch(function () { return {}; }); });
  }
  function say(t) { status.textContent = t || ''; }

  // The native shell injects window.RAShell = { close(), minimize(), toggleFullscreen() }. Without a shell
  // (plain browser) the page falls back to what a page is allowed to do.
  function nativeDo(kind) {
    var S = window.RAShell;
    if (kind === 'exit') { if (S && S.close) S.close(); else window.close(); }
    else if (kind === 'minimize') { if (S && S.minimize) S.minimize(); else say('Minimize needs the launcher window.'); }
    else if (kind === 'fullscreen') {
      document.body.classList.toggle('fullscreen');
      if (S && S.toggleFullscreen) S.toggleFullscreen();
      else if (document.fullscreenElement) document.exitFullscreen(); else document.documentElement.requestFullscreen && document.documentElement.requestFullscreen().catch(function () {});
    }
  }

  var pending = null;
  function press(kind) {
    if (kind === 'settings') { $('frame').src = 'settings.html' + (app ? '?app=' + encodeURIComponent(app) : ''); return; }
    if (!app) { nativeDo(kind); return; }   // the launcher's own windows
    say('Asking the app…');
    api('api/window/' + kind + '?app=' + encodeURIComponent(app)).then(function (r) {
      say('');
      if (r.outcome === 'direct') nativeDo(kind);
      else if (r.outcome === 'timeout') { pending = kind; $('force').classList.remove('hidden'); $('force-go').focus(); }
      // acked: the app handled it itself
    }).catch(function () { say('Could not reach the launcher.'); });
  }
  document.querySelectorAll('.rail-btn').forEach(function (b) {
    b.addEventListener('click', function () { press(b.getAttribute('data-kind')); });
  });
  $('force-wait').addEventListener('click', function () { $('force').classList.add('hidden'); pending = null; });
  $('force-go').addEventListener('click', function () {
    var kind = pending; $('force').classList.add('hidden'); pending = null;
    if (kind === 'exit' && app) api('api/window/force?app=' + encodeURIComponent(app)).then(function () { nativeDo('exit'); });
    else nativeDo(kind);
  });
  // keyboard: the Mac habits people rely on (Ctrl on other systems)
  document.addEventListener('keydown', function (e) {
    var mod = e.metaKey || e.ctrlKey;
    if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'w') { e.preventDefault(); press('exit'); }
    else if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'm') { e.preventDefault(); press('minimize'); }
    else if (e.ctrlKey && e.metaKey && e.key.toLowerCase() === 'f') { e.preventDefault(); press('fullscreen'); }
    else if (e.key === 'Escape' && !$('force').classList.contains('hidden')) { $('force-wait').click(); }
  });

  // appearance and the per-app style come from the launcher (theme.js); the title and avatar are ours
  function chromeBits() {
    window.RATheme.apply().then(function (u) {
      if (!u) return;
      if (u.title) { $('title').textContent = u.title; document.title = u.title; }
      var av = $('avatar');
      if (u.profilePicture && u.avatar) { av.src = u.avatar; av.classList.remove('hidden'); } else av.classList.add('hidden');
      if (u.reduceMotion) document.documentElement.setAttribute('data-reduce-motion', '1');
    });
  }
  chromeBits();
  // the app's own content: once launched, the frame shows it (web-runtime apps) or the library
  var PAGES = { 'library.html': 1, 'settings.html': 1, 'connect.html': 1 };
  if (PAGES[q.get('src')]) $('frame').src = q.get('src');
})();
