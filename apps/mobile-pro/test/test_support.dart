import 'dart:async';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

/// Runs a widget test with a zone-scoped real IO override.
///
/// TestWidgetsFlutterBinding installs a fake HttpClient. Keep the override
/// active for the whole test body so requests created by app code use real IO
/// without mutating process-wide HttpOverrides state.
void testWidgetsWithRealHttp(
  String description,
  Future<void> Function(WidgetTester tester) body,
) {
  testWidgets(description, (tester) async {
    await HttpOverrides.runWithHttpOverrides(
      () => body(tester),
      _RealHttpOverrides(),
    );
  });
}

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

/// Creates a real IO client from the widget test's real-async zone.
Future<HttpClient> createWidgetTestHttpClient(WidgetTester tester) async =>
    (await tester.runAsync(() async => createTestHttpClient()))!;

/// Starts a local HTTP server outside the widget test's fake-async zone.
Future<HttpServer> createTestHttpServer(WidgetTester tester) async =>
    (await tester.runAsync(
      () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
    ))!;

/// Registers a local HTTP handler outside the widget test's fake-async zone.
///
/// The caller owns the returned subscription for teardown.
Future<StreamSubscription<HttpRequest>> listenTestHttpServer(
  WidgetTester tester,
  HttpServer server,
  void Function(HttpRequest) onRequest,
) async => (await tester.runAsync(() async => server.listen(onRequest)))!;

/// Closes a local HTTP server and listener in the real-async zone.
Future<void> closeTestHttpServer(
  WidgetTester tester,
  HttpServer server,
  StreamSubscription<HttpRequest> subscription,
) async {
  await tester.runAsync(() async {
    await subscription.cancel();
    await server.close(force: true);
  });
}

/// Pumps real local HTTP work and a bounded number of widget frames.
///
/// Widget tests run in a fake-async zone; local HttpServer callbacks and
/// HttpClient responses need short real-async turns. Do not wait for all
/// animations to settle because indeterminate loading indicators are expected.
Future<void> pumpNetworkAndSettle(WidgetTester tester) async {
  // Advance transitions while avoiding an unbounded wait for loading spinners.
  for (var attempt = 0; attempt < 8; attempt++) {
    await tester.pump(const Duration(milliseconds: 100));
    await tester.runAsync(() async {
      await Future<void>.delayed(const Duration(milliseconds: 50));
    });
    await tester.pump(const Duration(milliseconds: 100));
  }
}
