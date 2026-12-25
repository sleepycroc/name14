import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/events.dart';
import 'package:name14/features/thread/thread_screen.dart';

import '../helpers/fake_chat_api_client.dart';

const _olderButton = Key('thread_load_older_button');

Map<String, dynamic> _message(int n) => <String, dynamic>{
  'id': 'm$n',
  'role': 'dori',
  'source': 'cli',
  'createdAt': '2026-12-25T08:00:00Z',
  'laneKey': null,
  // Rows of different heights, so a position is not kept by accident.
  'segments': <Map<String, dynamic>>[
    <String, dynamic>{
      'type': 'text',
      'text': 'message $n${'\nline' * (n % 4)}',
    },
  ],
  'evidence': const <Map<String, dynamic>>[],
};

Finder _row(int n) => find.byKey(Key('message_dori_m$n'));

Future<FakeChatApiClient> _open(WidgetTester tester, int count) async {
  final client = await FakeChatApiClient.create(
    messagesByThread: <String, List<Map<String, dynamic>>>{
      'th': <Map<String, dynamic>>[
        for (var n = 1; n <= count; n++) _message(n),
      ],
    },
  );
  addTearDown(client.dispose);
  await tester.pumpWidget(
    MaterialApp(
      home: ThreadScreen(apiClient: client, space: 'work', threadId: 'th'),
    ),
  );
  await tester.pumpAndSettle();
  return client;
}

ScrollPosition _position(WidgetTester tester) => tester
    .state<ScrollableState>(
      find
          .descendant(
            of: find.byType(CustomScrollView),
            matching: find.byType(Scrollable),
          )
          .first,
    )
    .position;

Future<void> _scrollToTop(WidgetTester tester) async {
  _position(tester).jumpTo(_position(tester).minScrollExtent);
  await tester.pump();
}

List<Object?> _cursors(FakeChatApiClient client) => <Object?>[
  for (final call in client.calls)
    if (call.method == 'threads.get') call.params['before'],
];

Future<void> _emitChanged(WidgetTester tester, FakeChatApiClient client) async {
  client.emitEvent(
    const BridgeEvent(
      seq: 9,
      type: 'thread.changed',
      app: 'dori-dock',
      space: 'work',
      payload: <String, dynamic>{
        'thread': <String, dynamic>{'id': 'th'},
      },
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('reaching the top loads older pages without moving the messages on screen', (
    tester,
  ) async {
    final client = await _open(tester, 450);
    expect(_row(450), findsOneWidget);
    expect(_cursors(client), <Object?>[null]);

    final gate = client.olderPageGate = Completer<void>();
    await _scrollToTop(tester);
    expect(find.text('이전 메시지를 불러오는 중…'), findsOneWidget);
    final before = tester.getTopLeft(_row(251));
    gate.complete();
    await tester.pumpAndSettle();
    expect(tester.getTopLeft(_row(251)), before);
    expect(_row(250), findsOneWidget);
    expect(_cursors(client), <Object?>[null, 'm251']);

    // The rest of the thread, up to its first message.
    while (_row(1).evaluate().isEmpty) {
      final loaded = _cursors(client).length;
      await _scrollToTop(tester);
      await tester.pumpAndSettle();
      expect(_cursors(client).length, lessThanOrEqualTo(loaded + 1));
    }
    expect(_cursors(client), <Object?>[null, 'm251', 'm51']);
    expect(find.byKey(_olderButton), findsNothing);
  });

  testWidgets('a new message keeps the older pages and the place being read', (
    tester,
  ) async {
    final client = await _open(tester, 230);
    await _scrollToTop(tester);
    await tester.pumpAndSettle();
    await _scrollToTop(tester);
    final before = tester.getTopLeft(_row(1));

    client.messagesByThread['th']!.add(_message(231));
    await _emitChanged(tester, client);
    expect(tester.getTopLeft(_row(1)), before);

    _position(tester).jumpTo(_position(tester).maxScrollExtent);
    await tester.pumpAndSettle();
    expect(_row(231), findsOneWidget);
    // The latest page now starts at m32, and m31 stayed from the first one.
    await tester.scrollUntilVisible(
      _row(31),
      -400,
      scrollable: find.byType(Scrollable).first,
      maxScrolls: 200,
    );
    expect(_cursors(client), <Object?>[null, 'm31', null]);
  });

  testWidgets('a failed older page waits for a tap on 이전 메시지 불러오기', (
    tester,
  ) async {
    final client = await _open(tester, 205);
    client.olderPageGate = Completer<void>()
      ..completeError(const BridgeNetworkException('연결 끊김'));
    await _scrollToTop(tester);
    await tester.pumpAndSettle();
    expect(find.text('연결 끊김'), findsOneWidget);
    _position(tester).jumpTo(_position(tester).minScrollExtent + 5);
    await tester.pumpAndSettle();
    expect(_cursors(client), hasLength(2));

    await _scrollToTop(tester);
    await tester.tap(find.byKey(_olderButton));
    await tester.pumpAndSettle();
    expect(find.text('연결 끊김'), findsNothing);
    expect(_row(5), findsOneWidget);
    expect(_cursors(client), <Object?>[null, 'm6', 'm6']);
  });

  testWidgets('a thread of one page offers no older messages', (tester) async {
    final client = await _open(tester, 200);
    await _scrollToTop(tester);
    await tester.pumpAndSettle();
    expect(_row(1), findsOneWidget);
    expect(find.byKey(_olderButton), findsNothing);
    expect(_cursors(client), <Object?>[null]);
  });
}
