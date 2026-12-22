import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'test_support.dart';

import 'package:flutter_test/flutter_test.dart';
import 'package:marketplace_pro/src/api/marketplace_api.dart';
import 'package:marketplace_pro/src/offline/professional_offline_queue.dart';
import 'package:marketplace_pro/src/security/secure_queue_storage.dart';

void main() {
  test('stores only closed commands in the encrypted POQ envelope', () async {
    final storage = _MemoryQueueStorage();
    final queue = await _queue(storage);

    final command = await queue.enqueueNote(
      orderId: 'order-1',
      assignmentId: 'assignment-1',
      offerId: 'offer-1',
      note: 'Work started.',
    );

    expect(command.sequence, 1);
    expect(command.dependsOn, isNull);
    expect(
      base64Url.decode(base64Url.normalize(command.idempotencyKey)),
      hasLength(32),
    );
    expect(storage.queueEnvelope, isNotNull);
    final encoded = await storage.openQueue(storage.queueEnvelope!);
    final commands = jsonDecode(encoded) as List<dynamic>;
    expect(commands, hasLength(1));
    expect(
      (commands.single as Map<String, dynamic>).keys,
      containsAll([
        'idempotency_key',
        'order_id',
        'assignment_id',
        'offer_id',
        'kind',
        'created_at',
        'sequence',
        'note',
      ]),
    );
    expect(
      (commands.single as Map<String, dynamic>).keys,
      isNot(contains('state')),
    );
    expect(
      (commands.single as Map<String, dynamic>).keys,
      isNot(contains('access_token')),
    );
  });

  test(
    'does not expose or replay a non-empty queue under another identity',
    () async {
      final queue = await _queue(_MemoryQueueStorage());
      await queue.enqueueNote(
        orderId: 'order-1',
        assignmentId: 'assignment-1',
        offerId: 'offer-1',
        note: 'Work started.',
      );

      expect(await queue.bindIdentity('identity-2'), isFalse);
      await expectLater(queue.snapshot(), throwsStateError);
    },
  );

  test('maintains per-order sequence and dependency chain', () async {
    final queue = await _queue(_MemoryQueueStorage());
    final first = await queue.enqueueNote(
      orderId: 'order-1',
      assignmentId: 'assignment-1',
      offerId: 'offer-1',
      note: 'Arrived at the site.',
    );
    final second = await queue.enqueueChecklist(
      orderId: 'order-1',
      assignmentId: 'assignment-1',
      offerId: 'offer-1',
      checklistItem: 'Work area inspected',
      checked: true,
    );

    expect(first.sequence, 1);
    expect(second.sequence, 2);
    expect(second.dependsOn, first.idempotencyKey);
  });

  test(
    'rejects contact details, credentials and financial content in notes',
    () async {
      final queue = await _queue(_MemoryQueueStorage());
      expect(
        () => queue.enqueueNote(
          orderId: 'order-1',
          assignmentId: 'assignment-1',
          offerId: 'offer-1',
          note: 'Call me at +1 555 123 4567.',
        ),
        throwsArgumentError,
      );
      expect(
        () => queue.enqueueNote(
          orderId: 'order-1',
          assignmentId: 'assignment-1',
          offerId: 'offer-1',
          note: 'The access token is abc123.',
        ),
        throwsArgumentError,
      );
      expect(
        () => queue.enqueueNote(
          orderId: 'order-1',
          assignmentId: 'assignment-1',
          offerId: 'offer-1',
          note: 'Payment is due.',
        ),
        throwsArgumentError,
      );
    },
  );

  test('applies partial sync results and preserves conflicts', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final storage = _MemoryQueueStorage();
    final queue = await _queue(storage);
    final first = await queue.enqueueNote(
      orderId: 'order-1',
      assignmentId: 'assignment-1',
      offerId: 'offer-1',
      note: 'Arrived at the site.',
    );
    final second = await queue.enqueueStartIntent(
      orderId: 'order-1',
      assignmentId: 'assignment-1',
      offerId: 'offer-1',
    );
    Map<String, dynamic>? received;
    String? authorization;

    Future<void> respond(HttpRequest request) async {
      authorization = request.headers.value(HttpHeaders.authorizationHeader);
      received = jsonDecode(
        await utf8.decoder.bind(request).join(),
      ) as Map<String, dynamic>;
      request.response
        ..statusCode = HttpStatus.ok
        ..headers.contentType = ContentType.json
        ..write(
          jsonEncode({
            'results': [
              {'idempotency_key': first.idempotencyKey, 'state': 'synced'},
              {
                'idempotency_key': second.idempotencyKey,
                'state': 'conflict',
                'code': 'stale_order',
              },
            ],
          }),
        );
      await request.response.close();
    }

    final subscription = server.listen(
      (request) => unawaited(respond(request)),
    );
    final api = MarketplaceApi(
      baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
      client: createTestHttpClient(),
      accessTokenProvider: () async => 'session-token',
    );
    try {
      final summary = await queue.sync(api);
      final snapshot = await queue.snapshot();

      expect(authorization, 'Bearer session-token');
      expect((received!['commands'] as List<dynamic>), hasLength(2));
      expect(
        (received!['commands'] as List<dynamic>)[1]['depends_on'],
        first.idempotencyKey,
      );
      expect(summary.synced, 1);
      expect(summary.conflicts, 1);
      expect(snapshot.commands, hasLength(1));
      expect(snapshot.commands.single.idempotencyKey, second.idempotencyKey);
      expect(snapshot.states[second.idempotencyKey], 'conflict');
      expect(snapshot.codes[second.idempotencyKey], 'stale_order');
      expect(snapshot.history.single.state, 'synced');
      await queue.discardResolved(second.idempotencyKey);
      final followUp = await queue.enqueueNote(
        orderId: 'order-1',
        assignmentId: 'assignment-1',
        offerId: 'offer-1',
        note: 'Follow-up visit scheduled.',
      );
      expect(followUp.sequence, 2);
      expect(followUp.dependsOn, first.idempotencyKey);
    } finally {
      api.close(force: true);
      await subscription.cancel();
      await server.close(force: true);
    }
  });

  test(
    'keeps commands pending when the sync endpoint is unavailable',
    () async {
      final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
      final subscription = server.listen((request) async {
        request.response
          ..statusCode = HttpStatus.serviceUnavailable
          ..headers.contentType = ContentType.json
          ..write('{"message":"offline sync is not configured"}');
        await request.response.close();
      });
      final api = MarketplaceApi(
        baseUri: Uri.parse('http://127.0.0.1:' + server.port.toString() + '/'),
        client: createTestHttpClient(),
      );
      final queue = await _queue(_MemoryQueueStorage());
      await queue.enqueueStartIntent(
        orderId: 'order-1',
        assignmentId: 'assignment-1',
        offerId: 'offer-1',
      );

      try {
        await expectLater(queue.sync(api), throwsA(isA<ApiException>()));
        final snapshot = await queue.snapshot();
        expect(snapshot.pendingCount, 1);
        expect(snapshot.commands, hasLength(1));
      } finally {
        api.close(force: true);
        await subscription.cancel();
        await server.close(force: true);
      }
    },
  );
}

Future<ProfessionalOfflineQueue> _queue(SecureQueueStorage storage) async {
  final queue = ProfessionalOfflineQueue(
    storage: storage,
    random: Random(42),
    clock: () => DateTime.utc(2026, 12, 16, 8),
  );
  await queue.bindIdentity('identity-1');
  return queue;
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
  Future<String> sealQueue(String plaintext) async {
    return 'test-poq:' + base64Encode(utf8.encode(plaintext));
  }

  @override
  Future<String> openQueue(String envelope) async {
    const prefix = 'test-poq:';
    if (!envelope.startsWith(prefix)) {
      throw const FormatException('invalid test envelope');
    }
    return utf8.decode(base64Decode(envelope.substring(prefix.length)));
  }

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
