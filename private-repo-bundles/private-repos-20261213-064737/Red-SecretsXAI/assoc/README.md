# OS file associations for `.Red_SecretXAI`

| OS | Files |
|----|-------|
| Windows | `windows-associate.reg` — edit InstallDir, then double-click / `reg import` |
| macOS | Merge `macos-Info.plist.snippet` into your app bundle; ship `assets/red_x.icns` |
| Linux | Install `linux-redsecretsxai.xml` into `~/.local/share/mime/packages/`, run `update-mime-database`; install `linux-redsecretsxai.desktop` into `~/.local/share/applications/`; copy `assets/red_x.png` to icons as `redsecretsxai.png` |

Icons live in `/assets/` (`red_x.ico`, `red_x.icns`, `red_x.png`, sized PNGs).
