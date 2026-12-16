// ignore_for_file: deprecated_member_use

import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/api/marketplace_api.dart';
import 'package:marketplace_customer/src/app/customer_app.dart';
import 'package:marketplace_customer/src/orders/order_repository.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('expired order-history session offers a direct sign-in action', (
    tester,
  ) async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    late StreamSubscription<HttpRequest> subscription;
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
      accessTokenProvider: () async => 'expired-session',
    );
    final orders = OrderRepository(api: api);
    var signInRequested = false;

    subscription = server.listen((request) async {
      request.response
        ..statusCode = HttpStatus.unauthorized
        ..headers.contentType = ContentType.json
        ..write('{"message":"expired"}');
      await request.response.close();
    });

    try {
      await tester.pumpWidget(
        MaterialApp(
          home: OrdersScreen(
            orders: orders,
            onSessionExpired: () => signInRequested = true,
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Your session expired. Sign in again.'), findsOneWidget);
      expect(find.text('Sign in again'), findsOneWidget);
      await tester.tap(find.text('Sign in again'));
      expect(signInRequested, isTrue);
    } finally {
      await subscription.cancel();
      api.close(force: true);
      await server.close(force: true);
    }
  });
}
