// allow: SIZE_OK — one fixture drives every thread, reconnect and speech rule of the session screen
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/events.dart';
import 'package:name14/features/voice/speech_engine.dart';
import 'package:name14/features/voice/voice_thread_session_screen.dart';

import '../helpers/fake_chat_api_client.dart';
import '../helpers/fake_speech.dart';

const _header = Key('thread_header_voice_button');
const _banner = Key('voice_conversation_banner');
const _waiting = Key('composer_waiting_text');
const _offline = BridgeNetworkException('연결 끊김');

class _Session {
  _Session(this.tester, this.client);

  final WidgetTester tester;
  final FakeChatApiClient client;
  final FakeSpeechInput speech = FakeSpeechInput();
  final FakeSpeechOutput tts = FakeSpeechOutput();

  static Future<_Session> open(WidgetTester tester, {String? thread}) async {
    final client = await FakeChatApiClient.create();
    addTearDown(client.dispose);
    final session = _Session(tester, client);
    await tester.pumpWidget(
      MaterialApp(
        home: VoiceThreadSessionScreen(
          apiClient: client,
          space: 'work',
          threadId: thread,
          speechInput: session.speech,
          speechOutput: session.tts,
        ),
      ),
    );
    await tester.pumpAndSettle();
    return session;
  }

  List<Object?> get sentThreads =>
      client.sends.map((c) => c.params['thread']).toList();

  Future<void> settle() async {
    for (var i = 0; i < 5; i++) {
      await tester.pump();
    }
  }

  Future<void> tap(Key key) async {
    await tester.tap(find.byKey(key));
    await settle();
  }

  Future<void> type(String text) async {
    await tester.enterText(find.byKey(const Key('composer_text_field')), text);
    await tester.pump();
    await tap(const Key('composer_send_button'));
  }

  Future<void> say(String text) async {
    speech.emitSpeech(text);
    await tester.pump(const Duration(milliseconds: 1500));
    await settle();
  }

  Future<void> reply(String thread, String id, String text) async {
    client.messagesByThread
        .putIfAbsent(thread, () => <Map<String, dynamic>>[])
        .add(<String, dynamic>{
          'id': id,
          'role': 'dori',
          'source': 'cli',
          'createdAt': '2099-01-01T00:00:00Z',
          'laneKey': null,
          'segments': <Map<String, dynamic>>[
            <String, dynamic>{'type': 'text', 'text': text},
          ],
          'evidence': const <Map<String, dynamic>>[],
        });
    client.emitEvent(
      BridgeEvent(
        seq: 1,
        type: 'thread.changed',
        app: 'dori-dock',
        space: 'work',
        payload: <String, dynamic>{
          'thread': <String, dynamic>{'id': thread},
        },
      ),
    );
    await settle();
  }

  void expectPhase(String label) => expect(
    tester
        .widget<Text>(find.byKey(const Key('voice_conversation_phase_label')))
        .data,
    label,
  );
}

void main() {
  group('thread continuity', () {
    testWidgets('header voice in an open thread continues that thread', (
      tester,
    ) async {
      final s = await _Session.open(tester, thread: 'th_open');
      await s.tap(_header);
      await s.say('이어서 해줘');
      expect(s.sentThreads, <String>['th_open']);
    });

    testWidgets('header voice continues the thread the composer just created', (
      tester,
    ) async {
      final s = await _Session.open(tester);
      await s.type('새 대화 시작');
      await s.tap(_header);
      await s.say('이어서 해줘');
      expect(s.sentThreads, <String?>[null, 'NEW_THREAD_1']);
    });

    testWidgets(
      'voice without a thread creates one that every later turn and restart reuses',
      (tester) async {
        final s = await _Session.open(tester);
        await s.tap(_header);
        await s.say('첫 번째');
        await s.reply('NEW_THREAD_1', 'r1', '답장');
        s.tts.finishSpeaking();
        await s.settle();
        await s.say('두 번째');
        await s.tap(const Key('voice_conversation_end_button'));
        await s.tap(_header);
        await s.say('세 번째');
        await s.tap(const Key('voice_conversation_end_button'));
        await s.tap(const Key('composer_voice_mode_button'));
        await s.say('네 번째');
        expect(s.sentThreads, <String?>[
          null,
          'NEW_THREAD_1',
          'NEW_THREAD_1',
          'NEW_THREAD_1',
        ]);
      },
    );

    testWidgets(
      'typing and voice cannot both create a thread for one new conversation',
      (tester) async {
        final s = await _Session.open(tester);
        s.client.nextSendError = _offline;
        await s.type('오프라인 첫 메시지');
        await s.tap(_header);
        expect(find.byKey(_banner), findsNothing);

        s.client.connectionBus.add(null);
        await s.settle();
        await s.tap(_header);
        expect(find.byKey(_banner), findsOneWidget);
      },
    );
  });

  group('reconnect', () {
    testWidgets(
      'a send that lost its connection waits, then resends once per reconnect with the same payload',
      (tester) async {
        final s = await _Session.open(tester, thread: 'th_1');
        s.client.nextSendError = _offline;
        await s.type('한 번만 보내기');
        expect(find.byKey(_waiting), findsOneWidget);
        expect(find.text('전송 대기 중'), findsOneWidget);
        await tester.pump(const Duration(minutes: 5));
        expect(s.client.sends, hasLength(1));

        s.client.nextSendError = _offline;
        s.client.connectionBus.add(null);
        await s.settle();
        expect(s.client.sends, hasLength(2));
        expect(find.byKey(_waiting), findsOneWidget);

        s.client.connectionBus.add(null);
        await s.settle();
        expect(find.byKey(_waiting), findsNothing);

        s.client.connectionBus.add(null);
        await s.settle();
        final sends = s.client.sends.toList();
        expect(sends, hasLength(3));
        expect(sends[1].params, sends[0].params);
        expect(sends[2].params, sends[0].params);
      },
    );

    testWidgets('the retry button resends without waiting for a reconnect', (
      tester,
    ) async {
      final s = await _Session.open(tester, thread: 'th_1');
      s.client.nextSendError = _offline;
      await s.type('직접 다시 보내기');
      await s.tap(const Key('composer_retry_button'));
      final sends = s.client.sends.toList();
      expect(sends, hasLength(2));
      expect(sends[1].params, sends[0].params);
      expect(find.byKey(_waiting), findsNothing);
    });

    testWidgets('a rejected send is not resent on reconnect', (tester) async {
      final s = await _Session.open(tester, thread: 'th_1');
      s.client.nextSendError = const BridgeApiException(
        code: 'bad_request',
        statusCode: 400,
        koreanMessage: '요청 형식이 올바르지 않습니다.',
      );
      await s.type('거절될 메시지');
      s.client.connectionBus.add(null);
      await s.settle();
      expect(s.client.sends, hasLength(1));
      expect(find.byKey(_waiting), findsNothing);
      expect(find.text('요청 형식이 올바르지 않습니다.'), findsOneWidget);
    });

    testWidgets('a voice turn waits and resends the same way', (tester) async {
      final s = await _Session.open(tester, thread: 'th_1');
      await s.tap(_header);
      s.client.nextSendError = _offline;
      await s.say('끊겨도 보내줘');
      s.expectPhase('전송 대기 중');
      expect(
        find.byKey(const Key('voice_conversation_retry_button')),
        findsOneWidget,
      );

      s.client.connectionBus.add(null);
      await s.settle();
      s.expectPhase('생각 중');
      final sends = s.client.sends.toList();
      expect(sends, hasLength(2));
      expect(sends[1].params, sends[0].params);
    });
  });

  group('conversation on the screen', () {
    testWidgets('an event delivers the reply to speech and 끝내기 ends it', (
      tester,
    ) async {
      final s = await _Session.open(tester, thread: 'th_1');
      await s.tap(_header);
      await s.say('상태 알려줘');
      s.expectPhase('생각 중');
      await s.reply('th_1', 'r1', '정상입니다.');
      s.expectPhase('읽는 중…');
      expect(s.tts.spokenTexts, <String>['정상입니다.']);

      final stops = s.tts.stopCount;
      await s.tap(const Key('voice_conversation_end_button'));
      expect(find.byKey(_banner), findsNothing);
      expect(s.tts.stopCount, greaterThan(stops));
      expect(s.speech.startCount, 1);
    });

    testWidgets('with both voice settings off it waits for review and stays silent', (
      tester,
    ) async {
      final s = await _Session.open(tester, thread: 'th_1');
      await s.client.settingsStore.setAutoSendOnSpeechPause(false);
      await s.client.settingsStore.setReadRepliesAloud(false);
      await s.tap(_header);
      await s.say('검토할 문장');
      await tester.pump(const Duration(seconds: 10));
      expect(s.client.sends, isEmpty);

      await s.tap(const Key('voice_conversation_send_button'));
      expect(s.client.sends.single.params['text'], '검토할 문장');
      await s.reply('th_1', 'r1', '읽지 않을 답장');
      expect(s.tts.spokenTexts, isEmpty);
      s.expectPhase('듣는 중…');
      expect(s.speech.startCount, 2);
    });
  });

  group('platform speech singleton', () {
    const channel = MethodChannel('plugin.csdcorp.com/speech_to_text');
    late List<String> native;

    setUp(() {
      native = <String>[];
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(channel, (call) async {
            native.add(call.method);
            return switch (call.method) {
              'initialize' || 'listen' => true,
              _ => null,
            };
          });
    });

    Future<void> fromNative(String method, String argument) =>
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .handlePlatformMessage(
              channel.name,
              channel.codec.encodeMethodCall(MethodCall(method, argument)),
              (_) {},
            );

    testWidgets('silence ends the conversation on every screen opened in turn', (
      tester,
    ) async {
      final client = await FakeChatApiClient.create();
      addTearDown(client.dispose);
      for (final (index, (method, argument)) in [
        ('notifyStatus', 'doneNoResult'),
        ('notifyStatus', 'doneNoResult'),
        ('notifyError', '{"errorMsg":"error_no_match","permanent":true}'),
      ].indexed) {
        await tester.pumpWidget(
          MaterialApp(
            home: VoiceThreadSessionScreen(
              key: ValueKey(index),
              apiClient: client,
              space: 'work',
              threadId: 'th_$index',
              speechOutput: FakeSpeechOutput(),
              autoStartVoiceConversation: true,
            ),
          ),
        );
        await tester.pumpAndSettle();
        await fromNative('notifyStatus', 'listening');
        await tester.pump();
        expect(find.byKey(_banner), findsOneWidget, reason: 'screen $index');

        await fromNative(method, argument);
        await tester.pumpAndSettle();
        expect(find.byKey(_banner), findsNothing, reason: 'screen $index');
      }
    });

    testWidgets('a closing screen neither hears nor cancels its successor', (
      tester,
    ) async {
      final heard = <String>[];
      Future<bool> start(PlatformSpeechInput input, String name) =>
          input.startListening(
            localeId: 'ko-KR',
            onResult: (update) => heard.add('$name ${update.text}'),
            onEndedWithoutSpeech: () => heard.add('$name silence'),
            onError: (error) => heard.add('$name $error'),
          );
      final first = PlatformSpeechInput();
      final second = PlatformSpeechInput();
      await start(first, 'first');
      await fromNative('notifyStatus', 'listening');
      await start(second, 'second');
      await fromNative('notifyStatus', 'listening');

      native.clear();
      await first.cancelListening();
      expect(native, isEmpty);
      await fromNative('notifyStatus', 'doneNoResult');
      expect(heard, <String>['second silence']);
      await second.cancelListening();
    });
  });
}
