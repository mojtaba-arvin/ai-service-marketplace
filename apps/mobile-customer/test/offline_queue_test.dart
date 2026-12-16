import 'package:flutter_test/flutter_test.dart';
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

void main() {
  test('queues a bounded mutation with a stable idempotency key', () async {
    final store = FakeSecureQueueStore();
    final queue = OfflineMutationQueue(store: store);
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

  test('rejects credentials and evidence fields', () async {
    final queue = OfflineMutationQueue(store: FakeSecureQueueStore());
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
        body: {'menu_id': 'menu-1', 'evidence': ['private-ref']},
      ),
      throwsArgumentError,
    );
  });

  test('rejects oversized mutations and non-order queue paths', () async {
    final queue = OfflineMutationQueue(
      store: FakeSecureQueueStore(),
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
}
