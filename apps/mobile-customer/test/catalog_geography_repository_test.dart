import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/api/marketplace_api.dart';
import 'package:marketplace_customer/src/catalog/catalog_repository.dart';

Future<void> _writeJson(
  HttpRequest request,
  Map<String, dynamic> body,
) async {
  request.response.statusCode = HttpStatus.ok;
  request.response.headers.contentType = ContentType.json;
  request.response.write(jsonEncode(body));
  await request.response.close();
}

Map<String, dynamic> _page({
  required String market,
  required int offset,
  required List<Map<String, dynamic>> nodes,
  required int total,
  int? nextOffset,
}) => {
  'market_code': market,
  'catalog_version': 'catalog-v1',
  'resolved_locale': 'en',
  'nodes': nodes,
  'limit': 100,
  'offset': offset,
  'total': total,
  if (nextOffset != null) 'next_offset': nextOffset,
};

void main() {
  test(
    'loads every geography page with exact market and parent scope',
    () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      final requests = <Uri>[];
      final subscription = server.listen((request) {
        unawaited(() async {
          requests.add(request.uri);
          final offset = int.parse(request.uri.queryParameters['offset']!);
          if (offset == 0) {
            await _writeJson(
              request,
              _page(
                market: 'OM',
                offset: 0,
                total: 2,
                nextOffset: 1,
                nodes: [
                  {
                    'code': 'city-1',
                    'level': 'city',
                    'label': 'Muscat',
                    'parent_code': 'region-1',
                  },
                ],
              ),
            );
          } else {
            await _writeJson(
              request,
              _page(
                market: 'OM',
                offset: 1,
                total: 2,
                nodes: [
                  {
                    'code': 'city-2',
                    'level': 'city',
                    'label': 'Seeb',
                    'parent_code': 'region-1',
                  },
                ],
              ),
            );
          }
        }());
      });
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
        client: HttpClient(),
      );
      addTearDown(() async {
        api.close(force: true);
        await subscription.cancel();
        await server.close(force: true);
      });

      final nodes = await CatalogRepository(api: api).geographyChildren(
        marketCode: 'om',
        locale: 'en',
        expectedLevel: 'city',
        parentCode: 'region-1',
      );

      expect(nodes.map((node) => node.code), ['city-1', 'city-2']);
      expect(requests, hasLength(2));
      for (final request in requests) {
        expect(request.path, '/v1/markets/OM/geography');
        expect(request.queryParameters['locale'], 'en');
        expect(request.queryParameters['parent_code'], 'region-1');
        expect(request.queryParameters['limit'], '100');
      }
      expect(requests.map((request) => request.queryParameters['offset']), [
        '0',
        '1',
      ]);
    },
  );

  test('rejects a response for a different market', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(
        _writeJson(
          request,
          _page(
            market: 'DE',
            offset: 0,
            total: 1,
            nodes: [
              {
                'code': 'BE',
                'level': 'region',
                'label': 'Berlin',
              },
            ],
          ),
        ),
      );
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: HttpClient(),
    );
    addTearDown(() async {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    });

    await expectLater(
      CatalogRepository(api: api).geographyChildren(
        marketCode: 'OM',
        locale: 'en',
        expectedLevel: 'region',
      ),
      throwsA(isA<FormatException>()),
    );
  });

  test('rejects a non-advancing geography cursor', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(
        _writeJson(
          request,
          _page(
            market: 'OM',
            offset: 0,
            total: 2,
            nextOffset: 0,
            nodes: [
              {
                'code': 'region-1',
                'level': 'region',
                'label': 'Muscat',
              },
            ],
          ),
        ),
      );
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: HttpClient(),
    );
    addTearDown(() async {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    });

    await expectLater(
      CatalogRepository(api: api).geographyChildren(
        marketCode: 'OM',
        locale: 'en',
        expectedLevel: 'region',
      ),
      throwsA(isA<FormatException>()),
    );
  });

  test('rejects duplicate node codes across pages', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final subscription = server.listen((request) {
      unawaited(() async {
        final offset = int.parse(request.uri.queryParameters['offset']!);
        await _writeJson(
          request,
          _page(
            market: 'OM',
            offset: offset,
            total: 2,
            nextOffset: offset == 0 ? 1 : null,
            nodes: [
              {
                'code': 'region-1',
                'level': 'region',
                'label': 'Muscat',
              },
            ],
          ),
        );
      }());
    });
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      client: HttpClient(),
    );
    addTearDown(() async {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    });

    await expectLater(
      CatalogRepository(api: api).geographyChildren(
        marketCode: 'OM',
        locale: 'en',
        expectedLevel: 'region',
      ),
      throwsA(isA<FormatException>()),
    );
  });
}
