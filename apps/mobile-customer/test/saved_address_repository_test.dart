import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/addresses/saved_address_repository.dart';
import 'package:marketplace_customer/src/api/marketplace_api.dart';

Map<String, dynamic> _address({
  String id = 'address-1',
  bool geocoded = false,
}) => {
  'id': id,
  'label': 'Home',
  'address_line1': '1 Example Street',
  'locality': 'Muscat',
  'country_code': 'OM',
  'formatted_address': '1 Example Street, Muscat, OM',
  if (geocoded) ...{
    'latitude': 23.5880,
    'longitude': 58.3829,
    'geocoder': 'test-geocoder',
    'geocoder_version': 'v1',
  },
  'is_default': true,
  'created_at': '2026-12-20T10:00:00Z',
  'updated_at': '2026-12-20T10:00:00Z',
};

void main() {
  late HttpServer server;
  late MarketplaceApi api;
  late SavedAddressRepository addresses;
  StreamSubscription<HttpRequest>? subscription;

  setUp(() async {
    server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
      accessTokenProvider: () async => 'customer-session',
    );
    addresses = SavedAddressRepository(
      api: api,
      marketCode: 'OM',
      locale: 'en-US',
    );
  });

  tearDown(() async {
    await subscription?.cancel();
    api.close(force: true);
    await server.close(force: true);
  });

  test('reuses mutation keys for identical retries and rotates for changed payloads', () {
    const input = SavedAddressInput(
      label: 'Home',
      addressLine1: '1 Example Street',
      locality: 'Muscat',
      countryCode: 'OM',
    );
    final first = addresses.idempotencyKeyFor(
      operation: 'create',
      identity: 'new',
      payload: input.toJson(),
    );
    final retry = addresses.idempotencyKeyFor(
      operation: 'create',
      identity: 'new',
      payload: input.toJson(),
    );
    final changed = addresses.idempotencyKeyFor(
      operation: 'create',
      identity: 'new',
      payload: const SavedAddressInput(
        label: 'Home',
        addressLine1: '2 Example Street',
        locality: 'Muscat',
        countryCode: 'OM',
      ).toJson(),
    );
    expect(first, startsWith('customer-address-'));
    expect(retry, first);
    expect(changed, isNot(first));

    addresses.clearIdempotencyKey(operation: 'create', identity: 'new');
    final afterSuccess = addresses.idempotencyKeyFor(
      operation: 'create',
      identity: 'new',
      payload: input.toJson(),
    );
    expect(afterSuccess, isNot(first));
  });

  test(
    'lists only the exact active market and locale and distinguishes geocoding',
    () async {
      final requestSeen = server.first;
      final result = addresses.list();
      final request = await requestSeen;

      expect(request.method, 'GET');
      expect(request.uri.path, '/v1/customer/addresses');
      expect(request.uri.queryParameters, {
        'market_code': 'OM',
        'locale': 'en-US',
      });
      expect(
        request.headers.value(HttpHeaders.authorizationHeader),
        'Bearer customer-session',
      );

      request.response
        ..statusCode = HttpStatus.ok
        ..headers.contentType = ContentType.json
        ..write(
          jsonEncode({
            'addresses': [
              _address(),
              _address(id: 'address-2', geocoded: true),
            ],
          }),
        );
      await request.response.close();

      final items = await result;
      expect(items, hasLength(2));
      expect(items.first.isGeocoded, isFalse);
      expect(items.last.isGeocoded, isTrue);
      expect(items.last.latitude, 23.5880);
      expect(items.last.geocoderVersion, 'v1');
    },
  );

  test(
    'creates an address through the authenticated scoped endpoint',
    () async {
      final requestSeen = server.first;
      final result = addresses.create(
        const SavedAddressInput(
          label: 'Home',
          addressLine1: '1 Example Street',
          locality: 'Muscat',
          countryCode: 'OM',
        ),
        idempotencyKey: 'customer-address-create-1',
      );
      final request = await requestSeen;
      expect(request.method, 'POST');
      expect(request.uri.path, '/v1/customer/addresses');
      expect(request.uri.queryParameters, {
        'market_code': 'OM',
        'locale': 'en-US',
      });
      expect(
        request.headers.value('Idempotency-Key'),
        'customer-address-create-1',
      );
      expect(
        request.headers.value(HttpHeaders.authorizationHeader),
        'Bearer customer-session',
      );
      expect(jsonDecode(await utf8.decoder.bind(request).join()), {
        'label': 'Home',
        'address_line1': '1 Example Street',
        'locality': 'Muscat',
        'country_code': 'OM',
      });
      request.response
        ..statusCode = HttpStatus.created
        ..headers.contentType = ContentType.json
        ..write(jsonEncode({'address': _address()}));
      await request.response.close();

      expect((await result).id, 'address-1');
    },
  );

  test('updates an address with the exact market and locale scope', () async {
    final requestSeen = server.first;
    final result = addresses.update(
      'address-1',
      const SavedAddressInput(
        label: 'Apartment',
        addressLine1: '2 Example Street',
        locality: 'Muscat',
        region: 'Muscat Governorate',
        postalCode: '100',
        countryCode: 'OM',
      ),
      idempotencyKey: 'customer-address-update-1',
    );
    final request = await requestSeen;
    expect(request.method, 'PUT');
    expect(request.uri.path, '/v1/customer/addresses/address-1');
    expect(request.uri.queryParameters, {
      'market_code': 'OM',
      'locale': 'en-US',
    });
    expect(
      request.headers.value('Idempotency-Key'),
      'customer-address-update-1',
    );
    expect(jsonDecode(await utf8.decoder.bind(request).join()), {
      'label': 'Apartment',
      'address_line1': '2 Example Street',
      'locality': 'Muscat',
      'region': 'Muscat Governorate',
      'postal_code': '100',
      'country_code': 'OM',
    });
    request.response
      ..statusCode = HttpStatus.ok
      ..headers.contentType = ContentType.json
      ..write(jsonEncode({'address': _address()}));
    await request.response.close();

    expect((await result).id, 'address-1');
  });

  test(
    'deletes and sets the default only through scoped authenticated routes',
    () async {
      final requests = <String>[];
      subscription = server.listen((request) async {
        requests.add(
          '${request.method} ${request.uri.path}?${request.uri.query}',
        );
        if (request.method == 'DELETE') {
          request.response.statusCode = HttpStatus.noContent;
        } else {
          request.response
            ..statusCode = HttpStatus.ok
            ..headers.contentType = ContentType.json
            ..write('{"is_default":true}');
        }
        await request.response.close();
      });

      await addresses.delete(
        'address-1',
        idempotencyKey: 'customer-address-delete-1',
      );
      await addresses.setDefault(
        'address-1',
        idempotencyKey: 'customer-address-default-1',
      );

      expect(requests, [
        'DELETE /v1/customer/addresses/address-1?market_code=OM&locale=en-US',
        'POST /v1/customer/addresses/address-1/default?market_code=OM&locale=en-US',
      ]);
    },
  );

  test(
    'preserves ownership and deletion conflicts as typed API errors',
    () async {
      final requestSeen = server.first;
      final deletion = addresses.delete('address-1');
      final request = await requestSeen;
      request.response
        ..statusCode = HttpStatus.conflict
        ..headers.contentType = ContentType.json
        ..write(
          '{"message":"address is referenced","code":"address_referenced"}',
        );
      await request.response.close();

      await expectLater(
        deletion,
        throwsA(
          isA<ApiException>()
              .having((error) => error.statusCode, 'statusCode', 409)
              .having((error) => error.code, 'code', 'address_referenced'),
        ),
      );
    },
  );

  test('rejects country mismatch and malformed response data', () async {
    await expectLater(
      addresses.create(
        const SavedAddressInput(
          label: 'Home',
          addressLine1: '1 Example Street',
          locality: 'Muscat',
          countryCode: 'DE',
        ),
      ),
      throwsArgumentError,
    );

    final requestSeen = server.first;
    final result = addresses.list();
    final request = await requestSeen;
    request.response
      ..statusCode = HttpStatus.ok
      ..headers.contentType = ContentType.json
      ..write('{"addresses":[{"id":"address-1","latitude":23.5}]}');
    await request.response.close();

    await expectLater(result, throwsFormatException);
  });

  test(
    'requires an exact market and locale when constructing the repository',
    () {
      expect(
        () => SavedAddressRepository(
          api: api,
          marketCode: ' OM',
          locale: 'en-US',
        ),
        throwsArgumentError,
      );
      expect(
        () => SavedAddressRepository(api: api, marketCode: 'OM', locale: ''),
        throwsArgumentError,
      );
    },
  );
}
