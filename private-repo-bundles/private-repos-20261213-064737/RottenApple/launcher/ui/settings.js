(function () {
  'use strict';
  var app = new URLSearchParams(location.search).get('app') || '';
  var $ = function (id) { return document.getElementById(id); };
  function el(tag, attrs, kids) { var n = document.createElement(tag); Object.keys(attrs || {}).forEach(function (k) { if (k === 'text') n.textContent = attrs[k]; else if (k === 'class') n.className = attrs[k]; else n.setAttribute(k, attrs[k]); }); (kids || []).forEach(function (c) { n.appendChild(typeof c === 'string' ? document.createTextNode(c) : c); }); return n; }
  function api(path, body) {
    var o = { method: body === undefined ? 'GET' : 'POST', credentials: 'same-origin', headers: { 'X-RA-UI': '1', 'Content-Type': 'application/json' } };
    if (body !== undefined) o.body = JSON.stringify(body);
    return fetch(path, o).then(function (r) { return r.json().catch(function () { return {}; }).then(function (j) { if (!r.ok) throw new Error(j.message || j.error || ('HTTP ' + r.status)); return j; }); });
  }
  function say(t, bad) { var b = $('banner'); b.textContent = t || ''; b.classList.toggle('hidden', !t); b.classList.toggle('error', !!bad); }
  var FIXED_GROUPS = [['Appearance', ['launcher.appearance', 'launcher.style']], ['Accessibility', ['launcher.reduceMotion', 'launcher.largeText']],
    ['Privacy and analytics', ['launcher.analytics', 'launcher.crashReports', 'launcher.notifications']], ['Startup and updates', ['launcher.skipSplash', 'launcher.autoUpdate']]];

  function control(s, value) {
    var c;
    if (s.type === 'toggle') { c = el('input', { type: 'checkbox', 'aria-label': s.label }); c.checked = value === 'true'; c.addEventListener('change', function () { save(s.id, c.checked ? 'true' : 'false', c); }); }
    else if (s.type === 'select') { c = el('select', { 'aria-label': s.label }, (s.options || []).map(function (o) { var op = el('option', { value: o, text: o }); if (o === value) op.selected = true; return op; })); c.addEventListener('change', function () { save(s.id, c.value, c); }); }
    else if (s.type === 'slider') { c = el('input', { type: 'range', min: (s.options || [])[0] || '0', max: (s.options || [])[1] || '100', 'aria-label': s.label }); c.value = value; c.addEventListener('change', function () { save(s.id, c.value, c); }); }
    else if (s.type === 'text') { c = el('input', { type: 'text', maxlength: '500', 'aria-label': s.label }); c.value = value; c.addEventListener('change', function () { save(s.id, c.value, c); }); }
    else if (s.type === 'button') { c = el('button', { class: 'btn', text: s.label }); c.addEventListener('click', function () { api('api/settings/button', { app: app, id: s.id }).then(function () { say(s.label + ': sent.'); }).catch(function (e) { say(e.message, true); }); }); }
    return c;
  }
  function save(id, value, c) {
    api('api/settings', { app: app, id: id, value: value }).then(function () { say('Saved.'); if (id === 'launcher.appearance' || id === 'launcher.style') window.RATheme.apply(); parent.postMessage('ra-theme-changed', location.origin); }).catch(function (e) { say(e.message, true); });
  }
  function draw(r) {
    var root = $('list'); root.textContent = '';
    var byId = {}; r.schema.forEach(function (s) { byId[s.id] = s; });
    function row(s) { if (s.type === 'section') return el('div', { class: 'set-section', text: s.label }); return el('div', { class: 'set-row' }, [el('label', { text: s.label }), control(s, r.values[s.id])]); }
    FIXED_GROUPS.forEach(function (g) {
      root.appendChild(el('div', { class: 'set-section', text: g[0] }));
      g[1].forEach(function (id) {
        if (byId[id]) { root.appendChild(row(byId[id])); return; }
        if (id === 'launcher.style') root.appendChild(el('div', { class: 'set-row locked' }, [el('label', { text: 'Style' }), el('span', { class: 'muted small', text: 'Set by the app’s developer' })]));
      });
    });
    var dev = r.schema.filter(function (s) { return s.id.indexOf('launcher.') !== 0; });
    if (dev.length) { root.appendChild(el('div', { class: 'set-section', text: 'This app' })); dev.forEach(function (s) { root.appendChild(row(s)); }); }
    root.appendChild(el('div', { class: 'set-section', text: 'About' }));
    root.appendChild(el('p', { class: 'muted small', text: 'Rotten Apple launcher. Reset install ID and delete analytics data are in Privacy once an analytics server exists.' }));
  }
  if (!app) { $('h').textContent = 'Launcher settings'; say('Pick an app in the library to change its settings.'); return; }
  api('api/settings?app=' + encodeURIComponent(app)).then(function (r) { $('h').textContent = r.name + ' settings'; draw(r); }).catch(function (e) { say(e.message, true); });
})();
