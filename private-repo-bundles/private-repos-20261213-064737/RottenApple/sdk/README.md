# Rotten Apple SDKs

Two kinds (docs/SDK_LEVELS.md):

* **In-app** (Go `sdk/go/rasdk`, JavaScript/TypeScript/Node `sdk/js`, C# `sdk/csharp`, Swift `sdk/swift`,
  Python `sdk/python`, C++17 header-only `sdk/cpp`): talk
  to the launcher that started the app. Newline-delimited JSON-RPC 2.0 over the Unix socket in
  `RA_LAUNCHER_SOCK`; the first call is `ra.hello {"token": $RA_LAUNCH_TOKEN}`. Only declared services
  that the team has unlocked, the review approved and the status ticket does not suspend answer;
  anything else is `-32001`. Crash reports, analytics and notifications are off until the person allows
  them (`-32003` / `-32007`). Core Pay answers `-32006` until a store is signed in and the launcher shows
  its purchase sheet.
* **Developer** (Go `sdk/go/radev`): ra-core's HTTP API with a profile token; a token with the
  full-access permission (`*`) is the Full Account key. Listings, products, review eligibility, test
  sessions (with `heartbeats: true` for the strict end rule), review kit, submit.

| SDK | Tested how | Command |
|---|---|---|
| Go rasdk | against a real launcher Host | `go test ./launcher -run GoSDK` |
| Go radev | against ra-core's real handler | `go test ./racore -run GoDeveloperSDK` |
| JS/TS | node against a real Host | `go test ./launcher -run JSSDK` (needs node) |
| C# | .NET 8 build + run against a real Host | `RA_DOTNET=… go test ./launcher -run CSharpSDK` |
| Swift | Swift 6.0.3 on Linux against a real Host; not yet on a Mac | `RA_SWIFT=… go test ./launcher -run SwiftSDK` |
| Python | python3 against a real Host | `go test ./launcher -run PythonSDK` |
| C++ | clang++ -std=c++17 against a real Host | `RA_CXX=… go test ./launcher -run CppSDK` |

Engines: Unity can copy `sdk/csharp/RottenApple.Sdk/Launcher.cs` (needs System.Text.Json); Godot .NET
references the project. Unreal uses the C++ header; GDScript speaks the protocol directly; a C ABI shim (`ra_call(const char *method, const char *params_json) -> char *result_json`,
`ra_free(char *)`, errors as `{"error":{"code":…,"message":…}}`) is specified here but **not built**.
