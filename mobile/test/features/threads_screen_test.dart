import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:name14/core/events.dart';
import 'package:name14/features/threads/threads_screen.dart';

import '../helpers/fake_chat_api_client.dart';

Map<String, dynamic> _threadJson({
  required String id,
  required String displayTitle,
  required String status,
  bool unseenDone = false,
}) {
  return <String, dynamic>{
    'id': id,
    'title': displayTitle,
    'displayTitle': displayTitle,
    'status': status,
    'createdAt': '2026-12-25T20:00:00Z',
    'updatedAt': '2026-12-25T21:00:00Z',
    'finishedAt': status == 'done' ? '2026-12-25T21:00:00Z' : null,
    'lastSeenAt': null,
    'laneKey': null,
    'laneStatus': null,
    'unseenDone': unseenDone,
  };
}

void main() {
  testWidgets(
    'ThreadsScreen groups working, waiting, and done sections, renders unseenDone dot, filters on search, and switches Doris',
    (tester) async {
      final client = await FakeChatApiClient.create(
        threadsBySpace: <String, List<Map<String, dynamic>>>{
          'work': <Map<String, dynamic>>[
            _threadJson(
              id: 't_work',
              displayTitle: '모바일 브리지 구현',
              status: 'working',
            ),
            _threadJson(
              id: 't_wait',
              displayTitle: '권한 문구 검토 대기',
              status: 'waiting',
            ),
            _threadJson(
              id: 't_done',
              displayTitle: '로그인 버그 수정',
              status: 'done',
              unseenDone: true,
            ),
          ],
          'personal': <Map<String, dynamic>>[
            _threadJson(
              id: 't_personal',
              displayTitle: '주말 여행 계획',
              status: 'done',
              unseenDone: false,
            ),
          ],
        },
      );
      addTearDown(client.dispose);

      String? openedSpace;
      String? openedThreadId;

      await tester.pumpWidget(
        MaterialApp(
          home: ThreadsScreen(
            apiClient: client,
            onOpenThread:
                (
                  _, {
                  required space,
                  required spaceName,
                  threadId,
                  initialTitle,
                }) async {
                  openedSpace = space;
                  openedThreadId = threadId;
                },
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Sections and thread titles are rendered.
      expect(find.text('업무 Dori'), findsOneWidget);
      expect(find.text('진행 중 (1)'), findsOneWidget);
      expect(find.text('대기 (1)'), findsOneWidget);
      expect(find.text('완료 (1)'), findsOneWidget);
      for (final (id, chip) in [
        ('t_work', '진행 중'),
        ('t_wait', '대기'),
        ('t_done', '완료'),
      ]) {
        expect(
          find.descendant(
            of: find.byKey(Key('thread_tile_$id')),
            matching: find.text(chip),
          ),
          findsOneWidget,
        );
      }
      expect(find.text('모바일 브리지 구현'), findsOneWidget);
      expect(find.text('권한 문구 검토 대기'), findsOneWidget);
      expect(find.text('로그인 버그 수정'), findsOneWidget);

      // Green dot appears only on unseenDone thread.
      expect(find.byKey(const Key('thread_unseen_dot_t_done')), findsOneWidget);
      expect(find.byKey(const Key('thread_unseen_dot_t_work')), findsNothing);

      // Search filters threads through threads.list query.
      await tester.enterText(
        find.byKey(const Key('threads_search_field')),
        '로그인',
      );
      await tester.pump(const Duration(milliseconds: 250));
      await tester.pumpAndSettle();

      expect(find.text('로그인 버그 수정'), findsOneWidget);
      expect(find.text('모바일 브리지 구현'), findsNothing);
      expect(find.text('권한 문구 검토 대기'), findsNothing);

      // Clearing search restores all sections.
      await tester.tap(find.byTooltip('검색어 지우기'));
      await tester.pumpAndSettle();
      expect(find.text('모바일 브리지 구현'), findsOneWidget);

      // New conversation button opens null threadId on current space.
      await tester.tap(find.byKey(const Key('threads_new_conversation_button')));
      await tester.pumpAndSettle();
      expect(openedSpace, 'work');
      expect(openedThreadId, isNull);

      // Switch Dori profile and verify persisted selection + reloaded threads.
      await tester.tap(find.byKey(const Key('dori_space_switcher')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('dori_space_item_personal')));
      await tester.pumpAndSettle();

      expect(find.text('개인 Dori'), findsOneWidget);
      expect(find.text('주말 여행 계획'), findsOneWidget);
      expect(find.text('로그인 버그 수정'), findsNothing);
      expect(client.settingsStore.loadSelectedSpace(), 'personal');

      // Live event updates list automatically.
      client.threadsBySpace['personal']!.add(
        _threadJson(
          id: 't_live',
          displayTitle: '실시간 추가된 대화',
          status: 'working',
        ),
      );
      client.emitEvent(
        const BridgeEvent(
          seq: 10,
          type: 'thread.changed',
          app: 'dori-dock',
          space: 'personal',
          payload: <String, dynamic>{},
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('실시간 추가된 대화'), findsOneWidget);

      // thread.done moves the thread to 완료 with its unseen dot.
      client.threadsBySpace['personal']!.last
        ..['status'] = 'done'
        ..['unseenDone'] = true;
      client.emitEvent(
        const BridgeEvent(
          seq: 11,
          type: 'thread.done',
          app: 'dori-dock',
          space: 'personal',
          payload: <String, dynamic>{},
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('완료 (2)'), findsOneWidget);
      expect(find.byKey(const Key('thread_unseen_dot_t_live')), findsOneWidget);

      // Pull to refresh fetches without any event.
      client.threadsBySpace['personal']!.add(
        _threadJson(
          id: 't_pulled',
          displayTitle: '당겨서 받은 대화',
          status: 'waiting',
        ),
      );
      await tester.fling(find.text('완료 (2)'), const Offset(0, 400), 1000);
      await tester.pumpAndSettle();
      expect(find.text('당겨서 받은 대화'), findsOneWidget);
    },
  );
}
