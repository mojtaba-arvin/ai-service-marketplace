import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/app/professional_app.dart';
import 'package:marketplace_pro/src/auth/auth_repository.dart';
import 'package:marketplace_pro/src/catalog/catalog_repository.dart';
import 'package:marketplace_pro/src/professional/professional_repository.dart';
import 'package:marketplace_pro/src/offline/professional_offline_queue.dart';
import 'package:marketplace_pro/src/security/secure_queue_storage.dart';

void main() {
  testWidgets('shows OTP sign-in before exposing professional workspace', (
    tester,
  ) async {
    final api = MarketplaceApi(baseUri: Uri.parse('http://127.0.0.1:8080/'));
    final sessions = MemorySessionStore();
    await tester.pumpWidget(
      ProfessionalApp(
        api: api,
        auth: AuthRepository(api: api, sessions: sessions),
        offlineQueue: ProfessionalOfflineQueue(storage: _MemoryQueueStorage()),
        catalog: CatalogRepository(api: api),
        professionals: ProfessionalRepository(api: api),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Professional sign in'), findsOneWidget);
    expect(find.text('Phone number'), findsOneWidget);
    expect(find.text('Request verification code'), findsOneWidget);
    expect(find.text('Accept'), findsNothing);
    api.close(force: true);
  });
}

class _MemoryQueueStorage implements SecureQueueStorage {
  final Map<String, String> values = {};
  String? queueEnvelope;

  @override
  Future<String?> read(String key) async => values[key];

  @override
  Future<void> write(String key, String value) async {
    values[key] = value;
  }

  @override
  Future<void> delete(String key) async {
    values.remove(key);
  }

  @override
  Future<String> sealQueue(String plaintext) async =>
      base64Encode(utf8.encode(plaintext));

  @override
  Future<String> openQueue(String envelope) async =>
      utf8.decode(base64Decode(envelope));

  @override
  Future<String?> readQueueEnvelope() async => queueEnvelope;

  @override
  Future<void> writeQueueEnvelope(String envelope) async {
    queueEnvelope = envelope;
  }

  @override
  Future<void> deleteQueueEnvelope() async {
    queueEnvelope = null;
  }
}
