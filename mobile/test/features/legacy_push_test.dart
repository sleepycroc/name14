import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

import '../helpers/legacy_push_parser.dart' as legacy;

void main() {
  // The Go dispatcher test checks that the daemon sends exactly this fixture to
  // a phone that paired without a push key.
  final data = Map<String, dynamic>.from(
    jsonDecode(
      File('../proto/fixtures/push-fcm-data.no-key.json').readAsStringSync(),
    ) as Map,
  );

  // The old client shows a push exactly when this returns something.
  legacy.FcmNotificationPayload? shown(Map<String, dynamic> data) =>
      legacy.parseFcmNotificationPayload(data, pairing: 'dev_test');

  test('the previous Android client shows the generic alert and opens the '
      'thread', () {
    final alert = shown(data)!;
    expect(alert.title, 'Dori 작업 완료');
    expect(alert.body, isEmpty);
    final tapped = legacy.parsePushThreadRoute(alert.serializedPayload)!;
    expect(
      (tapped.app, tapped.space, tapped.threadId, tapped.pairing),
      ('dori-dock', 'work', '4F0C2B9A', 'dev_test'),
    );
  });

  test('a second completion of the same thread is a new notification', () {
    expect(
      shown({...data, 'seq': '43'})!.notificationId,
      isNot(shown(data)!.notificationId),
    );
  });

  for (final field in ['space', 'thread']) {
    test('it would show nothing without $field', () {
      expect(shown({...data}..remove(field)), isNull);
    });
  }
}
