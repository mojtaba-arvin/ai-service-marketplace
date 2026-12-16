import CryptoKit
import Foundation

enum CustomerSecureStoreEnvelope {
    static func seal(
        plaintext: Data,
        key: SymmetricKey,
        storageKey: String,
        nonce: AES.GCM.Nonce? = nil
    ) throws -> Data {
        guard !storageKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw CustomerSecureStoreEnvelopeError.invalidStorageKey
        }
        let box = try AES.GCM.seal(
            plaintext,
            using: key,
            nonce: nonce,
            authenticating: Data(storageKey.utf8)
        )
        guard let combined = box.combined else {
            throw CustomerSecureStoreEnvelopeError.invalidEnvelope
        }
        return combined
    }

    static func open(
        combined: Data,
        key: SymmetricKey,
        storageKey: String
    ) throws -> Data {
        guard !storageKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw CustomerSecureStoreEnvelopeError.invalidStorageKey
        }
        let box = try AES.GCM.SealedBox(combined: combined)
        return try AES.GCM.open(
            box,
            using: key,
            authenticating: Data(storageKey.utf8)
        )
    }
}

enum CustomerSecureStoreEnvelopeError: Error {
    case invalidStorageKey
    case invalidEnvelope
}
