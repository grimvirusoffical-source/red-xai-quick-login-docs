(function () {
  'use strict';
  var $ = function (id) { return document.getElementById(id); };
  function el(tag, attrs, kids) {
    var n = document.createElement(tag);
    Object.keys(attrs || {}).forEach(function (k) { if (k === 'text') n.textContent = attrs[k]; else if (k === 'class') n.className = attrs[k]; else n.setAttribute(k, attrs[k]); });
    (kids || []).forEach(function (c) { n.appendChild(typeof c === 'string' ? document.createTextNode(c) : c); });
    return n;
  }
  function api(path, body, method) {
    var o = { method: method || (body === undefined ? 'GET' : 'POST'), credentials: 'same-origin', headers: { 'X-RA-UI': '1', 'Content-Type': 'application/json' } };
    if (body !== undefined) o.body = JSON.stringify(body);
    return fetch(path, o).then(function (r) { return r.json().catch(function () { return {}; }).then(function (j) { if (!r.ok) { var e = new Error(j.message || j.error || ('HTTP ' + r.status)); e.code = j.error || ''; e.reason = j.reason || ''; throw e; } return j; }); });
  }
  function say(t, bad) { var b = $('banner'); b.textContent = t || ''; b.classList.toggle('hidden', !t); b.classList.toggle('error', !!bad); }
  function fail(e) { say(e && e.message ? e.message : String(e), true); }
  function money(c) { return c ? '$' + (c / 100).toFixed(2) : 'Free'; }

  var storeState = { store: '', signedIn: false, step: '' };
  function drawStore() {
    $('signin').classList.toggle('hidden', storeState.signedIn || storeState.step === 'totp');
    $('totp').classList.toggle('hidden', storeState.step !== 'totp');
    $('signout').classList.toggle('hidden', !storeState.signedIn);
    $('terms-banner').classList.toggle('hidden', !(storeState.signedIn && storeState.termsRequired));
    $('terms-link').href = 'legal.html' + (storeState.store ? '?store=' + encodeURIComponent(storeState.store) : '');
    $('store-state').textContent = storeState.signedIn ? 'Signed in to ' + storeState.store + '.' : (storeState.step === 'totp' ? 'Enter the code from your authenticator.' : 'Sign in to buy, install and update.');
  }
  function loadSession() { return api('api/session').then(function (s) { storeState = s; if (s.store) document.querySelector('#signin [name=store]').value = s.store; drawStore(); }); }

  $('signin').addEventListener('submit', function (e) {
    e.preventDefault(); var f = e.target;
    api('api/signin', { store: f.store.value, email: f.email.value, password: f.password.value }).then(function (r) { f.password.value = ''; storeState = r; drawStore(); loadLegal(); say(r.signedIn ? (r.termsRequired ? 'Signed in. Please accept the Terms.' : 'Signed in.') : ''); }).catch(fail);
  });
  $('totp').addEventListener('submit', function (e) {
    e.preventDefault(); var f = e.target;
    api('api/signin/totp', { code: f.code.value }).then(function (r) { f.code.value = ''; storeState = r; drawStore(); say('Signed in.'); }).catch(fail);
  });
  $('signout').addEventListener('click', function () { api('api/signout', {}).then(function (r) { storeState = r; drawStore(); }).catch(fail); });

  // install sheet
  $('install').addEventListener('submit', function (e) {
    e.preventDefault(); say('');
    api('api/install/prepare', { link: e.target.link.value.trim() }).then(showSheet).catch(fail);
  });
  var LEGAL = [];
  function loadLegal() { return api('api/legal' + (storeState.store ? '?store=' + encodeURIComponent(storeState.store) : '')).then(function (r) { LEGAL = r.docs || []; }).catch(function () { LEGAL = []; }); }
  function showSheet(s) {
    var box = $('sheet'); box.textContent = ''; box.classList.remove('hidden');
    var dl = el('dl', {}, [el('dt', { text: 'App' }), el('dd', { text: s.name + (s.installed ? ' (installed: ' + s.installed + ')' : '') }),
      el('dt', { text: 'Version' }), el('dd', { text: s.version }), el('dt', { text: 'Price' }), el('dd', { text: s.owned ? 'Already yours' : money(s.payCents) }),
      el('dt', { text: 'From' }), el('dd', {}, [s.store, s.knownStore ? el('span', { class: 'tag', text: 'store you added' }) : el('span', { class: 'tag warn', text: 'new store' })])]);
    box.appendChild(el('h3', { id: 'sheet-h', text: 'Install ' + s.name + '?' }));
    box.appendChild(dl);
    // An app that has its own Terms (RedX, Gendragoon) shows them here, before anything is installed.
    var own = s.terms || LEGAL.filter(function (d) { return d.appId && d.appId === s.appId; })[0];
    if (own) {
      var a = el('a', { href: 'legal.html?doc=' + encodeURIComponent(own.id) + '&store=' + encodeURIComponent(s.store), text: own.title.replace(' and Privacy Notice', ''), target: '_blank', rel: 'noopener' });
      box.appendChild(el('p', { class: 'small', 'data-testid': 'sheet-terms' }, ['By installing and using it you accept its terms: ', a, '.']));
    }
    // What the app needs besides itself (from the store's requirements), and what this computer has.
    if (s.needs && s.needs.lines && s.needs.lines.length) {
      var ul = el('ul', { class: 'small', 'data-testid': 'sheet-needs' });
      s.needs.lines.forEach(function (t) { ul.appendChild(el('li', { text: t })); });
      box.appendChild(el('p', { class: 'small', text: 'Needs:' })); box.appendChild(ul);
      if (s.needs.redx && s.needs.mode !== 'app') {
        var r = s.redx || {};
        box.appendChild(el('p', { class: 'small' + (r.running && !r.tooOld ? '' : ' warn') }, [r.running ? (r.tooOld ? 'RedX ' + (r.version || '') + ' was found but is too old; update it before launching.' : 'RedX ' + (r.version || '') + ' is running on this computer.') : 'RedX was not found on this computer. After installing, connect it from Connections; the app offers this when it starts.']));
      }
    } else if (s.needsKnown === false) {
      box.appendChild(el('p', { class: 'small muted', text: 'The store did not say whether this app needs other apps.' }));
    }
    var method = null;
    if (s.needsPayment) {
      box.appendChild(el('p', { class: 'small' }, [el('span', { class: 'demo', text: 'DEMO STORE: fake money only. ' }), 'The real card form comes from the payment provider and is not connected.']));
      method = el('select', { 'aria-label': 'Test payment method' }, [el('option', { value: 'tok_ok', text: 'Test card: approves' }), el('option', { value: 'tok_declined', text: 'Test card: declines' })]);
      box.appendChild(method);
    }
    var row = el('div', { class: 'row' });
    var go = el('button', { class: 'btn primary', text: s.needsPayment ? 'Pay ' + money(s.payCents) + ' and install' : 'Install' });
    var no = el('button', { class: 'btn', text: 'Cancel' });
    go.addEventListener('click', function () {
      go.disabled = true; say('Downloading and checking the signature…');
      api('api/install/confirm', { id: s.id, method: method ? method.value : '' }).then(function (r) { say('Installed ' + r.name + ' ' + r.version + '.'); box.classList.add('hidden'); loadApps(); if (RESUME) location.href = 'connect.html?resume=' + encodeURIComponent(RESUME); }).catch(function (e) { go.disabled = false; fail(e); });
    });
    no.addEventListener('click', function () { box.classList.add('hidden'); api('api/install/cancel', { id: s.id }).catch(function () {}); });
    row.appendChild(go); row.appendChild(no); box.appendChild(row); go.focus();
  }

  function loadApps() {
    return api('api/apps').then(function (r) {
      var ul = $('apps'); ul.textContent = ''; $('empty').classList.toggle('hidden', r.apps.length > 0);
      r.apps.forEach(function (a) {
        var meta = a.version + ' · build ' + a.build + ' · ' + a.appId;
        var actions = el('div', { class: 'actions' });
        function btn(label, cls, fn) { var b = el('button', { class: 'btn ' + (cls || ''), text: label }); b.addEventListener('click', fn); actions.appendChild(b); return b; }
        btn(a.running ? 'Running' : 'Launch', 'primary', function () { launch(a); }).disabled = a.running;
        btn('Settings', '', function () { parent.postMessage({ type: 'open-settings', app: a.appId }, location.origin); location.href = 'settings.html?app=' + encodeURIComponent(a.appId); });
        btn('Check for update', '', function () { api('api/update/check', { app: a.appId }).then(function (u) { say(u.newer ? 'Version ' + u.available + ' is available.' : a.name + ' is up to date' + (u.stale ? ' (as of the last time the store answered).' : '.')); if (u.newer && confirm('Update ' + a.name + ' to ' + u.available + '?')) api('api/update', { app: a.appId }).then(function (r2) { say('Updated to ' + r2.version + '.'); loadApps(); }).catch(fail); }).catch(fail); });
        if (a.previous) btn('Go back to ' + a.previous.version, '', function () { if (confirm('Go back to version ' + a.previous.version + '?')) api('api/rollback', { app: a.appId }).then(function () { loadApps(); }).catch(fail); });
        btn('Uninstall', 'danger', function () {
          var keep = confirm('Uninstall ' + a.name + '?\n\nPress OK to uninstall and keep its saved data, or Cancel to stop.');
          if (keep) api('api/uninstall', { app: a.appId, keepData: true }).then(loadApps).catch(fail);
        });
        var info = el('div', {}, [el('div', { class: 'name', text: a.name }), el('div', { class: 'meta', text: meta })]);
        ul.appendChild(el('li', {}, [info, actions]));
      });
    }).catch(fail);
  }
  function launch(a) {
    say('');
    api('api/launch', { app: a.appId }).then(function (r) {
      if (r.plan.kind === 'none') return api('api/launch/go', { run: r.run }).then(function () { say(a.name + ' is starting.'); loadApps(); });
      var u = 'splash.html?ms=' + r.plan.durationMs + (r.plan.kind === 'reduced' ? '&reduced=1' : '') + (r.plan.kind === 'custom' ? '&custom=' + encodeURIComponent(a.appId) : '') + '&next=library.html';
      location.href = u;
    }).catch(function (e) {
      if (e.code !== 'redx_needed') return fail(e);
      // The app keeps its data in RedX and has no link yet (or RedX is down or too old): offer to fix it.
      var b = $('banner'); b.textContent = ''; b.classList.remove('hidden'); b.classList.add('error');
      b.appendChild(document.createTextNode(e.message + ' '));
      if (e.reason === 'no_link') b.appendChild(el('a', { href: 'connect.html?app=' + encodeURIComponent(a.appId), 'data-testid': 'connect-redx', text: 'Connect RedX for ' + a.name }));
    });
  }
  // for the native shells: a rottenapple:// link arrived (the shell evaluates RAOpenLink("...")); this only fills in the form and looks it up
  window.RAOpenLink = function (link) {
    if (typeof link !== 'string' || link.length > 400) return;
    var f = $('install'); f.link.value = link; f.dispatchEvent(new Event('submit', { cancelable: true }));
  };
  // coming from the Connections page: look up the missing service's install link, and resume the request afterwards
  var QS = new URLSearchParams(location.search), RESUME = QS.get('resume') || '';
  loadSession().then(loadLegal).then(loadApps).then(function () { if (QS.get('install')) window.RAOpenLink(QS.get('install')); }).catch(fail);
})();
