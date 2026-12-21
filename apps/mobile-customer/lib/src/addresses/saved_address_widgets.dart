// ignore: deprecated_member_use
import 'package:flutter/material.dart';

import 'saved_address_repository.dart';

class SavedAddressPicker extends StatefulWidget {
  const SavedAddressPicker({
    required this.repository,
    required this.countryCode,
    required this.selectedAddressId,
    required this.onChanged,
    super.key,
  });

  final SavedAddressStore repository;
  final String countryCode;
  final String? selectedAddressId;
  final ValueChanged<String?> onChanged;

  @override
  State<SavedAddressPicker> createState() => _SavedAddressPickerState();
}

class _SavedAddressPickerState extends State<SavedAddressPicker> {
  late Future<List<SavedAddress>> _addresses;

  @override
  void initState() {
    super.initState();
    _addresses = _loadAddresses();
  }

  @override
  void didUpdateWidget(covariant SavedAddressPicker oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.repository != widget.repository ||
        oldWidget.countryCode != widget.countryCode) {
      _addresses = _loadAddresses();
    }
  }

  Future<List<SavedAddress>> _loadAddresses() async {
    final addresses = await widget.repository.list();
    return addresses
        .where((address) => address.countryCode == widget.countryCode)
        .toList();
  }

  Future<void> _openAddressBook() async {
    await Navigator.of(context).push<void>(
      MaterialPageRoute<void>(
        builder: (_) => SavedAddressBookScreen(
          repository: widget.repository,
          countryCode: widget.countryCode,
        ),
      ),
    );
    if (mounted) setState(() => _addresses = _loadAddresses());
  }

  @override
  Widget build(BuildContext context) {
    return FutureBuilder<List<SavedAddress>>(
      future: _addresses,
      builder: (context, snapshot) {
        if (snapshot.connectionState != ConnectionState.done) {
          return const Center(child: CircularProgressIndicator());
        }
        if (snapshot.hasError) {
          return Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text('Saved addresses could not be loaded.'),
              TextButton(
                onPressed: () =>
                    setState(() => _addresses = widget.repository.list()),
                child: const Text('Retry'),
              ),
            ],
          );
        }
        final addresses = snapshot.data ?? const <SavedAddress>[];
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            RadioGroup<String>(
              groupValue: widget.selectedAddressId ?? '',
              onChanged: (value) => widget.onChanged(
                value == null || value.isEmpty ? null : value,
              ),
              child: Column(
                children: [
                  const RadioListTile<String>(
                    key: ValueKey('saved-address-none'),
                    value: '',
                    title: Text('No saved address'),
                  ),
                  if (addresses.isEmpty)
                    const Text('No saved addresses yet.')
                  else
                    ...addresses.map(
                      (address) => RadioListTile<String>(
                        key: ValueKey('saved-address-option-${address.id}'),
                        value: address.id,
                        title: Text(address.label),
                        subtitle: Text(
                          '${address.formattedAddress}\\n'
                          '${address.isGeocoded ? 'Location verified' : 'Address saved; map location not verified'}'
                          '${address.isDefault ? ' · Default' : ''}',
                        ),
                        isThreeLine: true,
                      ),
                    ),
                ],
              ),
            ),
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton.icon(
                key: const ValueKey('manage-saved-addresses'),
                onPressed: _openAddressBook,
                icon: const Icon(Icons.manage_accounts_outlined),
                label: const Text('Manage saved addresses'),
              ),
            ),
          ],
        );
      },
    );
  }
}

class SavedAddressBookScreen extends StatefulWidget {
  const SavedAddressBookScreen({
    required this.repository,
    required this.countryCode,
    super.key,
  });

  final SavedAddressStore repository;
  final String countryCode;

  @override
  State<SavedAddressBookScreen> createState() => _SavedAddressBookScreenState();
}

class _SavedAddressBookScreenState extends State<SavedAddressBookScreen> {
  List<SavedAddress> _addresses = const <SavedAddress>[];
  bool _loading = true;
  bool _loadFailed = false;

  @override
  void initState() {
    super.initState();
    _loadInitial();
  }

  Future<void> _loadInitial() async {
    try {
      final addresses = await widget.repository.list();
      if (!mounted) return;
      setState(() {
        _addresses = addresses;
        _loadFailed = false;
      });
    } catch (_) {
      if (mounted) setState(() => _loadFailed = true);
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _reload() async {
    final addresses = await widget.repository.list();
    if (!mounted) return;
    setState(() {
      _addresses = addresses;
      _loadFailed = false;
      _loading = false;
    });
  }

  Future<void> _editAddress([SavedAddress? address]) async {
    final input = await showDialog<SavedAddressInput>(
      context: context,
      builder: (_) => _SavedAddressEditorDialog(
        countryCode: address?.countryCode ?? widget.countryCode,
        address: address,
      ),
    );
    if (input == null || !mounted) return;
    final operation = address == null ? 'create' : 'update';
    final identity = address?.id ?? 'new';
    final idempotencyKey = widget.repository.idempotencyKeyFor(
      operation: operation,
      identity: identity,
      payload: input.toJson(),
    );
    try {
      if (address == null) {
        await widget.repository.create(input, idempotencyKey: idempotencyKey);
      } else {
        await widget.repository.update(
          address.id,
          input,
          idempotencyKey: idempotencyKey,
        );
      }
      widget.repository.clearIdempotencyKey(
        operation: operation,
        identity: identity,
      );
      await _reload();
    } catch (_) {
      if (mounted) {
        _showError(
          'The address could not be saved. Check the details and try again.',
        );
      }
    }
  }

  Future<void> _deleteAddress(SavedAddress address) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete saved address?'),
        content: Text('Delete "${address.label}" from this account?'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('confirm-delete-saved-address'),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Delete'),
          ),
        ],
      ),
    );
    if (confirmed != true || !mounted) return;
    const operation = 'delete';
    final idempotencyKey = widget.repository.idempotencyKeyFor(
      operation: operation,
      identity: address.id,
      payload: {'address_id': address.id},
    );
    try {
      await widget.repository.delete(
        address.id,
        idempotencyKey: idempotencyKey,
      );
      widget.repository.clearIdempotencyKey(
        operation: operation,
        identity: address.id,
      );
      await _reload();
    } catch (_) {
      if (mounted) {
        _showError(
          'The address could not be deleted. It may be used by an existing order.',
        );
      }
    }
  }

  Future<void> _makeDefault(SavedAddress address) async {
    const operation = 'default';
    final idempotencyKey = widget.repository.idempotencyKeyFor(
      operation: operation,
      identity: address.id,
      payload: {'address_id': address.id},
    );
    try {
      await widget.repository.setDefault(
        address.id,
        idempotencyKey: idempotencyKey,
      );
      widget.repository.clearIdempotencyKey(
        operation: operation,
        identity: address.id,
      );
      await _reload();
    } catch (_) {
      if (mounted) _showError('The default address could not be changed.');
    }
  }

  void _showError(String message) {
    ScaffoldMessenger.of(context)
        .showSnackBar(SnackBar(content: Text(message)));
  }

  @override
  Widget build(BuildContext context) {
    final addresses = _addresses;
    final Widget body;
    if (_loading) {
      body = const Center(child: CircularProgressIndicator());
    } else if (_loadFailed) {
      body = Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const Text('Saved addresses could not be loaded.'),
            TextButton(
              onPressed: () {
                setState(() {
                  _loading = true;
                  _loadFailed = false;
                });
                _loadInitial();
              },
              child: const Text('Retry'),
            ),
          ],
        ),
      );
    } else if (addresses.isEmpty) {
      body = const Center(child: Text('No saved addresses yet.'));
    } else {
      body = RefreshIndicator(
        onRefresh: _reload,
        child: ListView.builder(
          padding: const EdgeInsets.only(bottom: 96),
          itemCount: addresses.length,
          itemBuilder: (context, index) {
            final address = addresses[index];
            return Card(
              key: ValueKey('saved-address-card-${address.id}'),
              child: ListTile(
                title: Text(address.label),
                subtitle: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(address.formattedAddress),
                    Text(
                      '${address.isGeocoded ? 'Location verified' : 'Address saved; map location not verified'}'
                      '${address.isDefault ? ' · Default' : ''}',
                    ),
                  ],
                ),
                isThreeLine: true,
                trailing: PopupMenuButton<String>(
                  key: ValueKey('saved-address-menu-${address.id}'),
                  onSelected: (action) {
                    switch (action) {
                      case 'edit':
                        _editAddress(address);
                      case 'delete':
                        _deleteAddress(address);
                      case 'default':
                        _makeDefault(address);
                    }
                  },
                  itemBuilder: (context) => [
                    const PopupMenuItem(value: 'edit', child: Text('Edit')),
                    if (!address.isDefault)
                      const PopupMenuItem(
                        value: 'default',
                        child: Text('Make default'),
                      ),
                    const PopupMenuItem(value: 'delete', child: Text('Delete')),
                  ],
                ),
              ),
            );
          },
        ),
      );
    }

    return Scaffold(
      appBar: AppBar(title: const Text('Saved addresses')),
      floatingActionButton: FloatingActionButton.extended(
        key: const ValueKey('add-saved-address'),
        onPressed: () => _editAddress(),
        icon: const Icon(Icons.add),
        label: const Text('Add address'),
      ),
      body: body,
    );
  }
}

class _SavedAddressEditorDialog extends StatefulWidget {
  const _SavedAddressEditorDialog({required this.countryCode, this.address});

  final String countryCode;
  final SavedAddress? address;

  @override
  State<_SavedAddressEditorDialog> createState() =>
      _SavedAddressEditorDialogState();
}

class _SavedAddressEditorDialogState extends State<_SavedAddressEditorDialog> {
  final _formKey = GlobalKey<FormState>();
  late final TextEditingController _label;
  late final TextEditingController _line1;
  late final TextEditingController _line2;
  late final TextEditingController _locality;
  late final TextEditingController _region;
  late final TextEditingController _postalCode;

  @override
  void initState() {
    super.initState();
    final address = widget.address;
    _label = TextEditingController(text: address?.label ?? '');
    _line1 = TextEditingController(text: address?.addressLine1 ?? '');
    _line2 = TextEditingController(text: address?.addressLine2 ?? '');
    _locality = TextEditingController(text: address?.locality ?? '');
    _region = TextEditingController(text: address?.region ?? '');
    _postalCode = TextEditingController(text: address?.postalCode ?? '');
  }

  @override
  void dispose() {
    _label.dispose();
    _line1.dispose();
    _line2.dispose();
    _locality.dispose();
    _region.dispose();
    _postalCode.dispose();
    super.dispose();
  }

  String? _required(String? value) =>
      value == null || value.trim().isEmpty ? 'Required' : null;

  void _save() {
    if (_formKey.currentState?.validate() != true) return;
    Navigator.of(context).pop(
      SavedAddressInput(
        label: _label.text,
        addressLine1: _line1.text,
        addressLine2: _line2.text.isEmpty ? null : _line2.text,
        locality: _locality.text,
        region: _region.text.isEmpty ? null : _region.text,
        postalCode: _postalCode.text.isEmpty ? null : _postalCode.text,
        countryCode: widget.countryCode,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: Text(widget.address == null ? 'Add address' : 'Edit address'),
      content: SizedBox(
        width: 420,
        child: Form(
          key: _formKey,
          child: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextFormField(
                  key: const ValueKey('saved-address-label'),
                  controller: _label,
                  maxLength: 80,
                  decoration: const InputDecoration(labelText: 'Label'),
                  validator: _required,
                ),
                TextFormField(
                  key: const ValueKey('saved-address-line1'),
                  controller: _line1,
                  maxLength: 200,
                  decoration: const InputDecoration(labelText: 'Address line'),
                  validator: _required,
                ),
                TextFormField(
                  key: const ValueKey('saved-address-line2'),
                  controller: _line2,
                  maxLength: 200,
                  decoration: const InputDecoration(
                    labelText: 'Apartment, suite or unit (optional)',
                  ),
                ),
                TextFormField(
                  key: const ValueKey('saved-address-locality'),
                  controller: _locality,
                  maxLength: 120,
                  decoration: const InputDecoration(
                    labelText: 'City / locality',
                  ),
                  validator: _required,
                ),
                TextFormField(
                  key: const ValueKey('saved-address-region'),
                  controller: _region,
                  maxLength: 120,
                  decoration: const InputDecoration(
                    labelText: 'Region (optional)',
                  ),
                ),
                TextFormField(
                  key: const ValueKey('saved-address-postal'),
                  controller: _postalCode,
                  maxLength: 32,
                  decoration: const InputDecoration(
                    labelText: 'Postal code (optional)',
                  ),
                ),
                TextFormField(
                  initialValue: widget.countryCode,
                  readOnly: true,
                  decoration: const InputDecoration(labelText: 'Country'),
                ),
                const Text(
                  'Map verification is optional and is not requested while saving this address.',
                ),
              ],
            ),
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: const Text('Cancel'),
        ),
        FilledButton(
          key: const ValueKey('save-saved-address'),
          onPressed: _save,
          child: const Text('Save'),
        ),
      ],
    );
  }
}
