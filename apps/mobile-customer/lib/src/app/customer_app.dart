import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';

import '../api/marketplace_api.dart';
import '../auth/auth_repository.dart';
import '../catalog/catalog_repository.dart';
import '../orders/order_repository.dart';
import '../offline/offline_queue.dart';

class CustomerApp extends StatelessWidget {
  const CustomerApp({
    required this.auth,
    required this.catalog,
    required this.orders,
    super.key,
  });

  final AuthRepository auth;
  final CatalogRepository catalog;
  final OrderRepository orders;

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Marketplace',
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: const Color(0xFF245A73)),
        useMaterial3: true,
      ),
      home: AuthenticationGate(auth: auth, catalog: catalog, orders: orders),
    );
  }
}

class AuthenticationGate extends StatefulWidget {
  const AuthenticationGate({
    required this.auth,
    required this.catalog,
    required this.orders,
    super.key,
  });

  final AuthRepository auth;
  final CatalogRepository catalog;
  final OrderRepository orders;

  @override
  State<AuthenticationGate> createState() => _AuthenticationGateState();
}

class _AuthenticationGateState extends State<AuthenticationGate> {
  bool _loading = true;
  bool _signedIn = false;

  @override
  void initState() {
    super.initState();
    unawaited(_restoreSession());
  }

  Future<void> _restoreSession() async {
    try {
      if (await widget.auth.sessions.read() != null) {
        await widget.auth.currentIdentity();
        _signedIn = true;
      }
    } on ApiException {
      _signedIn = false;
    } catch (_) {
      _signedIn = false;
    }
    if (mounted) setState(() => _loading = false);
  }

  @override
  Widget build(BuildContext context) {
    if (_loading) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }
    if (!_signedIn) {
      return OtpSignInScreen(
        auth: widget.auth,
        onSignedIn: () => setState(() => _signedIn = true),
      );
    }
    return CustomerHomeScreen(
      auth: widget.auth,
      catalog: widget.catalog,
      orders: widget.orders,
      onSignedOut: () => setState(() => _signedIn = false),
    );
  }
}

class OtpSignInScreen extends StatefulWidget {
  const OtpSignInScreen({required this.auth, required this.onSignedIn, super.key});

  final AuthRepository auth;
  final VoidCallback onSignedIn;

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
      if (mounted) setState(() => _error = _errorMessage(error));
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
      if (mounted) widget.onSignedIn();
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
                      decoration: const InputDecoration(labelText: 'Phone number (E.164)'),
                    )
                  else
                    TextField(
                      controller: _code,
                      keyboardType: TextInputType.number,
                      autofillHints: const [AutofillHints.oneTimeCode],
                      decoration: const InputDecoration(labelText: 'One-time passcode'),
                    ),
                  if (_error != null) ...[
                    const SizedBox(height: 12),
                    Text(_error!, style: TextStyle(color: Theme.of(context).colorScheme.error)),
                  ],
                  const SizedBox(height: 20),
                  FilledButton(
                    onPressed: _busy ? null : (requesting ? _requestCode : _verifyCode),
                    child: _busy
                        ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2))
                        : Text(requesting ? 'Request code' : 'Verify and continue'),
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
    required this.onSignedOut,
    super.key,
  });

  final AuthRepository auth;
  final CatalogRepository catalog;
  final OrderRepository orders;
  final VoidCallback onSignedOut;

  @override
  State<CustomerHomeScreen> createState() => _CustomerHomeScreenState();
}

class _CustomerHomeScreenState extends State<CustomerHomeScreen> with WidgetsBindingObserver {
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

  Future<void> _syncPending() async {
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
      ServicesScreen(catalog: widget.catalog, orders: widget.orders),
      OrdersScreen(orders: widget.orders, reloadEpoch: _syncEpoch),
      AccountScreen(auth: widget.auth, onSignedOut: widget.onSignedOut),
    ];
    return Scaffold(
      body: IndexedStack(index: _index, children: pages),
      bottomNavigationBar: NavigationBar(
        selectedIndex: _index,
        onDestinationSelected: (index) => setState(() => _index = index),
        destinations: const [
          NavigationDestination(icon: Icon(Icons.search), label: 'Services'),
          NavigationDestination(icon: Icon(Icons.receipt_long), label: 'Orders'),
          NavigationDestination(icon: Icon(Icons.person_outline), label: 'Account'),
        ],
      ),
    );
  }
}

class ServicesScreen extends StatefulWidget {
  const ServicesScreen({required this.catalog, required this.orders, super.key});

  final CatalogRepository catalog;
  final OrderRepository orders;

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

  void _retry() => setState(() => _catalog = widget.catalog.listVisibleServices());

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('Available services')),
      body: FutureBuilder<CatalogSnapshot>(
        future: _catalog,
        builder: (context, snapshot) {
          if (snapshot.connectionState != ConnectionState.done) {
            return const Center(child: CircularProgressIndicator());
          }
          if (snapshot.hasError) {
            return _ErrorPanel(message: _errorMessage(snapshot.error!), onRetry: _retry);
          }
          final catalog = snapshot.data!;
          if (catalog.items.isEmpty) {
            return const Center(child: Text('No services are currently available in this market.'));
          }
          return ListView(
            padding: const EdgeInsets.all(16),
            children: [
              Text('Market ' + catalog.market, style: Theme.of(context).textTheme.titleMedium),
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
                          item: item,
                          market: catalog.market,
                          locale: catalog.locale,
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

class OrderComposerScreen extends StatefulWidget {
  const OrderComposerScreen({
    required this.catalog,
    required this.orders,
    required this.item,
    required this.market,
    required this.locale,
    super.key,
  });

  final CatalogRepository catalog;
  final OrderRepository orders;
  final CatalogItem item;
  final String market;
  final String locale;

  @override
  State<OrderComposerScreen> createState() => _OrderComposerScreenState();
}

class _OrderComposerScreenState extends State<OrderComposerScreen> {
  final _region = TextEditingController();
  final _city = TextEditingController();
  final _area = TextEditingController();
  final _formKey = GlobalKey<FormState>();
  final Map<String, dynamic> _answers = {};
  late Future<PublishedServiceForm?> _form;
  DateTime _scheduledAt = DateTime.now().add(const Duration(hours: 2));
  late final String _idempotencyKey;
  bool _busy = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _idempotencyKey = widget.orders.newIdempotencyKey();
    _form = widget.catalog.publishedForm(
      menuId: widget.item.menuId,
      market: widget.market,
      locale: widget.locale,
    );
  }

  @override
  void dispose() {
    _region.dispose();
    _city.dispose();
    _area.dispose();
    super.dispose();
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
    setState(() => _scheduledAt = DateTime(date.year, date.month, date.day, time.hour, time.minute));
  }

  Future<void> _submit() async {
    if (!_formKey.currentState!.validate()) return;
    if (_scheduledAt.isBefore(DateTime.now().add(const Duration(minutes: 30)))) {
      setState(() => _error = 'Choose a time at least 30 minutes from now.');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final form = await _form;
      final order = await widget.orders.createScheduled(
        menuId: widget.item.menuId,
        scheduledAt: _scheduledAt,
        countryCode: widget.market,
        regionCode: _region.text.trim(),
        cityCode: _city.text.trim(),
        areaCode: _area.text.trim(),
        answers: form == null ? null : Map<String, dynamic>.from(_answers),
        idempotencyKey: _idempotencyKey,
      );
      if (!mounted) return;
      if (order['queued'] == true) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('Saved securely for sync. This is not a confirmed order yet.'),
          ),
        );
        Navigator.of(context).pop();
        return;
      }
      final id = order['id'];
      if (id is String && id.isNotEmpty) {
        await Navigator.of(context).pushReplacement(
          MaterialPageRoute<void>(
            builder: (_) => OrderDetailScreen(orderId: id, orders: widget.orders),
          ),
        );
      } else {
        Navigator.of(context).pop();
      }
    } catch (error) {
      if (mounted) setState(() => _error = _errorMessage(error));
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
            return const Center(child: CircularProgressIndicator());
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
                Text(widget.item.categoryName, style: Theme.of(context).textTheme.headlineSmall),
                const SizedBox(height: 8),
                Text('Current published price: ' + _money(widget.item.amountMinor, widget.item.currency)),
                const SizedBox(height: 16),
                OutlinedButton.icon(
                  onPressed: _chooseSchedule,
                  icon: const Icon(Icons.calendar_month),
                  label: Text('Scheduled: ' + _scheduledAt.toLocal().toString()),
                ),
                const SizedBox(height: 16),
                TextFormField(
                  controller: _region,
                  decoration: const InputDecoration(labelText: 'Region'),
                  validator: _required,
                ),
                TextFormField(
                  controller: _city,
                  decoration: const InputDecoration(labelText: 'City'),
                  validator: _required,
                ),
                TextFormField(
                  controller: _area,
                  decoration: const InputDecoration(labelText: 'Area'),
                  validator: _required,
                ),
                if (form != null) ...[
                  const SizedBox(height: 20),
                  Text('Service questions', style: Theme.of(context).textTheme.titleLarge),
                  const SizedBox(height: 8),
                  _QuestionFields(schema: form.schema, answers: _answers),
                ],
                if (_error != null) ...[
                  const SizedBox(height: 12),
                  Text(_error!, style: TextStyle(color: Theme.of(context).colorScheme.error)),
                ],
                const SizedBox(height: 20),
                FilledButton(
                  onPressed: _busy ? null : _submit,
                  child: _busy
                      ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2))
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
  const _QuestionFields({required this.schema, required this.answers});

  final Map<String, dynamic> schema;
  final Map<String, dynamic> answers;

  @override
  State<_QuestionFields> createState() => _QuestionFieldsState();
}

class _QuestionFieldsState extends State<_QuestionFields> {
  @override
  Widget build(BuildContext context) {
    final properties = widget.schema['properties'];
    if (properties is! Map<String, dynamic>) {
      return const Text('This questionnaire does not expose a supported field layout.');
    }
    final requiredFields = widget.schema['required'] is List<Object?>
        ? (widget.schema['required'] as List).whereType<String>().toSet()
        : <String>{};
    return Column(
      children: [
        for (final entry in properties.entries)
          _field(entry.key, entry.value, requiredFields.contains(entry.key)),
      ],
    );
  }

  Widget _field(String name, Object? rawSchema, bool required) {
    if (rawSchema is! Map<String, dynamic>) return const SizedBox.shrink();
    final type = rawSchema['type'];
    final title = rawSchema['title'] is String ? rawSchema['title'] as String : name;
    final enumValues = rawSchema['enum'];
    if (enumValues is List<Object?> && enumValues.whereType<String>().isNotEmpty) {
      final values = enumValues.whereType<String>().toList(growable: false);
      return DropdownButtonFormField<String>(
        initialValue: widget.answers[name] as String?,
        decoration: InputDecoration(labelText: title),
        items: values.map((value) => DropdownMenuItem(value: value, child: Text(value))).toList(),
        validator: required ? (value) => value == null ? 'Required' : null : null,
        onChanged: (value) => setState(() {
          if (value == null) {
            widget.answers.remove(name);
          } else {
            widget.answers[name] = value;
          }
        }),
      );
    }
    if (type == 'boolean') {
      if (required && !widget.answers.containsKey(name)) widget.answers[name] = false;
      return SwitchListTile(
        contentPadding: EdgeInsets.zero,
        title: Text(title),
        value: widget.answers[name] == true,
        onChanged: (value) => setState(() => widget.answers[name] = value),
      );
    }
    if (type == 'string' || type == 'integer' || type == 'number') {
      final numeric = type == 'integer' || type == 'number';
      return TextFormField(
        initialValue: widget.answers[name]?.toString() ?? '',
        keyboardType: numeric ? const TextInputType.numberWithOptions(decimal: true) : TextInputType.text,
        decoration: InputDecoration(labelText: title),
        validator: (value) {
          final text = value?.trim() ?? '';
          if (required && text.isEmpty) return 'Required';
          if (text.isEmpty) return null;
          if (type == 'integer' && int.tryParse(text) == null) return 'Enter a whole number';
          if (type == 'number' && double.tryParse(text) == null) return 'Enter a number';
          return null;
        },
        onChanged: (value) {
          if (value.trim().isEmpty) {
            widget.answers.remove(name);
          } else if (type == 'integer') {
            widget.answers[name] = int.tryParse(value);
          } else if (type == 'number') {
            widget.answers[name] = double.tryParse(value);
          } else {
            widget.answers[name] = value;
          }
        },
      );
    }
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: Text(title + ': this field type is not supported by this client version.'),
    );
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
  const OrdersScreen({required this.orders, this.reloadEpoch = 0, super.key});

  final OrderRepository orders;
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
    await widget.orders.syncPending();
    var online = true;
    var history = const OrderHistoryPage(items: <OrderSummary>[], hasMore: false);
    try {
      history = await widget.orders.history();
    } on SocketException {
      online = false;
    } on TimeoutException {
      online = false;
    } on HttpException {
      online = false;
    }
    final pending = await widget.orders.pendingMutations();
    return _OrdersData(history: history, pending: pending, online: online);
  }

  Future<void> _reload() async {
    final next = _load();
    setState(() => _data = next);
    await next;
  }

  Future<void> _discard(PendingMutation item) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: const Text('Discard queued order?'),
        content: const Text('This removes the unconfirmed local request. It cannot be recovered.'),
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
            return const Center(child: CircularProgressIndicator());
          }
          if (snapshot.hasError) {
            return _ErrorPanel(message: _errorMessage(snapshot.error!), onRetry: () {
              setState(() => _data = _load());
            });
          }
          final data = snapshot.data!;
          return RefreshIndicator(
            onRefresh: _reload,
            child: ListView(
              physics: const AlwaysScrollableScrollPhysics(),
              padding: const EdgeInsets.all(16),
              children: [
                if (!data.online)
                  const Card(
                    child: ListTile(
                      leading: Icon(Icons.cloud_off_outlined),
                      title: Text('Offline'),
                      subtitle: Text('Order history is unavailable. Encrypted pending requests remain on this device.'),
                    ),
                  ),
                if (data.pending.isNotEmpty) ...[
                  Text('Pending submissions', style: Theme.of(context).textTheme.titleMedium),
                  const SizedBox(height: 8),
                  for (final item in data.pending)
                    Card(
                      child: ListTile(
                        leading: Icon(item.conflict ? Icons.warning_amber : Icons.cloud_upload_outlined),
                        title: Text(item.conflict ? 'Needs review' : 'Pending sync'),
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
                Text('Confirmed orders', style: Theme.of(context).textTheme.titleMedium),
                if (data.history.items.isEmpty)
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 24),
                    child: Text(
                      data.online ? 'You have no confirmed orders yet.' : 'No confirmed orders can be loaded while offline.',
                      textAlign: TextAlign.center,
                    ),
                  ),
                for (final order in data.history.items)
                  Card(
                    child: ListTile(
                      title: Text('Order ' + order.id),
                      subtitle: Text(
                        order.status + ' · ' +
                            (order.scheduledAt?.toLocal().toString() ?? 'Schedule pending'),
                      ),
                      trailing: Text(_money(order.amountMinor, order.currency)),
                      onTap: () => Navigator.of(context).push(
                        MaterialPageRoute<void>(
                          builder: (_) => OrderDetailScreen(orderId: order.id, orders: widget.orders),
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
  const OrderDetailScreen({required this.orderId, required this.orders, super.key});

  final String orderId;
  final OrderRepository orders;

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
            return const Center(child: CircularProgressIndicator());
          }
          if (snapshot.hasError) {
            return _ErrorPanel(
              message: _errorMessage(snapshot.error!),
              onRetry: () => setState(() => _timeline = widget.orders.timeline(widget.orderId)),
            );
          }
          final order = snapshot.data!['order'];
          final events = snapshot.data!['events'];
          if (order is! Map<String, dynamic>) return const Center(child: Text('Order details are unavailable.'));
          final amount = order['amount_minor'] is int ? order['amount_minor'] as int : 0;
          final currency = order['currency'] is String ? order['currency'] as String : '';
          return ListView(
            padding: const EdgeInsets.all(16),
            children: [
              Text('Order ' + widget.orderId, style: Theme.of(context).textTheme.titleLarge),
              const SizedBox(height: 8),
              Text('Status: ' + (order['status']?.toString() ?? 'Unknown')),
              Text('Price snapshot: ' + _money(amount, currency)),
              const Divider(height: 32),
              Text('Timeline', style: Theme.of(context).textTheme.titleMedium),
              if (events is List<Object?>)
                for (final event in events.whereType<Map<String, dynamic>>())
                  ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: const Icon(Icons.check_circle_outline),
                    title: Text(event['type'] is String ? event['type'] as String : 'Update'),
                    subtitle: Text(event['created_at'] is String ? event['created_at'] as String : ''),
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
  const AccountScreen({required this.auth, required this.onSignedOut, super.key});

  final AuthRepository auth;
  final VoidCallback onSignedOut;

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
                onSignedOut();
              }
            },
          ),
        ],
      ),
    );
  }
}

class _ErrorPanel extends StatelessWidget {
  const _ErrorPanel({required this.message, required this.onRetry});

  final String message;
  final VoidCallback onRetry;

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
            Text(message, textAlign: TextAlign.center),
            const SizedBox(height: 12),
            OutlinedButton(onPressed: onRetry, child: const Text('Retry')),
          ],
        ),
      ),
    );
  }
}

String? _required(String? value) =>
    value == null || value.trim().isEmpty ? 'Required' : null;

String _money(int minor, String currency) {
  return currency + ' ' + (minor / 100).toStringAsFixed(2);
}

String _errorMessage(Object error) {
  if (error is ApiException) {
    if (error.isUnauthorized) return 'Your session expired. Sign in again.';
    if (error.isConflict) return 'This request conflicts with current server state. Review the latest details and try again.';
    return error.message;
  }
  if (error is FormatException) return error.message;
  return 'Something went wrong. Check your connection and try again.';
}
