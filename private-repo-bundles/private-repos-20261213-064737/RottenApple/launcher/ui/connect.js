(function () {
  'use strict';
  var $ = function (id) { return document.getElementById(id); };
  function el(tag, attrs, kids) {
    var n = document.createElement(tag);
    Object.keys(attrs || {}).forEach(function (k) { if (k === 'text') n.textContent = attrs[k]; else if (k === 'class') n.className = attrs[k]; else n.setAttribute(k, attrs[k]); });
    (kids || []).forEach(function (c) { n.appendChild(typeof c === 'string' ? document.createTextNode(c) : c); });
    return n;
  }
  function api(path, body) {
    var o = { method: body === undefined ? 'GET' : 'POST', credentials: 'same-origin', headers: { 'X-RA-UI': '1', 'Content-Type': 'application/json' } };
    if (body !== undefined) o.body = JSON.stringify(body);
    return fetch(path, o).then(function (r) { return r.json().catch(function () { return {}; }).then(function (j) { if (!r.ok) throw new Error(j.message || j.error || ('HTTP ' + r.status)); return j; }); });
  }
  function say(t, bad) { var b = $('banner'); b.textContent = t || ''; b.classList.toggle('hidden', !t); b.classList.toggle('error', !!bad); }
  function fail(e) { say(e && e.message ? e.message : String(e), true); }
  var SERVICES = {};

  function load() {
    return api('api/connect').then(function (r) {
      var ul = $('services'); ul.textContent = '';
      r.services.forEach(function (s) {
        SERVICES[s.id] = s;
        var state = s.connection ? 'Connected to workspace "' + s.connection.workspace + '" (key ' + s.connection.keyId + ', ' + s.connection.scope + ')' : (s.installed ? 'Installed, not connected' : 'Not installed');
        var info = el('div', {}, [el('div', { class: 'name', text: s.display + (s.required ? ' (required)' : ' (optional)') }), el('div', { class: 'meta', text: (s.role === 'database' ? 'Database' : 'File storage') + ' · ' + state })]);
        var actions = el('div', { class: 'actions' });
        if (s.connection) {
          var d = el('button', { class: 'btn danger', text: 'Disconnect' });
          d.addEventListener('click', function () { if (confirm('Forget the ' + s.display + ' connection on this computer?')) api('api/connect/disconnect', { service: s.id }).then(function (m) { say(m.message); load(); }).catch(fail); });
          actions.appendChild(d);
        } else {
          var c = el('button', { class: 'btn primary', text: 'Connect ' + s.display });
          c.addEventListener('click', function () { api('api/connect/begin', { service: s.id }).then(show).catch(fail); });
          actions.appendChild(c);
        }
        ul.appendChild(el('li', {}, [info, actions]));
      });
      var open = r.pending && r.pending[0];
      if (open && $('request').classList.contains('hidden')) show(open);
    }).catch(fail);
  }

  var ID = '';
  function show(req) {
    ID = req.id;
    var s = SERVICES[req.service] || { display: req.service, consent: '' };
    var box = $('request'); box.textContent = ''; box.classList.remove('hidden');
    box.appendChild(el('h3', { id: 'req-h', text: 'Connect ' + s.display + '?' }));
    box.appendChild(el('p', { text: s.consent }));
    if (req.app) box.appendChild(el('p', { 'data-testid': 'req-app' }, ['For the app ', el('span', { class: 'mono', text: req.app }), ': its own workspace ', el('span', { class: 'mono', text: req.workspace || '' }), ' with ' + (req.appScope === 'write' ? 'read and write' : 'read-only') + ' access. The app never sees the key; the launcher keeps it.']));
    if (req.host) box.appendChild(el('p', { class: 'small' }, ['Host: ', el('span', { class: 'mono', text: req.host })]));
    if (req.confirmation) box.appendChild(el('p', { text: 'Check that ' + s.display + ' shows this number: ' + req.confirmation, class: 'banner' }));
    var status = { created: 'Waiting for your OK.', awaiting_dependency: 'Waiting for RedX to be connected first.', awaiting_install: s.display + ' is not installed.', opened: 'Waiting for ' + s.display + '. Approve it there.', awaiting_approval: 'Approve Rotten Apple in ' + s.display + '.', connected: 'Connected.', failed: 'Failed: ' + (req.error || ''), cancelled: 'Cancelled.', expired: 'This request timed out. Start it again.', superseded: 'Replaced by a newer request.' }[req.status] || req.status;
    box.appendChild(el('p', { class: 'muted', text: status, role: 'status' }));
    var row = el('div', { class: 'row' });
    function btn(label, cls, fn) { var b = el('button', { class: 'btn ' + (cls || ''), text: label }); b.addEventListener('click', fn); row.appendChild(b); return b; }
    var live = ['created', 'awaiting_dependency', 'awaiting_install', 'opened', 'awaiting_approval'].indexOf(req.status) >= 0;
    if (live && !req.consented) {
      btn('Yes, connect', 'primary', function () { api('api/connect/consent', { id: ID, yes: true }).then(function () { return api('api/connect/continue', { id: ID }); }).then(next).catch(fail); });
      btn('No', '', function () { api('api/connect/consent', { id: ID, yes: false }).then(function () { box.classList.add('hidden'); load(); }).catch(fail); });
    } else if (live) {
      btn('Continue', 'primary', function () { api('api/connect/continue', { id: ID }).then(next).catch(fail); });
      btn('I have a code', '', function () { codeForm(box); });
      btn('Cancel', '', function () { api('api/connect/cancel', { id: ID }).then(function () { box.classList.add('hidden'); load(); }).catch(fail); });
    } else {
      btn('Close', '', function () { box.classList.add('hidden'); load(); });
    }
    box.appendChild(row);
  }
  function next(n) {
    say(n.message || '');
    show(n.request);
    var box = $('request');
    (n.install || []).forEach(function (o) {
      var row = el('div', { class: 'row' });
      if (o.kind === 'store') {
        var b = el('button', { class: 'btn primary', text: o.label });
        // the launcher's own install sheet (name, price, source) is shown on the Library page; coming back resumes this request
        b.addEventListener('click', function () { location.href = 'library.html?install=' + encodeURIComponent(o.link) + '&resume=' + encodeURIComponent(ID); });
        row.appendChild(b);
      } else {
        row.appendChild(el('span', { class: 'small muted', text: o.label + ': ' }));
        row.appendChild(el('a', { href: o.url, target: '_blank', rel: 'noopener noreferrer', text: o.url }));
      }
      box.appendChild(row);
    });
    load();
  }
  function codeForm(box) {
    var f = el('form', { class: 'row' }, [el('input', { name: 'text', required: 'required', placeholder: 'code, or "address code"', 'aria-label': 'Pairing code' }), el('button', { class: 'btn primary', text: 'Finish' })]);
    f.addEventListener('submit', function (e) { e.preventDefault(); api('api/connect/paste', { id: ID, text: f.text.value }).then(function (c) { say('Connected to workspace "' + c.workspace + '".'); $('request').classList.add('hidden'); load(); }).catch(fail); });
    box.appendChild(f);
  }
  // the native shell hands over rottenapple://connect and callback links here
  window.RAConnectLink = function (link) {
    if (typeof link !== 'string' || link.length > 400) return;
    api('api/connect/link', { link: link }).then(function (r) { if (r.connection) { say('Connected.'); $('request').classList.add('hidden'); load(); } else if (r.request) { load().then(function () { show(r.request); }); } }).catch(fail);
  };
  var q = new URLSearchParams(location.search);
  var resume = q.get('resume'), forApp = q.get('app');
  load().then(function () {
    if (resume) api('api/connect/continue', { id: resume }).then(next).catch(fail);
    // from the Library: "Connect RedX for <app>" starts the per-app request (its own workspace and key)
    else if (forApp) api('api/connect/app', { app: forApp }).then(function (req) { load().then(function () { show(req); }); }).catch(fail);
  });
})();
