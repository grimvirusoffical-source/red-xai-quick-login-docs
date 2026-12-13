import UIKit
import Messages
import SwiftUI
import RSXKit

/// The Red-SecretsXAI button in Messages. Hosts a SwiftUI drawer. Lite runs here; Full sealing is
/// handed to the app (Argon2id 256 MiB + the QR engine don't fit the drawer's memory budget).
final class MessagesViewController: MSMessagesAppViewController {
    private let model = DrawerModel()
    private var host: UIHostingController<AnyView>?

    override func viewDidLoad() {
        super.viewDidLoad()
        model.controller = self
        let h = UIHostingController(rootView: AnyView(DrawerView().environmentObject(model).preferredColorScheme(.dark).tint(Brand.red)))
        addChild(h)
        h.view.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(h.view)
        NSLayoutConstraint.activate([
            h.view.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            h.view.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            h.view.topAnchor.constraint(equalTo: view.topAnchor),
            h.view.bottomAnchor.constraint(equalTo: view.bottomAnchor),
        ])
        h.didMove(toParent: self)
        host = h
    }

    override func willBecomeActive(with conversation: MSConversation) {
        model.conversation = conversation
        model.refresh()
        if let m = conversation.selectedMessage { model.selected(m) }
    }

    override func didSelect(_ message: MSMessage, conversation: MSConversation) {
        model.conversation = conversation
        model.selected(message)
    }

    // Every way the drawer stops being on screen ends a reveal and stops all checks.
    override func willResignActive(with conversation: MSConversation) { hideNow() }
    override func didResignActive(with conversation: MSConversation) { hideNow() }
    override func willTransition(to presentationStyle: MSMessagesAppPresentationStyle) {
        if presentationStyle == .compact { hideNow() }
    }
    override func viewWillDisappear(_ animated: Bool) { super.viewWillDisappear(animated); hideNow() }
    private func hideNow() { NotificationCenter.default.post(name: .rsxmHideNow, object: nil) }

    func openApp(_ route: AppRoute) {
        extensionContext?.open(route.url, completionHandler: nil)
    }

    func expand() { if presentationStyle != .expanded { requestPresentationStyle(.expanded) } }
}

@MainActor
final class DrawerModel: ObservableObject {
    weak var controller: MessagesViewController?
    var conversation: MSConversation?
    @Published var chats: [Chat] = []
    @Published var chatID: String?
    @Published var incoming: Incoming?
    @Published var status: String?
    @Published var pending: [GroupStore.OutboxBatch] = []

    enum Incoming: Identifiable { case lite(String)
        var id: String { if case .lite(let t) = self { return t } ; return "" } }

    private let defaults = UserDefaults(suiteName: AppConfig.appGroup)
    private var convoKey: String? {
        guard let c = conversation else { return nil }
        let ids = ([c.localParticipantIdentifier] + c.remoteParticipantIdentifiers).map(\.uuidString).sorted()
        return "chatFor." + RSX.sha256(Array(ids.joined(separator: ",").utf8)).prefix(8).map { String(format: "%02x", $0) }.joined()
    }

    func refresh() {
        chats = GroupStore.chats()
        pending = GroupStore.pendingBatches()
        if let k = convoKey, let id = defaults?.string(forKey: k), chats.contains(where: { $0.pairID == id }) { chatID = id }
        else if chats.count == 1 { chatID = chats[0].pairID }
    }

    func choose(_ id: String) {
        chatID = id
        if let k = convoKey { defaults?.set(id, forKey: k) }
    }

    var chat: Chat? { chats.first { $0.pairID == chatID } }

    func selected(_ m: MSMessage) {
        guard let u = m.url, case .lite(let t)? = PortalLink.parse(u) else { return }
        incoming = .lite(t)
        controller?.expand()
    }

    // MARK: Lite send
    func sendLite(_ text: String, asSMS: Bool) {
        guard let chat, let convo = conversation else { status = "Pick a chat first."; return }
        do {
            var st = GroupStore.liteState(chat.pairID)
            let blob = try ChatKeys.lite(chat).seal(text, state: &st)
            GroupStore.saveLiteState(st, chat.pairID)
            let token = LiteToken.encode(blob: blob, tag: chat.tag)
            let link = PortalLink.lite(token).url
            if asSMS || convo.remoteParticipantIdentifiers.isEmpty {
                // SMS/RCS: plain text carrying the token link; opens the app via the portal.
                convo.insertText("Red-SecretsXAI message: \(link.absoluteString)") { [weak self] e in self?.report(e, ok: "Ready. Tap send.") }
            } else {
                let layout = MSMessageTemplateLayout()
                layout.caption = "Red-SecretsXAI"
                layout.subcaption = "Lite message. Tap to read."
                layout.image = UIImage(named: "Bubble")
                let msg = MSMessage(session: MSSession())
                msg.layout = layout
                msg.url = link
                msg.summaryText = "Red-SecretsXAI message"
                convo.insert(msg) { [weak self] e in self?.report(e, ok: "Ready. Tap send.") }
            }
            controller?.requestPresentationStyle(.compact)
        } catch {
            status = (error as? RSXError)?.description ?? error.localizedDescription
        }
    }

    // MARK: Full QR
    func composeFullInApp() {
        guard let chat else { status = "Pick a chat first."; return }
        controller?.openApp(.composeFull(chat: chat.pairID))
    }

    func composeFilesInApp() {
        guard let chat else { status = "Pick a chat first."; return }
        controller?.openApp(.composeFiles(chat: chat.pairID))
    }

    /// Adds every image/file of a prepared batch to the message field (ciphertext only).
    func sendBatch(_ b: GroupStore.OutboxBatch) {
        guard let convo = conversation else { return }
        final class Counter { var left: Int; init(_ n: Int) { left = n } }
        let counter = Counter(b.items.count)
        for (i, url) in b.items.enumerated() {
            let name = url.pathExtension.lowercased() == "png"
                ? (b.items.count == 1 ? "Red-SecretsXAI.png" : String(format: "Red-SecretsXAI_%02d.png", i + 1))
                : url.lastPathComponent
            convo.insertAttachment(url, withAlternateFilename: name) { [weak self] e in
                Task { @MainActor in
                    guard let self else { return }
                    counter.left -= 1
                    if let e { self.status = "Couldn't add it to the chat: \(e.localizedDescription)" }
                    else if counter.left == 0 {
                        try? FileManager.default.removeItem(at: b.folder)
                        self.status = b.items.count == 1 ? "Ready. Tap send." : "\(b.items.count) items ready. Tap send."
                        self.pending = GroupStore.pendingBatches()
                    }
                }
            }
        }
    }

    // MARK: Read
    func openLite(_ token: String) throws -> RevealContent {
        guard let t = LiteToken.decode(token) else { throw RSXError.notRedSecret }
        guard let c = GroupStore.chats().first(where: { $0.tag == t.tag }) else {
            throw RSXError.invalid("This message is for a chat that isn't paired on this phone.")
        }
        var st = GroupStore.liteState(c.pairID)
        let o = try ChatKeys.lite(c).open(t.blob, state: &st)
        GroupStore.saveLiteState(st, c.pairID)
        return .text((o.fromMe ? "You" : c.displayName) + ": " + o.text)
    }

    /// Read RedXAI QR from pasted original PNG(s). A single text QR opens here when there's enough
    /// memory; files, multi-image sets and low-memory cases go to the app via the shared Inbox
    /// (ciphertext only).
    func readPastedQR() -> [UInt8]? {
        let pngs = UIPasteboard.general.data(forPasteboardType: "public.png", inItemSet: nil) ?? []
        guard !pngs.isEmpty else {
            status = "Tap and hold the QR image in the chat, choose Copy, then tap this again."; return nil
        }
        if pngs.count == 1, ChatKeys.canRunFullHere {
            let png = Array(pngs[0])
            if let blob = try? RedXQR.decode(png: png), case .text? = FilePackage.classify(blob) { return png }
        }
        let batch = GroupStore.newInboxBatch()
        for (i, d) in pngs.enumerated() {
            try? d.write(to: batch.appendingPathComponent(String(format: "qr_%04d.png", i)), options: [.atomic, .completeFileProtection])
        }
        controller?.openApp(.readQRInbox(file: batch.lastPathComponent))
        return nil
    }

    func openFull(_ png: [UInt8]) throws -> RevealContent {
        guard let chat else { throw RSXError.invalid("Pick a chat first.") }
        let s = try ChatKeys.openSession(chat)
        defer { s.close() }
        return .text("\(chat.displayName): " + (try FullMessage.openQR(png, session: s)))
    }

    nonisolated private func report(_ e: Error?, ok: String) {
        let msg = e.map { "Couldn't add it to the chat: \($0.localizedDescription)" } ?? ok
        Task { @MainActor in self.status = msg }
    }
}
