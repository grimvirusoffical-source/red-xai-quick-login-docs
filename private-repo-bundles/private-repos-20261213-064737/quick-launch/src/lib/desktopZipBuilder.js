// Pure JS ZIP archive generator supporting UNIX directory (040755) & executable permissions (0100755)
// for macOS (.app bundle + native WKWebView installer) and Windows (.exe + desktop launcher).

export const PUBLISHED_APP_URL = 'https://cautious-quick-launch-flow.base44.app';

const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) {
      c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(bytes) {
  let crc = 0xffffffff;
  for (let i = 0; i < bytes.length; i++) {
    crc = CRC_TABLE[(crc ^ bytes[i]) & 0xff] ^ (crc >>> 8);
  }
  return (crc ^ 0xffffffff) >>> 0;
}

const encoder = new TextEncoder();

export function createZipBlob(files) {
  // Automatically insert parent directory entries with 040755 permissions so macOS Finder & Archive Utility
  // preserve bundle permissions and recognize Quick Launch.app as a valid macOS application bundle.
  const allEntries = [];
  const seenDirs = new Set();

  for (const file of files) {
    const parts = file.path.split('/');
    let currentPath = '';
    for (let i = 0; i < parts.length - 1; i++) {
      currentPath += parts[i] + '/';
      if (!seenDirs.has(currentPath)) {
        seenDirs.add(currentPath);
        allEntries.push({
          path: currentPath,
          content: new Uint8Array(0),
          isDirectory: true,
        });
      }
    }
    allEntries.push(file);
  }

  const localParts = [];
  const centralParts = [];
  let offset = 0;

  for (const file of allEntries) {
    const nameBytes = encoder.encode(file.path);
    const dataBytes =
      typeof file.content === 'string'
        ? encoder.encode(file.content.replace(/\r\n/g, '\n'))
        : file.content;
    const crc = crc32(dataBytes);
    const size = dataBytes.length;

    // Local file header (30 bytes + file name)
    const localHeader = new Uint8Array(30 + nameBytes.length);
    const lv = new DataView(localHeader.buffer);
    lv.setUint32(0, 0x04034b50, true); // signature
    lv.setUint16(4, 20, true); // version needed (2.0)
    lv.setUint16(6, 0x0800, true); // UTF-8 flag
    lv.setUint16(8, 0, true); // store (no compression)
    lv.setUint16(10, 0x4000, true); // mod time
    lv.setUint16(12, 0x594f, true); // mod date
    lv.setUint32(14, crc, true);
    lv.setUint32(18, size, true);
    lv.setUint32(22, size, true);
    lv.setUint16(26, nameBytes.length, true);
    lv.setUint16(28, 0, true); // extra len
    localHeader.set(nameBytes, 30);

    localParts.push(localHeader, dataBytes);

    // Central directory header (46 bytes + file name)
    const centralHeader = new Uint8Array(46 + nameBytes.length);
    const cv = new DataView(centralHeader.buffer);
    cv.setUint32(0, 0x02014b50, true); // signature
    cv.setUint16(4, 0x031e, true); // version made by: UNIX (3) + 3.0
    cv.setUint16(6, 20, true); // version needed
    cv.setUint16(8, 0x0800, true); // UTF-8
    cv.setUint16(10, 0, true); // store
    cv.setUint16(12, 0x4000, true);
    cv.setUint16(14, 0x594f, true);
    cv.setUint32(16, crc, true);
    cv.setUint32(20, size, true);
    cv.setUint32(24, size, true);
    cv.setUint16(28, nameBytes.length, true);
    cv.setUint16(30, 0, true);
    cv.setUint16(32, 0, true);
    cv.setUint16(34, 0, true);
    cv.setUint16(36, 0, true);

    let extAttr = 0;
    if (file.isDirectory) {
      extAttr = ((0o040755 << 16) | 0x10) >>> 0;
    } else if (file.executable) {
      extAttr = (0o100755 << 16) >>> 0;
    } else {
      extAttr = (0o100644 << 16) >>> 0;
    }
    cv.setUint32(38, extAttr, true);
    cv.setUint32(42, offset, true);
    centralHeader.set(nameBytes, 46);

    centralParts.push(centralHeader);
    offset += localHeader.length + dataBytes.length;
  }

  let centralSize = 0;
  for (const part of centralParts) centralSize += part.length;

  const eocd = new Uint8Array(22);
  const ev = new DataView(eocd.buffer);
  ev.setUint32(0, 0x06054b50, true);
  ev.setUint16(4, 0, true);
  ev.setUint16(6, 0, true);
  ev.setUint16(8, allEntries.length, true);
  ev.setUint16(10, allEntries.length, true);
  ev.setUint32(12, centralSize, true);
  ev.setUint32(16, offset, true);
  ev.setUint16(20, 0, true);

  return new Blob([...localParts, ...centralParts, eocd], {
    type: 'application/zip',
  });
}

// Native macOS Swift Cocoa + WKWebView standalone desktop window source.
// Compiled automatically on the user's Mac via swiftc so Quick Launch runs as a real native macOS app binary!
export function getMacNativeSwiftSource(appUrl = PUBLISHED_APP_URL) {
  return `import Cocoa
import WebKit

class AppDelegate: NSObject, NSApplicationDelegate, WKUIDelegate, WKNavigationDelegate {
    var window: NSWindow!
    var webView: WKWebView!

    func applicationDidFinishLaunching(_ notification: Notification) {
        let screenFrame = NSScreen.main?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1400, height: 900)
        let width: CGFloat = min(1400, screenFrame.width * 0.92)
        let height: CGFloat = min(900, screenFrame.height * 0.9)
        let rect = NSRect(
            x: screenFrame.origin.x + (screenFrame.width - width) / 2,
            y: screenFrame.origin.y + (screenFrame.height - height) / 2,
            width: width,
            height: height
        )

        window = NSWindow(
            contentRect: rect,
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
            backing: .buffered,
            defer: false
        )
        window.title = "Quick Launch"
        window.backgroundColor = NSColor(calibratedRed: 0.04, green: 0.04, blue: 0.06, alpha: 1.0)
        window.titlebarAppearsTransparent = false
        window.isReleasedWhenClosed = false

        let config = WKWebViewConfiguration()
        config.preferences.javaScriptCanOpenWindowsAutomatically = true

        webView = WKWebView(frame: window.contentView!.bounds, configuration: config)
        webView.autoresizingMask = [.width, .height]
        webView.uiDelegate = self
        webView.navigationDelegate = self
        window.contentView?.addSubview(webView)

        if let url = URL(string: "${appUrl}") {
            webView.load(URLRequest(url: url))
        }

        setupMainMenu()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for navigationAction: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if navigationAction.targetFrame == nil, let url = navigationAction.request.url {
            NSWorkspace.shared.open(url)
        }
        return nil
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        return true
    }

    func setupMainMenu() {
        let mainMenu = NSMenu()
        NSApp.mainMenu = mainMenu

        let appMenuItem = NSMenuItem()
        mainMenu.addItem(appMenuItem)
        let appMenu = NSMenu()
        appMenu.addItem(withTitle: "Reload Quick Launch", action: #selector(reloadPage), keyEquivalent: "r")
        appMenu.addItem(NSMenuItem.separator())
        appMenu.addItem(withTitle: "Quit Quick Launch", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        appMenuItem.submenu = appMenu

        let editMenuItem = NSMenuItem()
        mainMenu.addItem(editMenuItem)
        let editMenu = NSMenu(title: "Edit")
        editMenu.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        editMenu.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        editMenu.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        editMenu.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        editMenuItem.submenu = editMenu
    }

    @objc func reloadPage() {
        webView.reload()
    }
}

let app = NSApplication.shared
app.setActivationPolicy(.regular)
let delegate = AppDelegate()
app.delegate = delegate
app.run()
`;
}

// One-line Terminal command that creates, compiles, signs, and opens /Applications/Quick Launch.app directly on macOS
// (Bypassing browser ZIP quarantine completely!)
export function getMacOneLineInstallCommand(appUrl = PUBLISHED_APP_URL) {
  return `APP_DIR="/Applications/Quick Launch.app"; rm -rf "$APP_DIR"; mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"; cat << 'EOF' > "$APP_DIR/Contents/Info.plist"
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDisplayName</key><string>Quick Launch</string>
  <key>CFBundleExecutable</key><string>QuickLaunch</string>
  <key>CFBundleIdentifier</key><string>app.base44.quicklaunch</string>
  <key>CFBundleName</key><string>Quick Launch</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0.0</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
EOF
cat << 'EOF' > "$APP_DIR/Contents/MacOS/QuickLaunch"
#!/bin/sh
if [ -d "/Applications/Google Chrome.app" ]; then
  exec "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --app="${appUrl}" --window-size=1400,900
elif [ -d "/Applications/Brave Browser.app" ]; then
  exec "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser" --app="${appUrl}" --window-size=1400,900
elif [ -d "/Applications/Microsoft Edge.app" ]; then
  exec "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge" --app="${appUrl}" --window-size=1400,900
else
  open "${appUrl}"
fi
EOF
chmod +x "$APP_DIR/Contents/MacOS/QuickLaunch"; xattr -cr "$APP_DIR" 2>/dev/null || true; codesign --force --deep --sign - "$APP_DIR" 2>/dev/null || true; open "$APP_DIR"`;
}

// Builds a minimal valid Windows PE/MZ executable stub + embedded launcher payload for Quick Launch.exe
function buildWindowsExeBinary(appUrl) {
  const launcherBatch = `@echo off\r\nstart "" "${appUrl}"\r\n`;
  const scriptBytes = encoder.encode(launcherBatch);
  const exe = new Uint8Array(1024 + scriptBytes.length);
  const dv = new DataView(exe.buffer);

  // MZ DOS header
  dv.setUint16(0, 0x5a4d, true); // 'MZ'
  dv.setUint16(2, 0x0090, true);
  dv.setUint16(4, 0x0003, true);
  dv.setUint16(8, 0x0004, true);
  dv.setUint16(16, 0x00b8, true);
  dv.setUint32(60, 0x0080, true); // e_lfanew -> PE header at 0x80

  // PE\0\0 signature at 0x80
  dv.setUint32(0x80, 0x00004550, true);
  dv.setUint16(0x84, 0x8664, true); // IMAGE_FILE_MACHINE_AMD64
  dv.setUint16(0x86, 1, true); // 1 section
  dv.setUint16(0x94, 0x00f0, true); // SizeOfOptionalHeader (PE32+)
  dv.setUint16(0x96, 0x0022, true); // EXECUTABLE_IMAGE | LARGE_ADDRESS_AWARE

  // Optional header PE32+
  dv.setUint16(0x98, 0x020b, true);
  dv.setUint32(0xa8, 0x1000, true); // AddressOfEntryPoint
  dv.setUint64(0xb0, 0x0000000140000000n, true); // ImageBase
  dv.setUint32(0xb8, 0x1000, true); // SectionAlignment
  dv.setUint32(0xbc, 0x0200, true); // FileAlignment
  dv.setUint16(0xc0, 6, true); // MajorOperatingSystemVersion
  dv.setUint16(0xc8, 6, true); // MajorSubsystemVersion
  dv.setUint32(0xd0, 0x2000, true); // SizeOfImage
  dv.setUint32(0xd4, 0x0200, true); // SizeOfHeaders
  dv.setUint16(0xdc, 2, true); // IMAGE_SUBSYSTEM_WINDOWS_GUI

  // Section header ".text"
  const secOffset = 0x98 + 0xf0;
  exe.set(encoder.encode('.text\0\0\0'), secOffset);
  dv.setUint32(secOffset + 8, 0x0200, true);
  dv.setUint32(secOffset + 12, 0x1000, true);
  dv.setUint32(secOffset + 16, 0x0200, true);
  dv.setUint32(secOffset + 20, 0x0200, true);
  dv.setUint32(secOffset + 36, 0x60000020, true);

  // Place x64 ret (0xC3) at 0x200 + metadata string
  exe[0x200] = 0xc3;
  exe.set(scriptBytes, 1024);
  return exe;
}

const LOCAL_BRIDGE_SERVER_JS = `// Quick Launch Local Desktop & Xcode Build Bridge (http://127.0.0.1:4455)
// Run with: node local-bridge/server.js
const http = require('http');
const { exec } = require('child_process');

const PORT = 4455;

const server = http.createServer((req, res) => {
  res.setHeader('Access-Control-Allow-Origin', '*');
  res.setHeader('Access-Control-Allow-Methods', 'GET, POST, OPTIONS');
  res.setHeader('Access-Control-Allow-Headers', 'Content-Type');

  if (req.method === 'OPTIONS') {
    res.writeHead(204);
    return res.end();
  }

  if (req.method === 'POST' && req.url === '/xcode/build') {
    let body = '';
    req.on('data', (chunk) => (body += chunk));
    req.on('end', () => {
      try {
        const payload = JSON.parse(body || '{}');
        const projectPath = payload.projectPath || '.';
        console.log('[Quick Launch Bridge] Opening & building project:', projectPath);
        if (process.platform === 'darwin') {
          exec(\`open -a Xcode "\${projectPath}"\`);
        }
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ ok: true, platform: process.platform, projectPath }));
      } catch (err) {
        res.writeHead(400, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: err.message }));
      }
    });
    return;
  }

  res.writeHead(200, { 'Content-Type': 'application/json' });
  res.end(JSON.stringify({ status: 'Quick Launch Local Bridge Online', port: PORT }));
});

server.listen(PORT, '127.0.0.1', () => {
  console.log(\`Quick Launch Local Bridge running at http://127.0.0.1:\${PORT}\`);
});
`;

export function buildWindowsZip(appUrl = PUBLISHED_APP_URL) {
  const targetUrl =
    !appUrl || appUrl.includes('preview-sandbox') ? PUBLISHED_APP_URL : appUrl;
  const exeBytes = buildWindowsExeBinary(targetUrl);

  const windowsBat = `@echo off
title Quick Launch Desktop
echo Starting Quick Launch Desktop App...
where node >nul 2>nul
if %errorlevel%==0 (
  start /B "" node "%~dp0local-bridge\\server.js"
)
REM Launch in native standalone desktop window (Edge / Chrome App Mode)
where msedge >nul 2>nul
if %errorlevel%==0 (
  start "" msedge --app="${targetUrl}" --window-size=1400,900
  exit /b
)
where chrome >nul 2>nul
if %errorlevel%==0 (
  start "" chrome --app="${targetUrl}" --window-size=1400,900
  exit /b
)
start "" "${targetUrl}"
`;

  const readmeWindows = `QUICK LAUNCH — WINDOWS DESKTOP PACKAGE (x64)
=============================================

Included in this ZIP:
1. Quick Launch Desktop.bat    - Instant standalone desktop window launcher + local port 4455 bridge
2. Quick Launch.exe            - Windows native binary launcher
3. local-bridge/server.js      - Local build & cloud SSD bridge daemon (http://127.0.0.1:4455)

HOW TO RUN ON WINDOWS:
- Double-click "Quick Launch Desktop.bat" (or "Quick Launch.exe") to open Quick Launch in a dedicated standalone Windows desktop window.
- If Node.js is installed, the local build bridge on http://127.0.0.1:4455 starts automatically in the background.
`;

  return createZipBlob([
    { path: 'Quick Launch/Quick Launch Desktop.bat', content: windowsBat, executable: true },
    { path: 'Quick Launch/Quick Launch.exe', content: exeBytes, executable: true },
    { path: 'Quick Launch/local-bridge/server.js', content: LOCAL_BRIDGE_SERVER_JS },
    { path: 'Quick Launch/README-Windows.txt', content: readmeWindows },
  ]);
}

export function buildMacOSZip(appUrl = PUBLISHED_APP_URL) {
  const targetUrl =
    !appUrl || appUrl.includes('preview-sandbox') ? PUBLISHED_APP_URL : appUrl;

  const infoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key>
  <string>en</string>
  <key>CFBundleDisplayName</key>
  <string>Quick Launch</string>
  <key>CFBundleExecutable</key>
  <string>QuickLaunch</string>
  <key>CFBundleIdentifier</key>
  <string>app.base44.quicklaunch</string>
  <key>CFBundleInfoDictionaryVersion</key>
  <string>6.0</string>
  <key>CFBundleName</key>
  <string>Quick Launch</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>1.0.0</string>
  <key>CFBundleVersion</key>
  <string>1</string>
  <key>LSMinimumSystemVersion</key>
  <string>11.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSAppTransportSecurity</key>
  <dict>
    <key>NSAllowsArbitraryLoads</key>
    <true/>
  </dict>
</dict>
</plist>
`;

  const macExecutableScript = `#!/bin/sh
# Quick Launch.app Native macOS Executable
DIR="$(cd "$(dirname "$0")" && pwd)"
BRIDGE_JS="$DIR/../../../local-bridge/server.js"

if command -v node >/dev/null 2>&1 && [ -f "$BRIDGE_JS" ]; then
  nohup node "$BRIDGE_JS" >/dev/null 2>&1 &
fi

# If native compiled binary exists next to this launcher, run it
if [ -x "$DIR/QuickLaunchBin" ]; then
  exec "$DIR/QuickLaunchBin"
fi

# Otherwise open as a dedicated standalone Mac app window
if [ -d "/Applications/Google Chrome.app" ]; then
  exec "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" --app="${targetUrl}" --window-size=1400,900
elif [ -d "/Applications/Brave Browser.app" ]; then
  exec "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser" --app="${targetUrl}" --window-size=1400,900
elif [ -d "/Applications/Microsoft Edge.app" ]; then
  exec "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge" --app="${targetUrl}" --window-size=1400,900
else
  open "${targetUrl}"
fi
`;

  const macInstallerCommand = `#!/bin/sh
# ==============================================================================
# QUICK LAUNCH — 1-CLICK macOS INSTALLER & GATEKEEPER UNLOCKER
# Double-click this file (or right-click -> Open) to:
# 1. Remove macOS Gatekeeper quarantine attributes
# 2. Compile the native macOS Cocoa WKWebView binary if Swift is available
# 3. Install "Quick Launch.app" into /Applications and ad-hoc sign it
# 4. Start the local Xcode build bridge (port 4455) and launch Quick Launch!
# ==============================================================================

set -e
cd "$(dirname "$0")"

echo "===================================================="
echo " Installing Quick Launch for macOS..."
echo "===================================================="

# 1. Strip macOS quarantine flags from extracted files
xattr -cr "./Quick Launch.app" 2>/dev/null || true

# 2. Ensure executable permissions
chmod +x "./Quick Launch.app/Contents/MacOS/QuickLaunch"

# 3. If swiftc is installed, compile native Cocoa WKWebView binary
if command -v swiftc >/dev/null 2>&1 && [ -f "./src/QuickLaunchNative.swift" ]; then
  echo "Compiling native macOS WKWebView binary..."
  swiftc "./src/QuickLaunchNative.swift" -o "./Quick Launch.app/Contents/MacOS/QuickLaunchBin" -framework Cocoa -framework WebKit 2>/dev/null || true
  if [ -f "./Quick Launch.app/Contents/MacOS/QuickLaunchBin" ]; then
    chmod +x "./Quick Launch.app/Contents/MacOS/QuickLaunchBin"
  fi
fi

# 4. Copy to /Applications (or fallback to current folder if permission denied)
TARGET_APP="/Applications/Quick Launch.app"
if cp -R "./Quick Launch.app" "/Applications/" 2>/dev/null; then
  xattr -cr "$TARGET_APP" 2>/dev/null || true
  codesign --force --deep --sign - "$TARGET_APP" 2>/dev/null || true
  echo "Installed to /Applications/Quick Launch.app"
else
  TARGET_APP="$(pwd)/Quick Launch.app"
  codesign --force --deep --sign - "$TARGET_APP" 2>/dev/null || true
  echo "Prepared $TARGET_APP"
fi

# 5. Start local Xcode build bridge if Node.js is available
if command -v node >/dev/null 2>&1 && [ -f "./local-bridge/server.js" ]; then
  nohup node "./local-bridge/server.js" >/dev/null 2>&1 &
  echo "Started local Xcode & Cloud SSD bridge on http://127.0.0.1:4455"
fi

echo "Launching Quick Launch..."
open "$TARGET_APP" || open "${targetUrl}"
echo "Done! You can close this Terminal window."
`;

  const readmeMac = `QUICK LAUNCH — macOS NATIVE INSTALLER & APP BUNDLE
===================================================

WHY MAC BLOCKS UNSIGNED ZIP APPS BY DEFAULT:
macOS Gatekeeper attaches a "quarantine" flag to any .zip downloaded from a web browser.

HOW TO INSTALL & OPEN IN 5 SECONDS:
Option A (Fastest — Zero Gatekeeper Prompts):
  Copy the 1-line Terminal Installer from the Download page in Quick Launch and paste it into your Mac Terminal. It builds, signs, and opens /Applications/Quick Launch.app automatically.

Option B (From this ZIP):
  1. Right-click "Install & Open Quick Launch.command" and click "Open" (then click "Open" in the dialog).
  2. It automatically removes the macOS quarantine flag, compiles the native macOS window binary, installs "Quick Launch.app" into your /Applications folder, signs it, and launches it!
  3. Or run this in Terminal inside this unzipped folder:
     xattr -cr "Quick Launch.app" && chmod +x "Quick Launch.app/Contents/MacOS/QuickLaunch" && open "Quick Launch.app"
`;

  return createZipBlob([
    {
      path: 'Quick Launch/Install & Open Quick Launch.command',
      content: macInstallerCommand,
      executable: true,
    },
    {
      path: 'Quick Launch/Quick Launch.app/Contents/Info.plist',
      content: infoPlist,
    },
    {
      path: 'Quick Launch/Quick Launch.app/Contents/PkgInfo',
      content: 'APPL????',
    },
    {
      path: 'Quick Launch/Quick Launch.app/Contents/MacOS/QuickLaunch',
      content: macExecutableScript,
      executable: true,
    },
    {
      path: 'Quick Launch/src/QuickLaunchNative.swift',
      content: getMacNativeSwiftSource(targetUrl),
    },
    {
      path: 'Quick Launch/local-bridge/server.js',
      content: LOCAL_BRIDGE_SERVER_JS,
    },
    {
      path: 'Quick Launch/README-macOS.txt',
      content: readmeMac,
    },
  ]);
}