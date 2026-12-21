import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/api/marketplace_api.dart';
import 'package:marketplace_customer/src/offline/offline_queue.dart';

class FakeSecureQueueStore implements SecureQueueStore {
  String? value;

  @override
  Future<void> delete(String key) async {
    value = null;
  }

  @override
  Future<String?> read(String key) async => value;

  @override
  Future<void> write(String key, String value) async {
    this.value = value;
  }
}

Future<OfflineMutationQueue> _boundQueue(
  FakeSecureQueueStore store, {
  int maxMutationBytes = 16 * 1024,
  String identityId = 'customer-identity-1',
}) async {
  final queue = OfflineMutationQueue(
    store: store,
    maxMutationBytes: maxMutationBytes,
  );
  expect(await queue.bindIdentity(identityId), isTrue);
  return queue;
}

void main() {
  test('requires identity binding before queue access', () async {
    final queue = OfflineMutationQueue(store: FakeSecureQueueStore());
    await expectLater(queue.pending(), throwsStateError);
    await expectLater(
      queue.enqueue(path: '/v1/orders', body: {'menu_id': 'menu-1'}),
      throwsStateError,
    );
  });

  test('does not reassign pending requests to another identity', () async {
    final store = FakeSecureQueueStore();
    final original = await _boundQueue(store, identityId: 'identity-a');
    await original.enqueue(
      path: '/v1/orders',
      body: {'menu_id': 'menu-1'},
      idempotencyKey: 'customer-order-owner-bound',
    );
    await original.unbindIdentity();

    final other = OfflineMutationQueue(store: store);
    expect(await other.bindIdentity('identity-b'), isFalse);
    await expectLater(other.pending(), throwsStateError);

    expect(await original.bindIdentity('identity-a'), isTrue);
    expect(await original.pending(), hasLength(1));
  });

  test(
    'does not assign legacy unowned pending requests to an identity',
    () async {
      final store = FakeSecureQueueStore()
        ..value = jsonEncode([
          {
            'path': '/v1/orders',
            'body': {'menu_id': 'legacy-menu'},
            'idempotency_key': 'legacy-customer-order',
            'created_at': '2026-12-16T00:00:00Z',
            'conflict': false,
          },
        ]);
      final queue = OfflineMutationQueue(store: store);
      expect(await queue.bindIdentity('identity-a'), isFalse);
      await expectLater(queue.pending(), throwsStateError);
    },
  );

  test('allows a new identity after the prior queue is empty', () async {
    final store = FakeSecureQueueStore();
    final original = await _boundQueue(store, identityId: 'identity-a');
    await original.enqueue(
      path: '/v1/orders',
      body: {'menu_id': 'menu-1'},
      idempotencyKey: 'customer-order-cleared',
    );
    await original.discard('customer-order-cleared');
    await original.unbindIdentity();

    final next = OfflineMutationQueue(store: store);
    expect(await next.bindIdentity('identity-b'), isTrue);
    expect(await next.pending(), isEmpty);
  });

  test('queues a bounded mutation with a stable idempotency key', () async {
    final store = FakeSecureQueueStore();
    final queue = await _boundQueue(store);
    final key = await queue.enqueue(
      path: '/v1/orders',
      body: {
        'menu_id': 'menu-1',
        'scheduled_at': '2026-12-20T10:00:00Z',
        'country_code': 'OM',
      },
      idempotencyKey: 'customer-order-stable-key',
    );

    expect(key, 'customer-order-stable-key');
    final pending = await queue.pending();
    expect(pending, hasLength(1));
    expect(pending.single.idempotencyKey, key);
    expect(pending.single.body['menu_id'], 'menu-1');
  });

  test(
    'does not duplicate a queued idempotency key or reuse it for another body',
    () async {
      final queue = await _boundQueue(FakeSecureQueueStore());
      const body = {'menu_id': 'menu-1'};
      await queue.enqueue(
        path: '/v1/orders',
        body: body,
        idempotencyKey: 'customer-order-once',
      );
      await queue.enqueue(
        path: '/v1/orders',
        body: body,
        idempotencyKey: 'customer-order-once',
      );
      expect(await queue.pending(), hasLength(1));
      await expectLater(
        queue.enqueue(
          path: '/v1/orders',
          body: {'menu_id': 'menu-2'},
          idempotencyKey: 'customer-order-once',
        ),
        throwsStateError,
      );
    },
  );

  test('rejects credentials and evidence fields', () async {
    final queue = await _boundQueue(FakeSecureQueueStore());
    await expectLater(
      queue.enqueue(
        path: '/v1/orders',
        body: {'menu_id': 'menu-1', 'access_token': 'never-store'},
      ),
      throwsArgumentError,
    );
    await expectLater(
      queue.enqueue(
        path: '/v1/orders',
        body: {
          'menu_id': 'menu-1',
          'evidence': ['private-ref'],
        },
      ),
      throwsArgumentError,
    );
  });

  test('allows only the opaque saved-address ID in an offline order', () async {
    final queue = await _boundQueue(FakeSecureQueueStore());
    await queue.enqueue(
      path: '/v1/orders',
      body: {
        'menu_id': 'menu-1',
        'country_code': 'OM',
        'region_code': 'OM-MA',
        'city_code': 'MUS',
        'area_code': 'CENTRAL',
        'saved_address_id': 'opaque-address-1',
      },
      idempotencyKey: 'customer-order-with-saved-address',
    );
    final pending = await queue.pending();
    expect(pending.single.body['saved_address_id'], 'opaque-address-1');
    for (final field in [
      'address',
      'address_line1',
      'address_line2',
      'formatted_address',
      'latitude',
      'longitude',
      'coordinates',
      'postal_code',
      'locality',
      'street',
      'building',
      'unit',
      'geocoder',
      'geocoder_version',
    ]) {
      await expectLater(
        queue.enqueue(
          path: '/v1/orders',
          body: {'menu_id': 'menu-1', field: 'must-not-be-queued'},
        ),
        throwsArgumentError,
        reason: 'raw address field $field must be rejected',
      );
    }
  });

  test('rejects oversized mutations and non-order queue paths', () async {
    final queue = await _boundQueue(
      FakeSecureQueueStore(),
      maxMutationBytes: 120,
    );
    await expectLater(
      queue.enqueue(path: '/v1/orders', body: {'large': 'x' * 200}),
      throwsStateError,
    );
    await expectLater(
      queue.enqueue(path: '/v1/operator/orders', body: {'menu_id': 'menu-1'}),
      throwsArgumentError,
    );
  });

  test('replays the original idempotency key and removes only after server success', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final store = FakeSecureQueueStore();
    final queue = await _boundQueue(store);
    await queue.enqueue(
      path: '/v1/orders',
      body: {'menu_id': 'menu-1'},
      idempotencyKey: 'customer-order-replay-key',
    );
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
      accessTokenProvider: () async => 'session-token',
    );

    try {
      final requestSeen = server.first;
      final flush = queue.flush(api);
      final request = await requestSeen;
      expect(
        request.headers.value('Idempotency-Key'),
        'customer-order-replay-key',
      );
      expect(
        request.headers.value(HttpHeaders.authorizationHeader),
        'Bearer session-token',
      );
      request.response
        ..statusCode = HttpStatus.created
        ..headers.contentType = ContentType.json
        ..write('{"order":{"id":"order-1"}}');
      await request.response.close();

      expect(await flush, 1);
      expect(await queue.pending(), isEmpty);
    } finally {
      api.close(force: true);
      await server.close(force: true);
    }
  });

  test(
    'retains a server conflict for user review instead of rewriting it',
    () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      final store = FakeSecureQueueStore();
      final queue = await _boundQueue(store);
      await queue.enqueue(
        path: '/v1/orders',
        body: {'menu_id': 'menu-1'},
        idempotencyKey: 'customer-order-conflict-key',
      );
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
        accessTokenProvider: () async => 'session-token',
      );

      try {
        final requestSeen = server.first;
        final flush = queue.flush(api);
        final request = await requestSeen;
        request.response
          ..statusCode = HttpStatus.conflict
          ..headers.contentType = ContentType.json
          ..write('{"message":"stale price","code":"stale_price"}');
        await request.response.close();

        expect(await flush, 0);
        final pending = await queue.pending();
        expect(pending, hasLength(1));
        expect(pending.single.conflict, isTrue);
        await queue.discard('customer-order-conflict-key');
        expect(await queue.pending(), isEmpty);
      } finally {
        api.close(force: true);
        await server.close(force: true);
      }
    },
  );

  test(
    'preserves a new queued order while an earlier replay is in flight',
    () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      final store = FakeSecureQueueStore();
      final queue = await _boundQueue(store);
      await queue.enqueue(
        path: '/v1/orders',
        body: {'menu_id': 'menu-1'},
        idempotencyKey: 'customer-order-in-flight',
      );
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
        accessTokenProvider: () async => 'session-token',
      );

      try {
        final requestSeen = server.first;
        final flush = queue.flush(api);
        final request = await requestSeen;
        final enqueue = queue.enqueue(
          path: '/v1/orders',
          body: {'menu_id': 'menu-2'},
          idempotencyKey: 'customer-order-enqueued-during-replay',
        );
        await Future<void>.delayed(Duration.zero);
        request.response
          ..statusCode = HttpStatus.created
          ..headers.contentType = ContentType.json
          ..write('{"order":{"id":"order-1"}}');
        await request.response.close();

        expect(await flush, 1);
        expect(await enqueue, 'customer-order-enqueued-during-replay');
        final pending = await queue.pending();
        expect(pending, hasLength(1));
        expect(
          pending.single.idempotencyKey,
          'customer-order-enqueued-during-replay',
        );
        expect(pending.single.body['menu_id'], 'menu-2');
      } finally {
        api.close(force: true);
        await server.close(force: true);
      }
    },
  );
}
