import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/professional/professional_availability_repository.dart';
import 'package:marketplace_pro/src/professional/professional_management_view.dart';
import 'package:marketplace_pro/src/professional/professional_market_repository.dart';

import 'test_support.dart';

void main() {
  Finder verticalScrollable() => find
      .byWidgetPredicate(
        (widget) =>
            widget is Scrollable && widget.axisDirection == AxisDirection.down,
      )
      .first;

  testWidgetsWithRealHttp(
    'keeps geography disabled until market enrollment is confirmed',
    (tester) async {
      final server = await createTestHttpServer(tester);
      var requests = 0;
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        requests++;
        unawaited(request.response.close());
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
            body: ProfessionalGeographySelector(
              markets: ProfessionalMarketRepository(api: api),
              marketCode: 'DE',
              enabled: false,
              onChanged: (region, city, area) {},
            ),
          ),
        ),
      );

      expect(
        find.text('Enroll in the configured market first'),
        findsOneWidget,
      );
      expect(requests, 0);
    },
  );

  testWidgetsWithRealHttp(
    'loads dependent geography only from the selected market',
    (tester) async {
      final server = await createTestHttpServer(tester);
      final requestedParents = <String?>[];
      final requestedOffsets = <int>[];
      final requestedLocales = <String?>[];
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          final parent = request.uri.queryParameters['parent_code'];
          final offset = int.parse(
            request.uri.queryParameters['offset'] ?? '0',
          );
          requestedParents.add(parent);
          requestedOffsets.add(offset);
          requestedLocales.add(request.uri.queryParameters['locale']);

          late final List<Map<String, dynamic>> nodes;
          late final int total;
          int? nextOffset;
          if (parent == null && offset == 0) {
            nodes = [
              {'code': 'DE-BY', 'level': 'region', 'label': 'Bavaria'},
            ];
            total = 2;
            nextOffset = 1;
          } else if (parent == null && offset == 1) {
            nodes = [
              {'code': 'DE-HE', 'level': 'region', 'label': 'Hesse'},
            ];
            total = 2;
          } else if (parent == 'DE-BY' && offset == 0) {
            nodes = [
              {
                'code': 'DE-BY-MUC',
                'level': 'city',
                'label': 'Munich',
                'parent_code': 'DE-BY',
              },
            ];
            total = 1;
          } else if (parent == 'DE-BY-MUC' && offset == 0) {
            nodes = [
              {
                'code': 'DE-BY-MUC-1',
                'level': 'area',
                'label': 'Central Munich',
                'parent_code': 'DE-BY-MUC',
              },
            ];
            total = 1;
          } else {
            nodes = [];
            total = 0;
          }
          request.response
            ..statusCode = HttpStatus.ok
            ..headers.contentType = ContentType.json
            ..write(
              jsonEncode({
                'market_code': 'DE',
                'resolved_locale': 'en',
                'catalog_version': 'v1',
                'total': total,
                'limit': 100,
                'offset': offset,
                'next_offset': nextOffset,
                'nodes': nodes,
              }),
            );
          await request.response.close();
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

      String? selectedRegion;
      String? selectedCity;
      String? selectedArea;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ProfessionalGeographySelector(
              markets: ProfessionalMarketRepository(api: api),
              marketCode: 'DE',
              enabled: true,
              onChanged: (region, city, area) {
                selectedRegion = region;
                selectedCity = city;
                selectedArea = area;
              },
            ),
          ),
        ),
      );
      await pumpNetworkAndSettle(tester);

      final dropdowns = find.byType(DropdownButtonFormField<String>);
      expect(dropdowns, findsNWidgets(3));
      final semantics = tester.ensureSemantics();
      expect(find.bySemanticsLabel('Region'), findsOneWidget);
      semantics.dispose();
      await tester.tap(dropdowns.at(0));
      await pumpNetworkAndSettle(tester);
      expect(find.text('Hesse'), findsOneWidget);
      await tester.tap(find.text('Bavaria').last);
      await pumpNetworkAndSettle(tester);

      await tester.tap(dropdowns.at(1));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Munich').last);
      await pumpNetworkAndSettle(tester);

      await tester.tap(dropdowns.at(2));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Central Munich').last);
      await pumpNetworkAndSettle(tester);

      expect(requestedParents, [null, null, 'DE-BY', 'DE-BY-MUC']);
      expect(requestedOffsets, [0, 1, 0, 0]);
      expect(requestedLocales, [null, 'en', null, null]);
      expect(selectedRegion, 'DE-BY');
      expect(selectedCity, 'DE-BY-MUC');
      expect(selectedArea, 'DE-BY-MUC-1');
    },
  );
  testWidgetsWithRealHttp(
    'distinguishes an empty geography catalog from an unavailable one',
    (tester) async {
      final server = (await tester.runAsync(
        () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
      ))!;
      var requests = 0;
      late StreamSubscription<HttpRequest> subscription;
      await tester.runAsync(() async {
        subscription = server.listen((request) {
          unawaited(() async {
            requests++;
            if (request.uri.path.endsWith('/FR/geography')) {
              request.response
                ..statusCode = HttpStatus.serviceUnavailable
                ..headers.contentType = ContentType.json
                ..write(
                  jsonEncode({
                    'code': 'geography_unavailable',
                    'message': 'The market geography catalog is temporarily unavailable.',
                  }),
                );
            } else {
              request.response
                ..statusCode = HttpStatus.ok
                ..headers.contentType = ContentType.json
                ..write(
                  jsonEncode({
                    'market_code': 'DE',
                    'resolved_locale': 'de',
                    'catalog_version': 'v1',
                    'total': 0,
                    'limit': 100,
                    'offset': 0,
                    'next_offset': null,
                    'nodes': [],
                  }),
                );
            }
            await request.response.close();
          }());
        });
      });
      final client = await createWidgetTestHttpClient(tester);
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
        client: client,
      );
      addTearDown(() async {
        api.close(force: true);
        await closeTestHttpServer(tester, server, subscription);
      });

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ProfessionalGeographySelector(
              markets: ProfessionalMarketRepository(api: api),
              marketCode: 'DE',
              enabled: true,
              onChanged: (region, city, area) {},
            ),
          ),
        ),
      );
      await pumpNetworkAndSettle(tester);
      expect(
        find.text('The selected market has no published regions.'),
        findsOneWidget,
      );
      expect(requests, 1);

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ProfessionalGeographySelector(
              markets: ProfessionalMarketRepository(api: api),
              marketCode: 'FR',
              enabled: true,
              onChanged: (region, city, area) {},
            ),
          ),
        ),
      );
      await pumpNetworkAndSettle(tester);
      expect(
        find.text('The market geography catalog is unavailable.'),
        findsOneWidget,
      );
      expect(find.text('Retry geography catalog'), findsOneWidget);
      expect(requests, 2);
    },
  );

  testWidgetsWithRealHttp(
    'shows legacy service areas as read-only and blocks disabled markets',
    (tester) async {
      final server = await createTestHttpServer(tester);
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          request.response
            ..statusCode = HttpStatus.ok
            ..headers.contentType = ContentType.json;
          if (request.uri.path == '/v1/professional/markets') {
            request.response.write(
              jsonEncode({
                'markets': [
                  {
                    'id': 'membership-1',
                    'market_code': 'DE',
                    'active': true,
                    'market_enabled': false,
                    'version': 1,
                  },
                ],
              }),
            );
          } else if (request.uri.path == '/v1/professional/service-areas') {
            request.response.write(
              jsonEncode({
                'service_areas': [
                  {
                    'id': 'legacy-1',
                    'region_code': 'legacy-region',
                    'city_code': 'legacy-city',
                    'area_code': 'legacy-area',
                    'active': true,
                    'version': 1,
                  },
                  {
                    'id': 'area-1',
                    'market_code': 'DE',
                    'region_code': 'BY',
                    'city_code': 'MUC',
                    'area_code': 'CENTRAL',
                    'active': true,
                    'version': 2,
                  },
                ],
              }),
            );
          } else {
            request.response.headers.set('ETag', '"0"');
            request.response.write('{"schedule":null,"version":0}');
          }
          await request.response.close();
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

      expect(find.text('Legacy unscoped area'), findsOneWidget);
      expect(find.textContaining('Market unknown'), findsOneWidget);
      expect(find.textContaining('Active · market disabled'), findsOneWidget);
      final addArea = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Add service area'),
      );
      await tester.scrollUntilVisible(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
        240,
        scrollable: verticalScrollable(),
      );
      final addWindow = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
      );
      expect(addArea.onPressed, isNull);
      expect(addWindow.onPressed, isNull);
      expect(find.text('Enroll in DE'), findsNothing);
      expect(
        find.byTooltip('Edit requires active membership in an enabled market'),
        findsNothing,
      );
      expect(find.byTooltip('Deactivate service area'), findsNothing);
    },
  );

  testWidgetsWithRealHttp(
    'refreshes authoritative state after a service-area conflict',
    (tester) async {
      final server = await createTestHttpServer(tester);
      final calls = <String>[];
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          calls.add('${request.method} ${request.uri.path}');
          request.response.headers.contentType = ContentType.json;
          if (request.uri.path == '/v1/professional/markets') {
            request.response
              ..statusCode = HttpStatus.ok
              ..write(
                jsonEncode({
                  'markets': [
                    {
                      'id': 'membership-1',
                      'market_code': 'DE',
                      'active': true,
                      'market_enabled': true,
                      'version': 1,
                    },
                  ],
                }),
              );
          } else if (request.uri.path == '/v1/professional/service-areas') {
            if (request.method == 'POST') {
              request.response
                ..statusCode = HttpStatus.conflict
                ..write(
                  '{"message":"stale service area","code":"version_conflict"}',
                );
            } else {
              request.response
                ..statusCode = HttpStatus.ok
                ..write('{"service_areas":[]}');
            }
          } else if (request.uri.path == '/v1/professional/availability') {
            request.response
              ..statusCode = HttpStatus.ok
              ..headers.set('ETag', '"0"')
              ..write('{"schedule":null,"version":0}');
          } else {
            final parent = request.uri.queryParameters['parent_code'];
            final nodes = switch (parent) {
              null => [
                {'code': 'DE-BY', 'level': 'region', 'label': 'Bavaria'},
              ],
              'DE-BY' => [
                {
                  'code': 'DE-BY-MUC',
                  'level': 'city',
                  'label': 'Munich',
                  'parent_code': 'DE-BY',
                },
              ],
              'DE-BY-MUC' => [
                {
                  'code': 'DE-BY-MUC-1',
                  'level': 'area',
                  'label': 'Central Munich',
                  'parent_code': 'DE-BY-MUC',
                },
              ],
              _ => <Map<String, dynamic>>[],
            };
            request.response
              ..statusCode = HttpStatus.ok
              ..write(
                jsonEncode({
                  'market_code': 'DE',
                  'resolved_locale': 'de',
                  'catalog_version': 'v1',
                  'total': nodes.length,
                  'limit': 100,
                  'offset': 0,
                  'next_offset': null,
                  'nodes': nodes,
                }),
              );
          }
          await request.response.close();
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

      final dropdowns = find.byType(DropdownButtonFormField<String>);
      await tester.tap(dropdowns.at(1));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Bavaria').last);
      await pumpNetworkAndSettle(tester);

      await tester.tap(dropdowns.at(2));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Munich').last);
      await pumpNetworkAndSettle(tester);

      await tester.tap(dropdowns.at(3));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Central Munich').last);
      await pumpNetworkAndSettle(tester);

      final addArea = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Add service area'),
      );
      expect(addArea.onPressed, isNotNull);
      await tester.tap(find.widgetWithText(FilledButton, 'Add service area'));
      await pumpNetworkAndSettle(tester);

      expect(
        calls.where((call) => call == 'POST /v1/professional/service-areas'),
        hasLength(1),
      );
      expect(
        find.textContaining('The server rejected a stale version.'),
        findsOneWidget,
      );
    },
  );

  testWidgetsWithRealHttp(
    'keeps a paused availability schedule read-only until resumed',
    (tester) async {
      final server = await createTestHttpServer(tester);
      final calls = <String>[];
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          calls.add('${request.method} ${request.uri.path}');
          request.response.headers.contentType = ContentType.json;
          if (request.uri.path == '/v1/professional/markets') {
            request.response.write(
              jsonEncode({
                'markets': [
                  {
                    'id': 'membership-1',
                    'market_code': 'DE',
                    'active': true,
                    'market_enabled': true,
                    'version': 1,
                  },
                ],
              }),
            );
          } else if (request.uri.path == '/v1/professional/service-areas') {
            request.response.write(
              jsonEncode({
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
              }),
            );
          } else if (request.uri.path == '/v1/professional/availability') {
            request.response.headers.set('ETag', '"2"');
            request.response.write(
              jsonEncode({
                'version': 2,
                'schedule': {
                  'timezone': 'Europe/Berlin',
                  'enabled': false,
                  'version': 2,
                  'weekly_windows': [
                    {
                      'service_area_id': 'area-1',
                      'weekday': 1,
                      'start_time': '09:00',
                      'end_time': '17:00',
                    },
                  ],
                  'exceptions': [
                    {
                      'service_area_id': 'area-1',
                      'date': '2026-12-20',
                      'start_time': '09:00',
                      'end_time': '17:00',
                      'type': 'unavailable',
                    },
                  ],
                },
              }),
            );
          } else {
            request.response.write(
              jsonEncode({
                'market_code': 'DE',
                'resolved_locale': 'de',
                'catalog_version': 'v1',
                'total': 0,
                'limit': 100,
                'offset': 0,
                'next_offset': null,
                'nodes': [],
              }),
            );
          }
          await request.response.close();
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
      await tester.scrollUntilVisible(
        find.text(
          'Availability is paused. Resume it before editing; saving schedule changes activates it.',
        ),
        240,
        scrollable: verticalScrollable(),
      );

      expect(
        find.text(
          'Availability is paused. Resume it before editing; saving schedule changes activates it.',
        ),
        findsOneWidget,
      );
      await tester.scrollUntilVisible(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
        240,
        scrollable: verticalScrollable(),
      );
      expect(
        tester
            .widget<FilledButton>(
              find.widgetWithText(
                FilledButton,
                'Add weekly availability window',
              ),
            )
            .onPressed,
        isNull,
      );
      await tester.scrollUntilVisible(
        find.widgetWithText(OutlinedButton, 'Add date exception'),
        240,
        scrollable: verticalScrollable(),
      );
      expect(
        tester
            .widget<OutlinedButton>(
              find.widgetWithText(OutlinedButton, 'Add date exception'),
            )
            .onPressed,
        isNull,
      );
      expect(
        tester
            .widget<OutlinedButton>(
              find.widgetWithText(OutlinedButton, 'Resume availability'),
            )
            .onPressed,
        isNotNull,
      );
      Finder iconButtonWithTooltip(String tooltip) => find.byWidgetPredicate(
        (widget) => widget is IconButton && widget.tooltip == tooltip,
      );
      expect(
        tester
            .widget<IconButton>(
              iconButtonWithTooltip('Remove availability window'),
            )
            .onPressed,
        isNull,
      );
      expect(
        tester
            .widget<IconButton>(iconButtonWithTooltip('Remove date exception'))
            .onPressed,
        isNull,
      );
      expect(calls.where((call) => call.startsWith('PUT ')), isEmpty);
    },
  );

  testWidgetsWithRealHttp('announces market geography loading accessibly', (
    tester,
  ) async {
    final server = await createTestHttpServer(tester);
    final responseGate = Completer<void>();
    final subscription = await listenTestHttpServer(tester, server, (request) {
      unawaited(() async {
        await responseGate.future;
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
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: await createWidgetTestHttpClient(tester),
      accessTokenProvider: () async => 'test-access-token',
    );
    final semantics = tester.ensureSemantics();
    var semanticsDisposed = false;
    void disposeSemantics() {
      if (!semanticsDisposed) {
        semantics.dispose();
        semanticsDisposed = true;
      }
    }

    addTearDown(() async {
      disposeSemantics();
      api.close(force: true);
      await closeTestHttpServer(tester, server, subscription);
    });

    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: ProfessionalGeographySelector(
            markets: ProfessionalMarketRepository(api: api),
            marketCode: 'DE',
            enabled: true,
            onChanged: (region, city, area) {},
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.bySemanticsLabel('Loading market geography'), findsOneWidget);
    disposeSemantics();
    responseGate.complete();
    await pumpNetworkAndSettle(tester);
    expect(
      find.text('The selected market has no published regions.'),
      findsOneWidget,
    );
  });

  testWidgetsWithRealHttp(
    'clears prior market regions and ignores a late previous catalog response',
    (tester) async {
      final server = await createTestHttpServer(tester);
      final austriaGate = Completer<void>();
      final franceGate = Completer<void>();
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          final marketCode = request.uri.path.split('/')[3];
          if (marketCode == 'AT') await austriaGate.future;
          if (marketCode == 'FR') await franceGate.future;
          final region = switch (marketCode) {
            'DE' => ('DE-BY', 'Bavaria'),
            'AT' => ('AT-WIEN', 'Vienna'),
            _ => ('FR-IDF', 'Ile-de-France'),
          };
          await _writeJson(request, {
            'market_code': marketCode,
            'resolved_locale': 'en',
            'catalog_version': 'v1',
            'total': 1,
            'limit': 100,
            'offset': 0,
            'next_offset': null,
            'nodes': [
              {'code': region.$1, 'level': 'region', 'label': region.$2},
            ],
          });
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

      Widget selector(String marketCode) => MaterialApp(
        home: Scaffold(
          body: ProfessionalGeographySelector(
            key: const ValueKey('market-geography'),
            markets: ProfessionalMarketRepository(api: api),
            marketCode: marketCode,
            enabled: true,
            onChanged: (region, city, area) {},
          ),
        ),
      );
      List<String?> regionCodes() {
        final dropdown = tester.widget<DropdownButton<String>>(
          find.descendant(
            of: find.byType(DropdownButtonFormField<String>).first,
            matching: find.byType(DropdownButton<String>),
          ),
        );
        return dropdown.items!.map((item) => item.value).toList();
      }

      await tester.pumpWidget(selector('DE'));
      await pumpNetworkAndSettle(tester);
      expect(regionCodes(), contains('DE-BY'));

      await tester.pumpWidget(selector('AT'));
      await tester.pump();
      expect(regionCodes(), isEmpty);

      await tester.pumpWidget(selector('FR'));
      await tester.pump();
      expect(regionCodes(), isEmpty);

      franceGate.complete();
      await pumpNetworkAndSettle(tester);
      expect(regionCodes(), contains('FR-IDF'));

      austriaGate.complete();
      await pumpNetworkAndSettle(tester);
      expect(regionCodes(), contains('FR-IDF'));
      expect(regionCodes(), isNot(contains('AT-WIEN')));
    },
  );

  testWidgetsWithRealHttp('shows explicit empty management states', (
    tester,
  ) async {
    final server = await createTestHttpServer(tester);
    final subscription = await listenTestHttpServer(tester, server, (request) {
      unawaited(() async {
        if (request.uri.path == '/v1/professional/markets') {
          await _writeJson(request, {'markets': []});
        } else if (request.uri.path == '/v1/professional/service-areas') {
          await _writeJson(request, {'service_areas': []});
        } else if (request.uri.path == '/v1/professional/availability') {
          await _writeJson(request, {
            'schedule': null,
            'version': 0,
          }, etag: '"0"');
        } else {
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

    expect(find.text('No market memberships are registered.'), findsOneWidget);
    expect(find.text('No service areas are registered.'), findsOneWidget);
    expect(find.text('No schedule saved · version 0'), findsOneWidget);
    expect(
      tester
          .widget<FilledButton>(
            find.widgetWithText(FilledButton, 'Enroll in DE'),
          )
          .onPressed,
      isNotNull,
    );
  });

  testWidgetsWithRealHttp(
    'does not offer enrollment or editing for an inactive disabled market',
    (tester) async {
      final server = await createTestHttpServer(tester);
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
                  'active': false,
                  'market_enabled': false,
                  'version': 2,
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
                  'version': 2,
                },
              ],
            });
          } else {
            await _writeJson(request, {
              'schedule': null,
              'version': 0,
            }, etag: '"0"');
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

      expect(find.textContaining('Inactive · market disabled'), findsOneWidget);
      expect(find.text('Enroll in DE'), findsNothing);
      Finder iconButtonWithTooltip(String tooltip) => find.byWidgetPredicate(
        (widget) => widget is IconButton && widget.tooltip == tooltip,
      );
      expect(
        tester
            .widget<IconButton>(
              iconButtonWithTooltip(
                'Edit requires active membership in an enabled market',
              ),
            )
            .onPressed,
        isNull,
      );
      expect(
        tester
            .widget<IconButton>(
              iconButtonWithTooltip('Deactivate service area'),
            )
            .onPressed,
        isNotNull,
      );
    },
  );

  testWidgetsWithRealHttp(
    'rejects invalid weekly availability windows and announces the error',
    (tester) async {
      final server = await createTestHttpServer(tester);
      final calls = <String>[];
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          calls.add('${request.method} ${request.uri.path}');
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
          } else if (request.uri.path == '/v1/professional/availability') {
            await _writeJson(request, {
              'schedule': null,
              'version': 0,
            }, etag: '"0"');
          } else {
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
          }
        }());
      });
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
        client: await createWidgetTestHttpClient(tester),
        accessTokenProvider: () async => 'test-access-token',
      );
      final semantics = tester.ensureSemantics();
      var semanticsDisposed = false;
      void disposeSemantics() {
        if (!semanticsDisposed) {
          semantics.dispose();
          semanticsDisposed = true;
        }
      }

      addTearDown(() async {
        disposeSemantics();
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
      // Availability controls are below the fold in the lazy management list.
      await tester.scrollUntilVisible(
        field('Start time (HH:MM)'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.enterText(field('Start time (HH:MM)').last, '18:00');
      await tester.scrollUntilVisible(
        field('End time (HH:MM)'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.enterText(field('End time (HH:MM)').last, '09:00');
      expect(
        tester
            .widget<TextField>(field('Start time (HH:MM)').last)
            .controller
            ?.text,
        '18:00',
      );
      expect(
        tester
            .widget<TextField>(field('End time (HH:MM)').last)
            .controller
            ?.text,
        '09:00',
      );
      await tester.scrollUntilVisible(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
        240,
        scrollable: verticalScrollable(),
      );
      final addWindow = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
      );
      expect(addWindow.onPressed, isNotNull);
      await tester.tap(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
      );
      await tester.pump();

      const error =
          'Select an active service area, a valid IANA timezone and an increasing time window.';
      await tester.drag(verticalScrollable(), const Offset(0, 1000));
      await tester.pump();
      expect(find.text(error), findsOneWidget);
      expect(
        tester.getSemantics(find.text(error)).flagsCollection.isLiveRegion,
        isTrue,
      );
      // Release the live-region semantics handle before Flutter's teardown checks.
      disposeSemantics();
      expect(calls.where((call) => call.startsWith('PUT ')), isEmpty);
    },
  );

  testWidgetsWithRealHttp(
    'requires an explicit action to reactivate an enabled market',
    (tester) async {
      final server = await createTestHttpServer(tester);
      final calls = <String>[];
      var active = false;
      final subscription = await listenTestHttpServer(tester, server, (
        request,
      ) {
        unawaited(() async {
          calls.add('${request.method} ${request.uri.path}');
          if (request.uri.path == '/v1/professional/markets' &&
              request.method == 'GET') {
            await _writeJson(request, {
              'markets': [
                {
                  'id': 'membership-1',
                  'market_code': 'DE',
                  'active': active,
                  'market_enabled': true,
                  'version': active ? 2 : 1,
                },
              ],
            });
          } else if (request.uri.path == '/v1/professional/markets/DE' &&
              request.method == 'PUT') {
            active = true;
            await _writeJson(request, {
              'market': {
                'id': 'membership-1',
                'market_code': 'DE',
                'active': true,
                'market_enabled': true,
                'version': 2,
              },
            });
          } else if (request.uri.path == '/v1/professional/service-areas') {
            await _writeJson(request, {'service_areas': []});
          } else if (request.uri.path == '/v1/professional/availability') {
            await _writeJson(request, {
              'schedule': null,
              'version': 0,
            }, etag: '"0"');
          } else {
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
        find.text('Inactive · market enabled · version 1'),
        findsOneWidget,
      );
      expect(calls.where((call) => call.startsWith('PUT ')), isEmpty);
      await tester.tap(find.widgetWithText(FilledButton, 'Enroll in DE'));
      await pumpNetworkAndSettle(tester);

      expect(
        calls.where((call) => call == 'PUT /v1/professional/markets/DE'),
        hasLength(1),
      );
      expect(find.text('Active · market enabled · version 2'), findsOneWidget);
    },
  );

  testWidgetsWithRealHttp(
    'preserves the persisted timezone when editing an existing schedule',
    (tester) async {
      final server = await createTestHttpServer(tester);
      var scheduleTimezone = 'America/New_York';
      var scheduleVersion = 2;
      var putTimezone = '';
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
              request.method == 'PUT') {
            final body = jsonDecode(
              await utf8.decoder.bind(request).join(),
            ) as Map<String, dynamic>;
            putTimezone = body['timezone'] as String;
            scheduleTimezone = putTimezone;
            scheduleVersion = 3;
            await _writeJson(request, {
              'version': scheduleVersion,
              'schedule': {
                'timezone': scheduleTimezone,
                'enabled': true,
                'version': scheduleVersion,
                'weekly_windows': body['weekly_windows'],
                'exceptions': body['exceptions'],
              },
            }, etag: '"3"');
          } else if (request.uri.path == '/v1/professional/availability') {
            await _writeJson(request, {
              'version': scheduleVersion,
              'schedule': {
                'timezone': scheduleTimezone,
                'enabled': true,
                'version': scheduleVersion,
                'weekly_windows': [
                  {
                    'service_area_id': 'area-1',
                    'weekday': 1,
                    'start_time': '09:00',
                    'end_time': '12:00',
                  },
                ],
                'exceptions': [],
              },
            }, etag: '"$scheduleVersion"');
          } else {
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
      await tester.scrollUntilVisible(
        field('IANA timezone (for example Europe/Berlin)'),
        240,
        scrollable: verticalScrollable(),
      );
      expect(
        tester
            .widget<TextField>(
              field('IANA timezone (for example Europe/Berlin)').last,
            )
            .controller
            ?.text,
        'America/New_York',
      );

      await tester.scrollUntilVisible(
        field('Start time (HH:MM)'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.enterText(field('Start time (HH:MM)').last, '13:00');
      await tester.enterText(field('End time (HH:MM)').last, '17:00');
      await tester.scrollUntilVisible(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(
        find.widgetWithText(FilledButton, 'Add weekly availability window'),
      );
      await pumpNetworkAndSettle(tester);

      expect(putTimezone, 'America/New_York');
      await tester.scrollUntilVisible(
        field('IANA timezone (for example Europe/Berlin)'),
        240,
        scrollable: verticalScrollable(),
      );
      expect(
        tester
            .widget<TextField>(
              field('IANA timezone (for example Europe/Berlin)').last,
            )
            .controller
            ?.text,
        'America/New_York',
      );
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
