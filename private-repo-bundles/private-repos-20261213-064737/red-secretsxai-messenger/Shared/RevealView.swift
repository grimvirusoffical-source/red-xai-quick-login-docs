import SwiftUI
import UIKit
import AVFoundation
import PDFKit
import RSXKit

/// "Read RedXAI QR" reveal for text and media. Tap to read -> capture checks -> decrypt -> short
/// reveal -> fully idle. Media (photo, video, audio, PDF, text file) is shown inside the same secure
/// canvas, under the same rules; videos and audio get their own length (up to 3 minutes).
@MainActor
final class RevealModel: ObservableObject {
    @Published var phase: RevealPhase = .idle
    @Published var text: String = ""
    @Published var media: MediaItem?
    @Published var endMessage: String?
    @Published var shielded = true
    @Published var total = AppConfig.revealSeconds
    weak var window: UIWindow? { didSet { monitor.window = window } }

    struct MediaItem: Equatable { let url: URL; let kind: MediaKind }

    private lazy var monitor = SystemCaptureMonitor(window: nil) { [weak self] in
        MainActor.assumeIsolated { self?.session.appWillResignActive() }
    }
    lazy var session: RevealSession = {
        let s = RevealSession(capture: monitor, ticker: MainThreadTicker(), seconds: AppConfig.revealSeconds)
        s.secondsFor = { content in
            guard case .media(let url, let kind) = content, kind == .video || kind == .audio else { return nil }
            let d = CMTimeGetSeconds(AVURLAsset(url: url).duration)   // sync, local file
            return d.isFinite ? Int(d.rounded(.up)) + 1 : nil
        }
        s.onChange = { [weak self] phase, content in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.apply(content)
                if case .revealing(let left) = phase, case .decrypting = self.phase { self.total = left }
                self.phase = phase
            }
        }
        s.onEnd = { [weak self] why in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.text = ""
                self.media = nil
                switch why {
                case .timerFinished, .userClosed, .leftScreen: self.endMessage = nil
                case .captureActive: self.endMessage = "Screen recording or mirroring is on. Turn it off, then tap Read again."
                case .screenshotTaken: self.endMessage = "A screenshot was taken, so it was hidden. Delete that screenshot from Photos."
                case .backgrounded: self.endMessage = "Hidden when you left the app."
                case .failed(let m): self.endMessage = m
                }
            }
        }
        return s
    }()

    private func apply(_ content: RevealContent?) {
        switch content {
        case .text(let t)?: text = t; media = nil
        case .media(let u, let k)?: text = ""; media = MediaItem(url: u, kind: k)
        default: text = ""; media = nil
        }
    }

    func read(_ decrypt: () throws -> RevealContent) {
        endMessage = nil
        session.begin(decrypt: decrypt)
    }
}

struct RevealView: View {
    let title: String
    let decrypt: () throws -> RevealContent
    @StateObject private var model = RevealModel()
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        VStack(spacing: 14) {
            if case .revealing(let left) = model.phase {
                Group {
                    if let m = model.media {
                        SecureMedia(item: m, shielded: $model.shielded).frame(maxWidth: .infinity, minHeight: 260)
                    } else {
                        SecureText(text: model.text, shielded: $model.shielded).frame(maxWidth: .infinity, minHeight: 120)
                    }
                }
                .padding(12)
                .background(RoundedRectangle(cornerRadius: 12).fill(Color.black))
                HStack {
                    ProgressView(value: Double(left), total: Double(max(model.total, left))).tint(.red)
                    Text("\(left)s").monospacedDigit().foregroundStyle(.secondary)
                    Button("Hide") { model.session.close() }
                }
                if !model.shielded {
                    Text("Screenshot shield isn't available on this iOS version. Recording checks are still on.")
                        .font(.footnote).foregroundStyle(.secondary)
                }
            } else {
                Button {
                    model.read(decrypt)
                } label: {
                    Label(title, systemImage: "eye").frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent).tint(.red)
                .disabled(model.phase != .idle)
                if let m = model.endMessage { Text(m).font(.footnote).foregroundStyle(.secondary) }
                Text("Shown briefly (\(AppConfig.revealSeconds) s, or a clip's length). Hidden if the screen is recorded, mirrored, screenshotted, or you leave.")
                    .font(.caption2).foregroundStyle(.secondary)
            }
        }
        .background(WindowReader { model.window = $0 })
        .onDisappear { model.session.viewLeftScreen() }
        .onChange(of: scenePhase) { _, p in if p != .active { model.session.appWillResignActive() } }
        .onReceive(NotificationCenter.default.publisher(for: .rsxmHideNow)) { _ in model.session.viewLeftScreen() }
    }
}

extension Notification.Name {
    /// Posted by the Messages drawer when it collapses, resigns or disappears.
    static let rsxmHideNow = Notification.Name("rsxm.hide-now")
}

private func pin(_ v: UIView, to c: UIView) {
    v.translatesAutoresizingMaskIntoConstraints = false
    c.addSubview(v)
    NSLayoutConstraint.activate([
        v.leadingAnchor.constraint(equalTo: c.leadingAnchor), v.trailingAnchor.constraint(equalTo: c.trailingAnchor),
        v.topAnchor.constraint(equalTo: c.topAnchor), v.bottomAnchor.constraint(equalTo: c.bottomAnchor),
    ])
}

/// Text rendered inside SecureCanvasView; not selectable, not copyable.
struct SecureText: UIViewRepresentable {
    let text: String
    @Binding var shielded: Bool

    func makeUIView(context: Context) -> SecureCanvasView {
        let v = SecureCanvasView()
        let label = UILabel()
        label.numberOfLines = 0
        label.textColor = .white
        label.font = .preferredFont(forTextStyle: .body)
        label.adjustsFontForContentSizeCategory = true
        label.translatesAutoresizingMaskIntoConstraints = false
        label.tag = 7
        v.contentView.addSubview(label)
        NSLayoutConstraint.activate([
            label.leadingAnchor.constraint(equalTo: v.contentView.leadingAnchor),
            label.trailingAnchor.constraint(equalTo: v.contentView.trailingAnchor),
            label.topAnchor.constraint(equalTo: v.contentView.topAnchor),
        ])
        let s = v.isShielded
        Task { @MainActor in shielded = s }
        return v
    }

    func updateUIView(_ v: SecureCanvasView, context: Context) {
        (v.contentView.viewWithTag(7) as? UILabel)?.text = text
    }

    static func dismantleUIView(_ v: SecureCanvasView, coordinator: ()) {
        (v.contentView.viewWithTag(7) as? UILabel)?.text = nil
    }
}

final class PlayerView: UIView {
    override class var layerClass: AnyClass { AVPlayerLayer.self }
    var playerLayer: AVPlayerLayer { layer as! AVPlayerLayer }
}

/// Photo / video / audio / PDF / text file inside the secure canvas. Nothing here can be selected,
/// copied, shared or saved; export is a separate, explicit action in the reader.
struct SecureMedia: UIViewRepresentable {
    let item: RevealModel.MediaItem
    @Binding var shielded: Bool

    final class Coordinator { var player: AVPlayer? }
    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeUIView(context: Context) -> SecureCanvasView {
        let v = SecureCanvasView()
        let c = v.contentView
        switch item.kind {
        case .image:
            let iv = UIImageView(image: UIImage(contentsOfFile: item.url.path))
            iv.contentMode = .scaleAspectFit
            pin(iv, to: c)
        case .video, .audio:
            let pv = PlayerView()
            let player = AVPlayer(url: item.url)
            player.preventsDisplaySleepDuringVideoPlayback = true
            pv.playerLayer.player = player
            pv.playerLayer.videoGravity = .resizeAspect
            pin(pv, to: c)
            if item.kind == .audio {
                let l = UILabel(); l.text = "♪ " + item.url.lastPathComponent; l.textColor = .white; l.textAlignment = .center
                pin(l, to: c)
            }
            context.coordinator.player = player
            player.play()
        case .pdf:
            let pdf = PDFView()
            pdf.autoScales = true
            pdf.document = PDFDocument(url: item.url)
            pdf.isUserInteractionEnabled = true
            pin(pdf, to: c)
        case .text:
            let tv = UITextView()
            tv.isEditable = false; tv.isSelectable = false
            tv.backgroundColor = .clear; tv.textColor = .white
            tv.font = .preferredFont(forTextStyle: .body)
            let d = (try? Data(contentsOf: item.url, options: .alwaysMapped)) ?? Data()
            tv.text = String(decoding: d.prefix(512 * 1024), as: UTF8.self)
            pin(tv, to: c)
        case .other:
            let l = UILabel()
            l.numberOfLines = 0; l.textColor = .white; l.textAlignment = .center
            l.text = item.url.lastPathComponent + "\n\nNo preview for this type. Use Save to open it in another app."
            pin(l, to: c)
        }
        let s = v.isShielded
        Task { @MainActor in shielded = s }
        return v
    }

    func updateUIView(_ v: SecureCanvasView, context: Context) {}

    static func dismantleUIView(_ v: SecureCanvasView, coordinator: Coordinator) {
        coordinator.player?.pause()
        coordinator.player?.replaceCurrentItem(with: nil)
        coordinator.player = nil
        v.contentView.subviews.forEach { $0.removeFromSuperview() }
    }
}

struct WindowReader: UIViewRepresentable {
    let onWindow: (UIWindow?) -> Void
    func makeUIView(context: Context) -> ReaderView { ReaderView(onWindow) }
    func updateUIView(_ uiView: ReaderView, context: Context) {}
    final class ReaderView: UIView {
        let cb: (UIWindow?) -> Void
        init(_ cb: @escaping (UIWindow?) -> Void) { self.cb = cb; super.init(frame: .zero); isUserInteractionEnabled = false }
        required init?(coder: NSCoder) { fatalError() }
        override func didMoveToWindow() { super.didMoveToWindow(); cb(window) }
    }
}

/// Neutral styling shared by both targets.
enum Brand {
    static let red = Color(red: 0.86, green: 0.07, blue: 0.12)
}
