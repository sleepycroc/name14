// allow: SIZE_OK — comprehensive unit and widget test suite for hands-free voice state machine, idempotency, and composer
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/chat_models.dart';
import 'package:name14/features/composer/attachment_picker.dart';
import 'package:name14/features/composer/composer.dart';
import 'package:name14/features/composer/composer_draft.dart';
import 'package:name14/features/voice/speech_engine.dart';
import 'package:name14/features/voice/voice_conversation_controller.dart';

import '../helpers/fake_chat_api_client.dart';

class _FakeSpeechInput implements SpeechInput {
  int startCount = 0;
  int stopCount = 0;
  int cancelCount = 0;
  String? lastLocale;
  void Function(SpeechCaptureUpdate update)? _onResult;
  void Function()? _onEndedWithoutSpeech;
  void Function(String koreanError)? _onError;

  @override
  Future<bool> startListening({
    required String localeId,
    required void Function(SpeechCaptureUpdate update) onResult,
    required void Function() onEndedWithoutSpeech,
    required void Function(String koreanError) onError,
  }) async {
    startCount += 1;
    lastLocale = localeId;
    _onResult = onResult;
    _onEndedWithoutSpeech = onEndedWithoutSpeech;
    _onError = onError;
    return true;
  }

  void emitSpeech(String text, {bool isFinal = true}) {
    _onResult?.call(SpeechCaptureUpdate(text: text, isFinal: isFinal));
  }

  void emitSilence() {
    _onEndedWithoutSpeech?.call();
  }

  void emitError(String message) {
    _onError?.call(message);
  }

  @override
  Future<void> stopListening() async {
    stopCount += 1;
  }

  @override
  Future<void> cancelListening() async {
    cancelCount += 1;
    _onResult = null;
    _onEndedWithoutSpeech = null;
    _onError = null;
  }
}

class _FakeSpeechOutput implements SpeechOutput {
  final List<String> spokenTexts = <String>[];
  int stopCount = 0;
  void Function()? _onComplete;

  @override
  Future<void> speak({
    required String text,
    required String localeId,
    required void Function() onComplete,
    required void Function(String koreanError) onError,
  }) async {
    spokenTexts.add(text);
    _onComplete = onComplete;
  }

  void finishSpeaking() {
    final cb = _onComplete;
    _onComplete = null;
    cb?.call();
  }

  @override
  Future<void> stop() async {
    stopCount += 1;
    _onComplete = null;
  }
}

class _FakeFilePicker implements ComposerFilePicker {
  List<PickedLocalFile> photosToReturn = const <PickedLocalFile>[];
  List<PickedLocalFile> filesToReturn = const <PickedLocalFile>[];

  @override
  Future<List<PickedLocalFile>> pickPhotos() async => photosToReturn;

  @override
  Future<List<PickedLocalFile>> pickFiles() async => filesToReturn;
}

ChatMessage _doriReply(String id, String text, DateTime createdAt) {
  return ChatMessage(
    id: id,
    role: ChatMessageRole.dori,
    source: 'cli',
    createdAt: createdAt,
    laneKey: null,
    segments: <ChatSegment>[TextChatSegment(text)],
    evidence: const <ChatEvidence>[],
  );
}

void main() {
  group('VoiceConversationController hands-free state machine', () {
    test(
      'completes full cycle: listening -> 1.5s countdown -> sending -> thinking -> speaking -> listening',
      () async {
        final speech = _FakeSpeechInput();
        final tts = _FakeSpeechOutput();
        final sentTurns = <(String, String?, String)>[];
        final now = DateTime.utc(2026, 12, 26, 1, 0, 0);

        final controller = VoiceConversationController(
          speechInput: speech,
          speechOutput: tts,
          countdownDuration: const Duration(milliseconds: 30),
          clock: () => now,
          sendVoiceMessage: ({
            required text,
            required threadId,
            required idempotencyKey,
          }) async {
            sentTurns.add((text, threadId, idempotencyKey));
            return const ChatSendResult(
              threadId: 'th_voice_1',
              messageId: 'm_sent_1',
              status: ChatThreadStatus.working,
            );
          },
        );
        addTearDown(controller.dispose);

        await controller.start(
          threadId: null,
          localeId: 'ko-KR',
          autoSend: true,
          readRepliesAloud: true,
        );
        expect(controller.phase, VoiceConversationPhase.listening);
        expect(speech.startCount, 1);

        // End of speech triggers countdown without sending immediately.
        speech.emitSpeech('배포 상태 알려줘');
        expect(controller.phase, VoiceConversationPhase.countdown);
        expect(sentTurns, isEmpty);

        // Wait for countdown to elapse -> sends and enters thinking ("생각 중").
        await Future<void>.delayed(const Duration(milliseconds: 60));
        expect(sentTurns, hasLength(1));
        expect(sentTurns.single.$1, '배포 상태 알려줘');
        expect(controller.phase, VoiceConversationPhase.thinking);
        expect(controller.koreanPhaseLabel, '생각 중');
        expect(controller.threadId, 'th_voice_1');

        // Dori reply arrives -> reads aloud -> listens again on completion.
        await controller.onMessagesUpdated(<ChatMessage>[
          _doriReply(
            'm_reply_1',
            '모든 서비스가 정상 동작 중입니다.',
            now.add(const Duration(seconds: 3)),
          ),
        ]);
        expect(controller.phase, VoiceConversationPhase.speaking);
        expect(tts.spokenTexts, <String>['모든 서비스가 정상 동작 중입니다.']);

        tts.finishSpeaking();
        await Future<void>.delayed(Duration.zero);
        expect(controller.phase, VoiceConversationPhase.listening);
        expect(speech.startCount, 2);
      },
    );

    test('undo during countdown cancels the send and listens again', () async {
      final speech = _FakeSpeechInput();
      final tts = _FakeSpeechOutput();
      var sendCount = 0;

      final controller = VoiceConversationController(
        speechInput: speech,
        speechOutput: tts,
        countdownDuration: const Duration(milliseconds: 80),
        sendVoiceMessage: ({
          required text,
          required threadId,
          required idempotencyKey,
        }) async {
          sendCount += 1;
          return const ChatSendResult(
            threadId: 'th_1',
            messageId: 'm_1',
            status: ChatThreadStatus.working,
          );
        },
      );
      addTearDown(controller.dispose);

      await controller.start(
        threadId: 'th_1',
        localeId: 'ko-KR',
        autoSend: true,
        readRepliesAloud: true,
      );
      speech.emitSpeech('잘못 말한 문장');
      expect(controller.phase, VoiceConversationPhase.countdown);

      await controller.undoPendingSend();
      expect(controller.phase, VoiceConversationPhase.listening);

      await Future<void>.delayed(const Duration(milliseconds: 120));
      expect(sendCount, 0);
      expect(controller.phase, VoiceConversationPhase.listening);
    });

    test(
      'stops on Korean and English stop words ("그만", "stop", "끝내기") and on silence',
      () async {
        for (final stopPhrase in <String>['그만', 'stop!', '끝내기']) {
          final speech = _FakeSpeechInput();
          final tts = _FakeSpeechOutput();
          var sendCount = 0;
          final controller = VoiceConversationController(
            speechInput: speech,
            speechOutput: tts,
            sendVoiceMessage: ({
              required text,
              required threadId,
              required idempotencyKey,
            }) async {
              sendCount += 1;
              return const ChatSendResult(
                threadId: 'th_1',
                messageId: 'm_1',
                status: ChatThreadStatus.working,
              );
            },
          );

          await controller.start(
            localeId: 'ko-KR',
            autoSend: true,
            readRepliesAloud: true,
          );
          speech.emitSpeech(stopPhrase);
          await Future<void>.delayed(Duration.zero);

          expect(controller.isActive, isFalse, reason: 'Phrase: $stopPhrase');
          expect(controller.lastStopReason, VoiceStopReason.stopWord);
          expect(sendCount, 0);
          controller.dispose();
        }

        // Silence stops conversation cleanly.
        final speech = _FakeSpeechInput();
        final tts = _FakeSpeechOutput();
        final controller = VoiceConversationController(
          speechInput: speech,
          speechOutput: tts,
          sendVoiceMessage: ({
            required text,
            required threadId,
            required idempotencyKey,
          }) async {
            throw StateError('Should not send on silence');
          },
        );
        addTearDown(controller.dispose);

        await controller.start(
          localeId: 'ko-KR',
          autoSend: true,
          readRepliesAloud: true,
        );
        speech.emitSilence();
        await Future<void>.delayed(Duration.zero);
        expect(controller.isActive, isFalse);
        expect(controller.lastStopReason, VoiceStopReason.silence);
      },
    );
  });

  group('ComposerDraftController idempotency', () {
    test('reuses the exact UUIDv4 idempotencyKey on retry after failure and rotates after success', () async {
      final client = await FakeChatApiClient.create();
      addTearDown(client.dispose);

      final draft = ComposerDraftController(
        apiClient: client,
        space: 'work',
      );
      final firstKey = draft.idempotencyKey;
      expect(
        RegExp(
          r'^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$',
        ).hasMatch(firstKey),
        isTrue,
      );

      draft.updateTextFromKeyboard('중복 전송 방지 테스트');
      client.nextSendError = const BridgeNetworkException('일시적 연결 끊김');

      await expectLater(draft.submit(), throwsA(isA<BridgeNetworkException>()));
      expect(draft.idempotencyKey, firstKey);

      // Retry succeeds and sends the exact same idempotencyKey.
      final res = await draft.submit();
      expect(res.threadId, 'NEW_THREAD_1');

      final sendCalls = client.calls
          .where((c) => c.method == 'threads.send')
          .toList();
      expect(sendCalls, hasLength(2));
      expect(sendCalls[0].params['idempotencyKey'], firstKey);
      expect(sendCalls[1].params['idempotencyKey'], firstKey);

      // Subsequent draft gets a fresh idempotencyKey.
      expect(draft.idempotencyKey, isNot(equals(firstKey)));
    });
  });

  testWidgets(
    'Composer uploads picked attachment as removable chip and dictates voice text for review before send',
    (tester) async {
      final client = await FakeChatApiClient.create();
      addTearDown(client.dispose);

      final picker = _FakeFilePicker()
        ..photosToReturn = <PickedLocalFile>[
          PickedLocalFile(
            name: '오류화면.png',
            bytes: Uint8List.fromList(<int>[1, 2, 3, 4]),
            mimeType: 'image/png',
          ),
        ];
      final speech = _FakeSpeechInput();
      String? sentThreadId;

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Composer(
              space: 'work',
              thread: 'th_99',
              apiClient: client,
              filePicker: picker,
              speechInput: speech,
              onSent: (id) => sentThreadId = id,
            ),
          ),
        ),
      );

      // Paperclip opens 사진 and 파일 options.
      await tester.tap(find.byKey(const Key('composer_attach_button')));
      await tester.pumpAndSettle();
      expect(find.text('사진'), findsOneWidget);
      expect(find.text('파일'), findsOneWidget);

      await tester.tap(find.byKey(const Key('composer_pick_photo_option')));
      await tester.pumpAndSettle();

      final uploadedSha = client.uploadedBlobs.single.sha256;
      expect(find.text('[이미지1] 오류화면.png'), findsOneWidget);

      // Dictate with mic: text lands in the field with source voice and waits for review.
      await tester.tap(find.byKey(const Key('composer_mic_button')));
      await tester.pump();
      speech.emitSpeech('이 스크린샷 확인해줘', isFinal: true);
      await tester.pumpAndSettle();

      expect(find.text('이 스크린샷 확인해줘'), findsOneWidget);
      expect(
        find.byKey(const Key('composer_voice_review_hint')),
        findsOneWidget,
      );
      expect(
        client.calls.where((c) => c.method == 'threads.send'),
        isEmpty,
      );

      // Send submits source: voice and attachment sha256.
      await tester.tap(find.byKey(const Key('composer_send_button')));
      await tester.pumpAndSettle();

      expect(sentThreadId, 'th_99');
      final sendCall = client.calls.singleWhere(
        (c) => c.method == 'threads.send',
      );
      expect(sendCall.params['source'], 'voice');
      expect(sendCall.params['text'], '이 스크린샷 확인해줘');
      expect(sendCall.params['attachments'], <String>[uploadedSha]);
    },
  );
}
