import 'package:flutter_test/flutter_test.dart';
import 'package:name14/features/push/push_payload.dart';

void main() {
  const route = PushThreadRoute(
    app: 'dori-dock',
    space: 'work',
    threadId: '4F0C2B9A',
    seq: 42,
  );
  const fcmData = <String, dynamic>{
    'title': 'Dori 작업 완료',
    'body': '로그인 버그 수정',
    'app': 'dori-dock',
    'space': 'work',
    'thread': '4F0C2B9A',
    'seq': '42',
  };

  test('maps the APNs payload to its thread', () {
    expect(
      parsePushThreadRoute(<Object?, Object?>{
        'aps': <Object?, Object?>{
          'alert': <Object?, Object?>{'title': 'Dori 작업 완료', 'body': ''},
          'sound': 'default',
        },
        'name14': <Object?, Object?>{
          'app': 'dori-dock',
          'space': 'work',
          'thread': '4F0C2B9A',
          'seq': 42,
        },
      }),
      route,
    );
  });

  test('maps the FCM data map, and the notification made from it, to its '
      'thread', () {
    expect(parsePushThreadRoute(fcmData), route);

    final notification = parseFcmNotificationPayload(
      fcmData,
      pairing: 'dev_test',
    )!;
    expect(notification.title, 'Dori 작업 완료');
    expect(notification.body, '로그인 버그 수정');
    expect(
      parsePushThreadRoute(notification.serializedPayload),
      const PushThreadRoute(
        app: 'dori-dock',
        space: 'work',
        threadId: '4F0C2B9A',
        seq: 42,
        pairing: 'dev_test',
      ),
    );
  });

  test('only a repeated message shares its notification id', () {
    int idOf(Map<String, dynamic> data) =>
        parseFcmNotificationPayload(data, pairing: 'dev_test')!.notificationId;
    expect(idOf(Map<String, dynamic>.of(fcmData)), idOf(fcmData));
    expect(idOf({...fcmData, 'seq': '43'}), isNot(idOf(fcmData)));
  });

  final malformed = <String, Object?>{
    'nothing': null,
    'text that is not JSON': 'not json',
    'a JSON list': '[1]',
    'no routing fields': <String, Object?>{'aps': <String, Object?>{}},
    'name14 that is not a map': <String, Object?>{'name14': 'work'},
    'no space': <String, Object?>{
      'name14': <String, Object?>{'thread': '4F0C2B9A'},
    },
    'no thread': <String, Object?>{'space': 'work'},
    'blank thread': <String, Object?>{'space': 'work', 'thread': ' '},
    'thread that is not text': <String, Object?>{'space': 'work', 'thread': 7},
    'seq that is not a number': <String, Object?>{
      'space': 'work',
      'thread': '4F0C2B9A',
      'seq': 'x',
    },
  };
  for (final MapEntry(key: name, value: payload) in malformed.entries) {
    test('opens nothing for $name', () {
      expect(parsePushThreadRoute(payload), isNull);
    });
  }
}
