import '../api/marketplace_api.dart';

class ProviderMarketMembership {
  const ProviderMarketMembership({
    required this.id,
    required this.marketCode,
    required this.active,
    required this.marketEnabled,
    required this.version,
    this.createdAt,
    this.updatedAt,
  });

  final String id;
  final String marketCode;
  final bool active;
  final bool marketEnabled;
  final int version;
  final DateTime? createdAt;
  final DateTime? updatedAt;

  String get etag => '"$version"';

  factory ProviderMarketMembership.fromJson(Map<String, dynamic> json) {
    return ProviderMarketMembership(
      id: _requiredString(json, 'id'),
      marketCode: _requiredString(json, 'market_code'),
      active: json['active'] == true,
      marketEnabled: json['market_enabled'] == true,
      version: _requiredInt(json, 'version'),
      createdAt: _optionalDate(json['created_at']),
      updatedAt: _optionalDate(json['updated_at']),
    );
  }
}

class ProfessionalServiceArea {
  const ProfessionalServiceArea({
    required this.id,
    required this.marketCode,
    required this.regionCode,
    required this.cityCode,
    required this.areaCode,
    required this.active,
    required this.version,
    this.createdAt,
    this.updatedAt,
    this.deactivatedAt,
  });

  final String id;
  final String marketCode;
  final String regionCode;
  final String cityCode;
  final String areaCode;
  final bool active;
  final int version;
  final DateTime? createdAt;
  final DateTime? updatedAt;
  final DateTime? deactivatedAt;

  String get etag => '"$version"';
  bool get isLegacyUnscoped => marketCode.isEmpty;

  factory ProfessionalServiceArea.fromJson(Map<String, dynamic> json) {
    return ProfessionalServiceArea(
      id: _requiredString(json, 'id'),
      marketCode: _optionalString(json['market_code']) ?? '',
      regionCode: _requiredString(json, 'region_code'),
      cityCode: _requiredString(json, 'city_code'),
      areaCode: _requiredString(json, 'area_code'),
      active: json['active'] == true,
      version: _requiredInt(json, 'version'),
      createdAt: _optionalDate(json['created_at']),
      updatedAt: _optionalDate(json['updated_at']),
      deactivatedAt: _optionalDate(json['deactivated_at']),
    );
  }
}

class GeographyNode {
  const GeographyNode({
    required this.code,
    required this.level,
    required this.label,
    this.parentCode,
  });

  final String code;
  final String level;
  final String label;
  final String? parentCode;

  factory GeographyNode.fromJson(Map<String, dynamic> json) {
    return GeographyNode(
      code: _requiredString(json, 'code'),
      level: _requiredString(json, 'level'),
      label: _requiredString(json, 'label'),
      parentCode: _optionalString(json['parent_code']),
    );
  }
}

class GeographyPage {
  const GeographyPage({
    required this.marketCode,
    required this.resolvedLocale,
    required this.nodes,
    required this.limit,
    required this.offset,
    this.nextOffset,
    this.catalogVersion = '',
    this.total = 0,
  });

  final String marketCode;
  final String resolvedLocale;
  final String catalogVersion;
  final int total;
  final List<GeographyNode> nodes;
  final int limit;
  final int offset;
  final int? nextOffset;

  bool get hasMore => nextOffset != null;

  factory GeographyPage.fromJson(Map<String, dynamic> json) {
    final raw = json['nodes'];
    if (raw is! List) {
      throw const FormatException(
        'The geography nodes response is invalid.',
      );
    }
    return GeographyPage(
      marketCode: _requiredString(json, 'market_code'),
      resolvedLocale: _requiredString(json, 'resolved_locale'),
      catalogVersion: _optionalString(json['catalog_version']) ?? '',
      total: _requiredInt(json, 'total'),
      nodes: raw
          .whereType<Map<String, dynamic>>()
          .map(GeographyNode.fromJson)
          .toList(growable: false),
      limit: _requiredInt(json, 'limit'),
      offset: _requiredInt(json, 'offset'),
      nextOffset: json['next_offset'] is int
          ? json['next_offset'] as int
          : null,
    );
  }
}

class ProfessionalMarketRepository {
  ProfessionalMarketRepository({required this.api});

  final MarketplaceApi api;

  Future<List<ProviderMarketMembership>> memberships() async {
    final response = _asMap(
      await api.get('/v1/professional/markets', authenticated: true),
    );
    final raw = response['markets'];
    if (raw is! List) {
      throw const FormatException(
        'The market memberships response is invalid.',
      );
    }
    return raw
        .whereType<Map<String, dynamic>>()
        .map(ProviderMarketMembership.fromJson)
        .toList(growable: false);
  }

  Future<ProviderMarketMembership> enroll(String marketCode) async {
    final code = _normalizeMarketCode(marketCode);
    final response = await api.request(
      'PUT',
      '/v1/professional/markets/${Uri.encodeComponent(code)}',
      authenticated: true,
    );
    return ProviderMarketMembership.fromJson(
      _asMap(response.body)['market'] as Map<String, dynamic>,
    );
  }

  Future<ProviderMarketMembership> deactivate(
    ProviderMarketMembership membership,
  ) async {
    if (membership.version < 1) {
      throw ArgumentError.value(membership.version, 'version');
    }
    final response = await api.request(
      'DELETE',
      '/v1/professional/markets/${Uri.encodeComponent(membership.marketCode)}',
      headers: {'If-Match': membership.etag},
      authenticated: true,
    );
    return ProviderMarketMembership.fromJson(
      _asMap(response.body)['market'] as Map<String, dynamic>,
    );
  }

  Future<List<ProfessionalServiceArea>> serviceAreas() async {
    final response = _asMap(
      await api.get('/v1/professional/service-areas', authenticated: true),
    );
    final raw = response['service_areas'];
    if (raw is! List) {
      throw const FormatException('The service areas response is invalid.');
    }
    return raw
        .whereType<Map<String, dynamic>>()
        .map(ProfessionalServiceArea.fromJson)
        .toList(growable: false);
  }

  Future<ProfessionalServiceArea> createServiceArea({
    required String marketCode,
    required String regionCode,
    required String cityCode,
    required String areaCode,
  }) async {
    final market = _normalizeMarketCode(marketCode);
    final region = _requiredCode(regionCode, 'regionCode');
    final city = _requiredCode(cityCode, 'cityCode');
    final area = _requiredCode(areaCode, 'areaCode');
    final response = await api.request(
      'POST',
      '/v1/professional/service-areas',
      body: {
        'market_code': market,
        'region_code': region,
        'city_code': city,
        'area_code': area,
      },
      idempotencyKey: 'service-area-$market-$region-$city-$area',
      authenticated: true,
    );
    return ProfessionalServiceArea.fromJson(
      _asMap(response.body)['service_area'] as Map<String, dynamic>,
    );
  }

  Future<ProfessionalServiceArea> updateServiceArea({
    required ProfessionalServiceArea current,
    required String regionCode,
    required String cityCode,
    required String areaCode,
  }) async {
    if (current.isLegacyUnscoped) {
      throw StateError('Legacy unscoped service areas cannot be edited.');
    }
    final response = await api.request(
      'PATCH',
      '/v1/professional/service-areas/${Uri.encodeComponent(current.id)}',
      body: {
        'market_code': current.marketCode,
        'region_code': _requiredCode(regionCode, 'regionCode'),
        'city_code': _requiredCode(cityCode, 'cityCode'),
        'area_code': _requiredCode(areaCode, 'areaCode'),
      },
      headers: {'If-Match': current.etag},
      authenticated: true,
    );
    return ProfessionalServiceArea.fromJson(
      _asMap(response.body)['service_area'] as Map<String, dynamic>,
    );
  }

  Future<ProfessionalServiceArea> deactivateServiceArea(
    ProfessionalServiceArea current,
  ) async {
    if (current.version < 1) {
      throw ArgumentError.value(current.version, 'version');
    }
    final response = await api.request(
      'DELETE',
      '/v1/professional/service-areas/${Uri.encodeComponent(current.id)}',
      headers: {'If-Match': current.etag},
      authenticated: true,
    );
    return ProfessionalServiceArea.fromJson(
      _asMap(response.body)['service_area'] as Map<String, dynamic>,
    );
  }

  Future<GeographyPage> geography({
    required String marketCode,
    String? locale,
    String? parentCode,
    int limit = 50,
    int offset = 0,
  }) async {
    if (limit < 1 || limit > 100 || offset < 0 || offset > 10000) {
      throw ArgumentError(
        'Geography pagination is outside the supported bounds.',
      );
    }
    final query = <String, String>{
      'limit': '$limit',
      'offset': '$offset',
      if (locale != null && locale.trim().isNotEmpty) 'locale': locale.trim(),
      if (parentCode != null && parentCode.trim().isNotEmpty)
        'parent_code': _requiredCode(parentCode, 'parentCode'),
    };
    final encodedMarketCode = Uri.encodeComponent(
      _normalizeMarketCode(marketCode),
    );
    final response = await api.get(
      '/v1/markets/$encodedMarketCode/geography',
      query: query,
    );
    return GeographyPage.fromJson(_asMap(response));
  }
}

Map<String, dynamic> _asMap(Object? value) {
  if (value is Map<String, dynamic>) return value;
  throw const FormatException('The API returned an unexpected response shape.');
}

String _requiredString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is String && value.isNotEmpty) return value;
  throw FormatException('Missing or invalid $key.');
}

String? _optionalString(Object? value) => value is String ? value : null;

int _requiredInt(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is int && value >= 0) return value;
  throw FormatException('Missing or invalid $key.');
}

DateTime? _optionalDate(Object? value) =>
    value is String ? DateTime.tryParse(value) : null;

String _normalizeMarketCode(String value) {
  final code = value.trim().toUpperCase();
  if (!RegExp(r'^[A-Z]{2,8}$').hasMatch(code)) {
    throw ArgumentError.value(value, 'marketCode');
  }
  return code;
}

String _requiredCode(String value, String name) {
  final code = value.trim();
  if (code.isEmpty || code.length > 64) {
    throw ArgumentError.value(value, name);
  }
  return code;
}
