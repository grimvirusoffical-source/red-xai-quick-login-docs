import SwiftUI

struct SignInView: View {
    @Environment(AppState.self) private var app
    @State private var login = ""
    @State private var password = ""
    @State private var reveal = false
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focus: Field?
    private enum Field { case login, password }

    private var canSubmit: Bool { !login.trimmingCharacters(in: .whitespaces).isEmpty && password.count >= 12 && !busy }

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                Image("BrandMark")
                    .resizable().scaledToFit().frame(width: 64, height: 64)
                    .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                    .padding(.top, 48)
                Eyebrow("Red-XAI Cloud").padding(.top, 18)
                Text("Sign in").font(.system(size: 32, weight: .bold))
                Text("One RedX account for every Red-XAI app.")
                    .font(.footnote).foregroundStyle(Theme.muted).padding(.top, 4)

                VStack(alignment: .leading, spacing: 6) {
                    Label10("Username or email")
                    TextField("", text: $login)
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .textContentType(.username).focused($focus, equals: .login)
                        .submitLabel(.next).onSubmit { focus = .password }
                        .fieldStyle(focused: focus == .login)
                    Label10("Password").padding(.top, 10)
                    HStack {
                        Group {
                            if reveal { TextField("", text: $password) } else { SecureField("", text: $password) }
                        }
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .textContentType(.password).focused($focus, equals: .password)
                        .submitLabel(.go).onSubmit { Task { await submit() } }
                        Button { reveal.toggle() } label: { Image(systemName: reveal ? "eye.slash" : "eye").foregroundStyle(Theme.muted) }
                    }
                    .fieldStyle(focused: focus == .password)
                    Text("12+ characters with upper, lower, digit and special.")
                        .font(.caption).foregroundStyle(Theme.muted)
                }
                .padding(.top, 30)

                if let error { ErrorBanner(message: error).padding(.top, 14) }

                Button { Task { await submit() } } label: {
                    if busy { ProgressView().tint(.white) } else { Text("Continue") }
                }
                .buttonStyle(PrimaryButtonStyle())
                .disabled(!canSubmit).opacity(canSubmit ? 1 : 0.5)
                .padding(.top, 22)

                HStack {
                    Link("Create an account", destination: URL(string: "https://red-xai.com")!)
                    Spacer()
                    Link("Help signing in", destination: URL(string: "https://red-xai.com")!)
                }
                .font(.footnote).foregroundStyle(Theme.muted).padding(.top, 16)

                HStack(spacing: 12) {
                    Image(systemName: "checkmark.shield").foregroundStyle(Theme.red)
                    Text("Two-step verification is required. You will confirm with your authenticator app or a phone call next.")
                        .font(.caption).foregroundStyle(Theme.muted)
                }
                .card().padding(.top, 28)
            }
            .padding(.horizontal, 20)
        }
        .scrollDismissesKeyboard(.interactively)
    }

    private func submit() async {
        guard canSubmit else { return }
        busy = true; defer { busy = false }
        do { try await app.signIn(login: login.trimmingCharacters(in: .whitespaces), password: password); error = nil }
        catch { self.error = message(for: error) }
    }
}

extension View {
    func fieldStyle(focused: Bool) -> some View {
        self.font(.system(size: 16))
            .padding(.horizontal, 14).frame(height: 52)
            .background(Theme.raised)
            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(focused ? Theme.red : Theme.border, lineWidth: 1))
    }
}
