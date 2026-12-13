// Red-XAI splash. SPEC 10.2 / Appendix B. Self-contained: SVG + Web Animations API, no libraries.
//
//   splash.html?ms=3200      total length (default 3200; the launcher passes 1400 for a repeat launch)
//   splash.html?reduced=1    Reduce Motion: a still frame fading in over 600 ms (and nothing moves)
//
// Timeline at 3200 ms (scaled linearly for other lengths):
//   0-350   two scythes streak in from opposite corners (speed lines)
//   350-750 blades cross: one impact flash, shockwave, ember sparks; the X locks in
//   750-1100 the X shrinks into its slot in the wordmark; R falls from above and bounces
//   1100-2000 e, d, -, (X pulses), A, I drop in at ~120 ms steps with a settle bounce
//   2000-2700 the wordmark holds with a slow red glow
//   2700-3200 fade out
// When finished: body[data-state="done"], a "ra-splash-done" event, and a POST to api/splash/done if present.
(function () {
  'use strict';
  var q = new URLSearchParams(location.search);
  var reduced = q.get('reduced') === '1' || (window.matchMedia && matchMedia('(prefers-reduced-motion: reduce)').matches && q.get('reduced') !== '0');
  var total = Math.max(400, Math.min(5000, parseInt(q.get('ms') || '3200', 10) || 3200));
  var S = total / 3200;                       // time scale
  var NS = 'http://www.w3.org/2000/svg';
  var $ = function (id) { return document.getElementById(id); };
  var body = document.body;

  // Wordmark layout: R e d - X A I across 960 units, baseline 372.
  var GLYPHS = ['R', 'e', 'd', '-', 'X', 'A', 'I'];
  var WIDTH = { R: 112, e: 88, d: 96, '-': 56, X: 196, A: 112, I: 52 };
  var GAP = 8, BASE = 372, SIZE = 150;
  var sum = GLYPHS.reduce(function (a, g) { return a + WIDTH[g] + GAP; }, -GAP);
  var x = (960 - sum) / 2, slots = [];
  var wm = $('wordmark');
  GLYPHS.forEach(function (g, i) {
    var cx = x + WIDTH[g] / 2;
    slots.push({ g: g, cx: cx });
    if (g !== 'X') {
      var t = document.createElementNS(NS, 'text');
      t.setAttribute('x', String(cx)); t.setAttribute('y', String(BASE));
      t.setAttribute('class', 'letter' + (g === 'R' ? ' red' : ''));
      t.setAttribute('id', 'L' + i);
      t.textContent = g;
      wm.appendChild(t);
    }
    x += WIDTH[g] + GAP;
  });
  var xSlot = slots[4];
  // The big X is a 300-unit box centred on (480,270); it shrinks to 150 units and moves to the slot.
  var xSize = 168, xDX = xSlot.cx - 480, xDY = (BASE - xSize / 2 + 6) - 270;
  var xFinal = 'translate(' + xDX + 'px,' + xDY + 'px) scale(' + (xSize / 300) + ')';

  function done() {
    body.setAttribute('data-state', 'done');
    try { document.dispatchEvent(new Event('ra-splash-done')); } catch (e) {}
    var next = q.get('next');
    var go = function () { if (next === 'library.html' || next === 'chrome.html') location.replace(next); };
    try { fetch('api/splash/done', { method: 'POST', headers: { 'X-RA-UI': '1' }, credentials: 'same-origin' }).then(go, go); } catch (e) { go(); }
  }

  function still() {
    // Reduced motion: final composition, static.
    body.setAttribute('data-state', 'reduced');
    document.documentElement.style.setProperty('--reduced-ms', '600ms');
    wm.querySelectorAll('.letter').forEach(function (el) { el.style.opacity = '1'; });
    var bx = $('bigX'); bx.setAttribute('opacity', '1');
    var m = $('bigXmove'); m.style.transformOrigin = '480px 270px'; m.style.transform = xFinal;
    setTimeout(done, 600);
  }

  // A developer's own still image (Mega license; the launcher only offers it after checking the file). Nothing moves.
  var custom = q.get('custom');
  if (custom && !reduced) {
    var img = document.createElement('img');
    img.className = 'custom-splash'; img.alt = ''; img.src = 'splash-asset/' + encodeURIComponent(custom);
    $('art').style.display = 'none';
    $('stage').appendChild(img);
    body.setAttribute('data-state', 'playing');
    img.addEventListener('error', function () { done(); });
    setTimeout(done, total);
    return;
  }
  if (reduced || !Element.prototype.animate) { still(); return; }

  body.setAttribute('data-state', 'playing');
  var ms = function (t) { return t * S; };
  var opts = function (start, dur, extra) { var o = { delay: ms(start), duration: Math.max(1, ms(dur)), fill: 'both', easing: 'ease-out' }; if (extra) for (var k in extra) o[k] = extra[k]; return o; };

  // speed lines (static elements revealed during the streak)
  var speed = $('speed');
  for (var i = 0; i < 14; i++) {
    var l = document.createElementNS(NS, 'line');
    var a = (i % 2 ? 1 : -1), y0 = 40 + i * 36;
    l.setAttribute('x1', a > 0 ? '0' : '960'); l.setAttribute('y1', String(y0));
    l.setAttribute('x2', a > 0 ? '420' : '540'); l.setAttribute('y2', String(y0 + a * 160));
    l.setAttribute('stroke', i % 3 ? '#8b3dff' : '#ff3b4e'); l.setAttribute('stroke-width', '2'); l.setAttribute('stroke-opacity', '.45');
    speed.appendChild(l);
  }
  speed.animate([{ opacity: 0 }, { opacity: 1, offset: .5 }, { opacity: 0 }], opts(0, 450));

  // scythes sweep in from opposite corners and cross
  $('scytheA').animate([
    { opacity: 0, transform: 'translate(-520px, 380px) rotate(-35deg) scale(1.15)' },
    { opacity: 1, transform: 'translate(-60px, 40px) rotate(-6deg) scale(1.04)', offset: .75 },
    { opacity: 1, transform: 'translate(0,0) rotate(0) scale(1)' }], opts(0, 400, { easing: 'cubic-bezier(.2,.8,.3,1)' }));
  $('scytheB').animate([
    { opacity: 0, transform: 'translate(520px, 380px) rotate(35deg) scale(1.15)' },
    { opacity: 1, transform: 'translate(60px, 40px) rotate(6deg) scale(1.04)', offset: .75 },
    { opacity: 1, transform: 'translate(0,0) rotate(0) scale(1)' }], opts(0, 400, { easing: 'cubic-bezier(.2,.8,.3,1)' }));

  // impact (a single flash: well under 3 per second)
  $('flash').animate([{ opacity: 0, transform: 'scale(.3)' }, { opacity: .9, transform: 'scale(.8)', offset: .25 }, { opacity: 0, transform: 'scale(1.3)' }], opts(380, 380));
  var f = $('flash'); f.style.transformOrigin = '480px 270px'; f.style.transformBox = 'view-box';
  var shock = $('shock'); shock.style.transformOrigin = '480px 270px';
  shock.animate([{ opacity: .9, transform: 'scale(1)', strokeWidth: 6 }, { opacity: 0, transform: 'scale(11)', strokeWidth: 1 }], opts(380, 520, { easing: 'ease-out' }));
  var embers = $('embers');
  for (var e = 0; e < 18; e++) {
    var c = document.createElementNS(NS, 'circle'), ang = (e / 18) * Math.PI * 2 + (e % 3) * .2, dist = 140 + (e * 37 % 120);
    c.setAttribute('cx', '480'); c.setAttribute('cy', '270'); c.setAttribute('r', String(2 + e % 3));
    c.setAttribute('fill', e % 2 ? '#ff7a4e' : '#ffd0a0'); c.setAttribute('opacity', '0');
    embers.appendChild(c);
    c.animate([{ opacity: 1, transform: 'translate(0,0)' }, { opacity: 0, transform: 'translate(' + Math.cos(ang) * dist + 'px,' + (Math.sin(ang) * dist + 40) + 'px)' }], opts(390, 700));
  }

  // the X locks in, then the pair of scythes is replaced by the big X glyph which shrinks into its slot
  var big = $('bigX'), move = $('bigXmove');
  move.style.transformOrigin = '480px 270px';
  $('scytheA').animate([{ opacity: 1 }, { opacity: 1, offset: .99 }, { opacity: 0 }], opts(0, 760));
  $('scytheB').animate([{ opacity: 1 }, { opacity: 1, offset: .99 }, { opacity: 0 }], opts(0, 760));
  big.animate([{ opacity: 0 }, { opacity: 1 }], opts(750, 10));
  // settle to the left: shrink and move the X into its place in the wordmark
  move.animate([{ transform: 'translate(0,0) scale(1)' }, { transform: xFinal }], opts(750, 350, { easing: 'cubic-bezier(.5,0,.2,1)' }));

  // letters fall: R first (heavier), then e d - A I at ~120 ms steps; each overshoots and settles
  function drop(el, at, big) {
    el.animate([
      { opacity: 0, transform: 'translateY(-' + (big ? 460 : 380) + 'px)' },
      { opacity: 1, transform: 'translateY(0)', offset: .55 },
      { opacity: 1, transform: 'translateY(' + (big ? -26 : -14) + 'px)', offset: .75 },
      { opacity: 1, transform: 'translateY(0)', offset: .9 },
      { opacity: 1, transform: 'translateY(0)' }], opts(at, big ? 360 : 300, { easing: 'cubic-bezier(.55,0,.9,.4)' }));
  }
  var order = [0, 1, 2, 3, 5, 6], at = [750, 1100, 1220, 1340, 1580, 1700];
  order.forEach(function (idx, k) { var el = $('L' + idx); if (el) drop(el, at[k], idx === 0); });
  // the X glyph "lands" with the others
  big.animate([{ transform: 'translateY(0)' }, { transform: 'translateY(-10px)', offset: .5 }, { transform: 'translateY(0)' }], opts(1460, 220));

  // hold with a slow red glow, then fade
  wm.animate([{ filter: 'drop-shadow(0 0 0 rgba(215,38,61,0))' }, { filter: 'drop-shadow(0 0 18px rgba(215,38,61,.8))' }, { filter: 'drop-shadow(0 0 4px rgba(215,38,61,.3))' }], opts(2000, 700, { easing: 'ease-in-out' }));
  $('art').animate([{ opacity: 1 }, { opacity: 0 }], opts(2700, 500, { easing: 'ease-in' }));
  setTimeout(done, total);
})();
