// ignore_for_file: deprecated_member_use

import 'package:flutter/material.dart';

import 'src/api/marketplace_api.dart';
import 'src/app/professional_app.dart';
import 'src/auth/auth_repository.dart';
import 'src/catalog/catalog_repository.dart';
import 'src/professional/professional_repository.dart';
import 'src/offline/professional_offline_queue.dart';
import 'src/security/platform_secure_storage.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  const configuredBaseUrl = String.fromEnvironment('API_BASE_URL');
  final baseUri = Uri.tryParse(configuredBaseUrl);
  if (baseUri == null) {
    runApp(const ConfigurationRequiredApp());
    return;
  }
  final isLoopback =
      baseUri.host == 'localhost' ||
      baseUri.host == '127.0.0.1' ||
      baseUri.host == '::1';
  final secureOrigin =
      baseUri.scheme == 'https' || (baseUri.scheme == 'http' && isLoopback);
  if (!baseUri.hasAuthority || !secureOrigin) {
    runApp(const ConfigurationRequiredApp());
    return;
  }

  const secureStorage = PlatformSecureStorage();
  final sessions = SecureSessionStore(storage: secureStorage);
  final offlineQueue = ProfessionalOfflineQueue(storage: secureStorage);
  final api = MarketplaceApi(
    baseUri: baseUri,
    accessTokenProvider: () async => (await sessions.read())?.accessToken,
  );
  final auth = AuthRepository(api: api, sessions: sessions);
  runApp(
    ProfessionalApp(
      api: api,
      auth: auth,
      offlineQueue: offlineQueue,
      catalog: CatalogRepository(api: api),
      professionals: ProfessionalRepository(api: api),
    ),
  );
}

class ConfigurationRequiredApp extends StatelessWidget {
  const ConfigurationRequiredApp({super.key});

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Marketplace Professional',
      theme: ThemeData(
        colorSchemeSeed: const Color(0xFF315C72),
        useMaterial3: true,
      ),
      home: const Scaffold(
        body: Center(
          child: Padding(
            padding: EdgeInsets.all(24),
            child: Text(
              'Configure the API endpoint with --dart-define=API_BASE_URL=https://your-marketplace-host before starting the professional app.',
              textAlign: TextAlign.center,
            ),
          ),
        ),
      ),
    );
  }
}
