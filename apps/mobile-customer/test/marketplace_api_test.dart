import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/api/marketplace_api.dart';

void main() {
  late HttpServer server;
  late MarketplaceApi api;
  late String? token;
  StreamSubscription<HttpRequest>? serverSubscription;

  setUp(() async {
    token = 'session-test-token';
    server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
      accessTokenProvider: () async => token,
    );
  });

  tearDown(() async {
    await serverSubscription?.cancel();
    api.close(force: true);
    await server.close(force: true);
  });

  test('sends bearer token and idempotency key', () async {
    final requestSeen = server.first;
    final responseFuture = api.post(
      '/v1/orders',
      body: {'menu_id': 'menu-1'},
      idempotencyKey: 'customer-order-test-1',
    );
    final request = await requestSeen;
    expect(
      request.headers.value(HttpHeaders.authorizationHeader),
      'Bearer session-test-token',
    );
    expect(request.headers.value('Idempotency-Key'), 'customer-order-test-1');
    expect(request.headers.contentType?.mimeType, 'application/json');
    final body = await utf8.decoder.bind(request).join();
    expect(jsonDecode(body), {'menu_id': 'menu-1'});
    request.response
      ..statusCode = HttpStatus.created
      ..headers.contentType = ContentType.json
      ..write('{"order":{"id":"order-1"}}');
    await request.response.close();
    expect(await responseFuture, {
      'order': {'id': 'order-1'},
    });
  });

  test('preserves server conflict as a typed error', () async {
    final requestSeen = server.first;
    final responseFuture = api.post('/v1/orders', body: {'menu_id': 'menu-1'});
    final request = await requestSeen;
    request.response
      ..statusCode = HttpStatus.conflict
      ..headers.contentType = ContentType.json
      ..write('{"message":"idempotency conflict","code":"order_conflict"}');
    await request.response.close();

    await expectLater(
      responseFuture,
      throwsA(
        isA<ApiException>()
            .having((error) => error.statusCode, 'statusCode', 409)
            .having((error) => error.isConflict, 'isConflict', true)
            .having((error) => error.code, 'code', 'order_conflict'),
      ),
    );
  });

  test('refreshes once after an expired access token and replays the same idempotent request', () async {
    token = 'expired-token';
    var requests = 0;
    api.refreshSession = () async {
      token = 'rotated-access-token';
    };
    serverSubscription = server.listen((request) async {
      requests++;
      if (requests == 1) {
        expect(
          request.headers.value(HttpHeaders.authorizationHeader),
          'Bearer expired-token',
        );
        request.response.statusCode = HttpStatus.unauthorized;
      } else {
        expect(
          request.headers.value(HttpHeaders.authorizationHeader),
          'Bearer rotated-access-token',
        );
        expect(
          request.headers.value('Idempotency-Key'),
          'customer-order-retry-1',
        );
        request.response
          ..statusCode = HttpStatus.created
          ..headers.contentType = ContentType.json
          ..write('{"order":{"id":"order-retried"}}');
      }
      await request.response.close();
    });
    final response = await api.post(
      '/v1/orders',
      body: {'menu_id': 'menu-1'},
      idempotencyKey: 'customer-order-retry-1',
    );
    expect(requests, 2);
    expect(response, {
      'order': {'id': 'order-retried'},
    });
  });

  test('does not send an unauthenticated mutation without a session', () async {
    token = null;
    await expectLater(
      api.post('/v1/orders', body: {'menu_id': 'menu-1'}),
      throwsA(
        isA<ApiException>().having(
          (error) => error.isUnauthorized,
          'isUnauthorized',
          true,
        ),
      ),
    );
  });
}
