"use strict";
// QuickLaunch local UI. Talks only to this computer's QuickLaunch service; secret values are never shown.
(function () {
  // ---- token (from the URL fragment, which is never sent to a server) ----
  var m = /token=([A-Za-z0-9_]+)/.exec(location.hash);
  if (m) { sessionStorage.setItem("ql.token", m[1]); history.replaceState(null, "", location.pathname); }
  var TOKEN = sessionStorage.getItem("ql.token") || "";

  // ---- helpers ----
  function el(tag, attrs) {
    var e = document.createElement(tag);
    if (attrs) for (var k in attrs) {
      var v = attrs[k];
      if (v == null || v === false) continue;
      if (k === "text") e.textContent = v;
      else if (k.slice(0, 2) === "on") e.addEventListener(k.slice(2), v);
      else e.setAttribute(k, v === true ? "" : v);
    }
    for (var i = 2; i < arguments.length; i++) {
      var c = arguments[i];
      if (c == null || c === false) continue;
      if (Array.isArray(c)) c.forEach(function (x) { if (x) e.appendChild(typeof x === "string" ? document.createTextNode(x) : x); });
      else e.appendChild(typeof c === "string" ? document.createTextNode(c) : c);
    }
    return e;
  }
  function toast(msg, err) {
    var d = el("div", { class: err ? "err" : "", text: msg });
    document.getElementById("toast").appendChild(d);
    setTimeout(function () { d.remove(); }, err ? 9000 : 4000);
  }
  function api(method, path, body) {
    var o = { method: method, headers: { Authorization: "Bearer " + TOKEN } };
    if (body !== undefined) { o.headers["Content-Type"] = "application/json"; o.body = JSON.stringify(body); }
    return fetch(path, o).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (j) {
        if (!r.ok) { var e = new Error(j.message || ("HTTP " + r.status)); e.code = j.error; e.status = r.status; throw e; }
        return j;
      });
    });
  }
  function field(label, input) { return el("label", { class: "f" }, label, input); }
  function input(id, attrs) { var a = Object.assign({ id: id }, attrs || {}); return el("input", a); }
  function val(id) { var e = document.getElementById(id); return e ? (e.type === "checkbox" ? e.checked : e.value.trim()) : ""; }
  function btn(text, fn, ghost) {
    return el("button", { class: "b" + (ghost ? " ghost" : ""), type: "button", onclick: function (ev) {
      var b = ev.currentTarget; b.disabled = true;
      Promise.resolve().then(fn).catch(function (e) { toast(e.message, true); }).then(function () { b.disabled = false; });
    } }, text);
  }
  function pre(o) { return el("pre", { text: JSON.stringify(o, null, 2) }); }
  function money(c) { return "$" + (c / 100).toFixed(c % 100 ? 2 : 0); }
  var OFFER_NAMES = { license_mega: "Mega licence", review: "Paid review" };
  function offerLabel(o, fmt) { return (OFFER_NAMES[o.key] || o.name || o.key) + " — " + fmt(o.amountCents) + (o.period === "once" ? " one time" : " / " + (o.period || "year")); }
  // Quick Post prices come from the store (/api/billing/offers quickPost), never from here
  var QP_NAMES = { qp_silver: "Silver", qp_gold: "Gold" };
  function qpText(list) {
    list = (list || []).filter(function (o) { return o && QP_NAMES[o.key] && o.amountCents > 0; });
    if (!list.length) return "Quick Post is not on sale right now.";
    return "Quick Post " + list.map(function (o) { return QP_NAMES[o.key] + " " + money(o.amountCents) + "/" + (o.period === "month" ? "mo" : (o.period || "mo")); }).join(" or ") + ", on the store.";
  }
  function qpPrices() {
    var p = el("p", { class: "muted", id: "qp-prices", text: "Loading Quick Post prices from the store…" });
    api("GET", "/api/billing/offers").then(function (d) { p.textContent = qpText(d && d.quickPost); }, function () { p.textContent = "Quick Post prices are not available (sign in to the store first)."; });
    return p;
  }
  function offerHref(o) { return o.period === "once" ? "checkout.html?product=" + encodeURIComponent(o.key) : "checkout.html?plan=" + encodeURIComponent(o.key); }
  function progressBar(p) {
    var req = p.requiredSeconds || 54000, got = Math.min(p.countedSeconds || 0, req);
    var hrs = (Math.floor((p.countedSeconds || 0) / 360) / 10).toFixed(1);
    var bar = el("div", { class: "bar", role: "progressbar", "aria-valuemin": "0", "aria-valuemax": String(req / 3600), "aria-valuenow": hrs, "aria-label": "Test hours" }, el("span"));
    bar.firstChild.style.width = (100 * got / req) + "%";
    return el("div", null,
      el("p", null, el("strong", { text: hrs + " of " + (req / 3600) + " hours" }), " · " + (p.accounts || 0) + " tester Red-XAI Account(s) · " + (p.sessions || 0) + " session(s) ",
        el("span", { class: "pill", text: p.source === "store" ? "counted by the store" : "local preview (not counted)" })),
      bar,
      p.ready ? el("p", { class: "ready", text: "✓ Ready for review" }) : el("p", { class: "muted", text: "Not ready yet. One session counts at most 4 h; one Red-XAI Account and one device at most 5 h each, so 15 h needs at least three testers." }));
  }

  // ---- theme: Dark (default) / System / Light, persisted here and in QuickLaunch ----
  var themeSel = document.getElementById("theme");
  function applyTheme(t) {
    var eff = t === "system" ? (matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark") : t;
    document.documentElement.setAttribute("data-theme", eff);
    document.documentElement.setAttribute("data-theme-choice", t);
    themeSel.value = t;
    if (window.quicklaunchDesktop) window.quicklaunchDesktop.setTheme(t);
  }
  themeSel.value = document.documentElement.getAttribute("data-theme-choice") || "dark";
  themeSel.addEventListener("change", function () {
    var t = themeSel.value; localStorage.setItem("ql.theme", t); applyTheme(t);
    api("POST", "/api/theme", { theme: t }).catch(function () {});
  });
  matchMedia("(prefers-color-scheme: light)").addEventListener("change", function () { if (themeSel.value === "system") applyTheme("system"); });

  // ---- pages ----
  var state = {};
  var pages = [
    ["dash", "Dashboard", dash], ["build", "Check & pack", build], ["upload", "Upload", upload], ["review", "Submit for review", review],
    ["tests", "Test hours", tests], ["listing", "Listing & Quick Post", listing], ["connect", "Connections", connect],
    ["asv", "Accounts, Secrets & Variables", asvPage], ["secrets", "Secrets", secretsPage], ["plans", "Subscriptions", plans], ["settings", "Settings", settings], ["about", "About", aboutPage]
  ];
  var nav = document.getElementById("nav"), main = document.getElementById("main");
  function go(id) {
    if (id !== "asv") asvLock();
    location.hash = id;
    nav.querySelectorAll("button").forEach(function (b) { b.setAttribute("aria-current", b.dataset.id === id ? "page" : "false"); });
    main.textContent = "";
    var p = pages.filter(function (x) { return x[0] === id; })[0] || pages[0];
    Promise.resolve(p[2](main)).catch(function (e) { main.appendChild(el("div", { class: "card" }, el("p", { class: "fake", text: e.message }))); });
    main.focus();
  }
  pages.forEach(function (p) { nav.appendChild(el("button", { type: "button", "data-id": p[0], onclick: function () { go(p[0]); } }, p[1])); });

  function refreshState() {
    return api("GET", "/api/state").then(function (s) {
      state = s;
      var who = document.getElementById("who");
      who.textContent = s.store.url ? ((s.store.email || ("Red-XAI Account " + (s.store.account || "?"))) + " · " + s.store.url) : "not signed in to a Red-XAI Account";
      if (s.theme && s.theme !== localStorage.getItem("ql.theme")) { localStorage.setItem("ql.theme", s.theme); applyTheme(s.theme); }
      return s;
    });
  }

  function dash(root) {
    root.appendChild(el("h2", { text: "Dashboard" }));
    return Promise.all([refreshState(), api("GET", "/api/identity").catch(function (e) { return { error: e.message }; }), api("GET", "/api/connections")]).then(function (r) {
      var s = r[0], id = r[1], links = r[2];
      root.appendChild(el("div", { class: "grid" },
        el("div", { class: "card" }, el("h3", { text: "Store" }), s.store.url ? el("p", null, s.store.url) : el("p", { class: "muted", text: "Not signed in with a Red-XAI Account. Go to Settings." }),
          id.error ? el("p", { class: "muted", text: id.error }) : el("p", null, "Roles: " + ((id.roles || []).join(", ") || "developer"), el("br"),
            "Quick Post: " + id.quickPost, el("br"), (id.entitlements || []).indexOf("dev:mega") >= 0 ? el("span", { class: "pill ok", text: "Mega developer" }) : el("span", { class: "pill", text: "Regular developer" }))),
        el("div", { class: "card" }, el("h3", { text: "Connections" }), el("ul", null, links.map(function (l) {
          return el("li", null, l.service + ": ", el("span", { class: "pill " + (l.live === "ok" ? "ok" : l.connected ? "warn" : ""), text: l.connected ? l.live : "not connected" }),
            l.mocked ? el("div", { class: "fake", text: l.mocked }) : null);
        }))),
        el("div", { class: "card" }, el("h3", { text: "Recent uploads" }), (s.uploads || []).length ? el("table", null, el("tr", null, el("th", { text: "Build" }), el("th", { text: "App" }), el("th", { text: "Version" })),
          (s.uploads || []).slice(-6).reverse().map(function (u) { return el("tr", null, el("td", { text: String(u.buildId) }), el("td", { text: u.appId }), el("td", { text: u.version + " (" + u.buildNum + ")" })); })) : el("p", { class: "muted", text: "None yet." }))));
    });
  }

  function build(root) {
    root.appendChild(el("h2", { text: "Check & pack" }));
    var out = el("div");
    root.appendChild(el("div", { class: "card" },
      field("Path to the built .app", input("b-path", { placeholder: "/path/to/MyApp.app" })),
      el("div", { class: "grid" },
        field("Channel", el("select", { id: "b-channel" }, el("option", { value: "production" }, "production"), el("option", { value: "beta" }, "beta"))),
        field("Age rating", el("select", { id: "b-rating" }, ["everyone", "13+", "18+"].map(function (x) { return el("option", { value: x }, x); }))),
        field("Splash", el("select", { id: "b-splash" }, el("option", { value: "default" }, "Rotten Apple splash"), el("option", { value: "custom" }, "Custom (Mega)"), el("option", { value: "skip" }, "Skip (Mega)"))),
        field("Custom splash asset (inside the .app)", input("b-asset", { placeholder: "Contents/Resources/splash.png" }))),
      field("Services (comma separated)", input("b-services", { placeholder: "redx, gendragoon" })),
      btn("Check", function () { return api("POST", "/api/check", { path: val("b-path") }).then(function (r) { out.textContent = ""; out.appendChild(pre(r)); }); }, true),
      btn("Pack & sign", function () {
        var sv = val("b-services") ? val("b-services").split(",").map(function (x) { return x.trim(); }) : [];
        return api("POST", "/api/pack", { path: val("b-path"), channel: val("b-channel"), rating: val("b-rating"), services: sv,
          splash: { mode: val("b-splash"), asset: val("b-asset") || undefined, durationMs: val("b-splash") === "custom" ? 2000 : undefined } })
          .then(function (r) { out.textContent = ""; out.appendChild(el("p", null, "Wrote ", el("code", { text: r.out }))); (r.warnings || []).forEach(function (w) { out.appendChild(el("p", { class: "fake", text: w })); }); out.appendChild(pre(r)); localStorage.setItem("ql.lastPkg", r.out); });
      })), out);
  }

  function upload(root) {
    root.appendChild(el("h2", { text: "Upload a build" }));
    var out = el("div");
    root.appendChild(el("div", { class: "card" }, field("Package (.rarxai)", input("u-path", { value: localStorage.getItem("ql.lastPkg") || "" })),
      btn("Upload", function () {
        return api("POST", "/api/upload", { path: val("u-path") }).then(function (j) { poll(j.id, out); });
      }), out));
  }
  function poll(id, out) {
    api("GET", "/api/jobs/" + id).then(function (j) {
      out.textContent = "";
      var bar = el("div", { class: "bar" }, el("span")); bar.firstChild.style.width = (j.total ? 100 * j.sent / j.total : 0) + "%";
      out.appendChild(el("p", { text: j.state + (j.total ? " · " + Math.round(100 * j.sent / j.total) + "%" : "") })); out.appendChild(bar);
      if (j.state === "running") return setTimeout(function () { poll(id, out); }, 700);
      if (j.state === "failed") return out.appendChild(el("p", { class: "fake", text: j.error }));
      out.appendChild(el("p", null, "Build ", el("strong", { text: String(j.build.id) }), " uploaded. ", btn("Submit for review", function () { localStorage.setItem("ql.lastBuild", j.build.id); go("review"); })));
    }).catch(function (e) { toast(e.message, true); });
  }

  function review(root) {
    root.appendChild(el("h2", { text: "Submit for review" }));
    var out = el("div"), paths = el("div"), prog = el("div");
    function load() {
      var b = val("r-build");
      if (!b) return Promise.resolve();
      localStorage.setItem("ql.lastBuild", b);
      return api("GET", "/api/policy?build=" + encodeURIComponent(b)).then(function (p) {
        paths.textContent = ""; prog.textContent = "";
        if (p.progress && p.tier === "regular") prog.appendChild(progressBar(p.progress));
        paths.appendChild(el("p", null, "You are a ", el("strong", { text: p.tier === "staff" ? "admin/owner (exempt)" : p.tier === "mega" ? "Mega developer" : "regular developer" }), ". ", el("span", { class: "pill", text: "from " + p.source })));
        (p.paths || []).forEach(function (o, i) {
          var r = el("input", { type: "radio", name: "r-path", value: o.id, id: "rp-" + o.id, disabled: !o.available, checked: o.available && !paths.querySelector("input:checked") ? true : null });
          paths.appendChild(el("label", { class: "path" + (o.available ? "" : " off"), for: "rp-" + o.id }, r, el("div", null, el("strong", { text: o.label }),
            o.priceCents ? el("div", null, money(o.priceCents) + " ", o.fakeMoney ? el("span", { class: "fake", text: "FAKE MONEY (dev store)" }) : el("span", { class: "muted", text: "charged by the store" })) : null,
            o.reason ? el("div", { class: "muted", text: o.reason }) : null)));
        });
        paths.appendChild(field("Two-factor code (paid review only)", input("r-code", { inputmode: "numeric", autocomplete: "one-time-code", maxlength: "8" })));
      });
    }
    root.appendChild(el("div", { class: "card" }, field("Build id", input("r-build", { value: localStorage.getItem("ql.lastBuild") || "", inputmode: "numeric" })), btn("Load choices", load, true), prog, paths));
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "For reviewers" }),
      field("Notes", el("textarea", { id: "r-notes" })),
      field("Steps (one per line)", el("textarea", { id: "r-steps" })),
      el("div", { class: "grid" }, field("Test login for reviewers (username)", input("r-user")), field("Password secret name (from Secrets)", input("r-pwsecret", { placeholder: "myapp.reviewer.password" }))),
      field("Screenshots (paths, one per line)", el("textarea", { id: "r-shots" })),
      el("p", { class: "muted", text: "Passwords are read from the secret store at submit and go only to the store; the copy saved on this computer leaves them out." }),
      btn("Submit", function () {
        var chosen = document.querySelector("input[name=r-path]:checked");
        if (!chosen) throw new Error("pick a path");
        var lines = function (id) { return val(id) ? val(id).split("\n").map(function (x) { return x.trim(); }).filter(Boolean) : []; };
        var kit = { notes: val("r-notes"), steps: lines("r-steps"), screenshots: lines("r-shots"), testAccounts: val("r-user") ? [{ label: "reviewer", username: val("r-user"), passwordSecret: val("r-pwsecret") || undefined }] : [] };
        return api("POST", "/api/submit", { buildId: Number(val("r-build")), path: chosen.value, code: val("r-code"), kit: kit }).then(function (r) {
          out.textContent = ""; out.appendChild(el("p", { class: "ready", text: "Submitted: version " + r.version.id + " is " + r.version.state + " (" + (r.version.reviewPath || r.path) + ")" }));
          (r.notes || []).forEach(function (n) { out.appendChild(el("p", { class: /FAKE/.test(n) ? "fake" : "muted", text: n })); });
          out.appendChild(pre(r.version)); localStorage.setItem("ql.lastVersion", r.version.id);
        });
      })), out);
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Review status" }), field("Version id", input("s-ver", { value: localStorage.getItem("ql.lastVersion") || "" })),
      btn("Check status", function () { return api("GET", "/api/status?version=" + encodeURIComponent(val("s-ver"))).then(function (v) { stat.textContent = ""; stat.appendChild(el("p", null, el("span", { class: "pill " + (v.state === "approved" ? "ok" : v.state === "rejected" ? "bad" : "warn"), text: v.state }), v.slaDueMs ? " · decision due " + new Date(v.slaDueMs).toLocaleString() : "")); stat.appendChild(pre(v)); }); }, true)));
    var stat = el("div"); root.appendChild(stat);
    return load().catch(function () {});
  }

  function tests(root) {
    root.appendChild(el("h2", { text: "Test hours" }));
    var out = el("div"), running = el("div");
    root.appendChild(el("div", { class: "card" },
      el("p", { class: "muted", text: "The store's clock counts: start a session when you open the build and end it when you stop. Builds need 15 hours unless you are a Mega developer, pay for the review, or are staff." }),
      field("Build id", input("t-build", { value: localStorage.getItem("ql.lastBuild") || "" })),
      field("App id (if this computer did not upload it)", input("t-app", { placeholder: "com.example.app" })),
      btn("Start session", function () { return api("POST", "/api/tests/start", { buildId: Number(val("t-build")), appId: val("t-app") }).then(function (r) { localStorage.setItem("ql.openTest", r.id); toast(r.session.note || "Session started"); show(); }); }),
      btn("End session", function () { var id = localStorage.getItem("ql.openTest"); if (!id) throw new Error("no running session"); return api("POST", "/api/tests/end", { id: id }).then(function (r) { localStorage.removeItem("ql.openTest"); show(); out.textContent = ""; out.appendChild(progressBar(r.progress)); }); }, true),
      btn("Refresh progress", function () { return api("GET", "/api/tests/progress?build=" + encodeURIComponent(val("t-build"))).then(function (p) { out.textContent = ""; out.appendChild(progressBar(p)); }); }, true),
      btn("End leftover sessions", function () { return api("POST", "/api/tests/sync", {}).then(function (r) { toast("Ended " + (r.ended || []).length + " leftover session(s)"); }); }, true),
      running, out));
    var tl = el("div");
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Your testers (invite-only)" }),
      el("p", { class: "muted", text: "Only testers you invite, who accept and have a verified email, count. Your own team does not. One tester counts at most 5 hours per build, so you need at least three." }),
      field("App id", input("tt-app", { placeholder: "com.example.app" })),
      el("div", { class: "grid" }, field("Invite by email", input("tt-email", { type: "email" })), field("Release build id to testers", input("tt-build", { value: localStorage.getItem("ql.lastBuild") || "" }))),
      btn("Invite", function () { return api("POST", "/api/testers/invite", { app: val("tt-app"), email: val("tt-email") }).then(function (t) { toast("Invited " + t.email); listT(); }); }, true),
      btn("Release build to testers", function () { return api("POST", "/api/testers/release", { app: val("tt-app"), build: Number(val("tt-build")) }).then(function () { toast("Released (testers see it as not reviewed)"); listT(); }); }, true),
      btn("List", function () { return listT(); }, true), tl));
    function listT() { return api("GET", "/api/testers?app=" + encodeURIComponent(val("tt-app"))).then(function (l) { tl.textContent = ""; tl.appendChild(el("table", null, (l.testers || []).map(function (t) { return el("tr", null, el("td", { text: t.email }), el("td", null, el("span", { class: "pill " + (t.state === "accepted" ? "ok" : ""), text: t.state }))); }))); (l.releases || []).forEach(function (r) { tl.appendChild(el("p", { class: "muted", text: "Released: build " + r.build + " (" + r.version + ")" })); }); }); }
    var mine = el("div");
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Testing someone else's app" }),
      el("p", { class: "muted", text: "Needs a session sign-in (Settings). Tester builds are NOT reviewed by the store." }),
      field("Two-factor code", input("tr-code", { inputmode: "numeric" })),
      btn("My invites", function () { return api("GET", "/api/tester/invites").then(function (r) { mine.textContent = ""; (r.invites || []).forEach(function (i) { mine.appendChild(el("p", null, i.appName + " (" + i.appId + ") · " + i.state + " ", i.state === "invited" ? btn("Accept", function () { return api("POST", "/api/tester/answer", { id: i.id, accept: true, code: val("tr-code") }).then(function () { toast("Accepted"); }); }) : null)); }); if (r.notice) mine.appendChild(el("p", { class: "fake", text: r.notice })); }); }, true),
      btn("My test apps", function () { return api("GET", "/api/tester/apps").then(function (l) { mine.textContent = ""; (l || []).forEach(function (a) { mine.appendChild(el("p", null, a.invite.appName + ": " + (a.latest ? "build " + a.latest.build : "no build yet") + " ", a.latest ? btn("Download", function () { return api("POST", "/api/tester/download", { app: a.invite.app, code: val("tr-code") }).then(function (d) { toast("Saved " + d.path); document.getElementById("t-build").value = d.build; }); }) : null)); }); }); }, true), mine));
    function show() { return api("GET", "/api/tests/open").then(function (m) { running.textContent = ""; Object.keys(m).forEach(function (k) { running.appendChild(el("p", null, el("span", { class: "pill warn", text: "recording" }), " build " + m[k].buildId + " since " + new Date(m[k].started).toLocaleTimeString())); }); }); }
    return show();
  }

  function listing(root) {
    root.appendChild(el("h2", { text: "Listing & Quick Post" }));
    var out = el("div");
    function draft() {
      return { name: val("l-name"), tagline: val("l-tag"), description: val("l-desc"), genres: val("l-genre") ? [val("l-genre")] : [], ageRating: val("l-age"), whatsNew: val("l-new") };
    }
    root.appendChild(el("div", { class: "card" },
      field("App id", input("l-app", { placeholder: "com.example.app" })), field("Name", input("l-name")), field("Tagline", input("l-tag", { maxlength: "80" })),
      field("Description", el("textarea", { id: "l-desc" })), field("What's new", input("l-new")),
      el("div", { class: "grid" }, field("Genre", input("l-genre", { placeholder: "utilities" })), field("Age rating", el("select", { id: "l-age" }, ["everyone", "13+", "18+"].map(function (x) { return el("option", { value: x }, x); })))),
      btn("Check", function () { return api("POST", "/api/listing/validate", draft()).then(function (r) { out.textContent = ""; out.appendChild(r.problems && r.problems.length ? el("ul", null, r.problems.map(function (p) { return el("li", { class: p.block ? "fake" : "muted", text: p.field + ": " + p.message }); })) : el("p", { class: "ready", text: "Looks complete." })); }); }, true),
      btn("Push to the store", function () { return api("POST", "/api/listing/push", { appId: val("l-app"), listing: draft() }).then(function () { toast("Listing saved on the store"); }); })));
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Write it for me (Quick Post)" }), qpPrices(),
      el("p", { class: "muted", text: "AI only phrases the facts you give; the draft is marked as AI-written for review. Uses your own key from Secrets." }),
      field("Facts about the app", el("textarea", { id: "l-facts" })),
      el("div", { class: "grid" }, field("API base URL", input("l-ai-url", { value: "https://api.x.ai/v1" })), field("Model", input("l-ai-model", { value: "grok-4" })), field("Key secret name", input("l-ai-key", { value: "XAI_API_KEY" }))),
      btn("Generate draft", function () { return api("POST", "/api/listing/generate", { ai: { baseUrl: val("l-ai-url"), model: val("l-ai-model"), keySecret: val("l-ai-key") }, facts: val("l-facts"), base: draft() }).then(function (d) { ["name", "tagline", "description"].forEach(function (k) { var m2 = { name: "l-name", tagline: "l-tag", description: "l-desc" }; document.getElementById(m2[k]).value = d[k] || ""; }); toast("Draft filled in; check it before pushing"); }); }, true),
      el("p", { class: "muted", text: "Gold's promo video is not built yet." })), out);
  }

  function connect(root) {
    root.appendChild(el("h2", { text: "Connections" }));
    var out = el("div");
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "RedX" }),
      field("RedX host", input("x-host", { placeholder: "https://redx.example:7443" })), field("Certificate pin (optional)", input("x-pin")),
      btn("Connect with the RedX console", function () { return api("POST", "/api/connect/redx/begin", { host: val("x-host"), pin: val("x-pin") }).then(function (r) { out.textContent = ""; out.appendChild(el("p", null, "Approve in RedX: ", el("a", { href: r.consoleUrl, target: "_blank", rel: "noopener noreferrer", text: "open the RedX console" }), " (or the app link ", el("code", { text: r.link }), ")")); out.appendChild(el("p", { class: "muted", text: r.note })); localStorage.setItem("ql.redxState", r.state); }); }),
      field("Code from RedX (if it did not come back by itself)", input("x-code")),
      btn("Finish", function () { return api("POST", "/api/connect/redx/finish", { code: val("x-code"), state: localStorage.getItem("ql.redxState") || "" }).then(function () { toast("RedX connected"); go("connect"); }); }, true),
      el("h3", { text: "…or paste a key made in the RedX console" }), field("Database", input("x-db")), field("Key", input("x-key", { type: "password", autocomplete: "off" })),
      btn("Save key", function () { return api("POST", "/api/connect/redx/key", { host: val("x-host"), db: val("x-db"), key: val("x-key") }).then(function () { document.getElementById("x-key").value = ""; toast("RedX key checked and stored"); }); }, true)));
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Gendragoon" }), el("p", { class: "fake", text: "Gendragoon's provider API is a proposal and is not deployed; this only works against a test server." }),
      field("Gendragoon URL", input("g-base", { placeholder: "https://gendragoon.example" })), field("Grant code", input("g-grant", { type: "password", autocomplete: "off" })),
      btn("Connect", function () { return api("POST", "/api/connect/gendragoon", { base: val("g-base"), grant: val("g-grant") }).then(function () { toast("Gendragoon connected"); go("connect"); }); }, true)), out);
    return api("GET", "/api/connections").then(function (l) {
      root.appendChild(el("div", { class: "card" }, el("h3", { text: "Status" }), el("table", null, l.map(function (x) {
        return el("tr", null, el("td", { text: x.service }), el("td", null, el("span", { class: "pill " + (x.live === "ok" ? "ok" : ""), text: x.connected ? x.live : "not connected" })), el("td", { class: "muted", text: (x.detail || "") + (x.mocked ? " · " + x.mocked : "") }),
          el("td", null, x.connected && x.service !== "store" ? btn("Disconnect", function () { return api("POST", "/api/disconnect", { service: x.service }).then(function () { go("connect"); }); }, true) : null));
      }))));
    });
  }


  // ---- Accounts, Secrets & Variables ----
  // Values are masked. "Copy" puts a value on the clipboard without showing it and clears it after
  // 30 s. "Reveal mode" shows values only while unlocked with a read-scoped API token; it locks when
  // switched off, after the idle timeout, when the token is revoked or expires, when you leave the
  // page and when QuickLaunch restarts. The session lives in this variable only (no storage).
  var asv = { session: null, timer: null, last: 0, shown: {} };
  function asvLock() {
    if (asv.session) api("POST", "/api/asv/reveal/lock", { session: asv.session }).catch(function () {});
    asv.session = null; asv.shown = {};
    if (asv.timer) { clearInterval(asv.timer); asv.timer = null; }
    document.querySelectorAll("[data-asv-value]").forEach(function (n) { n.textContent = n.getAttribute("data-masked"); });
    var b = document.getElementById("asv-state"); if (b) { b.textContent = "locked"; b.className = "pill warn"; }
  }
  window.addEventListener("pagehide", asvLock);
  ["keydown", "pointerdown", "wheel"].forEach(function (ev) { document.addEventListener(ev, function () { asv.last = Date.now(); }, { passive: true }); });
  function copyValue(text, secs) {
    if (window.quicklaunchDesktop && window.quicklaunchDesktop.copySecret) { window.quicklaunchDesktop.copySecret(text, secs); return Promise.resolve(); }
    return navigator.clipboard.writeText(text).then(function () {
      setTimeout(function () { navigator.clipboard.writeText("").catch(function () { toast("Could not clear the clipboard (window not focused); clear it yourself", true); }); }, secs * 1000);
    });
  }
  function kindLabel(k) { return k === "account" ? "saved login" : k; }
  function asvPage(root) {
    root.appendChild(el("h2", { text: "Accounts, Secrets & Variables" }));
    root.appendChild(el("p", { class: "muted", text: "Encrypted on this computer. Values stay covered; Copy clears the clipboard after 30 seconds. Reveal mode needs an API token with the read scope. Accounts here are saved logins for other services; your Red-XAI Account (the store sign-in) is under Settings." }));
    var state = el("span", { id: "asv-state", class: "pill " + (asv.session ? "ok" : "warn"), text: asv.session ? "unlocked" : "locked" });
    var tokIn = input("asv-rtok", { type: "password", autocomplete: "off", placeholder: "qlat_…" });
    root.appendChild(el("div", { class: "card" }, el("h3", null, "Reveal mode ", state),
      field("API token (read scope)", tokIn),
      btn("Unlock", function () {
        var t = tokIn.value; tokIn.value = "";
        return api("POST", "/api/asv/reveal", { token: t }).then(function (r) {
          asv.session = r.session; asv.last = Date.now(); state.textContent = "unlocked"; state.className = "pill ok";
          toast("Reveal mode on with token " + r.token + "; locks after " + Math.round(r.idleSeconds / 60) + " min idle");
          asv.timer = setInterval(function () {
            if (!asv.session) return;
            var active = Date.now() - asv.last < 30000;
            api("POST", active ? "/api/asv/reveal/ping" : "/api/asv/reveal/status", { session: asv.session }).then(function (x) { if (x.unlocked === false) { asv.session = null; asvLock(); toast("Reveal mode locked"); } })
              .catch(function () { asv.session = null; asvLock(); toast("Reveal mode locked"); });
          }, 10000);
        });
      }),
      btn("Lock", function () { asvLock(); return Promise.resolve(); }, true)));
    var list = el("div", { class: "card" });
    root.appendChild(list);
    function load() {
      return api("GET", "/api/asv/items").then(function (r) {
        list.textContent = "";
        list.appendChild(el("p", null, "Stored in: ", el("strong", { text: r.backend })));
        if (!r.items.length) list.appendChild(el("p", { class: "muted", text: "Nothing here yet. Add a saved login, secret or variable below." }));
        list.appendChild(el("table", null, el("tr", null, el("th", { text: "Name" }), el("th", { text: "Kind" }), el("th", { text: "Username / URL" }), el("th", { text: "Value" }), el("th", { text: "Env" }), el("th")),
          r.items.map(function (it) {
            var v = el("code", { "data-asv-value": it.name, "data-masked": it.masked, text: it.masked });
            return el("tr", null, el("td", { text: it.name }), el("td", { text: kindLabel(it.kind) }), el("td", { class: "muted", text: [it.username, it.url].filter(Boolean).join(" · ") }), el("td", null, v),
              el("td", { class: "muted", text: it.env || "" }),
              el("td", null,
                btn("Copy", function () { return api("POST", "/api/asv/copy", { name: it.name }).then(function (x) { return copyValue(x.value, x.clearAfterSeconds).then(function () { toast("Copied " + it.name + "; clipboard clears in " + x.clearAfterSeconds + " s"); }); }); }, true),
                btn("Reveal", function () {
                  if (!asv.session) { toast("Unlock reveal mode first", true); return Promise.resolve(); }
                  if (asv.shown[it.name]) { v.textContent = it.masked; delete asv.shown[it.name]; return Promise.resolve(); }
                  return api("POST", "/api/asv/reveal/value", { session: asv.session, name: it.name }).then(function (x) { asv.shown[it.name] = true; v.textContent = x.value; }).catch(function (e) { asvLock(); throw e; });
                }, true),
                btn("Delete", function () { if (!confirm("Delete " + it.name + "?")) return; return api("POST", "/api/asv/items/delete", { name: it.name }).then(load); }, true)));
          })));
      });
    }
    var kind = el("select", { id: "a-kind" }, ["account", "secret", "variable"].map(function (k) { return el("option", { value: k, text: kindLabel(k) }); }));
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Add or replace" }),
      el("div", { class: "grid" }, field("Name", input("a-name", { placeholder: "github or OPENAI_API_KEY" })), field("Kind", kind)),
      el("div", { class: "grid" }, field("Username (saved logins)", input("a-user", { autocomplete: "off" })), field("URL (saved logins)", input("a-url", { placeholder: "https://" }))),
      el("div", { class: "grid" }, field("Value / password", input("a-val", { type: "password", autocomplete: "new-password" })), field("Env variable name (optional)", input("a-env", { placeholder: "OPENAI_API_KEY" }))),
      field("Note", input("a-note")),
      btn("Save", function () {
        var b = { name: val("a-name"), kind: kind.value, username: val("a-user"), url: val("a-url"), env: val("a-env"), note: val("a-note"), value: document.getElementById("a-val").value };
        return api("POST", "/api/asv/items/set", b).then(function () { document.getElementById("a-val").value = ""; toast("Saved " + b.name); return load(); });
      })));
    // tokens
    var tl = el("div"), shown = el("div");
    var sR = el("input", { type: "checkbox", id: "t-r", checked: true }), sW = el("input", { type: "checkbox", id: "t-w" });
    function loadTokens() {
      return api("GET", "/api/asv/tokens").then(function (r) {
        tl.textContent = "";
        tl.appendChild(el("table", null, el("tr", null, el("th", { text: "Name" }), el("th", { text: "Token" }), el("th", { text: "Scopes" }), el("th", { text: "Expires" }), el("th", { text: "Last used" }), el("th", { text: "Status" }), el("th")),
          r.tokens.map(function (t) {
            return el("tr", null, el("td", { text: t.name }), el("td", null, el("code", { text: t.prefix + "…" })), el("td", { text: t.scopes.join(", ") }), el("td", { text: (t.expiresAt || "").slice(0, 10) }),
              el("td", { class: "muted", text: t.lastUsed && t.lastUsed.slice(0, 4) !== "0001" ? t.lastUsed.replace("T", " ").slice(0, 16) : "never" }),
              el("td", null, el("span", { class: "pill " + (t.status === "active" ? "ok" : "warn"), text: t.status })),
              el("td", null, t.status === "active" ? btn("Revoke", function () { return api("POST", "/api/asv/tokens/revoke", { id: t.id }).then(loadTokens); }, true) : null));
          })));
      });
    }
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "API tokens" }),
      el("p", { class: "muted", text: "For reveal mode and for AI tools (MCP or REST). A token is shown once; QuickLaunch keeps only its hash." }),
      el("div", { class: "grid" }, field("Name", input("t-name", { placeholder: "Claude Desktop" })), field("Expires in (days, ≤ 366)", input("t-days", { value: "30", inputmode: "numeric" }))),
      el("p", null, el("label", null, sR, " read (list, get, reveal)"), " ", el("label", null, sW, " write (set, delete)")),
      btn("Create token", function () {
        var sc = []; if (sR.checked) sc.push("read"); if (sW.checked) sc.push("write");
        return api("POST", "/api/asv/tokens/create", { name: val("t-name"), scopes: sc, days: parseInt(val("t-days"), 10) || 30 }).then(function (r) {
          shown.textContent = "";
          var code = el("code", { class: "code", text: r.token });
          shown.appendChild(el("p", { class: "fake", text: "Copy this token now. It will not be shown again." }));
          shown.appendChild(el("p", null, code, " ", btn("Copy", function () { return copyValue(r.token, 30).then(function () { toast("Token copied; clipboard clears in 30 s"); }); }, true),
            btn("Hide", function () { shown.textContent = ""; return Promise.resolve(); }, true)));
          return loadTokens();
        });
      }), shown, tl));
    // connect
    var cn = el("div", { class: "card" });
    root.appendChild(cn);
    api("GET", "/api/asv/connect").then(function (c) {
      var mcpCfg = JSON.stringify({ mcpServers: { quicklaunch: { command: "quicklaunch", args: ["mcp"], env: { QUICKLAUNCH_API_TOKEN: "qlat_…" } } } }, null, 2);
      var httpCfg = JSON.stringify({ mcpServers: { quicklaunch: { url: c.mcpHttp, headers: { Authorization: "Bearer qlat_…" } } } }, null, 2);
      cn.appendChild(el("h3", { text: "Let any AI connect" }));
      cn.appendChild(el("p", { class: "muted", text: "Local only (127.0.0.1). Each call needs an API token; read tokens can list and get, write tokens can set and delete. Every read is in the audit log." }));
      cn.appendChild(el("p", null, "MCP over HTTP: ", el("code", { text: c.mcpHttp }), " · REST: ", el("code", { text: c.rest + "/items" })));
      cn.appendChild(el("p", { text: "Claude Desktop / Cursor / any MCP client (stdio):" }));
      cn.appendChild(el("pre", { text: mcpCfg }));
      cn.appendChild(el("p", { text: "Clients that speak MCP over HTTP (while QuickLaunch is running):" }));
      cn.appendChild(el("pre", { text: httpCfg }));
      cn.appendChild(el("p", { class: "muted", text: "Details: " + c.docs }));
    });
    // audit
    var au = el("div");
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Audit log" }), btn("Show", function () {
      return api("GET", "/api/asv/audit").then(function (r) {
        au.textContent = "";
        au.appendChild(el("table", null, r.entries.slice().reverse().slice(0, 100).map(function (x) {
          return el("tr", null, el("td", { class: "muted", text: x.at.replace("T", " ").slice(0, 19) }), el("td", { text: x.actor }), el("td", { text: x.action }), el("td", { text: x.item || "" }),
            el("td", null, el("span", { class: "pill " + (x.ok ? "ok" : "bad"), text: x.ok ? "ok" : "refused" })), el("td", { class: "muted", text: x.detail || "" }));
        })));
      });
    }, true), au));
    return Promise.all([load(), loadTokens()]);
  }

  function secretsPage(root) {
    root.appendChild(el("h2", { text: "Secrets" }));
    root.appendChild(el("p", { class: "muted", text: "Values are encrypted on this computer and are never shown here. You can replace or delete them." }));
    return api("GET", "/api/secrets").then(function (r) {
      root.appendChild(el("div", { class: "card" }, el("p", null, "Stored in: ", el("strong", { text: r.backend })),
        el("table", null, el("tr", null, el("th", { text: "Name" }), el("th", { text: "Category" }), el("th", { text: "Length" }), el("th", { text: "Updated" }), el("th")),
          (r.secrets || []).map(function (s) { return el("tr", null, el("td", { text: s.name }), el("td", { text: s.category || "" }), el("td", { text: String(s.length) }), el("td", { text: s.updatedAt || "" }),
            el("td", null, btn("Delete", function () { if (!confirm("Delete " + s.name + "?")) return; return api("POST", "/api/secrets/delete", { name: s.name }).then(function () { go("secrets"); }); }, true))); }))));
      root.appendChild(el("div", { class: "card" }, el("h3", { text: "Add or replace" }), field("Name", input("k-name", { placeholder: "OPENAI_API_KEY" })),
        field("Value", input("k-val", { type: "password", autocomplete: "off" })), field("Category", input("k-cat", { placeholder: "AI" })),
        btn("Save", function () { return api("POST", "/api/secrets/set", { name: val("k-name"), value: document.getElementById("k-val").value, category: val("k-cat") }).then(function () { document.getElementById("k-val").value = ""; go("secrets"); }); })));
    });
  }

  function plans(root) {
    root.appendChild(el("h2", { text: "Subscriptions" }));
    return api("GET", "/api/plans").then(function (l) {
      root.appendChild(el("div", { class: "card" }, el("table", null, el("tr", null, el("th", { text: "Plan" }), el("th", { text: "Price" }), el("th", { text: "Includes" })),
        l.map(function (p) { return el("tr", null, el("td", { text: p.name || p.key }), el("td", { text: money(p.cents) + (p.period ? " / " + p.period : "") }), el("td", { class: "muted", text: (p.grants || []).join(", ") })); }))),
        el("p", { class: "muted", text: "Store plans are bought and managed on the store website." }));
      // QuickLaunch sells the Mega licence and the paid review itself (Stripe, through the store; checkout.html)
      // prices come from the store (Stripe), never from here; only what is on sale gets a button
      var buy = el("div", { class: "grid", id: "buy-offers" }, el("span", { class: "muted", text: "Loading prices from the store…" }));
      root.appendChild(el("div", { class: "card" }, el("h3", { text: "Buy in QuickLaunch" }), buy,
        el("p", { class: "muted", text: "Card details go to Stripe only. Prices come from the store; the store switches the purchase on when Stripe confirms it." })));
      return api("GET", "/api/billing/offers").then(function (d) {
        buy.textContent = "";
        var list = (d && d.items) || [];
        if (!list.length) { buy.appendChild(el("span", { class: "muted", id: "buy-none", text: "Nothing is on sale right now." })); return; }
        list.forEach(function (o) { buy.appendChild(el("a", { class: "btn", id: o.key === "review" ? "buy-review" : "buy-mega", href: offerHref(o) }, offerLabel(o, money))); });
      }, function (e) { buy.textContent = ""; buy.appendChild(el("span", { class: "muted", id: "buy-none", text: "Prices are not available: " + ((e && e.message) || "sign in to the store first") })); });
    });
  }

  // the About copy is fixed text (Josh, 2026-10-19); the engine serves the same string as state.about
  var ABOUT = "QuickLaunch is developed and maintained by Red-XAI LLC. Red-XAI LLC is wholly owned by GRIM-VIRUS, an independent recording artist who leads development under the alias MainDirectory. © Red-XAI LLC. All rights reserved.";
  function aboutPage(root) {
    root.appendChild(el("h2", { text: "About" }));
    var ver = el("p", { id: "about-build", class: "muted", text: "Version " + (state.version || "?") + " · build " + (state.build || "?") });
    root.appendChild(el("section", { class: "card", "aria-labelledby": "about-h" }, el("h3", { id: "about-h", text: "QuickLaunch" }),
      el("p", { id: "about-text", text: ABOUT }), ver));
    return api("GET", "/api/state").then(function (s) { ver.textContent = "Version " + s.version + " · build " + s.build; });
  }

  function settings(root) {
    root.appendChild(el("h2", { text: "Settings" }));
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Red-XAI Account (store sign-in)" }),
      field("Store URL", input("s-url", { value: state.store && state.store.url || "", placeholder: "https://store.rottenapple.example" })),
      field("API key (ra_sk_…, for uploads)", input("s-key", { type: "password", autocomplete: "off" })),
      field("Profile token (ra_pat_…, for listings and review)", input("s-tok", { type: "password", autocomplete: "off" })),
      btn("Verify & save", function () { return api("POST", "/api/login", { url: val("s-url"), key: document.getElementById("s-key").value, token: document.getElementById("s-tok").value }).then(function (r) { ["s-key", "s-tok"].forEach(function (i) { document.getElementById(i).value = ""; }); (r.warnings || []).forEach(function (w) { toast(w, true); }); toast("Signed in"); refreshState(); }); }),
      el("h3", { text: "Red-XAI Account session (needed for the paid review)" }),
      el("div", { class: "grid" }, field("Red-XAI Account email", input("s-email", { type: "email", autocomplete: "username" })), field("Password", input("s-pw", { type: "password", autocomplete: "current-password" })), field("Two-factor code", input("s-code", { inputmode: "numeric" }))),
      btn("Sign in", function () { return api("POST", "/api/login/session", { email: val("s-email"), password: document.getElementById("s-pw").value, code: val("s-code") }).then(function () { document.getElementById("s-pw").value = ""; toast("Session saved"); }); }, true),
      btn("Sign out", function () { return api("POST", "/api/logout", {}).then(function () { toast("Signed out"); refreshState(); }); }, true)));
    var code = el("div");
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Browser extensions" }),
      el("p", { class: "muted", text: "Show a code, then type it into the QuickLaunch extension. Extensions can upload, see status and start a RedX connect; they never see secrets." }),
      btn("Show pairing code", function () { return api("POST", "/api/pair/code", {}).then(function (r) { code.textContent = ""; code.appendChild(el("p", { class: "code", text: r.code })); code.appendChild(el("p", { class: "muted", text: "Valid for " + r.expiresIn + ", once. QuickLaunch address for the extension: " + location.origin })); }); }),
      btn("Unpair all", function () { return api("POST", "/api/pair/revoke-all", {}).then(function () { toast("All extensions unpaired"); }); }, true), code));
    var dv = el("div");
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Upload device" }),
      el("p", { class: "muted", text: "The store accepts uploads only from a registered device of your team. Register this computer once (session sign-in and a two-factor code)." }),
      field("Device name", input("d-name", { placeholder: "Josh's MacBook" })), field("Two-factor code", input("d-code", { inputmode: "numeric" })),
      btn("Check", function () { return api("GET", "/api/upload-device").then(function (d) { dv.textContent = ""; dv.appendChild(el("p", null, d.fingerprint + " · ", el("span", { class: "pill " + (d.registered ? "ok" : "warn"), text: d.registered == null ? "sign in to check" : d.registered ? "registered" : "not registered" }))); }); }, true),
      btn("Register this computer", function () { return api("POST", "/api/upload-device/register", { name: val("d-name"), code: val("d-code") }).then(function () { toast("Registered"); }); }), dv));
    var doc = el("div");
    root.appendChild(el("div", { class: "card" }, el("h3", { text: "Doctor" }), btn("Run checks", function () { return api("GET", "/api/doctor").then(function (l) { doc.textContent = ""; doc.appendChild(el("table", null, l.map(function (c) { return el("tr", null, el("td", null, el("span", { class: "pill " + (c.status === "ok" ? "ok" : c.status === "fail" ? "bad" : "warn"), text: c.status })), el("td", { text: c.name }), el("td", { class: "muted", text: c.detail })); }))); }); }, true), doc));
  }

  if (!TOKEN) {
    main.appendChild(el("div", { class: "card" }, el("h2", { text: "Open QuickLaunch from the app" }), el("p", { class: "muted", text: "This page needs the link QuickLaunch opens (it carries a one-time key). Run `quicklaunch ui` or open the QuickLaunch app." })));
    return;
  }
  refreshState().catch(function (e) { toast(e.message, true); });
  go((location.hash || "#dash").slice(1));
})();
