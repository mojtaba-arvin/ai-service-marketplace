import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/professional/professional_management_view.dart';
import 'package:marketplace_pro/src/professional/professional_market_repository.dart';

void main() {
  testWidgets('keeps geography disabled until market enrollment is confirmed',
      (tester) async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    var requests = 0;
    final subscription = server.listen((request) {
      requests++;
      unawaited(request.response.close());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
    );
    addTearDown(() async {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    });

    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: ProfessionalGeographySelector(
          markets: ProfessionalMarketRepository(api: api),
          marketCode: 'DE',
          enabled: false,
          onChanged: (_, _, _) {},
        ),
      ),
    ));

    expect(find.text('Enroll in the configured market first'), findsOneWidget);
    expect(requests, 0);
  });

  testWidgets('loads dependent geography only from the selected market',
      (tester) async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final requestedParents = <String?>[];
    final subscription = server.listen((request) {
      unawaited(() async {
        final parent = request.uri.queryParameters['parent_code'];
        requestedParents.add(parent);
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
          ..headers.contentType = ContentType.json
          ..write(jsonEncode({
            'market_code': 'DE',
            'resolved_locale': 'en',
            'catalog_version': 'v1',
            'total': nodes.length,
            'limit': 100,
            'offset': 0,
            'next_offset': null,
            'nodes': nodes,
          }));
        await request.response.close();
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
    );
    addTearDown(() async {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    });

    String? selectedRegion;
    String? selectedCity;
    String? selectedArea;
    await tester.pumpWidget(MaterialApp(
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
    ));
    await tester.pumpAndSettle();

    final dropdowns = find.byType(DropdownButtonFormField<String>);
    expect(dropdowns, findsNWidgets(3));
    await tester.tap(dropdowns.at(0));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Bavaria').last);
    await tester.pumpAndSettle();

    await tester.tap(dropdowns.at(1));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Munich').last);
    await tester.pumpAndSettle();

    await tester.tap(dropdowns.at(2));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Central Munich').last);
    await tester.pumpAndSettle();

    expect(requestedParents, [null, 'DE-BY', 'DE-BY-MUC']);
    expect(selectedRegion, 'DE-BY');
    expect(selectedCity, 'DE-BY-MUC');
    expect(selectedArea, 'DE-BY-MUC-1');
  });
}
