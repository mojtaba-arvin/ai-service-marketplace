import '../api/marketplace_api.dart';

class ProfessionalProfile {
  const ProfessionalProfile({
    required this.id,
    required this.displayName,
    required this.active,
    required this.qualificationComplete,
    this.verifiedAt,
  });

  final String id;
  final String displayName;
  final bool active;
  final bool qualificationComplete;
  final DateTime? verifiedAt;

  factory ProfessionalProfile.fromResponse(Object? value) {
    final response = _asMap(value);
    final raw = _asMap(response['profile']);
    final verified = raw['verified_at'];
    return ProfessionalProfile(
      id: _requiredString(raw, 'id'),
      displayName: _requiredString(raw, 'display_name'),
      active: raw['active'] == true,
      qualificationComplete: response['qualification_complete'] == true,
      verifiedAt: verified is String ? DateTime.tryParse(verified) : null,
    );
  }
}

class ProfessionalOffer {
  const ProfessionalOffer({
    required this.id,
    required this.orderId,
    required this.startAt,
    required this.endAt,
    required this.expiresAt,
  });

  final String id;
  final String orderId;
  final DateTime startAt;
  final DateTime endAt;
  final DateTime expiresAt;

  factory ProfessionalOffer.fromJson(Map<String, dynamic> json) {
    return ProfessionalOffer(
      id: _requiredString(json, 'id'),
      orderId: _requiredString(json, 'order_id'),
      startAt: _requiredDate(json, 'start_at'),
      endAt: _requiredDate(json, 'end_at'),
      expiresAt: _requiredDate(json, 'expires_at'),
    );
  }
}

class ProfessionalAssignmentContext {
  const ProfessionalAssignmentContext({
    required this.assignmentId,
    required this.offerId,
  });

  final String assignmentId;
  final String offerId;

  Map<String, dynamic> toJson() => {
    'assignment_id': assignmentId,
    'offer_id': offerId,
  };

  factory ProfessionalAssignmentContext.fromJson(Map<String, dynamic> json) {
    return ProfessionalAssignmentContext(
      assignmentId: _requiredString(json, 'assignment_id'),
      offerId: _requiredString(json, 'offer_id'),
    );
  }
}

class ProfessionalAssignment {
  const ProfessionalAssignment({
    required this.id,
    required this.orderId,
    required this.offerId,
  });

  final String id;
  final String orderId;
  final String offerId;

  factory ProfessionalAssignment.fromResponse(Object? value) {
    final response = _asMap(value);
    final assignment = _asMap(response['assignment']);
    return ProfessionalAssignment(
      id: _requiredString(assignment, 'id'),
      orderId: _requiredString(assignment, 'order_id'),
      offerId: _requiredString(assignment, 'offer_id'),
    );
  }
}

class ProfessionalWorkOrder {
  const ProfessionalWorkOrder({
    required this.id,
    required this.status,
    this.scheduledAt,
    this.amountMinor,
    this.currency,
    this.assignmentId,
    this.offerId,
  });

  final String id;
  final String status;
  final DateTime? scheduledAt;
  final int? amountMinor;
  final String? currency;
  final String? assignmentId;
  final String? offerId;

  ProfessionalWorkOrder withAssignmentContext(
    ProfessionalAssignmentContext? context,
  ) {
    return ProfessionalWorkOrder(
      id: id,
      status: status,
      scheduledAt: scheduledAt,
      amountMinor: amountMinor,
      currency: currency,
      assignmentId: assignmentId ?? context?.assignmentId,
      offerId: offerId ?? context?.offerId,
    );
  }

  factory ProfessionalWorkOrder.fromJson(Map<String, dynamic> json) {
    final scheduled = json['scheduled_at'];
    final amount = json['amount_minor'];
    final currency = json['currency'];
    return ProfessionalWorkOrder(
      id: _requiredString(json, 'id'),
      status: _requiredString(json, 'status'),
      scheduledAt: scheduled is String ? DateTime.tryParse(scheduled) : null,
      amountMinor: amount is int ? amount : null,
      currency: currency is String ? currency : null,
      assignmentId: json['assignment_id'] is String
          ? json['assignment_id'] as String
          : null,
      offerId: json['offer_id'] is String ? json['offer_id'] as String : null,
    );
  }
}

class ProfessionalRepository {
  ProfessionalRepository({required this.api});

  final MarketplaceApi api;

  Future<ProfessionalProfile?> profile() async {
    try {
      return ProfessionalProfile.fromResponse(
        await api.get('/v1/professional/profile', authenticated: true),
      );
    } on ApiException catch (error) {
      if (error.statusCode == 404) return null;
      rethrow;
    }
  }

  Future<void> registerProfile(String displayName) async {
    final name = displayName.trim();
    if (name.isEmpty || name.length > 160) {
      throw ArgumentError.value(
        displayName,
        'displayName',
        'Name must contain 1 to 160 characters.',
      );
    }
    await api.post(
      '/v1/professional/profile',
      body: {'display_name': name},
      authenticated: true,
    );
  }

  Future<void> submitQualification({
    required String categoryId,
    required String countryCode,
    required String regionCode,
    required String cityCode,
    required String areaCode,
    required DateTime availableFrom,
    required DateTime availableUntil,
    required String timezone,
  }) async {
    final values = [
      categoryId,
      countryCode,
      regionCode,
      cityCode,
      areaCode,
      timezone,
    ];
    if (values.any((value) => value.trim().isEmpty)) {
      throw ArgumentError(
        'Category, market, service-area codes and timezone are required.',
      );
    }
    if (!availableUntil.isAfter(availableFrom)) {
      throw ArgumentError('Availability end must be after its start.');
    }
    await api.post(
      '/v1/professional/profile/qualification',
      body: {
        'category_id': categoryId,
        'country_code': countryCode,
        'region_code': regionCode,
        'city_code': cityCode,
        'area_code': areaCode,
        'available_from': availableFrom.toUtc().toIso8601String(),
        'available_until': availableUntil.toUtc().toIso8601String(),
        'timezone': timezone,
      },
      authenticated: true,
    );
  }

  Future<List<ProfessionalOffer>> offers() async {
    final response = _asMap(
      await api.get('/v1/professional/offers', authenticated: true),
    );
    final raw = response['offers'];
    if (raw is! List<Object?>) {
      throw const FormatException(
        'The professional offers response is invalid.',
      );
    }
    return raw
        .whereType<Map<String, dynamic>>()
        .map(ProfessionalOffer.fromJson)
        .toList(growable: false);
  }

  Future<ProfessionalAssignment?> respondToOffer(
    String offerId,
    String action,
  ) async {
    if (offerId.isEmpty || (action != 'accept' && action != 'decline')) {
      throw ArgumentError(
        'A valid offer and accept/decline action are required.',
      );
    }
    final response = await api.post(
      '/v1/professional/offers/${Uri.encodeComponent(offerId)}/$action',
      authenticated: true,
    );
    if (action == 'decline') return null;
    final assignment = ProfessionalAssignment.fromResponse(response);
    if (assignment.offerId != offerId) {
      throw const FormatException(
        'The accepted assignment does not match the selected offer.',
      );
    }
    return assignment;
  }

  Future<List<ProfessionalWorkOrder>> orders() async {
    final response = _asMap(
      await api.get('/v1/professional/orders', authenticated: true),
    );
    final raw = response['orders'];
    if (raw is! List<Object?>) {
      throw const FormatException('The assigned orders response is invalid.');
    }
    return raw
        .whereType<Map<String, dynamic>>()
        .map(ProfessionalWorkOrder.fromJson)
        .toList(growable: false);
  }

  Future<void> transitionOrder(String orderId, String targetStatus) async {
    if (orderId.isEmpty ||
        (targetStatus != 'in_progress' && targetStatus != 'completed')) {
      throw ArgumentError(
        'Only eligible start/completion transitions are supported.',
      );
    }
    await api.post(
      '/v1/professional/orders/${Uri.encodeComponent(orderId)}/transition',
      body: {'to': targetStatus},
      authenticated: true,
    );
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

DateTime _requiredDate(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is String) {
    final parsed = DateTime.tryParse(value);
    if (parsed != null) return parsed;
  }
  throw FormatException('Missing or invalid $key.');
}
