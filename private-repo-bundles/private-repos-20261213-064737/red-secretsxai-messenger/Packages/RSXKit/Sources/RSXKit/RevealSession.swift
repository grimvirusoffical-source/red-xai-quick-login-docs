import Foundation

/// "Read RedXAI QR" timed reveal. Platform-neutral state machine; the iOS layer supplies the capture
/// monitor (sceneCaptureState / isCaptured), lifecycle hooks and the timer.
///
/// Guarantees this type enforces (unit tested):
///  * Nothing is decrypted unless the screen is not being recorded/mirrored at that moment.
///  * Capture state is re-checked after decrypting and before anything is shown.
///  * Any hide trigger, or the timer, runs one teardown path.
///  * After teardown: no observers, no timer, no decrypted content, no pending work. The next read needs
///    a new user tap (`begin`).
/// What it cannot do (iOS limits): stop screenshots (only detected afterwards), stop a second camera.
public enum RevealContent: Equatable {
    case text(String)
    case image([UInt8])   // PNG or other image bytes produced by the decrypt step
    case media(URL, MediaKind)   // a decrypted file in the reader's temp folder (photo, video, audio, PDF, text)
}

public enum MediaKind: String, Equatable {
    case image, video, audio, pdf, text, other

    public static func of(_ url: URL) -> MediaKind {
        switch url.pathExtension.lowercased() {
        case "jpg", "jpeg", "png", "heic", "heif", "gif", "webp", "tif", "tiff", "bmp": return .image
        case "mov", "mp4", "m4v", "3gp", "avi", "mkv": return .video
        case "m4a", "mp3", "aac", "wav", "aif", "aiff", "caf", "flac", "opus", "amr": return .audio
        case "pdf": return .pdf
        case "txt", "md", "csv", "json", "log", "rtf", "xml", "html", "htm": return .text
        default: return .other
        }
    }
}

public enum RevealPhase: Equatable {
    case idle
    case preflight
    case decrypting
    case revealing(secondsLeft: Int)
}

public enum RevealEnd: Equatable {
    case timerFinished
    case captureActive          // recording / mirroring / AirPlay / screen share
    case screenshotTaken        // after-the-fact notification
    case backgrounded
    case leftScreen
    case userClosed
    case failed(String)
}

public protocol CaptureMonitoring: AnyObject {
    /// True while the system reports the screen as recorded, mirrored or streamed.
    var isCaptured: Bool { get }
    /// Start delivering changes; must be balanced by stop().
    func start(onChange: @escaping (Bool) -> Void, onScreenshot: @escaping () -> Void)
    func stop()
}

public protocol RevealTicker: AnyObject {
    func start(every seconds: TimeInterval, _ tick: @escaping () -> Void)
    func stop()
}

public final class RevealSession {
    public static let defaultSeconds = 8

    public private(set) var phase: RevealPhase = .idle
    public private(set) var content: RevealContent?
    public private(set) var lastEnd: RevealEnd?
    public private(set) var activeObservers = 0
    public private(set) var activeTimers = 0

    public var onChange: ((RevealPhase, RevealContent?) -> Void)?
    public var onEnd: ((RevealEnd) -> Void)?
    /// Optional per-content reveal length (for example a video's duration). Clamped to 3...180 s.
    public var secondsFor: ((RevealContent) -> Int?)?

    private let capture: CaptureMonitoring
    private let ticker: RevealTicker
    private let seconds: Int
    private var generation = 0   // invalidates late callbacks from an earlier reveal

    public init(capture: CaptureMonitoring, ticker: RevealTicker, seconds: Int = RevealSession.defaultSeconds) {
        self.capture = capture
        self.ticker = ticker
        self.seconds = max(3, min(180, seconds))
    }

    /// User tapped "Read". `decrypt` runs only if preflight passes. It is synchronous by design so the
    /// decrypted value never outlives a teardown that happens during an await.
    public func begin(decrypt: () throws -> RevealContent) {
        guard phase == .idle else { return }
        generation += 1
        let gen = generation
        lastEnd = nil
        set(.preflight)
        capture.start(onChange: { [weak self] captured in
            guard let self = self, self.generation == gen, captured else { return }
            self.end(.captureActive)
        }, onScreenshot: { [weak self] in
            guard let self = self, self.generation == gen else { return }
            self.end(.screenshotTaken)
        })
        activeObservers += 1
        if capture.isCaptured { end(.captureActive); return }

        set(.decrypting)
        let value: RevealContent
        do { value = try decrypt() } catch {
            end(.failed((error as? RSXError)?.description ?? "Couldn't open that message."))
            return
        }
        guard phase == .decrypting, generation == gen else { return }   // torn down during decrypt
        if capture.isCaptured { end(.captureActive); return }             // re-check before first frame

        content = value
        var left = max(3, min(180, secondsFor?(value) ?? seconds))
        set(.revealing(secondsLeft: left))
        ticker.start(every: 1) { [weak self] in
            guard let self = self, self.generation == gen else { return }
            left -= 1
            if self.capture.isCaptured { self.end(.captureActive); return }
            if left <= 0 { self.end(.timerFinished) } else { self.set(.revealing(secondsLeft: left)) }
        }
        activeTimers += 1
    }

    // Hide triggers from the UI layer.
    public func appWillResignActive() { end(.backgrounded) }
    public func viewLeftScreen() { end(.leftScreen) }
    public func close() { end(.userClosed) }

    /// The single teardown path.
    public func end(_ why: RevealEnd) {
        guard phase != .idle else { return }
        generation += 1
        if activeTimers > 0 { ticker.stop(); activeTimers = 0 }
        if activeObservers > 0 { capture.stop(); activeObservers = 0 }
        if case .image(var bytes)? = content { RSX.wipe(&bytes) }
        content = nil
        lastEnd = why
        set(.idle)
        onEnd?(why)
    }

    private func set(_ p: RevealPhase) {
        phase = p
        onChange?(p, content)
    }
}
