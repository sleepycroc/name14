import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:name14/app.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/identity.dart';
import 'package:name14/core/pairing_state.dart';
import 'package:name14/core/settings_store.dart';
import 'package:name14/features/push/push_config.dart';
import 'package:name14/features/push/push_controller.dart';
import 'package:name14/features/push/push_platform_driver.dart';
import 'package:name14/features/settings/settings_screen.dart';
import 'package:name14/features/voice/voice_thread_session_screen.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../helpers/fake_chat_api_client.dart';

const _firebaseOptions = <String, dynamic>{
  'apiKey': 'key',
  'appId': '1:1:android:1',
  'senderId': '1',
  'projectId': 'name14-test',
};

const _tap = <String, dynamic>{
  'name14': <String, dynamic>{
    'app': 'dori-dock',
    'space': 'work',
    'thread': '4F0C2B9A',
    'seq': 42,
  },
};

class _Client extends FakeChatApiClient {
  _Client({required super.settingsStore, this.paired = true})
    : super(secureStore: InMemorySecureStore());

  bool paired;
  bool offline = false;

  @override
  BridgeConnectionPhase get phase =>
      paired ? BridgeConnectionPhase.paired : BridgeConnectionPhase.unpaired;

  @override
  PairingRecord? get pairing => paired ? super.pairing : null;

  void completePairing() {
    paired = true;
    notifyListeners();
  }

  @override
  Future<void> registerPushToken({
    required String provider,
    required String token,
  }) async {
    if (offline) throw const BridgeNetworkException('offline');
    await super.registerPushToken(provider: provider, token: token);
  }
}

class _IosDriver implements IosPushPlatformDriver {
  late void Function(String token) onToken;
  late void Function(Object? payload) onTap;
  int permissionRequests = 0;

  @override
  Future<void> initialize({
    required void Function(String token) onToken,
    required void Function(Object? payload) onNotificationTap,
  }) async {
    this.onToken = onToken;
    onTap = onNotificationTap;
  }

  @override
  Future<void> requestPermission() async => permissionRequests += 1;
}

class _AndroidDriver implements AndroidPushPlatformDriver {
  final List<AndroidPushConfig> starts = <AndroidPushConfig>[];

  @override
  Future<void> initialize({
    required void Function(Object? payload) onNotificationTap,
  }) async {}

  @override
  Future<void> requestPermission() async {}

  @override
  Future<String?> startFirebase({
    required AndroidPushConfig config,
    required void Function(String token) onTokenRefresh,
  }) async {
    starts.add(config);
    return 'fcm-token';
  }

  @override
  Future<void> stopFirebase() async {}
}

Future<_Client> _client({bool paired = true}) async {
  SharedPreferences.setMockInitialValues(<String, Object>{});
  final client = _Client(
    settingsStore: AppSettingsStore(await SharedPreferences.getInstance()),
    paired: paired,
  );
  addTearDown(client.dispose);
  return client;
}

PushNotificationController _controller(
  _Client client, {
  _IosDriver? ios,
  _AndroidDriver? android,
}) {
  final controller = PushNotificationController(
    apiClient: client,
    platform: ios != null ? TargetPlatform.iOS : TargetPlatform.android,
    iosDriver: ios ?? _IosDriver(),
    androidDriver: android ?? _AndroidDriver(),
  );
  addTearDown(controller.dispose);
  return controller;
}

void main() {
  testWidgets('an empty push-config leaves FCM off and says so in settings', (
    tester,
  ) async {
    final client = await _client();
    final android = _AndroidDriver();
    final controller = _controller(client, android: android);
    await controller.initialize();

    await tester.pumpWidget(
      MaterialApp(
        home: SettingsScreen(apiClient: client, pushController: controller),
      ),
    );
    await tester.pumpAndSettle();

    expect(android.starts, isEmpty);
    expect(client.postedPushTokens, isEmpty);
    expect(find.text('알림 설정 필요 (Mac에서 Firebase 설정)'), findsOneWidget);
  });

  test('push-config options start FCM and stay stored for the background '
      'handler', () async {
    final client = await _client();
    client.pushConfig = _firebaseOptions;
    final android = _AndroidDriver();
    final controller = _controller(client, android: android);
    await controller.initialize();

    final expected = AndroidPushConfig.tryParse(_firebaseOptions);
    expect(android.starts, [expected]);
    expect(
      AndroidPushConfig.tryDecode(
        client.settingsStore.loadPersistedAndroidPushConfig(),
      ),
      expected,
    );
    expect(client.postedPushTokens, [('fcm', 'fcm-token')]);
    expect(controller.statusMessage, isNull);
  });

  test('each token is posted once, also after an app restart', () async {
    final client = await _client();
    final ios = _IosDriver();
    await _controller(client, ios: ios).initialize();
    ios
      ..onToken('aa')
      ..onToken('aa');
    await pumpEventQueue();
    ios.onToken('bb');
    await pumpEventQueue();

    final restarted = _IosDriver();
    await _controller(client, ios: restarted).initialize();
    restarted.onToken('bb');
    await pumpEventQueue();

    expect(client.postedPushTokens, [('apns', 'aa'), ('apns', 'bb')]);
  });

  test('a token that could not be posted is posted on the next sync', () async {
    final client = await _client();
    client.offline = true;
    final ios = _IosDriver();
    final controller = _controller(client, ios: ios);
    await controller.initialize();
    ios.onToken('aa');
    await pumpEventQueue();
    expect(controller.statusMessage, isNotNull);

    client.offline = false;
    await controller.sync();
    expect(client.postedPushTokens, [('apns', 'aa')]);
    expect(controller.statusMessage, isNull);
  });

  test(
    'pairing asks for permission once and posts the waiting token',
    () async {
      final client = await _client(paired: false);
      final ios = _IosDriver();
      await _controller(client, ios: ios).initialize();
      ios.onToken('aa');
      await pumpEventQueue();
      expect(ios.permissionRequests, 0);
      expect(client.postedPushTokens, isEmpty);

      client.completePairing();
      await pumpEventQueue();
      expect(ios.permissionRequests, 1);
      expect(client.postedPushTokens, [('apns', 'aa')]);
    },
  );

  testWidgets('a tap opens its thread once, at launch and while running', (
    tester,
  ) async {
    final client = await _client();
    final ios = _IosDriver();
    final controller = _controller(client, ios: ios);
    await controller.initialize();
    ios.onTap(_tap);

    await tester.pumpWidget(
      Name14App(apiClient: client, pushController: controller),
    );
    await tester.pumpAndSettle();
    final opened = tester.widget<VoiceThreadSessionScreen>(
      find.byType(VoiceThreadSessionScreen),
    );
    expect((opened.space, opened.threadId), ('work', '4F0C2B9A'));

    ios.onTap(_tap);
    await tester.pumpAndSettle();
    await tester.pageBack();
    await tester.pumpAndSettle();
    expect(find.byType(VoiceThreadSessionScreen), findsNothing);

    ios.onTap(_tap);
    await tester.pumpAndSettle();
    expect(find.byType(VoiceThreadSessionScreen), findsOneWidget);
  });
}
