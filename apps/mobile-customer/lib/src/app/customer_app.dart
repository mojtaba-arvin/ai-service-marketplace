// ignore_for_file: deprecated_member_use

import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';

import '../api/marketplace_api.dart';
import '../auth/auth_repository.dart';
import '../addresses/saved_address_repository.dart';
import '../addresses/saved_address_widgets.dart';
import '../catalog/catalog_repository.dart';
import '../orders/order_repository.dart';
import '../offline/offline_queue.dart';

class CustomerApp extends StatelessWidget {
  const CustomerApp({
    required this.auth,
    required this.catalog,
    required this.orders,
    required this.savedAddresses,
    super.key,
  });

  final AuthRepository auth;
  final CatalogRepository catalog;
  final OrderRepository orders;
  final SavedAddressStoreFactory savedAddresses;

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Marketplace',
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: const Color(0xFF245A73)),
        useMaterial3: true,
      ),
      home: FocusTraversalGroup(
        policy: ReadingOrderTraversalPolicy(),
        child: AuthenticationGate(
          auth: auth,
          catalog: catalog,
          orders: orders,
          savedAddresses: savedAddresses,
        ),
      ),
    );
  }
}

class AuthenticationGate extends StatefulWidget {
  const AuthenticationGate({
    required this.auth,
    required this.catalog,
    required this.orders,
    required this.savedAddresses,
    super.key,
  });

  final AuthRepository auth;
  final CatalogRepository catalog;
  final OrderRepository orders;
  final SavedAddressStoreFactory savedAddresses;

  @override
  State<AuthenticationGate> createState() => _AuthenticationGateState();
}

class _AuthenticationGateState extends State<AuthenticationGate> {
  bool _loading = true;
  bool _signedIn = false;
  bool _queueLocked = false;

  @override
  void initState() {
    super.initState();
    unawaited(_restoreSession());
  }

  Future<bool> _bindCurrentIdentity() async {
    final identity = await widget.auth.currentIdentity();
    final identityId = identity['identity_id'];
    if (identityId is! String || identityId.trim().isEmpty) {
      throw const FormatException(
        'The authenticated identity identifier is missing.',
      );
    }
    try {
      return await widget.orders.bindIdentity(identityId);
    } catch (_) {
      return false;
    }
  }

  Future<void> _restoreSession() async {
    try {
      if (await widget.auth.sessions.read() != null) {
        final queueBound = await _bindCurrentIdentity();
        _signedIn = true;
        _queueLocked = !queueBound;
      }
    } on ApiException {
      _signedIn = false;
    } catch (_) {
      _signedIn = false;
      _queueLocked = true;
    }
    if (mounted) setState(() => _loading = false);
  }

  Future<void> _handleSignedIn() async {
    final queueBound = await _bindCurrentIdentity();
    if (mounted) {
      setState(() {
        _signedIn = true;
        _queueLocked = !queueBound;
      });
    }
  }

  Future<void> _handleSignedOut() async {
    try {
      await widget.orders.unbindIdentity();
    } finally {
      if (mounted) {
        setState(() {
          _signedIn = false;
          _queueLocked = false;
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_loading) {
      return const Scaffold(
        body: Center(
          child: CircularProgressIndicator(
            semanticsLabel: 'Restoring customer session',
          ),
        ),
      );
    }
    if (!_signedIn) {
      return OtpSignInScreen(auth: widget.auth, onSignedIn: _handleSignedIn);
    }
    return CustomerHomeScreen(
      auth: widget.auth,
      catalog: widget.catalog,
      orders: widget.orders,
      savedAddresses: widget.savedAddresses,
      queueLocked: _queueLocked,
      onSignedOut: _handleSignedOut,
    );
  }
}

class OtpSignInScreen extends StatefulWidget {
  const OtpSignInScreen({
    required this.auth,
    required this.onSignedIn,
    super.key,
  });

  final AuthRepository auth;
  final Future<void> Function() onSignedIn;

  @override
  State<OtpSignInScreen> createState() => _OtpSignInScreenState();
}

class _OtpSignInScreenState extends State<OtpSignInScreen> {
  final _phone = TextEditingController();
  final _code = TextEditingController();
  String? _challengeId;
  String? _error;
  bool _busy = false;

  @override
  void dispose() {
    _phone.dispose();
    _code.dispose();
    super.dispose();
  }

  Future<void> _requestCode() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      _challengeId = await widget.auth.requestOtp(_phone.text);
      if (mounted) setState(() {});
    } catch (error) {
      if (mounted) {
        setState(() {
          _error = _errorMessage(error);
        });
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _verifyCode() async {
    final challenge = _challengeId;
    if (challenge == null) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await widget.auth.verifyOtp(challengeId: challenge, code: _code.text);
      if (mounted) await widget.onSignedIn();
    } catch (error) {
      if (mounted) setState(() => _error = _errorMessage(error));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final requesting = _challengeId == null;
    return Scaffold(
      appBar: AppBar(title: const Text('Sign in')),
      body: SafeArea(
        child: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(24),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 440),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  const Icon(Icons.home_repair_service_outlined, size: 56),
                  const SizedBox(height: 16),
                  Text(
                    requesting ? 'Welcome back' : 'Verify your phone',
                    style: Theme.of(context).textTheme.headlineSmall,
                    textAlign: TextAlign.center,
                  ),
                  const SizedBox(height: 8),
                  Text(
                    requesting
                        ? 'Enter your phone number to receive a one-time passcode.'
                        : 'Enter the one-time passcode sent by the configured delivery provider.',
                    textAlign: TextAlign.center,
                  ),
                  const SizedBox(height: 24),
                  if (requesting)
                    TextField(
                      controller: _phone,
                      keyboardType: TextInputType.phone,
                      autofillHints: const [AutofillHints.telephoneNumber],
                      decoration: const InputDecoration(
                        labelText: 'Phone number (E.164)',
                      ),
                    )
                  else
                    TextField(
                      controller: _code,
                      keyboardType: TextInputType.number,
                      autofillHints: const [AutofillHints.oneTimeCode],
                      decoration: const InputDecoration(
                        labelText: 'One-time passcode',
                      ),
                    ),
                  if (_error != null) ...[
                    const SizedBox(height: 12),
                    Semantics(
                      container: true,
                      liveRegion: true,
                      child: Text(
                        _error!,
                        style: TextStyle(
                          color: Theme.of(context).colorScheme.error,
                        ),
                      ),
                    ),
                  ],
                  const SizedBox(height: 20),
                  FilledButton(
                    onPressed: _busy
                        ? null
                        : (requesting ? _requestCode : _verifyCode),
                    child: _busy
                        ? const SizedBox(
                            width: 20,
                            height: 20,
                            child: CircularProgressIndicator(
                              strokeWidth: 2,
                              semanticsLabel: 'Processing verification request',
                            ),
                          )
                        : Text(
                            requesting ? 'Request code' : 'Verify and continue',
                          ),
                  ),
                  if (!requesting)
                    TextButton(
                      onPressed: _busy
                          ? null
                          : () => setState(() {
                              _challengeId = null;
                              _code.clear();
                              _error = null;
                            }),
                      child: const Text('Use a different phone number'),
                    ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class CustomerHomeScreen extends StatefulWidget {
  const CustomerHomeScreen({
    required this.auth,
    required this.catalog,
    required this.orders,
    required this.savedAddresses,
    required this.queueLocked,
    required this.onSignedOut,
    super.key,
  });

  final AuthRepository auth;
  final CatalogRepository catalog;
  final OrderRepository orders;
  final SavedAddressStoreFactory savedAddresses;
  final bool queueLocked;
  final Future<void> Function() onSignedOut;

  @override
  State<CustomerHomeScreen> createState() => _CustomerHomeScreenState();
}

class _CustomerHomeScreenState extends State<CustomerHomeScreen>
    with WidgetsBindingObserver {
  int _index = 0;
  int _syncEpoch = 0;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      unawaited(_syncPending());
    }
  }

  void _handleSessionExpired() {
    Navigator.of(context).popUntil((route) => route.isFirst);
    unawaited(widget.onSignedOut());
  }

  Future<void> _syncPending() async {
    if (widget.queueLocked) return;
    try {
      await widget.orders.syncPending();
      if (mounted) setState(() => _syncEpoch++);
    } catch (_) {
      // Pending work remains encrypted and will be retried on the next resume
      // or explicit order-history refresh.
    }
  }

  @override
  Widget build(BuildContext context) {
    final pages = [
      ServicesScreen(
        catalog: widget.catalog,
        orders: widget.orders,
        savedAddresses: widget.savedAddresses,
        onSessionExpired: _handleSessionExpired,
      ),
      OrdersScreen(
        orders: widget.orders,
        onSessionExpired: _handleSessionExpired,
        queueLocked: widget.queueLocked,
        reloadEpoch: _syncEpoch,
      ),
      AccountScreen(auth: widget.auth, onSignedOut: widget.onSignedOut),
    ];
    return Scaffold(
      body: IndexedStack(index: _index, children: pages),
      bottomNavigationBar: NavigationBar(
        selectedIndex: _index,
        onDestinationSelected: (index) => setState(() => _index = index),
        destinations: const [
          NavigationDestination(icon: Icon(Icons.search), label: 'Services'),
          NavigationDestination(
            icon: Icon(Icons.receipt_long),
            label: 'Orders',
          ),
          NavigationDestination(
            icon: Icon(Icons.person_outline),
            label: 'Account',
          ),
        ],
      ),
    );
  }
}

class ServicesScreen extends StatefulWidget {
  const ServicesScreen({
    required this.catalog,
    required this.orders,
    required this.savedAddresses,
    required this.onSessionExpired,
    super.key,
  });

  final CatalogRepository catalog;
  final OrderRepository orders;
  final SavedAddressStoreFactory savedAddresses;
  final VoidCallback onSessionExpired;

  @override
  State<ServicesScreen> createState() => _ServicesScreenState();
}

class _ServicesScreenState extends State<ServicesScreen> {
  late Future<CatalogSnapshot> _catalog;

  @override
  void initState() {
    super.initState();
    _catalog = widget.catalog.listVisibleServices();
  }

  void _retry() {
    final nextCatalog = widget.catalog.listVisibleServices();
    setState(() {
      _catalog = nextCatalog;
    });
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('Available services')),
      body: FutureBuilder<CatalogSnapshot>(
        future: _catalog,
        builder: (context, snapshot) {
          if (snapshot.connectionState != ConnectionState.done) {
            return const Center(
              child: CircularProgressIndicator(
                semanticsLabel: 'Loading available services',
              ),
            );
          }
          if (snapshot.hasError) {
            return _ErrorPanel(
              message: _errorMessage(snapshot.error!),
              onRetry: _retry,
            );
          }
          final catalog = snapshot.data!;
          if (catalog.items.isEmpty) {
            return Semantics(
              container: true,
              liveRegion: true,
              child: const Center(
                child: Text(
                  'No services are currently available in this market.',
                ),
              ),
            );
          }
          return ListView(
            padding: const EdgeInsets.all(16),
            children: [
              Text(
                'Market ' + catalog.market,
                style: Theme.of(context).textTheme.titleMedium,
              ),
              const SizedBox(height: 8),
              for (final item in catalog.items)
                Card(
                  child: ListTile(
                    title: Text(item.categoryName),
                    subtitle: Text(item.serviceCode),
                    trailing: Text(_money(item.amountMinor, item.currency)),
                    onTap: () => Navigator.of(context).push(
                      MaterialPageRoute<void>(
                        builder: (_) => OrderComposerScreen(
                          catalog: widget.catalog,
                          orders: widget.orders,
                          savedAddresses: widget.savedAddresses,
                          item: item,
                          market: catalog.market,
                          locale: catalog.locale,
                          onSessionExpired: widget.onSessionExpired,
                        ),
                      ),
                    ),
                  ),
                ),
            ],
          );
        },
      ),
    );
  }
}

class CustomerGeographySelector extends StatefulWidget {
  const CustomerGeographySelector({
    required this.catalog,
    required this.marketCode,
    required this.locale,
    required this.onChanged,
    required this.onSessionExpired,
    this.enabled = true,
    super.key,
  });

  final CatalogRepository catalog;
  final String marketCode;
  final String locale;
  final bool enabled;
  final void Function(String? region, String? city, String? area) onChanged;
  final VoidCallback onSessionExpired;

  @override
  State<CustomerGeographySelector> createState() =>
      _CustomerGeographySelectorState();
}

class _CustomerGeographySelectorState extends State<CustomerGeographySelector> {
  List<GeographyNode> _regions = const [];
  List<GeographyNode> _cities = const [];
  List<GeographyNode> _areas = const [];
  String? _regionCode;
  String? _cityCode;
  String? _areaCode;
  String? _error;
  bool _sessionExpired = false;
  bool _regionsLoading = false;
  bool _citiesLoading = false;
  bool _areasLoading = false;
  int _regionRequest = 0;
  int _cityRequest = 0;
  int _areaRequest = 0;

  @override
  void initState() {
    super.initState();
    unawaited(_loadRegions());
  }

  @override
  void didUpdateWidget(covariant CustomerGeographySelector oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.marketCode != widget.marketCode ||
        oldWidget.locale != widget.locale) {
      unawaited(_loadRegions());
    }
  }

  Future<void> _loadRegions() async {
    final request = ++_regionRequest;
    _cityRequest++;
    _areaRequest++;
    setState(() {
      _regions = const [];
      _cities = const [];
      _areas = const [];
      _regionCode = null;
      _cityCode = null;
      _areaCode = null;
      _regionsLoading = true;
      _citiesLoading = false;
      _areasLoading = false;
      _error = null;
      _sessionExpired = false;
    });
    try {
      final nodes = await widget.catalog.geographyChildren(
        marketCode: widget.marketCode,
        locale: widget.locale,
        expectedLevel: 'region',
      );
      if (!mounted || request != _regionRequest) return;
      setState(() => _regions = nodes);
    } catch (error) {
      if (!mounted || request != _regionRequest) return;
      setState(() {
        _sessionExpired = error is ApiException && error.isUnauthorized;
        _error = _locationErrorMessage(error);
      });
    } finally {
      if (mounted && request == _regionRequest) {
        setState(() => _regionsLoading = false);
      }
    }
  }

  Future<void> _selectRegion(String? value) async {
    _cityRequest++;
    _areaRequest++;
    setState(() {
      _regionCode = value;
      _cityCode = null;
      _areaCode = null;
      _cities = const [];
      _areas = const [];
      _citiesLoading = value != null;
      _areasLoading = false;
      _error = null;
      _sessionExpired = false;
    });
    widget.onChanged(value, null, null);
    if (value != null) await _loadCities(value);
  }

  Future<void> _loadCities(String regionCode) async {
    final request = ++_cityRequest;
    _areaRequest++;
    setState(() {
      _cities = const [];
      _areas = const [];
      _cityCode = null;
      _areaCode = null;
      _citiesLoading = true;
      _areasLoading = false;
      _error = null;
      _sessionExpired = false;
    });
    try {
      final nodes = await widget.catalog.geographyChildren(
        marketCode: widget.marketCode,
        locale: widget.locale,
        parentCode: regionCode,
        expectedLevel: 'city',
      );
      if (!mounted || request != _cityRequest || _regionCode != regionCode) {
        return;
      }
      setState(() => _cities = nodes);
    } catch (error) {
      if (!mounted || request != _cityRequest || _regionCode != regionCode) {
        return;
      }
      setState(() {
        _sessionExpired = error is ApiException && error.isUnauthorized;
        _error = _locationErrorMessage(error);
      });
    } finally {
      if (mounted && request == _cityRequest) {
        setState(() => _citiesLoading = false);
      }
    }
  }

  Future<void> _selectCity(String? value) async {
    _areaRequest++;
    setState(() {
      _cityCode = value;
      _areaCode = null;
      _areas = const [];
      _areasLoading = value != null;
      _error = null;
      _sessionExpired = false;
    });
    widget.onChanged(_regionCode, value, null);
    if (value != null) await _loadAreas(value);
  }

  Future<void> _loadAreas(String cityCode) async {
    final request = ++_areaRequest;
    setState(() {
      _areas = const [];
      _areaCode = null;
      _areasLoading = true;
      _error = null;
      _sessionExpired = false;
    });
    try {
      final nodes = await widget.catalog.geographyChildren(
        marketCode: widget.marketCode,
        locale: widget.locale,
        parentCode: cityCode,
        expectedLevel: 'area',
      );
      if (!mounted || request != _areaRequest || _cityCode != cityCode) {
        return;
      }
      setState(() => _areas = nodes);
    } catch (error) {
      if (!mounted || request != _areaRequest || _cityCode != cityCode) {
        return;
      }
      setState(() {
        _sessionExpired = error is ApiException && error.isUnauthorized;
        _error = _locationErrorMessage(error);
      });
    } finally {
      if (mounted && request == _areaRequest) {
        setState(() => _areasLoading = false);
      }
    }
  }

  void _selectArea(String? value) {
    setState(() {
      _areaCode = value;
      _error = null;
      _sessionExpired = false;
    });
    widget.onChanged(_regionCode, _cityCode, value);
  }

  Future<void> _retry() async {
    if (_regionCode == null) {
      await _loadRegions();
    } else if (_cityCode == null) {
      await _loadCities(_regionCode!);
    } else {
      await _loadAreas(_cityCode!);
    }
  }

  String _locationErrorMessage(Object error) {
    if (error is ApiException && error.isUnauthorized) {
      return 'Your session expired. Sign in again to load service locations.';
    }
    if (error is ApiException && error.statusCode == 503) {
      return 'Location data is unavailable for this market. Try again later.';
    }
    return 'Could not load market locations. Check your connection and retry.';
  }

  @override
  Widget build(BuildContext context) {
    final loading = _regionsLoading || _citiesLoading || _areasLoading;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (loading)
          const LinearProgressIndicator(
            semanticsLabel: 'Loading market locations',
          ),
        DropdownButtonFormField<String>(
          key: const ValueKey('customer-region-dropdown'),
          value: _regionCode,
          decoration: const InputDecoration(labelText: 'Region'),
          items: _regions
              .map(
                (node) =>
                    DropdownMenuItem(value: node.code, child: Text(node.label)),
              )
              .toList(growable: false),
          onChanged: widget.enabled && !_regionsLoading && _regions.isNotEmpty
              ? _selectRegion
              : null,
          validator: (value) =>
              value == null ? 'Select a region from the market catalog.' : null,
        ),
        const SizedBox(height: 12),
        DropdownButtonFormField<String>(
          key: const ValueKey('customer-city-dropdown'),
          value: _cityCode,
          decoration: const InputDecoration(labelText: 'City'),
          items: _cities
              .map(
                (node) =>
                    DropdownMenuItem(value: node.code, child: Text(node.label)),
              )
              .toList(growable: false),
          onChanged:
              widget.enabled &&
                  _regionCode != null &&
                  !_citiesLoading &&
                  _cities.isNotEmpty
              ? _selectCity
              : null,
          validator: (value) => _regionCode != null && value == null
              ? 'Select a city from the market catalog.'
              : null,
        ),
        const SizedBox(height: 12),
        DropdownButtonFormField<String>(
          key: const ValueKey('customer-area-dropdown'),
          value: _areaCode,
          decoration: const InputDecoration(labelText: 'Area'),
          items: _areas
              .map(
                (node) =>
                    DropdownMenuItem(value: node.code, child: Text(node.label)),
              )
              .toList(growable: false),
          onChanged:
              widget.enabled &&
                  _cityCode != null &&
                  !_areasLoading &&
                  _areas.isNotEmpty
              ? _selectArea
              : null,
          validator: (value) => _cityCode != null && value == null
              ? 'Select an area from the market catalog.'
              : null,
        ),
        if (!_regionsLoading && _regions.isEmpty && _error == null)
          Semantics(
            container: true,
            liveRegion: true,
            child: Padding(
              padding: EdgeInsets.only(top: 8),
              child: Text('No regions are configured for this market.'),
            ),
          ),
        if (_regionCode != null &&
            !_citiesLoading &&
            _cities.isEmpty &&
            _error == null)
          Semantics(
            container: true,
            liveRegion: true,
            child: Padding(
              padding: EdgeInsets.only(top: 8),
              child: Text('No cities are available for this region.'),
            ),
          ),
        if (_cityCode != null &&
            !_areasLoading &&
            _areas.isEmpty &&
            _error == null)
          Semantics(
            container: true,
            liveRegion: true,
            child: Padding(
              padding: EdgeInsets.only(top: 8),
              child: Text('No areas are available for this city.'),
            ),
          ),
        if (_error != null) ...[
          const SizedBox(height: 8),
          Semantics(
            container: true,
            liveRegion: true,
            child: Text(
              _error!,
              style: TextStyle(color: Theme.of(context).colorScheme.error),
            ),
          ),
          if (_sessionExpired)
            TextButton(
              onPressed: widget.enabled ? widget.onSessionExpired : null,
              child: const Text('Sign in again'),
            )
          else
            TextButton(
              onPressed: widget.enabled ? _retry : null,
              child: const Text('Retry locations'),
            ),
        ],
      ],
    );
  }
}

class OrderComposerScreen extends StatefulWidget {
  const OrderComposerScreen({
    required this.catalog,
    required this.orders,
    required this.savedAddresses,
    required this.item,
    required this.market,
    required this.locale,
    required this.onSessionExpired,
    super.key,
  });

  final CatalogRepository catalog;
  final OrderRepository orders;
  final SavedAddressStoreFactory savedAddresses;
  final CatalogItem item;
  final String market;
  final String locale;
  final VoidCallback onSessionExpired;

  @override
  State<OrderComposerScreen> createState() => _OrderComposerScreenState();
}

class _OrderComposerScreenState extends State<OrderComposerScreen> {
  final _formKey = GlobalKey<FormState>();
  String? _regionCode;
  String? _cityCode;
  String? _areaCode;
  String? _selectedAddressId;
  late SavedAddressStore _savedAddressStore;
  final Map<String, dynamic> _answers = {};
  late Future<PublishedServiceForm?> _form;
  DateTime _scheduledAt = DateTime.now().add(const Duration(hours: 2));
  late final String _idempotencyKey;
  bool _busy = false;
  bool _sessionExpired = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _idempotencyKey = widget.orders.newIdempotencyKey();
    _savedAddressStore = widget.savedAddresses(
      marketCode: widget.market,
      locale: widget.locale,
    );
    _form = widget.catalog.publishedForm(
      menuId: widget.item.menuId,
      market: widget.market,
      locale: widget.locale,
    );
  }

  @override
  void didUpdateWidget(covariant OrderComposerScreen oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.market != widget.market ||
        oldWidget.locale != widget.locale) {
      _regionCode = null;
      _cityCode = null;
      _areaCode = null;
      _selectedAddressId = null;
      _savedAddressStore = widget.savedAddresses(
        marketCode: widget.market,
        locale: widget.locale,
      );
    }
  }

  Future<void> _chooseSchedule() async {
    final now = DateTime.now();
    final date = await showDatePicker(
      context: context,
      initialDate: _scheduledAt,
      firstDate: now,
      lastDate: now.add(const Duration(days: 90)),
    );
    if (date == null || !mounted) return;
    final time = await showTimePicker(
      context: context,
      initialTime: TimeOfDay.fromDateTime(_scheduledAt),
    );
    if (time == null || !mounted) return;
    setState(
      () => _scheduledAt = DateTime(
        date.year,
        date.month,
        date.day,
        time.hour,
        time.minute,
      ),
    );
  }

  Future<void> _submit() async {
    if (!_formKey.currentState!.validate()) return;
    if (_scheduledAt.isBefore(
      DateTime.now().add(const Duration(minutes: 30)),
    )) {
      setState(() => _error = 'Choose a time at least 30 minutes from now.');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final form = await _form;
      if (form != null) _pruneAnswers(form.schema, _answers, _answers);
      final order = await widget.orders.createScheduled(
        menuId: widget.item.menuId,
        scheduledAt: _scheduledAt,
        countryCode: widget.market,
        regionCode: _regionCode!,
        cityCode: _cityCode!,
        areaCode: _areaCode!,
        savedAddressId: _selectedAddressId,
        answers: form == null ? null : Map<String, dynamic>.from(_answers),
        idempotencyKey: _idempotencyKey,
      );
      if (!mounted) return;
      if (order['queued'] == true) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text(
              'Saved securely for sync. This is not a confirmed order yet.',
            ),
          ),
        );
        Navigator.of(context).pop();
        return;
      }
      final id = order['id'];
      if (id is String && id.isNotEmpty) {
        await Navigator.of(context).pushReplacement(
          MaterialPageRoute<void>(
            builder: (_) => OrderDetailScreen(
              orderId: id,
              orders: widget.orders,
              onSessionExpired: widget.onSessionExpired,
            ),
          ),
        );
      } else {
        Navigator.of(context).pop();
      }
    } catch (error) {
      if (mounted) {
        setState(() {
          _sessionExpired = error is ApiException && error.isUnauthorized;
          _error = _errorMessage(error);
        });
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('Schedule service')),
      body: FutureBuilder<PublishedServiceForm?>(
        future: _form,
        builder: (context, snapshot) {
          if (snapshot.connectionState != ConnectionState.done) {
            return const Center(
              child: CircularProgressIndicator(
                semanticsLabel: 'Loading service questions',
              ),
            );
          }
          if (snapshot.hasError) {
            return _ErrorPanel(
              message: _errorMessage(snapshot.error!),
              onRetry: () => setState(() {
                _form = widget.catalog.publishedForm(
                  menuId: widget.item.menuId,
                  market: widget.market,
                  locale: widget.locale,
                );
              }),
            );
          }
          final form = snapshot.data;
          return Form(
            key: _formKey,
            child: ListView(
              padding: const EdgeInsets.all(16),
              children: [
                Text(
                  widget.item.categoryName,
                  style: Theme.of(context).textTheme.headlineSmall,
                ),
                const SizedBox(height: 8),
                Text(
                  'Current published price: ' +
                      _money(widget.item.amountMinor, widget.item.currency),
                ),
                const SizedBox(height: 16),
                OutlinedButton.icon(
                  onPressed: _chooseSchedule,
                  icon: const Icon(Icons.calendar_month),
                  label: Text(
                    'Scheduled: ' + _scheduledAt.toLocal().toString(),
                  ),
                ),
                const SizedBox(height: 16),
                CustomerGeographySelector(
                  catalog: widget.catalog,
                  marketCode: widget.market,
                  locale: widget.locale,
                  enabled: !_busy,
                  onSessionExpired: widget.onSessionExpired,
                  onChanged: (region, city, area) {
                    setState(() {
                      _regionCode = region;
                      _cityCode = city;
                      _areaCode = area;
                    });
                  },
                ),
                const SizedBox(height: 16),
                Text(
                  'Saved address (optional)',
                  style: Theme.of(context).textTheme.titleMedium,
                ),
                const SizedBox(height: 8),
                IgnorePointer(
                  ignoring: _busy,
                  child: SavedAddressPicker(
                    repository: _savedAddressStore,
                    countryCode: widget.market,
                    selectedAddressId: _selectedAddressId,
                    onChanged: (addressId) =>
                        setState(() => _selectedAddressId = addressId),
                  ),
                ),
                if (form != null) ...[
                  const SizedBox(height: 20),
                  Text(
                    'Service questions',
                    style: Theme.of(context).textTheme.titleLarge,
                  ),
                  const SizedBox(height: 8),
                  _QuestionFields(
                    schema: form.schema,
                    answers: _answers,
                    onChanged: () => setState(() {}),
                  ),
                ],
                if (_error != null) ...[
                  const SizedBox(height: 12),
                  Semantics(
                    container: true,
                    liveRegion: true,
                    child: Text(
                      _error!,
                      style: TextStyle(
                        color: Theme.of(context).colorScheme.error,
                      ),
                    ),
                  ),
                  if (_sessionExpired)
                    TextButton(
                      onPressed: widget.onSessionExpired,
                      child: const Text('Sign in again'),
                    ),
                ],
                const SizedBox(height: 20),
                FilledButton(
                  onPressed: _busy ? null : _submit,
                  child: _busy
                      ? const SizedBox(
                          width: 20,
                          height: 20,
                          child: CircularProgressIndicator(
                            strokeWidth: 2,
                            semanticsLabel: 'Creating scheduled order',
                          ),
                        )
                      : const Text('Create scheduled order'),
                ),
              ],
            ),
          );
        },
      ),
    );
  }
}

class _QuestionFields extends StatefulWidget {
  const _QuestionFields({
    required this.schema,
    required this.answers,
    required this.onChanged,
  });

  final Map<String, dynamic> schema;
  final Map<String, dynamic> answers;
  final VoidCallback onChanged;

  @override
  State<_QuestionFields> createState() => _QuestionFieldsState();
}

class _QuestionFieldsState extends State<_QuestionFields> {
  @override
  void initState() {
    super.initState();
    _initializeRequiredValues(widget.schema, widget.answers, widget.answers);
  }

  @override
  void didUpdateWidget(covariant _QuestionFields oldWidget) {
    super.didUpdateWidget(oldWidget);
    _initializeRequiredValues(widget.schema, widget.answers, widget.answers);
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: _renderProperties(
        widget.schema,
        widget.answers,
        widget.answers,
        onChanged: widget.onChanged,
      ),
    );
  }

  List<Widget> _renderProperties(
    Map<String, dynamic> objectSchema,
    Map<String, dynamic> values,
    Map<String, dynamic> rootAnswers, {
    required VoidCallback onChanged,
  }) {
    final properties = objectSchema['properties'];
    if (properties is! Map<String, dynamic>) {
      return const [
        Text('This questionnaire object has no supported properties.'),
      ];
    }
    final requiredFields = objectSchema['required'] is List<Object?>
        ? (objectSchema['required'] as List<Object?>)
              .whereType<String>()
              .toSet()
        : <String>{};
    final fields = <Widget>[];
    for (final entry in properties.entries) {
      final rawSchema = entry.value;
      if (rawSchema is! Map<String, dynamic>) continue;
      if (!_isVisible(rawSchema, rootAnswers)) continue;
      final required =
          requiredFields.contains(entry.key) ||
          _conditionIsTrue(rawSchema['requiredWhen'], rootAnswers);
      fields.add(
        _renderField(
          name: entry.key,
          schema: rawSchema,
          values: values,
          rootAnswers: rootAnswers,
          required: required,
          onChanged: onChanged,
        ),
      );
    }
    return fields;
  }

  Widget _renderField({
    required String name,
    required Map<String, dynamic> schema,
    required Map<String, dynamic> values,
    required Map<String, dynamic> rootAnswers,
    required bool required,
    required VoidCallback onChanged,
  }) {
    final title = schema['title'] is String ? schema['title'] as String : name;
    final type = schema['type'];
    final current = values[name];

    if (type == 'object') {
      final nested = current is Map<String, dynamic>
          ? current
          : <String, dynamic>{};
      _initializeRequiredValues(schema, nested, rootAnswers);
      if (required || nested.isNotEmpty) values[name] = nested;
      final children = _renderProperties(
        schema,
        nested,
        rootAnswers,
        onChanged: () {
          values[name] = nested;
          onChanged();
        },
      );
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(title, style: Theme.of(context).textTheme.titleMedium),
            ...children,
          ],
        ),
      );
    }

    if (type == 'array') {
      return _renderArray(
        name: name,
        title: title,
        schema: schema,
        values: values,
        rootAnswers: rootAnswers,
        required: required,
        onChanged: onChanged,
      );
    }

    return _renderScalar(
      name: name,
      title: title,
      schema: schema,
      values: values,
      current: current,
      required: required,
      onChanged: onChanged,
    );
  }

  Widget _renderArray({
    required String name,
    required String title,
    required Map<String, dynamic> schema,
    required Map<String, dynamic> values,
    required Map<String, dynamic> rootAnswers,
    required bool required,
    required VoidCallback onChanged,
  }) {
    final itemSchema = schema['items'];
    if (itemSchema is! Map<String, dynamic>) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Text('$title: this array has no supported item schema.'),
      );
    }
    final rawItems = values[name];
    final initialItems = rawItems is List<Object?> ? rawItems : <Object?>[];
    final minItems = schema['minItems'] is int ? schema['minItems'] as int : 0;
    final maxItems = schema['maxItems'] is int
        ? schema['maxItems'] as int
        : 100;

    return FormField<List<Object?>>(
      key: ValueKey<String>('array:$name'),
      initialValue: initialItems,
      validator: (items) {
        final count = items?.length ?? 0;
        if (required && items == null) return 'Required';
        if (count < minItems) return 'Add at least $minItems item(s).';
        if (count > maxItems) return 'Use no more than $maxItems item(s).';
        return null;
      },
      builder: (state) {
        final items = state.value ?? initialItems;
        return Padding(
          padding: const EdgeInsets.symmetric(vertical: 8),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(title, style: Theme.of(context).textTheme.titleMedium),
              for (var index = 0; index < items.length; index++)
                _renderArrayItem(
                  name: name,
                  index: index,
                  itemSchema: itemSchema,
                  items: items,
                  values: values,
                  rootAnswers: rootAnswers,
                  state: state,
                  onChanged: onChanged,
                  minItems: minItems,
                ),
              Align(
                alignment: Alignment.centerLeft,
                child: TextButton.icon(
                  onPressed: items.length >= maxItems
                      ? null
                      : () {
                          final next = List<Object?>.from(items)
                            ..add(_defaultArrayItem(itemSchema));
                          values[name] = next;
                          state.didChange(next);
                          onChanged();
                        },
                  icon: const Icon(Icons.add),
                  label: const Text('Add item'),
                ),
              ),
              if (state.errorText != null)
                Text(
                  state.errorText!,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
                ),
            ],
          ),
        );
      },
    );
  }

  Widget _renderArrayItem({
    required String name,
    required int index,
    required Map<String, dynamic> itemSchema,
    required List<Object?> items,
    required Map<String, dynamic> values,
    required Map<String, dynamic> rootAnswers,
    required FormFieldState<List<Object?>> state,
    required VoidCallback onChanged,
    required int minItems,
  }) {
    final type = itemSchema['type'];
    final item = items[index];
    if (type == 'object') {
      final itemValues = item is Map<String, dynamic>
          ? item
          : <String, dynamic>{};
      _initializeRequiredValues(itemSchema, itemValues, rootAnswers);
      return Card(
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(child: Text('Item ${index + 1}')),
                  IconButton(
                    tooltip: 'Remove item',
                    onPressed: items.length <= minItems
                        ? null
                        : () {
                            final next = List<Object?>.from(items)
                              ..removeAt(index);
                            values[name] = next;
                            state.didChange(next);
                            onChanged();
                          },
                    icon: const Icon(Icons.delete_outline),
                  ),
                ],
              ),
              ..._renderProperties(
                itemSchema,
                itemValues,
                rootAnswers,
                onChanged: () {
                  final next = List<Object?>.from(items);
                  next[index] = itemValues;
                  values[name] = next;
                  state.didChange(next);
                  onChanged();
                },
              ),
            ],
          ),
        ),
      );
    }

    final holder = <String, dynamic>{'value': item};
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(
          child: _renderScalar(
            name: 'value',
            title: 'Item ${index + 1}',
            schema: itemSchema,
            values: holder,
            current: item,
            required: true,
            onChanged: () {
              final next = List<Object?>.from(items);
              next[index] = holder['value'];
              values[name] = next;
              state.didChange(next);
              onChanged();
            },
          ),
        ),
        IconButton(
          tooltip: 'Remove item',
          onPressed: items.length <= minItems
              ? null
              : () {
                  final next = List<Object?>.from(items)..removeAt(index);
                  values[name] = next;
                  state.didChange(next);
                  onChanged();
                },
          icon: const Icon(Icons.delete_outline),
        ),
      ],
    );
  }

  Widget _renderScalar({
    required String name,
    required String title,
    required Map<String, dynamic> schema,
    required Map<String, dynamic> values,
    required Object? current,
    required bool required,
    required VoidCallback onChanged,
  }) {
    final enumValues = schema['enum'];
    if (enumValues is List<Object?> && enumValues.isNotEmpty) {
      final choices = enumValues.whereType<Object>().toList(growable: false);
      final selected = choices.contains(current) ? current : null;
      return DropdownButtonFormField<Object?>(
        key: ValueKey<String>('enum:$name:$title'),
        initialValue: selected,
        decoration: InputDecoration(labelText: title),
        items: [
          if (!required)
            const DropdownMenuItem<Object?>(
              value: null,
              child: Text('Not selected'),
            ),
          for (final value in choices)
            DropdownMenuItem<Object?>(
              value: value,
              child: Text(value.toString()),
            ),
        ],
        validator: required
            ? (value) => value == null ? 'Required' : null
            : null,
        onChanged: (value) {
          if (value == null) {
            values.remove(name);
          } else {
            values[name] = value;
          }
          onChanged();
        },
      );
    }

    final type = schema['type'];
    if (type == 'boolean') {
      return SwitchListTile(
        contentPadding: EdgeInsets.zero,
        title: Text(title),
        value: current == true,
        onChanged: (value) {
          values[name] = value;
          onChanged();
        },
      );
    }

    if (type == 'string' || type == 'integer' || type == 'number') {
      final numeric = type == 'integer' || type == 'number';
      return TextFormField(
        key: ValueKey<String>('text:$name:$title'),
        initialValue: current?.toString() ?? '',
        keyboardType: numeric
            ? const TextInputType.numberWithOptions(decimal: true)
            : TextInputType.text,
        decoration: InputDecoration(labelText: title),
        validator: (value) => _validateScalar(value, schema, required),
        onChanged: (value) {
          final text = value.trim();
          if (text.isEmpty) {
            values.remove(name);
          } else if (type == 'integer') {
            final parsed = int.tryParse(text);
            if (parsed != null) values[name] = parsed;
          } else if (type == 'number') {
            final parsed = double.tryParse(text);
            if (parsed != null) values[name] = parsed;
          } else {
            values[name] = value;
          }
          onChanged();
        },
      );
    }

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: Text(
        '$title: this field type is not supported by this client version.',
      ),
    );
  }
}

void _initializeRequiredValues(
  Map<String, dynamic> schema,
  Map<String, dynamic> values,
  Map<String, dynamic> rootAnswers,
) {
  final properties = schema['properties'];
  if (properties is! Map<String, dynamic>) return;
  final requiredFields = schema['required'] is List<Object?>
      ? (schema['required'] as List<Object?>).whereType<String>().toSet()
      : <String>{};
  for (final entry in properties.entries) {
    final fieldSchema = entry.value;
    if (fieldSchema is! Map<String, dynamic>) continue;
    if (!_isVisible(fieldSchema, rootAnswers)) continue;
    final isRequired =
        requiredFields.contains(entry.key) ||
        _conditionIsTrue(fieldSchema['requiredWhen'], rootAnswers);
    final type = fieldSchema['type'];
    if (isRequired && !values.containsKey(entry.key)) {
      if (type == 'boolean') values[entry.key] = false;
      if (type == 'object') values[entry.key] = <String, dynamic>{};
      if (type == 'array') values[entry.key] = <Object?>[];
    }
    final current = values[entry.key];
    if (type == 'object' && current is Map<String, dynamic>) {
      _initializeRequiredValues(fieldSchema, current, rootAnswers);
    }
    if (type == 'array' && current is List<Object?>) {
      final items = fieldSchema['items'];
      if (items is Map<String, dynamic> && items['type'] == 'object') {
        for (final item in current) {
          if (item is Map<String, dynamic>) {
            _initializeRequiredValues(items, item, rootAnswers);
          }
        }
      }
    }
  }
}

void _pruneAnswers(
  Map<String, dynamic> schema,
  Map<String, dynamic> values,
  Map<String, dynamic> rootAnswers,
) {
  final properties = schema['properties'];
  if (properties is! Map<String, dynamic>) return;
  for (final entry in properties.entries) {
    final fieldSchema = entry.value;
    if (fieldSchema is! Map<String, dynamic>) continue;
    if (!_isVisible(fieldSchema, rootAnswers)) {
      values.remove(entry.key);
      continue;
    }
    final current = values[entry.key];
    if (fieldSchema['type'] == 'object' && current is Map<String, dynamic>) {
      _pruneAnswers(fieldSchema, current, rootAnswers);
    }
    if (fieldSchema['type'] == 'array' && current is List<Object?>) {
      final items = fieldSchema['items'];
      if (items is Map<String, dynamic> && items['type'] == 'object') {
        for (final item in current) {
          if (item is Map<String, dynamic>)
            _pruneAnswers(items, item, rootAnswers);
        }
      }
    }
  }
}

bool _isVisible(Map<String, dynamic> schema, Map<String, dynamic> rootAnswers) {
  final condition = schema['visibleWhen'];
  return condition == null || _conditionIsTrue(condition, rootAnswers);
}

bool _conditionIsTrue(Object? raw, Map<String, dynamic> rootAnswers) {
  if (raw is! Map<String, dynamic>) return false;
  if (raw.containsKey('field')) {
    final field = raw['field'];
    if (field is! String || !rootAnswers.containsKey(field)) return false;
    final source = rootAnswers[field];
    final value = raw['value'];
    switch (raw['op']) {
      case 'eq':
        return source == value;
      case 'ne':
        return source != value;
      case 'in':
        return value is List<Object?> && value.contains(source);
      case 'not_in':
        return value is List<Object?> && !value.contains(source);
      default:
        return false;
    }
  }
  if (raw.containsKey('all')) {
    final children = raw['all'];
    return children is List<Object?> &&
        children.isNotEmpty &&
        children.every((child) => _conditionIsTrue(child, rootAnswers));
  }
  if (raw.containsKey('any')) {
    final children = raw['any'];
    return children is List<Object?> &&
        children.isNotEmpty &&
        children.any((child) => _conditionIsTrue(child, rootAnswers));
  }
  if (raw.containsKey('not')) {
    return !_conditionIsTrue(raw['not'], rootAnswers);
  }
  return false;
}

String? _validateScalar(
  String? raw,
  Map<String, dynamic> schema,
  bool required,
) {
  final value = raw?.trim() ?? '';
  if (value.isEmpty) return required ? 'Required' : null;
  final type = schema['type'];
  if (type == 'string') {
    final minLength = schema['minLength'] is int
        ? schema['minLength'] as int
        : null;
    final maxLength = schema['maxLength'] is int
        ? schema['maxLength'] as int
        : null;
    if (minLength != null && value.length < minLength)
      return 'Use at least $minLength characters';
    if (maxLength != null && value.length > maxLength)
      return 'Use no more than $maxLength characters';
  } else if (type == 'integer') {
    final parsed = int.tryParse(value);
    if (parsed == null) return 'Enter a whole number';
    final minimum = schema['minimum'];
    final maximum = schema['maximum'];
    if (minimum is num && parsed < minimum) return 'Minimum value is $minimum';
    if (maximum is num && parsed > maximum) return 'Maximum value is $maximum';
  } else if (type == 'number') {
    final parsed = double.tryParse(value);
    if (parsed == null) return 'Enter a number';
    final minimum = schema['minimum'];
    final maximum = schema['maximum'];
    if (minimum is num && parsed < minimum) return 'Minimum value is $minimum';
    if (maximum is num && parsed > maximum) return 'Maximum value is $maximum';
  }
  return null;
}

Object? _defaultArrayItem(Map<String, dynamic> schema) {
  switch (schema['type']) {
    case 'string':
      return '';
    case 'integer':
      return 0;
    case 'number':
      return 0.0;
    case 'boolean':
      return false;
    case 'object':
      return <String, dynamic>{};
    default:
      return null;
  }
}

class _OrdersData {
  const _OrdersData({
    required this.history,
    required this.pending,
    required this.online,
  });

  final OrderHistoryPage history;
  final List<PendingMutation> pending;
  final bool online;
}

class OrdersScreen extends StatefulWidget {
  const OrdersScreen({
    required this.orders,
    required this.onSessionExpired,
    this.queueLocked = false,
    this.reloadEpoch = 0,
    super.key,
  });

  final OrderRepository orders;
  final VoidCallback onSessionExpired;
  final bool queueLocked;
  final int reloadEpoch;

  @override
  State<OrdersScreen> createState() => _OrdersScreenState();
}

class _OrdersScreenState extends State<OrdersScreen> {
  late Future<_OrdersData> _data;

  @override
  void initState() {
    super.initState();
    _data = _load();
  }

  @override
  void didUpdateWidget(covariant OrdersScreen oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.reloadEpoch != widget.reloadEpoch) {
      _data = _load();
    }
  }

  Future<_OrdersData> _load() async {
    if (!widget.queueLocked) await widget.orders.syncPending();
    var online = true;
    var history = const OrderHistoryPage(
      items: <OrderSummary>[],
      hasMore: false,
    );
    try {
      history = await widget.orders.history();
    } on SocketException {
      online = false;
    } on TimeoutException {
      online = false;
    } on HttpException {
      online = false;
    }
    final pending = widget.queueLocked
        ? const <PendingMutation>[]
        : await widget.orders.pendingMutations();
    return _OrdersData(history: history, pending: pending, online: online);
  }

  Future<void> _reload() async {
    final next = _load();
    setState(() {
      _data = next;
    });
    await next;
  }

  Future<void> _discard(PendingMutation item) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: const Text('Discard queued order?'),
        content: const Text(
          'This removes the unconfirmed local request. It cannot be recovered.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: const Text('Keep'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(dialogContext).pop(true),
            child: const Text('Discard'),
          ),
        ],
      ),
    );
    if (confirmed == true) {
      await widget.orders.discardPending(item.idempotencyKey);
      if (mounted) await _reload();
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('Your orders')),
      body: FutureBuilder<_OrdersData>(
        future: _data,
        builder: (context, snapshot) {
          if (snapshot.connectionState != ConnectionState.done) {
            return const Center(
              child: CircularProgressIndicator(
                semanticsLabel: 'Loading your orders',
              ),
            );
          }
          if (snapshot.hasError) {
            final expired =
                snapshot.error is ApiException &&
                (snapshot.error as ApiException).isUnauthorized;
            return _ErrorPanel(
              message: _errorMessage(snapshot.error!),
              actionLabel: expired ? 'Sign in again' : 'Retry',
              onRetry: expired
                  ? widget.onSessionExpired
                  : () {
                      setState(() {
                        _data = _load();
                      });
                    },
            );
          }
          final data = snapshot.data!;
          return RefreshIndicator(
            onRefresh: _reload,
            child: ListView(
              physics: const AlwaysScrollableScrollPhysics(),
              padding: const EdgeInsets.all(16),
              children: [
                if (widget.queueLocked)
                  const Card(
                    child: ListTile(
                      leading: Icon(Icons.lock_outline),
                      title: Text('Pending requests are locked'),
                      subtitle: Text(
                        'These encrypted requests belong to another account or could not be verified. Sign in with the account that created them before syncing or discarding them.',
                      ),
                    ),
                  ),
                if (!data.online)
                  const Card(
                    child: ListTile(
                      leading: Icon(Icons.cloud_off_outlined),
                      title: Text('Offline'),
                      subtitle: Text(
                        'Order history is unavailable. Encrypted pending requests remain on this device.',
                      ),
                    ),
                  ),
                if (data.pending.isNotEmpty) ...[
                  Text(
                    'Pending submissions',
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                  const SizedBox(height: 8),
                  for (final item in data.pending)
                    Card(
                      child: ListTile(
                        leading: Icon(
                          item.conflict
                              ? Icons.warning_amber
                              : Icons.cloud_upload_outlined,
                        ),
                        title: Text(
                          item.conflict ? 'Needs review' : 'Pending sync',
                        ),
                        subtitle: Text(
                          item.conflict
                              ? 'The server rejected this stale or invalid request. Review it and create a new order.'
                              : 'Not confirmed yet. The same idempotency key will be retried when the app reconnects.',
                        ),
                        trailing: item.conflict
                            ? TextButton(
                                onPressed: () => _discard(item),
                                child: const Text('Discard'),
                              )
                            : const Text('Queued'),
                      ),
                    ),
                ],
                const SizedBox(height: 12),
                Text(
                  'Confirmed orders',
                  style: Theme.of(context).textTheme.titleMedium,
                ),
                if (data.history.items.isEmpty)
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 24),
                    child: Semantics(
                      container: true,
                      liveRegion: true,
                      child: Text(
                        data.online ? 'You have no confirmed orders yet.' : 'No confirmed orders can be loaded while offline.',
                        textAlign: TextAlign.center,
                      ),
                    ),
                  ),
                for (final order in data.history.items)
                  Card(
                    child: ListTile(
                      title: Text('Order ' + order.id),
                      subtitle: Text(
                        order.status +
                            ' · ' +
                            (order.scheduledAt?.toLocal().toString() ??
                                'Schedule pending'),
                      ),
                      trailing: Text(_money(order.amountMinor, order.currency)),
                      onTap: () => Navigator.of(context).push(
                        MaterialPageRoute<void>(
                          builder: (_) => OrderDetailScreen(
                            orderId: order.id,
                            orders: widget.orders,
                            onSessionExpired: widget.onSessionExpired,
                          ),
                        ),
                      ),
                    ),
                  ),
              ],
            ),
          );
        },
      ),
    );
  }
}

class OrderDetailScreen extends StatefulWidget {
  const OrderDetailScreen({
    required this.orderId,
    required this.orders,
    required this.onSessionExpired,
    super.key,
  });

  final String orderId;
  final OrderRepository orders;
  final VoidCallback onSessionExpired;

  @override
  State<OrderDetailScreen> createState() => _OrderDetailScreenState();
}

class _OrderDetailScreenState extends State<OrderDetailScreen> {
  late Future<Map<String, dynamic>> _timeline;

  @override
  void initState() {
    super.initState();
    _timeline = widget.orders.timeline(widget.orderId);
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('Order details')),
      body: FutureBuilder<Map<String, dynamic>>(
        future: _timeline,
        builder: (context, snapshot) {
          if (snapshot.connectionState != ConnectionState.done) {
            return const Center(
              child: CircularProgressIndicator(
                semanticsLabel: 'Loading order details',
              ),
            );
          }
          if (snapshot.hasError) {
            final expired =
                snapshot.error is ApiException &&
                (snapshot.error as ApiException).isUnauthorized;
            return _ErrorPanel(
              message: _errorMessage(snapshot.error!),
              actionLabel: expired ? 'Sign in again' : 'Retry',
              onRetry: expired
                  ? widget.onSessionExpired
                  : () => setState(
                      () => _timeline = widget.orders.timeline(widget.orderId),
                    ),
            );
          }
          final order = snapshot.data!['order'];
          final events = snapshot.data!['events'];
          if (order is! Map<String, dynamic>)
            return const Center(child: Text('Order details are unavailable.'));
          final amount = order['amount_minor'] is int
              ? order['amount_minor'] as int
              : 0;
          final currency = order['currency'] is String
              ? order['currency'] as String
              : '';
          final priceVersionId = order['price_version_id'];
          String? formVersionId;
          if (events is List<Object?>) {
            for (final rawEvent in events) {
              if (rawEvent is! Map<String, dynamic>) continue;
              final payload = rawEvent['payload'];
              if (payload is Map<String, dynamic> &&
                  payload['service_form_version_id'] is String) {
                formVersionId = payload['service_form_version_id'] as String;
              }
              final domainEvent = rawEvent['domain_event'];
              if (domainEvent is Map<String, dynamic>) {
                final data = domainEvent['data'];
                if (data is Map<String, dynamic> &&
                    data['service_form_version_id'] is String) {
                  formVersionId = data['service_form_version_id'] as String;
                }
              }
            }
          }
          final serviceArea = [
            order['country_code'],
            order['region_code'],
            order['city_code'],
            order['area_code'],
          ].whereType<String>().where((value) => value.isNotEmpty).join(' · ');
          return ListView(
            padding: const EdgeInsets.all(16),
            children: [
              Text(
                'Order ' + widget.orderId,
                style: Theme.of(context).textTheme.titleLarge,
              ),
              const SizedBox(height: 8),
              Text('Status: ' + (order['status']?.toString() ?? 'Unknown')),
              Text('Price snapshot: ' + _money(amount, currency)),
              if (priceVersionId is String)
                Text('Price version: ' + priceVersionId),
              if (formVersionId != null) Text('Form version: ' + formVersionId),
              if (serviceArea.isNotEmpty) Text('Service area: ' + serviceArea),
              const Divider(height: 32),
              Text('Timeline', style: Theme.of(context).textTheme.titleMedium),
              if (events is List<Object?>)
                for (final event in events.whereType<Map<String, dynamic>>())
                  ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: const Icon(Icons.check_circle_outline),
                    title: Text(
                      event['type'] is String
                          ? event['type'] as String
                          : 'Update',
                    ),
                    subtitle: Text(
                      event['created_at'] is String
                          ? event['created_at'] as String
                          : '',
                    ),
                  ),
              const Text(
                'Order state and history are server-authoritative. The app does not infer or advance status locally.',
              ),
            ],
          );
        },
      ),
    );
  }
}

class AccountScreen extends StatelessWidget {
  const AccountScreen({
    required this.auth,
    required this.onSignedOut,
    super.key,
  });

  final AuthRepository auth;
  final Future<void> Function() onSignedOut;

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('Account')),
      body: ListView(
        children: [
          ListTile(
            leading: const Icon(Icons.logout),
            title: const Text('Sign out'),
            onTap: () async {
              try {
                await auth.signOut();
              } finally {
                await onSignedOut();
              }
            },
          ),
        ],
      ),
    );
  }
}

class _ErrorPanel extends StatelessWidget {
  const _ErrorPanel({
    required this.message,
    required this.onRetry,
    this.actionLabel = 'Retry',
  });

  final String message;
  final VoidCallback onRetry;
  final String actionLabel;

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(24),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const Icon(Icons.cloud_off_outlined, size: 40),
            const SizedBox(height: 12),
            Semantics(
              container: true,
              liveRegion: true,
              child: Text(message, textAlign: TextAlign.center),
            ),
            const SizedBox(height: 12),
            OutlinedButton(onPressed: onRetry, child: Text(actionLabel)),
          ],
        ),
      ),
    );
  }
}

String _money(int minor, String currency) {
  return currency + ' ' + (minor / 100).toStringAsFixed(2);
}

String _errorMessage(Object error) {
  if (error is ApiException) {
    if (error.isUnauthorized) return 'Your session expired. Sign in again.';
    if (error.isConflict)
      return 'This request conflicts with current server state. Review the latest details and try again.';
    return error.message;
  }
  if (error is FormatException) return error.message;
  if (error is StateError) return error.message.toString();
  return 'Something went wrong. Check your connection and try again.';
}
