import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:marketplace_customer/main.dart' as app;
import 'package:marketplace_customer/src/auth/auth_repository.dart';
import 'package:marketplace_customer/src/offline/offline_queue.dart';
import 'package:marketplace_customer/src/security/platform_secure_storage.dart';

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();

  testWidgets(
    'missing API endpoint launches the explicit configuration screen',
    (tester) async {
      await tester.pumpWidget(app.buildCustomerRootApp(apiBaseUrl: ''));
      await tester.pumpAndSettle();

      expect(find.text('API endpoint is not configured'), findsOneWidget);
      expect(
        find.textContaining(
          'The app does not assume a production host or market.',
        ),
        findsOneWidget,
      );
    },
  );

  testWidgets(
    'native secure storage persists sessions and identity-bound queue',
    (tester) async {
      await tester.pumpWidget(const app.ApiConfigurationApp());

      const storage = PlatformSecureStorage();
      final sessions = SecureSessionStore(storage: storage);
      final nonce = DateTime.now().microsecondsSinceEpoch;
      final queueStorageKey = 'customer-offline-mutations-integration-$nonce';
      final queue = OfflineMutationQueue(
        store: MethodChannelSecureQueueStore(storage: storage),
        storageKey: queueStorageKey,
      );

      await sessions.clear();
      addTearDown(() async {
        await sessions.clear();
        await storage.delete(queueStorageKey);
      });

      const tokens = SessionTokens(
        accessToken: 'integration-access-token',
        refreshToken: 'integration-refresh-token',
      );
      await sessions.write(tokens);

      final restoredSessions = SecureSessionStore(
        storage: const PlatformSecureStorage(),
      );
      final restoredTokens = await restoredSessions.read();
      expect(restoredTokens?.accessToken, tokens.accessToken);
      expect(restoredTokens?.refreshToken, tokens.refreshToken);

      expect(await queue.bindIdentity('integration-customer'), isTrue);
      final idempotencyKey = 'integration-order-$nonce';
      await queue.enqueue(
        path: '/v1/orders',
        body: {
          'menu_id': 'integration-menu',
          'scheduled_at': '2026-12-29T20:00:00Z',
          'country_code': 'OM',
        },
        idempotencyKey: idempotencyKey,
      );

      final otherAccount = OfflineMutationQueue(
        store: MethodChannelSecureQueueStore(
          storage: const PlatformSecureStorage(),
        ),
        storageKey: queueStorageKey,
      );
      expect(await otherAccount.bindIdentity('different-customer'), isFalse);

      final restoredQueue = OfflineMutationQueue(
        store: MethodChannelSecureQueueStore(
          storage: const PlatformSecureStorage(),
        ),
        storageKey: queueStorageKey,
      );
      expect(await restoredQueue.bindIdentity('integration-customer'), isTrue);

      final pending = await restoredQueue.pending();
      expect(pending, hasLength(1));
      expect(pending.single.idempotencyKey, idempotencyKey);
      expect(pending.single.body['menu_id'], 'integration-menu');

      await restoredQueue.discard(idempotencyKey);
      expect(await restoredQueue.pending(), isEmpty);
      await restoredQueue.unbindIdentity();
      await queue.unbindIdentity();

      await sessions.clear();
      expect(await sessions.read(), isNull);
    },
  );
}
