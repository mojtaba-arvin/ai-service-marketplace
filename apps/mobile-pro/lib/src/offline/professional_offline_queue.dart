import 'dart:async';
import 'dart:convert';
import 'dart:math';

import '../api/marketplace_api.dart';
import '../professional/professional_repository.dart';
import '../security/secure_queue_storage.dart';

enum ProfessionalOfflineCommandKind { checklist, note, statusIntent }

class ProfessionalOfflineCommand {
  const ProfessionalOfflineCommand({
    required this.idempotencyKey,
    required this.orderId,
    required this.assignmentId,
    required this.offerId,
    required this.kind,
    required this.createdAt,
    required this.sequence,
    this.dependsOn,
    this.checklistItem,
    this.checked,
    this.note,
    this.targetStatus,
  });

  final String idempotencyKey;
  final String orderId;
  final String assignmentId;
  final String offerId;
  final ProfessionalOfflineCommandKind kind;
  final DateTime createdAt;
  final int sequence;
  final String? dependsOn;
  final String? checklistItem;
  final bool? checked;
  final String? note;
  final String? targetStatus;

  Map<String, dynamic> toApiJson() {
    final json = <String, dynamic>{
      'idempotency_key': idempotencyKey,
      'order_id': orderId,
      'assignment_id': assignmentId,
      'offer_id': offerId,
      'kind': _kindValue(kind),
      'created_at': createdAt.toUtc().toIso8601String(),
      'sequence': sequence,
    };
    if (dependsOn != null) json['depends_on'] = dependsOn;
    if (checklistItem != null) json['checklist_item'] = checklistItem;
    if (checked != null) json['checked'] = checked;
    if (note != null) json['note'] = note;
    if (targetStatus != null) json['target_status'] = targetStatus;
    return json;
  }

  factory ProfessionalOfflineCommand.fromJson(Map<String, dynamic> json) {
    const allowedKeys = {
      'idempotency_key',
      'order_id',
      'assignment_id',
      'offer_id',
      'kind',
      'created_at',
      'sequence',
      'depends_on',
      'checklist_item',
      'checked',
      'note',
      'target_status',
    };
    if (json.keys.any((key) => !allowedKeys.contains(key))) {
      throw const FormatException('The stored offline command contains unsupported fields.');
    }
    final kind = _parseKind(_requiredString(json, 'kind'));
    final createdAt = DateTime.tryParse(_requiredString(json, 'created_at'));
    final sequence = json['sequence'];
    final idempotencyKey = _requiredString(json, 'idempotency_key');
    final orderId = _requiredString(json, 'order_id');
    final assignmentId = _requiredString(json, 'assignment_id');
    final offerId = _requiredString(json, 'offer_id');
    final dependsOn = json['depends_on'] is String ? json['depends_on'] as String : null;
    final checklistItem = json['checklist_item'] is String ? json['checklist_item'] as String : null;
    final checked = json['checked'] is bool ? json['checked'] as bool : null;
    final note = json['note'] is String ? json['note'] as String : null;
    final targetStatus = json['target_status'] is String ? json['target_status'] as String : null;
    if ((json.containsKey('depends_on') && json['depends_on'] is! String) ||
        (json.containsKey('checklist_item') && json['checklist_item'] is! String) ||
        (json.containsKey('checked') && json['checked'] is! bool) ||
        (json.containsKey('note') && json['note'] is! String) ||
        (json.containsKey('target_status') && json['target_status'] is! String)) {
      throw const FormatException('The stored offline command has invalid optional fields.');
    }
    if (createdAt == null ||
        sequence is! int ||
        sequence < 1 ||
        !_validIdempotencyKey(idempotencyKey) ||
        (dependsOn != null && !_validIdempotencyKey(dependsOn)) ||
        orderId != orderId.trim() ||
        assignmentId != assignmentId.trim() ||
        offerId != offerId.trim() ||
        utf8.encode(orderId).length > 200 ||
        utf8.encode(assignmentId).length > 200 ||
        utf8.encode(offerId).length > 200) {
      throw const FormatException('The stored offline command metadata is invalid.');
    }
    switch (kind) {
      case ProfessionalOfflineCommandKind.checklist:
        if (checklistItem == null ||
            checklistItem.trim().isEmpty ||
            utf8.encode(checklistItem).length > ProfessionalOfflineQueue.maxChecklistItemBytes ||
            checked == null ||
            note != null ||
            targetStatus != null) {
          throw const FormatException('The stored checklist command is invalid.');
        }
        break;
      case ProfessionalOfflineCommandKind.note:
        if (note == null ||
            note.trim().isEmpty ||
            utf8.encode(note).length > ProfessionalOfflineQueue.maxNoteBytes ||
            checklistItem != null ||
            checked != null ||
            targetStatus != null) {
          throw const FormatException('The stored note command is invalid.');
        }
        break;
      case ProfessionalOfflineCommandKind.statusIntent:
        if (targetStatus != 'in_progress' ||
            checklistItem != null ||
            checked != null ||
            note != null) {
          throw const FormatException('The stored status intent is invalid.');
        }
        break;
    }
    return ProfessionalOfflineCommand(
      idempotencyKey: idempotencyKey,
      orderId: orderId,
      assignmentId: assignmentId,
      offerId: offerId,
      kind: kind,
      createdAt: createdAt,
      sequence: sequence,
      dependsOn: dependsOn,
      checklistItem: checklistItem,
      checked: checked,
      note: note,
      targetStatus: targetStatus,
    );
  }
}

class OfflineQueueHistoryRecord {
  const OfflineQueueHistoryRecord({
    required this.idempotencyKey,
    required this.orderId,
    required this.kind,
    required this.sequence,
    required this.state,
    required this.createdAt,
    this.code,
  });

  final String idempotencyKey;
  final String orderId;
  final String kind;
  final int sequence;
  final String state;
  final DateTime createdAt;
  final String? code;

  Map<String, dynamic> toJson() => {
        'idempotency_key': idempotencyKey,
        'order_id': orderId,
        'kind': kind,
        'sequence': sequence,
        'state': state,
        'created_at': createdAt.toUtc().toIso8601String(),
        if (code != null) 'code': code,
      };

  factory OfflineQueueHistoryRecord.fromJson(Map<String, dynamic> json) {
    final date = DateTime.tryParse(_requiredString(json, 'created_at'));
    final sequence = json['sequence'];
    if (date == null || sequence is! int) {
      throw const FormatException('The offline queue history is invalid.');
    }
    return OfflineQueueHistoryRecord(
      idempotencyKey: _requiredString(json, 'idempotency_key'),
      orderId: _requiredString(json, 'order_id'),
      kind: _requiredString(json, 'kind'),
      sequence: sequence,
      state: _requiredString(json, 'state'),
      createdAt: date,
      code: json['code'] is String ? json['code'] as String : null,
    );
  }
}

class OfflineQueueSnapshot {
  const OfflineQueueSnapshot({
    required this.commands,
    required this.states,
    required this.codes,
    required this.history,
    required this.assignmentContexts,
  });

  const OfflineQueueSnapshot.empty()
      : commands = const [],
        states = const {},
        codes = const {},
        history = const [],
        assignmentContexts = const {};

  final List<ProfessionalOfflineCommand> commands;
  final Map<String, String> states;
  final Map<String, String> codes;
  final List<OfflineQueueHistoryRecord> history;
  final Map<String, ProfessionalAssignmentContext> assignmentContexts;

  int get pendingCount => commands.where((item) => states[item.idempotencyKey] == 'pending').length;
  int get conflictCount => commands.where((item) => states[item.idempotencyKey] == 'conflict').length;
  int get rejectedCount => commands.where((item) => states[item.idempotencyKey] == 'rejected').length;
  int get syncedCount => history.where((item) => item.state == 'synced').length;

  ProfessionalAssignmentContext? contextForOrder(String orderId) => assignmentContexts[orderId];
}

class OfflineSyncSummary {
  const OfflineSyncSummary({
    required this.pending,
    required this.synced,
    required this.conflicts,
    required this.rejected,
  });

  final int pending;
  final int synced;
  final int conflicts;
  final int rejected;
}

class ProfessionalOfflineQueue {
  ProfessionalOfflineQueue({
    required SecureQueueStorage storage,
    Random? random,
    DateTime Function()? clock,
  })  : _storage = storage,
        _random = random ?? Random.secure(),
        _clock = clock ?? DateTime.now;

  static const int maxQueueCommands = 100;
  static const int maxBatchCommands = 50;
  static const int maxQueueBytes = 256 * 1024;
  static const int maxCommandBytes = 8 * 1024;
  static const int maxNoteBytes = 2 * 1024;
  static const int maxChecklistItemBytes = 80;
  static const String _metadataStorageKey = 'professional-offline-queue-metadata-v1';

  final SecureQueueStorage _storage;
  final Random _random;
  final DateTime Function() _clock;
  Future<void> _operationTail = Future<void>.value();
  String? _boundIdentityId;

  Future<T> _serialize<T>(Future<T> Function() operation) {
    final previous = _operationTail;
    final release = Completer<void>();
    _operationTail = release.future;
    return () async {
      await previous;
      try {
        return await operation();
      } finally {
        release.complete();
      }
    }();
  }

  Future<bool> bindIdentity(String identityId) {
    return _serialize(() async {
      _boundIdentityId = null;
      _validateRequired(identityId, 'identityId');
      final state = await _readState();
      if (state.ownerIdentityId == identityId) {
        _boundIdentityId = identityId;
        return true;
      }
      if (state.commands.isNotEmpty) {
        _boundIdentityId = null;
        return false;
      }
      state.ownerIdentityId = identityId;
      _boundIdentityId = identityId;
      state.assignmentContexts.clear();
      state.lastSequenceByOrder.clear();
      state.lastKeyByOrder.clear();
      state.states.clear();
      state.codes.clear();
      state.history.clear();
      await _writeState(state);
      return true;
    });
  }

  Future<void> unbindIdentity() {
    return _serialize(() async { _boundIdentityId = null; });
  }

  Future<OfflineQueueSnapshot> snapshot() {
    return _serialize(() async {
      final state = await _readState();
      _ensureBound(state);
      return state.snapshot();
    });
  }

  Future<void> rememberAssignment({
    required String orderId,
    required String assignmentId,
    required String offerId,
  }) {
    return _serialize(() async {
      _validateRequired(orderId, 'orderId');
      _validateRequired(assignmentId, 'assignmentId');
      _validateRequired(offerId, 'offerId');
      final state = await _readState();
      _ensureBound(state);
      if (state.ownerIdentityId == null) {
        throw StateError('Bind the encrypted queue to the authenticated identity before storing assignment context.');
      }
      state.assignmentContexts[orderId] = ProfessionalAssignmentContext(
        assignmentId: assignmentId,
        offerId: offerId,
      );
      while (state.assignmentContexts.length > maxQueueCommands) {
        state.assignmentContexts.remove(state.assignmentContexts.keys.first);
      }
      await _writeState(state);
    });
  }

  Future<ProfessionalOfflineCommand> enqueueChecklist({
    required String orderId,
    required String assignmentId,
    required String offerId,
    required String checklistItem,
    required bool checked,
  }) {
    final item = checklistItem.trim();
    if (item.isEmpty || utf8.encode(item).length > maxChecklistItemBytes) {
      throw ArgumentError('Checklist identifiers must contain 1 to 80 UTF-8 bytes.');
    }
    return _enqueue(
      orderId: orderId,
      assignmentId: assignmentId,
      offerId: offerId,
      kind: ProfessionalOfflineCommandKind.checklist,
      checklistItem: item,
      checked: checked,
    );
  }

  Future<ProfessionalOfflineCommand> enqueueNote({
    required String orderId,
    required String assignmentId,
    required String offerId,
    required String note,
  }) {
    final value = note.trim();
    _validateNote(value);
    return _enqueue(
      orderId: orderId,
      assignmentId: assignmentId,
      offerId: offerId,
      kind: ProfessionalOfflineCommandKind.note,
      note: value,
    );
  }

  Future<ProfessionalOfflineCommand> enqueueStartIntent({
    required String orderId,
    required String assignmentId,
    required String offerId,
  }) {
    return _enqueue(
      orderId: orderId,
      assignmentId: assignmentId,
      offerId: offerId,
      kind: ProfessionalOfflineCommandKind.statusIntent,
      targetStatus: 'in_progress',
    );
  }

  Future<ProfessionalOfflineCommand> _enqueue({
    required String orderId,
    required String assignmentId,
    required String offerId,
    required ProfessionalOfflineCommandKind kind,
    String? checklistItem,
    bool? checked,
    String? note,
    String? targetStatus,
  }) {
    return _serialize(() async {
      _validateRequired(orderId, 'orderId');
      _validateRequired(assignmentId, 'assignmentId');
      _validateRequired(offerId, 'offerId');
      final state = await _readState();
      _ensureBound(state);
      if (state.ownerIdentityId == null) {
        throw StateError('Bind the encrypted queue to the authenticated identity before enqueueing work.');
      }
      if (state.commands.length >= maxQueueCommands) {
        throw StateError('The encrypted offline queue is full. Sync or resolve existing commands first.');
      }
      ProfessionalOfflineCommand? previous;
      for (final command in state.commands) {
        if (command.orderId == orderId &&
            (previous == null || command.sequence > previous.sequence)) {
          previous = command;
        }
      }
      if (previous != null) {
        final previousState = state.states[previous.idempotencyKey] ?? 'pending';
        if (previousState == 'conflict' || previousState == 'rejected') {
          throw StateError('Resolve the earlier conflicting command before adding another command for this order.');
        }
      }
      final sequence = (state.lastSequenceByOrder[orderId] ?? 0) + 1;
      final command = ProfessionalOfflineCommand(
        idempotencyKey: _newIdempotencyKey(),
        orderId: orderId,
        assignmentId: assignmentId,
        offerId: offerId,
        kind: kind,
        createdAt: _clock().toUtc(),
        sequence: sequence,
        dependsOn: state.lastKeyByOrder[orderId],
        checklistItem: checklistItem,
        checked: checked,
        note: note,
        targetStatus: targetStatus,
      );
      final commandJson = jsonEncode(command.toApiJson());
      if (utf8.encode(commandJson).length > maxCommandBytes) {
        throw StateError('The offline command exceeds the 8 KiB protocol limit.');
      }
      state.commands.add(command);
      if (utf8.encode(jsonEncode(state.commands.map((item) => item.toApiJson()).toList())).length > maxQueueBytes) {
        state.commands.removeLast();
        throw StateError('The encrypted offline queue exceeds the 256 KiB protocol limit.');
      }
      state.states[command.idempotencyKey] = 'pending';
      state.lastSequenceByOrder[orderId] = sequence;
      state.lastKeyByOrder[orderId] = command.idempotencyKey;
      await _writeState(state);
      return command;
    });
  }

  Future<OfflineSyncSummary> sync(MarketplaceApi api) {
    return _serialize(() async {
      final state = await _readState();
      _ensureBound(state);
      if (state.ownerIdentityId == null) {
        throw StateError('The offline queue is not bound to an authenticated identity.');
      }
      final pending = state.commands
          .where((command) => (state.states[command.idempotencyKey] ?? 'pending') == 'pending')
          .take(maxBatchCommands)
          .toList(growable: false);
      if (pending.isEmpty) return _summary(state);

      final response = _asMap(
        await api.post(
          '/v1/professional/offline-sync',
          body: {'commands': pending.map((command) => command.toApiJson()).toList()},
          authenticated: true,
        ),
      );
      final rawResults = response['results'];
      if (rawResults is! List<Object?>) {
        throw const FormatException('The offline-sync response is invalid.');
      }
      final submitted = pending.map((item) => item.idempotencyKey).toSet();
      for (final raw in rawResults) {
        if (raw is! Map<String, dynamic>) continue;
        final key = raw['idempotency_key'];
        final stateValue = raw['state'];
        if (key is! String || !submitted.contains(key) || stateValue is! String) continue;
        final commandIndex = state.commands.indexWhere((item) => item.idempotencyKey == key);
        if (commandIndex < 0) continue;
        final command = state.commands[commandIndex];
        final code = raw['code'] is String ? raw['code'] as String : null;
        if (stateValue == 'synced') {
          state.commands.removeAt(commandIndex);
          state.states.remove(key);
          state.codes.remove(key);
          state.history.add(OfflineQueueHistoryRecord(
            idempotencyKey: key,
            orderId: command.orderId,
            kind: _kindValue(command.kind),
            sequence: command.sequence,
            state: 'synced',
            createdAt: command.createdAt,
            code: code,
          ));
        } else if (stateValue == 'conflict' || stateValue == 'rejected') {
          state.states[key] = stateValue;
          if (code != null) state.codes[key] = code;
        } else {
          state.states[key] = 'pending';
          if (code != null) state.codes[key] = code;
        }
      }
      _trimHistory(state);
      await _writeState(state);
      return _summary(state);
    });
  }

  Future<void> discardResolved(String idempotencyKey) {
    return _serialize(() async {
      final state = await _readState();
      _ensureBound(state);
      final index = state.commands.indexWhere((item) => item.idempotencyKey == idempotencyKey);
      if (index < 0) throw StateError('The offline command was not found.');
      final command = state.commands[index];
      final status = state.states[idempotencyKey] ?? 'pending';
      if (status != 'conflict' && status != 'rejected') {
        throw StateError('Only conflict or rejected commands can be discarded.');
      }
      if (state.commands.any((item) => item.dependsOn == idempotencyKey)) {
        throw StateError('A command with dependent work cannot be discarded.');
      }
      state.commands.removeAt(index);
      state.states.remove(idempotencyKey);
      state.codes.remove(idempotencyKey);
      if (state.lastKeyByOrder[command.orderId] == idempotencyKey) {
        if (command.dependsOn == null) {
          state.lastKeyByOrder.remove(command.orderId);
          state.lastSequenceByOrder.remove(command.orderId);
        } else {
          state.lastKeyByOrder[command.orderId] = command.dependsOn!;
          state.lastSequenceByOrder[command.orderId] = command.sequence - 1;
        }
      }
      await _writeState(state);
    });
  }

  Future<_QueueState> _readState() async {
    final commands = <ProfessionalOfflineCommand>[];
    final envelope = await _storage.readQueueEnvelope();
    if (envelope != null) {
      final decoded = jsonDecode(await _storage.openQueue(envelope));
      if (decoded is! List<Object?>) {
        throw const FormatException('The encrypted offline queue payload is invalid.');
      }
      for (final item in decoded) {
        if (item is! Map<String, dynamic>) {
          throw const FormatException('The encrypted offline queue contains an invalid command.');
        }
        commands.add(ProfessionalOfflineCommand.fromJson(item));
      }
    }

    final metadataRaw = await _storage.read(_metadataStorageKey);
    Map<String, dynamic> metadata = {};
    if (metadataRaw != null) {
      final decoded = jsonDecode(metadataRaw);
      if (decoded is! Map<String, dynamic>) {
        throw const FormatException('The encrypted offline queue metadata is invalid.');
      }
      metadata = decoded;
    }
    final state = _QueueState.fromMetadata(commands, metadata);
    for (final command in commands) {
      state.states.putIfAbsent(command.idempotencyKey, () => 'pending');
      if (command.sequence > (state.lastSequenceByOrder[command.orderId] ?? 0)) {
        state.lastSequenceByOrder[command.orderId] = command.sequence;
        state.lastKeyByOrder[command.orderId] = command.idempotencyKey;
      }
    }
    return state;
  }

  Future<void> _writeState(_QueueState state) async {
    final serialized = jsonEncode(state.commands.map((command) => command.toApiJson()).toList());
    final size = utf8.encode(serialized).length;
    if (size > maxQueueBytes || state.commands.length > maxQueueCommands) {
      throw StateError('The encrypted offline queue exceeds its protocol bounds.');
    }
    if (state.commands.isEmpty) {
      await _storage.deleteQueueEnvelope();
    } else {
      final envelope = await _storage.sealQueue(serialized);
      await _storage.writeQueueEnvelope(envelope);
    }
    await _storage.write(_metadataStorageKey, jsonEncode(state.toMetadataJson()));
  }

  void _ensureBound(_QueueState state) {
    if (_boundIdentityId == null || state.ownerIdentityId != _boundIdentityId) {
      throw StateError('The encrypted offline queue is not bound to the active authenticated identity.');
    }
  }

  String _newIdempotencyKey() {
    final bytes = List<int>.generate(32, (_) => _random.nextInt(256));
    return base64Url.encode(bytes).replaceAll('=', '');
  }

  void _validateNote(String note) {
    final bytes = utf8.encode(note).length;
    if (note.trim().isEmpty || bytes > maxNoteBytes) {
      throw ArgumentError('Notes must contain 1 to 2048 UTF-8 bytes.');
    }
    final unsafe = [
      RegExp(r'\b[^\s@]+@[^\s@]+\.[^\s@]+\b', caseSensitive: false),
      RegExp(r'\bhttps?://', caseSensitive: false),
      RegExp(r'[0-9][0-9 ./()+-]{6,}[0-9]'),
    ];
    const forbiddenTerms = [
      'bearer',
      'authorization',
      'access token',
      'refresh token',
      'password',
      'passwd',
      'secret',
      'api key',
      'apikey',
      'payment',
      'refund',
      'payout',
      'settlement',
      'bank account',
      'credit card',
      'debit card',
      'cvv',
      'iban',
      'sos',
      'emergency',
      'safety incident',
      'dispute',
      'evidence',
      'passport',
      'national id',
      'identity document',
    ];
    final lower = note.toLowerCase();
    if (unsafe.any((pattern) => pattern.hasMatch(note)) ||
        forbiddenTerms.any((term) => lower.contains(term))) {
      throw ArgumentError('Notes must not contain contact details, credentials, financial data, evidence or identity details.');
    }
  }

  void _validateRequired(String value, String name) {
    if (value.trim().isEmpty || value != value.trim() || utf8.encode(value).length > 200) {
      throw ArgumentError.value(value, name, 'The value must contain 1 to 200 trimmed UTF-8 bytes.');
    }
  }

  OfflineSyncSummary _summary(_QueueState state) {
    final pending = state.commands.where((item) => state.states[item.idempotencyKey] == 'pending').length;
    final conflicts = state.commands.where((item) => state.states[item.idempotencyKey] == 'conflict').length;
    final rejected = state.commands.where((item) => state.states[item.idempotencyKey] == 'rejected').length;
    final synced = state.history.where((item) => item.state == 'synced').length;
    return OfflineSyncSummary(
      pending: pending,
      synced: synced,
      conflicts: conflicts,
      rejected: rejected,
    );
  }

  void _trimHistory(_QueueState state) {
    if (state.history.length > 50) {
      state.history.removeRange(0, state.history.length - 50);
    }
  }
}

class _QueueState {
  _QueueState({
    required this.commands,
    required this.states,
    required this.codes,
    required this.history,
    required this.assignmentContexts,
    required this.lastSequenceByOrder,
    required this.lastKeyByOrder,
    required this.ownerIdentityId,
  });

  final List<ProfessionalOfflineCommand> commands;
  final Map<String, String> states;
  final Map<String, String> codes;
  final List<OfflineQueueHistoryRecord> history;
  final Map<String, ProfessionalAssignmentContext> assignmentContexts;
  final Map<String, int> lastSequenceByOrder;
  final Map<String, String> lastKeyByOrder;
  String? ownerIdentityId;

  factory _QueueState.fromMetadata(
    List<ProfessionalOfflineCommand> commands,
    Map<String, dynamic> metadata,
  ) {
    final states = _stringMap(metadata['states']);
    final codes = _stringMap(metadata['codes']);
    final contexts = <String, ProfessionalAssignmentContext>{};
    final rawContexts = metadata['assignment_contexts'];
    if (rawContexts is Map<String, dynamic>) {
      for (final entry in rawContexts.entries) {
        if (entry.value is Map<String, dynamic>) {
          contexts[entry.key] = ProfessionalAssignmentContext.fromJson(entry.value as Map<String, dynamic>);
        }
      }
    }
    final history = <OfflineQueueHistoryRecord>[];
    final rawHistory = metadata['history'];
    if (rawHistory is List<Object?>) {
      for (final item in rawHistory) {
        if (item is Map<String, dynamic>) history.add(OfflineQueueHistoryRecord.fromJson(item));
      }
    }
    return _QueueState(
      commands: commands,
      states: states,
      codes: codes,
      history: history,
      assignmentContexts: contexts,
      lastSequenceByOrder: _intMap(metadata['last_sequence_by_order']),
      lastKeyByOrder: _stringMap(metadata['last_key_by_order']),
      ownerIdentityId: metadata['owner_identity_id'] is String ? metadata['owner_identity_id'] as String : null,
    );
  }

  Map<String, dynamic> toMetadataJson() => {
        'states': states,
        'codes': codes,
        'history': history.map((item) => item.toJson()).toList(),
        'assignment_contexts': {
          for (final entry in assignmentContexts.entries) entry.key: entry.value.toJson(),
        },
        'last_sequence_by_order': lastSequenceByOrder,
        'last_key_by_order': lastKeyByOrder,
        if (ownerIdentityId != null) 'owner_identity_id': ownerIdentityId,
      };

  OfflineQueueSnapshot snapshot() => OfflineQueueSnapshot(
        commands: List.unmodifiable(commands),
        states: Map.unmodifiable(states),
        codes: Map.unmodifiable(codes),
        history: List.unmodifiable(history),
        assignmentContexts: Map.unmodifiable(assignmentContexts),
      );
}

bool _validIdempotencyKey(String value) => RegExp(r'^[A-Za-z0-9_-]{43}
  switch (kind) {
    case ProfessionalOfflineCommandKind.checklist:
      return 'checklist';
    case ProfessionalOfflineCommandKind.note:
      return 'note';
    case ProfessionalOfflineCommandKind.statusIntent:
      return 'status_intent';
  }
}

ProfessionalOfflineCommandKind _parseKind(String value) {
  switch (value) {
    case 'checklist':
      return ProfessionalOfflineCommandKind.checklist;
    case 'note':
      return ProfessionalOfflineCommandKind.note;
    case 'status_intent':
      return ProfessionalOfflineCommandKind.statusIntent;
    default:
      throw const FormatException('The offline command kind is unsupported.');
  }
}

Map<String, dynamic> _asMap(Object? value) {
  if (value is Map<String, dynamic>) return value;
  throw const FormatException('The API returned an unexpected response shape.');
}

String _requiredString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is String && value.isNotEmpty) return value;
  throw FormatException('Missing or invalid $key.');
}

Map<String, String> _stringMap(Object? value) {
  if (value is! Map<String, dynamic>) return {};
  return {
    for (final entry in value.entries)
      if (entry.value is String) entry.key: entry.value as String,
  };
}

Map<String, int> _intMap(Object? value) {
  if (value is! Map<String, dynamic>) return {};
  return {
    for (final entry in value.entries)
      if (entry.value is int) entry.key: entry.value as int,
  };
}
).hasMatch(value);

String _kindValue(ProfessionalOfflineCommandKind kind) {
  switch (kind) {
    case ProfessionalOfflineCommandKind.checklist:
      return 'checklist';
    case ProfessionalOfflineCommandKind.note:
      return 'note';
    case ProfessionalOfflineCommandKind.statusIntent:
      return 'status_intent';
  }
}

ProfessionalOfflineCommandKind _parseKind(String value) {
  switch (value) {
    case 'checklist':
      return ProfessionalOfflineCommandKind.checklist;
    case 'note':
      return ProfessionalOfflineCommandKind.note;
    case 'status_intent':
      return ProfessionalOfflineCommandKind.statusIntent;
    default:
      throw const FormatException('The offline command kind is unsupported.');
  }
}

Map<String, dynamic> _asMap(Object? value) {
  if (value is Map<String, dynamic>) return value;
  throw const FormatException('The API returned an unexpected response shape.');
}

String _requiredString(Map<String, dynamic> json, String key) {
  final value = json[key];
  if (value is String && value.isNotEmpty) return value;
  throw FormatException('Missing or invalid $key.');
}

Map<String, String> _stringMap(Object? value) {
  if (value is! Map<String, dynamic>) return {};
  return {
    for (final entry in value.entries)
      if (entry.value is String) entry.key: entry.value as String,
  };
}

Map<String, int> _intMap(Object? value) {
  if (value is! Map<String, dynamic>) return {};
  return {
    for (final entry in value.entries)
      if (entry.value is int) entry.key: entry.value as int,
  };
}
