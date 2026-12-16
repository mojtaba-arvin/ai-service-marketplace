import 'dart:async';
import 'dart:convert';
import 'dart:math';

import '../api/marketplace_api.dart';
import '../security/platform_secure_storage.dart';

abstract interface class SecureQueueStore {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
}

/// Queue storage delegates to the native AES-GCM / Keychain implementation.
/// There is deliberately no plaintext fallback.
class MethodChannelSecureQueueStore implements SecureQueueStore {
  const MethodChannelSecureQueueStore({required this.storage});

  final PlatformSecureStorage storage;

  @override
  Future<String?> read(String key) => storage.read(key);

  @override
  Future<void> write(String key, String value) => storage.write(key, value);

  @override
  Future<void> delete(String key) => storage.delete(key);
}

class PendingMutation {
  const PendingMutation({
    required this.path,
    required this.body,
    required this.idempotencyKey,
    required this.createdAt,
    this.conflict = false,
  });

  final String path;
  final Map<String, dynamic> body;
  final String idempotencyKey;
  final DateTime createdAt;
  final bool conflict;

  Map<String, dynamic> toJson() => {
        'path': path,
        'body': body,
        'idempotency_key': idempotencyKey,
        'created_at': createdAt.toUtc().toIso8601String(),
        'conflict': conflict,
      };

  factory PendingMutation.fromJson(Map<String, dynamic> json) {
    final body = json['body'];
    final path = json['path'];
    final key = json['idempotency_key'];
    final createdAt = json['created_at'];
    if (body is! Map<String, dynamic> ||
        path is! String ||
        key is! String ||
        key.isEmpty ||
        key.length > 128 ||
        createdAt is! String) {
      throw const FormatException('Offline mutation record is invalid.');
    }
    return PendingMutation(
      path: path,
      body: body,
      idempotencyKey: key,
      createdAt: DateTime.parse(createdAt),
      conflict: json['conflict'] == true,
    );
  }

  PendingMutation withConflict() => PendingMutation(
        path: path,
        body: body,
        idempotencyKey: idempotencyKey,
        createdAt: createdAt,
        conflict: true,
      );
}

class OfflineMutationQueue {
  OfflineMutationQueue({
    required this.store,
    this.storageKey = 'customer-offline-mutations-v1',
    this.maxEntries = 50,
    this.maxBytes = 128 * 1024,
    this.maxMutationBytes = 16 * 1024,
  }) {
    if (maxEntries < 1 || maxBytes < 1 || maxMutationBytes < 1) {
      throw ArgumentError('Offline queue limits must be positive.');
    }
  }

  final SecureQueueStore store;
  final String storageKey;
  final int maxEntries;
  final int maxBytes;
  final int maxMutationBytes;

  Future<void> _operationTail = Future<void>.value();

  Future<T> _serialize<T>(Future<T> Function() operation) {
    final previous = _operationTail;
    final release = Completer<void>();
    _operationTail = release.future;
    return () async {
      await previous;
      try {
        return await operation();
      } finally {
        release.complete();
      }
    }();
  }

  Future<List<PendingMutation>> pending() async {
    final encoded = await store.read(storageKey);
    if (encoded == null || encoded.isEmpty) return <PendingMutation>[];
    if (utf8.encode(encoded).length > maxBytes) {
      throw StateError('The encrypted offline queue exceeds its configured size limit.');
    }
    final decoded = jsonDecode(encoded);
    if (decoded is! List<Object?>) {
      throw const FormatException('Encrypted offline queue is corrupt.');
    }
    if (decoded.length > maxEntries) {
      throw StateError('The encrypted offline queue exceeds its entry limit.');
    }
    final items = decoded
        .whereType<Map<String, dynamic>>()
        .map(PendingMutation.fromJson)
        .toList(growable: false);
    for (final item in items) {
      if (item.path != '/v1/orders') {
        throw const FormatException('Offline queue contains an unsupported mutation path.');
      }
      _rejectSensitiveFields(item.body);
    }
    return items;
  }

  Future<String> enqueue({
    required String path,
    required Map<String, dynamic> body,
    String? idempotencyKey,
  }) =>
      _serialize(
        () => _enqueue(path: path, body: body, idempotencyKey: idempotencyKey),
      );

  Future<String> _enqueue({
    required String path,
    required Map<String, dynamic> body,
    String? idempotencyKey,
  }) async {
    if (path != '/v1/orders') {
      throw ArgumentError.value(path, 'path', 'Only customer order creation can be queued.');
    }
    _rejectSensitiveFields(body);
    final key = idempotencyKey ?? _newIdempotencyKey();
    if (key.isEmpty || key.length > 128) {
      throw ArgumentError.value(key, 'idempotencyKey', 'Idempotency keys must contain 1 to 128 characters.');
    }
    final items = await pending();
    PendingMutation? existing;
    for (final item in items) {
      if (item.idempotencyKey == key) {
        existing = item;
        break;
      }
    }
    if (existing != null) {
      if (existing.conflict) {
        throw StateError('A conflicted idempotency key must be reviewed before reuse.');
      }
      if (existing.path == path && jsonEncode(existing.body) == jsonEncode(body)) return key;
      throw StateError('An idempotency key cannot be reused for a different queued request.');
    }
    final item = PendingMutation(
      path: path,
      body: Map<String, dynamic>.from(body),
      idempotencyKey: key,
      createdAt: DateTime.now().toUtc(),
    );
    if (items.length >= maxEntries) {
      throw StateError('The offline queue is full. Reconnect before creating more orders.');
    }
    final encodedItem = jsonEncode(item.toJson());
    if (utf8.encode(encodedItem).length > maxMutationBytes) {
      throw StateError('The offline mutation exceeds its configured size limit.');
    }
    final next = [...items, item];
    final encoded = jsonEncode(next.map((entry) => entry.toJson()).toList());
    if (utf8.encode(encoded).length > maxBytes) {
      throw StateError('The offline queue exceeds its configured storage limit.');
    }
    await store.write(storageKey, encoded);
    return key;
  }

  /// A mutation leaves the queue only after the server confirms success.
  /// Stale or invalid requests remain visible as conflicts and are not rewritten.
  Future<int> flush(MarketplaceApi api) => _serialize(() => _flush(api));

  Future<int> _flush(MarketplaceApi api) async {
    var items = List<PendingMutation>.from(await pending());
    var completed = 0;
    for (var index = 0; index < items.length; index++) {
      final item = items[index];
      if (item.conflict) break;
      try {
        await api.post(
          item.path,
          body: item.body,
          idempotencyKey: item.idempotencyKey,
          authenticated: true,
        );
        items.removeAt(index);
        index--;
        completed++;
        await _save(items);
      } on ApiException catch (error) {
        if ([403, 404, 409, 422].contains(error.statusCode)) {
          items[index] = item.withConflict();
          await _save(items);
          break;
        }
        rethrow;
      }
    }
    return completed;
  }

  Future<void> discard(String idempotencyKey) =>
      _serialize(() => _discard(idempotencyKey));

  Future<void> _discard(String idempotencyKey) async {
    final items = List<PendingMutation>.from(await pending())
      ..removeWhere((item) => item.idempotencyKey == idempotencyKey);
    await _save(items);
  }

  Future<void> _save(List<PendingMutation> items) async {
    if (items.isEmpty) {
      await store.delete(storageKey);
      return;
    }
    final encoded = jsonEncode(items.map((entry) => entry.toJson()).toList());
    if (utf8.encode(encoded).length > maxBytes) {
      throw StateError('The offline queue exceeded its configured storage limit.');
    }
    await store.write(storageKey, encoded);
  }

  void _rejectSensitiveFields(Object? value) {
    if (value is Map<Object?, Object?>) {
      for (final entry in value.entries) {
        final key = entry.key.toString().toLowerCase();
        if (key.contains('token') ||
            key.contains('password') ||
            key.contains('secret') ||
            key.contains('credential') ||
            key.contains('payment') ||
            key.contains('card') ||
            key.contains('evidence') ||
            key.contains('file') ||
            key.contains('phone') ||
            key == 'authorization' ||
            key == 'otp' ||
            key == 'otp_code' ||
            key == 'cvv') {
          throw ArgumentError('Sensitive field $key cannot be stored in the offline queue.');
        }
        _rejectSensitiveFields(entry.value);
      }
    } else if (value is List<Object?>) {
      for (final item in value) {
        _rejectSensitiveFields(item);
      }
    }
  }

  String _newIdempotencyKey() {
    final random = Random.secure();
    final suffix = List<int>.generate(24, (_) => random.nextInt(256))
        .map((value) => value.toRadixString(16).padLeft(2, '0'))
        .join();
    return 'customer-order-$suffix';
  }
}
