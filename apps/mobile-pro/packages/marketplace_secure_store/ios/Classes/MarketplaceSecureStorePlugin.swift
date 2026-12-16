import CryptoKit
import Flutter
import Foundation
import Security

public final class MarketplaceSecureStorePlugin: NSObject, FlutterPlugin {
    private let service = "ai_service_marketplace.professional_secure_store.v1"
    private let queueEnvelopeDefaultsKey = "ai_service_marketplace.professional.offline_queue.envelope.v1"

    public static func register(with registrar: FlutterPluginRegistrar) {
        let channel = FlutterMethodChannel(
            name: "ai_service_marketplace/professional_secure_store",
            binaryMessenger: registrar.messenger()
        )
        let instance = MarketplaceSecureStorePlugin()
        registrar.addMethodCallDelegate(instance, channel: channel)
    }

    public func handle(_ call: FlutterMethodCall, result: @escaping FlutterResult) {
        let arguments = call.arguments as? [String: Any] ?? [:]
        do {
            switch call.method {
            case "sealQueue":
                guard let plaintext = arguments["plaintext"] as? String else {
                    result(FlutterError(code: "invalid_value", message: "A queue payload is required.", details: nil))
                    return
                }
                result(try sealQueue(plaintext: plaintext))
            case "openQueue":
                guard let envelope = arguments["envelope"] as? String else {
                    result(FlutterError(code: "invalid_value", message: "A queue envelope is required.", details: nil))
                    return
                }
                result(try openQueue(envelope: envelope))
            case "readQueueEnvelope":
                result(UserDefaults.standard.string(forKey: queueEnvelopeDefaultsKey))
            case "writeQueueEnvelope":
                guard let envelope = arguments["envelope"] as? String, !envelope.isEmpty else {
                    result(FlutterError(code: "invalid_value", message: "A queue envelope is required.", details: nil))
                    return
                }
                _ = try openQueue(envelope: envelope)
                UserDefaults.standard.set(envelope, forKey: queueEnvelopeDefaultsKey)
                result(nil)
            case "deleteQueueEnvelope":
                UserDefaults.standard.removeObject(forKey: queueEnvelopeDefaultsKey)
                result(nil)
            default:
                guard
                    let key = arguments["key"] as? String,
                    !key.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                    key.count <= 128
                else {
                    result(FlutterError(code: "invalid_key", message: "A storage key of 1 to 128 characters is required.", details: nil))
                    return
                }
                switch call.method {
                case "readEncrypted":
                    result(try readEncrypted(key: key))
                case "writeEncrypted":
                    guard let value = arguments["value"] as? String else {
                        result(FlutterError(code: "invalid_value", message: "A string value is required.", details: nil))
                        return
                    }
                    try writeEncrypted(key: key, value: value)
                    result(nil)
                case "deleteEncrypted":
                    try delete(account: dataAccount(for: key))
                    result(nil)
                default:
                    result(FlutterMethodNotImplemented)
                }
            }
        } catch {
            // Never disclose plaintext, ciphertext, key material, or Keychain details.
            result(FlutterError(
                code: "secure_store_error",
                message: "The encrypted storage operation failed.",
                details: nil
            ))
        }
    }

    private func sealQueue(plaintext: String) throws -> String {
        let data = Data(plaintext.utf8)
        let envelope = try OfflineQueueEnvelope.seal(
            plaintext: data,
            key: queueEncryptionKey(),
            nonce: AES.GCM.Nonce()
        )
        return envelope.base64EncodedString()
    }

    private func openQueue(envelope: String) throws -> String {
        guard let data = Data(base64Encoded: envelope) else {
            throw SecureQueueEnvelopeError.invalidEnvelope
        }
        let plaintext = try OfflineQueueEnvelope.open(
            envelope: data,
            key: queueEncryptionKey()
        )
        guard let value = String(data: plaintext, encoding: .utf8) else {
            throw SecureStoreError.invalidEncoding
        }
        return value
    }

    private func queueEncryptionKey() throws -> SymmetricKey {
        if let existing = try read(account: "__offline_queue_encryption_key") {
            guard existing.count == 32 else { throw SecureStoreError.keyUnavailable }
            return SymmetricKey(data: existing)
        }

        let candidate = SymmetricKey(size: .bits256)
        let raw = candidate.withUnsafeBytes { Data($0) }
        do {
            try add(raw, account: "__offline_queue_encryption_key")
            return candidate
        } catch SecureStoreError.duplicateItem {
            guard let existing = try read(account: "__offline_queue_encryption_key") else {
                throw SecureStoreError.keyUnavailable
            }
            return SymmetricKey(data: existing)
        }
    }

    private func readEncrypted(key: String) throws -> String? {
        guard let combined = try read(account: dataAccount(for: key)) else { return nil }
        let sealedBox = try AES.GCM.SealedBox(combined: combined)
        let plaintext = try AES.GCM.open(sealedBox, using: encryptionKey(), authenticating: Data(key.utf8))
        guard let value = String(data: plaintext, encoding: .utf8) else {
            throw SecureStoreError.invalidEncoding
        }
        return value
    }

    private func writeEncrypted(key: String, value: String) throws {
        let sealedBox = try AES.GCM.seal(Data(value.utf8), using: encryptionKey(), authenticating: Data(key.utf8))
        guard let combined = sealedBox.combined else {
            throw SecureStoreError.encryptionFailed
        }
        try upsert(combined, account: dataAccount(for: key))
    }

    private func encryptionKey() throws -> SymmetricKey {
        if let existing = try read(account: "__encryption_key") {
            return SymmetricKey(data: existing)
        }

        let candidate = SymmetricKey(size: .bits256)
        let raw = candidate.withUnsafeBytes { Data($0) }
        do {
            try add(raw, account: "__encryption_key")
            return candidate
        } catch SecureStoreError.duplicateItem {
            guard let existing = try read(account: "__encryption_key") else {
                throw SecureStoreError.keyUnavailable
            }
            return SymmetricKey(data: existing)
        }
    }

    private func read(account: String) throws -> Data? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne
        ]
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = result as? Data else {
            throw SecureStoreError.keychainFailure
        }
        return data
    }

    private func add(_ data: Data, account: String) throws {
        var attributes: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        ]
        let status = SecItemAdd(attributes as CFDictionary, nil)
        if status == errSecDuplicateItem { throw SecureStoreError.duplicateItem }
        guard status == errSecSuccess else { throw SecureStoreError.keychainFailure }
    }

    private func upsert(_ data: Data, account: String) throws {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account
        ]
        let update: [String: Any] = [kSecValueData as String: data]
        let status = SecItemUpdate(query as CFDictionary, update as CFDictionary)
        if status == errSecItemNotFound {
            try add(data, account: account)
        } else if status != errSecSuccess {
            throw SecureStoreError.keychainFailure
        }
    }

    private func delete(account: String) throws {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account
        ]
        let status = SecItemDelete(query as CFDictionary)
        if status != errSecSuccess && status != errSecItemNotFound {
            throw SecureStoreError.keychainFailure
        }
    }

    private func dataAccount(for key: String) -> String {
        return "value:" + key
    }
}

private enum SecureStoreError: Error {
    case duplicateItem
    case keyUnavailable
    case keychainFailure
    case invalidEncoding
    case encryptionFailed
}
