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
