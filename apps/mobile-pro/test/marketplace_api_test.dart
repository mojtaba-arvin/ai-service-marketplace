import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'test_support.dart';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';

void main() {
  test('returns response headers and preserves If-Match on writes', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final requests = <HttpRequest>[];
    final bodies = <Map<String, dynamic>>[];
    final subscription = server.listen((request) {
      unawaited(() async {
        requests.add(request);
        bodies.add(
          jsonDecode(await utf8.decoder.bind(request).join())
              as Map<String, dynamic>,
        );
        request.response
          ..statusCode = HttpStatus.ok
          ..headers.contentType = ContentType.json
          ..headers.set('ETag', '"2"')
          ..write('{"schedule":{"version":2},"version":2}');
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );

    try {
      final response = await api.request(
        'PUT',
        '/v1/professional/availability',
        body: {'timezone': 'Europe/Berlin'},
        headers: {'If-Match': '"1"'},
        authenticated: true,
      );
      expect(response.statusCode, HttpStatus.ok);
      expect(response.header('ETag'), '"2"');
      expect(response.body, isA<Map<String, dynamic>>());
      expect(requests.single.method, 'PUT');
      expect(requests.single.headers.value('If-Match'), '"1"');
      expect(
        requests.single.headers.value(HttpHeaders.authorizationHeader),
        'Bearer session-token',
      );
      expect(bodies.single['timezone'], 'Europe/Berlin');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('returns ETag and null body for a 204 response', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        request.response
          ..statusCode = HttpStatus.noContent
          ..headers.set('ETag', '"3"');
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );

    try {
      final response = await api.request(
        'DELETE',
        '/v1/professional/availability',
        headers: {'If-Match': '"2"'},
        authenticated: true,
      );
      expect(response.statusCode, HttpStatus.noContent);
      expect(response.header('etag'), '"3"');
      expect(response.body, isNull);
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test(
    'refreshes safe GET requests once and does not replay a plain POST',
    () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      var getCount = 0;
      var postCount = 0;
      var token = 'old-token';
      var refreshCount = 0;
      final subscription = server.listen((request) {
        unawaited(() async {
          if (request.method == 'GET') {
            getCount++;
            if (request.headers.value(HttpHeaders.authorizationHeader) ==
                'Bearer old-token') {
              request.response
                ..statusCode = HttpStatus.unauthorized
                ..headers.contentType = ContentType.json
                ..write('{"message":"expired"}');
            } else {
              request.response
                ..statusCode = HttpStatus.ok
                ..headers.contentType = ContentType.json
                ..write('{"ok":true}');
            }
          } else {
            postCount++;
            request.response
              ..statusCode = HttpStatus.unauthorized
              ..headers.contentType = ContentType.json
              ..write('{"message":"expired"}');
          }
          await request.response.close();
        }());
      });
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
        client: createTestHttpClient(),
        accessTokenProvider: () async => token,
      );
      api.refreshSession = () async {
        refreshCount++;
        token = 'new-token';
      };

      try {
        final getResponse = await api.request(
          'GET',
          '/v1/professional/markets',
          authenticated: true,
        );
        expect(getResponse.body, {'ok': true});
        expect(getCount, 2);
        expect(refreshCount, 1);

        await expectLater(
          api.post(
            '/v1/professional/service-areas',
            body: {'market_code': 'DE'},
            authenticated: true,
          ),
          throwsA(
            isA<ApiException>().having(
              (error) => error.statusCode,
              'statusCode',
              HttpStatus.unauthorized,
            ),
          ),
        );
        expect(postCount, 1);
        expect(refreshCount, 1);
      } finally {
        api.close(force: true);
        await subscription.cancel();
        await server.close(force: true);
      }
    },
  );

  test('retries a POST only when an idempotency key is present', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    var requestCount = 0;
    var token = 'old-token';
    final subscription = server.listen((request) {
      unawaited(() async {
        requestCount++;
        if (request.headers.value(HttpHeaders.authorizationHeader) ==
            'Bearer old-token') {
          request.response
            ..statusCode = HttpStatus.unauthorized
            ..headers.contentType = ContentType.json
            ..write('{"message":"expired"}');
        } else {
          request.response
            ..statusCode = HttpStatus.created
            ..headers.contentType = ContentType.json
            ..write('{"created":true}');
        }
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => token,
    );
    api.refreshSession = () async {
      token = 'new-token';
    };

    try {
      final response = await api.request(
        'POST',
        '/v1/professional/service-areas',
        body: {'market_code': 'DE'},
        idempotencyKey: 'service-area-create-1',
        authenticated: true,
      );
      expect(response.statusCode, HttpStatus.created);
      expect(response.body, {'created': true});
      expect(requestCount, 2);
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test(
    'does not open a request without a valid authenticated session',
    () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      var requestCount = 0;
      final subscription = server.listen((request) {
        requestCount++;
        unawaited(request.response.close());
      });
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
        client: createTestHttpClient(),
        accessTokenProvider: () async => null,
      );

      try {
        await expectLater(
          api.request('GET', '/v1/professional/markets', authenticated: true),
          throwsA(
            isA<ApiException>().having(
              (error) => error.statusCode,
              'statusCode',
              HttpStatus.unauthorized,
            ),
          ),
        );
        expect(requestCount, 0);
      } finally {
        api.close(force: true);
        await subscription.cancel();
        await server.close(force: true);
      }
    },
  );

  test('rejects API responses larger than the configured limit', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        request.response
          ..statusCode = HttpStatus.ok
          ..headers.contentType = ContentType.json
          ..write('{"payload":"this response is deliberately too large"}');
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      maxResponseBytes: 16,
    );

    try {
      await expectLater(
        api.request('GET', '/v1/catalog'),
        throwsA(
          isA<ApiException>().having(
            (error) => error.code,
            'code',
            'response_too_large',
          ),
        ),
      );
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });
}
