import 'dart:convert';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/services.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:name14/core/pairing_state.dart';
import 'package:name14/core/settings_store.dart';
import 'package:name14/features/push/android_push_background.dart';
import 'package:name14/features/push/push_payload.dart';
import 'package:shared_preferences/shared_preferences.dart';

const _pairing = PairingRecord(
  deviceId: 'dev_test',
  pairingId: 'pair_test',
  hosts: <String>['100.104.202.112'],
  port: 7414,
  fingerprint:
      'c0ffee00112233445566778899aabbccddeeff00112233445566778899aabbcc',
  macName: 'MacBook Pro',
  retention: RetentionPolicy.idle30Days,
);

RemoteMessage _messageFor(String? pairing) => RemoteMessage(
  data: <String, dynamic>{
    'title': 'Dori 작업 완료',
    'body': '로그인 버그 수정',
    'pairing': ?pairing,
    'app': 'dori-dock',
    'space': 'work',
    'thread': '4F0C2B9A',
    'seq': '42',
  },
);

final _message = _messageFor('pair_test');

void main() {
  final binding = TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('dexterous.com/flutter/local_notifications');
  late List<MethodCall> calls;
  Future<void> Function()? onShow;

  Iterable<MethodCall> named(String method) =>
      calls.where((call) => call.method == method);

  setUp(() {
    AndroidFlutterLocalNotificationsPlugin.registerWith();
    calls = <MethodCall>[];
    onShow = null;
    binding.defaultBinaryMessenger.setMockMethodCallHandler(channel, (
      call,
    ) async {
      calls.add(call);
      if (call.method == 'show') await onShow?.call();
      return call.method == 'initialize' ? true : null;
    });
  });

  void store({
    bool paired = true,
    bool prefsMark = false,
    bool secureMark = false,
  }) {
    SharedPreferences.setMockInitialValues(<String, Object>{
      if (prefsMark) AppSettingsStore.unpairedKey: 'dev_test',
    });
    FlutterSecureStorage.setMockInitialValues(<String, String>{
      if (paired) PairingStore.storageKey: jsonEncode(_pairing.toJson()),
      if (secureMark) AppSettingsStore.unpairedKey: 'dev_test',
    });
  }

  final receivers = <String, Future<void> Function(RemoteMessage)>{
    'in the background': firebaseMessagingBackgroundHandler,
    'while the app is open': (message) => showAndroidNotificationForData(
      FlutterLocalNotificationsPlugin(),
      message.data,
      () => _pairing.pairingId,
    ),
  };
  for (final MapEntry(key: state, value: receive) in receivers.entries) {
    test('a message for this pairing is shown $state', () async {
      store();
      await receive(_message);
      final arguments = named('show').single.arguments as Map<Object?, Object?>;
      expect(parsePushThreadRoute(arguments['payload'])!.pairing, 'pair_test');
      expect(named('cancel'), isEmpty);
    });

    test('a message for another pairing, or for none, is not shown '
        '$state', () async {
      store();
      await receive(_messageFor('pair_other'));
      await receive(_messageFor(null));
      expect(named('show'), isEmpty);
    });
  }

  test('a late message is not shown once either store marks the revocation, or '
      'without a pairing', () async {
    store(prefsMark: true);
    await firebaseMessagingBackgroundHandler(_message);
    store(secureMark: true);
    await firebaseMessagingBackgroundHandler(_message);
    store(paired: false);
    await firebaseMessagingBackgroundHandler(_message);
    expect(named('show'), isEmpty);
  });

  test(
    'a revocation written while a message is being shown removes it',
    () async {
      store();
      onShow = () => const FlutterSecureStorage().write(
        key: AppSettingsStore.unpairedKey,
        value: 'dev_test',
      );
      await firebaseMessagingBackgroundHandler(_message);
      expect(named('show'), hasLength(1));
      expect(named('cancel'), hasLength(1));
    },
  );
}
