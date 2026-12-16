import 'dart:convert';

import '../api/marketplace_api.dart';
import '../security/platform_secure_storage.dart';

class SessionTokens {
  const SessionTokens({required this.accessToken, required this.refreshToken});

  final String accessToken;
  final String refreshToken;

  Map<String, dynamic> toJson() => {
    'access_token': accessToken,
    'refresh_token': refreshToken,
  };

  factory SessionTokens.fromJson(Map<String, dynamic> json) {
    final access = json['access_token'];
    final refresh = json['refresh_token'];
    if (access is! String ||
        access.isEmpty ||
        refresh is! String ||
        refresh.isEmpty) {
      throw const FormatException(
        'The authentication response did not contain session tokens.',
      );
    }
    return SessionTokens(accessToken: access, refreshToken: refresh);
  }
}

abstract interface class SessionStore {
  Future<SessionTokens?> read();
  Future<void> write(SessionTokens tokens);
  Future<void> clear();
}

class MemorySessionStore implements SessionStore {
  SessionTokens? _tokens;

  @override
  Future<SessionTokens?> read() async => _tokens;

  @override
  Future<void> write(SessionTokens tokens) async {
    _tokens = tokens;
  }

  @override
  Future<void> clear() async {
    _tokens = null;
  }
}

class SecureSessionStore implements SessionStore {
  SecureSessionStore({required this.storage});

  final PlatformSecureStorage storage;
  static const _storageKey = 'professional-session-v1';

  @override
  Future<SessionTokens?> read() async {
    final encoded = await storage.read(_storageKey);
    if (encoded == null) return null;
    try {
      final decoded = jsonDecode(encoded);
      if (decoded is! Map<String, dynamic>) {
        throw const FormatException('Stored session is invalid.');
      }
      return SessionTokens.fromJson(decoded);
    } catch (_) {
      await clear();
      rethrow;
    }
  }

  @override
  Future<void> write(SessionTokens tokens) async {
    await storage.write(_storageKey, jsonEncode(tokens.toJson()));
  }

  @override
  Future<void> clear() => storage.delete(_storageKey);
}

class AuthRepository {
  AuthRepository({required this.api, required this.sessions}) {
    api.refreshSession = refresh;
  }

  final MarketplaceApi api;
  final SessionStore sessions;

  Future<String> requestOtp(String phone) async {
    final response = await api.post(
      '/v1/auth/otp/request',
      body: {'phone': phone.trim()},
      authenticated: false,
    );
    final payload = _asMap(response);
    final challengeId = payload['challenge_id'];
    if (challengeId is! String || challengeId.isEmpty) {
      throw const FormatException(
        'The API did not return an OTP challenge identifier.',
      );
    }
    return challengeId;
  }

  Future<void> verifyOtp({
    required String challengeId,
    required String code,
  }) async {
    final response = await api.post(
      '/v1/auth/otp/verify',
      body: {'challenge_id': challengeId, 'code': code.trim()},
      authenticated: false,
    );
    await sessions.write(SessionTokens.fromJson(_asMap(response)));
  }

  Future<Map<String, dynamic>> currentIdentity() async {
    try {
      return _asMap(await api.get('/v1/auth/me', authenticated: true));
    } on ApiException catch (error) {
      if (error.isUnauthorized) await sessions.clear();
      rethrow;
    }
  }

  Future<void> refresh() async {
    final current = await sessions.read();
    if (current == null) {
      throw const ApiException(
        statusCode: 401,
        message: 'Your session has expired. Sign in again.',
        code: 'session_required',
      );
    }
    try {
      final response = await api.post(
        '/v1/auth/session/refresh',
        body: {'refresh_token': current.refreshToken},
        authenticated: false,
      );
      await sessions.write(SessionTokens.fromJson(_asMap(response)));
    } on ApiException catch (error) {
      if (error.isUnauthorized || error.isConflict) await sessions.clear();
      rethrow;
    }
  }

  Future<void> signOut() async {
    try {
      if (await sessions.read() != null) {
        await api.post('/v1/auth/session/revoke', authenticated: true);
      }
    } finally {
      await sessions.clear();
    }
  }

  Map<String, dynamic> _asMap(Object? value) {
    if (value is Map<String, dynamic>) return value;
    throw const FormatException(
      'The API returned an unexpected response shape.',
    );
  }
}
