import 'dart:async';
import 'dart:io';
import 'dart:math';

import '../api/marketplace_api.dart';
import '../offline/offline_queue.dart';

class OrderSummary {
  const OrderSummary({
    required this.id,
    required this.status,
    required this.amountMinor,
    required this.currency,
    this.scheduledAt,
    this.createdAt,
  });

  final String id;
  final String status;
  final int amountMinor;
  final String currency;
  final DateTime? scheduledAt;
  final DateTime? createdAt;

  factory OrderSummary.fromJson(Map<String, dynamic> json) {
    return OrderSummary(
      id: _string(json, 'id'),
      status: _string(json, 'status'),
      amountMinor: json['amount_minor'] is int
          ? json['amount_minor'] as int
          : 0,
      currency: _string(json, 'currency'),
      scheduledAt: DateTime.tryParse(json['scheduled_at'] as String? ?? ''),
      createdAt: DateTime.tryParse(json['created_at'] as String? ?? ''),
    );
  }
}

class OrderHistoryPage {
  const OrderHistoryPage({required this.items, required this.hasMore});

  final List<OrderSummary> items;
  final bool hasMore;

  factory OrderHistoryPage.fromJson(Map<String, dynamic> json) {
    final rawItems = json['items'];
    if (rawItems is! List<Object?>) {
      throw const FormatException(
        'The order history response did not contain items.',
      );
    }
    final orders = <OrderSummary>[];
    for (final raw in rawItems) {
      if (raw is Map<String, dynamic> && raw['order'] is Map<String, dynamic>) {
        orders.add(OrderSummary.fromJson(raw['order'] as Map<String, dynamic>));
      }
    }
    return OrderHistoryPage(items: orders, hasMore: json['has_more'] == true);
  }
}

class OrderRepository {
  OrderRepository({required this.api, this.offlineQueue});

  final MarketplaceApi api;
  final OfflineMutationQueue? offlineQueue;

  Future<bool> bindIdentity(String identityId) async {
    return offlineQueue?.bindIdentity(identityId) ?? true;
  }

  Future<void> unbindIdentity() async {
    await offlineQueue?.unbindIdentity();
  }

  Future<OrderHistoryPage> history() async {
    final response = await api.get('/v1/orders?limit=50', authenticated: true);
    if (response is! Map<String, dynamic>) {
      throw const FormatException('The order history response is invalid.');
    }
    return OrderHistoryPage.fromJson(response);
  }

  Future<Map<String, dynamic>> timeline(String orderId) async {
    final response = await api.get(
      '/v1/orders/' + Uri.encodeComponent(orderId),
      authenticated: true,
    );
    if (response is Map<String, dynamic>) return response;
    throw const FormatException('The order timeline response is invalid.');
  }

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
    final payload = <String, dynamic>{
      'menu_id': menuId,
      'scheduled_at': scheduledAt.toUtc().toIso8601String(),
      'country_code': countryCode,
      'region_code': regionCode,
      'city_code': cityCode,
      'area_code': areaCode,
      if (answers != null) 'answers': answers,
      if (savedAddressId != null && savedAddressId.isNotEmpty)
        'saved_address_id': savedAddressId,
    };
    final key = idempotencyKey ?? newIdempotencyKey();
    try {
      return await _createOnServer(payload, key);
    } on SocketException {
      if (offlineQueue == null) rethrow;
      return _queueForSync(payload, key);
    } on TimeoutException {
      if (offlineQueue == null) rethrow;
      return _queueForSync(payload, key);
    } on HttpException {
      if (offlineQueue == null) rethrow;
      return _queueForSync(payload, key);
    }
  }

  Future<Map<String, dynamic>> _createOnServer(
    Map<String, dynamic> payload,
    String idempotencyKey,
  ) async {
    final response = await api.post(
      '/v1/orders',
      body: payload,
      idempotencyKey: idempotencyKey,
      authenticated: true,
    );
    if (response is Map<String, dynamic> &&
        response['order'] is Map<String, dynamic>) {
      return response['order'] as Map<String, dynamic>;
    }
    throw const FormatException('The order creation response is invalid.');
  }

  Future<Map<String, dynamic>> _queueForSync(
    Map<String, dynamic> payload,
    String idempotencyKey,
  ) async {
    await offlineQueue!.enqueue(
      path: '/v1/orders',
      body: payload,
      idempotencyKey: idempotencyKey,
    );
    return {'queued': true, 'idempotency_key': idempotencyKey};
  }

  Future<int> syncPending() async {
    final queue = offlineQueue;
    if (queue == null) return 0;
    try {
      return await queue.flush(api);
    } on SocketException {
      return 0;
    } on TimeoutException {
      return 0;
    } on HttpException {
      return 0;
    }
  }

  Future<List<PendingMutation>> pendingMutations() async {
    return offlineQueue?.pending() ?? <PendingMutation>[];
  }

  Future<void> discardPending(String idempotencyKey) async {
    await offlineQueue?.discard(idempotencyKey);
  }

  Future<void> cancel({required String orderId, required String reason}) async {
    await api.post(
      '/v1/orders/' + Uri.encodeComponent(orderId) + '/cancel',
      body: {'reason': reason},
      idempotencyKey: newIdempotencyKey(),
      authenticated: true,
    );
  }

  String newIdempotencyKey() {
    final random = Random.secure();
    final bytes = List<int>.generate(24, (_) => random.nextInt(256));
    final suffix = bytes
        .map((value) => value.toRadixString(16).padLeft(2, '0'))
        .join();
    return 'customer-order-$suffix';
  }
}

String _string(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is! String || value.isEmpty)
    throw FormatException('Missing or invalid $key.');
  return value;
}
