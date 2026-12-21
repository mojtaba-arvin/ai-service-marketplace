// ignore: deprecated_member_use
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/addresses/saved_address_repository.dart';
import 'package:marketplace_customer/src/addresses/saved_address_widgets.dart';

class FakeSavedAddressStore implements SavedAddressStore {
  FakeSavedAddressStore([List<SavedAddress>? initial]) : values = initial ?? [];

  final List<SavedAddress> values;
  final List<String> mutationKeys = [];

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
  Future<List<SavedAddress>> list() async => List.unmodifiable(values);

  @override
  Future<SavedAddress> create(
    SavedAddressInput input, {
    String? idempotencyKey,
  }) async {
    if (idempotencyKey == null || idempotencyKey.isEmpty) {
      throw StateError('Create idempotency key is required.');
    }
    mutationKeys.add(idempotencyKey);
    final address = SavedAddress(
      id: 'address-${values.length + 1}',
      label: input.label,
      addressLine1: input.addressLine1,
      addressLine2: input.addressLine2,
      locality: input.locality,
      region: input.region,
      postalCode: input.postalCode,
      countryCode: input.countryCode,
      formattedAddress:
          '${input.addressLine1}, ${input.locality}, ${input.countryCode}',
      isDefault: values.isEmpty,
      createdAt: DateTime.utc(2026, 12, 20),
      updatedAt: DateTime.utc(2026, 12, 20),
    );
    values.add(address);
    return address;
  }

  @override
  Future<SavedAddress> update(
    String addressId,
    SavedAddressInput input, {
    String? idempotencyKey,
  }) async {
    if (idempotencyKey == null || idempotencyKey.isEmpty) {
      throw StateError('Update idempotency key is required.');
    }
    mutationKeys.add(idempotencyKey);
    final index = values.indexWhere((item) => item.id == addressId);
    if (index < 0) throw StateError('Address not found.');
    final old = values[index];
    final updated = SavedAddress(
      id: old.id,
      label: input.label,
      addressLine1: input.addressLine1,
      addressLine2: input.addressLine2,
      locality: input.locality,
      region: input.region,
      postalCode: input.postalCode,
      countryCode: input.countryCode,
      formattedAddress:
          '${input.addressLine1}, ${input.locality}, ${input.countryCode}',
      isDefault: old.isDefault,
      createdAt: old.createdAt,
      updatedAt: DateTime.utc(2026, 12, 20),
    );
    values[index] = updated;
    return updated;
  }

  @override
  Future<void> delete(String addressId, {String? idempotencyKey}) async {
    if (idempotencyKey == null || idempotencyKey.isEmpty) {
      throw StateError('Delete idempotency key is required.');
    }
    mutationKeys.add(idempotencyKey);
    values.removeWhere((item) => item.id == addressId);
  }

  @override
  Future<void> setDefault(String addressId, {String? idempotencyKey}) async {
    if (idempotencyKey == null || idempotencyKey.isEmpty) {
      throw StateError('Default idempotency key is required.');
    }
    mutationKeys.add(idempotencyKey);
    for (var index = 0; index < values.length; index++) {
      final item = values[index];
      values[index] = SavedAddress(
        id: item.id,
        label: item.label,
        addressLine1: item.addressLine1,
        addressLine2: item.addressLine2,
        locality: item.locality,
        region: item.region,
        postalCode: item.postalCode,
        countryCode: item.countryCode,
        formattedAddress: item.formattedAddress,
        latitude: item.latitude,
        longitude: item.longitude,
        geocoder: item.geocoder,
        geocoderVersion: item.geocoderVersion,
        isDefault: item.id == addressId,
        createdAt: item.createdAt,
        updatedAt: item.updatedAt,
      );
    }
  }
}

SavedAddress _address({
  String id = 'address-1',
  String label = 'Home',
  bool geocoded = false,
  bool isDefault = true,
  String countryCode = 'OM',
}) => SavedAddress(
  id: id,
  label: label,
  addressLine1: '1 Example Street',
  locality: 'Muscat',
  countryCode: countryCode,
  formattedAddress: '1 Example Street, Muscat, $countryCode',
  latitude: geocoded ? 23.5880 : null,
  longitude: geocoded ? 58.3829 : null,
  geocoder: geocoded ? 'test-geocoder' : null,
  geocoderVersion: geocoded ? 'v1' : null,
  isDefault: isDefault,
  createdAt: DateTime.utc(2026, 12, 20),
  updatedAt: DateTime.utc(2026, 12, 20),
);

void main() {
  testWidgets('picker lists addresses and emits only the opaque selected ID', (
    tester,
  ) async {
    final store = FakeSavedAddressStore([
      _address(),
      _address(
        id: 'address-2',
        label: 'Office',
        geocoded: true,
        isDefault: false,
      ),
    ]);
    String? selected;

    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: SavedAddressPicker(
            repository: store,
            countryCode: 'OM',
            selectedAddressId: null,
            onChanged: (value) => selected = value,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Home'), findsOneWidget);
    expect(find.text('Office'), findsOneWidget);
    expect(find.textContaining('map location not verified'), findsOneWidget);
    expect(find.textContaining('Location verified'), findsOneWidget);

    await tester.tap(
      find.byKey(const ValueKey('saved-address-option-address-2')),
    );
    expect(selected, 'address-2');
  });

  testWidgets('picker filters by market and clears the optional selection', (
    tester,
  ) async {
    final store = FakeSavedAddressStore([
      _address(),
      _address(id: 'address-ae', label: 'Dubai', countryCode: 'AE'),
    ]);
    String? selected = 'address-1';

    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: SavedAddressPicker(
            repository: store,
            countryCode: 'OM',
            selectedAddressId: selected,
            onChanged: (value) => selected = value,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Home'), findsOneWidget);
    expect(find.text('Dubai'), findsNothing);
    await tester.tap(find.byKey(const ValueKey('saved-address-none')));
    expect(selected, isNull);
  });

  testWidgets('editing an address preserves its original country code', (
    tester,
  ) async {
    final store = FakeSavedAddressStore([
      _address(id: 'address-ae', label: 'Dubai', countryCode: 'AE'),
    ]);
    await tester.pumpWidget(
      MaterialApp(
        home: SavedAddressBookScreen(repository: store, countryCode: 'OM'),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(
      find.byKey(const ValueKey('saved-address-menu-address-ae')),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('save-saved-address')));
    await tester.pumpAndSettle();

    expect(store.values.single.countryCode, 'AE');
  });

  testWidgets('address book creates an address without requesting geocoding', (
    tester,
  ) async {
    final store = FakeSavedAddressStore();
    await tester.pumpWidget(
      MaterialApp(
        home: SavedAddressBookScreen(repository: store, countryCode: 'OM'),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.byKey(const ValueKey('add-saved-address')));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.byKey(const ValueKey('saved-address-label')),
      'Home',
    );
    await tester.enterText(
      find.byKey(const ValueKey('saved-address-line1')),
      '1 Example Street',
    );
    await tester.enterText(
      find.byKey(const ValueKey('saved-address-locality')),
      'Muscat',
    );
    expect(
      find.text(
        'Map verification is optional and is not requested while saving this address.',
      ),
      findsOneWidget,
    );

    await tester.tap(find.byKey(const ValueKey('save-saved-address')));
    await tester.pumpAndSettle();

    expect(store.values, hasLength(1));
    expect(store.values.single.label, 'Home');
    expect(store.values.single.isGeocoded, isFalse);
    expect(find.text('1 Example Street, Muscat, OM'), findsOneWidget);
  });

  testWidgets(
    'address book changes the default and deletes with confirmation',
    (tester) async {
      final store = FakeSavedAddressStore([
        _address(),
        _address(id: 'address-2', label: 'Office', isDefault: false),
      ]);
      await tester.pumpWidget(
        MaterialApp(
          home: SavedAddressBookScreen(repository: store, countryCode: 'OM'),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(
        find.byKey(const ValueKey('saved-address-menu-address-2')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Make default'));
      await tester.pumpAndSettle();
      expect(
        store.values.singleWhere((item) => item.id == 'address-2').isDefault,
        isTrue,
      );

      await tester.tap(
        find.byKey(const ValueKey('saved-address-menu-address-1')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Delete'));
      await tester.pumpAndSettle();
      expect(find.text('Delete saved address?'), findsOneWidget);
      await tester.tap(
        find.byKey(const ValueKey('confirm-delete-saved-address')),
      );
      await tester.pumpAndSettle();

      expect(store.values.map((item) => item.id), ['address-2']);
      expect(find.text('Office'), findsOneWidget);
      expect(find.text('Home'), findsNothing);
    },
  );
}
