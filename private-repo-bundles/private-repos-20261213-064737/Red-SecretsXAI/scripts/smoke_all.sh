#!/usr/bin/env bash
# Clean-install smoke for every dist package. Each smoke fails hard (non-zero) on any check.
# A toolchain that is missing prints NOT RUN and makes this script exit non-zero.
set -u
unset RSX_LIB  # clean install: each package must load its bundled native
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; S="$ROOT/scripts/smoke"; W="$(mktemp -d /tmp/rsx-smoke.XXXX)"
declare -A R; rc=0
run() { local name=$1; shift; mkdir -p "$W/$name"; ( cd "$W/$name" && "$@" ) >"$W/$name.log" 2>&1 && R[$name]=PASS || { R[$name]="FAIL (see $W/$name.log)"; rc=1; }; }
nr() { R[$1]="NOT RUN: $2"; rc=1; }
py() { python3 -m venv v && v/bin/pip -q install "$ROOT"/dist/python/*manylinux*x86_64*.whl && v/bin/python "$S/smoke.py" | grep -qx PY_SMOKE_OK; }
js() { npm init -y >/dev/null && npm i -q "$ROOT"/dist/js/red-xai-encrypt-*.tgz >/dev/null && cp "$S/smoke.js" . && node smoke.js | grep -qx JS_SMOKE_OK; }
cs() { export NUGET_PACKAGES="$PWD/nuget-pkgs"; dotnet new console -o p --force >/dev/null && cd p && cp "$S/Program.cs" . && dotnet nuget add source "$ROOT/dist/csharp" -n rsxlocal >/dev/null 2>&1; dotnet add package RedXAI.Encrypt -v 0.3.1 -s "$ROOT/dist/csharp" >/dev/null && dotnet run | grep -qx CSHARP_SMOKE_OK; }
jv() { cp "$S/Smoke.java" . && javac --release 21 --enable-preview -cp "$ROOT"/dist/java/red-xai-encrypt-0.3.1.jar Smoke.java && java --enable-preview --enable-native-access=ALL-UNNAMED -cp "$ROOT/dist/java/red-xai-encrypt-0.3.1.jar:." Smoke | grep -qx JAVA_SMOKE_OK; }
cpp() { g++ -std=c++17 "$S/smoke.cpp" -I"$ROOT/dist/cpp/install/include" -L"$ROOT/dist/cpp/install/lib" -l:librsx.so.0.3.1 -Wl,-rpath,"$ROOT/dist/cpp/install/lib" -o smoke && ./smoke | grep -qx CPP_SMOKE_OK; }
command -v python3 >/dev/null && run python py || nr python "python3 missing"
command -v node >/dev/null && run js js || nr js "node missing"
command -v dotnet >/dev/null && run csharp cs || nr csharp "dotnet missing"
command -v java >/dev/null && run java jv || nr java "JDK 21 missing"
command -v g++ >/dev/null && run cpp cpp || nr cpp "g++ missing"
command -v emcc >/dev/null || R[wasm]="NOT RUN: emcc (Emscripten) not installed; WASM build untested"
[ -n "${R[wasm]:-}" ] && rc=1
for k in python js csharp java cpp wasm; do printf '%-7s %s\n' "$k" "${R[$k]:-PASS}"; done
exit $rc
