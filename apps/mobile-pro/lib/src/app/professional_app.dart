import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../api/marketplace_api.dart';
import '../auth/auth_repository.dart';
import '../catalog/catalog_repository.dart';
import '../professional/professional_repository.dart';
import '../professional/professional_market_repository.dart';
import '../professional/professional_availability_repository.dart';
import '../professional/professional_management_view.dart';
import '../offline/professional_offline_queue.dart';

class ProfessionalApp extends StatefulWidget {
  const ProfessionalApp({
    required this.api,
    required this.auth,
    required this.offlineQueue,
    required this.catalog,
    required this.professionals,
    super.key,
  });

  final MarketplaceApi api;
  final AuthRepository auth;
  final ProfessionalOfflineQueue offlineQueue;
  final CatalogRepository catalog;
  final ProfessionalRepository professionals;

  @override
  State<ProfessionalApp> createState() => _ProfessionalAppState();
}

class _ProfessionalAppState extends State<ProfessionalApp>
    with WidgetsBindingObserver {
  final _phone = TextEditingController();
  final _otp = TextEditingController();
  final _displayName = TextEditingController();
  final _availableFrom = TextEditingController();
  final _availableUntil = TextEditingController();
  final _formKey = GlobalKey<FormState>();
  final Map<String, TextEditingController> _noteControllers = {};
  final Map<String, TextEditingController> _checklistControllers = {};
  final Map<String, bool> _checklistChecked = {};

  String? _challengeId;
  String? _selectedCategoryId;
  CatalogSnapshot? _catalog;
  ProfessionalProfile? _profile;
  List<ProfessionalOffer> _offers = const [];
  List<ProfessionalWorkOrder> _orders = const [];
  List<ProfessionalOfflineCommand> _offlineCommands = const [];
  List<OfflineQueueHistoryRecord> _offlineHistory = const [];
  Map<String, String> _offlineStates = const {};
  Map<String, String> _offlineCodes = const {};
  bool _offlineQueueLocked = false;
  bool _authenticated = false;
  bool _restoring = true;
  bool _busy = false;
  bool _qualificationComplete = false;
  bool _qualificationMembershipActive = false;
  bool? _qualificationMarketEnabled;
  String? _qualificationRegionCode;
  String? _qualificationCityCode;
  String? _qualificationAreaCode;
  bool _profileLoaded = false;
  bool _appResumed = true;
  Timer? _pollTimer;
  int _tab = 0;
  String? _error;
  String? _notice;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _pollTimer = Timer.periodic(const Duration(seconds: 60), (_) {
      if (mounted && _appResumed && _authenticated && !_busy) {
        unawaited(_run(_refreshWorkspace));
      }
    });
    final now = DateTime.now().toUtc();
    _availableFrom.text = now.add(const Duration(hours: 1)).toIso8601String();
    _availableUntil.text = now.add(const Duration(days: 7)).toIso8601String();
    _restoreSession();
  }

  @override
  void dispose() {
    _pollTimer?.cancel();
    WidgetsBinding.instance.removeObserver(this);
    _phone.dispose();
    _otp.dispose();
    _displayName.dispose();
    _availableFrom.dispose();
    _availableUntil.dispose();
    for (final controller in _noteControllers.values) {
      controller.dispose();
    }
    for (final controller in _checklistControllers.values) {
      controller.dispose();
    }
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _appResumed = state == AppLifecycleState.resumed;
    if (_appResumed && _authenticated && !_busy) {
      unawaited(_run(_refreshWorkspace));
    }
  }

  Future<void> _restoreSession() async {
    try {
      if (await widget.auth.sessions.read() != null) {
        await _refreshWorkspace();
      }
    } on ApiException catch (error) {
      if (mounted) setState(() => _error = _messageFor(error));
    } catch (_) {
      if (mounted)
        setState(
          () => _error = 'Could not restore the saved session. Sign in again.',
        );
    } finally {
      if (mounted) setState(() => _restoring = false);
    }
  }

  Future<void> _requestOtp() async {
    await _run(() async {
      _challengeId = await widget.auth.requestOtp(_phone.text);
      _notice = 'Enter the verification code sent to your phone.';
    });
  }

  Future<void> _verifyOtp() async {
    final challenge = _challengeId;
    if (challenge == null) return;
    await _run(() async {
      await widget.auth.verifyOtp(challengeId: challenge, code: _otp.text);
      _challengeId = null;
      await _refreshWorkspace();
      _notice = 'Signed in. Workspace data is loaded from the server.';
    });
  }

  Future<void> _refreshWorkspace({bool syncOffline = true}) async {
    final identity = await widget.auth.currentIdentity();
    if (mounted)
      setState(() {
        _authenticated = true;
        _profileLoaded = false;
      });

    final identityId = identity['identity_id'];
    if (identityId is! String || identityId.isEmpty) {
      if (mounted) {
        setState(() {
          _offlineQueueLocked = true;
          _offlineCommands = const [];
          _offlineHistory = const [];
          _offlineStates = const {};
          _offlineCodes = const {};
        });
      }
      throw const FormatException(
        'The authenticated identity identifier is missing.',
      );
    }
    bool queueBound;
    try {
      queueBound = await widget.offlineQueue.bindIdentity(identityId);
    } catch (_) {
      if (mounted) {
        setState(() {
          _offlineQueueLocked = true;
          _offlineCommands = const [];
          _offlineHistory = const [];
          _offlineStates = const {};
          _offlineCodes = const {};
        });
      }
      rethrow;
    }
    var queueSnapshot = queueBound
        ? await widget.offlineQueue.snapshot()
        : const OfflineQueueSnapshot.empty();
    String? offlineNotice;
    if (!queueBound) {
      offlineNotice = 'The encrypted offline queue belongs to another account. Sign in with the original identity to sync it; no commands were sent or displayed.';
    }
    if (queueBound && syncOffline && queueSnapshot.pendingCount > 0) {
      try {
        await widget.offlineQueue.sync(widget.api);
      } catch (error) {
        offlineNotice =
            'Pending commands remain encrypted and have not been confirmed by the server. ' +
            error.toString();
      }
      queueSnapshot = await widget.offlineQueue.snapshot();
    }
    if (queueSnapshot.conflictCount > 0 || queueSnapshot.rejectedCount > 0) {
      offlineNotice = 'One or more offline commands need review. Open the Offline queue tab for server conflict/rejection details.';
    } else if (queueSnapshot.pendingCount > 0 && offlineNotice == null) {
      offlineNotice = 'Some offline commands remain pending; the server has not confirmed them yet.';
    }

    final roles = identity['roles'];
    final isProfessional =
        roles is List && roles.whereType<String>().contains('professional');
    CatalogSnapshot? catalog;
    String? catalogError;
    try {
      catalog = await widget.catalog.listVisibleServices();
    } catch (error) {
      catalog = null;
      catalogError =
          'The published service catalog could not be refreshed. Retry before changing qualification. ' +
          error.toString();
    }
    ProfessionalProfile? profile;
    List<ProfessionalOffer> offers = const [];
    List<ProfessionalWorkOrder> orders = const [];
    var qualificationMembershipActive = false;
    bool? qualificationMarketEnabled;
    if (isProfessional) {
      profile = await widget.professionals.profile();
      if (profile != null) {
        final results = await Future.wait<Object>([
          widget.professionals.offers(),
          widget.professionals.orders(),
        ]);
        offers = results[0] as List<ProfessionalOffer>;
        orders = (results[1] as List<ProfessionalWorkOrder>)
            .map(
              (order) => order.withAssignmentContext(
                queueSnapshot.contextForOrder(order.id),
              ),
            )
            .toList(growable: false);
        if (!profile.qualificationComplete && catalog != null) {
          final memberships = await ProfessionalMarketRepository(
            api: widget.api,
          ).memberships();
          for (final membership in memberships) {
            if (membership.marketCode == catalog.market.toUpperCase()) {
              qualificationMarketEnabled = membership.marketEnabled;
              qualificationMembershipActive =
                  membership.active && membership.marketEnabled;
              break;
            }
          }
        }
      }
    }
    if (!mounted) return;
    final qualificationMarketChanged = _catalog?.market != catalog?.market;
    setState(() {
      _authenticated = true;
      _catalog = catalog;
      _profile = profile;
      _qualificationComplete = profile?.qualificationComplete ?? false;
      _qualificationMembershipActive = qualificationMembershipActive;
      _qualificationMarketEnabled = qualificationMarketEnabled;
      if (qualificationMarketChanged || !qualificationMembershipActive) {
        _qualificationRegionCode = null;
        _qualificationCityCode = null;
        _qualificationAreaCode = null;
      }
      _profileLoaded = true;
      _offers = offers;
      _orders = orders;
      _offlineCommands = queueSnapshot.commands;
      _offlineHistory = queueSnapshot.history;
      _offlineStates = queueSnapshot.states;
      _offlineCodes = queueSnapshot.codes;
      _offlineQueueLocked = !queueBound;
      _selectedCategoryId ??= catalog == null || catalog.items.isEmpty
          ? null
          : catalog.items.first.categoryId;
      _error = catalogError;
      _notice = offlineNotice;
    });
  }

  Future<void> _registerProfile() async {
    if (!_formKey.currentState!.validate()) return;
    await _run(() async {
      await widget.professionals.registerProfile(_displayName.text);
      await _refreshWorkspace();
      _notice = 'Professional profile created. Submit your service area and initial availability next.';
    });
  }

  Future<void> _enrollQualificationMarket() async {
    final market = _catalog?.market;
    if (market == null || market.isEmpty) {
      setState(() => _error = 'No configured market candidate is available.');
      return;
    }
    await _run(() async {
      final membership = await ProfessionalMarketRepository(api: widget.api)
          .enroll(market);
      if (!membership.active || !membership.marketEnabled) {
        throw StateError(
          'The configured market is not enabled for enrollment.',
        );
      }
      _qualificationMarketEnabled = membership.marketEnabled;
      _qualificationMembershipActive =
          membership.active && membership.marketEnabled;
      _notice = 'Market enrollment confirmed. Select your service area from its catalog.';
    });
  }

  Future<void> _submitQualification() async {
    if (!_formKey.currentState!.validate()) return;
    if (!_qualificationMembershipActive ||
        _qualificationRegionCode == null ||
        _qualificationCityCode == null ||
        _qualificationAreaCode == null) {
      setState(
        () => _error = 'Enroll in the configured market and select a complete catalog-backed service area first.',
      );
      return;
    }
    final catalog = _catalog;
    final categoryId = _selectedCategoryId;
    if (catalog == null || categoryId == null) {
      setState(
        () => _error =
            'No published service categories are available for this market.',
      );
      return;
    }
    await _run(() async {
      final from = DateTime.parse(_availableFrom.text.trim());
      final until = DateTime.parse(_availableUntil.text.trim());
      await widget.professionals.submitQualification(
        categoryId: categoryId,
        countryCode: catalog.market,
        regionCode: _qualificationRegionCode!,
        cityCode: _qualificationCityCode!,
        areaCode: _qualificationAreaCode!,
        availableFrom: from,
        availableUntil: until,
        timezone: catalog.timezone,
      );
      await _refreshWorkspace();
      _notice = 'Qualification submitted. The server requires operator verification before dispatch.';
    });
  }

  Future<void> _respond(ProfessionalOffer offer, String action) async {
    await _run(() async {
      final assignment = await widget.professionals.respondToOffer(
        offer.id,
        action,
      );
      String? assignmentContextNotice;
      if (assignment != null && !_offlineQueueLocked) {
        try {
          await widget.offlineQueue.rememberAssignment(
            orderId: assignment.orderId,
            assignmentId: assignment.id,
            offerId: assignment.offerId,
          );
        } catch (error) {
          assignmentContextNotice =
              'Offer accepted by the server, but offline assignment context could not be stored. ' +
              error.toString();
        }
      }
      await _refreshWorkspace(syncOffline: false);
      _notice = action == 'accept'
          ? assignmentContextNotice ??
                (_offlineQueueLocked
                    ? 'Offer accepted by the server. Offline context was not stored because the encrypted queue belongs to another account.'
                    : 'Offer accepted by the server; assignment context was saved securely for offline command preconditions.')
          : 'Offer declined by the server.';
    });
  }

  Future<void> _queueNote(ProfessionalWorkOrder order) {
    final note = _noteControllers
        .putIfAbsent(order.id, TextEditingController.new)
        .text;
    return _queueCommand(
      order,
      () => widget.offlineQueue.enqueueNote(
        orderId: order.id,
        assignmentId: order.assignmentId!,
        offerId: order.offerId!,
        note: note,
      ),
      'Job note',
    );
  }

  Future<void> _queueChecklist(ProfessionalWorkOrder order) {
    final item = _checklistControllers
        .putIfAbsent(order.id, TextEditingController.new)
        .text;
    final checked = _checklistChecked[order.id] ?? false;
    return _queueCommand(
      order,
      () => widget.offlineQueue.enqueueChecklist(
        orderId: order.id,
        assignmentId: order.assignmentId!,
        offerId: order.offerId!,
        checklistItem: item,
        checked: checked,
      ),
      'Checklist update',
    );
  }

  Future<void> _queueStart(ProfessionalWorkOrder order) {
    return _queueCommand(
      order,
      () => widget.offlineQueue.enqueueStartIntent(
        orderId: order.id,
        assignmentId: order.assignmentId!,
        offerId: order.offerId!,
      ),
      'Start-work intent',
    );
  }

  Future<void> _queueCommand(
    ProfessionalWorkOrder order,
    Future<ProfessionalOfflineCommand> Function() enqueue,
    String label,
  ) async {
    if (_offlineQueueLocked) {
      setState(
        () => _error = 'The encrypted offline queue belongs to another account. Sign in with the original identity before capturing offline work.',
      );
      return;
    }
    if (order.assignmentId == null || order.offerId == null) {
      setState(
        () => _error = 'Offline capture requires the server assignment_id and offer_id preconditions.',
      );
      return;
    }
    await _run(() async {
      await enqueue();
      try {
        await widget.offlineQueue.sync(widget.api);
      } catch (error) {
        if (error is ApiException && error.isUnauthorized)
          _authenticated = false;
        _notice =
            label +
            ' saved in encrypted storage; server confirmation is pending. ' +
            error.toString();
      }
      await _loadOfflineSnapshot();
      if (_offlineStates.values.contains('conflict') ||
          _offlineStates.values.contains('rejected')) {
        _notice = 'The server returned a conflict or rejection. Review the Offline queue tab before continuing.';
      } else if (_offlineCommands.isNotEmpty) {
        _notice ??=
            label + ' saved securely and is waiting for server confirmation.';
      } else {
        _notice = label + ' was confirmed by the server.';
      }
    });
  }

  Future<void> _loadOfflineSnapshot() async {
    final snapshot = await widget.offlineQueue.snapshot();
    if (!mounted) return;
    setState(() {
      _offlineCommands = snapshot.commands;
      _offlineHistory = snapshot.history;
      _offlineStates = snapshot.states;
      _offlineCodes = snapshot.codes;
    });
  }

  Future<void> _discardOfflineCommand(String key) async {
    await _run(() async {
      await widget.offlineQueue.discardResolved(key);
      await _loadOfflineSnapshot();
      _notice = 'The resolved command was removed from the local queue.';
    });
  }

  Future<void> _transition(ProfessionalWorkOrder order, String status) async {
    await _run(() async {
      await widget.professionals.transitionOrder(order.id, status);
      await _refreshWorkspace();
      _notice = status == 'in_progress'
          ? 'The server confirmed that work has started.'
          : 'The server confirmed completion.';
    });
  }

  Future<void> _signOut() async {
    await _run(() async {
      await widget.auth.signOut();
      await widget.offlineQueue.unbindIdentity();
      if (!mounted) return;
      setState(() {
        _authenticated = false;
        _profile = null;
        _offers = const [];
        _orders = const [];
        _qualificationComplete = false;
        _profileLoaded = false;
        _challengeId = null;
        _notice = 'You have signed out.';
      });
    });
  }

  Future<void> _run(Future<void> Function() operation) async {
    if (mounted)
      setState(() {
        _busy = true;
        _error = null;
        _notice = null;
      });
    try {
      await operation();
    } on ApiException catch (error) {
      if (mounted) {
        setState(() {
          _error = _messageFor(error);
          if (error.isUnauthorized) _authenticated = false;
        });
      }
    } on FormatException catch (error) {
      if (mounted) setState(() => _error = error.message);
    } catch (error) {
      if (mounted) {
        setState(
          () => _error = error is ArgumentError
              ? error.message?.toString()
              : 'The operation could not be completed.',
        );
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  String _messageFor(ApiException error) {
    if (error.statusCode == 409 ||
        error.statusCode == 404 ||
        error.statusCode == 403) {
      return 'The server rejected a stale, expired or unauthorized action. Refresh the workspace and follow the current server state. ' +
          error.message;
    }
    if (error.isUnauthorized)
      return 'Your session expired or was revoked. Sign in again.';
    return error.message;
  }

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Marketplace Professional',
      theme: ThemeData(
        colorSchemeSeed: const Color(0xFF315C72),
        useMaterial3: true,
      ),
      home: FocusTraversalGroup(
        policy: ReadingOrderTraversalPolicy(),
        child: _restoring
            ? const Scaffold(
                body: Center(
                  child: CircularProgressIndicator(
                    semanticsLabel: 'Restoring professional session',
                  ),
                ),
              )
            : _authenticated
            ? _workspace()
            : _signIn(),
      ),
    );
  }

  Widget _signIn() {
    return Scaffold(
      appBar: AppBar(title: const Text('Professional sign in')),
      body: ListView(
        padding: const EdgeInsets.all(24),
        children: [
          const Text(
            'Sign in with your verified phone number to access professional work.',
          ),
          const SizedBox(height: 16),
          TextField(
            controller: _phone,
            keyboardType: TextInputType.phone,
            decoration: const InputDecoration(
              labelText: 'Phone number',
              hintText: '+968…',
            ),
          ),
          const SizedBox(height: 12),
          FilledButton(
            onPressed: _busy ? null : _requestOtp,
            child: Text(_busy ? 'Please wait…' : 'Request verification code'),
          ),
          if (_challengeId != null) ...[
            const SizedBox(height: 16),
            TextField(
              controller: _otp,
              keyboardType: TextInputType.number,
              decoration: const InputDecoration(labelText: 'Verification code'),
            ),
            const SizedBox(height: 12),
            FilledButton(
              onPressed: _busy ? null : _verifyOtp,
              child: const Text('Verify and continue'),
            ),
          ],
          _messages(),
        ],
      ),
    );
  }

  Widget _workspace() {
    final titles = [
      'Offers',
      'Assigned work',
      'Offline queue',
      'Profile',
      'Management',
      'Account',
    ];
    return Scaffold(
      appBar: AppBar(
        title: Text(titles[_tab]),
        actions: [
          IconButton(
            tooltip: 'Refresh workspace',
            onPressed: _busy ? null : () => _run(_refreshWorkspace),
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      body: !_profileLoaded
          ? _workspaceLoadingOrError()
          : _profile == null
          ? _profileSetup()
          : !_qualificationComplete
          ? _qualificationSetup()
          : IndexedStack(
              index: _tab,
              children: [
                _offersView(),
                _ordersView(),
                _offlineQueueView(),
                _profileView(),
                ProfessionalManagementView(
                  markets: ProfessionalMarketRepository(api: widget.api),
                  availability: ProfessionalAvailabilityRepository(
                    api: widget.api,
                  ),
                  configuredMarketCode: _catalog?.market ?? '',
                  configuredTimezone: _catalog?.timezone ?? '',
                ),
                _accountView(),
              ],
            ),
      bottomNavigationBar: _profile != null && _qualificationComplete
          ? NavigationBar(
              selectedIndex: _tab,
              onDestinationSelected: (index) => setState(() => _tab = index),
              destinations: const [
                NavigationDestination(
                  icon: Icon(Icons.inbox_outlined),
                  label: 'Offers',
                ),
                NavigationDestination(
                  icon: Icon(Icons.work_outline),
                  label: 'Work',
                ),
                NavigationDestination(
                  icon: Icon(Icons.cloud_sync_outlined),
                  label: 'Offline',
                ),
                NavigationDestination(
                  icon: Icon(Icons.person_outline),
                  label: 'Profile',
                ),
                NavigationDestination(
                  icon: Icon(Icons.tune_outlined),
                  label: 'Manage',
                ),
                NavigationDestination(
                  icon: Icon(Icons.settings_outlined),
                  label: 'Account',
                ),
              ],
            )
          : null,
    );
  }

  Widget _workspaceLoadingOrError() {
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        _messages(),
        const Text(
          'The professional workspace could not be loaded. No local or stale state is treated as authoritative.',
        ),
        const SizedBox(height: 12),
        FilledButton(
          onPressed: _busy ? null : () => _run(_refreshWorkspace),
          child: const Text('Retry workspace load'),
        ),
      ],
    );
  }

  Widget _profileSetup() {
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        const Text(
          'Create your professional profile',
          style: TextStyle(fontSize: 22, fontWeight: FontWeight.bold),
        ),
        const SizedBox(height: 8),
        const Text(
          'Your profile and professional role are created through the authenticated marketplace API.',
        ),
        Form(
          key: _formKey,
          child: TextFormField(
            controller: _displayName,
            maxLength: 160,
            decoration: const InputDecoration(labelText: 'Display name'),
            validator: (value) => value == null || value.trim().isEmpty
                ? 'A display name is required.'
                : null,
          ),
        ),
        const SizedBox(height: 12),
        FilledButton(
          onPressed: _busy ? null : _registerProfile,
          child: const Text('Create profile'),
        ),
        _messages(),
      ],
    );
  }

  Widget _qualificationSetup() {
    final catalog = _catalog;
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        const Text(
          'Service area and initial availability',
          style: TextStyle(fontSize: 22, fontWeight: FontWeight.bold),
        ),
        const SizedBox(height: 8),
        const Text(
          'Choose a published service category and select a region, city and area from the configured market catalog. The server remains authoritative for qualification and dispatch eligibility.',
        ),
        Form(
          key: _formKey,
          child: Column(
            children: [
              DropdownButtonFormField<String>(
                initialValue: _selectedCategoryId,
                decoration: const InputDecoration(
                  labelText: 'Service category',
                ),
                items: (catalog?.items ?? const <CatalogItem>[])
                    .map(
                      (item) => DropdownMenuItem(
                        value: item.categoryId,
                        child: Text(item.categoryName),
                      ),
                    )
                    .toList(),
                onChanged: _busy
                    ? null
                    : (value) => setState(() => _selectedCategoryId = value),
                validator: (value) => value == null
                    ? 'Choose a published service category.'
                    : null,
              ),
              FilledButton.tonal(
                onPressed:
                    _busy ||
                        _qualificationMembershipActive ||
                        _qualificationMarketEnabled == false
                    ? null
                    : _enrollQualificationMarket,
                child: Text(
                  _qualificationMembershipActive
                      ? 'Market enrollment confirmed'
                      : _qualificationMarketEnabled == false
                      ? 'Market ${catalog?.market ?? ''} is disabled'
                      : 'Enroll in ${catalog?.market ?? 'configured market'}',
                ),
              ),
              ProfessionalGeographySelector(
                markets: ProfessionalMarketRepository(api: widget.api),
                marketCode: catalog?.market ?? '',
                enabled: _qualificationMembershipActive,
                onChanged: (region, city, area) {
                  setState(() {
                    _qualificationRegionCode = region;
                    _qualificationCityCode = city;
                    _qualificationAreaCode = area;
                  });
                },
              ),
              TextFormField(
                controller: _availableFrom,
                decoration: InputDecoration(
                  labelText:
                      'Available from (ISO-8601 with UTC offset; market timezone ' +
                      (catalog?.timezone ?? 'not available') +
                      ')',
                ),
                validator: _validDate,
              ),
              TextFormField(
                controller: _availableUntil,
                decoration: const InputDecoration(
                  labelText: 'Available until (ISO-8601 with UTC offset)',
                ),
                validator: _validDate,
              ),
            ],
          ),
        ),
        const SizedBox(height: 12),
        FilledButton(
          onPressed:
              _busy ||
                  catalog == null ||
                  catalog.items.isEmpty ||
                  !_qualificationMembershipActive ||
                  _qualificationRegionCode == null ||
                  _qualificationCityCode == null ||
                  _qualificationAreaCode == null
              ? null
              : _submitQualification,
          child: const Text('Submit qualification'),
        ),
        if (_qualificationMarketEnabled == false)
          Text(
            'Market ${catalog?.market ?? ''} is disabled. Enrollment is unavailable.',
          ),
        if (catalog == null || catalog.items.isEmpty)
          const Text(
            'Published service categories are unavailable. Refresh and retry before submitting.',
          ),
        _messages(),
      ],
    );
  }

  String? _validDate(String? value) {
    if (value == null || value.trim().isEmpty)
      return 'An ISO-8601 timestamp is required.';
    final input = value.trim();
    final hasOffset =
        input.endsWith('Z') ||
        RegExp(r'[+-][0-9]{2}:[0-9]{2}$').hasMatch(input);
    return DateTime.tryParse(input) == null || !hasOffset
        ? 'Enter a valid ISO-8601 timestamp with a UTC offset.'
        : null;
  }

  Widget _offersView() {
    return RefreshIndicator(
      onRefresh: () => _run(_refreshWorkspace),
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          _messages(),
          if (_offers.isEmpty)
            Semantics(
              container: true,
              liveRegion: true,
              child: ListTile(
                title: Text('No active offers'),
                subtitle: Text('Pull to refresh for new server-issued offers.'),
              ),
            ),
          for (final offer in _offers)
            Card(
              child: Padding(
                padding: const EdgeInsets.all(16),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'Order ' + offer.orderId,
                      style: Theme.of(context).textTheme.titleMedium,
                    ),
                    Text(
                      'Scheduled: ' +
                          offer.startAt.toLocal().toString() +
                          ' – ' +
                          offer.endAt.toLocal().toString(),
                    ),
                    Text('Expires: ' + offer.expiresAt.toLocal().toString()),
                    const Text(
                      'Offer expiry and acceptance are enforced by the server.',
                    ),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 8,
                      children: [
                        FilledButton(
                          onPressed: _busy
                              ? null
                              : () => _respond(offer, 'accept'),
                          child: const Text('Accept'),
                        ),
                        OutlinedButton(
                          onPressed: _busy
                              ? null
                              : () => _respond(offer, 'decline'),
                          child: const Text('Decline'),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _ordersView() {
    return RefreshIndicator(
      onRefresh: () => _run(_refreshWorkspace),
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          _messages(),
          if (_orders.isEmpty)
            Semantics(
              container: true,
              liveRegion: true,
              child: ListTile(
                title: Text('No assigned work'),
                subtitle: Text(
                  'Assigned orders appear here after server-side acceptance.',
                ),
              ),
            ),
          for (final order in _orders)
            Card(
              child: Padding(
                padding: const EdgeInsets.all(16),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'Order ' + order.id,
                      style: Theme.of(context).textTheme.titleMedium,
                    ),
                    Text('Status: ' + order.status),
                    if (order.scheduledAt != null)
                      Text(
                        'Scheduled: ' + order.scheduledAt!.toLocal().toString(),
                      ),
                    if (order.amountMinor != null && order.currency != null)
                      Text(
                        'Amount: ' +
                            order.amountMinor.toString() +
                            ' ' +
                            order.currency! +
                            ' minor units',
                      ),
                    if (order.status == 'accepted')
                      FilledButton(
                        onPressed: _busy
                            ? null
                            : order.assignmentId != null &&
                                  order.offerId != null
                            ? () => _queueStart(order)
                            : () => _transition(order, 'in_progress'),
                        child: Text(
                          order.assignmentId != null && order.offerId != null
                              ? 'Start work (sync intent)'
                              : 'Start work online',
                        ),
                      ),
                    if (order.status == 'in_progress')
                      FilledButton(
                        onPressed: _busy
                            ? null
                            : () => _transition(order, 'completed'),
                        child: const Text('Mark completed'),
                      ),
                    if (order.assignmentId != null &&
                        order.offerId != null) ...[
                      const Divider(),
                      TextField(
                        controller: _noteControllers.putIfAbsent(
                          order.id,
                          TextEditingController.new,
                        ),
                        minLines: 1,
                        maxLines: 3,
                        decoration: const InputDecoration(
                          labelText: 'Job note (no contact, credential or financial data)',
                        ),
                      ),
                      OutlinedButton(
                        onPressed: _busy ? null : () => _queueNote(order),
                        child: const Text('Queue note and sync'),
                      ),
                      TextField(
                        controller: _checklistControllers.putIfAbsent(
                          order.id,
                          TextEditingController.new,
                        ),
                        decoration: const InputDecoration(
                          labelText: 'Checklist item',
                        ),
                      ),
                      CheckboxListTile(
                        contentPadding: EdgeInsets.zero,
                        value: _checklistChecked[order.id] ?? false,
                        onChanged: _busy
                            ? null
                            : (value) => setState(
                                () => _checklistChecked[order.id] =
                                    value ?? false,
                              ),
                        title: const Text('Checklist item checked'),
                      ),
                      OutlinedButton(
                        onPressed: _busy ? null : () => _queueChecklist(order),
                        child: const Text('Queue checklist update and sync'),
                      ),
                    ] else
                      const Padding(
                        padding: EdgeInsets.only(top: 8),
                        child: Text(
                          'Offline capture is unavailable for this assignment until the API returns assignment_id and offer_id. Online transitions remain server-authoritative.',
                        ),
                      ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _offlineQueueView() {
    return RefreshIndicator(
      onRefresh: () => _run(_refreshWorkspace),
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          _messages(),
          if (_offlineQueueLocked)
            const ListTile(
              leading: Icon(Icons.lock_outline),
              title: Text('Offline queue locked to another account'),
              subtitle: Text(
                'Sign in with the identity that created the queued work. No commands are exposed or replayed under this account.',
              ),
            ),
          if (!_offlineQueueLocked) ...[
            Text(
              'Pending: ' +
                  _offlineStates.values
                      .where((state) => state == 'pending')
                      .length
                      .toString() +
                  '  ·  Conflicts: ' +
                  _offlineStates.values
                      .where((state) => state == 'conflict')
                      .length
                      .toString() +
                  '  ·  Rejected: ' +
                  _offlineStates.values
                      .where((state) => state == 'rejected')
                      .length
                      .toString() +
                  '  ·  Synced history: ' +
                  _offlineHistory.length.toString(),
            ),
            const SizedBox(height: 8),
            FilledButton(
              onPressed: _busy ? null : () => _run(_refreshWorkspace),
              child: const Text('Retry pending commands'),
            ),
            if (_offlineCommands.isEmpty && _offlineHistory.isEmpty)
              Semantics(
                container: true,
                liveRegion: true,
                child: ListTile(
                  title: Text('No offline commands'),
                  subtitle: Text(
                    'Permitted checklist updates, notes and start-work intents appear here after they are securely queued.',
                  ),
                ),
              ),
            for (final command in _offlineCommands)
              Card(
                child: ListTile(
                  title: Text(
                    _offlineCommandTitle(command.kind) +
                        ' · ' +
                        command.orderId,
                  ),
                  subtitle: Text(
                    'Sequence ' +
                        command.sequence.toString() +
                        ' · ' +
                        (_offlineStates[command.idempotencyKey] ?? 'pending') +
                        (_offlineCodes[command.idempotencyKey] == null
                            ? ''
                            : ' · ' + _offlineCodes[command.idempotencyKey]!),
                  ),
                  trailing:
                      (_offlineStates[command.idempotencyKey] == 'conflict' ||
                          _offlineStates[command.idempotencyKey] == 'rejected')
                      ? IconButton(
                          tooltip: 'Discard resolved command',
                          onPressed:
                              _busy ||
                                  _offlineCommands.any(
                                    (item) =>
                                        item.dependsOn ==
                                        command.idempotencyKey,
                                  )
                              ? null
                              : () => _discardOfflineCommand(
                                  command.idempotencyKey,
                                ),
                          icon: const Icon(Icons.delete_outline),
                        )
                      : null,
                ),
              ),
            if (_offlineHistory.isNotEmpty)
              const Padding(
                padding: EdgeInsets.only(top: 12, bottom: 4),
                child: Text(
                  'Recently synchronized',
                  style: TextStyle(fontWeight: FontWeight.bold),
                ),
              ),
            for (final item in _offlineHistory.reversed.take(20))
              ListTile(
                dense: true,
                leading: const Icon(Icons.cloud_done_outlined),
                title: Text(
                  _offlineCommandTitleFromString(item.kind) +
                      ' · ' +
                      item.orderId,
                ),
                subtitle: Text(
                  'Sequence ' +
                      item.sequence.toString() +
                      ' · server confirmed',
                ),
              ),
          ],
        ],
      ),
    );
  }

  String _offlineCommandTitle(ProfessionalOfflineCommandKind kind) {
    switch (kind) {
      case ProfessionalOfflineCommandKind.checklist:
        return 'Checklist';
      case ProfessionalOfflineCommandKind.note:
        return 'Job note';
      case ProfessionalOfflineCommandKind.statusIntent:
        return 'Start-work intent';
    }
  }

  String _offlineCommandTitleFromString(String kind) {
    switch (kind) {
      case 'checklist':
        return 'Checklist';
      case 'note':
        return 'Job note';
      case 'status_intent':
        return 'Start-work intent';
      default:
        return 'Offline command';
    }
  }

  Widget _profileView() {
    final profile = _profile!;
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        _messages(),
        Text(
          profile.displayName,
          style: Theme.of(context).textTheme.headlineSmall,
        ),
        Text('Profile: ' + (profile.active ? 'active' : 'inactive')),
        Text(
          profile.verifiedAt == null
              ? 'Verification pending'
              : 'Verified at ' + profile.verifiedAt!.toLocal().toString(),
        ),
        const SizedBox(height: 12),
        const Text(
          'Manage market enrollment, service areas and availability from the Management tab. Qualification and dispatch eligibility remain server-managed.',
        ),
      ],
    );
  }

  Widget _accountView() {
    return ListView(
      padding: const EdgeInsets.all(24),
      children: [
        _messages(),
        const Text(
          'Session credentials are stored in native encrypted storage. No professional work is queued offline by this client; PRO-003 owns offline command capture and replay.',
        ),
        const SizedBox(height: 16),
        OutlinedButton(
          onPressed: _busy ? null : _signOut,
          child: const Text('Sign out'),
        ),
      ],
    );
  }

  Widget _messages() {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (_error != null)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 8),
            child: Semantics(
              container: true,
              liveRegion: true,
              child: Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ),
          ),
        if (_notice != null)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 8),
            child: Semantics(
              container: true,
              liveRegion: true,
              child: Text(
                _notice!,
                style: TextStyle(color: Theme.of(context).colorScheme.primary),
              ),
            ),
          ),
        if (_busy)
          const LinearProgressIndicator(
            semanticsLabel: 'Updating professional workspace',
          ),
      ],
    );
  }
}
