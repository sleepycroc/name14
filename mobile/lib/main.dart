import 'dart:async';
import 'dart:io';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'app.dart';
import 'core/api_client.dart';
import 'core/demo_mode.dart';
import 'core/identity.dart';
import 'core/settings_store.dart';
import 'features/push/android_push_background.dart';
import 'features/push/push_controller.dart';

const String _compileTimeInitialRoute = String.fromEnvironment(
  'NAME14_INITIAL_ROUTE',
);

String? _resolveInitialRouteOverride(List<String> args) {
  var isDebug = false;
  assert(() {
    isDebug = true;
    return true;
  }());
  if (!isDebug) {
    return null;
  }
  if (_compileTimeInitialRoute.isNotEmpty) {
    return _compileTimeInitialRoute;
  }
  for (var i = 0; i < args.length; i++) {
    final arg = args[i];
    if (arg.startsWith('--initial-route=')) {
      final value = arg.substring('--initial-route='.length).trim();
      if (value.isNotEmpty) {
        return value;
      }
    } else if (arg == '--initial-route' && i + 1 < args.length) {
      final value = args[i + 1].trim();
      if (value.isNotEmpty) {
        return value;
      }
    }
  }
  final envRoute =
      Platform.environment['NAME14_INITIAL_ROUTE'] ??
      Platform.environment['SIMCTL_CHILD_NAME14_INITIAL_ROUTE'];
  if (envRoute != null && envRoute.isNotEmpty) {
    return envRoute;
  }
  return null;
}

BridgeApiClient _createApiClient(SharedPreferences prefs) {
  final settingsStore = AppSettingsStore(prefs);
  BridgeApiClient? demoClient;
  assert(() {
    if (isDebugDemoEnabled) {
      demoClient = DemoBridgeApiClient(
        secureStore: InMemorySecureStore(),
        settingsStore: settingsStore,
      );
    }
    return true;
  }());
  return demoClient ??
      BridgeApiClient(
        secureStore: const FlutterKeyValueSecureStore(),
        settingsStore: settingsStore,
      );
}

Future<void> main(List<String> args) async {
  WidgetsFlutterBinding.ensureInitialized();
  if (Platform.isAndroid) {
    FirebaseMessaging.onBackgroundMessage(firebaseMessagingBackgroundHandler);
  }
  final prefs = await SharedPreferences.getInstance();
  final apiClient = _createApiClient(prefs);
  await apiClient.initialize();

  final pushController = PushNotificationController(apiClient: apiClient);
  // Talks to the Mac, so the first frame must not wait for it.
  unawaited(pushController.initialize());

  runApp(
    Name14App(
      apiClient: apiClient,
      pushController: pushController,
      initialRouteOverride: _resolveInitialRouteOverride(args),
    ),
  );
}
