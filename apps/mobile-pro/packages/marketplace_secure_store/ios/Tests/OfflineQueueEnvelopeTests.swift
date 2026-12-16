import CryptoKit
import Foundation
import XCTest
@testable import marketplace_secure_store

final class OfflineQueueEnvelopeTests: XCTestCase {
    func testMatchesProtocolV1GoldenVector() throws {
        let keyData = Data(base64Encoded: "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")!
        let nonceData = Data(base64Encoded: "AAECAwQFBgcICQoL")!
        let key = SymmetricKey(data: keyData)
        let nonce = try AES.GCM.Nonce(data: nonceData)
        let plaintext = Data("[{\"idempotency_key\":\"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\",\"order_id\":\"order-1\",\"assignment_id\":\"assignment-1\",\"offer_id\":\"offer-1\",\"kind\":\"note\",\"created_at\":\"2026-12-16T08:00:00Z\",\"sequence\":1,\"note\":\"Work started.\"}]".utf8)

        let envelope = try OfflineQueueEnvelope.seal(plaintext: plaintext, key: key, nonce: nonce)
        XCTAssertEqual(
            envelope.base64EncodedString(),
            "UE9RAQABAgMEBQYHCAkKCxx59HKhgK9r4jXy5dKQJwbmr6UO0joePXkmpMRcKEHzQFHvve6AU9k15T6sycZpea8YIcwbl+KbftZrWFmitK/SEOQVobVDE0M9zkzVrWGaXO+7T0dBf0qcju2lH57U6KWMBo/AY/I4/29N2y8bTBrUE0+awekH9SuZMr/djwosgXBvoNKyuX45w2SDVrMiphTOwVtaZfZooH2LBZ+znYv3yP9hy8XuTJdR69fusquKq5r6GrGbQ4ZV75rlXefElmI575RuuPTzBnrxiNU1vKbbXK8ZT2uaggXw6LMkLKHYPn7wivkzybFcXBXiqqbzdw3S"
        )
        XCTAssertEqual(try OfflineQueueEnvelope.open(envelope: envelope, key: key), plaintext)
    }
}
