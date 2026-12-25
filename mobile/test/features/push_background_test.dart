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

import '../helpers/sealed_push.dart';

final _pairing = PairingRecord(
  deviceId: 'dev_test',
  pairingId: 'pair_test',
  pushKey: testPushKey,
  hosts: const <String>['100.104.202.112'],
  port: 7414,
  fingerprint:
      'c0ffee00112233445566778899aabbccddeeff00112233445566778899aabbcc',
  macName: 'MacBook Pro',
  retention: RetentionPolicy.idle30Days,
);

Future<RemoteMessage> _messageFor(
  String? pairing, {
  String sealedFor = 'pair_test',
  String? key,
}) async => RemoteMessage(
  messageId: 'message-1',
  data: <String, dynamic>{
    'title': 'Dori 작업 완료',
    'pairing': ?pairing,
    'sealed': await sealPush(
      const {
        'title': '로그인 버그 수정',
        'app': 'dori-dock',
        'space': 'work',
        'thread': '4F0C2B9A',
        'seq': 42,
      },
      pairing: sealedFor,
      key: key,
    ),
  },
);

void main() {
  final binding = TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('dexterous.com/flutter/local_notifications');
  late RemoteMessage message;
  late List<MethodCall> calls;
  Future<void> Function()? onShow;

  Iterable<MethodCall> named(String method) =>
      calls.where((call) => call.method == method);

  setUp(() async {
    message = await _messageFor('pair_test');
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
    bool keyed = true,
    bool prefsMark = false,
    bool secureMark = false,
  }) {
    SharedPreferences.setMockInitialValues(<String, Object>{
      if (prefsMark) AppSettingsStore.unpairedKey: 'dev_test',
    });
    FlutterSecureStorage.setMockInitialValues(<String, String>{
      if (paired)
        PairingStore.storageKey: jsonEncode({
          ..._pairing.toJson(),
          if (!keyed) 'pushKey': null,
        }),
      if (secureMark) AppSettingsStore.unpairedKey: 'dev_test',
    });
  }

  final receivers = <String, Future<void> Function(RemoteMessage)>{
    'in the background': firebaseMessagingBackgroundHandler,
    'while the app is open': (message) => showAndroidNotification(
      FlutterLocalNotificationsPlugin(),
      message,
      () => _pairing,
    ),
  };
  for (final MapEntry(key: state, value: receive) in receivers.entries) {
    test('a message for this pairing is decrypted and shown $state', () async {
      store();
      await receive(message);
      final arguments = named('show').single.arguments as Map<Object?, Object?>;
      expect(arguments['title'], 'Dori 작업 완료');
      expect(arguments['body'], '로그인 버그 수정');
      final route = parsePushThreadRoute(arguments['payload'])!;
      expect((route.pairing, route.threadId), ('pair_test', '4F0C2B9A'));
      expect(named('cancel'), isEmpty);
    });

    test('a message for another pairing, for none, or with another key is not '
        'shown $state', () async {
      store();
      await receive(await _messageFor('pair_other', sealedFor: 'pair_other'));
      await receive(await _messageFor(null));
      await receive(await _messageFor('pair_test', sealedFor: 'pair_other'));
      await receive(
        await _messageFor('pair_test', key: base64Encode(List.filled(32, 8))),
      );
      expect(named('show'), isEmpty);
    });
  }

  test(
    'a pairing without a key gets the generic alert for each message',
    () async {
      store(keyed: false);
      for (final id in ['message-1', 'message-2']) {
        await firebaseMessagingBackgroundHandler(
          RemoteMessage(
            messageId: id,
            data: const {'title': 'Dori 작업 완료', 'pairing': 'pair_test'},
          ),
        );
      }
      final shown = [
        for (final call in named('show'))
          call.arguments as Map<Object?, Object?>,
      ];
      expect(shown.map((a) => a['title']), everyElement('Dori 작업 완료'));
      expect(shown.map((a) => a['body']), everyElement(isNull));
      expect(shown.map((a) => parsePushThreadRoute(a['payload'])), [
        null,
        null,
      ]);
      expect(shown.map((a) => a['id']).toSet(), hasLength(2));
    },
  );

  test('a late message is not shown once either store marks the revocation, or '
      'without a pairing', () async {
    store(prefsMark: true);
    await firebaseMessagingBackgroundHandler(message);
    store(secureMark: true);
    await firebaseMessagingBackgroundHandler(message);
    store(paired: false);
    await firebaseMessagingBackgroundHandler(message);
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
      await firebaseMessagingBackgroundHandler(message);
      expect(named('show'), hasLength(1));
      expect(named('cancel'), hasLength(1));
    },
  );
}
