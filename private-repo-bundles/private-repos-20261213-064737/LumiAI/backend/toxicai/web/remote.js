/* Settings → Remote access. One Connect action. The tunnel token never comes back from the server. */
"use strict";
(function () {
  const status = $("#cfStatus");
  if (!status) return;

  function render(s) {
    if (!s) return;
    if (document.activeElement !== $("#cfHost") && !$("#cfHost").value) $("#cfHost").value = s.hostname || "";
    if (document.activeElement !== $("#cfTeam") && !$("#cfTeam").value) $("#cfTeam").value = s.team || "";
    if (document.activeElement !== $("#cfAud") && !$("#cfAud").value) $("#cfAud").value = s.aud || "";
    if (document.activeElement !== $("#cfEmail") && !$("#cfEmail").value) $("#cfEmail").value = s.email || "";
    let line = s.status || "Not connected";
    if (s.private_window) line += " A private window is open.";
    status.textContent = line;
  }

  async function loadRemote() {
    try { render(await api("/api/remote")); }
    catch (e) { if (status && !status.textContent) status.textContent = e.message; }
  }
  window.loadRemote = loadRemote;

  $("#cfConnect").onclick = async () => {
    $("#cfConnect").disabled = true;
    status.textContent = "Waiting for Cloudflare sign-in";
    try {
      await jsonPost("/api/remote/connect", {
        hostname: $("#cfHost").value.trim(),
        team: $("#cfTeam").value.trim(),
        aud: $("#cfAud").value.trim(),
        email: $("#cfEmail").value.trim(),
      });
    } catch (e) { status.textContent = e.message; }
    finally { $("#cfConnect").disabled = false; loadRemote(); }
  };

  const prev = window.lumiTab;
  window.lumiTab = tab => { prev?.(tab); if (tab === "settings") loadRemote(); };
  loadRemote();
  setInterval(loadRemote, 2000);
})();
