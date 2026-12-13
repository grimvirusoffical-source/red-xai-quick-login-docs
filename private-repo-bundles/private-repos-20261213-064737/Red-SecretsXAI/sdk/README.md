# Red-SecretsXAI SDKs (frozen ABI v2)

Thin bindings over `core/include/rsx.h` / `core/build/librsx.so`.  
On-disk formats: `docs/spec/`. GetMap setup hook: `docs/spec/`.

## Shared vectors

All runners consume `vectors/*.json` (same cases).

| SDK | Runner | Status (this box) |
|---|---|---|
| Python | `python3 sdk/python/run_vectors.py` | **PASS** (also package `redsecretsxai._librsx`) |
| C++17 | `sdk/cpp/build/run_vectors` | **PASS** |
| C# (.NET 8) | `dotnet run --project sdk/csharp` | **PASS** |
| Java 21 FFM | `java --enable-preview --enable-native-access=ALL-UNNAMED -cp sdk/java/out com.redsecretsxai.RunVectors` | **PASS** (preview FFM) |
| JS N-API | `node sdk/js/run_vectors.js` | **PASS** |
| JS WASM | `sdk/js/wasm/` | **Untested** (emsdk/emcc not installed) |

Env for fast Argon2 in tests: `RSX_ARGON2_M_KIB=32 RSX_ARGON2_T=1 RSX_ARGON2_P=1`.  
Optional: `RSX_ROOT`, `RSX_LIB`.

### Vector notes (ABI v2)
- `rsx1.json` / `rsx2.json` regenerated at **iters=200000**; runners open positives and reject negatives.
- `rsx3.json`: KXAI v2 session + 6 positives (0..140000) + 10 structural negatives; **no SKIPs**.
- RSX3 wire **ver byte = 4**; ver 3 rejected (`RSX_E_FORMAT`).

## GetMap setup callback

Each SDK exposes a first-time keymap prompt:

- **accept** → create/open KXAI via `rsx_session_open`
- **decline** → return null/None; **never** delete user files or `.Red_SecretXAI`

| SDK | Hook |
|---|---|
| Python | `rsx_keymap.get_map(on_setup_prompt=...)` / `setup_dialog_copy()` |
| C++ | `rsx::get_map_session(path, pw, []{ return true/false; })` |
| C# | `Native.GetMapSession(path, pw, () => true/false)` |
| Java | `Rsx.getMapSession(path, pw, () -> true/false)` |
| JS | `getMapSession(path, buf, () => true/false)` |

## Build cheat-sheet

```bash
# C++
cmake -S sdk/cpp -B sdk/cpp/build -G Ninja && cmake --build sdk/cpp/build

# C#
export PATH="$HOME/.dotnet:$PATH"
dotnet run -c Release --project sdk/csharp

# Java (Temurin 21+)
javac --enable-preview -source 21 -d sdk/java/out \
  sdk/java/src/main/java/com/redsecretsxai/*.java
java --enable-preview --enable-native-access=ALL-UNNAMED -cp sdk/java/out \
  com.redsecretsxai.RunVectors

# JS
cd sdk/js && npm install && npx node-gyp rebuild && node run_vectors.js
```
