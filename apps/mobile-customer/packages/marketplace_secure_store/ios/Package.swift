// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "marketplace_customer_secure_store",
    platforms: [.iOS(.v13), .macOS(.v10_15)],
    products: [
        .library(
            name: "marketplace_customer_secure_store",
            targets: ["marketplace_customer_secure_store"]
        ),
    ],
    targets: [
        .target(
            name: "marketplace_customer_secure_store",
            path: "Classes",
            sources: ["CustomerSecureStoreEnvelope.swift"]
        ),
        .testTarget(
            name: "marketplace_customer_secure_storeTests",
            dependencies: ["marketplace_customer_secure_store"],
            path: "Tests"
        ),
    ]
)
