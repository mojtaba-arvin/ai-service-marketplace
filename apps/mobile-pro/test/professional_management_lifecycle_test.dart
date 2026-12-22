import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'test_support.dart';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/professional/professional_availability_repository.dart';
import 'package:marketplace_pro/src/professional/professional_management_view.dart';
import 'package:marketplace_pro/src/professional/professional_market_repository.dart';

void main() {
  Finder verticalScrollable() => find
      .byWidgetPredicate(
        (widget) =>
            widget is Scrollable && widget.axisDirection == AxisDirection.down,
      )
      .first;

  testWidgetsWithRealHttp(
    'updates and deactivates service areas and market membership',
    (tester) async {
      final server = await createTestHttpServer(tester);
      var membershipActive = true;
      var areaActive = true;
      var areaVersion = 4;
      var areaCode = 'CENTRAL';
      final ifMatches = <String>[];
      final requestedRegionLocales = <String?>[];
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          if (request.uri.path == '/v1/professional/markets' &&
              request.method == 'GET') {
            await _writeJson(request, {
              'markets': [
                {
                  'id': 'membership-1',
                  'market_code': 'DE',
                  'active': membershipActive,
                  'market_enabled': true,
                  'version': membershipActive ? 3 : 4,
                },
              ],
            });
          } else if (request.uri.path == '/v1/professional/markets/DE' &&
              request.method == 'DELETE') {
            ifMatches.add(request.headers.value('if-match') ?? '');
            membershipActive = false;
            await _writeJson(request, {
              'market': {
                'id': 'membership-1',
                'market_code': 'DE',
                'active': false,
                'market_enabled': true,
                'version': 4,
              },
            });
          } else if (request.uri.path == '/v1/professional/service-areas' &&
              request.method == 'GET') {
            await _writeJson(request, {
              'service_areas': [
                {
                  'id': 'area-1',
                  'market_code': 'DE',
                  'region_code': 'BY',
                  'city_code': 'MUC',
                  'area_code': areaCode,
                  'active': areaActive,
                  'version': areaVersion,
                },
              ],
            });
          } else if (request.uri.path ==
                  '/v1/professional/service-areas/area-1' &&
              request.method == 'PATCH') {
            ifMatches.add(request.headers.value('if-match') ?? '');
            final body = jsonDecode(
              await utf8.decoder.bind(request).join(),
            ) as Map<String, dynamic>;
            areaCode = body['area_code'] as String;
            areaVersion++;
            await _writeJson(request, {
              'service_area': {
                'id': 'area-1',
                'market_code': 'DE',
                'region_code': body['region_code'],
                'city_code': body['city_code'],
                'area_code': areaCode,
                'active': true,
                'version': areaVersion,
              },
            });
          } else if (request.uri.path ==
                  '/v1/professional/service-areas/area-1' &&
              request.method == 'DELETE') {
            ifMatches.add(request.headers.value('if-match') ?? '');
            areaActive = false;
            areaVersion++;
            await _writeJson(request, {
              'service_area': {
                'id': 'area-1',
                'market_code': 'DE',
                'region_code': 'BY',
                'city_code': 'MUC',
                'area_code': areaCode,
                'active': false,
                'version': areaVersion,
              },
            });
          } else if (request.uri.path == '/v1/professional/availability') {
            await _writeJson(request, {
              'schedule': null,
              'version': 0,
            }, etag: '"0"');
          } else if (request.uri.path == '/v1/markets/DE/geography') {
            final parent = request.uri.queryParameters['parent_code'];
            final offset = int.parse(
              request.uri.queryParameters['offset'] ?? '0',
            );
            if (parent == null) {
              requestedRegionLocales.add(request.uri.queryParameters['locale']);
            }
            final nodes = switch ((parent, offset)) {
              (null, 0) => [
                {'code': 'BY', 'level': 'region', 'label': 'Bavaria'},
              ],
              (null, 100) => [
                {'code': 'SN', 'level': 'region', 'label': 'Saxony'},
              ],
              ('BY', _) => [
                {'code': 'MUC', 'level': 'city', 'label': 'Munich'},
              ],
              ('MUC', _) => [
                {'code': 'NORTH', 'level': 'area', 'label': 'North Munich'},
              ],
              _ => <Map<String, dynamic>>[],
            };
            await _writeJson(request, {
              'market_code': 'DE',
              'resolved_locale': 'de',
              'catalog_version': 'v1',
              'total': parent == null ? 2 : nodes.length,
              'limit': 100,
              'offset': offset,
              'next_offset': parent == null && offset == 0 ? 100 : null,
              'nodes': nodes,
            });
          } else {
            await _writeJson(request, {
              'message': 'unexpected request',
            }, statusCode: 404);
          }
        }());
      });
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
        client: await createWidgetTestHttpClient(tester),
        accessTokenProvider: () async => 'test-access-token',
      );
      addTearDown(() async {
        api.close(force: true);
        await closeTestHttpServer(tester, server, subscription);
      });

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ProfessionalManagementView(
              markets: ProfessionalMarketRepository(api: api),
              availability: ProfessionalAvailabilityRepository(api: api),
              configuredMarketCode: 'DE',
              configuredTimezone: 'Europe/Berlin',
            ),
          ),
        ),
      );
      await pumpNetworkAndSettle(tester);
      expect(
        requestedRegionLocales.where((locale) => locale == 'de').length,
        greaterThanOrEqualTo(1),
      );

      await tester.tap(find.byTooltip('Edit service area'));
      await pumpNetworkAndSettle(tester);

      Finder geographyField(String label) => find
          .byWidgetPredicate(
            (widget) =>
                widget is DropdownButtonFormField<String> &&
                widget.decoration.labelText == label,
          )
          .last;

      await tester.tap(geographyField('Region'));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Bavaria').last);
      await pumpNetworkAndSettle(tester);

      await tester.tap(geographyField('City'));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Munich').last);
      await pumpNetworkAndSettle(tester);

      await tester.tap(geographyField('Area'));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('North Munich').last);
      await pumpNetworkAndSettle(tester);

      await tester.tap(find.widgetWithText(FilledButton, 'Save'));
      await pumpNetworkAndSettle(tester);
      expect(
        requestedRegionLocales.where((locale) => locale == 'de').length,
        greaterThanOrEqualTo(2),
      );
      expect(areaCode, 'NORTH');
      expect(ifMatches, ['"4"']);

      await tester.tap(find.byTooltip('Deactivate service area'));
      await pumpNetworkAndSettle(tester);
      expect(areaActive, isFalse);
      expect(ifMatches, ['"4"', '"5"']);

      await tester.tap(find.byTooltip('Deactivate DE'));
      await pumpNetworkAndSettle(tester);
      expect(find.text('Deactivate market membership?'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Deactivate'));
      await pumpNetworkAndSettle(tester);
      expect(membershipActive, isFalse);
      expect(ifMatches, ['"4"', '"5"', '"3"']);
      expect(
        find.text('Inactive · market enabled · version 4'),
        findsOneWidget,
      );
    },
  );

  testWidgetsWithRealHttp(
    'manages weekly availability and date exceptions with ETags',
    (tester) async {
      final server = await createTestHttpServer(tester);
      var version = 2;
      var schedule = <String, dynamic>{
        'timezone': 'Europe/Berlin',
        'enabled': true,
        'version': version,
        'weekly_windows': [
          {
            'service_area_id': 'area-1',
            'weekday': 1,
            'start_time': '09:00',
            'end_time': '12:00',
          },
        ],
        'exceptions': [
          {
            'service_area_id': 'area-1',
            'date': '2026-12-21',
            'start_time': '09:00',
            'end_time': '12:00',
            'type': 'unavailable',
          },
        ],
      };
      final ifMatches = <String>[];
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          if (request.uri.path == '/v1/professional/markets') {
            await _writeJson(request, {
              'markets': [
                {
                  'id': 'membership-1',
                  'market_code': 'DE',
                  'active': true,
                  'market_enabled': true,
                  'version': 1,
                },
              ],
            });
          } else if (request.uri.path == '/v1/professional/service-areas') {
            await _writeJson(request, {
              'service_areas': [
                {
                  'id': 'area-1',
                  'market_code': 'DE',
                  'region_code': 'BY',
                  'city_code': 'MUC',
                  'area_code': 'CENTRAL',
                  'active': true,
                  'version': 1,
                },
              ],
            });
          } else if (request.uri.path == '/v1/professional/availability' &&
              request.method == 'GET') {
            await _writeJson(request, {
              'version': version,
              'schedule': schedule,
            }, etag: '"$version"');
          } else if (request.uri.path == '/v1/professional/availability' &&
              request.method == 'PUT') {
            ifMatches.add(request.headers.value('if-match') ?? '');
            final body = jsonDecode(
              await utf8.decoder.bind(request).join(),
            ) as Map<String, dynamic>;
            if (body['timezone'] != 'Europe/Berlin') {
              await _writeJson(request, {
                'message': 'invalid timezone',
              }, statusCode: HttpStatus.unprocessableEntity);
              return;
            }
            version++;
            schedule = {
              'timezone': body['timezone'],
              'enabled': true,
              'version': version,
              'weekly_windows': body['weekly_windows'],
              'exceptions': body['exceptions'],
            };
            await _writeJson(request, {
              'version': version,
              'schedule': schedule,
            }, etag: '"$version"');
          } else if (request.uri.path == '/v1/professional/availability' &&
              request.method == 'DELETE') {
            ifMatches.add(request.headers.value('if-match') ?? '');
            version++;
            schedule = {...schedule, 'enabled': false, 'version': version};
            request.response
              ..statusCode = HttpStatus.noContent
              ..headers.set('ETag', '"$version"');
            await request.response.close();
          } else if (request.uri.path == '/v1/markets/DE/geography') {
            await _writeJson(request, {
              'market_code': 'DE',
              'resolved_locale': 'de',
              'catalog_version': 'v1',
              'total': 0,
              'limit': 100,
              'offset': 0,
              'next_offset': null,
              'nodes': [],
            });
          } else {
            await _writeJson(request, {
              'message': 'unexpected request',
            }, statusCode: 404);
          }
        }());
      });
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
        client: await createWidgetTestHttpClient(tester),
        accessTokenProvider: () async => 'test-access-token',
      );
      addTearDown(() async {
        api.close(force: true);
        await closeTestHttpServer(tester, server, subscription);
      });

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ProfessionalManagementView(
              markets: ProfessionalMarketRepository(api: api),
              availability: ProfessionalAvailabilityRepository(api: api),
              configuredMarketCode: 'DE',
              configuredTimezone: 'Europe/Berlin',
            ),
          ),
        ),
      );
      await pumpNetworkAndSettle(tester);

      Finder field(String label) => find.byWidgetPredicate(
        (widget) =>
            widget is TextField && widget.decoration?.labelText == label,
      );
      // Text fields add horizontal scrollables, so reveal schedule inputs in the vertical list.
      await tester.scrollUntilVisible(
        field('IANA timezone (for example Europe/Berlin)'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.enterText(
        field('IANA timezone (for example Europe/Berlin)').last,
        'Invalid/Timezone',
      );
      await tester.scrollUntilVisible(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
      );
      await pumpNetworkAndSettle(tester);
      expect(schedule['version'], 2);
      expect(schedule['weekly_windows'], hasLength(1));
      await tester.scrollUntilVisible(
        field('IANA timezone (for example Europe/Berlin)'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.enterText(
        field('IANA timezone (for example Europe/Berlin)').last,
        'Europe/Berlin',
      );

      await tester.scrollUntilVisible(
        find.byTooltip('Remove availability window'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(find.byTooltip('Remove availability window'));
      await pumpNetworkAndSettle(tester);
      expect(schedule['weekly_windows'], isEmpty);

      await tester.scrollUntilVisible(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
      );
      await pumpNetworkAndSettle(tester);
      expect(schedule['weekly_windows'], hasLength(1));

      await tester.scrollUntilVisible(
        field('Date (YYYY-MM-DD)'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.enterText(field('Date (YYYY-MM-DD)').last, '2026-12-22');
      await tester.scrollUntilVisible(
        find.widgetWithText(OutlinedButton, 'Add date exception'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(
        find.widgetWithText(OutlinedButton, 'Add date exception'),
      );
      await pumpNetworkAndSettle(tester);
      expect(schedule['exceptions'], hasLength(2));

      const newExceptionTitle = '2026-12-22: unavailable';
      await tester.scrollUntilVisible(
        find.text(newExceptionTitle),
        240,
        scrollable: verticalScrollable(),
      );
      final newExceptionTile = find.ancestor(
        of: find.text(newExceptionTitle),
        matching: find.byType(ListTile),
      );
      await tester.tap(
        find.descendant(
          of: newExceptionTile,
          matching: find.byTooltip('Remove date exception'),
        ),
      );
      await pumpNetworkAndSettle(tester);
      expect(schedule['exceptions'], hasLength(1));

      await tester.scrollUntilVisible(
        find.widgetWithText(OutlinedButton, 'Pause availability'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(
        find.widgetWithText(OutlinedButton, 'Pause availability'),
      );
      await pumpNetworkAndSettle(tester);
      expect(schedule['enabled'], isFalse);
      // Return to the top of the long management form before checking its status summary.
      await tester.drag(verticalScrollable(), const Offset(0, 10000));
      await tester.pumpAndSettle();
      expect(find.textContaining('Paused · Europe/Berlin'), findsOneWidget);

      await tester.scrollUntilVisible(
        find.widgetWithText(OutlinedButton, 'Resume availability'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(
        find.widgetWithText(OutlinedButton, 'Resume availability'),
      );
      await pumpNetworkAndSettle(tester);
      expect(schedule['enabled'], isTrue);
      expect(schedule['weekly_windows'], hasLength(1));
      expect(schedule['exceptions'], hasLength(1));
      expect(ifMatches, ['"2"', '"2"', '"3"', '"4"', '"5"', '"6"', '"7"']);
    },
  );
}

Future<void> _writeJson(
  HttpRequest request,
  Map<String, Object?> body, {
  int statusCode = HttpStatus.ok,
  String? etag,
}) async {
  request.response
    ..statusCode = statusCode
    ..headers.contentType = ContentType.json;
  if (etag != null) request.response.headers.set('ETag', etag);
  request.response.write(jsonEncode(body));
  await request.response.close();
}
