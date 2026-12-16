import 'package:marketplace_secure_store/marketplace_secure_store.dart';

import 'secure_queue_storage.dart';

/// Thin application boundary around the native encrypted storage plugin.
class PlatformSecureStorage implements SecureQueueStorage {
  const PlatformSecureStorage({
    this.delegate = const MarketplaceSecureStorage(),
  });

  final MarketplaceSecureStorage delegate;

  Future<String?> read(String key) async {
    _validateKey(key);
    return delegate.readEncrypted(key);
  }

  Future<void> write(String key, String value) async {
    _validateKey(key);
    await delegate.writeEncrypted(key, value);
  }

  Future<void> delete(String key) async {
    _validateKey(key);
    await delegate.deleteEncrypted(key);
  }

  Future<String> sealQueue(String plaintext) => delegate.sealQueue(plaintext);

  Future<String> openQueue(String envelope) => delegate.openQueue(envelope);

  @override
  Future<String?> readQueueEnvelope() => delegate.readQueueEnvelope();

  @override
  Future<void> writeQueueEnvelope(String envelope) =>
      delegate.writeQueueEnvelope(envelope);

  @override
  Future<void> deleteQueueEnvelope() => delegate.deleteQueueEnvelope();

  void _validateKey(String key) {
    if (key.isEmpty || key.length > 128) {
      throw ArgumentError.value(
        key,
        'key',
        'Storage keys must contain 1 to 128 characters.',
      );
    }
  }
}
