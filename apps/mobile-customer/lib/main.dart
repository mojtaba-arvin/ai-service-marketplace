// ignore_for_file: deprecated_member_use

import 'package:flutter/material.dart';

import 'src/api/marketplace_api.dart';
import 'src/addresses/saved_address_repository.dart';
import 'src/app/customer_app.dart';
import 'src/auth/auth_repository.dart';
import 'src/catalog/catalog_repository.dart';
import 'src/orders/order_repository.dart';
import 'src/offline/offline_queue.dart';
import 'src/security/platform_secure_storage.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  const configuredBaseUrl = String.fromEnvironment('API_BASE_URL');
  if (configuredBaseUrl.trim().isEmpty) {
    runApp(const ApiConfigurationApp());
    return;
  }

  final baseUri = Uri.tryParse(configuredBaseUrl);
  if (baseUri == null || !baseUri.hasAuthority) {
    runApp(const ApiConfigurationApp());
    return;
  }

  const secureStorage = PlatformSecureStorage();
  final sessions = SecureSessionStore(storage: secureStorage);
  final offlineQueue = OfflineMutationQueue(
    store: MethodChannelSecureQueueStore(storage: secureStorage),
  );
  final api = MarketplaceApi(
    baseUri: baseUri,
    accessTokenProvider: () async => (await sessions.read())?.accessToken,
  );
  runApp(
    CustomerApp(
      auth: AuthRepository(api: api, sessions: sessions),
      catalog: CatalogRepository(api: api),
      orders: OrderRepository(api: api, offlineQueue: offlineQueue),
      savedAddresses: ({required marketCode, required locale}) =>
          SavedAddressRepository(
            api: api,
            marketCode: marketCode,
            locale: locale,
          ),
    ),
  );
}

class ApiConfigurationApp extends StatelessWidget {
  const ApiConfigurationApp({super.key});

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Marketplace Customer',
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: const Color(0xFF245A73)),
      ),
      home: Scaffold(
        body: SafeArea(
          child: Center(
            child: Padding(
              padding: const EdgeInsets.all(24),
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 420),
                child: const Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(Icons.settings_ethernet, size: 48),
                    SizedBox(height: 16),
                    Text(
                      'API endpoint is not configured',
                      style: TextStyle(
                        fontSize: 20,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                    SizedBox(height: 8),
                    Text(
                      'Build with --dart-define=API_BASE_URL=https://your-marketplace-api.example. '
                      'The app does not assume a production host or market.',
                      textAlign: TextAlign.center,
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
