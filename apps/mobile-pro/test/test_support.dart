import 'dart:async';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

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

/// Starts a local HTTP server in the widget test's zone.
Future<HttpServer> createTestHttpServer() =>
    HttpServer.bind(InternetAddress.loopbackIPv4, 0);

/// Registers a local HTTP handler in the widget test's zone.
///
/// The test's fake clock and [pumpNetworkAndSettle] drive the asynchronous
/// response work. The caller owns the returned subscription for teardown.
Future<StreamSubscription<HttpRequest>> listenTestHttpServer(
  HttpServer server,
  void Function(HttpRequest) onRequest,
) async => server.listen(onRequest);

/// Closes a local HTTP server and listener.
Future<void> closeTestHttpServer(
  HttpServer server,
  StreamSubscription<HttpRequest> subscription,
) async {
  await subscription.cancel();
  await server.close(force: true);
}

/// Pumps real local HTTP work and a bounded number of widget frames.
///
/// Widget tests run in a fake-async zone; local HttpServer callbacks and
/// HttpClient responses need short real-async turns. Do not wait for all
/// animations to settle because indeterminate loading indicators are expected.
Future<void> pumpNetworkAndSettle(WidgetTester tester) async {
  await tester.pump();
  await tester.runAsync(() async {
    await Future<void>.delayed(const Duration(milliseconds: 250));
  });
  await tester.pump();
  await tester.pumpAndSettle(
    const Duration(milliseconds: 100),
    EnginePhase.sendSemanticsUpdate,
    const Duration(seconds: 3),
  );
}
