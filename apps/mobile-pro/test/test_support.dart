import 'dart:io';

/// Creates a real IO client for tests that exercise local HttpServer endpoints.
///
/// TestWidgetsFlutterBinding installs a fake HttpClient that returns HTTP 400.
/// Use a zone-scoped override whose default implementation constructs the real
/// HttpClient; no process-wide HttpOverrides state is read or changed.
class _RealHttpOverrides extends HttpOverrides {
  @override
  HttpClient createHttpClient(SecurityContext? context) {
    return super.createHttpClient(context);
  }
}

HttpClient createTestHttpClient() {
  return HttpOverrides.runWithHttpOverrides(
    () => HttpClient(),
    _RealHttpOverrides(),
  );
}
