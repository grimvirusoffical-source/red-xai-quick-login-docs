// Pure platform helpers (unit-tested from tests/test_desktop_platform.py via node).
"use strict";
const path = require("path");

// Where the bundled uv lives. Packaged: <Resources>/uv/uv(.exe). Dev: vendor/<os>[/<arch>]/uv.
function uvPath({ platform, arch, packaged, resources, dir }) {
  const exe = platform === "win32" ? "uv.exe" : "uv";
  if (packaged) return path.join(resources, "uv", exe);
  if (platform === "darwin") return path.join(dir, "vendor", "mac", arch === "arm64" ? "arm64" : "x64", exe);
  return path.join(dir, "vendor", platform === "win32" ? "win" : "linux", exe);
}

// Which torch build to install.
//  - Windows/Linux: CUDA wheel matched to the GPU, else CPU wheel.
//  - macOS arm64 (Apple Silicon): default PyPI wheel, which includes the MPS (Metal) backend.
//  - macOS x64 (Intel): PyTorch stopped publishing Intel-mac wheels after 2.2.2, so pin that (MPS works on AMD GPUs, else CPU).
function torchPlan({ platform, arch, gpu, torch }) {
  if (platform === "darwin") {
    if (arch === "arm64") return { index: null, label: "mps", version: torch.version, vision: torch.vision, extra: [], expectedBytes: 0.5e9 };
    return { index: null, label: "mps-intel", version: "2.2.2", vision: "0.17.2", extra: ["numpy<2"], expectedBytes: 0.4e9 };
  }
  const index = gpu ? (gpu.computeCap >= 12 ? "cu128" : "cu126") : "cpu";
  return { index, label: index, version: torch.version, vision: torch.vision, extra: [], expectedBytes: index !== "cpu" ? 6.0e9 : 0.8e9 };
}

// Extra pip args for the AI-library install (llama-cpp-python prebuilt Metal wheels on Apple Silicon).
function reqsExtraArgs({ platform, arch }) {
  if (platform === "darwin" && arch === "arm64") return ["--extra-index-url", "https://abetlen.github.io/llama-cpp-python/whl/metal", "--index-strategy", "unsafe-best-match"];
  return [];
}

// macOS: if the llama-cpp-python wheel fails (e.g. the corrupt 0.3.35 Metal wheel), rebuild the pinned version from
// source with Metal. Returns null when the failure isn't a llama-cpp-python problem or we're not on macOS.
const LLAMA_MAC = "0.3.16";
function llamaSourceFallback({ platform, error }) {
  if (platform !== "darwin" || !/llama[-_]cpp/i.test(error || "")) return null;
  return { args: ["--no-binary", "llama-cpp-python", "--no-cache", `llama-cpp-python==${LLAMA_MAC}`],
           env: { CMAKE_ARGS: "-DGGML_METAL=on", FORCE_CMAKE: "1" } };
}

// Env for the backend process.
function backendEnv({ platform }) {
  const env = {};
  if (platform === "darwin") { env.PYTORCH_ENABLE_MPS_FALLBACK = "1"; env.PYTORCH_MPS_HIGH_WATERMARK_RATIO = "0.0"; }
  return env;
}

// Python must never write .pyc files into the app bundle: on macOS that breaks the bundle's code seal
// (codesign --verify --deep --strict fails with "a sealed resource is missing or invalid"). 0.5.1 points every
// Python child at a cache dir outside the bundle instead (~/Library/Caches on macOS, userData elsewhere).
function pycachePrefix({ platform, home, userData }) {
  if (platform === "darwin") return path.join(home, "Library", "Caches", "LumiAI", "pycache");
  return path.join(userData, "pycache");
}

// Env applied to process.env in main.js, so every Python child (bootstrap, backend, Lumi Connect,
// private browser) inherits it.
function pythonEnv(opts) {
  return { PYTHONPYCACHEPREFIX: pycachePrefix(opts) };
}

// User data must stay outside the .app. Resources is Contents/Resources, so the bundle is two levels up.
function dataInsideBundle(data, resources) {
  const bundle = path.resolve(resources, "..", "..");
  const rel = path.relative(bundle, path.resolve(data));
  return rel === "" || (rel !== ".." && !rel.startsWith(".." + path.sep) && !path.isAbsolute(rel));
}

// installed is "torchVision" from the ready marker, for example "2.7.1 0.22.1".
function torchSatisfied(installed, torch) {
  const parts = String(installed || "").trim().split(/\s+/);
  return parts.length >= 2 && parts[0] === torch.version && parts[1] === torch.vision;
}

module.exports = { uvPath, torchPlan, reqsExtraArgs, backendEnv, pycachePrefix, pythonEnv, llamaSourceFallback, LLAMA_MAC, dataInsideBundle, torchSatisfied };
