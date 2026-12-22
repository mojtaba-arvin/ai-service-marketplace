import 'package:flutter/services.dart';

/// Platform-backed encrypted key/value storage.
///
/// Android uses an AES-256-GCM key held by Android Keystore and stores only
/// authenticated ciphertext in SharedPreferences. iOS uses AES-GCM with key
/// material and ciphertext stored in the device-only Keychain.
class MarketplaceSecureStorage {
  const MarketplaceSecureStorage({
    MethodChannel channel = const MethodChannel(
      'ai_service_marketplace/professional_secure_store',
    ),
  }) : _channel = channel;

  final MethodChannel _channel;

  Future<String?> readEncrypted(String key) async {
    return _channel.invokeMethod<String>('readEncrypted', {'key': key});
  }

  Future<void> writeEncrypted(String key, String value) async {
    await _channel.invokeMethod<void>('writeEncrypted', {
      'key': key,
      'value': value,
    });
  }

  Future<void> deleteEncrypted(String key) async {
    await _channel.invokeMethod<void>('deleteEncrypted', {'key': key});
  }

  Future<String> sealQueue(String plaintext) async {
    final envelope = await _channel.invokeMethod<String>('sealQueue', {
      'plaintext': plaintext,
    });
    if (envelope == null || envelope.isEmpty) {
      throw PlatformException(code: 'secure_store_error');
    }
    return envelope;
  }

  Future<String> openQueue(String envelope) async {
    final plaintext = await _channel.invokeMethod<String>('openQueue', {
      'envelope': envelope,
    });
    if (plaintext == null) {
      throw PlatformException(code: 'secure_store_error');
    }
    return plaintext;
  }

  Future<String?> readQueueEnvelope() =>
      _channel.invokeMethod<String>('readQueueEnvelope');

  Future<void> writeQueueEnvelope(String envelope) async {
    await _channel.invokeMethod<void>('writeQueueEnvelope', {
      'envelope': envelope,
    });
  }

  Future<void> deleteQueueEnvelope() async {
    await _channel.invokeMethod<void>('deleteQueueEnvelope');
  }
}
