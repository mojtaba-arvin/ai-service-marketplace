import 'dart:io';

/// Creates a real IO client for tests that exercise local HttpServer endpoints.
///
/// TestWidgetsFlutterBinding installs a global fake HttpClient that returns
/// HTTP 400. Temporarily clear that override while constructing the client,
/// then restore it; the returned client keeps the real dart:io transport.
HttpClient createTestHttpClient() {
  final previous = HttpOverrides.global;
  HttpOverrides.global = null;
  try {
    return HttpClient();
  } finally {
    HttpOverrides.global = previous;
  }
}
