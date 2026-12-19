import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'test_support.dart';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/professional/professional_repository.dart';

void main() {
  test('loads server-owned profile, offers and assigned work', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final requests = <String>[];
    final authorizationHeaders = <String?>[];
    final transitionBodies = <Map<String, dynamic>>[];

    Future<void> respond(HttpRequest request) async {
      requests.add('${request.method} ${request.uri.path}');
      authorizationHeaders.add(
        request.headers.value(HttpHeaders.authorizationHeader),
      );
      request.response
        ..statusCode = HttpStatus.ok
        ..headers.contentType = ContentType.json;
      switch (request.uri.path) {
        case '/v1/professional/profile':
          request.response.write(
            jsonEncode({
              'profile': {
                'id': 'profile-1',
                'display_name': 'Professional One',
                'active': true,
                'verified_at': '2026-12-16T08:00:00Z',
              },
              'qualification_complete': true,
            }),
          );
          break;
        case '/v1/professional/offers':
          request.response.write(
            jsonEncode({
              'offers': [
                {
                  'id': 'offer-1',
                  'order_id': 'order-1',
                  'start_at': '2026-12-17T08:00:00Z',
                  'end_at': '2026-12-17T10:00:00Z',
                  'expires_at': '2026-12-16T09:00:00Z',
                },
              ],
            }),
          );
          break;
        case '/v1/professional/orders':
          request.response.write(
            jsonEncode({
              'orders': [
                {
                  'id': 'order-1',
                  'status': 'accepted',
                  'assignment_id': 'assignment-1',
                  'offer_id': 'offer-1',
                },
              ],
            }),
          );
          break;
        case '/v1/professional/offers/offer-1/accept':
          request.response
            ..statusCode = HttpStatus.created
            ..write(
              '{"assignment":{"id":"assignment-1","order_id":"order-1","offer_id":"offer-1"}}',
            );
          break;
        case '/v1/professional/orders/order-1/transition':
          final body = await utf8.decoder.bind(request).join();
          transitionBodies.add(jsonDecode(body) as Map<String, dynamic>);
          request.response.write(
            '{"order":{"id":"order-1","status":"in_progress"}}',
          );
          break;
        default:
          request.response
            ..statusCode = HttpStatus.notFound
            ..write('{"message":"not found"}');
          break;
      }
      await request.response.close();
    }

    final subscription = server.listen(
      (request) => unawaited(respond(request)),
    );
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    final repository = ProfessionalRepository(api: api);

    try {
      final profile = await repository.profile();
      final offers = await repository.offers();
      final orders = await repository.orders();
      final assignment = await repository.respondToOffer('offer-1', 'accept');
      expect(assignment?.id, 'assignment-1');
      expect(assignment?.offerId, 'offer-1');
      await repository.transitionOrder('order-1', 'in_progress');

      expect(profile?.displayName, 'Professional One');
      expect(profile?.qualificationComplete, isTrue);
      expect(offers.single.id, 'offer-1');
      expect(orders.single.status, 'accepted');
      expect(orders.single.assignmentId, 'assignment-1');
      expect(orders.single.offerId, 'offer-1');
      expect(
        requests,
        containsAll([
          'GET /v1/professional/profile',
          'GET /v1/professional/offers',
          'GET /v1/professional/orders',
          'POST /v1/professional/offers/offer-1/accept',
          'POST /v1/professional/orders/order-1/transition',
        ]),
      );
      expect(authorizationHeaders, everyElement('Bearer session-token'));
      expect(transitionBodies.single['to'], 'in_progress');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test(
    'keeps legacy assigned orders visible without offline identifiers',
    () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      Future<void> respond(HttpRequest request) async {
        request.response
          ..statusCode = HttpStatus.ok
          ..headers.contentType = ContentType.json
          ..write(
            jsonEncode({
              'orders': [
                {'id': 'legacy-order-1', 'status': 'accepted'},
              ],
            }),
          );
        await request.response.close();
      }

      final subscription = server.listen(
        (request) => unawaited(respond(request)),
      );
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
        client: createTestHttpClient(),
        accessTokenProvider: () async => 'session-token',
      );
      final repository = ProfessionalRepository(api: api);

      try {
        final orders = await repository.orders();
        expect(orders, hasLength(1));
        expect(orders.single.id, 'legacy-order-1');
        expect(orders.single.assignmentId, isNull);
        expect(orders.single.offerId, isNull);
      } finally {
        api.close(force: true);
        await subscription.cancel();
        await server.close(force: true);
      }
    },
  );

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
