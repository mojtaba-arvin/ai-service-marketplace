import 'dart:io';

/// Creates a real IO client for tests that exercise local HttpServer endpoints.
///
/// TestWidgetsFlutterBinding installs a fake HttpClient in its zone. Creating
/// the client in a fresh HttpOverrides zone keeps these loopback integration
/// tests on the real dart:io transport.
HttpClient createTestHttpClient() => HttpOverrides.runZoned(() => HttpClient());
