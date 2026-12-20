import '../api/marketplace_api.dart';

class CatalogItem {
  const CatalogItem({
    required this.categoryId,
    required this.categoryName,
    required this.categorySlug,
    required this.menuId,
    required this.serviceCode,
    required this.amountMinor,
    required this.currency,
  });

  final String categoryId;
  final String categoryName;
  final String categorySlug;
  final String menuId;
  final String serviceCode;
  final int amountMinor;
  final String currency;

  factory CatalogItem.fromJson(Map<String, dynamic> json) {
    return CatalogItem(
      categoryId: _requiredString(json, 'category_id'),
      categoryName: _requiredString(json, 'category_name'),
      categorySlug: _requiredString(json, 'category_slug'),
      menuId: _requiredString(json, 'menu_id'),
      serviceCode: _requiredString(json, 'service_code'),
      amountMinor: _requiredInt(json, 'amount_minor'),
      currency: _requiredString(json, 'currency'),
    );
  }
}

class CatalogSnapshot {
  const CatalogSnapshot({
    required this.market,
    required this.currency,
    required this.timezone,
    required this.locale,
    required this.items,
  });

  final String market;
  final String currency;
  final String timezone;
  final String locale;
  final List<CatalogItem> items;

  factory CatalogSnapshot.fromJson(Map<String, dynamic> json) {
    final rawItems = json['items'];
    if (rawItems is! List<Object?>) {
      throw const FormatException(
        'The catalog response did not contain an item list.',
      );
    }
    return CatalogSnapshot(
      market: _requiredString(json, 'market'),
      currency: _requiredString(json, 'currency'),
      timezone: _requiredString(json, 'timezone'),
      locale: _requiredString(json, 'locale'),
      items: rawItems
          .whereType<Map<String, dynamic>>()
          .map(CatalogItem.fromJson)
          .toList(growable: false),
    );
  }
}

class PublishedServiceForm {
  const PublishedServiceForm({
    required this.id,
    required this.menuId,
    required this.serviceCode,
    required this.marketCode,
    required this.locale,
    required this.version,
    required this.schema,
  });

  final String id;
  final String menuId;
  final String serviceCode;
  final String marketCode;
  final String locale;
  final int version;
  final Map<String, dynamic> schema;

  factory PublishedServiceForm.fromJson(Map<String, dynamic> json) {
    final schema = json['schema'];
    if (schema is! Map<String, dynamic>) {
      throw const FormatException(
        'The published questionnaire schema is invalid.',
      );
    }
    return PublishedServiceForm(
      id: _requiredString(json, 'id'),
      menuId: _requiredString(json, 'menu_id'),
      serviceCode: _requiredString(json, 'service_code'),
      marketCode: _requiredString(json, 'market_code'),
      locale: _requiredString(json, 'locale'),
      version: _requiredInt(json, 'version'),
      schema: schema,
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
    final parentCode = json['parent_code'];
    if (parentCode != null && parentCode is! String) {
      throw const FormatException('The geography parent code is invalid.');
    }
    return GeographyNode(
      code: _requiredString(json, 'code'),
      level: _requiredString(json, 'level'),
      label: _requiredString(json, 'label'),
      parentCode: parentCode as String?,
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
    if (rawNodes is! List ||
        rawNodes.any((node) => node is! Map<String, dynamic>)) {
      throw const FormatException('The geography nodes response is invalid.');
    }
    final rawNextOffset = json['next_offset'];
    if (rawNextOffset != null && rawNextOffset is! int) {
      throw const FormatException('The geography pagination cursor is invalid.');
    }
    return GeographyPage(
      marketCode: _requiredString(json, 'market_code'),
      catalogVersion: _requiredString(json, 'catalog_version'),
      resolvedLocale: _requiredString(json, 'resolved_locale'),
      nodes: rawNodes
          .cast<Map<String, dynamic>>()
          .map(GeographyNode.fromJson)
          .toList(growable: false),
      limit: _requiredInt(json, 'limit'),
      offset: _requiredInt(json, 'offset'),
      total: _requiredInt(json, 'total'),
      nextOffset: rawNextOffset as int?,
    );
  }
}

class CatalogRepository {
  CatalogRepository({required this.api});

  final MarketplaceApi api;

  Future<CatalogSnapshot> listVisibleServices() async {
    final response = await api.get('/v1/catalog');
    if (response is! Map<String, dynamic>) {
      throw const FormatException('The catalog response is invalid.');
    }
    return CatalogSnapshot.fromJson(response);
  }

  Future<List<GeographyNode>> geographyChildren({
    required String marketCode,
    required String locale,
    required String expectedLevel,
    String? parentCode,
  }) async {
    final market = marketCode.trim().toUpperCase();
    final requestedLocale = locale.trim();
    if (!RegExp(r'^[A-Z0-9][A-Z0-9_-]{0,15}
    required String menuId,
    required String market,
    required String locale,
  }) async {
    try {
      final response = await api.get(
        '/v1/catalog/service-forms',
        query: {'menu_id': menuId, 'market': market, 'locale': locale},
      );
      if (response is! Map<String, dynamic> ||
          response['form'] is! Map<String, dynamic>) {
        throw const FormatException(
          'The published questionnaire response is invalid.',
        );
      }
      return PublishedServiceForm.fromJson(
        response['form'] as Map<String, dynamic>,
      );
    } on ApiException catch (error) {
      if (error.statusCode == 404) return null;
      rethrow;
    }
  }
}

String _requiredString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is! String || value.isEmpty)
    throw FormatException('Missing or invalid $key.');
  return value;
}

int _requiredInt(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is int) return value;
  throw FormatException('Missing or invalid $key.');
}
).hasMatch(market) ||
        requestedLocale.isEmpty ||
        !const {'region', 'city', 'area'}.contains(expectedLevel) ||
        (expectedLevel == 'region' && parentCode != null) ||
        (expectedLevel != 'region' &&
            (parentCode == null || parentCode.trim().isEmpty))) {
      throw ArgumentError('The requested market geography scope is invalid.');
    }

    const pageSize = 100;
    const maximumOffset = 10000;
    var offset = 0;
    String? catalogVersion;
    String? resolvedLocale;
    int? total;
    final visitedOffsets = <int>{};
    final seenCodes = <String>{};
    final nodes = <GeographyNode>[];

    while (true) {
      if (offset > maximumOffset || !visitedOffsets.add(offset)) {
        throw const FormatException('The geography pagination cursor is invalid.');
      }
      final query = <String, String>{
        'locale': requestedLocale,
        'limit': '$pageSize',
        'offset': '$offset',
        if (parentCode != null) 'parent_code': parentCode,
      };
      final response = await api.get(
        '/v1/markets/${Uri.encodeComponent(market)}/geography',
        query: query,
      );
      if (response is! Map<String, dynamic>) {
        throw const FormatException('The geography response is invalid.');
      }
      final page = GeographyPage.fromJson(response);
      if (page.marketCode != market ||
          page.offset != offset ||
          page.limit != pageSize ||
          page.catalogVersion.isEmpty ||
          page.resolvedLocale.isEmpty) {
        throw const FormatException('The geography page identity is inconsistent.');
      }
      catalogVersion ??= page.catalogVersion;
      resolvedLocale ??= page.resolvedLocale;
      total ??= page.total;
      if (page.catalogVersion != catalogVersion ||
          page.resolvedLocale != resolvedLocale ||
          page.total != total ||
          page.nodes.length > page.limit ||
          nodes.length + page.nodes.length > total) {
        throw const FormatException('The geography pages are inconsistent.');
      }
      for (final node in page.nodes) {
        if (node.level != expectedLevel ||
            node.code.trim().isEmpty ||
            node.label.trim().isEmpty ||
            (parentCode == null
                ? node.parentCode != null
                : node.parentCode != parentCode) ||
            !seenCodes.add(node.code)) {
          throw const FormatException('The geography node hierarchy is invalid.');
        }
        nodes.add(node);
      }

      final nextOffset = page.nextOffset;
      if (nextOffset == null) {
        if (nodes.length != total) {
          throw const FormatException('The geography response is incomplete.');
        }
        break;
      }
      if (nextOffset != offset + page.nodes.length ||
          nextOffset <= offset ||
          nextOffset > maximumOffset ||
          nodes.length >= total) {
        throw const FormatException('The geography pagination cursor did not advance.');
      }
      offset = nextOffset;
    }
    return List<GeographyNode>.unmodifiable(nodes);
  }

  Future<PublishedServiceForm?> publishedForm({
    required String menuId,
    required String market,
    required String locale,
  }) async {
    try {
      final response = await api.get(
        '/v1/catalog/service-forms',
        query: {'menu_id': menuId, 'market': market, 'locale': locale},
      );
      if (response is! Map<String, dynamic> ||
          response['form'] is! Map<String, dynamic>) {
        throw const FormatException(
          'The published questionnaire response is invalid.',
        );
      }
      return PublishedServiceForm.fromJson(
        response['form'] as Map<String, dynamic>,
      );
    } on ApiException catch (error) {
      if (error.statusCode == 404) return null;
      rethrow;
    }
  }
}

String _requiredString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is! String || value.isEmpty)
    throw FormatException('Missing or invalid $key.');
  return value;
}

int _requiredInt(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is int) return value;
  throw FormatException('Missing or invalid $key.');
}
