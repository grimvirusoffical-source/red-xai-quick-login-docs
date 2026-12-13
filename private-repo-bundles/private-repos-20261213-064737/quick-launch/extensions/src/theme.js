// Night (dark) theme by default. The choice is cached in localStorage for first paint and kept in
// storage.local; popup.js keeps the two in step.
(function () {
  var t = "dark";
  try { t = localStorage.getItem("ql.theme") || "dark"; } catch (e) {}
  var eff = t === "system" ? (matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark") : t;
  document.documentElement.setAttribute("data-theme", eff);
})();
