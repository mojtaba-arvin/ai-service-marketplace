import 'dart:async';
import 'dart:convert';
import 'dart:io';

typedef AccessTokenProvider = Future<String?> Function();
typedef SessionRefreshHandler = Future<void> Function();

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
  bool get isConflict => statusCode == HttpStatus.conflict;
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
  }) {
    return _send('GET', path, query: query, authenticated: authenticated);
  }

  Future<Object?> post(
    String path, {
    Object? body,
    Map<String, String> query = const {},
    String? idempotencyKey,
    bool authenticated = true,
  }) {
    return _send(
      'POST',
      path,
      body: body,
      query: query,
      idempotencyKey: idempotencyKey,
      authenticated: authenticated,
    );
  }

  Future<Object?> put(
    String path, {
    Object? body,
    Map<String, String> query = const {},
    String? idempotencyKey,
    bool authenticated = true,
  }) {
    return _send(
      'PUT',
      path,
      body: body,
      query: query,
      idempotencyKey: idempotencyKey,
      authenticated: authenticated,
    );
  }

  Future<Object?> delete(
    String path, {
    Map<String, String> query = const {},
    String? idempotencyKey,
    bool authenticated = true,
  }) {
    return _send(
      'DELETE',
      path,
      query: query,
      idempotencyKey: idempotencyKey,
      authenticated: authenticated,
    );
  }

  Future<Object?> _send(
    String method,
    String path, {
    Object? body,
    Map<String, String> query = const {},
    String? idempotencyKey,
    bool authenticated = false,
    bool retryUnauthorized = true,
  }) async {
    final relativePath = path.startsWith('/') ? path.substring(1) : path;
    final resolved = baseUri.resolve(relativePath);
    final uri = query.isEmpty
        ? resolved
        : resolved.replace(
            queryParameters: {...resolved.queryParameters, ...query},
          );

    final request = await _client.openUrl(method, uri).timeout(timeout);
    request.headers.set(HttpHeaders.acceptHeader, 'application/json');
    if (body != null) {
      request.headers.contentType = ContentType.json;
    }
    if (idempotencyKey != null && idempotencyKey.isNotEmpty) {
      request.headers.set('Idempotency-Key', idempotencyKey);
    }
    if (authenticated) {
      final token = await accessTokenProvider?.call();
      if (token == null || token.isEmpty) {
        throw const ApiException(
          statusCode: HttpStatus.unauthorized,
          message: 'A valid session is required.',
          code: 'session_required',
        );
      }
      request.headers.set(HttpHeaders.authorizationHeader, 'Bearer $token');
    }

    if (body != null) request.write(jsonEncode(body));

    final response = await request.close().timeout(timeout);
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
            throw const FormatException(
              'API response exceeded the configured size limit',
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

    if (response.statusCode == HttpStatus.unauthorized &&
        authenticated &&
        retryUnauthorized &&
        refreshSession != null) {
      await refreshSession!();
      return _send(
        method,
        path,
        body: body,
        query: query,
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
    return decoded;
  }

  void close({bool force = false}) {
    _client.close(force: force);
  }
}
