import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'test_support.dart';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/professional/professional_market_repository.dart';

void main() {
  test('market and service-area operations', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final calls = <String>[];
    final authorization = <String?>[];
    final ifMatch = <String?>[];
    final bodies = <Map<String, dynamic>>[];
    Future<void> respond(HttpRequest request) async {
      calls.add('${request.method} ${request.uri.path}');
      authorization.add(request.headers.value(HttpHeaders.authorizationHeader));
      ifMatch.add(request.headers.value('If-Match'));
      final raw = await utf8.decoder.bind(request).join();
      if (raw.isNotEmpty) {
        bodies.add(jsonDecode(raw) as Map<String, dynamic>);
      }
      request.response
        ..headers.contentType = ContentType.json
        ..statusCode = HttpStatus.ok;
      if (request.uri.path == '/v1/professional/markets') {
        request.response.write(
          jsonEncode({
            'markets': [
              {
                'id': 'membership-1',
                'market_code': 'DE',
                'active': true,
                'market_enabled': true,
                'version': 2,
              },
            ],
          }),
        );
      } else if (request.uri.path == '/v1/professional/markets/DE') {
        request.response.write(
          jsonEncode({
            'market': {
              'id': 'membership-1',
              'market_code': 'DE',
              'active': request.method == 'PUT',
              'market_enabled': true,
              'version': request.method == 'PUT' ? 2 : 3,
            },
          }),
        );
      } else if (request.uri.path == '/v1/professional/service-areas' &&
          request.method == 'GET') {
        request.response.write(
          jsonEncode({
            'service_areas': [
              {
                'id': 'area-1',
                'market_code': 'DE',
                'region_code': 'BY',
                'city_code': 'MUC',
                'area_code': 'MUC-1',
                'active': true,
                'version': 4,
              },
            ],
          }),
        );
      } else if (request.uri.path.endsWith('/area-1')) {
        request.response.write(
          jsonEncode({
            'service_area': {
              'id': 'area-1',
              'market_code': 'DE',
              'region_code': 'BY',
              'city_code': 'MUC',
              'area_code': 'MUC-2',
              'active': request.method != 'DELETE',
              'version': request.method == 'DELETE' ? 6 : 5,
            },
          }),
        );
      } else if (request.uri.path == '/v1/professional/service-areas' &&
          request.method == 'POST') {
        request.response.write(
          jsonEncode({
            'service_area': {
              'id': 'area-2',
              'market_code': 'DE',
              'region_code': 'BY',
              'city_code': 'MUC',
              'area_code': 'MUC-3',
              'active': true,
              'version': 1,
            },
          }),
        );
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
    final repository = ProfessionalMarketRepository(api: api);
    try {
      final memberships = await repository.memberships();
      final enrolled = await repository.enroll('de');
      final inactive = await repository.deactivate(enrolled);
      final areas = await repository.serviceAreas();
      final updated = await repository.updateServiceArea(
        current: areas.single,
        regionCode: 'BY',
        cityCode: 'MUC',
        areaCode: 'MUC-2',
      );
      final deactivated = await repository.deactivateServiceArea(updated);
      final created = await repository.createServiceArea(
        marketCode: 'de',
        regionCode: 'BY',
        cityCode: 'MUC',
        areaCode: 'MUC-3',
      );
      expect(memberships.single.version, 2);
      expect(enrolled.active, isTrue);
      expect(inactive.active, isFalse);
      expect(updated.version, 5);
      expect(deactivated.version, 6);
      expect(deactivated.active, isFalse);
      expect(created.id, 'area-2');
      expect(ifMatch, [null, null, '"2"', null, '"4"', '"5"', null]);
      expect(bodies.last['market_code'], 'DE');
      expect(bodies.first['market_code'], 'DE');
      expect(calls, [
        'GET /v1/professional/markets',
        'PUT /v1/professional/markets/DE',
        'DELETE /v1/professional/markets/DE',
        'GET /v1/professional/service-areas',
        'PATCH /v1/professional/service-areas/area-1',
        'DELETE /v1/professional/service-areas/area-1',
        'POST /v1/professional/service-areas',
      ]);
      expect(authorization, List.filled(7, 'Bearer session-token'));
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('preserves geography pagination and locale', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        expect(request.uri.queryParameters['locale'], 'de-DE');
        expect(request.uri.queryParameters['parent_code'], 'BY');
        expect(request.uri.queryParameters['offset'], '50');
        request.response
          ..headers.contentType = ContentType.json
          ..write(
            jsonEncode({
              'market_code': 'DE',
              'resolved_locale': 'de-DE',
              'catalog_version': 'v1',
              'limit': 50,
              'offset': 50,
              'total': 101,
              'next_offset': 100,
              'nodes': [
                {
                  'code': 'MUC',
                  'level': 'city',
                  'label': 'München',
                  'parent_code': 'BY',
                },
              ],
            }),
          );
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
    );
    try {
      final page = await ProfessionalMarketRepository(api: api).geography(
        marketCode: 'DE',
        locale: 'de-DE',
        parentCode: 'BY',
        offset: 50,
      );
      expect(page.nodes.single.label, 'München');
      expect(page.resolvedLocale, 'de-DE');
      expect(page.total, 101);
      expect(page.nextOffset, 100);
      expect(page.hasMore, isTrue);
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('legacy unscoped areas cannot be edited', () async {
    final area = ProfessionalServiceArea(
      id: 'legacy-1',
      marketCode: '',
      regionCode: 'r',
      cityCode: 'c',
      areaCode: 'a',
      active: true,
      version: 1,
    );
    final api = MarketplaceApi(baseUri: Uri.parse('https://example.invalid/'));
    try {
      await expectLater(
        ProfessionalMarketRepository(api: api).updateServiceArea(
          current: area,
          regionCode: 'r',
          cityCode: 'c',
          areaCode: 'a',
        ),
        throwsA(isA<StateError>()),
      );
    } finally {
      api.close(force: true);
    }
  });
}
