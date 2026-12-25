// allow: SIZE_OK — root widget owning theme, routes and which thread is open
import 'dart:async';

import 'package:material_ui/material_ui.dart';

import 'core/api_client.dart';
import 'core/demo_mode.dart';
import 'features/devices/devices_screen.dart';
import 'features/pairing/pairing_screen.dart';
import 'features/push/push_controller.dart';
import 'features/settings/settings_screen.dart';
import 'features/threads/threads_screen.dart';
import 'features/voice/voice_thread_session_screen.dart';

class Name14App extends StatefulWidget {
  const Name14App({
    super.key,
    required this.apiClient,
    this.pushController,
    this.initialRouteOverride,
  });

  final BridgeApiClient apiClient;
  final PushNotificationController? pushController;
  final String? initialRouteOverride;

  static const String routeHome = '/';
  static const String routePairing = '/pairing';
  static const String routeDevices = '/devices';
  static const String routeSettings = '/settings';
  static const String routeDemoThread = '/demo/thread';
  static const String routeDemoComposer = '/demo/composer';
  static const String routeDemoVoice = '/demo/voice';

  @override
  State<Name14App> createState() => _Name14AppState();
}

class _Name14AppState extends State<Name14App> with WidgetsBindingObserver {
  final GlobalKey<NavigatorState> _navigatorKey = GlobalKey<NavigatorState>();
  late BridgeConnectionPhase _lastPhase;
  (String space, String threadId)? _openThread;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _lastPhase = widget.apiClient.phase;
    widget.apiClient.addListener(_handleClientChange);
    widget.pushController?.addListener(_openTappedThread);
    WidgetsBinding.instance.addPostFrameCallback((_) => _openTappedThread());
  }

  @override
  void didUpdateWidget(covariant Name14App oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(oldWidget.apiClient, widget.apiClient)) {
      oldWidget.apiClient.removeListener(_handleClientChange);
      _lastPhase = widget.apiClient.phase;
      widget.apiClient.addListener(_handleClientChange);
    }
    if (!identical(oldWidget.pushController, widget.pushController)) {
      oldWidget.pushController?.removeListener(_openTappedThread);
      widget.pushController?.addListener(_openTappedThread);
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    widget.apiClient.removeListener(_handleClientChange);
    widget.pushController?.removeListener(_openTappedThread);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      widget.apiClient.onAppResumed();
      unawaited(widget.pushController?.sync());
    } else if (state == AppLifecycleState.paused) {
      widget.apiClient.onAppPaused();
    }
  }

  void _handleClientChange() {
    final currentPhase = widget.apiClient.phase;
    if (_lastPhase != currentPhase) {
      _lastPhase = currentPhase;
      _navigatorKey.currentState?.popUntil((route) => route.isFirst);
      _openTappedThread();
    }
  }

  /// Opens the thread of a tapped notification. Until the app is paired and on
  /// screen the controller keeps it, and the next change tries again.
  void _openTappedThread() {
    final navigator = _navigatorKey.currentState;
    if (!mounted ||
        navigator == null ||
        widget.apiClient.phase != BridgeConnectionPhase.paired) {
      return;
    }
    final route = widget.pushController?.takePendingRoute();
    if (route == null || _openThread == (route.space, route.threadId)) {
      return;
    }
    navigator.popUntil((route) => route.isFirst);
    unawaited(
      _pushThread(navigator, space: route.space, threadId: route.threadId),
    );
  }

  Future<void> _pushThread(
    NavigatorState navigator, {
    required String space,
    String? spaceName,
    String? threadId,
    String? initialTitle,
  }) async {
    final thread = threadId == null ? null : (space, threadId);
    _openThread = thread;
    await navigator.push<void>(
      MaterialPageRoute<void>(
        builder: (_) => VoiceThreadSessionScreen(
          apiClient: widget.apiClient,
          space: space,
          spaceName: spaceName,
          threadId: threadId,
          initialTitle: initialTitle,
        ),
      ),
    );
    if (_openThread == thread) {
      _openThread = null;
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

  Widget _storageRetry() {
    final client = widget.apiClient;
    return Scaffold(
      body: SafeArea(
        child: Center(
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  client.unpairedNotice ?? '저장된 연결 정보를 읽지 못했어요.',
                  textAlign: TextAlign.center,
                ),
                const SizedBox(height: 16),
                OutlinedButton(
                  onPressed: () => client.initialize(),
                  child: const Text('다시 시도'),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Future<void> _openThreadFromHome(
    BuildContext context, {
    required String space,
    required String spaceName,
    String? threadId,
    String? initialTitle,
  }) {
    return _pushThread(
      Navigator.of(context),
      space: space,
      spaceName: spaceName,
      threadId: threadId,
      initialTitle: initialTitle,
    );
  }

  Widget? _buildDebugDemoOverride(String? override) {
    Widget? screen;
    assert(() {
      if (!isDebugDemoEnabled || override == null) return true;
      if (override == Name14App.routeDemoThread) {
        screen = VoiceThreadSessionScreen(
          apiClient: widget.apiClient,
          space: 'work',
          spaceName: '업무 Dori',
          threadId: '4F0C2B9A',
          initialTitle: '로그인 버그 수정',
        );
      } else if (override == Name14App.routeDemoComposer) {
        screen = VoiceThreadSessionScreen(
          apiClient: widget.apiClient,
          space: 'work',
          spaceName: '업무 Dori',
          threadId: null,
          initialAttachments: const [DemoBridgeApiClient.sampleDraftBlob],
        );
      } else if (override == Name14App.routeDemoVoice) {
        screen = VoiceThreadSessionScreen(
          apiClient: widget.apiClient,
          space: 'work',
          spaceName: '업무 Dori',
          threadId: '4F0C2B9A',
          initialTitle: '로그인 버그 수정',
          speechInput: DemoSpeechInput(),
          speechOutput: const DemoSpeechOutput(),
          autoStartVoiceConversation: true,
        );
      }
      return true;
    }());
    return screen;
  }

  Widget _buildRootScreen() {
    if (widget.apiClient.cleanupPending) return _storageRetry();
    final override = widget.initialRouteOverride;
    final demoScreen = _buildDebugDemoOverride(override);
    if (demoScreen != null) {
      return demoScreen;
    }
    if (override == Name14App.routeSettings) {
      return SettingsScreen(
        apiClient: widget.apiClient,
        pushController: widget.pushController,
      );
    }
    if (override == Name14App.routeDevices) {
      return DevicesScreen(apiClient: widget.apiClient);
    }
    if (override == Name14App.routePairing) {
      return PairingScreen(apiClient: widget.apiClient);
    }

    return switch (widget.apiClient.phase) {
      BridgeConnectionPhase.storageError => _storageRetry(),
      BridgeConnectionPhase.initializing => const Scaffold(
        body: Center(child: CircularProgressIndicator()),
      ),
      BridgeConnectionPhase.unpaired => PairingScreen(
        apiClient: widget.apiClient,
      ),
      BridgeConnectionPhase.paired => ThreadsScreen(
        apiClient: widget.apiClient,
        onOpenThread: _openThreadFromHome,
      ),
    };
  }

  Route<dynamic> _onGenerateRoute(RouteSettings settings) {
    final demoRoute = _buildDebugDemoOverride(settings.name);
    if (demoRoute != null) {
      return MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => demoRoute,
      );
    }
    return switch (settings.name) {
      Name14App.routeDevices => MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => DevicesScreen(apiClient: widget.apiClient),
      ),
      Name14App.routeSettings => MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => SettingsScreen(
          apiClient: widget.apiClient,
          pushController: widget.pushController,
        ),
      ),
      Name14App.routePairing => MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => PairingScreen(apiClient: widget.apiClient),
      ),
      _ => MaterialPageRoute<void>(
        settings: settings,
        builder: (_) => ListenableBuilder(
          listenable: widget.apiClient,
          builder: (_, _) => _buildRootScreen(),
        ),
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
