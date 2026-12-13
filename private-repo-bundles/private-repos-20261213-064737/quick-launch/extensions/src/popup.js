// QuickLaunch browser extension (Chrome, Edge, Opera, Firefox; Manifest V3).
// Two ways to work:
//  - "This computer": talks to QuickLaunch on 127.0.0.1 with a token from a 6-digit pairing code.
//    Upload, status, test hours, review paths and RedX connect. Secrets stay in QuickLaunch.
//  - "Store key": talks straight to the Rotten Apple store with an API key kept in storage.session
//    (gone when the browser closes). Read-only status; uploads need QuickLaunch (registered device).
"use strict";
(function () {
  var ext = globalThis.browser || globalThis.chrome;
  var DEFAULT_URL = "http://127.0.0.1:47821";
  var main = document.getElementById("main");
  var st = { mode: "local", url: DEFAULT_URL, token: "", storeUrl: "", theme: "dark" };
  if (location.search.indexOf("tab=1") >= 0) document.body.classList.add("tab");

  // ---- small helpers (no innerHTML: everything from the network goes in as text) ----
  function el(tag, attrs) {
    var n = document.createElement(tag);
    for (var k in attrs || {}) {
      if (k === "text") n.textContent = attrs[k];
      else if (k === "onclick") n.addEventListener("click", attrs[k]);
      else n.setAttribute(k, attrs[k]);
    }
    for (var i = 2; i < arguments.length; i++) {
      var c = arguments[i];
      if (c == null) continue;
      (Array.isArray(c) ? c : [c]).forEach(function (x) { if (x != null) n.appendChild(typeof x === "string" ? document.createTextNode(x) : x); });
    }
    return n;
  }
  function field(label, input) { return el("label", { class: "f" }, label, input); }
  function btn(text, fn, ghost) {
    var b = el("button", { class: "b" + (ghost ? " ghost" : ""), type: "button", text: text });
    b.addEventListener("click", function () {
      b.disabled = true;
      var r;
      try { r = Promise.resolve(fn()); } catch (e) { r = Promise.reject(e); } // fn runs inside the click (permission prompts need that)
      r.catch(showErr).then(function () { b.disabled = false; });
    });
    return b;
  }
  var msg = el("p", { id: "msg" });
  function showErr(e) { msg.className = "err"; msg.textContent = (e && e.message) || String(e); }
  function note(t) { msg.className = "muted"; msg.textContent = t; }
  function clear() { main.textContent = ""; msg.textContent = ""; }
  function pill(text, kind) { return el("span", { class: "pill " + (kind || ""), text: text }); }
  function hours(sec) { return (Math.floor(sec / 360) / 10).toFixed(1); }

  function save(o) { Object.assign(st, o); return ext.storage.local.set({ ql: { mode: st.mode, url: st.url, token: st.token, storeUrl: st.storeUrl, theme: st.theme } }); }

  function call(method, path, body, headers) {
    var h = Object.assign({ Authorization: "Bearer " + st.token }, headers || {});
    var opt = { method: method, headers: h };
    if (body instanceof Blob || body instanceof ArrayBuffer) opt.body = body;
    else if (body !== undefined) { h["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
    return fetch(st.url + path, opt).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (j) {
        if (!r.ok) {
          if (r.status === 401) { save({ token: "" }); }
          var e = new Error((j && (j.message || j.error)) || ("QuickLaunch said HTTP " + r.status));
          e.status = r.status; throw e;
        }
        return j;
      });
    }, function () { throw new Error("QuickLaunch is not running at " + st.url + ". Open the QuickLaunch app (or run `quicklaunch serve`)."); });
  }

  // ---- theme ----
  var themeSel = document.getElementById("theme");
  function applyTheme(t) {
    var eff = t === "system" ? (matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark") : t;
    document.documentElement.setAttribute("data-theme", eff);
    themeSel.value = t;
    try { localStorage.setItem("ql.theme", t); } catch (e) {}
  }
  themeSel.addEventListener("change", function () {
    applyTheme(themeSel.value); save({ theme: themeSel.value });
    if (st.mode === "local" && st.token) call("POST", "/api/theme", { theme: themeSel.value }).catch(function () {});
  });

  // ---- local mode ----
  function renderLocal() {
    clear();
    if (!st.token) {
      var url = el("input", { id: "ql-url", value: st.url, spellcheck: "false" });
      var code = el("input", { id: "ql-code", inputmode: "numeric", maxlength: "6", placeholder: "123456", autocomplete: "one-time-code" });
      main.appendChild(el("section", null, el("h2", { text: "Pair with QuickLaunch on this computer" }),
        el("p", { class: "muted", text: "In QuickLaunch open Settings → Browser extensions → Show pairing code, then type the code here." }),
        field("QuickLaunch address", url), field("Pairing code", code),
        btn("Pair", function () {
          var u = url.value.trim().replace(/\/+$/, "");
          if (!/^http:\/\/(127\.0\.0\.1|localhost)(:\d+)?$/.test(u)) throw new Error("QuickLaunch only listens on 127.0.0.1");
          st.url = u;
          // Firefox treats host access as optional in MV3: ask for 127.0.0.1 (inside the click)
          var perm = ext.permissions && ext.permissions.request ? ext.permissions.request({ origins: ["http://127.0.0.1/*"] }).catch(function () { return true; }) : Promise.resolve(true);
          return perm.then(function () { return fetch(u + "/api/pair", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ code: code.value.trim(), name: navigator.userAgent.indexOf("Firefox") >= 0 ? "Firefox" : "Chromium browser" }) })
            .then(function (r) { return r.json().then(function (j) { if (!r.ok) throw new Error(j.message || "pairing refused"); return j; }); }, function () { throw new Error("QuickLaunch is not running at " + u); })
            .then(function (j) { return save({ url: u, token: j.token }); }).then(renderLocal); });
        }), msg));
      return;
    }
    var who = el("p", { class: "muted", text: "Checking QuickLaunch…" });
    var conns = el("ul");
    main.appendChild(el("section", null, el("h2", { text: "QuickLaunch" }), who, conns));
    call("GET", "/api/state").then(function (s) {
      who.textContent = "";
      who.appendChild(document.createTextNode((s.store && s.store.url) ? ((s.store.email || "signed in with a Red-XAI Account") + " · " + s.store.url + " ") : "Not signed in with a Red-XAI Account yet (do that in QuickLaunch). "));
      who.appendChild(pill("QuickLaunch " + s.version, "ok"));
      if (s.theme && !localStorage.getItem("ql.theme.set")) { applyTheme(s.theme); }
      return call("GET", "/api/connections");
    }).then(function (l) {
      (l || []).forEach(function (c) {
        conns.appendChild(el("li", null, c.service + " ", pill(c.connected ? (c.live === "ok" ? "connected" : c.live) : "not connected", c.connected && c.live === "ok" ? "ok" : ""),
          c.mocked ? el("div", { class: "fake", text: c.mocked }) : null));
      });
    }).catch(showErr);

    // upload
    var file = el("input", { type: "file", accept: ".rarxai", id: "ql-file" });
    var prog = el("div");
    main.appendChild(el("section", null, el("h2", { text: "Upload a build" }),
      el("p", { class: "muted", text: "Pick a .rarxai package (make one with Check & pack in QuickLaunch). QuickLaunch signs the upload with this computer's registered device." }),
      file, btn("Upload", function () {
        var f = file.files && file.files[0];
        if (!f) throw new Error("choose a .rarxai file first");
        prog.textContent = "Sending " + f.name + "…";
        return call("PUT", "/api/upload/file", f, { "X-File-Name": f.name, "Content-Type": "application/octet-stream" }).then(function (j) { return poll(j.id, prog); });
      }), prog));

    // status and review
    var bid = el("input", { id: "ql-build", inputmode: "numeric", placeholder: "build id" });
    var out = el("div");
    main.appendChild(el("section", null, el("h2", { text: "Review status and test hours" }),
      field("Build", bid),
      btn("Check", function () { return review(bid.value.trim(), out); }, true),
      btn("Recent uploads", function () {
        return call("GET", "/api/uploads").then(function (l) {
          out.textContent = "";
          var ul = el("ul");
          (l || []).slice(-5).reverse().forEach(function (u) {
            ul.appendChild(el("li", null, u.appId + " " + u.version + " (" + u.buildNum + ") · build " + u.buildId + " ", btn("Status", function () { bid.value = u.buildId; return review(String(u.buildId), out); }, true)));
          });
          out.appendChild(l && l.length ? ul : el("p", { class: "muted", text: "No uploads from this computer yet." }));
        });
      }, true), out));

    // connect
    var host = el("input", { id: "ql-redx", placeholder: "your RedX host, e.g. redx.example.com" });
    var cout = el("div");
    main.appendChild(el("section", null, el("h2", { text: "Connect RedX" }), field("RedX host", host),
      btn("Start connect", function () {
        return call("POST", "/api/connect/redx/begin", { host: host.value.trim() }).then(function (b) {
          cout.textContent = "";
          cout.appendChild(el("p", { class: "muted", text: b.note || "Approve QuickLaunch in the RedX console; it sends you back to QuickLaunch." }));
          if (b.consoleUrl) cout.appendChild(btn("Open the RedX console", function () { return ext.tabs ? ext.tabs.create({ url: b.consoleUrl }) : window.open(b.consoleUrl); }));
        });
      }, true), cout));
    main.appendChild(el("section", null, btn("Unpair this browser", function () { return save({ token: "" }).then(renderLocal); }, true), msg));
  }

  function poll(id, prog) {
    return new Promise(function (resolve, reject) {
      (function tick() {
        call("GET", "/api/jobs/" + encodeURIComponent(id)).then(function (j) {
          prog.textContent = "";
          var pct = j.total ? Math.round(100 * j.sent / j.total) : 0;
          prog.appendChild(el("div", { class: "bar" }, el("div", { style: "width:" + pct + "%" })));
          prog.appendChild(el("p", { class: j.state === "failed" ? "err" : "muted", text: j.state + (j.error ? ": " + j.error : "") + (j.build ? " · build " + (j.build.buildId || j.build) : "") }));
          if (j.state === "done") { note("Uploaded."); resolve(j); } else if (j.state === "failed") reject(new Error(j.error || "upload failed")); else setTimeout(tick, 700);
        }, reject);
      })();
    });
  }

  function review(build, out) {
    if (!/^\d+$/.test(build)) return Promise.reject(new Error("type a build id (a number)"));
    return call("GET", "/api/policy?build=" + build).then(function (p) {
      out.textContent = "";
      var pr = p.progress;
      if (pr) {
        var pct = Math.min(100, Math.round(100 * pr.countedSeconds / (pr.requiredSeconds || 1)));
        out.appendChild(el("p", null, "Test hours: " + hours(pr.countedSeconds) + " of " + hours(pr.requiredSeconds) + " ", pill(pr.ready ? "ready for review" : pr.exempt ? "exempt" : "collecting", pr.ready || pr.exempt ? "ok" : "warn")));
        out.appendChild(el("div", { class: "bar", role: "progressbar", "aria-valuenow": String(pct), "aria-valuemin": "0", "aria-valuemax": "100" }, el("div", { style: "width:" + pct + "%" })));
        out.appendChild(el("p", { class: "muted", text: pr.accounts + " tester Red-XAI Account(s), " + pr.sessions + " session(s) · counted by " + (pr.source === "store" ? "the store" : "a local preview") }));
      }
      var ul = el("ul");
      (p.paths || []).forEach(function (x) {
        ul.appendChild(el("li", null, x.label + " ", pill(x.available ? "available" : "not yet", x.available ? "ok" : ""),
          x.priceCents ? " $" + (x.priceCents / 100).toFixed(0) : null, x.fakeMoney ? el("span", { class: "fake", text: " FAKE MONEY (test store)" }) : null,
          x.reason ? el("div", { class: "muted", text: x.reason }) : null));
      });
      out.appendChild(el("p", { text: "Review paths (" + p.tier + "):" }));
      out.appendChild(ul);
      out.appendChild(el("p", { class: "muted", text: "Submit from QuickLaunch (the paid review asks for your two-factor code there)." }));
    });
  }

  // ---- store-key mode (direct, read-only) ----
  function storeCall(path) {
    return ext.storage.session.get("qlStoreKey").then(function (o) {
      if (!o.qlStoreKey) throw new Error("no store key in this browser session");
      return fetch(st.storeUrl + path, { headers: { Authorization: "Bearer " + o.qlStoreKey } }).then(function (r) {
        return r.json().catch(function () { return {}; }).then(function (j) { if (!r.ok) throw new Error((j.message || j.error || "store said HTTP " + r.status)); return j; });
      });
    });
  }
  function renderStore() {
    clear();
    var su = el("input", { id: "st-url", value: st.storeUrl, placeholder: "https://store.example" });
    var key = el("input", { id: "st-key", type: "password", autocomplete: "off", placeholder: "ra_pat_… (store profile token)" });
    var out = el("div");
    main.appendChild(el("section", null, el("h2", { text: "Use a store profile token" }),
      el("p", { class: "muted", text: "The token stays in this browser session only (storage.session) and is never synced. Uploads still go through QuickLaunch: the store only accepts them from a registered device." }),
      field("Store address", su), field("API key", key),
      btn("Save for this session", function () {
        var u = su.value.trim().replace(/\/+$/, "");
        if (!/^https:\/\/[^/]+$/.test(u) && !/^http:\/\/(127\.0\.0\.1|localhost)(:\d+)?$/.test(u)) throw new Error("use the store's https:// address");
        var origin = u + "/*";
        var need = /^http:\/\/127\.0\.0\.1/.test(u) ? Promise.resolve(true) : ext.permissions.request({ origins: [origin] });
        return need.then(function (ok) {
          if (!ok) throw new Error("the browser did not allow access to " + u);
          return ext.storage.session.set({ qlStoreKey: key.value.trim() });
        }).then(function () { key.value = ""; return save({ storeUrl: u }); }).then(function () { note("Saved for this browser session."); });
      }),
      btn("Forget key", function () { return ext.storage.session.remove("qlStoreKey").then(function () { note("Key removed."); }); }, true)));
    main.appendChild(el("section", null, el("h2", { text: "Your apps" }),
      btn("List apps and versions", function () {
        return storeCall("/v1/dev/apps").then(function (apps) {
          out.textContent = "";
          var ul = el("ul");
          (apps || []).forEach(function (a) {
            var li = el("li", null, (a.name || a.appId) + " (" + a.appId + ") ", pill(a.state || "", ""));
            li.appendChild(btn("Versions", function () {
              return storeCall("/v1/dev/apps/" + a.id + "/versions").then(function (vs) {
                var vl = el("ul");
                (vs || []).forEach(function (v) { vl.appendChild(el("li", null, v.version + " · " + v.state + (v.reviewPath ? " · " + v.reviewPath : ""))); });
                li.appendChild(vl);
              });
            }, true));
            ul.appendChild(li);
          });
          out.appendChild(apps && apps.length ? ul : el("p", { class: "muted", text: "No apps on the store yet." }));
        });
      }, true), out, msg));
    var bid = el("input", { inputmode: "numeric", placeholder: "build id" });
    var rout = el("div");
    main.appendChild(el("section", null, el("h2", { text: "Test hours for a build" }), bid,
      btn("Check", function () {
        if (!/^\d+$/.test(bid.value.trim())) throw new Error("type a build id");
        return storeCall("/v1/dev/builds/" + bid.value.trim() + "/review-eligibility").then(function (e) {
          rout.textContent = "";
          var pct = Math.min(100, Math.round(100 * e.testedMs / (e.requiredMs || 1)));
          rout.appendChild(el("p", null, "Tested " + (e.hours != null ? e.hours : (e.testedMs / 3.6e6).toFixed(1)) + " of " + e.requiredHours + " h ", pill(e.eligible ? "can submit (" + (e.path || "") + ")" : "not yet", e.eligible ? "ok" : "warn")));
          rout.appendChild(el("div", { class: "bar" }, el("div", { style: "width:" + pct + "%" })));
          rout.appendChild(el("p", { class: "muted", text: (e.accounts || 0) + " tester Red-XAI Account(s) · options: " + (e.options || []).join(", ") }));
        });
      }, true), rout));
  }

  // About (not remembered: the popup opens on the last real tab)
  var ABOUT = "QuickLaunch is developed and maintained by Red-XAI LLC. Red-XAI LLC is wholly owned by GRIM-VIRUS, an independent recording artist who leads development under the alias MainDirectory. © Red-XAI LLC. All rights reserved.";
  var view = "";
  function renderAbout() {
    var m = document.getElementById("main");
    m.textContent = "";
    var extLine = el("p", { id: "about-ext", class: "muted", text: "Extension " + (ext.runtime.getManifest().version_name || ext.runtime.getManifest().version) });
    var appLine = el("p", { id: "about-app", class: "muted", text: "QuickLaunch app: not connected" });
    m.appendChild(el("section", { class: "card", "aria-labelledby": "about-h" }, el("h2", { id: "about-h", text: "About QuickLaunch" }),
      el("p", { id: "about-text", text: ABOUT }), extLine, appLine));
    fetch(ext.runtime.getURL("build-info.json")).then(function (r) { return r.json(); }).then(function (b) {
      extLine.textContent = "Extension " + b.version + " (build " + b.build + ") · " + b.publisher;
    }).catch(function () {});
    if (st.token) call("GET", "/api/state").then(function (x) {
      appLine.textContent = "QuickLaunch app " + x.version + " (build " + x.build + ")";
    }).catch(function () {});
  }
  function render() {
    ["local", "store", "about"].forEach(function (m) { document.getElementById("tab-" + m).setAttribute("aria-selected", String((view || st.mode) === m)); });
    if (view === "about") return renderAbout();
    (st.mode === "store" ? renderStore : renderLocal)();
  }
  document.querySelectorAll("nav button").forEach(function (b) { b.addEventListener("click", function () {
    if (b.dataset.mode === "about") { view = "about"; render(); return; }
    view = ""; save({ mode: b.dataset.mode }).then(render);
  }); });
  document.getElementById("open-tab").addEventListener("click", function (e) {
    e.preventDefault();
    var u = ext.runtime.getURL("popup.html?tab=1");
    if (ext.tabs) ext.tabs.create({ url: u }); else window.open(u);
  });
  document.getElementById("ver").textContent = "v" + ext.runtime.getManifest().version + " · © Red-XAI LLC";
  // the theme menu marks an explicit choice so QuickLaunch's own theme does not override it
  themeSel.addEventListener("change", function () { try { localStorage.setItem("ql.theme.set", "1"); } catch (e) {} });

  ext.storage.local.get("ql").then(function (o) {
    Object.assign(st, (o && o.ql) || {});
    applyTheme(st.theme || "dark");
    render();
  });
})();
