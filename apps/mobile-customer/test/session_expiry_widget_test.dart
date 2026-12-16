// ignore_for_file: deprecated_member_use

import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/api/marketplace_api.dart';
import 'package:marketplace_customer/src/app/customer_app.dart';
import 'package:marketplace_customer/src/orders/order_repository.dart';

class _ExpiredOrdersRepository extends OrderRepository {
  _ExpiredOrdersRepository({required super.api});

  @override
  Future<OrderHistoryPage> history() async {
    throw const ApiException(
      statusCode: 401,
      message: 'Your session expired. Sign in again.',
      code: 'session_required',
    );
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets(
    'expired order-history session offers an accessible sign-in action',
    (tester) async {
      final semantics = tester.ensureSemantics();
      final api = MarketplaceApi(baseUri: Uri.parse('http://127.0.0.1:8080/'));
      addTearDown(() => api.close(force: true));
      final orders = _ExpiredOrdersRepository(api: api);
      var signInRequested = false;

      await tester.pumpWidget(
        MaterialApp(
          home: OrdersScreen(
            orders: orders,
            onSessionExpired: () => signInRequested = true,
          ),
        ),
      );
      await tester.pumpAndSettle(
        const Duration(milliseconds: 100),
        EnginePhase.sendSemanticsUpdate,
        const Duration(seconds: 3),
      );

      final error = find.text('Your session expired. Sign in again.');
      expect(error, findsOneWidget);
      expect(
        tester.getSemantics(error).hasFlag(SemanticsFlag.isLiveRegion),
        isTrue,
      );
      expect(find.text('Sign in again'), findsOneWidget);
      await tester.tap(find.text('Sign in again'));
      expect(signInRequested, isTrue);
      semantics.dispose();
    },
  );
}
