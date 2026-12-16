import 'dart:convert';
import 'dart:math';

import 'package:flutter/services.dart';

import '../api/marketplace_api.dart';

abstract interface class SecureQueueStore {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
}

/// The native handler must encrypt values at rest with Android Keystore or iOS
/// Keychain-backed key material. Missing native support fails closed; there is
/// deliberately no plaintext disk fallback.
class MethodChannelSecureQueueStore implements SecureQueueStore {
  const MethodChannelSecureQueueStore({
    this.channel = const MethodChannel('ai_service_marketplace/customer_secure_store'),
  });

  final MethodChannel channel;

  @override
  Future<String?> read(String key) => channel.invokeMethod<String>('readEncrypted', {'key': key});

  @override
  Future<void> write(String key, String value) =>
      channel.invokeMethod<void>('writeEncrypted', {'key': key, 'value': value});

  @override
  Future<void> delete(String key) => channel.invokeMethod<void>('deleteEncrypted', {'key': key});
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
    if (body is! Map<String, dynamic>) {
      throw const FormatException('Offline mutation body is invalid.');
    }
    return PendingMutation(
      path: json['path'] as String,
      body: body,
      idempotencyKey: json['idempotency_key'] as String,
      createdAt: DateTime.parse(json['created_at'] as String),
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
  });

  final SecureQueueStore store;
  final String storageKey;
  final int maxEntries;
  final int maxBytes;
  final int maxMutationBytes;

  Future<List<PendingMutation>> pending() async {
    final encoded = await store.read(storageKey);
    if (encoded == null || encoded.isEmpty) return <PendingMutation>[];
    final decoded = jsonDecode(encoded);
    if (decoded is! List<Object?>) throw const FormatException('Encrypted offline queue is corrupt.');
    return decoded
        .whereType<Map<String, dynamic>>()
        .map(PendingMutation.fromJson)
        .toList(growable: false);
  }

  Future<String> enqueue({
    required String path,
    required Map<String, dynamic> body,
    String? idempotencyKey,
  }) async {
    if (!path.startsWith('/v1/orders') || path.contains('..')) {
      throw ArgumentError.value(path, 'path', 'Only customer order mutations can be queued.');
    }
    _rejectSensitiveFields(body);
    final key = idempotencyKey ?? _newIdempotencyKey();
    final item = PendingMutation(
      path: path,
      body: Map<String, dynamic>.from(body),
      idempotencyKey: key,
      createdAt: DateTime.now().toUtc(),
    );
    final items = await pending();
    if (items.length >= maxEntries) {
      throw StateError('The offline queue is full. Reconnect before creating more orders.');
    }
    final next = [...items, item];
    final encoded = jsonEncode(next.map((entry) => entry.toJson()).toList());
    if (utf8.encode(encoded).length > maxBytes ||
        utf8.encode(jsonEncode(item.toJson())).length > maxMutationBytes) {
      throw StateError('The offline mutation exceeds the configured storage limit.');
    }
    await store.write(storageKey, encoded);
    return key;
  }

  /// A mutation leaves the queue only after the server confirms success.
  /// HTTP 409 is retained as a visible conflict; it is never auto-rewritten.
  Future<int> flush(MarketplaceApi api) async {
    var items = await pending();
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
        items = [...items]..removeAt(index);
        index--;
        completed++;
        await _save(items);
      } on ApiException catch (error) {
        if (error.isConflict) {
          items[index] = item.withConflict();
          await _save(items);
          break;
        }
        rethrow;
      }
    }
    return completed;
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
        if (const [
          'access_token',
          'refresh_token',
          'authorization',
          'password',
          'otp',
          'code',
          'secret',
          'credential',
          'payment',
          'card_number',
          'cvv',
          'evidence',
          'file',
          'phone',
        ].contains(key)) {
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
