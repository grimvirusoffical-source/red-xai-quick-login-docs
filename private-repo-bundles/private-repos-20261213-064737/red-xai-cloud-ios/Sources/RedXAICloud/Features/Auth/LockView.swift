import SwiftUI

struct LockView: View {
    @Environment(AppState.self) private var app

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            VStack(spacing: 18) {
                Image("BrandMark").resizable().scaledToFit().frame(width: 64, height: 64)
                    .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                Image(systemName: "faceid").font(.system(size: 40)).foregroundStyle(Theme.red)
                    .frame(width: 76, height: 76).background(Theme.card)
                    .clipShape(RoundedRectangle(cornerRadius: 22, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 22, style: .continuous).stroke(Theme.border))
                    .padding(.top, 24)
                Text("Locked").font(.system(size: 24, weight: .bold))
                Text("Use \(BiometricGate.biometryName) to open Red-XAI Cloud.").font(.footnote).foregroundStyle(Theme.muted)
                Button("Unlock") { Task { await app.unlock() } }
                    .buttonStyle(PrimaryButtonStyle()).padding(.horizontal, 40).padding(.top, 14)
            }
        }
        .task { await app.unlock() }
    }
}
