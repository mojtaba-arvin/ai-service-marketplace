import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'test_support.dart';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/professional/professional_availability_repository.dart';

void main() {
  test('reads a missing schedule with the zero-version ETag', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        request.response
          ..statusCode = HttpStatus.ok
          ..headers.contentType = ContentType.json
          ..headers.set('ETag', '"0"')
          ..write('{"schedule":null,"version":0}');
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      final current = await ProfessionalAvailabilityRepository(api: api).get();
      expect(current.exists, isFalse);
      expect(current.version, 0);
      expect(current.etag, '"0"');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('replaces schedule with ETag round-trip', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    Map<String, dynamic>? received;
    String? ifMatch;
    final subscription = server.listen((request) {
      unawaited(() async {
        ifMatch = request.headers.value('If-Match');
        received = jsonDecode(
          await utf8.decoder.bind(request).join(),
        ) as Map<String, dynamic>;
        request.response
          ..statusCode = HttpStatus.ok
          ..headers.contentType = ContentType.json
          ..headers.set('ETag', '"1"')
          ..write(
            jsonEncode({
              'schedule': {
                'timezone': 'Europe/Berlin',
                'enabled': true,
                'version': 1,
                'weekly_windows': [
                  {
                    'service_area_id': 'area-1',
                    'weekday': 1,
                    'start_time': '09:00',
                    'end_time': '17:00',
                  },
                ],
                'exceptions': [],
              },
              'version': 1,
            }),
          );
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      const current = VersionedProfessionalAvailability(
        schedule: null,
        etag: '"0"',
        version: 0,
      );
      const input = ProfessionalAvailabilityScheduleInput(
        timezone: 'Europe/Berlin',
        weeklyWindows: [
          ProfessionalWeeklyAvailabilityWindow(
            serviceAreaId: 'area-1',
            weekday: 1,
            startTime: '09:00',
            endTime: '17:00',
          ),
        ],
        exceptions: [],
      );
      final updated = await ProfessionalAvailabilityRepository(api: api)
          .replace(current: current, input: input);
      expect(ifMatch, '"0"');
      expect(received?['timezone'], 'Europe/Berlin');
      expect((received?['weekly_windows'] as List).length, 1);
      expect(updated.version, 1);
      expect(updated.etag, '"1"');
      expect(updated.schedule?.weeklyWindows.single.serviceAreaId, 'area-1');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('pauses without discarding the retained schedule snapshot', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    String? ifMatch;
    final subscription = server.listen((request) {
      unawaited(() async {
        ifMatch = request.headers.value('If-Match');
        request.response
          ..statusCode = HttpStatus.ok
          ..headers.contentType = ContentType.json
          ..headers.set('ETag', '"3"')
          ..write(
            jsonEncode({
              'schedule': {
                'timezone': 'UTC',
                'enabled': false,
                'version': 3,
                'weekly_windows': [],
                'exceptions': [],
              },
              'version': 3,
            }),
          );
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      const schedule = ProfessionalAvailabilitySchedule(
        timezone: 'UTC',
        enabled: true,
        version: 2,
        weeklyWindows: [],
        exceptions: [],
      );
      const current = VersionedProfessionalAvailability(
        schedule: schedule,
        etag: '"2"',
        version: 2,
      );
      final paused = await ProfessionalAvailabilityRepository(api: api)
          .pause(current);
      expect(ifMatch, '"2"');
      expect(paused.version, 3);
      expect(paused.enabled, isFalse);
      expect(paused.schedule?.timezone, 'UTC');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('rejects weak ETags and mismatched schedule versions', () async {
    const weak = VersionedProfessionalAvailability(
      schedule: null,
      etag: 'W/"0"',
      version: 0,
    );
    final api = MarketplaceApi(baseUri: Uri.parse('https://example.invalid/'));
    try {
      await expectLater(
        ProfessionalAvailabilityRepository(api: api).replace(
          current: weak,
          input: const ProfessionalAvailabilityScheduleInput(
            timezone: 'UTC',
            weeklyWindows: [],
            exceptions: [],
          ),
        ),
        throwsA(isA<FormatException>()),
      );

      const mismatch = VersionedProfessionalAvailability(
        schedule: ProfessionalAvailabilitySchedule(
          timezone: 'UTC',
          enabled: true,
          version: 1,
          weeklyWindows: [],
          exceptions: [],
        ),
        etag: '"2"',
        version: 2,
      );
      await expectLater(
        ProfessionalAvailabilityRepository(api: api).replace(
          current: mismatch,
          input: const ProfessionalAvailabilityScheduleInput(
            timezone: 'UTC',
            weeklyWindows: [],
            exceptions: [],
          ),
        ),
        throwsA(isA<ArgumentError>()),
      );
    } finally {
      api.close(force: true);
    }
  });

  test('handles a 204 pause response without inventing a schedule', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        expect(request.headers.value('If-Match'), '"0"');
        request.response
          ..statusCode = HttpStatus.noContent
          ..headers.set('ETag', '"0"');
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      const current = VersionedProfessionalAvailability(
        schedule: null,
        etag: '"0"',
        version: 0,
      );
      final paused = await ProfessionalAvailabilityRepository(api: api)
          .pause(current);
      expect(paused.exists, isFalse);
      expect(paused.version, 0);
      expect(paused.etag, '"0"');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('propagates stale conflicts without retrying', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    var requests = 0;
    final subscription = server.listen((request) {
      unawaited(() async {
        requests++;
        request.response
          ..statusCode = HttpStatus.conflict
          ..headers.contentType = ContentType.json
          ..write('{"message":"stale version","code":"version_conflict"}');
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      const current = VersionedProfessionalAvailability(
        schedule: null,
        etag: '"0"',
        version: 0,
      );
      await expectLater(
        ProfessionalAvailabilityRepository(api: api).replace(
          current: current,
          input: const ProfessionalAvailabilityScheduleInput(
            timezone: 'UTC',
            weeklyWindows: [],
            exceptions: [],
          ),
        ),
        throwsA(
          isA<ApiException>().having(
            (error) => error.isConflict,
            'isConflict',
            isTrue,
          ),
        ),
      );
      expect(requests, 1);
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('reads a populated schedule with its exact ETag', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        request.response
          ..statusCode = HttpStatus.ok
          ..headers.contentType = ContentType.json
          ..headers.set('ETag', '"4"')
          ..write(
            jsonEncode({
              'version': 4,
              'schedule': {
                'timezone': 'Europe/Berlin',
                'enabled': true,
                'version': 4,
                'weekly_windows': [
                  {
                    'service_area_id': 'area-1',
                    'weekday': 2,
                    'start_time': '09:00',
                    'end_time': '17:00',
                  },
                ],
                'exceptions': [
                  {
                    'service_area_id': 'area-1',
                    'date': '2026-12-24',
                    'start_time': '09:00',
                    'end_time': '12:00',
                    'type': 'available',
                  },
                ],
              },
            }),
          );
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      final current = await ProfessionalAvailabilityRepository(api: api).get();
      expect(current.etag, '"4"');
      expect(current.version, 4);
      expect(current.schedule?.weeklyWindows.single.weekday, 2);
      expect(current.schedule?.exceptions.single.date, '2026-12-24');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('propagates precondition-required without retrying', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    var requests = 0;
    final subscription = server.listen((request) {
      unawaited(() async {
        requests++;
        expect(request.headers.value('If-Match'), '"0"');
        request.response
          ..statusCode = 428
          ..headers.contentType = ContentType.json
          ..write(
            jsonEncode({
              'message': 'If-Match required',
              'code': 'precondition_required',
            }),
          );
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      const current = VersionedProfessionalAvailability(
        schedule: null,
        etag: '"0"',
        version: 0,
      );
      await expectLater(
        ProfessionalAvailabilityRepository(api: api).replace(
          current: current,
          input: const ProfessionalAvailabilityScheduleInput(
            timezone: 'UTC',
            weeklyWindows: [],
            exceptions: [],
          ),
        ),
        throwsA(
          isA<ApiException>().having(
            (error) => error.isPreconditionRequired,
            'isPreconditionRequired',
            isTrue,
          ),
        ),
      );
      expect(requests, 1);
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('204 pause preserves the schedule snapshot as disabled', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        expect(request.headers.value('If-Match'), '"2"');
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
      const schedule = ProfessionalAvailabilitySchedule(
        timezone: 'Europe/Berlin',
        enabled: true,
        version: 2,
        weeklyWindows: [
          ProfessionalWeeklyAvailabilityWindow(
            serviceAreaId: 'area-1',
            weekday: 2,
            startTime: '09:00',
            endTime: '17:00',
          ),
        ],
        exceptions: [],
      );
      const current = VersionedProfessionalAvailability(
        schedule: schedule,
        etag: '"2"',
        version: 2,
      );
      final paused = await ProfessionalAvailabilityRepository(api: api)
          .pause(current);
      expect(paused.enabled, isFalse);
      expect(paused.version, 3);
      expect(paused.schedule?.weeklyWindows.single.serviceAreaId, 'area-1');
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test('uses authenticated GET, PUT and DELETE availability routes', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final calls = <String>[];
    final authorization = <String?>[];
    final ifMatch = <String?>[];
    final subscription = server.listen((request) {
      unawaited(() async {
        calls.add('${request.method} ${request.uri.path}');
        authorization.add(
          request.headers.value(HttpHeaders.authorizationHeader),
        );
        ifMatch.add(request.headers.value('If-Match'));
        request.response.headers.contentType = ContentType.json;
        if (request.method == 'GET') {
          request.response
            ..statusCode = HttpStatus.ok
            ..headers.set('ETag', '"0"')
            ..write('{"schedule":null,"version":0}');
        } else if (request.method == 'PUT') {
          request.response
            ..statusCode = HttpStatus.ok
            ..headers.set('ETag', '"1"')
            ..write(
              jsonEncode({
                'version': 1,
                'schedule': {
                  'timezone': 'UTC',
                  'enabled': true,
                  'version': 1,
                  'weekly_windows': [],
                  'exceptions': [],
                },
              }),
            );
        } else {
          request.response
            ..statusCode = HttpStatus.noContent
            ..headers.set('ETag', '"2"');
        }
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      final repository = ProfessionalAvailabilityRepository(api: api);
      final current = await repository.get();
      final updated = await repository.replace(
        current: current,
        input: const ProfessionalAvailabilityScheduleInput(
          timezone: 'UTC',
          weeklyWindows: [],
          exceptions: [],
        ),
      );
      final paused = await repository.pause(updated);
      expect(paused.version, 2);
      expect(calls, [
        'GET /v1/professional/availability',
        'PUT /v1/professional/availability',
        'DELETE /v1/professional/availability',
      ]);
      expect(authorization, List.filled(3, 'Bearer session-token'));
      expect(ifMatch, [null, '"0"', '"1"']);
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });
}
