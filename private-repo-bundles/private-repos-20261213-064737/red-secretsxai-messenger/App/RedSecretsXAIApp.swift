import SwiftUI
import RSXKit

@main
struct RedSecretsXAIApp: App {
    @StateObject private var router = Router()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(router)
                .preferredColorScheme(.dark)
                .tint(Brand.red)
                .onOpenURL { router.handle($0) }   // custom scheme + universal links
                .onContinueUserActivity(NSUserActivityTypeBrowsingWeb) { a in
                    if let u = a.webpageURL { router.handle(u) }
                }
                .task { EmbeddedPythonQREncoder.shared.prepare() }
                .task { ScreenshotMode.apply(router) }
                .task { await PlusStore.shared.start() }   // subscription status + Transaction.updates listener
        }
    }
}

@MainActor
final class Router: ObservableObject {
    enum Sheet: Identifiable, Equatable {
        case pair, plus, readQR(inboxFile: String?), composeFull(chat: String), sendFiles(chat: String), lite(token: String), importFile(URL)
        var id: String {
            switch self {
            case .pair: return "pair"
            case .plus: return "plus"
            case .readQR(let f): return "qr-\(f ?? "")"
            case .composeFull(let c): return "full-\(c)"
            case .sendFiles(let c): return "files-\(c)"
            case .lite(let t): return "lite-\(t.prefix(16))"
            case .importFile(let u): return "file-\(u.lastPathComponent)"
            }
        }
    }
    @Published var sheet: Sheet?
    @Published var path: [String] = []
    @Published var chats: [Chat] = GroupStore.chats()

    func reload() { chats = GroupStore.chats() }

    func handle(_ url: URL) {
        if url.isFileURL { sheet = .importFile(url); return }
        switch AppRoute.parse(url) {
        case .composeFull(let c)?: sheet = .composeFull(chat: c)
        case .composeFiles(let c)?: sheet = .sendFiles(chat: c)
        case .readQRInbox(let f)?: sheet = .readQR(inboxFile: f)
        case .pair?: sheet = .pair
        case .readQR?: sheet = .readQR(inboxFile: nil)
        case .liteToken(let t)?: sheet = .lite(token: t)
        case .home?, nil: sheet = nil
        }
    }
}
