// Rotten Apple launcher shell for macOS (Swift, AppKit, WKWebView).
//
// STATUS: written to spec; compiled by .github/workflows/platforms.yml on macos-latest (not yet run there).
// Never run. It is small on purpose: see ../../README.md for the contract.
//
// Build (on a Mac):  swiftc -o RottenAppleLauncher Sources/main.swift -framework Cocoa -framework WebKit
// Put the Go binary `ra-launcher` next to it (Contents/Resources in the .app) and add the URL scheme from
// Info.plist.snippet.

import Cocoa
import WebKit

final class Shell: NSObject, NSApplicationDelegate, WKScriptMessageHandler, WKUIDelegate, WKNavigationDelegate {
    var window: NSWindow!
    var web: WKWebView!
    var child: Process?
    var pendingLink: String?
    var ready = false

    func applicationDidFinishLaunching(_ n: Notification) {
        let conf = WKWebViewConfiguration()
        let ucc = WKUserContentController()
        // The only native powers the page gets.
        let js = "window.RAShell={close:()=>webkit.messageHandlers.ra.postMessage('close'),minimize:()=>webkit.messageHandlers.ra.postMessage('minimize'),toggleFullscreen:()=>webkit.messageHandlers.ra.postMessage('fullscreen')};"
        ucc.addUserScript(WKUserScript(source: js, injectionTime: .atDocumentStart, forMainFrameOnly: false))
        ucc.add(self, name: "ra")
        conf.userContentController = ucc
        web = WKWebView(frame: .zero, configuration: conf)
        web.uiDelegate = self
        web.navigationDelegate = self
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1040, height: 720),
                          styleMask: [.borderless, .resizable, .miniaturizable], backing: .buffered, defer: false)
        window.isMovableByWindowBackground = true     // drag by the header
        window.isOpaque = false
        window.backgroundColor = .clear
        window.contentView = web
        window.center()
        window.makeKeyAndOrderFront(nil)
        startLauncher()
    }

    // The Go side prints "launcher UI: http://127.0.0.1:PORT/enter?t=TOKEN (the link works once)".
    func startLauncher() {
        let p = Process()
        p.executableURL = Bundle.main.url(forResource: "ra-launcher", withExtension: nil)
        p.arguments = ["ui", "--no-open"]
        let pipe = Pipe()
        p.standardOutput = pipe
        pipe.fileHandleForReading.readabilityHandler = { [weak self] h in
            guard let s = String(data: h.availableData, encoding: .utf8) else { return }
            for line in s.split(separator: "\n") where line.hasPrefix("launcher UI: ") {
                let url = line.dropFirst("launcher UI: ".count).split(separator: " ").first.map(String.init) ?? ""
                DispatchQueue.main.async { self?.web.load(URLRequest(url: URL(string: url)!)) }
            }
        }
        try? p.run()
        child = p
    }

    // window.RAShell.* calls
    func userContentController(_ c: WKUserContentController, didReceive m: WKScriptMessage) {
        switch m.body as? String {
        case "close": NSApp.terminate(nil)
        case "minimize": window.miniaturize(nil)
        case "fullscreen": window.toggleFullScreen(nil)
        default: break
        }
    }

    // rottenapple:// links: only forwarded to the page, which asks the person before doing anything.
    func application(_ app: NSApplication, open urls: [URL]) {
        for u in urls where u.scheme == "rottenapple" {
            let link = u.absoluteString
            if link.count > 400 { continue }
            let esc = link.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"")
            web.evaluateJavaScript("window.RAOpenLink && window.RAOpenLink(\"\(esc)\")", completionHandler: nil)
        }
    }

    // WKWebView needs these for confirm()/alert().
    func webView(_ w: WKWebView, runJavaScriptConfirmPanelWithMessage message: String, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
        let a = NSAlert(); a.messageText = message
        a.addButton(withTitle: "OK"); a.addButton(withTitle: "Cancel")
        completionHandler(a.runModal() == .alertFirstButtonReturn)
    }
    func webView(_ w: WKWebView, runJavaScriptAlertPanelWithMessage message: String, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping () -> Void) {
        let a = NSAlert(); a.messageText = message; a.runModal(); completionHandler()
    }

    // Never navigate the window away from the launcher's own loopback origin.
    func webView(_ w: WKWebView, decidePolicyFor a: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        if let u = a.request.url, u.host == "127.0.0.1" || u.scheme == "about" { decisionHandler(.allow) } else { decisionHandler(.cancel) }
    }

    func applicationWillTerminate(_ n: Notification) { child?.terminate() }
    func applicationShouldTerminateAfterLastWindowClosed(_ a: NSApplication) -> Bool { true }
}

let app = NSApplication.shared
let shell = Shell()
app.delegate = shell
app.setActivationPolicy(.regular)
app.run()
