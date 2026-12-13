import SwiftUI
import RSXKit

struct RootView: View {
    @EnvironmentObject var router: Router
    @ObservedObject private var plus = PlusStore.shared

    var body: some View {
        NavigationStack(path: $router.path) {
            List {
                Section {
                    Button { router.sheet = .pair } label: { Label("Pair with someone", systemImage: "person.2.badge.key") }
                    Button { router.sheet = .readQR(inboxFile: nil) } label: { Label("Read RedXAI QR", systemImage: "qrcode.viewfinder") }
                }
                Section {
                    Button { router.sheet = .plus } label: {
                        HStack {
                            Label("Red Secrets Plus", systemImage: "crown")
                            Spacer()
                            Text(plus.isPlus ? "Active" : "No ads").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    .accessibilityIdentifier("home.plus")
                }
                Section("Chats") {
                    if router.chats.isEmpty {
                        Text("No chats yet. Pair in person, then open Messages and tap the Red-SecretsXAI button.")
                            .font(.footnote).foregroundStyle(.secondary)
                    }
                    ForEach(router.chats) { chat in
                        NavigationLink(value: chat.pairID) {
                            VStack(alignment: .leading) {
                                Text(chat.displayName)
                                Text("Paired \(chat.created.formatted(date: .abbreviated, time: .omitted))")
                                    .font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                if !plus.isPlus {
                    Section { AdBannerView { router.sheet = .plus } }
                }
                Section("How it works") {
                    Text("Lite: short text, sealed with per-message keys. Works in iMessage and as an SMS text.")
                    Text("Full QR: sealed with your pair key and sent as a red-X QR image. iMessage only, because MMS shrinks images.")
                    Text("Files and folders (photos, videos, audio, documents): sealed with your pair key and sent as red-X QR images or one sealed file.")
                    Text("Read RedXAI QR shows a message for \(AppConfig.revealSeconds) seconds, and hides it if the screen is recorded, mirrored or screenshotted.")
                }
                .font(.footnote).foregroundStyle(.secondary)
            }
            .navigationTitle("Red-SecretsXAI")
            .navigationDestination(for: String.self) { id in
                if let chat = router.chats.first(where: { $0.pairID == id }) { ChatDetailView(chat: chat) }
            }
        }
        .sheet(item: $router.sheet, onDismiss: { router.reload() }) { s in
            NavigationStack {
                switch s {
                case .pair: PairView()
                case .plus: PaywallView()
                case .readQR(let f): OpenView(inboxBatch: f)
                case .sendFiles(let c): SendFilesView(chatID: c)
                case .composeFull(let c): ComposeFullView(chatID: c)
                case .lite(let t): LiteReadView(token: t)
                case .importFile(let u): ImportFileView(url: u)
                }
            }
            .environmentObject(router)
        }
    }
}

struct ChatDetailView: View {
    let chat: Chat
    @EnvironmentObject var router: Router
    @State private var confirmRemove = false

    var body: some View {
        List {
            Section {
                Button { router.sheet = .composeFull(chat: chat.pairID) } label: { Label("Write a Full QR message", systemImage: "qrcode") }
                Button { router.sheet = .sendFiles(chat: chat.pairID) } label: { Label("Send files or folders", systemImage: "folder.badge.plus") }
                Button { router.sheet = .readQR(inboxFile: nil) } label: { Label("Read RedXAI QR", systemImage: "eye") }
            }
            Section("Key") {
                LabeledContent("Role", value: chat.role == .inviter ? "You invited" : "You joined")
                LabeledContent("Lite", value: "Per-message keys")
                LabeledContent("Full", value: "Pair keymap + red-X QR")
            }
            Section {
                Button("Remove this chat's keys", role: .destructive) { confirmRemove = true }
            }
        }
        .navigationTitle(chat.displayName)
        .confirmationDialog("Remove keys for \(chat.displayName)? You'll need to pair again.", isPresented: $confirmRemove, titleVisibility: .visible) {
            Button("Remove", role: .destructive) {
                Vault.remove(chat.pairID)
                try? FileManager.default.removeItem(at: GroupStore.portDir(chat.pairID).deletingLastPathComponent())
                try? FileManager.default.removeItem(atPath: GroupStore.pinPath(chat.pairID))
                GroupStore.save(GroupStore.chats().filter { $0.pairID != chat.pairID })
                router.reload()
            }
        }
    }
}
