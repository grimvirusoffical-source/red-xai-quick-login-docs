import SwiftUI

struct TwoFactorView: View {
    @Environment(AppState.self) private var app
    @State private var method = "totp"
    @State private var code = ""
    @State private var busy = false
    @State private var calling = false
    @State private var error: String?
    @FocusState private var focused: Bool

    private var flags: (totp: Bool, call: Bool) {
        if case .twoFactor(_, let t, let c) = app.phase { return (t, c) }
        return (true, false)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                ScreenHeader(eyebrow: "Step 2 of 2", title: "Verify it's you",
                             subtitle: method == "totp" ? "Enter the 6-digit code from your authenticator app."
                                                        : "We'll call your phone and read out a code.")
                if flags.totp && flags.call {
                    Picker("Method", selection: $method) {
                        Text("Authenticator").tag("totp")
                        Text("Phone call").tag("call")
                    }.pickerStyle(.segmented)
                }

                if method == "call" {
                    Button { Task { await call() } } label: {
                        Text(calling ? "Calling…" : "Call me")
                    }
                    .buttonStyle(SecondaryButtonStyle()).disabled(calling)
                }

                ZStack {
                    TextField("", text: $code)
                        .keyboardType(.numberPad).textContentType(.oneTimeCode)
                        .focused($focused).opacity(0.02)
                        .onChange(of: code) { _, v in
                            code = String(v.filter(\.isNumber).prefix(6))
                            if code.count == 6 { Task { await submit() } }
                        }
                    HStack(spacing: 9) {
                        ForEach(0..<6, id: \.self) { i in
                            let chars = Array(code)
                            Text(i < chars.count ? String(chars[i]) : "")
                                .font(.system(size: 26, weight: .semibold, design: .monospaced))
                                .frame(width: 46, height: 58)
                                .background(Theme.raised)
                                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .stroke(i == code.count ? Theme.red : Theme.border))
                        }
                    }
                    .allowsHitTesting(false)
                }
                .frame(maxWidth: .infinity).padding(.vertical, 12)
                .contentShape(Rectangle()).onTapGesture { focused = true }

                if let error { ErrorBanner(message: error) }

                Button { Task { await submit() } } label: {
                    if busy { ProgressView().tint(.white) } else { Text("Verify") }
                }
                .buttonStyle(PrimaryButtonStyle()).disabled(code.count != 6 || busy).opacity(code.count == 6 ? 1 : 0.5)

                Button("Start over") { Task { await app.signOut() } }
                    .font(.footnote).foregroundStyle(Theme.muted).frame(maxWidth: .infinity)
            }
            .padding(20)
        }
        .onAppear { focused = true }
        .navigationBarBackButtonHidden(true)
    }

    private func submit() async {
        guard code.count == 6, !busy else { return }
        busy = true; defer { busy = false }
        do { try await app.verify(method: method, code: code) }
        catch { self.error = message(for: error); code = "" }
    }

    private func call() async {
        calling = true; defer { calling = false }
        do { try await app.placeCall(); error = nil } catch { self.error = message(for: error) }
    }
}
