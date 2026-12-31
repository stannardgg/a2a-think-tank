// swift-tools-version: 6.0
import Foundation
import PackageDescription

// Swift Testing's macro plugin lives in a `testing/` subdirectory in the Command Line Tools
// toolchain; pass it explicitly when present so `swift test` works without a full Xcode install.
let testingPluginDir = "/Library/Developer/CommandLineTools/usr/lib/swift/host/plugins/testing"
let testSwiftSettings: [SwiftSetting] = FileManager.default.fileExists(atPath: "\(testingPluginDir)/libTestingMacros.dylib")
    ? [.unsafeFlags(["-plugin-path", testingPluginDir])]
    : []

let package = Package(
    name: "ThinkTankApp",
    platforms: [
        .macOS(.v14)
    ],
    products: [
        .executable(name: "ThinkTankApp", targets: ["ThinkTankApp"])
    ],
    targets: [
        .target(
            name: "ThinkTankLinkCore",
            path: "Sources/ThinkTankLinkCore"
        ),
        .executableTarget(
            name: "ThinkTankApp",
            dependencies: ["ThinkTankLinkCore"],
            path: "Sources/ThinkTankApp"
        ),
        .testTarget(
            name: "ThinkTankLinkCoreTests",
            dependencies: ["ThinkTankLinkCore"],
            path: "Tests/ThinkTankLinkCoreTests",
            swiftSettings: testSwiftSettings
        )
    ]
)
