import 'package:flutter/services.dart';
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

Map<String, dynamic> _tapFrom(String? pairing) => {
  'pairing': ?pairing,
  'app': 'dori-dock',
  'space': 'work',
  'thread': '4F0C2B9A',
  'seq': 42,
};

final _tap = _tapFrom('pair_test');

class _Client extends FakeChatApiClient {
  _Client({required super.settingsStore, this.paired = true})
    : super(secureStore: InMemorySecureStore());

  bool paired;
  String deviceId = 'dev_test';
  bool hasPairingId = true;
  bool offline = false;

  @override
  BridgeConnectionPhase get phase =>
      paired ? BridgeConnectionPhase.paired : BridgeConnectionPhase.unpaired;

  @override
  PairingRecord? get pairing => paired
      ? PairingRecord(
          deviceId: deviceId,
          pairingId: hasPairingId ? deviceId.replaceFirst('dev', 'pair') : null,
          pushKey: 'key of $deviceId',
          hosts: super.pairing!.hosts,
          port: super.pairing!.port,
          fingerprint: super.pairing!.fingerprint,
          macName: super.pairing!.macName,
          retention: super.pairing!.retention,
        )
      : null;

  void completePairing({String as = 'dev_test'}) {
    deviceId = as;
    paired = true;
    notifyListeners();
  }

  Future<void> unpair() async {
    paired = false;
    await settingsStore.clearPushState(deviceId);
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
  Object? launchPayload;
  int permissionRequests = 0;
  String? tokenOnRegister;
  bool keychainFails = false;
  final List<String> calls = <String>[];

  @override
  Future<void> initialize({
    required void Function(String token) onToken,
    required void Function(Object? payload) onNotificationTap,
  }) async {
    this.onToken = onToken;
    onTap = onNotificationTap;
    if (launchPayload != null) onNotificationTap(launchPayload);
  }

  @override
  Future<void> requestPermission() async => permissionRequests += 1;

  @override
  Future<void> register({required String pairing, required String? key}) async {
    calls.add('register $pairing with $key');
    if (keychainFails) throw PlatformException(code: 'keychain');
    final token = tokenOnRegister;
    if (token != null) onToken(token);
  }

  @override
  Future<void> stop() async => calls.add('stop');
}

class _AndroidDriver implements AndroidPushPlatformDriver {
  final List<AndroidPushConfig> starts = <AndroidPushConfig>[];
  final List<String> calls = <String>[];
  Object? launchPayload;
  bool fcmReachable = true;
  late void Function(Object? payload) onTap;

  @override
  Future<void> initialize({
    required PairingRecord? Function() currentPairing,
    required void Function(Object? payload) onNotificationTap,
  }) async {
    onTap = onNotificationTap;
    if (launchPayload != null) onNotificationTap(launchPayload);
  }

  @override
  Future<void> cancelNotifications() async => calls.add('cancel');

  @override
  Future<bool> deleteToken() async {
    if (!fcmReachable) throw Exception('SERVICE_NOT_AVAILABLE');
    calls.add('deleteToken');
    return true;
  }

  @override
  Future<String?> getToken() async {
    calls.add('getToken');
    return 'fcm-token';
  }

  @override
  Future<void> requestPermission() async {}

  @override
  Future<void> startFirebase({
    required AndroidPushConfig config,
    required void Function(String token) onTokenRefresh,
  }) async {
    starts.add(config);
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

  test('pairing asks for permission once and posts the token', () async {
    final client = await _client(paired: false);
    final ios = _IosDriver()..tokenOnRegister = 'aa';
    await _controller(client, ios: ios).initialize();
    await pumpEventQueue();
    expect(ios.permissionRequests, 0);
    expect(client.postedPushTokens, isEmpty);

    client.completePairing();
    await pumpEventQueue();
    expect(ios.permissionRequests, 1);
    expect(client.postedPushTokens, [('apns', 'aa')]);
  });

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

  testWidgets('a tap on an ended pairing\'s notification does nothing after '
      're-pairing', (tester) async {
    final client = await _client();
    final android = _AndroidDriver();
    final controller = _controller(client, android: android);
    await controller.initialize();
    await tester.pumpWidget(
      Name14App(apiClient: client, pushController: controller),
    );
    await tester.pumpAndSettle();

    await client.unpair();
    await tester.pumpAndSettle();
    android.onTap(_tapFrom('pair_test'));
    client.completePairing(as: 'dev_new');
    await tester.pumpAndSettle();
    android.onTap(_tapFrom('pair_test'));
    await tester.pumpAndSettle();

    expect(find.byType(VoiceThreadSessionScreen), findsNothing);
    final methods = client.calls.map((call) => call.method);
    expect(methods, isNot(contains('threads.get')));
    expect(methods, isNot(contains('threads.markSeen')));

    android.onTap(_tapFrom('pair_new'));
    await tester.pumpAndSettle();
    expect(find.byType(VoiceThreadSessionScreen), findsOneWidget);
  });

  for (final (platform, pairing, opens) in [
    for (final platform in ['iOS', 'Android']) ...[
      (platform, null, false),
      (platform, 'pair_old', false),
      (platform, 'pair_test', true),
    ],
  ]) {
    testWidgets('launching $platform from a notification of pairing $pairing '
        '${opens ? 'opens its thread' : 'opens nothing'}', (tester) async {
      final client = await _client();
      final payload = _tapFrom(pairing);
      final controller = platform == 'iOS'
          ? _controller(client, ios: _IosDriver()..launchPayload = payload)
          : _controller(
              client,
              android: _AndroidDriver()..launchPayload = payload,
            );
      await controller.initialize();
      await tester.pumpWidget(
        Name14App(apiClient: client, pushController: controller),
      );
      await tester.pumpAndSettle();

      expect(
        find.byType(VoiceThreadSessionScreen),
        opens ? findsOneWidget : findsNothing,
      );
      expect(
        client.calls.any((call) => call.method == 'threads.markSeen'),
        opens,
      );
    });
  }

  test('unpairing clears notifications, options and tokens', () async {
    final client = await _client();
    client.pushConfig = _firebaseOptions;
    final android = _AndroidDriver();
    await _controller(client, android: android).initialize();
    android.calls.clear();

    await client.unpair();
    await pumpEventQueue();

    expect(android.calls, ['cancel', 'deleteToken']);
    final store = client.settingsStore;
    expect(store.loadPersistedAndroidPushConfig(), isNull);
    expect(
      store.loadRegisteredPushToken(deviceId: 'dev_test', provider: 'fcm'),
      isNull,
    );
    expect(store.hasStaleFcmToken, isFalse);
  });

  test('a token that could not be deleted while unpairing is deleted before '
      'the next pairing gets one', () async {
    final client = await _client();
    client.pushConfig = _firebaseOptions;
    final android = _AndroidDriver();
    await _controller(client, android: android).initialize();
    android
      ..fcmReachable = false
      ..calls.clear();
    await client.unpair();
    await pumpEventQueue();
    expect(android.calls, ['cancel']);

    android.fcmReachable = true;
    client.completePairing(as: 'dev_new');
    await pumpEventQueue();
    expect(android.calls, ['cancel', 'deleteToken', 'getToken']);
  });

  test(
    'iOS stops pushes on unpairing and registers again on pairing',
    () async {
      final client = await _client();
      final ios = _IosDriver()..tokenOnRegister = 'aa';
      await _controller(client, ios: ios).initialize();
      await client.unpair();
      client.completePairing(as: 'dev_new');
      await pumpEventQueue();
      // Also when iOS hands out the same token again.
      expect(client.postedPushTokens, [('apns', 'aa'), ('apns', 'aa')]);
      expect(ios.calls, [
        'register pair_test with key of dev_test',
        'stop',
        'register pair_new with key of dev_new',
      ]);
    },
  );

  test('a phone that cannot store the push key says so and tries again on the '
      'next sync', () async {
    final client = await _client();
    final ios = _IosDriver()
      ..tokenOnRegister = 'aa'
      ..keychainFails = true;
    final controller = _controller(client, ios: ios);
    await controller.initialize();
    expect(controller.statusMessage, isNotNull);
    expect(client.postedPushTokens, isEmpty);

    ios.keychainFails = false;
    await controller.sync();
    await pumpEventQueue();
    expect(controller.statusMessage, isNull);
    expect(client.postedPushTokens, [('apns', 'aa')]);
  });

  test('a pairing saved without an id does not register and asks to pair '
      'again', () async {
    final client = await _client();
    client.hasPairingId = false;
    final ios = _IosDriver();
    final controller = _controller(client, ios: ios);
    await controller.initialize();
    expect(ios.calls, isEmpty);
    expect(
      controller.statusMessage,
      PushNotificationController.needsPairingMessage,
    );
  });
}
