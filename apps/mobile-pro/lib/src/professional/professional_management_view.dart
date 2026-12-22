import 'package:material_ui/material_ui.dart';

import '../api/marketplace_api.dart';

import 'professional_availability_repository.dart';
import 'professional_market_repository.dart';

class ProfessionalManagementView extends StatefulWidget {
  const ProfessionalManagementView({
    required this.markets,
    required this.availability,
    required this.configuredMarketCode,
    required this.configuredTimezone,
    super.key,
  });

  final ProfessionalMarketRepository markets;
  final ProfessionalAvailabilityRepository availability;
  final String configuredMarketCode;
  final String configuredTimezone;

  @override
  State<ProfessionalManagementView> createState() =>
      _ProfessionalManagementViewState();
}

class _ProfessionalManagementViewState
    extends State<ProfessionalManagementView> {
  final _regionController = TextEditingController();
  final _cityController = TextEditingController();
  final _areaController = TextEditingController();
  final _timezoneController = TextEditingController();
  final _startController = TextEditingController(text: '09:00');
  final _endController = TextEditingController(text: '17:00');
  final _exceptionDateController = TextEditingController();
  final _exceptionStartController = TextEditingController(text: '09:00');
  final _exceptionEndController = TextEditingController(text: '17:00');

  List<ProviderMarketMembership> _memberships = const [];
  List<ProfessionalServiceArea> _serviceAreas = const [];
  VersionedProfessionalAvailability? _current;
  List<GeographyNode> _regions = const [];
  List<GeographyNode> _cities = const [];
  List<GeographyNode> _areas = const [];
  String? _selectedMarket;
  String? _selectedRegion;
  String? _selectedCity;
  String? _selectedArea;
  String? _selectedServiceArea;
  String? _error;
  String? _notice;
  bool _loading = true;
  bool _busy = false;
  int _weekday = DateTime.monday;
  String _exceptionType = 'unavailable';
  int _geographyRequestGeneration = 0;

  @override
  void initState() {
    super.initState();
    _timezoneController.text = widget.configuredTimezone;
    _selectedMarket = null;
    _refresh();
  }

  @override
  void dispose() {
    _regionController.dispose();
    _cityController.dispose();
    _areaController.dispose();
    _timezoneController.dispose();
    _startController.dispose();
    _endController.dispose();
    _exceptionDateController.dispose();
    _exceptionStartController.dispose();
    _exceptionEndController.dispose();
    super.dispose();
  }

  Future<void> _refresh() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final results = await Future.wait<Object>([
        widget.markets.memberships(),
        widget.markets.serviceAreas(),
        widget.availability.get(),
      ]);
      if (!mounted) return;
      setState(() {
        _memberships = results[0] as List<ProviderMarketMembership>;
        _serviceAreas = results[1] as List<ProfessionalServiceArea>;
        final availability = results[2] as VersionedProfessionalAvailability;
        _current = availability;
        final savedTimezone = availability.schedule?.timezone;
        if (savedTimezone != null && savedTimezone.isNotEmpty) {
          _timezoneController.text = savedTimezone;
        }
        final eligible = _memberships.where(
          (item) => item.active && item.marketEnabled,
        );
        if (_selectedMarket == null ||
            !eligible.any((item) => item.marketCode == _selectedMarket)) {
          _selectedMarket = eligible.isEmpty ? null : eligible.first.marketCode;
        }
        final eligibleMarketCodes = _memberships
            .where((item) => item.active && item.marketEnabled)
            .map((item) => item.marketCode)
            .toSet();
        final eligibleAreas = _serviceAreas.where(
          (item) =>
              item.active &&
              !item.isLegacyUnscoped &&
              eligibleMarketCodes.contains(item.marketCode),
        );
        if (_selectedServiceArea == null ||
            !eligibleAreas.any((item) => item.id == _selectedServiceArea)) {
          _selectedServiceArea = eligibleAreas.isEmpty
              ? null
              : eligibleAreas.first.id;
        }
      });
      await _loadRegions();
    } on ApiException catch (error) {
      if (mounted) setState(() => _error = _messageFor(error));
    } catch (_) {
      if (mounted) {
        setState(
          () => _error = 'Management data could not be loaded. Refresh before making changes.',
        );
      }
    } finally {
      if (mounted)
        setState(() {
          _loading = false;
          _busy = false;
        });
    }
  }

  String _messageFor(ApiException error) {
    if (error.statusCode == 409 || error.statusCode == 428) {
      return 'The server version changed. Current data was refreshed; review it before retrying.';
    }
    return error.message;
  }

  Future<List<GeographyNode>> _allGeography({
    required String market,
    String? parent,
  }) async {
    final nodes = <GeographyNode>[];
    var offset = 0;
    String? resolvedLocale;
    while (true) {
      final page = await widget.markets.geography(
        marketCode: market,
        locale: resolvedLocale,
        parentCode: parent,
        limit: 100,
        offset: offset,
      );
      resolvedLocale ??= page.resolvedLocale;
      nodes.addAll(page.nodes);
      final next = page.nextOffset;
      if (next == null) return nodes;
      if (next <= offset || next > 10000) {
        throw const FormatException(
          'The geography pagination cursor is invalid.',
        );
      }
      offset = next;
    }
  }

  Future<void> _loadRegions() async {
    final request = ++_geographyRequestGeneration;
    final market = _selectedMarket;
    if (market == null) {
      if (mounted)
        setState(() {
          _regions = const [];
          _cities = const [];
          _areas = const [];
        });
      return;
    }
    try {
      if (mounted) {
        setState(() {
          _regions = const [];
          _cities = const [];
          _areas = const [];
          _selectedRegion = null;
          _selectedCity = null;
          _selectedArea = null;
        });
      }
      final nodes = await _allGeography(market: market);
      if (!mounted ||
          request != _geographyRequestGeneration ||
          market != _selectedMarket) {
        return;
      }
      setState(() {
        _regions = nodes.where((item) => item.level == 'region').toList();
        _cities = const [];
        _areas = const [];
        _selectedRegion = null;
        _selectedCity = null;
        _selectedArea = null;
      });
    } catch (_) {
      if (mounted &&
          request == _geographyRequestGeneration &&
          market == _selectedMarket) {
        setState(
          () => _error = 'The selected market geography catalog is unavailable. It is not treated as an empty catalog.',
        );
      }
    }
  }

  Future<void> _loadCities(String regionCode) async {
    final request = ++_geographyRequestGeneration;
    final market = _selectedMarket;
    if (market == null) return;
    try {
      final nodes = await _allGeography(market: market, parent: regionCode);
      if (!mounted ||
          request != _geographyRequestGeneration ||
          market != _selectedMarket ||
          regionCode != _selectedRegion) {
        return;
      }
      setState(() {
        _cities = nodes.where((item) => item.level == 'city').toList();
        _areas = const [];
        _selectedRegion = regionCode;
        _selectedCity = null;
        _selectedArea = null;
      });
    } catch (_) {
      if (mounted &&
          request == _geographyRequestGeneration &&
          market == _selectedMarket) {
        setState(() => _error = 'Cities could not be loaded.');
      }
    }
  }

  Future<void> _loadAreas(String cityCode) async {
    final request = ++_geographyRequestGeneration;
    final market = _selectedMarket;
    if (market == null) return;
    try {
      final nodes = await _allGeography(market: market, parent: cityCode);
      if (!mounted ||
          request != _geographyRequestGeneration ||
          market != _selectedMarket ||
          cityCode != _selectedCity) {
        return;
      }
      setState(() {
        _areas = nodes.where((item) => item.level == 'area').toList();
        _selectedCity = cityCode;
        _selectedArea = null;
      });
    } catch (_) {
      if (mounted &&
          request == _geographyRequestGeneration &&
          market == _selectedMarket) {
        setState(() => _error = 'Areas could not be loaded.');
      }
    }
  }

  Future<void> _enroll() async {
    final market = widget.configuredMarketCode;
    if (market.isEmpty) {
      setState(() => _error = 'No configured market candidate is available.');
      return;
    }
    await _mutate(() async {
      await widget.markets.enroll(market);
      _notice = 'Market enrollment was confirmed by the server.';
    });
  }

  Future<void> _deactivateMembership(ProviderMarketMembership item) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Deactivate market membership?'),
        content: const Text(
          'This changes future eligibility only. Existing bookings and orders are not cancelled or rewritten.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep active'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Deactivate'),
          ),
        ],
      ),
    );
    if (!mounted || confirmed != true) return;
    await _mutate(() async {
      await widget.markets.deactivate(item);
      _notice = 'Market membership deactivated.';
    });
  }

  Future<void> _createServiceArea() async {
    final market = _selectedMarket;
    final region = _selectedRegion;
    final city = _selectedCity;
    final area = _selectedArea;
    final membership = _memberships.where(
      (item) => item.marketCode == market && item.active && item.marketEnabled,
    );
    if (market == null ||
        membership.isEmpty ||
        region == null ||
        city == null ||
        area == null) {
      setState(
        () => _error = 'Choose an enabled market with active enrollment and a complete region, city and area hierarchy.',
      );
      return;
    }
    await _mutate(() async {
      await widget.markets.createServiceArea(
        marketCode: market,
        regionCode: region,
        cityCode: city,
        areaCode: area,
      );
      _notice = 'Service area created.';
    });
  }

  Future<void> _deactivateArea(ProfessionalServiceArea item) async {
    if (item.isLegacyUnscoped) return;
    await _mutate(() async {
      await widget.markets.deactivateServiceArea(item);
      _notice = 'Service area deactivated for future eligibility.';
    });
  }

  Future<void> _editServiceArea(ProfessionalServiceArea item) async {
    if (item.isLegacyUnscoped || !item.active) return;
    final membership = _memberships.where(
      (entry) =>
          entry.marketCode == item.marketCode &&
          entry.active &&
          entry.marketEnabled,
    );
    if (membership.isEmpty) return;
    String? region;
    String? city;
    String? area;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Update service area'),
        content: SingleChildScrollView(
          child: ProfessionalGeographySelector(
            markets: widget.markets,
            marketCode: item.marketCode,
            enabled: true,
            onChanged: (r, c, a) {
              region = r;
              city = c;
              area = a;
            },
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Save'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        region == null ||
        city == null ||
        area == null) {
      return;
    }
    await _mutate(() async {
      await widget.markets.updateServiceArea(
        current: item,
        regionCode: region!,
        cityCode: city!,
        areaCode: area!,
      );
      _notice = 'Service area updated.';
    });
  }

  Future<void> _saveAvailability() async {
    final current = _current;
    final areaId = _selectedServiceArea;
    if (current == null ||
        (current.schedule != null && !current.enabled) ||
        areaId == null ||
        _timezoneController.text.trim().isEmpty ||
        !_validTime(_startController.text) ||
        !_validTime(_endController.text) ||
        _startController.text.compareTo(_endController.text) >= 0) {
      setState(
        () => _error = 'Select an active service area, a valid IANA timezone and an increasing time window.',
      );
      return;
    }
    final existing = current.schedule;
    final windows = [
      ...?existing?.weeklyWindows,
      ProfessionalWeeklyAvailabilityWindow(
        serviceAreaId: areaId,
        weekday: _weekday,
        startTime: _startController.text.trim(),
        endTime: _endController.text.trim(),
      ),
    ];
    await _mutate(() async {
      final updated = await widget.availability.replace(
        current: current,
        input: ProfessionalAvailabilityScheduleInput(
          timezone: _timezoneController.text.trim(),
          weeklyWindows: windows,
          exceptions: existing?.exceptions ?? const [],
        ),
      );
      _current = updated;
      _notice = 'Availability schedule saved at version ${updated.version}.';
    });
  }

  Future<void> _addException() async {
    final current = _current;
    final areaId = _selectedServiceArea;
    final date = _exceptionDateController.text.trim();
    if (current == null ||
        (current.schedule != null && !current.enabled) ||
        areaId == null ||
        DateTime.tryParse(date) == null ||
        !_validTime(_exceptionStartController.text) ||
        !_validTime(_exceptionEndController.text) ||
        _exceptionStartController.text.compareTo(
              _exceptionEndController.text,
            ) >=
            0) {
      setState(
        () =>
            _error = 'Enter a valid date and increasing exception time window.',
      );
      return;
    }
    final existing = current.schedule;
    final exceptions = [
      ...?existing?.exceptions,
      ProfessionalAvailabilityException(
        serviceAreaId: areaId,
        date: date,
        startTime: _exceptionStartController.text.trim(),
        endTime: _exceptionEndController.text.trim(),
        type: _exceptionType,
      ),
    ];
    await _mutate(() async {
      final updated = await widget.availability.replace(
        current: current,
        input: ProfessionalAvailabilityScheduleInput(
          timezone: _timezoneController.text.trim(),
          weeklyWindows: existing?.weeklyWindows ?? const [],
          exceptions: exceptions,
        ),
      );
      _current = updated;
      _notice = 'Availability exception saved at version ${updated.version}.';
    });
  }

  Future<void> _removeWindow(ProfessionalWeeklyAvailabilityWindow item) async {
    final current = _current;
    final schedule = current?.schedule;
    if (current == null || schedule == null || !current.enabled) return;
    await _mutate(() async {
      _current = await widget.availability.replace(
        current: current,
        input: ProfessionalAvailabilityScheduleInput(
          timezone: schedule.timezone,
          weeklyWindows: schedule.weeklyWindows
              .where((entry) => !identical(entry, item))
              .toList(),
          exceptions: schedule.exceptions,
        ),
      );
      _notice = 'Availability window removed.';
    });
  }

  Future<void> _removeException(ProfessionalAvailabilityException item) async {
    final current = _current;
    final schedule = current?.schedule;
    if (current == null || schedule == null || !current.enabled) return;
    await _mutate(() async {
      _current = await widget.availability.replace(
        current: current,
        input: ProfessionalAvailabilityScheduleInput(
          timezone: schedule.timezone,
          weeklyWindows: schedule.weeklyWindows,
          exceptions: schedule.exceptions
              .where((entry) => !identical(entry, item))
              .toList(),
        ),
      );
      _notice = 'Availability exception removed.';
    });
  }

  Future<void> _pauseAvailability() async {
    final current = _current;
    if (current == null || !current.enabled) return;
    await _mutate(() async {
      _current = await widget.availability.pause(current);
      _notice = 'Availability paused. Existing bookings were not changed.';
    });
  }

  Future<void> _resumeAvailability() async {
    final current = _current;
    final schedule = current?.schedule;
    if (current == null || schedule == null || current.enabled) return;
    await _mutate(() async {
      _current = await widget.availability.replace(
        current: current,
        input: ProfessionalAvailabilityScheduleInput(
          timezone: schedule.timezone,
          weeklyWindows: schedule.weeklyWindows,
          exceptions: schedule.exceptions,
        ),
      );
      _notice = 'Availability resumed.';
    });
  }

  bool _validTime(String value) =>
      RegExp(r'^([01][0-9]|2[0-3]):[0-5][0-9]$').hasMatch(value.trim());

  Future<void> _mutate(Future<void> Function() action) async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _error = null;
      _notice = null;
    });
    try {
      await action();
      if (!mounted) return;
      await _refresh();
    } on ApiException catch (error) {
      if (error.statusCode == 409 || error.statusCode == 428) {
        await _refresh();
        if (mounted)
          setState(
            () => _error = 'The server rejected a stale version. Latest state has been reloaded; review and retry explicitly.',
          );
      } else if (mounted) {
        setState(() => _error = error.message);
      }
    } catch (_) {
      if (mounted)
        setState(() => _error = 'The change could not be completed.');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_loading) {
      return const Center(
        child: CircularProgressIndicator(
          semanticsLabel: 'Loading professional management',
        ),
      );
    }
    final configuredMembership = _memberships.where(
      (item) => item.marketCode == widget.configuredMarketCode,
    );
    final canEnroll =
        widget.configuredMarketCode.isNotEmpty &&
        (configuredMembership.isEmpty ||
            configuredMembership.every(
              (item) => !item.active && item.marketEnabled,
            ));
    final eligibleMarkets = _memberships
        .where((item) => item.active && item.marketEnabled)
        .map((item) => item.marketCode)
        .toSet();
    final eligibleAreas = _serviceAreas
        .where(
          (item) =>
              item.active &&
              !item.isLegacyUnscoped &&
              eligibleMarkets.contains(item.marketCode),
        )
        .toList();
    final schedule = _current?.schedule;
    final canEditSchedule = schedule == null || schedule.enabled;
    final canSaveSchedule =
        !_busy &&
        canEditSchedule &&
        eligibleAreas.isNotEmpty &&
        _selectedServiceArea != null;

    return RefreshIndicator(
      onRefresh: _refresh,
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          if (_error != null)
            Semantics(
              liveRegion: true,
              child: Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ),
          if (_notice != null)
            Semantics(liveRegion: true, child: Text(_notice!)),
          const Text(
            'Market memberships',
            style: TextStyle(fontSize: 20, fontWeight: FontWeight.bold),
          ),
          const Text('Enrollment and deactivation are explicit actions.'),
          if (_memberships.isEmpty)
            const Text('No market memberships are registered.'),
          for (final item in _memberships)
            Card(
              child: ListTile(
                title: Text(item.marketCode),
                subtitle: Text(
                  '${item.active ? 'Active' : 'Inactive'} · market ${item.marketEnabled ? 'enabled' : 'disabled'} · version ${item.version}',
                ),
                trailing: item.active
                    ? IconButton(
                        tooltip: 'Deactivate ${item.marketCode}',
                        onPressed: _busy
                            ? null
                            : () => _deactivateMembership(item),
                        icon: const Icon(Icons.pause_circle_outline),
                      )
                    : const Icon(Icons.remove_circle_outline),
              ),
            ),
          if (canEnroll)
            FilledButton.tonal(
              onPressed: _busy ? null : _enroll,
              child: Text('Enroll in ${widget.configuredMarketCode}'),
            ),
          const Divider(height: 32),
          const Text(
            'Service areas',
            style: TextStyle(fontSize: 20, fontWeight: FontWeight.bold),
          ),
          if (_serviceAreas.isEmpty)
            const Text('No service areas are registered.'),
          for (final item in _serviceAreas)
            Card(
              child: ListTile(
                title: Text(
                  item.isLegacyUnscoped
                      ? 'Legacy unscoped area'
                      : '${item.regionCode} / ${item.cityCode} / ${item.areaCode}',
                ),
                subtitle: Text(
                  item.isLegacyUnscoped
                      ? 'Market unknown · read-only · version ${item.version}'
                      : '${item.marketCode} · ${item.active ? 'Active' : 'Inactive'} · version ${item.version}',
                ),
                trailing: item.active && !item.isLegacyUnscoped
                    ? Wrap(
                        children: [
                          IconButton(
                            tooltip: eligibleMarkets.contains(item.marketCode)
                                ? 'Edit service area'
                                : 'Edit requires active membership in an enabled market',
                            onPressed:
                                _busy ||
                                    !eligibleMarkets.contains(item.marketCode)
                                ? null
                                : () => _editServiceArea(item),
                            icon: const Icon(Icons.edit_outlined),
                          ),
                          IconButton(
                            tooltip: 'Deactivate service area',
                            onPressed: _busy
                                ? null
                                : () => _deactivateArea(item),
                            icon: const Icon(Icons.remove_circle_outline),
                          ),
                        ],
                      )
                    : null,
              ),
            ),
          DropdownButtonFormField<String>(
            initialValue: _selectedMarket,
            decoration: const InputDecoration(labelText: 'Enrolled market'),
            items: _memberships
                .where((item) => item.active && item.marketEnabled)
                .map(
                  (item) => DropdownMenuItem(
                    value: item.marketCode,
                    child: Text(item.marketCode),
                  ),
                )
                .toList(),
            onChanged: _busy
                ? null
                : (value) {
                    setState(() {
                      _selectedMarket = value;
                      _selectedRegion = null;
                      _selectedCity = null;
                      _selectedArea = null;
                      _regions = const [];
                      _cities = const [];
                      _areas = const [];
                    });
                    _loadRegions();
                  },
          ),
          DropdownButtonFormField<String>(
            initialValue: _selectedRegion,
            decoration: const InputDecoration(labelText: 'Region'),
            items: _regions
                .map(
                  (item) => DropdownMenuItem(
                    value: item.code,
                    child: Text(item.label),
                  ),
                )
                .toList(),
            onChanged: _busy
                ? null
                : (value) {
                    if (value == null) return;
                    setState(() {
                      _selectedRegion = value;
                      _selectedCity = null;
                      _selectedArea = null;
                      _cities = const [];
                      _areas = const [];
                    });
                    _loadCities(value);
                  },
          ),
          DropdownButtonFormField<String>(
            initialValue: _selectedCity,
            decoration: const InputDecoration(labelText: 'City'),
            items: _cities
                .map(
                  (item) => DropdownMenuItem(
                    value: item.code,
                    child: Text(item.label),
                  ),
                )
                .toList(),
            onChanged: _busy
                ? null
                : (value) {
                    if (value == null) return;
                    setState(() {
                      _selectedCity = value;
                      _selectedArea = null;
                      _areas = const [];
                    });
                    _loadAreas(value);
                  },
          ),
          DropdownButtonFormField<String>(
            initialValue: _selectedArea,
            decoration: const InputDecoration(labelText: 'Area'),
            items: _areas
                .map(
                  (item) => DropdownMenuItem(
                    value: item.code,
                    child: Text(item.label),
                  ),
                )
                .toList(),
            onChanged: _busy
                ? null
                : (value) => setState(() => _selectedArea = value),
          ),
          FilledButton(
            onPressed:
                _busy ||
                    _selectedMarket == null ||
                    !_memberships.any(
                      (item) =>
                          item.marketCode == _selectedMarket &&
                          item.active &&
                          item.marketEnabled,
                    ) ||
                    _selectedRegion == null ||
                    _selectedCity == null ||
                    _selectedArea == null
                ? null
                : _createServiceArea,
            child: const Text('Add service area'),
          ),
          const Divider(height: 32),
          const Text(
            'Availability schedule',
            style: TextStyle(fontSize: 20, fontWeight: FontWeight.bold),
          ),
          Text(
            schedule == null
                ? 'No schedule saved · version ${_current?.version ?? 0}'
                : '${schedule.enabled ? 'Enabled' : 'Paused'} · ${schedule.timezone} · version ${schedule.version}',
          ),
          if (schedule != null && !schedule.enabled)
            const Text(
              'Availability is paused. Resume it before editing; saving schedule changes activates it.',
            ),
          TextField(
            enabled: canEditSchedule,
            controller: _timezoneController,
            decoration: const InputDecoration(
              labelText: 'IANA timezone (for example Europe/Berlin)',
            ),
          ),
          DropdownButtonFormField<String>(
            initialValue: _selectedServiceArea,
            decoration: const InputDecoration(labelText: 'Active service area'),
            items: eligibleAreas
                .map(
                  (item) => DropdownMenuItem(
                    value: item.id,
                    child: Text('${item.marketCode}: ${item.areaCode}'),
                  ),
                )
                .toList(),
            onChanged: _busy
                ? null
                : (value) => setState(() => _selectedServiceArea = value),
          ),
          DropdownButtonFormField<int>(
            initialValue: _weekday,
            decoration: const InputDecoration(labelText: 'Weekday'),
            items: List.generate(
              7,
              (index) => DropdownMenuItem(
                value: index + 1,
                child: Text(
                  const [
                    'Monday',
                    'Tuesday',
                    'Wednesday',
                    'Thursday',
                    'Friday',
                    'Saturday',
                    'Sunday',
                  ][index],
                ),
              ),
            ),
            onChanged: !canEditSchedule
                ? null
                : (value) =>
                      setState(() => _weekday = value ?? DateTime.monday),
          ),
          TextField(
            enabled: canEditSchedule,
            controller: _startController,
            decoration: const InputDecoration(labelText: 'Start time (HH:MM)'),
          ),
          TextField(
            enabled: canEditSchedule,
            controller: _endController,
            decoration: const InputDecoration(labelText: 'End time (HH:MM)'),
          ),
          FilledButton(
            onPressed: canSaveSchedule ? _saveAvailability : null,
            child: const Text('Add weekly availability window'),
          ),
          for (final item in schedule?.weeklyWindows ?? const [])
            ListTile(
              title: Text(
                'Day ${item.weekday}: ${item.startTime}–${item.endTime}',
              ),
              subtitle: Text('Service area ${item.serviceAreaId}'),
              trailing: IconButton(
                tooltip: 'Remove availability window',
                onPressed: canEditSchedule ? () => _removeWindow(item) : null,
                icon: const Icon(Icons.delete_outline),
              ),
            ),
          const Divider(height: 16),
          const Text(
            'Date exceptions',
            style: TextStyle(fontWeight: FontWeight.bold),
          ),
          TextField(
            enabled: canEditSchedule,
            controller: _exceptionDateController,
            decoration: const InputDecoration(labelText: 'Date (YYYY-MM-DD)'),
          ),
          DropdownButtonFormField<String>(
            initialValue: _exceptionType,
            decoration: const InputDecoration(labelText: 'Exception type'),
            items: const [
              DropdownMenuItem(value: 'available', child: Text('Available')),
              DropdownMenuItem(
                value: 'unavailable',
                child: Text('Unavailable'),
              ),
            ],
            onChanged: !canEditSchedule
                ? null
                : (value) =>
                      setState(() => _exceptionType = value ?? 'unavailable'),
          ),
          TextField(
            enabled: canEditSchedule,
            controller: _exceptionStartController,
            decoration: const InputDecoration(
              labelText: 'Exception start (HH:MM)',
            ),
          ),
          TextField(
            enabled: canEditSchedule,
            controller: _exceptionEndController,
            decoration: const InputDecoration(
              labelText: 'Exception end (HH:MM)',
            ),
          ),
          OutlinedButton(
            onPressed: canSaveSchedule ? _addException : null,
            child: const Text('Add date exception'),
          ),
          for (final item in schedule?.exceptions ?? const [])
            ListTile(
              title: Text('${item.date}: ${item.type}'),
              subtitle: Text(
                '${item.startTime}–${item.endTime} · ${item.serviceAreaId}',
              ),
              trailing: IconButton(
                tooltip: 'Remove date exception',
                onPressed: canEditSchedule
                    ? () => _removeException(item)
                    : null,
                icon: const Icon(Icons.delete_outline),
              ),
            ),
          Wrap(
            spacing: 8,
            children: [
              OutlinedButton(
                onPressed: _busy || !(_current?.enabled ?? false)
                    ? null
                    : _pauseAvailability,
                child: const Text('Pause availability'),
              ),
              OutlinedButton(
                onPressed:
                    _busy ||
                        _current == null ||
                        schedule == null ||
                        _current!.enabled
                    ? null
                    : _resumeAvailability,
                child: const Text('Resume availability'),
              ),
            ],
          ),
          if (_busy)
            const LinearProgressIndicator(
              semanticsLabel: 'Updating professional management',
            ),
        ],
      ),
    );
  }
}

class ProfessionalGeographySelector extends StatefulWidget {
  const ProfessionalGeographySelector({
    required this.markets,
    required this.marketCode,
    required this.enabled,
    required this.onChanged,
    super.key,
  });

  final ProfessionalMarketRepository markets;
  final String marketCode;
  final bool enabled;
  final void Function(String? regionCode, String? cityCode, String? areaCode)
  onChanged;

  @override
  State<ProfessionalGeographySelector> createState() =>
      _ProfessionalGeographySelectorState();
}

class _ProfessionalGeographySelectorState
    extends State<ProfessionalGeographySelector> {
  List<GeographyNode> _regions = const [];
  List<GeographyNode> _cities = const [];
  List<GeographyNode> _areas = const [];
  String? _region;
  String? _city;
  String? _area;
  bool _loading = false;
  bool _unavailable = false;
  int _geographyRequestGeneration = 0;

  @override
  void initState() {
    super.initState();
    if (widget.enabled) _loadRegions();
  }

  @override
  void didUpdateWidget(covariant ProfessionalGeographySelector oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!widget.enabled || oldWidget.marketCode != widget.marketCode) {
      _geographyRequestGeneration++;
    }
    if (widget.enabled &&
        (!oldWidget.enabled || oldWidget.marketCode != widget.marketCode)) {
      _region = null;
      _city = null;
      _area = null;
      _regions = const [];
      _cities = const [];
      _areas = const [];
      _loadRegions();
    }
  }

  Future<List<GeographyNode>> _loadAll({
    required String marketCode,
    String? parent,
  }) async {
    final result = <GeographyNode>[];
    var offset = 0;
    String? resolvedLocale;
    while (true) {
      final page = await widget.markets.geography(
        marketCode: marketCode,
        locale: resolvedLocale,
        parentCode: parent,
        limit: 100,
        offset: offset,
      );
      resolvedLocale ??= page.resolvedLocale;
      result.addAll(page.nodes);
      if (page.nextOffset == null) return result;
      if (page.nextOffset! <= offset || page.nextOffset! > 10000) {
        throw const FormatException('Invalid geography pagination cursor.');
      }
      offset = page.nextOffset!;
    }
  }

  Future<void> _loadRegions() async {
    final request = ++_geographyRequestGeneration;
    final marketCode = widget.marketCode;
    if (!widget.enabled) return;
    setState(() {
      _loading = true;
      _unavailable = false;
      _regions = const [];
      _cities = const [];
      _areas = const [];
      _region = null;
      _city = null;
      _area = null;
    });
    try {
      final result = await _loadAll(marketCode: marketCode);
      if (!mounted ||
          request != _geographyRequestGeneration ||
          !widget.enabled ||
          marketCode != widget.marketCode)
        return;
      setState(() {
        _regions = result.where((node) => node.level == 'region').toList();
      });
    } catch (_) {
      if (mounted && request == _geographyRequestGeneration) {
        setState(() => _unavailable = true);
      }
    } finally {
      if (mounted && request == _geographyRequestGeneration) {
        setState(() => _loading = false);
      }
    }
  }

  Future<void> _loadChildren(String parent, String level) async {
    final request = ++_geographyRequestGeneration;
    final marketCode = widget.marketCode;
    setState(() => _loading = true);
    try {
      final result = await _loadAll(marketCode: marketCode, parent: parent);
      if (!mounted ||
          request != _geographyRequestGeneration ||
          !widget.enabled ||
          marketCode != widget.marketCode)
        return;
      setState(() {
        if (level == 'city') {
          _cities = result.where((node) => node.level == 'city').toList();
          _areas = const [];
          _city = null;
          _area = null;
        } else {
          _areas = result.where((node) => node.level == 'area').toList();
          _area = null;
        }
      });
    } catch (_) {
      if (mounted && request == _geographyRequestGeneration) {
        setState(() => _unavailable = true);
      }
    } finally {
      if (mounted && request == _geographyRequestGeneration) {
        setState(() => _loading = false);
      }
    }
  }

  void _notify() {
    widget.onChanged(_region, _city, _area);
  }

  @override
  Widget build(BuildContext context) {
    if (!widget.enabled) {
      return const ListTile(
        title: Text('Enroll in the configured market first'),
        subtitle: Text(
          'Geography selectors remain disabled until the server confirms active enrollment.',
        ),
      );
    }
    if (_unavailable) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text('The market geography catalog is unavailable.'),
          TextButton(
            onPressed: _loading ? null : _loadRegions,
            child: const Text('Retry geography catalog'),
          ),
        ],
      );
    }
    if (_regions.isEmpty && !_loading) {
      return const Text('The selected market has no published regions.');
    }
    return Column(
      children: [
        if (_loading)
          const LinearProgressIndicator(
            semanticsLabel: 'Loading market geography',
          ),
        DropdownButtonFormField<String>(
          initialValue: _region,
          decoration: const InputDecoration(labelText: 'Region'),
          items: _regions
              .map(
                (node) =>
                    DropdownMenuItem(value: node.code, child: Text(node.label)),
              )
              .toList(),
          onChanged: _loading
              ? null
              : (value) {
                  if (value == null) return;
                  setState(() {
                    _region = value;
                    _city = null;
                    _area = null;
                    _cities = const [];
                    _areas = const [];
                  });
                  _notify();
                  _loadChildren(value, 'city');
                },
        ),
        DropdownButtonFormField<String>(
          initialValue: _city,
          decoration: const InputDecoration(labelText: 'City'),
          items: _cities
              .map(
                (node) =>
                    DropdownMenuItem(value: node.code, child: Text(node.label)),
              )
              .toList(),
          onChanged: _loading
              ? null
              : (value) {
                  if (value == null) return;
                  setState(() {
                    _city = value;
                    _area = null;
                    _areas = const [];
                  });
                  _notify();
                  _loadChildren(value, 'area');
                },
        ),
        DropdownButtonFormField<String>(
          initialValue: _area,
          decoration: const InputDecoration(labelText: 'Area'),
          items: _areas
              .map(
                (node) =>
                    DropdownMenuItem(value: node.code, child: Text(node.label)),
              )
              .toList(),
          onChanged: _loading
              ? null
              : (value) {
                  setState(() => _area = value);
                  _notify();
                },
        ),
      ],
    );
  }
}
