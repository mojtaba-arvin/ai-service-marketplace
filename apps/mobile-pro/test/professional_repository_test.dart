import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/professional/professional_repository.dart';

void main() {
  test('loads server-owned profile, offers and assigned work', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final requests = <String>[];

    Future<void> respond(HttpRequest request) async {
      requests.add('${request.method} ${request.uri.path}');
      request.response
        ..statusCode = HttpStatus.ok
        ..headers.contentType = ContentType.json;
      switch (request.uri.path) {
        case '/v1/professional/profile':
          request.response.write(jsonEncode({
            'profile': {
              'id': 'profile-1',
              'display_name': 'Professional One',
              'active': true,
              'verified_at': '2026-12-16T08:00:00Z',
            },
            'qualification_complete': true,
          }));
          break;
        case '/v1/professional/offers':
          request.response.write(jsonEncode({
            'offers': [{
              'id': 'offer-1',
              'order_id': 'order-1',
              'start_at': '2026-12-17T08:00:00Z',
              'end_at': '2026-12-17T10:00:00Z',
              'expires_at': '2026-12-16T09:00:00Z',
            }],
          }));
          break;
        case '/v1/professional/orders':
          request.response.write(jsonEncode({
            'orders': [{'id': 'order-1', 'status': 'accepted'}],
          }));
          break;
        default:
          request.response
            ..statusCode = HttpStatus.notFound
            ..write('{"message":"not found"}');
          break;
      }
      await request.response.close();
    }

    final subscription = server.listen((request) => unawaited(respond(request)));
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      accessTokenProvider: () async => 'session-token',
    );
    final repository = ProfessionalRepository(api: api);

    try {
      final profile = await repository.profile();
      final offers = await repository.offers();
      final orders = await repository.orders();

      expect(profile?.displayName, 'Professional One');
      expect(profile?.qualificationComplete, isTrue);
      expect(offers.single.id, 'offer-1');
      expect(orders.single.status, 'accepted');
      expect(requests, containsAll([
        'GET /v1/professional/profile',
        'GET /v1/professional/offers',
        'GET /v1/professional/orders',
      ]));
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('rejects unsupported client-side order transitions', () async {
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:8080/'),
      accessTokenProvider: () async => 'session-token',
    );
    final repository = ProfessionalRepository(api: api);
    await expectLater(
      repository.transitionOrder('order-1', 'cancelled'),
      throwsArgumentError,
    );
    api.close(force: true);
  });
}
