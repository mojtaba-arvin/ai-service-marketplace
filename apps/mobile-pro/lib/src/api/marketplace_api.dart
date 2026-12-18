import 'dart:async';
import 'dart:convert';
import 'dart:io';

typedef AccessTokenProvider = Future<String?> Function();
typedef SessionRefreshHandler = Future<void> Function();

class ApiResponse {
  const ApiResponse({
    required this.statusCode,
    required this.headers,
    required this.body,
  });

  final int statusCode;
  final Map<String, String> headers;
  final Object? body;

  String? header(String name) => headers[name.toLowerCase()];
}

class ApiException implements Exception {
  const ApiException({
    required this.statusCode,
    required this.message,
    this.code,
  });

  final int statusCode;
  final String message;
  final String? code;

  bool get isUnauthorized => statusCode == HttpStatus.unauthorized;
  bool get isForbidden => statusCode == HttpStatus.forbidden;
  bool get isNotFound => statusCode == HttpStatus.notFound;
  bool get isConflict => statusCode == HttpStatus.conflict;
  bool get isPreconditionRequired => statusCode == 428;
  bool get isValidationError => statusCode == HttpStatus.unprocessableEntity;
  bool get isUnavailable => statusCode == HttpStatus.serviceUnavailable;
  bool get isRateLimited => statusCode == HttpStatus.tooManyRequests;

  @override
  String toString() => 'ApiException($statusCode, $code): $message';
}

class MarketplaceApi {
  MarketplaceApi({
    required this.baseUri,
    HttpClient? client,
    this.accessTokenProvider,
    this.refreshSession,
    this.timeout = const Duration(seconds: 20),
    this.maxResponseBytes = 1024 * 1024,
  }) : _client = client ?? HttpClient() {
    final isLoopback =
        baseUri.host == 'localhost' ||
        baseUri.host == '127.0.0.1' ||
        baseUri.host == '::1';
    if (baseUri.scheme != 'https' &&
        !(baseUri.scheme == 'http' && isLoopback)) {
      throw ArgumentError.value(
        baseUri,
        'baseUri',
        'HTTPS is required outside loopback tests',
      );
    }
    if (!baseUri.hasAuthority) {
      throw ArgumentError.value(
        baseUri,
        'baseUri',
        'An API authority is required',
      );
    }
  }

  final Uri baseUri;
  final HttpClient _client;
  final AccessTokenProvider? accessTokenProvider;
  SessionRefreshHandler? refreshSession;
  final Duration timeout;
  final int maxResponseBytes;

  Future<Object?> get(
    String path, {
    Map<String, String> query = const {},
    bool authenticated = false,
  }) async {
    return (await request(
      'GET',
      path,
      query: query,
      authenticated: authenticated,
    )).body;
  }

  Future<Object?> post(
    String path, {
    Object? body,
    String? idempotencyKey,
    bool authenticated = true,
  }) async {
    return (await request(
      'POST',
      path,
      body: body,
      idempotencyKey: idempotencyKey,
      authenticated: authenticated,
    )).body;
  }

  Future<ApiResponse> request(
    String method,
    String path, {
    Object? body,
    Map<String, String> query = const {},
    Map<String, String> headers = const {},
    String? idempotencyKey,
    bool authenticated = false,
    bool? retryUnauthorized,
  }) async {
    final verb = method.toUpperCase();
    const allowedMethods = {'GET', 'POST', 'PUT', 'PATCH', 'DELETE'};
    if (!allowedMethods.contains(verb)) {
      throw ArgumentError.value(method, 'method', 'Unsupported API method.');
    }

    final relativePath = path.startsWith('/') ? path.substring(1) : path;
    final resolved = baseUri.resolve(relativePath);
    final uri = query.isEmpty
        ? resolved
        : resolved.replace(
            queryParameters: {...resolved.queryParameters, ...query},
          );

    String? token;
    if (authenticated) {
      token = await accessTokenProvider?.call();
      if (token == null || token.isEmpty) {
        throw const ApiException(
          statusCode: HttpStatus.unauthorized,
          message: 'A valid session is required.',
          code: 'session_required',
        );
      }
    }

    final httpRequest = await _client.openUrl(verb, uri).timeout(timeout);
    httpRequest.headers.set(HttpHeaders.acceptHeader, 'application/json');
    if (body != null) {
      httpRequest.headers.contentType = ContentType.json;
    }
    for (final entry in headers.entries) {
      httpRequest.headers.set(entry.key, entry.value);
    }
    if (idempotencyKey != null && idempotencyKey.isNotEmpty) {
      httpRequest.headers.set('Idempotency-Key', idempotencyKey);
    }
    if (token != null) {
      httpRequest.headers.set(HttpHeaders.authorizationHeader, 'Bearer $token');
    }

    if (body != null) httpRequest.write(jsonEncode(body));

    final response = await httpRequest.close().timeout(timeout);
    final responseHeaders = <String, String>{};
    response.headers.forEach((name, values) {
      responseHeaders[name.toLowerCase()] = values.join(', ');
    });
    if (response.contentLength > maxResponseBytes) {
      throw const ApiException(
        statusCode: HttpStatus.badGateway,
        message: 'The API response exceeded the configured size limit.',
        code: 'response_too_large',
      );
    }
    final bytes = await response
        .fold<List<int>>(<int>[], (buffer, chunk) {
          if (buffer.length + chunk.length > maxResponseBytes) {
            throw const ApiException(
              statusCode: HttpStatus.badGateway,
              message: 'The API response exceeded the configured size limit.',
              code: 'response_too_large',
            );
          }
          buffer.addAll(chunk);
          return buffer;
        })
        .timeout(timeout);

    Object? decoded;
    if (bytes.isNotEmpty) {
      try {
        decoded = jsonDecode(utf8.decode(bytes));
      } on FormatException {
        throw ApiException(
          statusCode: response.statusCode,
          message: 'The API returned an invalid JSON response.',
          code: 'invalid_response',
        );
      }
    }

    final hasIfMatch = headers.keys.any(
      (name) => name.toLowerCase() == 'if-match',
    );
    final canRetry =
        retryUnauthorized ??
        (verb == 'GET' ||
            verb == 'PUT' ||
            ((verb == 'PATCH' || verb == 'DELETE') && hasIfMatch) ||
            (verb == 'POST' &&
                idempotencyKey != null &&
                idempotencyKey.isNotEmpty));
    if (response.statusCode == HttpStatus.unauthorized &&
        authenticated &&
        canRetry &&
        refreshSession != null) {
      await refreshSession!();
      return request(
        verb,
        path,
        body: body,
        query: query,
        headers: headers,
        idempotencyKey: idempotencyKey,
        authenticated: true,
        retryUnauthorized: false,
      );
    }

    if (response.statusCode < 200 || response.statusCode >= 300) {
      final payload = decoded is Map<String, dynamic>
          ? decoded
          : const <String, dynamic>{};
      final message = payload['message'] is String
          ? payload['message'] as String
          : payload['error'] is String
          ? payload['error'] as String
          : 'The request could not be completed.';
      final code = payload['code'] is String ? payload['code'] as String : null;
      throw ApiException(
        statusCode: response.statusCode,
        message: message,
        code: code,
      );
    }
    return ApiResponse(
      statusCode: response.statusCode,
      headers: Map.unmodifiable(responseHeaders),
      body: decoded,
    );
  }

  void close({bool force = false}) {
    _client.close(force: force);
  }
}
