import SwiftUI

extension Color {
    init(hex: UInt32, opacity: Double = 1) {
        self.init(.sRGB,
                  red: Double((hex >> 16) & 0xFF) / 255,
                  green: Double((hex >> 8) & 0xFF) / 255,
                  blue: Double(hex & 0xFF) / 255,
                  opacity: opacity)
    }
}

/// Red-XAI brand tokens (same values as the web control panel: dark surfaces, hairline borders, one red accent).
enum Theme {
    static let background = Color(hex: 0x0A0B0D)
    static let card = Color(hex: 0x111317)
    static let raised = Color(hex: 0x171A1F)
    static let border = Color(hex: 0x23262D)
    static let foreground = Color(hex: 0xF2F4F7)
    static let muted = Color(hex: 0x8A9099)
    static let red = Color(hex: 0xFF2B36)
    static let redDim = Color(hex: 0xB3121B)
    static let ok = Color(hex: 0x31D07E)
    static let warn = Color(hex: 0xF5A524)
    static let danger = Color(hex: 0xFF4D4F)
    static let info = Color(hex: 0x4CC3FF)
}

struct CardModifier: ViewModifier {
    var tint: Color = Theme.border
    func body(content: Content) -> some View {
        content
            .padding(14)
            .background(Theme.card)
            .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).stroke(tint, lineWidth: 1))
    }
}

extension View {
    func card(tint: Color = Theme.border) -> some View { modifier(CardModifier(tint: tint)) }

    /// Standard dark screen background with the faint red wash used in the mockups.
    func screenBackground() -> some View {
        background(
            ZStack {
                Theme.background
                RadialGradient(colors: [Theme.red.opacity(0.10), .clear], center: .topLeading, startRadius: 0, endRadius: 380)
            }.ignoresSafeArea()
        )
    }
}

struct Eyebrow: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text.uppercased())
            .font(.system(size: 11, weight: .semibold))
            .tracking(1.4)
            .foregroundStyle(Theme.red)
    }
}

struct Label10: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text.uppercased())
            .font(.system(size: 10.5, weight: .semibold))
            .tracking(1.0)
            .foregroundStyle(Theme.muted)
    }
}

struct PrimaryButtonStyle: ButtonStyle {
    var compact = false
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: compact ? 12 : 15, weight: .semibold))
            .textCase(.uppercase)
            .tracking(0.8)
            .foregroundStyle(.white)
            .frame(maxWidth: compact ? nil : .infinity)
            .padding(.horizontal, compact ? 14 : 0)
            .frame(height: compact ? 36 : 50)
            .background(LinearGradient(colors: [Color(hex: 0xFF3A45), Color(hex: 0xE2111C)], startPoint: .top, endPoint: .bottom))
            .clipShape(RoundedRectangle(cornerRadius: compact ? 10 : 13, style: .continuous))
            .shadow(color: Theme.red.opacity(0.28), radius: 12, y: 4)
            .opacity(configuration.isPressed ? 0.85 : 1)
    }
}

struct SecondaryButtonStyle: ButtonStyle {
    var compact = false
    var destructive = false
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: compact ? 12 : 15, weight: .semibold))
            .textCase(.uppercase)
            .tracking(0.8)
            .foregroundStyle(destructive ? Theme.danger : Theme.foreground)
            .frame(maxWidth: compact ? nil : .infinity)
            .padding(.horizontal, compact ? 14 : 0)
            .frame(height: compact ? 36 : 50)
            .background(Theme.raised)
            .clipShape(RoundedRectangle(cornerRadius: compact ? 10 : 13, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: compact ? 10 : 13, style: .continuous).stroke(Theme.border))
            .opacity(configuration.isPressed ? 0.8 : 1)
    }
}

enum StatusTone {
    case ok, warn, bad, info, neutral

    var color: Color {
        switch self {
        case .ok: return Theme.ok
        case .warn: return Theme.warn
        case .bad: return Theme.danger
        case .info: return Theme.info
        case .neutral: return Theme.muted
        }
    }
}

struct StatusPill: View {
    let text: String
    var tone: StatusTone = .neutral
    var body: some View {
        Text(text.uppercased())
            .font(.system(size: 10, weight: .semibold))
            .tracking(0.8)
            .foregroundStyle(tone.color)
            .padding(.horizontal, 8).padding(.vertical, 3)
            .background(tone.color.opacity(0.09))
            .clipShape(Capsule())
            .overlay(Capsule().stroke(tone.color.opacity(0.35)))
    }
}

struct StatusDot: View {
    var tone: StatusTone
    var body: some View {
        Circle().fill(tone.color).frame(width: 8, height: 8)
            .shadow(color: tone == .ok ? tone.color.opacity(0.6) : .clear, radius: 4)
    }
}

struct UsageBar: View {
    var fraction: Double
    var tone: StatusTone = .bad
    var body: some View {
        GeometryReader { geo in
            ZStack(alignment: .leading) {
                Capsule().fill(Color(hex: 0x1D2026))
                Capsule().fill(tone == .bad ? Theme.red : tone.color)
                    .frame(width: max(4, geo.size.width * CGFloat(min(max(fraction, 0), 1))))
            }
        }
        .frame(height: 6)
    }
}

struct ScreenHeader: View {
    let eyebrow: String
    let title: String
    var subtitle: String? = nil
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Eyebrow(eyebrow)
            Text(title).font(.system(size: 28, weight: .bold)).foregroundStyle(Theme.foreground)
            if let subtitle { Text(subtitle).font(.footnote).foregroundStyle(Theme.muted) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
