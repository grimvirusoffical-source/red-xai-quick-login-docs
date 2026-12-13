// Builds the engine for each target and packages the desktop app around it.
// usage: node scripts/package.js [linux-x64 darwin-x64 darwin-arm64 win32-x64]
// Unsigned builds; macOS signing/notarisation and Windows Authenticode run in CI
// only when the signing secrets exist (see .github/workflows/desktop.yml).
"use strict";
const { execFileSync } = require("child_process");
const path = require("path");
const fs = require("fs");
const { packager } = require("@electron/packager");

const root = path.join(__dirname, "..");
const repo = path.join(root, "..");
const out = path.join(root, "out");
const goarch = { x64: "amd64", arm64: "arm64" };
const goos = { linux: "linux", darwin: "darwin", win32: "windows" };

// The build number (CFBundleVersion on macOS): QL_BUILD_NUMBER, else the commit count of this
// checkout (scripts/build-number.sh), else 1. The .rarxai packages carry the same number.
function buildNumber() {
  if (process.env.QL_BUILD_NUMBER) return String(process.env.QL_BUILD_NUMBER);
  try {
    return execFileSync("bash", [path.join(repo, "scripts", "build-number.sh")], { encoding: "utf8" }).trim() || "1";
  } catch (e) {
    return "1";
  }
}

async function one(target) {
  const [platform, arch] = target.split("-");
  const stage = path.join(out, "engine-" + target);
  fs.rmSync(stage, { recursive: true, force: true });
  fs.mkdirSync(stage, { recursive: true });
  const exe = platform === "win32" ? "quicklaunch.exe" : "quicklaunch";
  execFileSync("go", ["build", "-trimpath", "-ldflags", "-s -w -X quicklaunch/internal/engine.BuildNumber=" + buildNumber(), "-o", path.join(stage, exe), "./cmd/quicklaunch"], {
    cwd: repo, stdio: "inherit",
    env: Object.assign({}, process.env, { GOOS: goos[platform], GOARCH: goarch[arch], CGO_ENABLED: "0" }),
  });
  // extraResource copies the folder as resources/engine
  const engineDir = path.join(stage, "engine");
  fs.mkdirSync(engineDir);
  fs.renameSync(path.join(stage, exe), path.join(engineDir, exe));
  const opts = {
    dir: root, out, platform, arch, overwrite: true, asar: true,
    name: "QuickLaunch", executableName: platform === "linux" ? "quicklaunch-desktop" : "QuickLaunch",
    appBundleId: "com.grimvirus.quicklaunch", appCategoryType: "public.app-category.developer-tools",
    icon: path.join(root, "build", platform === "darwin" ? "icon.icns" : platform === "win32" ? "icon.ico" : "icon.png"),
    extraResource: [engineDir],
    ignore: [/^\/out($|\/)/, /^\/test($|\/)/, /^\/scripts($|\/)/, /^\/node_modules\/\.cache/],
    prune: true, quiet: true, buildVersion: buildNumber(),
    appCopyright: "© Red-XAI LLC. All rights reserved.",
    // applied by rcedit (Windows, or wine); see below
    win32metadata: { CompanyName: "Red-XAI LLC", ProductName: "QuickLaunch", FileDescription: "QuickLaunch", OriginalFilename: "QuickLaunch.exe" },
  };
  if (platform === "win32" && process.platform !== "win32" && !process.env.WINE_OK) {
    // rcedit (exe icon and version info) needs Windows or wine; the CI job on windows-latest sets them
    // (CompanyName "Red-XAI LLC" and the copyright are then set only by the windows-latest CI job)
    delete opts.icon;
    opts.win32metadata = undefined;
  }
  const [dir] = await packager(opts);
  return dir;
}

(async () => {
  const targets = process.argv.slice(2).length ? process.argv.slice(2) : [process.platform + "-" + process.arch];
  for (const t of targets) {
    const d = await one(t);
    console.log("packaged", t, "->", path.relative(root, d));
  }
})().catch((e) => { console.error(e.message || e); process.exit(1); });
