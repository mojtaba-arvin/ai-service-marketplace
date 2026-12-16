import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_secure_store/marketplace_secure_store.dart';
import 'package:marketplace_customer/src/auth/auth_repository.dart';
import 'package:marketplace_customer/src/security/platform_secure_storage.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test(
    'persists and clears session tokens only through the platform channel',
    () async {
      const channel = MethodChannel('secure-session-store-test');
      final values = <String, String>{};
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(channel, (call) async {
            final arguments = call.arguments as Map<dynamic, dynamic>;
            final key = arguments['key'] as String;
            switch (call.method) {
              case 'readEncrypted':
                return values[key];
              case 'writeEncrypted':
                values[key] = arguments['value'] as String;
                return null;
              case 'deleteEncrypted':
                values.remove(key);
                return null;
              default:
                throw MissingPluginException('Unexpected method');
            }
          });

      addTearDown(() {
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(channel, null);
      });
      final storage = PlatformSecureStorage(
        delegate: const MarketplaceSecureStorage(channel: channel),
      );
      final sessions = SecureSessionStore(storage: storage);
      const tokens = SessionTokens(
        accessToken: 'access-test',
        refreshToken: 'refresh-test',
      );

      await sessions.write(tokens);
      final restored = await sessions.read();
      expect(restored?.accessToken, 'access-test');
      expect(restored?.refreshToken, 'refresh-test');
      expect(values.keys, {'customer-session-v1'});
      expect(values.values.single, contains('access-test'));

      await sessions.clear();
      expect(await sessions.read(), isNull);
      expect(values, isEmpty);
    },
  );
}
