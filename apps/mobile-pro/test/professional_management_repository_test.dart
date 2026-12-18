import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/professional/professional_management_repository.dart';

void main() {
  test('uses authenticated versioned APIs and paginates market geography', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final requests = <String>[];
    final matchHeaders = <String?>[];
    final requestBodies = <String, Map<String, dynamic>>{};

    final subscription = server.listen((request) {
      unawaited(() async {
        final key = '${request.method} ${request.uri.path}';
        requests.add(key);
        matchHeaders.add(request.headers.value('If-Match'));
        final rawBody = await utf8.decoder.bind(request).join();
        if (rawBody.isNotEmpty) {
          requestBodies[key] = jsonDecode(rawBody) as Map<String, dynamic>;
        }
        request.response.headers.contentType = ContentType.json;

        if (key == 'GET /v1/professional/markets') {
          request.response.write(jsonEncode({
            'markets': [
              {
                'id': 'membership-1',
                'market_code': 'DE',
                'active': true,
                'market_enabled': true,
                'version': 1,
              },
              {
                'id': 'membership-2',
                'market_code': 'AT',
                'active': false,
                'market_enabled': false,
                'version': 3,
              },
            ],
          }));
        } else if (key == 'PUT /v1/professional/markets/DE') {
          request.response
            ..statusCode = HttpStatus.created
            ..headers.set(HttpHeaders.etagHeader, '"1"')
            ..write(jsonEncode({
              'market': {
                'id': 'membership-1',
                'market_code': 'DE',
                'active': true,
                'market_enabled': true,
                'version': 1,
              },
              'created': true,
            }));
        } else if (key == 'DELETE /v1/professional/markets/DE') {
          request.response
            ..headers.set(HttpHeaders.etagHeader, '"2"')
            ..write(jsonEncode({
              'market': {
                'id': 'membership-1',
                'market_code': 'DE',
                'active': false,
                'market_enabled': true,
                'version': 2,
              },
            }));
        } else if (key == 'GET /v1/professional/service-areas') {
          request.response.write(jsonEncode({
            'service_areas': [
              {
                'id': 'legacy-area',
                'market_code': '',
                'region_code': 'legacy-region',
                'city_code': 'legacy-city',
                'area_code': 'legacy-area-code',
                'active': true,
                'version': 4,
              },
              {
                'id': 'area-1',
                'market_code': 'DE',
                'region_code': 'region-1',
                'city_code': 'city-1',
                'area_code': 'area-1-code',
                'active': true,
                'version': 1,
              },
            ],
          }));
        } else if (key == 'POST /v1/professional/service-areas') {
          request.response
            ..statusCode = HttpStatus.created
            ..headers.set(HttpHeaders.etagHeader, '"1"')
            ..write(jsonEncode({
              'service_area': {
                'id': 'area-2',
                'market_code': 'DE',
                'region_code': 'region-1',
                'city_code': 'city-1',
                'area_code': 'area-2-code',
                'active': true,
                'version': 1,
              },
              'created': true,
            }));
        } else if (key == 'PATCH /v1/professional/service-areas/area-2') {
          request.response
            ..headers.set(HttpHeaders.etagHeader, '"2"')
            ..write(jsonEncode({
              'service_area': {
                'id': 'area-2',
                'market_code': 'DE',
                'region_code': 'region-1',
                'city_code': 'city-1',
                'area_code': 'area-3-code',
                'active': true,
                'version': 2,
              },
            }));
        } else if (key == 'DELETE /v1/professional/service-areas/area-2') {
          request.response
            ..headers.set(HttpHeaders.etagHeader, '"3"')
            ..write(jsonEncode({
              'service_area': {
                'id': 'area-2',
                'market_code': 'DE',
                'region_code': 'region-1',
                'city_code': 'city-1',
                'area_code': 'area-3-code',
                'active': false,
                'version': 3,
              },
            }));
        } else if (key == 'GET /v1/professional/availability') {
          request.response
            ..headers.set(HttpHeaders.etagHeader, '"4"')
            ..write(jsonEncode({
              'schedule': {
                'provider_id': 'server-owned-provider',
                'timezone': 'Europe/Berlin',
                'enabled': true,
                'version': 4,
                'weekly_windows': [
                  {
                    'service_area_id': 'area-2',
                    'weekday': 1,
                    'start_time': '09:00',
                    'end_time': '17:00',
                  },
                ],
                'exceptions': [],
              },
              'version': 4,
            }));
        } else if (key == 'PUT /v1/professional/availability') {
          request.response
            ..headers.set(HttpHeaders.etagHeader, '"5"')
            ..write(jsonEncode({
              'schedule': {
                'timezone': 'Europe/Berlin',
                'enabled': true,
                'version': 5,
                'weekly_windows': requestBodies[key]!['weekly_windows'],
                'exceptions': requestBodies[key]!['exceptions'],
              },
              'version': 5,
            }));
        } else if (key == 'DELETE /v1/professional/availability') {
          request.response
            ..headers.set(HttpHeaders.etagHeader, '"6"')
            ..write(jsonEncode({
              'schedule': {
                'timezone': 'Europe/Berlin',
                'enabled': false,
                'version': 6,
                'weekly_windows': [
                  {
                    'service_area_id': 'area-2',
                    'weekday': 1,
                    'start_time': '09:00',
                    'end_time': '17:00',
                  },
                ],
                'exceptions': [],
              },
              'version': 6,
            }));
        } else if (key == 'GET /v1/markets/DE/geography') {
          final offset = int.parse(request.uri.queryParameters['offset']!);
          request.response.write(jsonEncode({
            'market_code': 'DE',
            'catalog_version': 'catalog-7',
            'resolved_locale': 'de-DE',
            'nodes': [
              {
                'code': offset == 0 ? 'city-1' : 'city-2',
                'parent_code': 'region-1',
                'level': 'city',
                'label': offset == 0 ? 'Berlin' : 'Hamburg',
                'sort_order': offset,
              },
            ],
            'limit': 100,
            'offset': offset,
            'total': 2,
            if (offset == 0) 'next_offset': 100,
          }));
        } else {
          request.response
            ..statusCode = HttpStatus.notFound
            ..write('{"message":"not found"}');
        }
        await request.response.close();
      }());
    });

    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      accessTokenProvider: () async => 'session-token',
    );
    final repository = ProfessionalManagementRepository(api: api);

    try {
      final markets = await repository.markets();
      expect(markets, hasLength(2));
      expect(markets.last.active, isFalse);
      expect(markets.last.marketEnabled, isFalse);

      final enrolled = await repository.enrollMarket('de');
      expect(enrolled.marketCode, 'DE');
      expect(enrolled.etag, '"1"');
      final deactivatedMarket = await repository.deactivateMarket(enrolled);
      expect(deactivatedMarket.active, isFalse);
      expect(matchHeaders, contains('"1"'));

      final areas = await repository.serviceAreas();
      expect(areas, hasLength(2));
      expect(areas.first.isLegacy, isTrue);
      expect(areas.first.marketCode, isNull);

      final createdArea = await repository.createServiceArea(
        marketCode: 'de',
        regionCode: 'region-1',
        cityCode: 'city-1',
        areaCode: 'area-2-code',
      );
      expect(createdArea.id, 'area-2');
      final updatedArea = await repository.updateServiceArea(
        current: createdArea,
        regionCode: 'region-1',
        cityCode: 'city-1',
        areaCode: 'area-3-code',
      );
      expect(updatedArea.version, 2);
      final inactiveArea = await repository.deactivateServiceArea(updatedArea);
      expect(inactiveArea.active, isFalse);
      expect(
        matchHeaders.whereType<String>(),
        containsAll(['"1"', '"2"']),
      );
      await expectLater(
        repository.updateServiceArea(
          current: areas.first,
          regionCode: 'region-1',
          cityCode: 'city-1',
          areaCode: 'area-1-code',
        ),
        throwsArgumentError,
      );

      final availability = await repository.availability();
      expect(availability.etag, '"4"');
      expect(availability.schedule?.timezone, 'Europe/Berlin');
      final saved = await repository.replaceAvailability(
        input: ProviderAvailabilityScheduleInput(
          timezone: 'Europe/Berlin',
          weeklyWindows: const [
            ProviderWeeklyAvailabilityWindow(
              serviceAreaId: 'area-2',
              weekday: 1,
              startTime: '09:00',
              endTime: '17:00',
            ),
          ],
          exceptions: const [],
        ),
        etag: availability.etag,
      );
      expect(saved.version, 5);
      final paused = await repository.pauseAvailability(etag: saved.etag);
      expect(paused.schedule?.enabled, isFalse);
      expect(paused.etag, '"6"');

      final cities = await repository.geographyNodes(
        marketCode: 'de',
        locale: 'de-DE',
        parentCode: 'region-1',
      );
      expect(cities.map((node) => node.code), ['city-1', 'city-2']);
      expect(requests, contains('GET /v1/markets/DE/geography'));
      expect(
        requests,
        containsAll([
          'GET /v1/professional/markets',
          'PUT /v1/professional/markets/DE',
          'DELETE /v1/professional/markets/DE',
          'GET /v1/professional/service-areas',
          'POST /v1/professional/service-areas',
          'PATCH /v1/professional/service-areas/area-2',
          'DELETE /v1/professional/service-areas/area-2',
          'GET /v1/professional/availability',
          'PUT /v1/professional/availability',
          'DELETE /v1/professional/availability',
        ]),
      );
      expect(
        requestBodies['POST /v1/professional/service-areas']!['market_code'],
        'DE',
      );
      expect(
        requestBodies['PUT /v1/professional/availability']!['timezone'],
        'Europe/Berlin',
      );
      expect(
        matchHeaders.whereType<String>(),
        containsAll(['"1"', '"2"', '"4"', '"5"']),
      );
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('represents an absent schedule with its zero-version ETag', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        request.response
          ..statusCode = HttpStatus.noContent
          ..headers.set(HttpHeaders.etagHeader, '"0"');
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      accessTokenProvider: () async => 'session-token',
    );
    final repository = ProfessionalManagementRepository(api: api);

    try {
      final state = await repository.pauseAvailability(etag: '"0"');
      expect(state.schedule, isNull);
      expect(state.version, 0);
      expect(state.etag, '"0"');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });
}
