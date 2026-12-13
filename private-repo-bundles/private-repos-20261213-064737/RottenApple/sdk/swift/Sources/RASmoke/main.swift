import Foundation
import RottenAppleSDK

func fail(_ m: String) -> Never { FileHandle.standardError.write(("FAIL " + m + "\n").data(using: .utf8)!); exit(1) }
func expect(_ code: LauncherErrorCode, _ what: String, _ f: () async throws -> Any) async {
    do { _ = try await f(); fail(what + ": no error") } catch let e as LauncherError {
        if e.code != code.rawValue { fail(what + ": \(e)") }
    } catch { fail(what + ": \(error)") }
}

let env = ProcessInfo.processInfo.environment
await expect(.badToken, "bad token") { try await Launcher.dial(path: env["RA_LAUNCHER_SOCK"]!, token: "wrong") }
let l: Launcher
do { l = try await Launcher.connect() } catch { fail("connect: \(error)") }
if l.hello["app"] as? String != "com.acme.hosted" { fail("hello \(l.hello)") }
do {
    if try await l.setting("difficulty") != "easy" { fail("setting") }
    try await l.setSetting("difficulty", "hard")
    if try await l.setting("difficulty") != "hard" { fail("setting after set") }
    if try await l.requestNotifications() { fail("notifications on by default") }
} catch { fail("\(error)") }
await expect(.refused, "notify while off") { try await l.notify(id: "n1", title: "Hi", body: "x") }
await expect(.notDeclared, "undeclared player") { try await l.player() }
await expect(.notAvailable, "purchase without store") { try await l.purchase("coins.100") }
l.close()
print("SWIFT SDK OK")
