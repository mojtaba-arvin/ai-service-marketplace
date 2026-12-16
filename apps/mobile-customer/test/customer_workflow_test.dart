// ignore_for_file: deprecated_member_use

import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_customer/src/api/marketplace_api.dart';
import 'package:marketplace_customer/src/app/customer_app.dart';
import 'package:marketplace_customer/src/auth/auth_repository.dart';
import 'package:marketplace_customer/src/catalog/catalog_repository.dart';
import 'package:marketplace_customer/src/orders/order_repository.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('customer can request and verify an OTP challenge', (
    tester,
  ) async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    late StreamSubscription<HttpRequest> subscription;
    final sessions = MemorySessionStore();
    final otpRequestHandled = Completer<void>();
    final otpVerifyHandled = Completer<void>();
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
    );
    final auth = AuthRepository(api: api, sessions: sessions);
    var signedIn = false;

    subscription = server.listen((request) async {
      final body = await utf8.decoder.bind(request).join();
      final response = request.response..headers.contentType = ContentType.json;
      if (request.uri.path == '/v1/auth/otp/request') {
        final payload = jsonDecode(body) as Map<String, dynamic>;
        if (payload['phone'] != '+96890000000') {
          response.statusCode = HttpStatus.badRequest;
          response.write('{"message":"invalid phone"}');
        } else {
          response.statusCode = HttpStatus.accepted;
          response.write('{"challenge_id":"challenge-1"}');
        }
      } else if (request.uri.path == '/v1/auth/otp/verify') {
        final payload = jsonDecode(body) as Map<String, dynamic>;
        if (payload['challenge_id'] == 'challenge-1' &&
            payload['code'] == '123456') {
          response.statusCode = HttpStatus.ok;
          response.write(
            '{"access_token":"access-test","refresh_token":"refresh-test"}',
          );
        } else {
          response.statusCode = HttpStatus.unprocessableEntity;
          response.write('{"message":"invalid code"}');
        }
      } else {
        response.statusCode = HttpStatus.notFound;
        response.write('{"message":"not found"}');
      }
      await response.close();
      if (request.uri.path == '/v1/auth/otp/request' &&
          !otpRequestHandled.isCompleted) {
        otpRequestHandled.complete();
      }
      if (request.uri.path == '/v1/auth/otp/verify' &&
          !otpVerifyHandled.isCompleted) {
        otpVerifyHandled.complete();
      }
    });

    try {
      await tester.pumpWidget(
        MaterialApp(
          home: OtpSignInScreen(
            auth: auth,
            onSignedIn: () async {
              signedIn = true;
            },
          ),
        ),
      );
      await tester.enterText(find.byType(TextField).first, '+96890000000');
      await tester.tap(find.text('Request code'));
      await tester.runAsync(
        () => otpRequestHandled.future.timeout(const Duration(seconds: 15)),
      );
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));

      expect(find.text('Verify your phone'), findsOneWidget);
      await tester.enterText(find.byType(TextField).first, '123456');
      await tester.tap(find.text('Verify and continue'));
      await tester.runAsync(
        () => otpVerifyHandled.future.timeout(const Duration(seconds: 15)),
      );
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));

      expect(signedIn, isTrue);
      expect((await sessions.read())?.accessToken, 'access-test');
      expect((await sessions.read())?.refreshToken, 'refresh-test');
    } finally {
      await subscription.cancel();
      api.close(force: true);
      await server.close(force: true);
    }
  });

  testWidgets('customer can discover a visible service and schedule an order', (
    tester,
  ) async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    late StreamSubscription<HttpRequest> subscription;
    Map<String, dynamic>? submittedOrder;
    String? submittedIdempotencyKey;
    final catalogHandled = Completer<void>();
    final formHandled = Completer<void>();
    final orderHandled = Completer<void>();
    final timelineHandled = Completer<void>();
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
      accessTokenProvider: () async => 'customer-session',
    );
    final catalog = CatalogRepository(api: api);
    final orders = OrderRepository(api: api);

    subscription = server.listen((request) async {
      final response = request.response..headers.contentType = ContentType.json;
      if (request.method == 'GET' && request.uri.path == '/v1/catalog') {
        response
          ..statusCode = HttpStatus.ok
          ..write('''
            {
              "market":"OM",
              "currency":"OMR",
              "timezone":"Asia/Muscat",
              "locale":"en",
              "items":[{
                "category_id":"category-1",
                "category_name":"Home Cleaning",
                "category_slug":"home-cleaning",
                "menu_id":"menu-1",
                "service_code":"HOME_CLEAN",
                "amount_minor":12500,
                "currency":"OMR"
              }]
            }
          ''');
      } else if (request.method == 'GET' &&
          request.uri.path == '/v1/catalog/service-forms') {
        response
          ..statusCode = HttpStatus.ok
          ..write('''
            {
              "form":{
                "id":"form-1",
                "menu_id":"menu-1",
                "service_code":"HOME_CLEAN",
                "market_code":"OM",
                "locale":"en",
                "version":1,
                "schema":{
                  "type":"object",
                  "properties":{
                    "service_type":{
                      "type":"string",
                      "title":"Service type",
                      "enum":["cleaning","repair"]
                    },
                    "optional_source":{"type":"string","title":"Optional source"},
                    "repair_details":{
                      "type":"string",
                      "title":"Repair details",
                      "visibleWhen":{
                        "version":1,
                        "all":[
                          {"version":1,"field":"service_type","op":"in","value":["repair","maintenance"]},
                          {"not":{"field":"service_type","op":"eq","value":"cleaning"}}
                        ]
                      },
                      "requiredWhen":{
                        "version":1,
                        "any":[
                          {"field":"service_type","op":"eq","value":"repair"},
                          {"field":"service_type","op":"eq","value":"maintenance"}
                        ]
                      }
                    },
                    "cleaning_notes":{
                      "type":"string",
                      "title":"Cleaning notes",
                      "visibleWhen":{"version":1,"field":"service_type","op":"not_in","value":["repair","maintenance"]},
                      "requiredWhen":{"version":1,"field":"service_type","op":"ne","value":"repair"}
                    },
                    "fallback_note":{
                      "type":"string",
                      "title":"Fallback note",
                      "visibleWhen":{"version":1,"not":{"field":"optional_source","op":"eq","value":"present"}}
                    },
                    "details":{
                      "type":"object",
                      "title":"Service details",
                      "properties":{
                        "instructions":{"type":"string","title":"Instructions"},
                        "repair_instructions":{
                          "type":"string",
                          "title":"Repair instructions",
                          "visibleWhen":{"version":1,"field":"service_type","op":"eq","value":"repair"},
                          "requiredWhen":{"version":1,"field":"service_type","op":"eq","value":"repair"}
                        }
                      },
                      "required":["instructions"]
                    },
                    "rooms":{
                      "type":"array",
                      "title":"Rooms",
                      "items":{"type":"string","minLength":1},
                      "minItems":1,
                      "maxItems":5
                    }
                  },
                  "required":["service_type","details","rooms"]
                }
              }
            }
          ''');
      } else if (request.method == 'POST' && request.uri.path == '/v1/orders') {
        final body = await utf8.decoder.bind(request).join();
        submittedOrder = jsonDecode(body) as Map<String, dynamic>;
        submittedIdempotencyKey = request.headers.value('Idempotency-Key');
        response
          ..statusCode = HttpStatus.created
          ..write('''
            {
              "order":{
                "id":"order-1",
                "status":"scheduled",
                "amount_minor":12500,
                "currency":"OMR",
                "scheduled_at":"2026-12-20T10:00:00Z"
              }
            }
          ''');
      } else if (request.method == 'GET' &&
          request.uri.path == '/v1/orders/order-1') {
        response
          ..statusCode = HttpStatus.ok
          ..write('''
            {
              "order":{
                "id":"order-1",
                "status":"scheduled",
                "amount_minor":12500,
                "currency":"OMR",
                "price_version_id":"price-v1",
                "country_code":"OM",
                "region_code":"region-1",
                "city_code":"city-1",
                "area_code":"area-1",
                "scheduled_at":"2026-12-20T10:00:00Z"
              },
              "events":[{
                "type":"order.created",
                "created_at":"2026-12-16T00:00:00Z",
                "payload":{"service_form_version_id":"form-v1"}
              }]
            }
          ''');
      } else {
        response
          ..statusCode = HttpStatus.notFound
          ..write('{"message":"not found"}');
      }
      await response.close();
      if (request.method == 'GET' &&
          request.uri.path == '/v1/catalog' &&
          !catalogHandled.isCompleted) {
        catalogHandled.complete();
      }
      if (request.method == 'GET' &&
          request.uri.path == '/v1/catalog/service-forms' &&
          !formHandled.isCompleted) {
        formHandled.complete();
      }
      if (request.method == 'POST' &&
          request.uri.path == '/v1/orders' &&
          !orderHandled.isCompleted) {
        orderHandled.complete();
      }
      if (request.method == 'GET' &&
          request.uri.path == '/v1/orders/order-1' &&
          !timelineHandled.isCompleted) {
        timelineHandled.complete();
      }
    });

    try {
      await tester.pumpWidget(
        MaterialApp(
          home: ServicesScreen(
            catalog: catalog,
            orders: orders,
            onSessionExpired: () {},
          ),
        ),
      );
      await tester.runAsync(
        () => catalogHandled.future.timeout(const Duration(seconds: 15)),
      );
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));
      expect(find.text('Home Cleaning'), findsOneWidget);
      expect(find.text('OMR 125.00'), findsOneWidget);

      await tester.tap(find.text('Home Cleaning'));
      await tester.runAsync(
        () => formHandled.future.timeout(const Duration(seconds: 15)),
      );
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));
      expect(find.text('Schedule service'), findsOneWidget);

      final serviceTypeField = find.byWidgetPredicate(
        (widget) =>
            widget is DropdownButtonFormField<Object?> &&
            widget.decoration.labelText == 'Service type',
      );
      await tester.tap(serviceTypeField);
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));
      await tester.tap(find.text('repair').last);
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));
      expect(find.widgetWithText(TextField, 'Repair details'), findsOneWidget);
      expect(
        find.widgetWithText(TextField, 'Repair instructions'),
        findsOneWidget,
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Repair details'),
        'Leaking kitchen tap',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Repair instructions'),
        'Check seals',
      );
      expect(find.text('Fallback note'), findsOneWidget);
      await tester.tap(serviceTypeField);
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));
      await tester.tap(find.text('cleaning').last);
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));
      expect(find.widgetWithText(TextField, 'Repair details'), findsNothing);
      expect(
        find.widgetWithText(TextField, 'Repair instructions'),
        findsNothing,
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Cleaning notes'),
        'Standard clean',
      );

      await tester.enterText(
        find.widgetWithText(TextField, 'Instructions'),
        'Keep pets safe',
      );
      await tester.tap(find.text('Add item'));
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));
      await tester.enterText(
        find.widgetWithText(TextField, 'Item 1'),
        'Living room',
      );

      await tester.enterText(
        find.widgetWithText(TextField, 'Region'),
        'region-1',
      );
      await tester.enterText(find.widgetWithText(TextField, 'City'), 'city-1');
      await tester.enterText(find.widgetWithText(TextField, 'Area'), 'area-1');
      await tester.tap(find.text('Create scheduled order'));
      await tester.runAsync(
        () => orderHandled.future.timeout(const Duration(seconds: 15)),
      );
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));
      await tester.runAsync(
        () => timelineHandled.future.timeout(const Duration(seconds: 15)),
      );
      await tester.pumpAndSettle(timeout: const Duration(seconds: 3));

      expect(find.text('Order details'), findsOneWidget);
      expect(find.text('Order order-1'), findsOneWidget);
      expect(find.text('Price version: price-v1'), findsOneWidget);
      expect(find.text('Form version: form-v1'), findsOneWidget);
      expect(
        find.text('Service area: OM · region-1 · city-1 · area-1'),
        findsOneWidget,
      );
      expect(submittedOrder?['menu_id'], 'menu-1');
      expect(submittedOrder?['country_code'], 'OM');
      expect(submittedOrder?['region_code'], 'region-1');
      expect(submittedOrder?['city_code'], 'city-1');
      expect(submittedOrder?['area_code'], 'area-1');
      expect(submittedOrder?['scheduled_at'], isA<String>());
      final answers = submittedOrder?['answers'] as Map<String, dynamic>;
      expect(answers['service_type'], 'cleaning');
      expect(answers['cleaning_notes'], 'Standard clean');
      expect(answers.containsKey('repair_details'), isFalse);
      expect(answers.containsKey('fallback_note'), isFalse);
      final details = answers['details'] as Map<String, dynamic>;
      expect(details['instructions'], 'Keep pets safe');
      expect(details.containsKey('repair_instructions'), isFalse);
      expect(answers['rooms'], ['Living room']);
      expect(submittedIdempotencyKey, startsWith('customer-order-'));
    } finally {
      await subscription.cancel();
      api.close(force: true);
      await server.close(force: true);
    }
  });
}
