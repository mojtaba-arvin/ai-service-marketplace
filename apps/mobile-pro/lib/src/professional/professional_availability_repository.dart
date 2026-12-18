import '../api/marketplace_api.dart';

class ProfessionalWeeklyAvailabilityWindow {
  const ProfessionalWeeklyAvailabilityWindow({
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

  factory ProfessionalWeeklyAvailabilityWindow.fromJson(
    Map<String, dynamic> json,
  ) {
    return ProfessionalWeeklyAvailabilityWindow(
      serviceAreaId: _requiredString(json, 'service_area_id'),
      weekday: _requiredInt(json, 'weekday'),
      startTime: _requiredString(json, 'start_time'),
      endTime: _requiredString(json, 'end_time'),
    );
  }
}

class ProfessionalAvailabilityException {
  const ProfessionalAvailabilityException({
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

  factory ProfessionalAvailabilityException.fromJson(
    Map<String, dynamic> json,
  ) {
    return ProfessionalAvailabilityException(
      serviceAreaId: _requiredString(json, 'service_area_id'),
      date: _requiredString(json, 'date'),
      startTime: _requiredString(json, 'start_time'),
      endTime: _requiredString(json, 'end_time'),
      type: _requiredString(json, 'type'),
    );
  }
}

class ProfessionalAvailabilityScheduleInput {
  const ProfessionalAvailabilityScheduleInput({
    required this.timezone,
    required this.weeklyWindows,
    required this.exceptions,
  });

  final String timezone;
  final List<ProfessionalWeeklyAvailabilityWindow> weeklyWindows;
  final List<ProfessionalAvailabilityException> exceptions;

  Map<String, dynamic> toJson() => {
    'timezone': timezone,
    'weekly_windows': weeklyWindows.map((item) => item.toJson()).toList(),
    'exceptions': exceptions.map((item) => item.toJson()).toList(),
  };
}

class ProfessionalAvailabilitySchedule {
  const ProfessionalAvailabilitySchedule({
    required this.timezone,
    required this.enabled,
    required this.version,
    required this.weeklyWindows,
    required this.exceptions,
    this.updatedAt,
  });

  final String timezone;
  final bool enabled;
  final int version;
  final List<ProfessionalWeeklyAvailabilityWindow> weeklyWindows;
  final List<ProfessionalAvailabilityException> exceptions;
  final DateTime? updatedAt;

  factory ProfessionalAvailabilitySchedule.fromJson(
    Map<String, dynamic> json,
  ) {
    final weekly = json['weekly_windows'];
    final exceptions = json['exceptions'];
    if (weekly is! List || exceptions is! List) {
      throw const FormatException(
        'The availability schedule collections are invalid.',
      );
    }
    return ProfessionalAvailabilitySchedule(
      timezone: _requiredString(json, 'timezone'),
      enabled: json['enabled'] == true,
      version: _requiredInt(json, 'version'),
      weeklyWindows: weekly
          .whereType<Map<String, dynamic>>()
          .map(ProfessionalWeeklyAvailabilityWindow.fromJson)
          .toList(growable: false),
      exceptions: exceptions
          .whereType<Map<String, dynamic>>()
          .map(ProfessionalAvailabilityException.fromJson)
          .toList(growable: false),
      updatedAt: _optionalDate(json['updated_at']),
    );
  }
}

class VersionedProfessionalAvailability {
  const VersionedProfessionalAvailability({
    required this.schedule,
    required this.etag,
    required this.version,
  });

  final ProfessionalAvailabilitySchedule? schedule;
  final String etag;
  final int version;

  bool get exists => schedule != null;
  bool get enabled => schedule?.enabled ?? false;
}

class ProfessionalAvailabilityRepository {
  ProfessionalAvailabilityRepository({required this.api});

  final MarketplaceApi api;

  Future<VersionedProfessionalAvailability> get() async {
    final response = await api.request(
      'GET',
      '/v1/professional/availability',
      authenticated: true,
    );
    final body = _asMap(response.body);
    final version = _requiredInt(body, 'version');
    final rawSchedule = body['schedule'];
    final schedule = rawSchedule == null
        ? null
        : ProfessionalAvailabilitySchedule.fromJson(
            _asMap(rawSchedule),
          );
    final etag = response.header('etag');
    if (etag == null) {
      throw const FormatException(
        'The availability response is missing its ETag.',
      );
    }
    _validateEtag(etag, version);
    if (schedule != null && schedule.version != version) {
      throw const FormatException(
        'The schedule version does not match its response envelope.',
      );
    }
    return VersionedProfessionalAvailability(
      schedule: schedule,
      etag: etag,
      version: version,
    );
  }

  Future<VersionedProfessionalAvailability> replace({
    required VersionedProfessionalAvailability current,
    required ProfessionalAvailabilityScheduleInput input,
  }) async {
    _validateCurrent(current);
    if (input.timezone.trim().isEmpty) {
      throw ArgumentError.value(input.timezone, 'timezone');
    }
    final response = await api.request(
      'PUT',
      '/v1/professional/availability',
      body: input.toJson(),
      headers: {'If-Match': current.etag},
      authenticated: true,
    );
    return _parseMutation(response);
  }

  Future<VersionedProfessionalAvailability> pause(
    VersionedProfessionalAvailability current,
  ) async {
    _validateCurrent(current);
    final response = await api.request(
      'DELETE',
      '/v1/professional/availability',
      headers: {'If-Match': current.etag},
      authenticated: true,
    );
    if (response.statusCode == 204) {
      final etag = response.header('etag');
      if (etag == null) {
        throw const FormatException(
          'The pause response is missing its ETag.',
        );
      }
      final version = _versionFromEtag(etag);
      final previous = current.schedule;
      final pausedSchedule = previous == null
          ? null
          : ProfessionalAvailabilitySchedule(
              timezone: previous.timezone,
              enabled: false,
              version: version,
              weeklyWindows: previous.weeklyWindows,
              exceptions: previous.exceptions,
              updatedAt: previous.updatedAt,
            );
      return VersionedProfessionalAvailability(
        schedule: pausedSchedule,
        etag: etag,
        version: version,
      );
    }
    return _parseMutation(response);
  }

  VersionedProfessionalAvailability _parseMutation(ApiResponse response) {
    final body = _asMap(response.body);
    final version = _requiredInt(body, 'version');
    final rawSchedule = body['schedule'];
    if (rawSchedule == null) {
      throw const FormatException(
        'A successful schedule mutation must return a schedule.',
      );
    }
    final schedule = ProfessionalAvailabilitySchedule.fromJson(
      _asMap(rawSchedule),
    );
    final etag = response.header('etag');
    if (etag == null) {
      throw const FormatException(
        'The availability mutation is missing its ETag.',
      );
    }
    _validateEtag(etag, version);
    if (schedule.version != version) {
      throw const FormatException(
        'The schedule version does not match its response envelope.',
      );
    }
    return VersionedProfessionalAvailability(
      schedule: schedule,
      etag: etag,
      version: version,
    );
  }
}

void _validateCurrent(VersionedProfessionalAvailability current) {
  _validateEtag(current.etag, current.version);
  if (current.schedule != null &&
      current.schedule!.version != current.version) {
    throw ArgumentError('The current schedule and version do not match.');
  }
}

void _validateEtag(String etag, int version) {
  if (_versionFromEtag(etag) != version) {
    throw FormatException('Invalid availability ETag: $etag');
  }
}

int _versionFromEtag(String etag) {
  final match = RegExp(r'^"(0|[1-9][0-9]*)"$').firstMatch(etag.trim());
  if (match == null) {
    throw FormatException(
      'A strong quoted availability ETag is required: $etag',
    );
  }
  return int.parse(match.group(1)!);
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
  if (value is int && value >= 0) return value;
  throw FormatException('Missing or invalid $key.');
}

DateTime? _optionalDate(Object? value) =>
    value is String ? DateTime.tryParse(value) : null;
