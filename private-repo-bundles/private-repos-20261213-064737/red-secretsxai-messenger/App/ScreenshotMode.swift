import Foundation
import RSXKit

/// App Store screenshot staging (Debug simulator builds only; Release builds compile this to no-ops).
/// Launch with:  -RSXScreenshotScene home|chat|full|files|read|pair|plus|plus-active
/// Seeds two demo chat entries (names only, no keys) and opens the requested screen.
enum ScreenshotMode {
    #if DEBUG
    static var scene: String? { UserDefaults.standard.string(forKey: "RSXScreenshotScene") }
    #else
    static var scene: String? { nil }
    #endif

    static let demoChatID = "demo-pair-alex"
    static var demoText: String? {
        scene == "full" ? "Dinner moved to 8. Door code is 4471. This one disappears after you read it." : nil
    }

    @MainActor static func apply(_ router: Router) {
        guard let s = scene else { return }
        let now = Date()
        GroupStore.save([
            Chat(pairID: demoChatID, displayName: "Alex", role: .inviter, tag: "demo", created: now.addingTimeInterval(-86_400 * 3)),
            Chat(pairID: "demo-pair-sam", displayName: "Sam", role: .joiner, tag: "demo", created: now.addingTimeInterval(-86_400 * 12)),
            Chat(pairID: "demo-pair-jordan", displayName: "Jordan", role: .inviter, tag: "demo", created: now.addingTimeInterval(-86_400 * 30)),
        ])
        router.reload()
        switch s {
        case "chat": router.path = [demoChatID]
        case "full": router.path = [demoChatID]; router.sheet = .composeFull(chat: demoChatID)
        case "files": router.path = [demoChatID]; router.sheet = .sendFiles(chat: demoChatID)
        case "read": router.sheet = .readQR(inboxFile: nil)
        case "pair": router.sheet = .pair
        case "plus", "plus-active": router.sheet = .plus
        default: break
        }
    }

    /// Demo items for the Send files screen (a voice memo, a photo and a folder).
    static func demoFiles(in dir: URL) -> [URL] {
        guard scene == "files" else { return [] }
        let fm = FileManager.default
        func make(_ name: String, _ bytes: Int) -> URL {
            let u = dir.appendingPathComponent(name)
            try? fm.createDirectory(at: u.deletingLastPathComponent(), withIntermediateDirectories: true)
            fm.createFile(atPath: u.path, contents: Data(count: bytes))
            return u
        }
        let memo = make("Voice memo.m4a", 21_000)
        let photo = make("Sunset.heic", 14_000)
        let folder = dir.appendingPathComponent("Plans", isDirectory: true)
        _ = make("Plans/Route.pdf", 6_000)
        _ = make("Plans/Notes.txt", 900)
        return [memo, photo, folder]
    }
}
