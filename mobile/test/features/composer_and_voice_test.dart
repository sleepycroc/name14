// allow: SIZE_OK — comprehensive unit and widget test suite for hands-free voice state machine, idempotency, and composer
import 'dart:async';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/chat_models.dart';
import 'package:name14/features/composer/attachment_picker.dart';
import 'package:name14/features/composer/composer.dart';
import 'package:name14/features/composer/composer_draft.dart';
import 'package:name14/features/composer/pending_send.dart';
import 'package:name14/features/voice/voice_conversation_controller.dart';

import '../helpers/fake_chat_api_client.dart';
import '../helpers/fake_speech.dart';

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

PendingSend _sendOnce(Future<ChatSendResult> Function() attempt) =>
    PendingSend(attempt: attempt, connectionRestored: const Stream.empty());

void main() {
  group('VoiceConversationController hands-free state machine', () {
    testWidgets(
      'completes full cycle: listening -> 1.5s countdown -> sending -> thinking -> speaking -> listening',
      (tester) async {
        final speech = FakeSpeechInput();
        final tts = FakeSpeechOutput();
        final sentTurns = <(String, String?, String)>[];
        final now = DateTime.utc(2026, 12, 26, 1, 0, 0);

        final controller = VoiceConversationController(
          speechInput: speech,
          speechOutput: tts,
          clock: () => now,
          sendVoiceMessage: ({
            required text,
            required threadId,
            required idempotencyKey,
          }) => _sendOnce(() async {
            sentTurns.add((text, threadId, idempotencyKey));
            return const ChatSendResult(
              threadId: 'th_voice_1',
              messageId: 'm_sent_1',
              status: ChatThreadStatus.working,
            );
          }),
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
        await tester.pump(const Duration(milliseconds: 1499));
        expect(sentTurns, isEmpty);
        expect(controller.phase, VoiceConversationPhase.countdown);
        await tester.pump(const Duration(milliseconds: 1));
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
        await tester.pump();
        expect(controller.phase, VoiceConversationPhase.listening);
        expect(speech.startCount, 2);
      },
    );

    testWidgets('undo late in the 1.5s countdown cancels the send and listens again', (
      tester,
    ) async {
      final speech = FakeSpeechInput();
      final tts = FakeSpeechOutput();
      var sendCount = 0;

      final controller = VoiceConversationController(
        speechInput: speech,
        speechOutput: tts,
        sendVoiceMessage: ({
          required text,
          required threadId,
          required idempotencyKey,
        }) => _sendOnce(() async {
          sendCount += 1;
          return const ChatSendResult(
            threadId: 'th_1',
            messageId: 'm_1',
            status: ChatThreadStatus.working,
          );
        }),
      );
      addTearDown(controller.dispose);

      await controller.start(
        threadId: 'th_1',
        localeId: 'ko-KR',
        autoSend: true,
        readRepliesAloud: true,
      );
      speech.emitSpeech('잘못 말한 문장');
      await tester.pump(const Duration(milliseconds: 1499));
      expect(controller.phase, VoiceConversationPhase.countdown);

      await controller.undoPendingSend();
      expect(controller.phase, VoiceConversationPhase.listening);

      await tester.pump(const Duration(seconds: 10));
      expect(sendCount, 0);
      expect(controller.phase, VoiceConversationPhase.listening);
    });

    test(
      'stops on Korean and English stop words ("그만", "stop", "끝내기") and on silence',
      () async {
        for (final stopPhrase in <String>['그만', 'stop!', '끝내기']) {
          final speech = FakeSpeechInput();
          final tts = FakeSpeechOutput();
          var sendCount = 0;
          final controller = VoiceConversationController(
            speechInput: speech,
            speechOutput: tts,
            sendVoiceMessage: ({
              required text,
              required threadId,
              required idempotencyKey,
            }) => _sendOnce(() async {
              sendCount += 1;
              return const ChatSendResult(
                threadId: 'th_1',
                messageId: 'm_1',
                status: ChatThreadStatus.working,
              );
            }),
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
        final speech = FakeSpeechInput();
        final tts = FakeSpeechOutput();
        final controller = VoiceConversationController(
          speechInput: speech,
          speechOutput: tts,
          sendVoiceMessage: ({
            required text,
            required threadId,
            required idempotencyKey,
          }) => _sendOnce(() async {
            throw StateError('Should not send on silence');
          }),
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
    test('keeps the UUIDv4 key when the owner sends again after a rejection and rotates it after success', () async {
      final client = await FakeChatApiClient.create();
      addTearDown(client.dispose);
      final draft = ComposerDraftController(apiClient: client, space: 'work');
      final firstKey = draft.idempotencyKey;
      expect(
        RegExp(
          r'^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$',
        ).hasMatch(firstKey),
        isTrue,
      );

      draft.updateTextFromKeyboard('중복 전송 방지 테스트');
      client.nextSendError = const BridgeApiException(
        code: 'bad_request',
        statusCode: 400,
        koreanMessage: '요청 형식이 올바르지 않습니다.',
      );
      await expectLater(draft.submit(), throwsA(isA<BridgeApiException>()));
      await draft.submit();

      expect(
        client.sends.map((c) => c.params['idempotencyKey']),
        <String>[firstKey, firstKey],
      );
      expect(draft.idempotencyKey, isNot(firstKey));
    });
  });

  group('PendingSend', () {
    const sent = ChatSendResult(
      threadId: 'th_1',
      messageId: 'm_1',
      status: ChatThreadStatus.working,
    );
    const offline = BridgeNetworkException('연결 끊김');

    test('resends at once when the connection came back while the attempt was still timing out', () async {
      final restored = StreamController<void>.broadcast(sync: true);
      addTearDown(restored.close);
      final attempts = <Completer<ChatSendResult>>[];
      final pending = PendingSend(
        connectionRestored: restored.stream,
        attempt: () {
          attempts.add(Completer<ChatSendResult>());
          return attempts.last.future;
        },
      );

      restored.add(null);
      attempts.single.completeError(offline);
      await pumpEventQueue();
      expect(attempts, hasLength(2));

      attempts.last.complete(sent);
      expect(await pending.result, sent);
    });

    test('cancel while waiting ends the send without another attempt', () async {
      final restored = StreamController<void>.broadcast(sync: true);
      addTearDown(restored.close);
      var attempts = 0;
      final pending = PendingSend(
        connectionRestored: restored.stream,
        attempt: () async {
          attempts += 1;
          throw offline;
        },
      );
      final ended = expectLater(
        pending.result,
        throwsA(isA<BridgeNetworkException>()),
      );
      await pumpEventQueue();
      expect(pending.waiting, isTrue);

      pending.cancel();
      await ended;
      restored.add(null);
      await pumpEventQueue();
      expect(attempts, 1);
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
      final speech = FakeSpeechInput();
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

  testWidgets('a removed attachment chip leaves the send, a kept file stays', (
    tester,
  ) async {
    final client = await FakeChatApiClient.create();
    addTearDown(client.dispose);
    PickedLocalFile file(String name) => PickedLocalFile(
      name: name,
      bytes: Uint8List.fromList(<int>[1]),
      mimeType: 'text/plain',
    );
    final picker = _FakeFilePicker()
      ..filesToReturn = <PickedLocalFile>[file('버림.txt'), file('보냄.txt')];

    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: Composer(
            space: 'work',
            thread: 'th_99',
            apiClient: client,
            filePicker: picker,
            speechInput: FakeSpeechInput(),
            onSent: (_) {},
          ),
        ),
      ),
    );
    await tester.tap(find.byKey(const Key('composer_attach_button')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('composer_pick_file_option')));
    await tester.pumpAndSettle();
    expect(find.text('[파일1] 버림.txt'), findsOneWidget);
    expect(find.text('[파일2] 보냄.txt'), findsOneWidget);

    await tester.tap(find.byTooltip('첨부 삭제').first);
    await tester.pumpAndSettle();
    expect(find.text('[파일1] 보냄.txt'), findsOneWidget);
    expect(find.textContaining('버림.txt'), findsNothing);

    await tester.tap(find.byKey(const Key('composer_send_button')));
    await tester.pumpAndSettle();
    expect(client.sends.single.params['attachments'], <String>[
      client.uploadedBlobs.last.sha256,
    ]);
    expect(client.sends.single.params['attachmentNames'], <String>['보냄.txt']);
  });

  testWidgets('the same file attached twice shows two chips, and removing one keeps the other', (
    tester,
  ) async {
    final client = await FakeChatApiClient.create();
    addTearDown(client.dispose);
    PickedLocalFile copy(String name) => PickedLocalFile(
      name: name,
      bytes: Uint8List.fromList(<int>[1, 2, 3]),
      mimeType: 'text/plain',
    );
    final picker = _FakeFilePicker()
      ..filesToReturn = <PickedLocalFile>[copy('메모.txt'), copy('메모.txt')];
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: Composer(
            space: 'work',
            thread: 'th_99',
            apiClient: client,
            filePicker: picker,
            speechInput: FakeSpeechInput(),
            onSent: (_) {},
          ),
        ),
      ),
    );
    Future<void> attach() async {
      await tester.tap(find.byKey(const Key('composer_attach_button')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('composer_pick_file_option')));
      await tester.pumpAndSettle();
    }

    await attach();
    picker.filesToReturn = <PickedLocalFile>[copy('사본.txt')];
    await attach();
    expect(find.byType(InputChip), findsNWidgets(3));
    expect(find.text('[파일1] 메모.txt'), findsOneWidget);
    expect(find.text('[파일2] 메모.txt'), findsOneWidget);
    expect(find.text('[파일3] 사본.txt'), findsOneWidget);

    await tester.tap(find.byTooltip('첨부 삭제').at(1));
    await tester.pumpAndSettle();
    expect(find.text('[파일1] 메모.txt'), findsOneWidget);
    expect(find.text('[파일2] 사본.txt'), findsOneWidget);

    await tester.tap(find.byKey(const Key('composer_send_button')));
    await tester.pumpAndSettle();
    final sha = client.uploadedBlobs.first.sha256;
    expect(client.sends.single.params['attachments'], <String>[sha, sha]);
    expect(
      client.sends.single.params['attachmentNames'],
      <String>['메모.txt', '사본.txt'],
    );
  });
}
