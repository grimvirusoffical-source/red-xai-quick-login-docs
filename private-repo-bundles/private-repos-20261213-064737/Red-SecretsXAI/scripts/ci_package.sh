#!/usr/bin/env bash
# Build all dist/ packages from laid-out natives. Run from repo root on Linux x86_64.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
mkdir -p dist/python dist/js dist/csharp dist/java dist/cpp

# Prefer linux-x86_64 as default bundled lib for pure python fallback wheel
if [[ -f natives/linux-x86_64/librsx.so ]]; then
  mkdir -p redxai/_native
  python3 scripts/install_native.py natives/linux-x86_64/librsx.so redxai/_native/librsx.so  # atomic: never truncate a loaded .so in place
fi

# --- Python: platform-specific wheels via manual plat-name ---
python3 -m pip install -q build wheel setuptools 2>/dev/null || python3 -m pip install -q --break-system-packages build wheel setuptools
build_py_wheel() {
  local plat="$1" libsrc="$2" libname="$3"
  local tmp
  tmp="$(mktemp -d)"
  # stage package tree
  cp -a redxai "$tmp/redxai"
  cp -a redsecretsxai "$tmp/redsecretsxai" 2>/dev/null || true
  cp pyproject.toml "$tmp/" 2>/dev/null || true
  cp LICENSE "$tmp/" 2>/dev/null || true
  mkdir -p "$tmp/redxai/_native"
  rm -f "$tmp/redxai/_native"/librsx.* "$tmp/redxai/_native"/rsx.dll 2>/dev/null || true
  # keep only this platform's lib at package root for loader
  python3 "$ROOT/scripts/install_native.py" "$libsrc" "$tmp/redxai/_native/$libname"
  # also keep natives subdir copy
  local natdir
  natdir="$(basename "$(dirname "$libsrc")")"
  mkdir -p "$tmp/redxai/_native/$natdir"
  python3 "$ROOT/scripts/install_native.py" "$libsrc" "$tmp/redxai/_native/$natdir/$libname"
  (cd "$tmp" && python3 -m pip wheel . -w "$ROOT/dist/python" --no-deps -v) || \
  (cd "$tmp" && python3 -m build --wheel -o "$ROOT/dist/python")
  # retag wheel if pure py
  local whl
  whl="$(ls -t "$ROOT/dist/python"/red_xai_encrypt-*.whl | head -1)"
  if [[ -n "$whl" && "$plat" != "any" ]]; then
    python3 - << PY
from pathlib import Path
import subprocess, sys
whl = Path("$whl")
# use wheel pack/retag if available
try:
    from wheel.cli.tags import tags
except Exception:
    pass
# fallback: wheel tags CLI
r = subprocess.run([sys.executable, "-m", "wheel", "tags", "--platform-tag", "$plat", "--remove", str(whl)], capture_output=True, text=True)
print(r.stdout, r.stderr)
PY
  fi
  rm -rf "$tmp"
}

# sdist once
python3 -m build --sdist -o dist/python

# Per-platform wheels
[[ -f natives/linux-x86_64/librsx.so ]] && build_py_wheel manylinux_2_17_x86_64.manylinux2014_x86_64 natives/linux-x86_64/librsx.so librsx.so
[[ -f natives/linux-aarch64/librsx.so ]] && build_py_wheel manylinux_2_17_aarch64.manylinux2014_aarch64 natives/linux-aarch64/librsx.so librsx.so
[[ -f natives/darwin-x86_64/librsx.dylib ]] && build_py_wheel macosx_11_0_x86_64 natives/darwin-x86_64/librsx.dylib librsx.dylib
[[ -f natives/darwin-arm64/librsx.dylib ]] && build_py_wheel macosx_11_0_arm64 natives/darwin-arm64/librsx.dylib librsx.dylib
[[ -f natives/win-x86_64/librsx.dll ]] && build_py_wheel win_amd64 natives/win-x86_64/librsx.dll librsx.dll
[[ -f natives/win-arm64/librsx.dll ]] && build_py_wheel win_arm64 natives/win-arm64/librsx.dll librsx.dll

# --- npm ---
if [[ -d packages/npm ]]; then
  (cd packages/npm && npm install --omit=dev && npm pack --pack-destination "$ROOT/dist/js")
fi

# --- NuGet ---
if [[ -f packages/nuget/RedXAI.Encrypt/RedXAI.Encrypt.csproj ]]; then
  dotnet pack packages/nuget/RedXAI.Encrypt/RedXAI.Encrypt.csproj -c Release -o dist/csharp
fi

# --- Maven ---
if [[ -f packages/maven/pom.xml ]]; then
  if command -v mvn >/dev/null; then
    (cd packages/maven && mvn -q package && cp target/red-xai-encrypt-*.jar "$ROOT/dist/java/")
  else
    # manual jar (JDK 21+)
    JAVA_HOME="${JAVA_HOME:-}"
    mkdir -p packages/maven/target/classes
    find packages/maven/src/main/java -name '*.java' > /tmp/rxai_java_srcs.txt
    javac --enable-preview --release 21 -d packages/maven/target/classes @/tmp/rxai_java_srcs.txt
    cp -a packages/maven/src/main/resources/. packages/maven/target/classes/
    mkdir -p packages/maven/target/classes/META-INF/maven/com.redxai/red-xai-encrypt
    cp packages/maven/pom.xml packages/maven/target/classes/META-INF/maven/com.redxai/red-xai-encrypt/
    echo -e "version=0.3.1\ngroupId=com.redxai\nartifactId=red-xai-encrypt" \
      > packages/maven/target/classes/META-INF/maven/com.redxai/red-xai-encrypt/pom.properties
    (cd packages/maven/target/classes && jar cf ../red-xai-encrypt-0.3.1.jar .)
    cp packages/maven/target/red-xai-encrypt-0.3.1.jar dist/java/
  fi
fi

# --- C++ install tree ---
if [[ -d packages/cpp ]]; then
  cmake -S packages/cpp -B packages/cpp/build-ci \
    -DCMAKE_BUILD_TYPE=Release \
    -DCMAKE_INSTALL_PREFIX="$ROOT/dist/cpp/install" \
    -DRSX_ROOT="$ROOT/core"
  cmake --build packages/cpp/build-ci -j"$(nproc)"
  cmake --install packages/cpp/build-ci
  mkdir -p dist/cpp/ports
  cp -a ports/red-xai-encrypt dist/cpp/ports/ 2>/dev/null || true
  cp packages/cpp/README.md dist/cpp/ 2>/dev/null || true
fi

echo "Package build complete:"
find dist -type f | sort
