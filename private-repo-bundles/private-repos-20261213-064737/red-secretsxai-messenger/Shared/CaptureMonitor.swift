import UIKit
import RSXKit

/// iOS capture signals for RevealSession. Registered only while a reveal is in progress.
///  - Recording / mirroring / AirPlay / screen share: UITraitCollection.sceneCaptureState (iOS 17+),
///    plus UIScreen.capturedDidChangeNotification as a second signal.
///  - Screenshots: userDidTakeScreenshotNotification (arrives after the screenshot is saved).
///  - Backgrounding (app and Messages drawer host).
final class SystemCaptureMonitor: CaptureMonitoring {
    weak var window: UIWindow?
    private var tokens: [NSObjectProtocol] = []
    private var registration: UITraitChangeRegistration?
    private let onBackground: () -> Void

    init(window: UIWindow?, onBackground: @escaping () -> Void) {
        self.window = window
        self.onBackground = onBackground
    }

    var isCaptured: Bool { MainActor.assumeIsolated { capturedNow() } }

    @MainActor private func capturedNow() -> Bool {
        if let scene = window?.windowScene {
            if scene.traitCollection.sceneCaptureState == .active { return true }
            if scene.screen.isCaptured { return true }
            return false
        }
        return UIScreen.main.isCaptured
    }

    // RevealSession drives this on the main thread (taps, main-queue notifications, main run loop timer).
    func start(onChange: @escaping (Bool) -> Void, onScreenshot: @escaping () -> Void) {
        stop()
        MainActor.assumeIsolated { register(onChange) }
        observe(onChange: onChange, onScreenshot: onScreenshot)
    }

    @MainActor private func register(_ onChange: @escaping (Bool) -> Void) {
        if let w = window {
            registration = w.registerForTraitChanges([UITraitSceneCaptureState.self]) { [weak self] (_: UIWindow, _: UITraitCollection) in
                guard let self else { return }
                onChange(self.capturedNow())
            }
        }
    }

    private func observe(onChange: @escaping (Bool) -> Void, onScreenshot: @escaping () -> Void) {
        let nc = NotificationCenter.default
        tokens.append(nc.addObserver(forName: UIScreen.capturedDidChangeNotification, object: nil, queue: .main) { [weak self] _ in
            guard let self else { return }
            onChange(self.isCaptured)
        })
        tokens.append(nc.addObserver(forName: UIApplication.userDidTakeScreenshotNotification, object: nil, queue: .main) { _ in
            onScreenshot()
        })
        let bg: [Notification.Name] = [UIApplication.willResignActiveNotification, UIApplication.didEnterBackgroundNotification,
                                       .NSExtensionHostWillResignActive, .NSExtensionHostDidEnterBackground,
                                       UIApplication.protectedDataWillBecomeUnavailableNotification]
        for n in bg {
            tokens.append(nc.addObserver(forName: n, object: nil, queue: .main) { [weak self] _ in self?.onBackground() })
        }
    }

    func stop() {
        tokens.forEach { NotificationCenter.default.removeObserver($0) }
        tokens.removeAll()
        if let r = registration { MainActor.assumeIsolated { window?.unregisterForTraitChanges(r) } }
        registration = nil
    }
}

final class MainThreadTicker: RevealTicker {
    private var timer: Timer?
    func start(every seconds: TimeInterval, _ tick: @escaping () -> Void) {
        stop()
        let t = Timer(timeInterval: seconds, repeats: true) { _ in tick() }
        RunLoop.main.add(t, forMode: .common)
        timer = t
    }
    func stop() { timer?.invalidate(); timer = nil }
}
