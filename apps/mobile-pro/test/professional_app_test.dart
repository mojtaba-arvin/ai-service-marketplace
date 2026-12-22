// ignore_for_file: deprecated_member_use

import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'test_support.dart';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/app/professional_app.dart';
import 'package:marketplace_pro/src/auth/auth_repository.dart';
import 'package:marketplace_pro/src/catalog/catalog_repository.dart';
import 'package:marketplace_pro/src/professional/professional_repository.dart';
import 'package:marketplace_pro/src/offline/professional_offline_queue.dart';
import 'package:marketplace_pro/src/security/secure_queue_storage.dart';

void main() {
  // Ignore horizontal scrollables introduced by editable fields in the form.
  Finder verticalScrollable() => find
      .byWidgetPredicate(
        (widget) =>
            widget is Scrollable && widget.axisDirection == AxisDirection.down,
      )
      .first;

  testWidgetsWithRealHttp(
    'announces session restoration and supports keyboard navigation',
    (tester) async {
      final semantics = tester.ensureSemantics();
      final api = MarketplaceApi(baseUri: Uri.parse('http://127.0.0.1:8080/'));
      final sessions = _PendingSessionStore();
      addTearDown(() => api.close(force: true));

      await tester.pumpWidget(
        ProfessionalApp(
          api: api,
          auth: AuthRepository(api: api, sessions: sessions),
          offlineQueue: ProfessionalOfflineQueue(
            storage: _MemoryQueueStorage(),
          ),
          catalog: CatalogRepository(api: api),
          professionals: ProfessionalRepository(api: api),
        ),
      );
      await tester.pump();

      expect(
        find.bySemanticsLabel('Restoring professional session'),
        findsOneWidget,
      );
      sessions.release();
      await pumpNetworkAndSettle(tester);

      expect(find.bySemanticsLabel('Phone number'), findsOneWidget);
      expect(
        find.bySemanticsLabel('Request verification code'),
        findsOneWidget,
      );

      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      final firstFocus = FocusManager.instance.primaryFocus;
      expect(firstFocus, isNotNull);
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      final secondFocus = FocusManager.instance.primaryFocus;
      expect(secondFocus, isNotNull);
      expect(identical(firstFocus, secondFocus), isFalse);
      semantics.dispose();
    },
  );

  testWidgetsWithRealHttp(
    'shows OTP sign-in before exposing professional workspace',
    (tester) async {
      final api = MarketplaceApi(baseUri: Uri.parse('http://127.0.0.1:8080/'));
      final sessions = MemorySessionStore();
      await tester.pumpWidget(
        ProfessionalApp(
          api: api,
          auth: AuthRepository(api: api, sessions: sessions),
          offlineQueue: ProfessionalOfflineQueue(
            storage: _MemoryQueueStorage(),
          ),
          catalog: CatalogRepository(api: api),
          professionals: ProfessionalRepository(api: api),
        ),
      );
      await pumpNetworkAndSettle(tester);

      expect(find.text('Professional sign in'), findsOneWidget);
      expect(find.text('Phone number'), findsOneWidget);
      expect(find.text('Request verification code'), findsOneWidget);
      expect(find.text('Accept'), findsNothing);
      api.close(force: true);
    },
  );

  testWidgetsWithRealHttp(
    'requires explicit configured-market enrollment before initial qualification',
    (tester) async {
      final harness = await _qualificationWorkspaceHarness(
        tester,
        memberships: [],
      );
      addTearDown(harness.close);

      await tester.pumpWidget(harness.app);
      await pumpNetworkAndSettle(tester);
      await tester.runAsync(() async {
        final stopwatch = Stopwatch()..start();
        while (stopwatch.elapsed < const Duration(seconds: 5) &&
            !harness.requests.contains('GET /v1/professional/markets')) {
          await Future<void>.delayed(const Duration(milliseconds: 10));
        }
        await Future<void>.delayed(const Duration(milliseconds: 20));
      });
      await tester.pump();

      expect(harness.requests, contains('GET /v1/professional/markets'));
      expect(
        find.text('Service area and initial availability'),
        findsOneWidget,
      );
      expect(find.text('Enroll in DE'), findsOneWidget);
      final enroll = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Enroll in DE'),
      );
      expect(enroll.onPressed, isNotNull);
      final submit = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Submit qualification'),
      );
      expect(submit.onPressed, isNull);
      expect(harness.requests, contains('GET /v1/professional/markets'));
      expect(harness.requests, isNot(contains('GET /v1/markets/DE/geography')));
      expect(
        harness.requests,
        isNot(contains('POST /v1/professional/profile/qualification')),
      );
    },
  );

  testWidgetsWithRealHttp(
    'recognizes an existing active configured-market membership',
    (tester) async {
      final harness = await _qualificationWorkspaceHarness(
        tester,
        memberships: [
          {
            'id': 'membership-1',
            'market_code': 'DE',
            'active': true,
            'market_enabled': true,
            'version': 1,
          },
        ],
      );
      addTearDown(harness.close);

      await tester.pumpWidget(harness.app);
      await pumpNetworkAndSettle(tester);

      expect(find.text('Market enrollment confirmed'), findsOneWidget);
      expect(harness.requests, contains('GET /v1/markets/DE/geography'));
      expect(
        harness.requests,
        isNot(contains('PUT /v1/professional/markets/DE')),
      );
      final submit = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Submit qualification'),
      );
      expect(submit.onPressed, isNull);
    },
  );

  testWidgetsWithRealHttp(
    'updates qualification readiness as the selected geography hierarchy changes',
    (tester) async {
      final harness = await _qualificationWorkspaceHarness(
        tester,
        memberships: [
          {
            'id': 'membership-1',
            'market_code': 'DE',
            'active': true,
            'market_enabled': true,
            'version': 1,
          },
        ],
        geographyByParent: {
          null: [
            {'code': 'DE-BY', 'level': 'region', 'label': 'Bavaria'},
            {'code': 'DE-HE', 'level': 'region', 'label': 'Hesse'},
          ],
          'DE-BY': [
            {
              'code': 'DE-BY-MUC',
              'level': 'city',
              'label': 'Munich',
              'parent_code': 'DE-BY',
            },
          ],
          'DE-BY-MUC': [
            {
              'code': 'DE-BY-MUC-1',
              'level': 'area',
              'label': 'Central Munich',
              'parent_code': 'DE-BY-MUC',
            },
          ],
          'DE-HE': [
            {
              'code': 'DE-HE-FRA',
              'level': 'city',
              'label': 'Frankfurt',
              'parent_code': 'DE-HE',
            },
          ],
          'DE-HE-FRA': [
            {
              'code': 'DE-HE-FRA-1',
              'level': 'area',
              'label': 'Downtown Frankfurt',
              'parent_code': 'DE-HE-FRA',
            },
          ],
        },
      );
      addTearDown(harness.close);

      await tester.pumpWidget(harness.app);
      await pumpNetworkAndSettle(tester);

      Finder geographyField(String label) => find.byWidgetPredicate(
        (widget) =>
            widget is DropdownButtonFormField<String> &&
            widget.decoration.labelText == label,
      );

      // The qualification form is a lazy ListView; reveal each dependent field before tapping it.
      await tester.scrollUntilVisible(
        geographyField('Region'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(geographyField('Region').last);
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Bavaria').last);
      await pumpNetworkAndSettle(tester);

      await tester.scrollUntilVisible(
        geographyField('City'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(geographyField('City').last);
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Munich').last);
      await pumpNetworkAndSettle(tester);

      await tester.scrollUntilVisible(
        geographyField('Area'),
        240,
        scrollable: verticalScrollable(),
      );
      await tester.tap(geographyField('Area').last);
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Central Munich').last);
      await pumpNetworkAndSettle(tester);

      var submit = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Submit qualification'),
      );
      expect(submit.onPressed, isNotNull);

      await tester.tap(geographyField('Region'));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Hesse').last);
      await pumpNetworkAndSettle(tester);
      submit = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Submit qualification'),
      );
      expect(submit.onPressed, isNull);

      await tester.tap(geographyField('City'));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Frankfurt').last);
      await pumpNetworkAndSettle(tester);
      submit = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Submit qualification'),
      );
      expect(submit.onPressed, isNull);

      await tester.tap(geographyField('Area'));
      await pumpNetworkAndSettle(tester);
      await tester.tap(find.text('Downtown Frankfurt').last);
      await pumpNetworkAndSettle(tester);
      submit = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Submit qualification'),
      );
      expect(submit.onPressed, isNotNull);
      expect(
        harness.requests,
        isNot(contains('POST /v1/professional/profile/qualification')),
      );
    },
  );

  testWidgetsWithRealHttp(
    'requires an explicit action to reactivate an inactive configured-market membership',
    (tester) async {
      final harness = await _qualificationWorkspaceHarness(
        tester,
        memberships: [
          {
            'id': 'membership-1',
            'market_code': 'DE',
            'active': false,
            'market_enabled': true,
            'version': 7,
          },
        ],
      );
      addTearDown(harness.close);

      await tester.pumpWidget(harness.app);
      await pumpNetworkAndSettle(tester);

      expect(find.text('Enroll in DE'), findsOneWidget);
      expect(find.text('Market enrollment confirmed'), findsNothing);
      expect(
        harness.requests,
        isNot(contains('PUT /v1/professional/markets/DE')),
      );

      await tester.tap(find.widgetWithText(FilledButton, 'Enroll in DE'));
      await pumpNetworkAndSettle(tester);

      expect(harness.requests, contains('PUT /v1/professional/markets/DE'));
      expect(find.text('Market enrollment confirmed'), findsOneWidget);
    },
  );

  testWidgetsWithRealHttp(
    'disables initial qualification enrollment when the configured market is disabled',
    (tester) async {
      final harness = await _qualificationWorkspaceHarness(
        tester,
        memberships: [
          {
            'id': 'membership-1',
            'market_code': 'DE',
            'active': false,
            'market_enabled': false,
            'version': 1,
          },
        ],
      );
      addTearDown(harness.close);

      await tester.pumpWidget(harness.app);
      await pumpNetworkAndSettle(tester);

      expect(find.text('Market DE is disabled'), findsOneWidget);
      final enroll = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Market DE is disabled'),
      );
      expect(enroll.onPressed, isNull);
      final submit = tester.widget<FilledButton>(
        find.widgetWithText(FilledButton, 'Submit qualification'),
      );
      expect(submit.onPressed, isNull);
      expect(harness.requests, isNot(contains('GET /v1/markets/DE/geography')));
    },
  );
}

class _PendingSessionStore extends MemorySessionStore {
  final Completer<SessionTokens?> _pendingRead = Completer<SessionTokens?>();

  @override
  Future<SessionTokens?> read() => _pendingRead.future;

  void release() => _pendingRead.complete(null);
}

class _MemoryQueueStorage implements SecureQueueStorage {
  final Map<String, String> values = {};
  String? queueEnvelope;

  @override
  Future<String?> read(String key) async => values[key];

  @override
  Future<void> write(String key, String value) async {
    values[key] = value;
  }

  @override
  Future<void> delete(String key) async {
    values.remove(key);
  }

  @override
  Future<String> sealQueue(String plaintext) async =>
      base64Encode(utf8.encode(plaintext));

  @override
  Future<String> openQueue(String envelope) async =>
      utf8.decode(base64Decode(envelope));

  @override
  Future<String?> readQueueEnvelope() async => queueEnvelope;

  @override
  Future<void> writeQueueEnvelope(String envelope) async {
    queueEnvelope = envelope;
  }

  @override
  Future<void> deleteQueueEnvelope() async {
    queueEnvelope = null;
  }
}

class _QualificationWorkspaceHarness {
  _QualificationWorkspaceHarness({
    required this.tester,
    required this.server,
    required this.subscription,
    required this.requests,
    required this.api,
    required this.app,
  });

  final WidgetTester tester;
  final HttpServer server;
  final StreamSubscription<HttpRequest> subscription;
  final List<String> requests;
  final MarketplaceApi api;
  final Widget app;

  Future<void> close() async {
    await closeTestHttpServer(tester, server, subscription);
    api.close(force: true);
  }
}

Future<_QualificationWorkspaceHarness> _qualificationWorkspaceHarness(
  WidgetTester tester, {
  required List<Map<String, dynamic>> memberships,
  Map<String?, List<Map<String, dynamic>>> geographyByParent = const {},
}) async {
  final server = await createTestHttpServer(tester);
  final requests = <String>[];
  // ignore: cancel_subscriptions
  final subscription = await listenTestHttpServer(tester, server, (
    request,
  ) async {
    final path = request.uri.path;
    requests.add('${request.method} $path');
    request.response.headers.contentType = ContentType.json;
    Object? response;

    if (path == '/v1/auth/me') {
      response = {
        'identity_id': 'identity-1',
        'roles': ['professional'],
      };
    } else if (path == '/v1/catalog') {
      response = {
        'market': 'DE',
        'currency': 'EUR',
        'timezone': 'Europe/Berlin',
        'locale': 'de-DE',
        'items': [
          {
            'category_id': 'category-1',
            'category_name': 'Cleaning',
            'category_slug': 'cleaning',
            'menu_id': 'menu-1',
            'service_code': 'cleaning',
            'amount_minor': 5000,
            'currency': 'EUR',
          },
        ],
      };
    } else if (path == '/v1/professional/profile') {
      response = {
        'profile': {
          'id': 'professional-1',
          'display_name': 'Test professional',
          'active': true,
        },
        'qualification_complete': false,
      };
    } else if (path == '/v1/professional/offers') {
      response = {'offers': []};
    } else if (path == '/v1/professional/orders') {
      response = {'orders': []};
    } else if (path == '/v1/professional/markets') {
      response = {'markets': memberships};
    } else if (path == '/v1/markets/DE/geography') {
      final parent = request.uri.queryParameters['parent_code'];
      final nodes = geographyByParent[parent] ?? const <Map<String, dynamic>>[];
      response = {
        'market_code': 'DE',
        'resolved_locale': 'de-DE',
        'catalog_version': 'test-v1',
        'total': nodes.length,
        'nodes': nodes,
        'limit': 100,
        'offset': 0,
        'next_offset': null,
      };
    } else if (request.method == 'PUT' &&
        path == '/v1/professional/markets/DE') {
      response = {
        'market': {
          'id': 'membership-1',
          'market_code': 'DE',
          'active': true,
          'market_enabled': true,
          'version': 2,
        },
      };
    } else {
      request.response.statusCode = HttpStatus.notFound;
      response = {'message': 'Not found', 'code': 'not_found'};
    }

    request.response.write(jsonEncode(response));
    await request.response.close();
  });

  final client = await createWidgetTestHttpClient(tester);
  final api = MarketplaceApi(
    baseUri: Uri.parse('http://127.0.0.1:${server.port}/'),
    client: client,
    accessTokenProvider: () async => 'test-access-token',
  );
  final sessions = MemorySessionStore();
  await sessions.write(
    const SessionTokens(
      accessToken: 'test-access-token',
      refreshToken: 'test-refresh-token',
    ),
  );
  final app = ProfessionalApp(
    api: api,
    auth: AuthRepository(api: api, sessions: sessions),
    offlineQueue: ProfessionalOfflineQueue(storage: _MemoryQueueStorage()),
    catalog: CatalogRepository(api: api),
    professionals: ProfessionalRepository(api: api),
  );

  return _QualificationWorkspaceHarness(
    tester: tester,
    server: server,
    subscription: subscription,
    requests: requests,
    api: api,
    app: app,
  );
}
