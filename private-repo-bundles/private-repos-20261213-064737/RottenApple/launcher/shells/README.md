# Launcher shells

The launcher's logic and its whole UI are in Go and web assets (`launcher/*.go`, `launcher/ui/`), and are
tested on Linux. A **shell** is the thin native window around that UI:

| Shell | Status |
|---|---|
| `linux/` (`ra-launcher ui` opens Chrome `--app`) | Compiles and cross-compiles; development shell only. The Chrome tests exercise the UI pages through headless Chrome, not the `--app` window |
| `macos/` Swift + WKWebView | Written to spec; compiled by the manual `platforms` workflow on `macos-latest` (arm64), which has not been run yet. Never run |
| `windows/` C# + WebView2 | `RottenAppleLauncher.csproj` (.NET 8). Compiles with the .NET 8 SDK (checked on Linux with Windows targeting, and in the `platforms` workflow). Never run |

What every shell does, and nothing more:

1. Start `ra-launcher ui --no-open` as a child process and read the one-time `http://127.0.0.1:PORT/enter?t=…` URL
   from its first stdout line that starts with `launcher UI:`.
2. Open a borderless window that loads that URL (the page draws the close-corner / minimize / full screen /
   settings rail itself, see `ui/chrome.html`).
3. Inject `window.RAShell = { close(), minimize(), toggleFullscreen() }` before the page loads; these are the only
   native powers the page gets. The page calls them only when no app has claimed the window signal, or after the
   user chose "Force it".
4. Register the `rottenapple://` scheme and, when a link arrives, call `RAOpenLink("<link>")` in the library page.
   The page then asks the person to confirm. The shell never installs anything itself.
5. Show JavaScript `confirm()`/`alert()` dialogs natively (WKWebView and WebView2 both need code for that).
6. Keep a drag region (the header, `-webkit-app-region: drag` where supported; AppKit uses
   `isMovableByWindowBackground`).
7. Apple notarization of the launcher is optional (D2); packages are verified by the launcher's own signing chain.

Icons: `icons/` (`rotten-apple.icns`, `rotten-apple.ico`, 1024 px PNG).
