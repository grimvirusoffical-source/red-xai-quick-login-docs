// swift-tools-version:5.7
import PackageDescription

let package = Package(
    name: "RottenAppleSDK",
    platforms: [.macOS(.v12)],
    products: [.library(name: "RottenAppleSDK", targets: ["RottenAppleSDK"])],
    targets: [
        .target(name: "RottenAppleSDK"),
        // used by launcher/swift_sdk_test.go against a real Host session
        .executableTarget(name: "RASmoke", dependencies: ["RottenAppleSDK"]),
    ]
)
