import '../api/marketplace_api.dart';

class ProviderMarketMembership {
  const ProviderMarketMembership({
    required this.id,
    required this.marketCode,
    required this.active,
    required this.marketEnabled,
    required this.version,
  });

  final String id;
  final String marketCode;
  final bool active;
  final bool marketEnabled;
  final int version;

  String get etag => '"$version"';

  factory ProviderMarketMembership.fromJson(Map<String, dynamic> json) {
    return ProviderMarketMembership(
      id: _requiredString(json, 'id'),
      marketCode: _requiredString(json, 'market_code'),
      active: _requiredBool(json, 'active'),
      marketEnabled: _requiredBool(json, 'market_enabled'),
      version: _requiredInt(json, 'version'),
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
  });

  final String id;
  final String? marketCode;
  final String regionCode;
  final String cityCode;
  final String areaCode;
  final bool active;
  final int version;

  bool get isLegacy => marketCode == null;
  String get etag => '"$version"';

  factory ProfessionalServiceArea.fromJson(Map<String, dynamic> json) {
    final rawMarket = json['market_code'];
    if (rawMarket is! String) {
      throw const FormatException('Missing or invalid market_code.');
    }
    return ProfessionalServiceArea(
      id: _requiredString(json, 'id'),
      marketCode: rawMarket.trim().isEmpty ? null : rawMarket,
      regionCode: _requiredString(json, 'region_code'),
      cityCode: _requiredString(json, 'city_code'),
      areaCode: _requiredString(json, 'area_code'),
      active: _requiredBool(json, 'active'),
      version: _requiredInt(json, 'version'),
    );
  }
}

class ProviderWeeklyAvailabilityWindow {
  const ProviderWeeklyAvailabilityWindow({
    required this.serviceAreaId,
    required this.weekday,
    required this.startTime,
    required this.endTime,
  });

  final String serviceAreaId;
  final int weekday;
  final String startTime;
  final String endTime;

  Map<String, dynamic> toJson() => {
    'service_area_id': serviceAreaId,
    'weekday': weekday,
    'start_time': startTime,
    'end_time': endTime,
  };

  factory ProviderWeeklyAvailabilityWindow.fromJson(
    Map<String, dynamic> json,
  ) {
    return ProviderWeeklyAvailabilityWindow(
      serviceAreaId: _requiredString(json, 'service_area_id'),
      weekday: _requiredInt(json, 'weekday'),
      startTime: _requiredString(json, 'start_time'),
      endTime: _requiredString(json, 'end_time'),
    );
  }
}

class ProviderAvailabilityException {
  const ProviderAvailabilityException({
    required this.serviceAreaId,
    required this.date,
    required this.startTime,
    required this.endTime,
    required this.type,
  });

  final String serviceAreaId;
  final String date;
  final String startTime;
  final String endTime;
  final String type;

  Map<String, dynamic> toJson() => {
    'service_area_id': serviceAreaId,
    'date': date,
    'start_time': startTime,
    'end_time': endTime,
    'type': type,
  };

  factory ProviderAvailabilityException.fromJson(
    Map<String, dynamic> json,
  ) {
    return ProviderAvailabilityException(
      serviceAreaId: _requiredString(json, 'service_area_id'),
      date: _requiredString(json, 'date'),
      startTime: _requiredString(json, 'start_time'),
      endTime: _requiredString(json, 'end_time'),
      type: _requiredString(json, 'type'),
    );
  }
}

class ProviderAvailabilityScheduleInput {
  const ProviderAvailabilityScheduleInput({
    required this.timezone,
    required this.weeklyWindows,
    required this.exceptions,
  });

  final String timezone;
  final List<ProviderWeeklyAvailabilityWindow> weeklyWindows;
  final List<ProviderAvailabilityException> exceptions;

  Map<String, dynamic> toJson() => {
    'timezone': timezone,
    'weekly_windows': weeklyWindows.map((item) => item.toJson()).toList(),
    'exceptions': exceptions.map((item) => item.toJson()).toList(),
  };
}

class ProviderAvailabilitySchedule {
  const ProviderAvailabilitySchedule({
    required this.timezone,
    required this.enabled,
    required this.version,
    required this.weeklyWindows,
    required this.exceptions,
  });

  final String timezone;
  final bool enabled;
  final int version;
  final List<ProviderWeeklyAvailabilityWindow> weeklyWindows;
  final List<ProviderAvailabilityException> exceptions;

  factory ProviderAvailabilitySchedule.fromJson(Map<String, dynamic> json) {
    final rawWindows = json['weekly_windows'];
    final rawExceptions = json['exceptions'];
    if ((rawWindows != null && rawWindows is! List) ||
        (rawExceptions != null && rawExceptions is! List)) {
      throw const FormatException('The availability schedule lists are invalid.');
    }
    final windows = rawWindows as List? ?? const [];
    final exceptions = rawExceptions as List? ?? const [];
    return ProviderAvailabilitySchedule(
      timezone: _requiredString(json, 'timezone'),
      enabled: _requiredBool(json, 'enabled'),
      version: _requiredInt(json, 'version'),
      weeklyWindows: windows
          .whereType<Map<String, dynamic>>()
          .map(ProviderWeeklyAvailabilityWindow.fromJson)
          .toList(growable: false),
      exceptions: exceptions
          .whereType<Map<String, dynamic>>()
          .map(ProviderAvailabilityException.fromJson)
          .toList(growable: false),
    );
  }
}

class ProviderAvailabilityState {
  const ProviderAvailabilityState({
    required this.schedule,
    required this.version,
    required this.etag,
  });

  final ProviderAvailabilitySchedule? schedule;
  final int version;
  final String etag;
}

class GeographyNode {
  const GeographyNode({
    required this.code,
    required this.level,
    required this.label,
    required this.sortOrder,
    this.parentCode,
  });

  final String code;
  final String level;
  final String label;
  final int sortOrder;
  final String? parentCode;

  factory GeographyNode.fromJson(Map<String, dynamic> json) {
    final parent = json['parent_code'];
    return GeographyNode(
      code: _requiredString(json, 'code'),
      level: _requiredString(json, 'level'),
      label: _requiredString(json, 'label'),
      sortOrder: _requiredInt(json, 'sort_order'),
      parentCode: parent is String ? parent : null,
    );
  }
}

class GeographyPage {
  const GeographyPage({
    required this.marketCode,
    required this.catalogVersion,
    required this.resolvedLocale,
    required this.nodes,
    required this.limit,
    required this.offset,
    required this.total,
    this.nextOffset,
  });

  final String marketCode;
  final String catalogVersion;
  final String resolvedLocale;
  final List<GeographyNode> nodes;
  final int limit;
  final int offset;
  final int total;
  final int? nextOffset;

  factory GeographyPage.fromJson(Map<String, dynamic> json) {
    final rawNodes = json['nodes'];
    final next = json['next_offset'];
    if (rawNodes is! List<Object?> || (next != null && next is! int)) {
      throw const FormatException('The geography page is invalid.');
    }
    return GeographyPage(
      marketCode: _requiredString(json, 'market_code'),
      catalogVersion: _requiredString(json, 'catalog_version'),
      resolvedLocale: _requiredString(json, 'resolved_locale'),
      nodes: rawNodes
          .whereType<Map<String, dynamic>>()
          .map(GeographyNode.fromJson)
          .toList(growable: false),
      limit: _requiredInt(json, 'limit'),
      offset: _requiredInt(json, 'offset'),
      total: _requiredInt(json, 'total'),
      nextOffset: next as int?,
    );
  }
}

class ProfessionalManagementRepository {
  ProfessionalManagementRepository({required this.api});

  final MarketplaceApi api;

  Future<List<ProviderMarketMembership>> markets() async {
    final response = _asMap(
      await api.get('/v1/professional/markets', authenticated: true),
    );
    final raw = response['markets'];
    if (raw is! List<Object?>) {
      throw const FormatException('The professional markets response is invalid.');
    }
    return raw
        .whereType<Map<String, dynamic>>()
        .map(ProviderMarketMembership.fromJson)
        .toList(growable: false);
  }

  Future<ProviderMarketMembership> enrollMarket(String marketCode) async {
    final code = _marketCode(marketCode);
    final response = await api.request(
      'PUT',
      '/v1/professional/markets/${Uri.encodeComponent(code)}',
      authenticated: true,
    );
    return ProviderMarketMembership.fromJson(
      _asMap(_asMap(response.body)['market']),
    );
  }

  Future<ProviderMarketMembership> deactivateMarket(
    ProviderMarketMembership membership,
  ) async {
    final response = await api.request(
      'DELETE',
      '/v1/professional/markets/${Uri.encodeComponent(membership.marketCode)}',
      headers: {'If-Match': membership.etag},
      authenticated: true,
    );
    return ProviderMarketMembership.fromJson(
      _asMap(_asMap(response.body)['market']),
    );
  }

  Future<List<ProfessionalServiceArea>> serviceAreas() async {
    final response = _asMap(
      await api.get('/v1/professional/service-areas', authenticated: true),
    );
    final raw = response['service_areas'];
    if (raw is! List<Object?>) {
      throw const FormatException('The professional service areas response is invalid.');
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
    final response = await api.request(
      'POST',
      '/v1/professional/service-areas',
      body: {
        'market_code': _marketCode(marketCode),
        'region_code': _requiredValue(regionCode, 'regionCode'),
        'city_code': _requiredValue(cityCode, 'cityCode'),
        'area_code': _requiredValue(areaCode, 'areaCode'),
      },
      authenticated: true,
    );
    return ProfessionalServiceArea.fromJson(
      _asMap(_asMap(response.body)['service_area']),
    );
  }

  Future<ProfessionalServiceArea> updateServiceArea({
    required ProfessionalServiceArea current,
    required String regionCode,
    required String cityCode,
    required String areaCode,
  }) async {
    final marketCode = current.marketCode;
    if (marketCode == null) {
      throw ArgumentError('A legacy service area has no authoritative market.');
    }
    final response = await api.request(
      'PATCH',
      '/v1/professional/service-areas/${Uri.encodeComponent(current.id)}',
      headers: {'If-Match': current.etag},
      body: {
        'market_code': marketCode,
        'region_code': _requiredValue(regionCode, 'regionCode'),
        'city_code': _requiredValue(cityCode, 'cityCode'),
        'area_code': _requiredValue(areaCode, 'areaCode'),
      },
      authenticated: true,
    );
    return ProfessionalServiceArea.fromJson(
      _asMap(_asMap(response.body)['service_area']),
    );
  }

  Future<ProfessionalServiceArea> deactivateServiceArea(
    ProfessionalServiceArea current,
  ) async {
    final response = await api.request(
      'DELETE',
      '/v1/professional/service-areas/${Uri.encodeComponent(current.id)}',
      headers: {'If-Match': current.etag},
      authenticated: true,
    );
    return ProfessionalServiceArea.fromJson(
      _asMap(_asMap(response.body)['service_area']),
    );
  }

  Future<ProviderAvailabilityState> availability() async {
    final response = await api.request(
      'GET',
      '/v1/professional/availability',
      authenticated: true,
    );
    return _availabilityState(response);
  }

  Future<ProviderAvailabilityState> replaceAvailability({
    required ProviderAvailabilityScheduleInput input,
    required String etag,
  }) async {
    if (etag.trim().isEmpty) {
      throw ArgumentError('The current availability ETag is required.');
    }
    final response = await api.request(
      'PUT',
      '/v1/professional/availability',
      body: input.toJson(),
      headers: {'If-Match': etag},
      authenticated: true,
    );
    return _availabilityState(response);
  }

  Future<ProviderAvailabilityState> pauseAvailability({
    required String etag,
  }) async {
    if (etag.trim().isEmpty) {
      throw ArgumentError('The current availability ETag is required.');
    }
    final response = await api.request(
      'DELETE',
      '/v1/professional/availability',
      headers: {'If-Match': etag},
      authenticated: true,
    );
    return _availabilityState(response);
  }

  Future<GeographyPage> geographyPage({
    required String marketCode,
    required String locale,
    String? parentCode,
    int limit = 100,
    int offset = 0,
  }) async {
    if (limit < 1 || limit > 100 || offset < 0 || offset > 10000) {
      throw ArgumentError('Geography pagination is outside the API limits.');
    }
    final query = <String, String>{
      'locale': _requiredValue(locale, 'locale'),
      'limit': '$limit',
      'offset': '$offset',
    };
    if (parentCode != null && parentCode.trim().isNotEmpty) {
      query['parent_code'] = parentCode.trim();
    }
    final response = _asMap(
      await api.get(
        '/v1/markets/${Uri.encodeComponent(_marketCode(marketCode))}/geography',
        query: query,
      ),
    );
    return GeographyPage.fromJson(response);
  }

  Future<List<GeographyNode>> geographyNodes({
    required String marketCode,
    required String locale,
    String? parentCode,
  }) async {
    final nodes = <GeographyNode>[];
    var offset = 0;
    while (true) {
      final page = await geographyPage(
        marketCode: marketCode,
        locale: locale,
        parentCode: parentCode,
        offset: offset,
      );
      nodes.addAll(page.nodes);
      final next = page.nextOffset;
      if (next == null) return List.unmodifiable(nodes);
      if (next <= offset || next > 10000) {
        throw const FormatException('The geography pagination cursor is invalid.');
      }
      offset = next;
    }
  }

  ProviderAvailabilityState _availabilityState(ApiResponse response) {
    final etag = response.header('etag');
    if (etag == null || etag.isEmpty) {
      throw const FormatException('The availability response did not contain an ETag.');
    }
    if (response.body == null) {
      return ProviderAvailabilityState(
        schedule: null,
        version: 0,
        etag: etag,
      );
    }
    final payload = _asMap(response.body);
    final rawSchedule = payload['schedule'];
    final schedule = rawSchedule == null
        ? null
        : ProviderAvailabilitySchedule.fromJson(_asMap(rawSchedule));
    return ProviderAvailabilityState(
      schedule: schedule,
      version: _requiredInt(payload, 'version'),
      etag: etag,
    );
  }
}

String _marketCode(String value) {
  final normalized = value.trim().toUpperCase();
  if (normalized.isEmpty) throw ArgumentError('A market code is required.');
  return normalized;
}

String _requiredValue(String value, String name) {
  final normalized = value.trim();
  if (normalized.isEmpty) throw ArgumentError('$name is required.');
  return normalized;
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

int _requiredInt(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is int) return value;
  throw FormatException('Missing or invalid $key.');
}

bool _requiredBool(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is bool) return value;
  throw FormatException('Missing or invalid $key.');
}
