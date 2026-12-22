import CryptoKit
import Foundation
import XCTest
@testable import marketplace_customer_secure_store

final class CustomerSecureStoreEnvelopeTests: XCTestCase {
    func testRoundTripsWithStorageKeyAuthentication() throws {
        let key = SymmetricKey(data: Data((0..<32).map { UInt8($0) }))
        let nonce = try AES.GCM.Nonce(data: Data((1...12).map { UInt8($0) }))
        let storageKey = "session:customer-1"
        let plaintext = Data("opaque-session-payload".utf8)

        let encrypted = try CustomerSecureStoreEnvelope.seal(
            plaintext: plaintext,
            key: key,
            storageKey: storageKey,
            nonce: nonce
        )

        XCTAssertNotEqual(encrypted, plaintext)
        XCTAssertEqual(
            try CustomerSecureStoreEnvelope.open(
                combined: encrypted,
                key: key,
                storageKey: storageKey
            ),
            plaintext
        )
    }

    func testRejectsDifferentStorageKey() throws {
        let key = SymmetricKey(data: Data((0..<32).map { UInt8($0) }))
        let encrypted = try CustomerSecureStoreEnvelope.seal(
            plaintext: Data("opaque-session-payload".utf8),
            key: key,
            storageKey: "session:customer-1"
        )

        XCTAssertThrowsError(
            try CustomerSecureStoreEnvelope.open(
                combined: encrypted,
                key: key,
                storageKey: "session:another-customer"
            )
        )
    }

    func testRejectsTamperedCiphertext() throws {
        let key = SymmetricKey(data: Data((0..<32).map { UInt8($0) }))
        let encrypted = try CustomerSecureStoreEnvelope.seal(
            plaintext: Data("opaque-session-payload".utf8),
            key: key,
            storageKey: "session:customer-1"
        )
        var tampered = encrypted
        tampered[tampered.index(before: tampered.endIndex)] ^= 0x01

        XCTAssertThrowsError(
            try CustomerSecureStoreEnvelope.open(
                combined: tampered,
                key: key,
                storageKey: "session:customer-1"
            )
        )
    }
}
