import 'dart:io';

/// Creates a real IO client for tests that exercise local HttpServer endpoints.
///
/// TestWidgetsFlutterBinding installs a fake HttpClient that returns HTTP 400.
/// Use a zone-scoped override while constructing the real client so no
/// process-wide HttpOverrides state is read or changed.
HttpClient createTestHttpClient() {
  return HttpOverrides.runZoned(
    () => HttpClient(),
    createHttpClient: (context) => HttpClient(context: context),
  );
}
