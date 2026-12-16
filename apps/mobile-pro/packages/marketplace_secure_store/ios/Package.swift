// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "marketplace_secure_store",
    platforms: [.iOS(.v13), .macOS(.v10_15)],
    products: [
        .library(
            name: "marketplace_secure_store",
            targets: ["marketplace_secure_store"]
        ),
    ],
    targets: [
        .target(
            name: "marketplace_secure_store",
            path: "Classes",
            sources: ["OfflineQueueEnvelope.swift"]
        ),
        .testTarget(
            name: "marketplace_secure_storeTests",
            dependencies: ["marketplace_secure_store"],
            path: "Tests"
        ),
    ]
)
