// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "ThinkTankApp",
    platforms: [
        .macOS(.v14)
    ],
    products: [
        .executable(name: "ThinkTankApp", targets: ["ThinkTankApp"])
    ],
    targets: [
        .executableTarget(
            name: "ThinkTankApp",
            path: "Sources/ThinkTankApp"
        )
    ]
)
