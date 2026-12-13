// Applied before first paint. Dark (night) mode is the default; the choice is kept on this computer.
(function () {
  var t = "dark";
  try { t = localStorage.getItem("ql.theme") || "dark"; } catch (e) {}
  var eff = t === "system" ? (matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark") : t;
  document.documentElement.setAttribute("data-theme", eff);
  document.documentElement.setAttribute("data-theme-choice", t);
})();
