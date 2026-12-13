import Foundation

/// Where Red-SecretsXAI (rsx) belongs in this app. This is an interface only.
///
/// Any app-level encryption (for example sealing an exported key bundle, or an encrypted QR/file hand-off of an API key
/// to another device) must call JF's own rsx, linked as `RSXCore.xcframework` built in CI from the private rsx repo
/// (same approach as the Red-SecretsXAI messenger). It must NOT be reimplemented here and rsx source must not be copied
/// into this repository. v1 ships without an implementation: transport security is TLS plus the Keychain.
protocol SealProviding {
    func seal(_ plaintext: Data, label: String) throws -> Data
    func open(_ sealed: Data, label: String) throws -> Data
}
