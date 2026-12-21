// ignore_for_file: deprecated_member_use

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/api/marketplace_api.dart';
import 'package:marketplace_customer/src/addresses/saved_address_repository.dart';
import 'package:marketplace_customer/src/app/customer_app.dart';
import 'package:marketplace_customer/src/auth/auth_repository.dart';
import 'package:marketplace_customer/src/catalog/catalog_repository.dart';
import 'package:marketplace_customer/src/orders/order_repository.dart';

Future<void> _pumpAndSettleBounded(WidgetTester tester) async {
  await tester.pumpAndSettle(
    const Duration(milliseconds: 100),
    EnginePhase.sendSemanticsUpdate,
    const Duration(seconds: 3),
  );
}

MarketplaceApi _testApi() =>
    MarketplaceApi(baseUri: Uri.parse('http://127.0.0.1:8080/'));

const _savedAddress = SavedAddress(
  id: 'address-1',
  label: 'Home',
  addressLine1: '1 Example Street',
  locality: 'Muscat',
  countryCode: 'OM',
  formattedAddress: '1 Example Street, Muscat, OM',
  isDefault: true,
  createdAt: null,
  updatedAt: null,
);

class _FakeSavedAddressStore implements SavedAddressStore {
  _FakeSavedAddressStore(this.addresses);

  final List<SavedAddress> addresses;

  @override
  String idempotencyKeyFor({
    required String operation,
    required String identity,
    required Map<String, dynamic> payload,
  }) => 'test-$operation-$identity';

  @override
  void clearIdempotencyKey({
    required String operation,
    required String identity,
  }) {}

  @override
  Future<List<SavedAddress>> list() async => addresses;

  @override
  Future<SavedAddress> create(
    SavedAddressInput input, {
    String? idempotencyKey,
  }) async => throw UnimplementedError();

  @override
  Future<SavedAddress> update(
    String addressId,
    SavedAddressInput input, {
    String? idempotencyKey,
  }) async => throw UnimplementedError();

  @override
  Future<void> delete(String addressId, {String? idempotencyKey}) async =>
      throw UnimplementedError();

  @override
  Future<void> setDefault(String addressId, {String? idempotencyKey}) async =>
      throw UnimplementedError();
}

SavedAddressStoreFactory _savedAddressFactory([
  List<SavedAddress> addresses = const [],
]) =>
    ({required String marketCode, required String locale}) =>
        _FakeSavedAddressStore(addresses);

const _serviceFormSchema = <String, dynamic>{
  'type': 'object',
  'properties': {
    'service_type': {
      'type': 'string',
      'title': 'Service type',
      'enum': ['cleaning', 'repair'],
    },
    'optional_source': {'type': 'string', 'title': 'Optional source'},
    'repair_details': {
      'type': 'string',
      'title': 'Repair details',
      'visibleWhen': {
        'version': 1,
        'all': [
          {
            'version': 1,
            'field': 'service_type',
            'op': 'in',
            'value': ['repair', 'maintenance'],
          },
          {
            'not': {'field': 'service_type', 'op': 'eq', 'value': 'cleaning'},
          },
        ],
      },
      'requiredWhen': {
        'version': 1,
        'any': [
          {'field': 'service_type', 'op': 'eq', 'value': 'repair'},
          {'field': 'service_type', 'op': 'eq', 'value': 'maintenance'},
        ],
      },
    },
    'cleaning_notes': {
      'type': 'string',
      'title': 'Cleaning notes',
      'visibleWhen': {
        'version': 1,
        'field': 'service_type',
        'op': 'not_in',
        'value': ['repair', 'maintenance'],
      },
      'requiredWhen': {
        'version': 1,
        'field': 'service_type',
        'op': 'ne',
        'value': 'repair',
      },
    },
    'fallback_note': {
      'type': 'string',
      'title': 'Fallback note',
      'visibleWhen': {
        'version': 1,
        'not': {'field': 'optional_source', 'op': 'eq', 'value': 'present'},
      },
    },
    'details': {
      'type': 'object',
      'title': 'Service details',
      'properties': {
        'instructions': {'type': 'string', 'title': 'Instructions'},
        'repair_instructions': {
          'type': 'string',
          'title': 'Repair instructions',
          'visibleWhen': {
            'version': 1,
            'field': 'service_type',
            'op': 'eq',
            'value': 'repair',
          },
          'requiredWhen': {
            'version': 1,
            'field': 'service_type',
            'op': 'eq',
            'value': 'repair',
          },
        },
      },
      'required': ['instructions'],
    },
    'rooms': {
      'type': 'array',
      'title': 'Rooms',
      'items': {'type': 'string', 'minLength': 1},
      'minItems': 1,
      'maxItems': 5,
    },
  },
  'required': ['service_type', 'details', 'rooms'],
};

class _FakeAuthRepository extends AuthRepository {
  _FakeAuthRepository({required super.api, required super.sessions});

  @override
  Future<String> requestOtp(String phone) async {
    if (phone.trim() != '+96890000000') {
      throw const ApiException(
        statusCode: 400,
        message: 'invalid phone',
        code: 'invalid_phone',
      );
    }
    return 'challenge-1';
  }

  @override
  Future<void> verifyOtp({
    required String challengeId,
    required String code,
  }) async {
    if (challengeId != 'challenge-1' || code.trim() != '123456') {
      throw const ApiException(
        statusCode: 422,
        message: 'invalid code',
        code: 'invalid_code',
      );
    }
    await sessions.write(
      const SessionTokens(
        accessToken: 'access-test',
        refreshToken: 'refresh-test',
      ),
    );
  }
}

typedef _GeographyLoader = Future<List<GeographyNode>> Function({
  required String marketCode,
  required String locale,
  required String expectedLevel,
  String? parentCode,
});

class _FakeCatalogRepository extends CatalogRepository {
  _FakeCatalogRepository({required super.api, this.geographyLoader});

  final _GeographyLoader? geographyLoader;

  @override
  Future<List<GeographyNode>> geographyChildren({
    required String marketCode,
    required String locale,
    required String expectedLevel,
    String? parentCode,
  }) async {
    final loader = geographyLoader;
    if (loader != null) {
      return loader(
        marketCode: marketCode,
        locale: locale,
        expectedLevel: expectedLevel,
        parentCode: parentCode,
      );
    }
    return switch (expectedLevel) {
      'region' => const [
        GeographyNode(code: 'region-1', level: 'region', label: 'Region One'),
      ],
      'city' => [
        GeographyNode(
          code: 'city-1',
          level: 'city',
          label: 'City One',
          parentCode: parentCode,
        ),
      ],
      'area' => [
        GeographyNode(
          code: 'area-1',
          level: 'area',
          label: 'Area One',
          parentCode: parentCode,
        ),
      ],
      _ => const [],
    };
  }

  @override
  Future<CatalogSnapshot> listVisibleServices() async {
    return const CatalogSnapshot(
      market: 'OM',
      currency: 'OMR',
      timezone: 'Asia/Muscat',
      locale: 'en',
      items: [
        CatalogItem(
          categoryId: 'category-1',
          categoryName: 'Home Cleaning',
          categorySlug: 'home-cleaning',
          menuId: 'menu-1',
          serviceCode: 'HOME_CLEAN',
          amountMinor: 12500,
          currency: 'OMR',
        ),
      ],
    );
  }

  @override
  Future<PublishedServiceForm?> publishedForm({
    required String menuId,
    required String market,
    required String locale,
  }) async {
    return const PublishedServiceForm(
      id: 'form-1',
      menuId: 'menu-1',
      serviceCode: 'HOME_CLEAN',
      marketCode: 'OM',
      locale: 'en',
      version: 1,
      schema: _serviceFormSchema,
    );
  }
}

class _RecoveringCatalogRepository extends CatalogRepository {
  _RecoveringCatalogRepository({required super.api});

  var attempts = 0;

  @override
  Future<CatalogSnapshot> listVisibleServices() async {
    attempts += 1;
    if (attempts == 1) {
      throw const ApiException(
        statusCode: 503,
        message: 'Catalog temporarily unavailable.',
        code: 'temporarily_unavailable',
      );
    }
    return const CatalogSnapshot(
      market: 'OM',
      currency: 'OMR',
      timezone: 'Asia/Muscat',
      locale: 'en',
      items: [],
    );
  }
}

class _FakeOrderRepository extends OrderRepository {
  _FakeOrderRepository({required super.api});

  Map<String, dynamic>? submittedOrder;
  String? submittedIdempotencyKey;

  @override
  Future<Map<String, dynamic>> createScheduled({
    required String menuId,
    required DateTime scheduledAt,
    required String countryCode,
    required String regionCode,
    required String cityCode,
    required String areaCode,
    Map<String, dynamic>? answers,
    String? savedAddressId,
    String? idempotencyKey,
  }) async {
    submittedOrder = {
      'menu_id': menuId,
      'scheduled_at': scheduledAt.toUtc().toIso8601String(),
      'country_code': countryCode,
      'region_code': regionCode,
      'city_code': cityCode,
      'area_code': areaCode,
      if (answers != null) 'answers': answers,
      if (savedAddressId != null) 'saved_address_id': savedAddressId,
    };
    submittedIdempotencyKey = idempotencyKey ?? newIdempotencyKey();
    return {
      'id': 'order-1',
      'status': 'scheduled',
      'amount_minor': 12500,
      'currency': 'OMR',
      'scheduled_at': '2026-12-20T10:00:00Z',
    };
  }

  @override
  Future<Map<String, dynamic>> timeline(String orderId) async {
    return {
      'order': {
        'id': 'order-1',
        'status': 'scheduled',
        'amount_minor': 12500,
        'currency': 'OMR',
        'price_version_id': 'price-v1',
        'country_code': 'OM',
        'region_code': 'region-1',
        'city_code': 'city-1',
        'area_code': 'area-1',
        'scheduled_at': '2026-12-20T10:00:00Z',
      },
      'events': [
        {
          'type': 'order.created',
          'created_at': '2026-12-16T00:00:00Z',
          'payload': {'service_form_version_id': 'form-v1'},
        },
      ],
    };
  }
}

class _PendingSessionStore extends MemorySessionStore {
  final Completer<SessionTokens?> _pendingRead = Completer<SessionTokens?>();

  @override
  Future<SessionTokens?> read() => _pendingRead.future;

  void release() => _pendingRead.complete(null);
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('customer can request and verify an OTP challenge', (
    tester,
  ) async {
    final api = _testApi();
    addTearDown(() => api.close(force: true));
    final sessions = MemorySessionStore();
    final auth = _FakeAuthRepository(api: api, sessions: sessions);
    var signedIn = false;

    await tester.pumpWidget(
      MaterialApp(
        home: OtpSignInScreen(
          auth: auth,
          onSignedIn: () async {
            signedIn = true;
          },
        ),
      ),
    );
    await tester.enterText(find.byType(TextField).first, '+96890000000');
    await tester.tap(find.text('Request code'));
    await _pumpAndSettleBounded(tester);

    expect(find.text('Verify your phone'), findsOneWidget);
    await tester.enterText(find.byType(TextField).first, '123456');
    await tester.tap(find.text('Verify and continue'));
    await _pumpAndSettleBounded(tester);

    expect(signedIn, isTrue);
    expect((await sessions.read())?.accessToken, 'access-test');
    expect((await sessions.read())?.refreshToken, 'refresh-test');
  });

  testWidgets(
    'catalog network errors expose retry and accessible empty state',
    (tester) async {
      final semantics = tester.ensureSemantics();
      final api = _testApi();
      addTearDown(() => api.close(force: true));
      final catalog = _RecoveringCatalogRepository(api: api);

      await tester.pumpWidget(
        MaterialApp(
          home: ServicesScreen(
            catalog: catalog,
            orders: _FakeOrderRepository(api: api),
            savedAddresses: _savedAddressFactory(),
            onSessionExpired: () {},
          ),
        ),
      );
      await _pumpAndSettleBounded(tester);

      expect(find.text('Catalog temporarily unavailable.'), findsOneWidget);
      expect(find.text('Retry'), findsOneWidget);
      await tester.tap(find.text('Retry'));
      await _pumpAndSettleBounded(tester);

      final empty = find.text(
        'No services are currently available in this market.',
      );
      expect(empty, findsOneWidget);
      final liveRegion = find.ancestor(
        of: empty,
        matching: find.byType(Semantics),
      );
      expect(liveRegion, findsWidgets);
      expect(
        tester
            .getSemantics(liveRegion.first)
            .hasFlag(SemanticsFlag.isLiveRegion),
        isTrue,
      );
      expect(catalog.attempts, 2);
      semantics.dispose();
    },
  );

  testWidgets('customer can discover a visible service and schedule an order', (
    tester,
  ) async {
    final api = _testApi();
    addTearDown(() => api.close(force: true));
    final catalog = _FakeCatalogRepository(api: api);
    final orders = _FakeOrderRepository(api: api);

    await tester.pumpWidget(
      MaterialApp(
        home: ServicesScreen(
          catalog: catalog,
          orders: orders,
          savedAddresses: _savedAddressFactory([_savedAddress]),
          onSessionExpired: () {},
        ),
      ),
    );
    await _pumpAndSettleBounded(tester);
    expect(find.text('Home Cleaning'), findsOneWidget);
    expect(find.text('OMR 125.00'), findsOneWidget);

    await tester.tap(find.text('Home Cleaning'));
    await _pumpAndSettleBounded(tester);
    expect(find.text('Schedule service'), findsOneWidget);

    final regionField = find.byKey(const ValueKey('customer-region-dropdown'));
    final cityField = find.byKey(const ValueKey('customer-city-dropdown'));
    final areaField = find.byKey(const ValueKey('customer-area-dropdown'));
    await tester.ensureVisible(regionField);
    await tester.tap(regionField);
    await _pumpAndSettleBounded(tester);
    await tester.tap(find.text('Region One').last);
    await _pumpAndSettleBounded(tester);
    await tester.ensureVisible(cityField);
    await tester.tap(cityField);
    await _pumpAndSettleBounded(tester);
    await tester.tap(find.text('City One').last);
    await _pumpAndSettleBounded(tester);
    await tester.ensureVisible(areaField);
    await tester.tap(areaField);
    await _pumpAndSettleBounded(tester);
    await tester.tap(find.text('Area One').last);
    await _pumpAndSettleBounded(tester);

    final savedAddressOption = find.byKey(
      const ValueKey('saved-address-option-address-1'),
    );
    await tester.ensureVisible(savedAddressOption);
    await tester.tap(savedAddressOption);
    await _pumpAndSettleBounded(tester);

    final serviceTypeField = find.byWidgetPredicate(
      (widget) =>
          widget is DropdownButtonFormField<Object?> &&
          widget.decoration.labelText == 'Service type',
    );
    await tester.ensureVisible(serviceTypeField);
    await _pumpAndSettleBounded(tester);
    await tester.tap(serviceTypeField);
    await _pumpAndSettleBounded(tester);
    await tester.tap(find.text('repair').last);
    await _pumpAndSettleBounded(tester);
    expect(find.widgetWithText(TextField, 'Repair details'), findsOneWidget);
    expect(
      find.widgetWithText(TextField, 'Repair instructions'),
      findsOneWidget,
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Repair details'),
      'Leaking kitchen tap',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Repair instructions'),
      'Check seals',
    );
    expect(find.text('Fallback note'), findsOneWidget);
    await tester.ensureVisible(serviceTypeField);
    await _pumpAndSettleBounded(tester);
    await tester.tap(serviceTypeField);
    await _pumpAndSettleBounded(tester);
    await tester.tap(find.text('cleaning').last);
    await _pumpAndSettleBounded(tester);
    expect(find.widgetWithText(TextField, 'Repair details'), findsNothing);
    expect(find.widgetWithText(TextField, 'Repair instructions'), findsNothing);
    await tester.enterText(
      find.widgetWithText(TextField, 'Cleaning notes'),
      'Standard clean',
    );

    await tester.enterText(
      find.widgetWithText(TextField, 'Instructions'),
      'Keep pets safe',
    );
    await tester.tap(find.text('Add item'));
    await _pumpAndSettleBounded(tester);
    await tester.enterText(
      find.widgetWithText(TextField, 'Item 1'),
      'Living room',
    );

    final submitOrder = find.text('Create scheduled order');
    await tester.scrollUntilVisible(
      submitOrder,
      250,
      scrollable: find.byType(Scrollable).last,
    );
    await _pumpAndSettleBounded(tester);
    await tester.tap(submitOrder);
    await _pumpAndSettleBounded(tester);

    expect(find.text('Order details'), findsOneWidget);
    expect(find.text('Order order-1'), findsOneWidget);
    expect(find.text('Price version: price-v1'), findsOneWidget);
    expect(find.text('Form version: form-v1'), findsOneWidget);
    expect(
      find.text('Service area: OM · region-1 · city-1 · area-1'),
      findsOneWidget,
    );
    expect(orders.submittedOrder?['menu_id'], 'menu-1');
    expect(orders.submittedOrder?['country_code'], 'OM');
    expect(orders.submittedOrder?['region_code'], 'region-1');
    expect(orders.submittedOrder?['city_code'], 'city-1');
    expect(orders.submittedOrder?['area_code'], 'area-1');
    expect(orders.submittedOrder?['saved_address_id'], 'address-1');
    expect(orders.submittedOrder?.containsKey('address_line1'), isFalse);
    expect(orders.submittedOrder?.containsKey('latitude'), isFalse);
    expect(orders.submittedOrder?['scheduled_at'], isA<String>());
    final answers = orders.submittedOrder?['answers'] as Map<String, dynamic>;
    expect(answers['service_type'], 'cleaning');
    expect(answers['cleaning_notes'], 'Standard clean');
    expect(answers.containsKey('repair_details'), isFalse);
    expect(answers.containsKey('fallback_note'), isFalse);
    final details = answers['details'] as Map<String, dynamic>;
    expect(details['instructions'], 'Keep pets safe');
    expect(details.containsKey('repair_instructions'), isFalse);
    expect(answers['rooms'], ['Living room']);
    expect(orders.submittedIdempotencyKey, startsWith('customer-order-'));
  });

  testWidgets(
    'customer geography ignores a late city response for a previous region',
    (tester) async {
      final api = _testApi();
      addTearDown(() => api.close(force: true));
      final delayedCities = Completer<List<GeographyNode>>();
      final catalog = _FakeCatalogRepository(
        api: api,
        geographyLoader:
            ({
              required marketCode,
              required locale,
              required expectedLevel,
              parentCode,
            }) async {
              if (expectedLevel == 'region') {
                return const [
                  GeographyNode(
                    code: 'region-1',
                    level: 'region',
                    label: 'Region One',
                  ),
                  GeographyNode(
                    code: 'region-2',
                    level: 'region',
                    label: 'Region Two',
                  ),
                ];
              }
              if (expectedLevel == 'city' && parentCode == 'region-1') {
                return delayedCities.future;
              }
              if (expectedLevel == 'city' && parentCode == 'region-2') {
                return [
                  const GeographyNode(
                    code: 'city-2',
                    level: 'city',
                    label: 'City Two',
                    parentCode: 'region-2',
                  ),
                ];
              }
              return const [];
            },
      );
      String? selectedRegion;
      String? selectedCity;

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Form(
              child: CustomerGeographySelector(
                catalog: catalog,
                marketCode: 'OM',
                locale: 'en',
                onSessionExpired: () {},
                onChanged: (region, city, area) {
                  selectedRegion = region;
                  selectedCity = city;
                },
              ),
            ),
          ),
        ),
      );
      await _pumpAndSettleBounded(tester);

      final regionField = find.byKey(
        const ValueKey('customer-region-dropdown'),
      );
      await tester.tap(regionField);
      await _pumpAndSettleBounded(tester);
      await tester.tap(find.text('Region One').last);
      await tester.pump();

      await tester.tap(regionField);
      await tester.pump();
      await tester.tap(find.text('Region Two').last);
      await _pumpAndSettleBounded(tester);

      final cityDropdown = tester.widget<DropdownButton<String>>(
        find.descendant(
          of: find.byKey(const ValueKey('customer-city-dropdown')),
          matching: find.byType(DropdownButton<String>),
        ),
      );
      expect(cityDropdown.items!.map((item) => item.value), ['city-2']);
      expect(selectedRegion, 'region-2');
      expect(selectedCity, isNull);

      delayedCities.complete([
        const GeographyNode(
          code: 'city-1',
          level: 'city',
          label: 'City One',
          parentCode: 'region-1',
        ),
      ]);
      await _pumpAndSettleBounded(tester);

      final refreshedCityDropdown = tester.widget<DropdownButton<String>>(
        find.descendant(
          of: find.byKey(const ValueKey('customer-city-dropdown')),
          matching: find.byType(DropdownButton<String>),
        ),
      );
      expect(refreshedCityDropdown.items!.map((item) => item.value), [
        'city-2',
      ]);
      expect(find.text('City One'), findsNothing);
    },
  );

  testWidgets(
    'customer geography offers reauthentication after session expiry',
    (tester) async {
      final api = _testApi();
      addTearDown(() => api.close(force: true));
      var reauthenticationRequested = false;
      final catalog = _FakeCatalogRepository(
        api: api,
        geographyLoader:
            ({
              required marketCode,
              required locale,
              required expectedLevel,
              parentCode,
            }) async {
              throw const ApiException(
                statusCode: 401,
                message: 'session expired',
                code: 'session_expired',
              );
            },
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Form(
              child: CustomerGeographySelector(
                catalog: catalog,
                marketCode: 'OM',
                locale: 'en',
                onSessionExpired: () => reauthenticationRequested = true,
                onChanged: (region, city, area) {},
              ),
            ),
          ),
        ),
      );
      await _pumpAndSettleBounded(tester);

      expect(
        find.text(
          'Your session expired. Sign in again to load service locations.',
        ),
        findsOneWidget,
      );
      await tester.tap(find.text('Sign in again'));
      expect(reauthenticationRequested, isTrue);
    },
  );

  testWidgets(
    'customer geography fails closed and retries an unavailable catalog',
    (tester) async {
      final api = _testApi();
      addTearDown(() => api.close(force: true));
      var attempts = 0;
      final catalog = _FakeCatalogRepository(
        api: api,
        geographyLoader:
            ({
              required marketCode,
              required locale,
              required expectedLevel,
              parentCode,
            }) async {
              attempts++;
              if (attempts == 1) {
                throw const ApiException(
                  statusCode: 503,
                  message: 'catalog unavailable',
                  code: 'geography_catalog_unavailable',
                );
              }
              return const [
                GeographyNode(
                  code: 'region-1',
                  level: 'region',
                  label: 'Region One',
                ),
              ];
            },
      );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Form(
              child: CustomerGeographySelector(
                catalog: catalog,
                marketCode: 'OM',
                locale: 'en',
                onSessionExpired: () {},
                onChanged: (region, city, area) {},
              ),
            ),
          ),
        ),
      );
      await _pumpAndSettleBounded(tester);

      expect(
        find.text(
          'Location data is unavailable for this market. Try again later.',
        ),
        findsOneWidget,
      );
      await tester.tap(find.text('Retry locations'));
      await _pumpAndSettleBounded(tester);

      final regionDropdown = tester.widget<DropdownButton<String>>(
        find.descendant(
          of: find.byKey(const ValueKey('customer-region-dropdown')),
          matching: find.byType(DropdownButton<String>),
        ),
      );
      expect(regionDropdown.items!.map((item) => item.value), ['region-1']);
      expect(find.text('Retry locations'), findsNothing);
    },
  );

  testWidgets(
    'announces session restoration and supports keyboard navigation',
    (tester) async {
      final semantics = tester.ensureSemantics();
      final api = _testApi();
      addTearDown(() => api.close(force: true));
      final sessions = _PendingSessionStore();

      await tester.pumpWidget(
        CustomerApp(
          auth: AuthRepository(api: api, sessions: sessions),
          catalog: _FakeCatalogRepository(api: api),
          orders: _FakeOrderRepository(api: api),
          savedAddresses: _savedAddressFactory(),
        ),
      );
      await tester.pump();

      expect(
        find.bySemanticsLabel('Restoring customer session'),
        findsOneWidget,
      );
      sessions.release();
      await _pumpAndSettleBounded(tester);

      expect(find.bySemanticsLabel('Phone number (E.164)'), findsOneWidget);
      expect(find.bySemanticsLabel('Request code'), findsOneWidget);

      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      final firstFocus = FocusManager.instance.primaryFocus;
      expect(firstFocus, isNotNull);
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      final secondFocus = FocusManager.instance.primaryFocus;
      expect(secondFocus, isNotNull);
      expect(identical(firstFocus, secondFocus), isFalse);
      semantics.dispose();
    },
  );
}
