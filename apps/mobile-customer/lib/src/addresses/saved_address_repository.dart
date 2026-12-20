import '../api/marketplace_api.dart';

class SavedAddress {
  const SavedAddress({
    required this.id,
    required this.label,
    required this.addressLine1,
    required this.locality,
    required this.countryCode,
    required this.formattedAddress,
    required this.isDefault,
    required this.createdAt,
    required this.updatedAt,
    this.addressLine2,
    this.region,
    this.postalCode,
    this.latitude,
    this.longitude,
    this.geocoder,
    this.geocoderVersion,
  });

  final String id;
  final String label;
  final String addressLine1;
  final String? addressLine2;
  final String locality;
  final String? region;
  final String? postalCode;
  final String countryCode;
  final String formattedAddress;
  final double? latitude;
  final double? longitude;
  final String? geocoder;
  final String? geocoderVersion;
  final bool isDefault;
  final DateTime? createdAt;
  final DateTime? updatedAt;

  bool get isGeocoded =>
      latitude != null &&
      longitude != null &&
      geocoder != null &&
      geocoder!.isNotEmpty &&
      geocoderVersion != null &&
      geocoderVersion!.isNotEmpty;

  factory SavedAddress.fromJson(Map<String, dynamic> json) {
    final latitude = _optionalDouble(json, 'latitude');
    final longitude = _optionalDouble(json, 'longitude');
    if ((latitude == null) != (longitude == null) ||
        (latitude != null && (latitude < -90 || latitude > 90)) ||
        (longitude != null && (longitude < -180 || longitude > 180))) {
      throw const FormatException('Saved address coordinates are invalid.');
    }
    return SavedAddress(
      id: _requiredString(json, 'id'),
      label: _requiredString(json, 'label'),
      addressLine1: _requiredString(json, 'address_line1'),
      addressLine2: _optionalString(json, 'address_line2'),
      locality: _requiredString(json, 'locality'),
      region: _optionalString(json, 'region'),
      postalCode: _optionalString(json, 'postal_code'),
      countryCode: _requiredString(json, 'country_code'),
      formattedAddress: _requiredString(json, 'formatted_address'),
      latitude: latitude,
      longitude: longitude,
      geocoder: _optionalString(json, 'geocoder'),
      geocoderVersion: _optionalString(json, 'geocoder_version'),
      isDefault: json['is_default'] == true,
      createdAt: _optionalDateTime(json, 'created_at'),
      updatedAt: _optionalDateTime(json, 'updated_at'),
    );
  }
}

class SavedAddressInput {
  const SavedAddressInput({
    required this.label,
    required this.addressLine1,
    required this.locality,
    required this.countryCode,
    this.addressLine2,
    this.region,
    this.postalCode,
  });

  final String label;
  final String addressLine1;
  final String? addressLine2;
  final String locality;
  final String? region;
  final String? postalCode;
  final String countryCode;

  Map<String, dynamic> toJson() => {
    'label': label,
    'address_line1': addressLine1,
    if (addressLine2 != null && addressLine2!.isNotEmpty)
      'address_line2': addressLine2,
    'locality': locality,
    if (region != null && region!.isNotEmpty) 'region': region,
    if (postalCode != null && postalCode!.isNotEmpty)
      'postal_code': postalCode,
    'country_code': countryCode,
  };
}

class SavedAddressRepository {
  SavedAddressRepository({
    required this.api,
    required this.marketCode,
    required this.locale,
  }) {
    if (marketCode.trim().isEmpty ||
        marketCode != marketCode.trim() ||
        locale.trim().isEmpty ||
        locale != locale.trim()) {
      throw ArgumentError('An exact market code and locale are required.');
    }
  }

  final MarketplaceApi api;
  final String marketCode;
  final String locale;

  Map<String, String> get _scope => {
    'market_code': marketCode,
    'locale': locale,
  };

  Future<List<SavedAddress>> list() async {
    final response = await api.get(
      '/v1/customer/addresses',
      query: _scope,
      authenticated: true,
    );
    if (response is! Map<String, dynamic> ||
        response['addresses'] is! List<Object?>) {
      throw const FormatException('The saved-address list response is invalid.');
    }
    return (response['addresses'] as List<Object?>)
        .map((raw) {
          if (raw is! Map<String, dynamic>) {
            throw const FormatException('A saved-address record is invalid.');
          }
          return SavedAddress.fromJson(raw);
        })
        .toList(growable: false);
  }

  Future<SavedAddress> create(
    SavedAddressInput input, {
    String? idempotencyKey,
  }) async {
    _validateInput(input);
    final response = await api.post(
      '/v1/customer/addresses',
      body: input.toJson(),
      query: _scope,
      idempotencyKey: idempotencyKey,
      authenticated: true,
    );
    return _addressFromMutation(response);
  }

  Future<SavedAddress> update(
    String addressId,
    SavedAddressInput input, {
    String? idempotencyKey,
  }) async {
    _validateInput(input);
    final response = await api.put(
      '/v1/customer/addresses/${Uri.encodeComponent(_requiredId(addressId))}',
      body: input.toJson(),
      query: _scope,
      idempotencyKey: idempotencyKey ?? _newMutationKey(),
      authenticated: true,
    );
    return _addressFromMutation(response);
  }

  Future<void> delete(String addressId, {String? idempotencyKey}) async {
    await api.delete(
      '/v1/customer/addresses/${Uri.encodeComponent(_requiredId(addressId))}',
      query: _scope,
      idempotencyKey: idempotencyKey ?? _newMutationKey(),
      authenticated: true,
    );
  }

  Future<void> setDefault(String addressId, {String? idempotencyKey}) async {
    final response = await api.post(
      '/v1/customer/addresses/${Uri.encodeComponent(_requiredId(addressId))}/default',
      query: _scope,
      idempotencyKey: idempotencyKey ?? _newMutationKey(),
      authenticated: true,
    );
    if (response is! Map<String, dynamic> || response['is_default'] != true) {
      throw const FormatException('The default-address response is invalid.');
    }
  }

  void _validateInput(SavedAddressInput input) {
    final fields = <(String?, int, bool)>[
      (input.label, 80, true),
      (input.addressLine1, 200, true),
      (input.addressLine2, 200, false),
      (input.locality, 120, true),
      (input.region, 120, false),
      (input.postalCode, 32, false),
    ];
    for (final (value, maxLength, isRequired) in fields) {
      if (value == null) {
        if (isRequired) throw ArgumentError('Required saved-address field is missing.');
        continue;
      }
      if (value.trim() != value ||
          value.length > maxLength ||
          (isRequired && value.isEmpty)) {
        throw ArgumentError('A saved-address field is invalid.');
      }
    }
    if (input.countryCode != marketCode ||
        input.countryCode.length != 2 ||
        input.countryCode.toUpperCase() != input.countryCode ||
        !RegExp(r'^[A-Z]{2}
  String _requiredId(String id) {
    if (id.trim().isEmpty || id != id.trim()) {
      throw ArgumentError.value(id, 'addressId');
    }
    return id;
  }

  SavedAddress _addressFromMutation(Object? response) {
    if (response is! Map<String, dynamic> ||
        response['address'] is! Map<String, dynamic>) {
      throw const FormatException('The saved-address mutation response is invalid.');
    }
    return SavedAddress.fromJson(response['address'] as Map<String, dynamic>);
  }

}

String _requiredString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is! String || value.isEmpty) {
    throw FormatException('Missing or invalid $key.');
  }
  return value;
}

String? _optionalString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value == null) return null;
  if (value is! String) throw FormatException('Invalid $key.');
  return value;
}

double? _optionalDouble(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value == null) return null;
  if (value is num && value.isFinite) return value.toDouble();
  throw FormatException('Invalid $key.');
}

DateTime? _optionalDateTime(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value == null) return null;
  if (value is! String) throw FormatException('Invalid $key.');
  final parsed = DateTime.tryParse(value);
  if (parsed == null) throw FormatException('Invalid $key.');
  return parsed;
}
).hasMatch(input.countryCode)) {
      throw ArgumentError('The address country must match the active market.');
    }
  }

  String _requiredId(String id) {
    if (id.trim().isEmpty || id != id.trim()) {
      throw ArgumentError.value(id, 'addressId');
    }
    return id;
  }

  SavedAddress _addressFromMutation(Object? response) {
    if (response is! Map<String, dynamic> ||
        response['address'] is! Map<String, dynamic>) {
      throw const FormatException('The saved-address mutation response is invalid.');
    }
    return SavedAddress.fromJson(response['address'] as Map<String, dynamic>);
  }

  String _newMutationKey() {
    final random = Random.secure();
    final bytes = List<int>.generate(24, (_) => random.nextInt(256));
    final suffix = bytes
        .map((value) => value.toRadixString(16).padLeft(2, '0'))
        .join();
    return 'customer-address-$suffix';
  }
}

String _requiredString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is! String || value.isEmpty) {
    throw FormatException('Missing or invalid $key.');
  }
  return value;
}

String? _optionalString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value == null) return null;
  if (value is! String) throw FormatException('Invalid $key.');
  return value;
}

double? _optionalDouble(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value == null) return null;
  if (value is num && value.isFinite) return value.toDouble();
  throw FormatException('Invalid $key.');
}

DateTime? _optionalDateTime(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value == null) return null;
  if (value is! String) throw FormatException('Invalid $key.');
  return DateTime.tryParse(value);
}
