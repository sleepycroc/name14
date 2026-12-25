import 'package:material_ui/material_ui.dart';

import 'core/api_client.dart';
import 'features/devices/devices_screen.dart';
import 'features/home_placeholder.dart';
import 'features/pairing/pairing_screen.dart';
import 'features/settings/settings_screen.dart';

class Name14App extends StatefulWidget {
  const Name14App({
    super.key,
    required this.apiClient,
    this.initialRouteOverride,
  });

  final BridgeApiClient apiClient;
  final String? initialRouteOverride;

  static const String routeHome = '/';
  static const String routePairing = '/pairing';
  static const String routeDevices = '/devices';
  static const String routeSettings = '/settings';

  @override
  State<Name14App> createState() => _Name14AppState();
}

class _Name14AppState extends State<Name14App> with WidgetsBindingObserver {
  final GlobalKey<NavigatorState> _navigatorKey = GlobalKey<NavigatorState>();
  late BridgeConnectionPhase _lastPhase;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _lastPhase = widget.apiClient.phase;
    widget.apiClient.addListener(_handleClientChange);
  }

  @override
  void didUpdateWidget(covariant Name14App oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(oldWidget.apiClient, widget.apiClient)) {
      oldWidget.apiClient.removeListener(_handleClientChange);
      _lastPhase = widget.apiClient.phase;
      widget.apiClient.addListener(_handleClientChange);
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    widget.apiClient.removeListener(_handleClientChange);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      widget.apiClient.onAppResumed();
    }
  }

  void _handleClientChange() {
    final currentPhase = widget.apiClient.phase;
    if (_lastPhase != currentPhase) {
      _lastPhase = currentPhase;
      _navigatorKey.currentState?.popUntil((route) => route.isFirst);
    }
    if (mounted) {
      setState(() {});
    }
  }

  ThemeData _buildTheme(Brightness brightness) {
    final scheme = ColorScheme.fromSeed(
      seedColor: const Color(0xFF2B5B84),
      brightness: brightness,
    );
    return ThemeData(
      useMaterial3: true,
      colorScheme: scheme,
      appBarTheme: AppBarTheme(
        centerTitle: false,
        backgroundColor: scheme.surface,
        foregroundColor: scheme.onSurface,
        elevation: 0,
        scrolledUnderElevation: 1,
      ),
    );
  }

  Widget _buildRootScreen() {
    final override = widget.initialRouteOverride;
    if (override == Name14App.routeSettings) {
      return SettingsScreen(apiClient: widget.apiClient);
    }
    if (override == Name14App.routeDevices) {
      return DevicesScreen(apiClient: widget.apiClient);
    }
    if (override == Name14App.routePairing) {
      return PairingScreen(apiClient: widget.apiClient);
    }

    return switch (widget.apiClient.phase) {
      BridgeConnectionPhase.initializing => const Scaffold(
        body: Center(child: CircularProgressIndicator()),
      ),
      BridgeConnectionPhase.unpaired => PairingScreen(
        apiClient: widget.apiClient,
      ),
      BridgeConnectionPhase.paired => HomePlaceholderScreen(
        apiClient: widget.apiClient,
      ),
    };
  }

  Route<dynamic> _onGenerateRoute(RouteSettings settings) {
    return switch (settings.name) {
      Name14App.routeDevices => MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => DevicesScreen(apiClient: widget.apiClient),
      ),
      Name14App.routeSettings => MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => SettingsScreen(apiClient: widget.apiClient),
      ),
      Name14App.routePairing => MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => PairingScreen(apiClient: widget.apiClient),
      ),
      _ => MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => _buildRootScreen(),
      ),
    };
  }

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'name14',
      debugShowCheckedModeBanner: false,
      navigatorKey: _navigatorKey,
      theme: _buildTheme(Brightness.light),
      darkTheme: _buildTheme(Brightness.dark),
      onGenerateRoute: _onGenerateRoute,
    );
  }
}
