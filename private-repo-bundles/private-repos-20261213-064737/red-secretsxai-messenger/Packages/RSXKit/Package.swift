// swift-tools-version:5.9
// RSXKit: thin Swift wrapper over JF's Red-SecretsXAI C ABI (rsx.h) plus the messenger's
// framing logic. No crypto algorithms live here; every cryptographic operation is a call into librsx.
// Box/CI tests link Vendor/host/librsx.(so|dylib) built by Scripts/build-rsx-host.sh.
// The iOS app does not use this manifest; project.yml compiles the same sources into RSXKit.framework.
import PackageDescription

let package = Package(
    name: "RSXKit",
    products: [.library(name: "RSXKit", targets: ["RSXKit"])],
    targets: [
        .target(name: "CRsx", path: "Sources/CRsx", linkerSettings: [.linkedLibrary("rsx")]),
        .target(name: "CRsxImage", path: "Sources/CRsxImage"),
        .target(name: "RSXKit", dependencies: ["CRsx", "CRsxImage"], path: "Sources/RSXKit"),
        .testTarget(name: "RSXKitTests", dependencies: ["RSXKit"], path: "Tests/RSXKitTests"),
    ]
)
