(function () {
  'use strict';
  var $ = function (id) { return document.getElementById(id); };
  var QS = new URLSearchParams(location.search);
  var docId = QS.get('doc') || 'rotten-apple';
  var storeQ = QS.get('store') || '';
  function api(path, body) {
    var o = { method: body === undefined ? 'GET' : 'POST', credentials: 'same-origin', headers: { 'X-RA-UI': '1', 'Content-Type': 'application/json' } };
    if (body !== undefined) o.body = JSON.stringify(body);
    return fetch(path, o).then(function (r) { return r.json().catch(function () { return {}; }).then(function (j) { if (!r.ok) throw new Error(j.message || j.error || ('HTTP ' + r.status)); return j; }); });
  }
  function say(t, bad) { var b = $('banner'); b.textContent = t || ''; b.classList.toggle('hidden', !t); b.classList.toggle('error', !!bad); }
  function draw(r) {
    var d = r.doc;
    $('title').textContent = d ? d.title : 'Terms and Privacy';
    // The text goes in as text. It is never parsed as HTML.
    $('text').textContent = d ? d.markdown : '';
    $('version').textContent = d ? 'Version ' + d.version : '';
    var nav = $('docs'); nav.textContent = '';
    (r.docs || []).forEach(function (x) {
      var a = document.createElement('a'); a.className = 'btn'; a.textContent = x.title.replace(' Terms of Service and Privacy Notice', '');
      a.href = 'legal.html?doc=' + encodeURIComponent(x.id) + (storeQ ? '&store=' + encodeURIComponent(storeQ) : '');
      if (d && x.id === d.id) a.setAttribute('aria-current', 'page');
      nav.appendChild(a);
    });
    var owes = r.termsRequired && d && d.required;
    $('owed').classList.toggle('hidden', !owes);
    $('accept').onclick = function () {
      $('accept').disabled = true;
      api('api/legal/accept', { doc: d.id, version: d.version }).then(function () { say('Accepted. Thank you.'); $('owed').classList.add('hidden'); }).catch(function (e) { $('accept').disabled = false; say(e.message, true); });
    };
  }
  api('api/legal?doc=' + encodeURIComponent(docId) + (storeQ ? '&store=' + encodeURIComponent(storeQ) : '')).then(draw).catch(function (e) { say(e.message, true); });
})();
