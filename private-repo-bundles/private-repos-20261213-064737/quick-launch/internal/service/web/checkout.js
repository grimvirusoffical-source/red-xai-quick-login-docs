// QuickLaunch checkout: checkout.html?plan=license_mega | ?product=review (and ?return=1&session_id=… after
// paying). The store makes the Stripe session; this page only renders Stripe's Payment Element.
import { mountCheckout } from "./checkout-engine.js";

var TOKEN = "";
try { TOKEN = sessionStorage.getItem("ql.token") || ""; } catch (e) { /* storage blocked, or the node tests */ }

async function call(method, path, body) {
  var o = { method: method, headers: { Authorization: "Bearer " + TOKEN } };
  if (body) { o.headers["Content-Type"] = "application/json"; o.body = JSON.stringify(body); }
  var r = await fetch(path, o);
  var d = await r.json().catch(function () { return {}; });
  if (r.status === 409 && d.error === "not_logged_in") throw new Error("Sign in to the store first (Settings → Red-XAI Account).");
  if (!r.ok) throw new Error(d.message || d.error || ("HTTP " + r.status));
  return d;
}

var INFO = {
  license_mega: { name: "Mega License", badge: "Rotten Apple · for pros", blurb: "Sold by the Rotten Apple store, bought right here in QuickLaunch.",
    features: ["Publish on the Rotten Apple store (teams up to 10)", "Custom or skipped launch splash", "Review decision within 3 days", "Unlocks Mega in QuickLaunch automatically"] },
  review: { name: "Paid Review", badge: "One time", blurb: "Skip the 15 test hours: one review of your build with a decision within 3 days.",
    features: ["A store reviewer tests your build", "Decision within 3 days", "One credit for your team, used on your next submit"] },
};

// Only what the store has on sale (the service already filters; this keeps the page honest too).
export function items(list) {
  return (list || []).filter(function (p) { return p && p.available !== false && typeof p.key === "string" && p.amountCents > 0; }).map(function (p) {
    var i = INFO[p.key] || {};
    return { key: p.key, name: i.name || p.name, amountCents: p.amountCents, currency: p.currency || "usd", period: p.period, badge: i.badge, blurb: i.blurb, features: i.features || [] };
  });
}

export var QL_THEME = {
  name: "QuickLaunch", logoSvg: '<img src="icon-128.png" alt="" width="40" height="40">', homeHref: "/", homeLabel: "Back to QuickLaunch",
  thanks: "Upgrade installed", pickTitle: "Buy from QuickLaunch",
  legal: "Sold by the Rotten Apple store (Red-XAI LLC). Questions: support@infected-nation.com",
  appearance: {
    theme: "night", labels: "above",
    variables: { colorPrimary: "#3d8bff", colorBackground: "#0b0b14", colorText: "#e8e6ff", colorTextSecondary: "#9a97c4", colorDanger: "#f87171",
      fontFamily: 'system-ui, -apple-system, "Segoe UI", sans-serif', borderRadius: "10px", spacingUnit: "4px", fontSizeBase: "15px" },
    rules: {
      ".Input": { border: "1px solid #2a2945", boxShadow: "none" },
      ".Input:focus": { border: "1px solid #3d8bff", boxShadow: "0 0 0 1px #3d8bff, 0 0 18px rgba(61,139,255,.45)" },
      ".Tab": { border: "1px solid #2a2945", backgroundColor: "#0b0b14" },
      ".Tab--selected": { border: "1px solid #8b5cf6", boxShadow: "0 0 0 1px #8b5cf6, 0 0 16px rgba(139,92,246,.45)" },
      ".Label": { color: "#9a97c4", textTransform: "uppercase", letterSpacing: ".08em", fontSize: "12px" },
    },
  },
};

var q = new URLSearchParams(typeof location === "undefined" ? "" : location.search); // importable by the tests
var preview = q.get("preview") === "1";
var backend = preview ? {
  load: async function () { return { publishableKey: "", items: items([{ key: "license_mega", period: "year", amountCents: 10000, available: true }, { key: "review", period: "once", amountCents: 1000, available: true }]) }; },
} : {
  load: async function () { var d = await call("GET", "/api/billing/offers"); return { publishableKey: d.publishableKey, items: items(d.items) }; },
  start: function (item, key) { return call("POST", "/api/billing/checkout", { item: item.key, idempotencyKey: key }); },
  status: function (s) { return call("GET", "/api/billing/status?session=" + encodeURIComponent(s)); },
};

if (typeof document !== "undefined") mountCheckout({ root: document.getElementById("root"), theme: QL_THEME, backend: backend, preview: preview,
  item: q.get("plan") || q.get("product") || "", returnPage: q.get("return") === "1", session: q.get("session_id") || "" });
