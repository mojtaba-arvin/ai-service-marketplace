import CryptoKit
import Foundation

enum OfflineQueueEnvelope {
    static let maximumQueueBytes = 256 * 1024
    private static let magic = Data([0x50, 0x4F, 0x51, 0x01])
    private static let aad = Data("ai-service-marketplace/pro-offline-queue/v1".utf8)

    static func seal(plaintext: Data, key: SymmetricKey, nonce: AES.GCM.Nonce) throws -> Data {
        guard !plaintext.isEmpty, plaintext.count <= maximumQueueBytes else {
            throw SecureQueueEnvelopeError.invalidPayload
        }
        let box = try AES.GCM.seal(plaintext, using: key, nonce: nonce, authenticating: aad)
        guard let combined = box.combined else {
            throw SecureQueueEnvelopeError.invalidEnvelope
        }
        var envelope = magic
        envelope.append(combined)
        return envelope
    }

    static func open(envelope: Data, key: SymmetricKey) throws -> Data {
        let minimum = magic.count + 12 + 16
        let maximum = minimum + maximumQueueBytes
        guard envelope.count >= minimum, envelope.count <= maximum,
              envelope.prefix(magic.count) == magic else {
            throw SecureQueueEnvelopeError.invalidEnvelope
        }
        let combined = Data(envelope.dropFirst(magic.count))
        let box = try AES.GCM.SealedBox(combined: combined)
        let plaintext = try AES.GCM.open(box, using: key, authenticating: aad)
        guard !plaintext.isEmpty, plaintext.count <= maximumQueueBytes else {
            throw SecureQueueEnvelopeError.invalidPayload
        }
        return plaintext
    }
}

enum SecureQueueEnvelopeError: Error {
    case invalidEnvelope
    case invalidPayload
}
