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

/// Starts a local HTTP server outside the widget test's fake-async zone.
Future<HttpServer> createTestHttpServer(WidgetTester tester) async {
  final server = await tester.runAsync(
    () => HttpServer.bind(InternetAddress.loopbackIPv4, 0),
  );
  return server!;
}

/// Registers a local HTTP handler in the real-async zone.
///
/// The caller owns the returned subscription and must pass it to
/// [closeTestHttpServer] during test teardown.
Future<StreamSubscription<HttpRequest>> listenTestHttpServer(
  WidgetTester tester,
  HttpServer server,
  FutureOr<void> Function(HttpRequest) onRequest,
) async {
  // Keep the socket callback and its asynchronous response work in the real
  // async zone; a callback that only starts in the test zone can leave the
  // HttpClient request pending while the fake clock advances.
  // Ownership is intentionally transferred to the caller for test teardown.
  // ignore: cancel_subscriptions
  final subscription = await tester.runAsync(
    () async => server.listen((request) {
      unawaited(tester.runAsync(() async => onRequest(request)));
    }),
  );
  return subscription!;
}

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

/// Creates the real IO client in the real-async zone.
Future<HttpClient> createTestHttpClientAsync(WidgetTester tester) async {
  final client = await tester.runAsync(() async => createTestHttpClient());
  return client!;
}

/// Pumps real local HTTP work before settling widget frames.
///
/// Widget tests run in a fake-async zone; local HttpServer callbacks and
/// HttpClient responses need a short real-async turn to complete. The bounded
/// settle timeout prevents an unhandled loading animation from stalling CI.
Future<void> pumpNetworkAndSettle(WidgetTester tester) async {
  // Start widget lifecycle microtasks and HTTP requests in the test zone before
  // yielding to real async time for local HttpServer callbacks to respond.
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
