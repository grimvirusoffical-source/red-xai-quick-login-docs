# Platforms

A `.rarxai` package names the systems and chips it runs on in `platforms` (signed in the manifest).
One package targets one system: the entry point differs per system, so a macOS build and a Windows
build of the same app are two packages (two builds) of the same app id.

| System (`os`) | Chips (`arch`) | `entry.type` | `entry.path` | Launcher |
|---|---|---|---|---|
| `macos` | `arm64`, `x86_64` | `app-bundle` | `Payload/<Name>.app` | yes |
| `windows` | `x86_64` (also spelled `x64`/`amd64`), `arm64` | `exe` | `Payload/<Name>/<Name>.exe` (must end `.exe`) | yes (C# shell + Go launcher) |
| `android` | `arm64`, `x86_64`, `armv7` | `apk` | `Payload/<name>.apk` (must end `.apk`) | **no launcher yet**: store-side only |
| `ios` | `arm64` | `app-bundle` | `Payload/<Name>.app` | **no launcher yet**: store-side only |
| `web` | `any` | `web` (needs `runtime.kind: web`) | `Payload/<site>/index.html` (the start page) | yes, on every desktop launcher (web runtime) |

- Chip spellings: `x64`, `amd64` → `x86_64`; `aarch64` → `arm64` (`rarxai.NormArch`). The store and
  launcher compare canonical names, so QuickLaunch may write `windows-x64`. Android ABI names are
  accepted too: `arm64-v8a` → `arm64`, `armeabi-v7a` → `armv7`, `x86` (32-bit, Android only).
- Android entry, two accepted forms: canonical `entry.type: apk` naming the `.apk` file, or the folder
  form QuickLaunch (up to d0438bb) writes, `entry.type: app-bundle` naming `Payload/<package>` that
  holds exactly one `.apk` directly inside (checked at pack and at verify). `.aab` is not accepted:
  an App Bundle cannot be installed outside Google Play; pack `--android-format apk`.
- End to end: `RA_QL_E2E=1 scripts/ci.sh` (or `scripts/e2e-quicklaunch-android.sh`) builds QuickLaunch's
  CLI against this tree, builds and signs its Android sample, packs it and uploads it to a dev store.
- `hardware.gpu`: `none`, `metal`, `directx` or `vulkan`.
- A manifest that mixes systems needing different entry types (e.g. macOS + Windows) is refused:
  "package each system separately".

## Store

- Every build records its platforms as `os-arch` keys (`Build.platforms`, e.g. `windows-x86_64`).
- When a version is approved, the app's listing takes the live build's platforms (`platforms` in
  `GET /v1/catalog/apps` and `GET /v1/catalog/apps/{id}`). Apps approved before this was recorded show
  `macos-<arch>` from their listing archs.
- `GET /v1/catalog/apps?platform=windows` filters by system; `?platform=windows-x64` or
  `?platform=android-arm64` by system and chip. Unknown systems answer 400 `bad_platform`.
- Android and iOS packages are uploaded, scanned, reviewed and listed like any other. There is no
  Rotten Apple launcher for them yet, so installs happen outside the launcher (sideload/TestFlight etc.
  are not built); the listing says which systems a build is for.

## Launcher

- `Compatible` compares the host's `os` and canonical chip with the manifest; `CompatibleListing` uses
  the listing's `platforms` when present, so nobody buys a Windows-only app on a Mac or an
  Android-only app on Windows.
- A Windows entry (`exe`) is started directly; a macOS `.app` through `open` (on other systems, for
  development, its `Contents/MacOS` executable).

## Web runtime (HTML projects)

A `web` package is an HTML/JS/CSS project. Any desktop launcher (macOS, Windows) runs it:

- the verified, read-only install directory of the start page is served on a random loopback port under
  a random 128-bit path prefix; files only (no listings), no dot files, GET/HEAD only;
- every response has `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'
  'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self'; connect-src
  'self' https:; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'`, plus
  `nosniff`, `no-referrer`, `Cache-Control: no-store`;
- the page opens in an app window of Chrome, Edge or Chromium with its own profile in the app's data
  directory; the run ends when that window closes (the server stops with it);
- not yet: a bridge to the launcher services (Core Players, data link) for web apps, and a bundled
  browser engine (a computer without Chrome/Edge/Chromium cannot run web apps yet).

In the store a `web-any` app matches every desktop filter (`?platform=macos`, `?platform=windows-arm64`)
and no mobile one. The custom-domain design (docs/DOMAINS.md) builds on this runtime for websites.
