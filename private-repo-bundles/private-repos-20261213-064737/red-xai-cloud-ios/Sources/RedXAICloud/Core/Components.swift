import SwiftUI

/// Small helpers shared by screens.
struct ErrorBanner: View {
    let message: String
    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "exclamationmark.triangle").foregroundStyle(Theme.warn)
            Text(message).font(.footnote).foregroundStyle(Theme.foreground)
            Spacer(minLength: 0)
        }
        .card(tint: Theme.warn.opacity(0.4))
    }
}

struct SectionLabel: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Label10(text).frame(maxWidth: .infinity, alignment: .leading).padding(.top, 6)
    }
}

struct IconTile: View {
    let system: String
    var tone: StatusTone = .bad
    var body: some View {
        Image(systemName: system)
            .font(.system(size: 15, weight: .medium))
            .foregroundStyle(tone == .bad ? Theme.red : tone.color)
            .frame(width: 36, height: 36)
            .background(Theme.raised)
            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(Theme.border))
    }
}

struct Sparkline: View {
    var values: [Double]
    var body: some View {
        GeometryReader { geo in
            let mx = max(values.max() ?? 1, 1)
            let n = max(values.count - 1, 1)
            let pts: [CGPoint] = values.enumerated().map { i, v in
                CGPoint(x: geo.size.width * CGFloat(i) / CGFloat(n),
                        y: geo.size.height - 4 - CGFloat(v / mx) * (geo.size.height - 10))
            }
            ZStack {
                Path { p in
                    guard let f = pts.first else { return }
                    p.move(to: CGPoint(x: f.x, y: geo.size.height))
                    pts.forEach { p.addLine(to: $0) }
                    p.addLine(to: CGPoint(x: geo.size.width, y: geo.size.height))
                    p.closeSubpath()
                }
                .fill(LinearGradient(colors: [Theme.red.opacity(0.35), .clear], startPoint: .top, endPoint: .bottom))
                Path { p in
                    guard let f = pts.first else { return }
                    p.move(to: f)
                    pts.dropFirst().forEach { p.addLine(to: $0) }
                }
                .stroke(Theme.red, style: StrokeStyle(lineWidth: 2, lineJoin: .round))
            }
        }
    }
}

/// Message for an error, suitable for the UI.
func message(for error: Error) -> String {
    (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
}
