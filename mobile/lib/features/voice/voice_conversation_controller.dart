// allow: SIZE_OK — hands-free voice conversation state machine owning listen, 1.5s undo countdown, send, thinking, TTS, and stop rules
import 'dart:async';
import 'dart:math';

import 'package:flutter/foundation.dart';

import '../../core/chat_models.dart';
import '../composer/pending_send.dart';
import 'speech_engine.dart';

enum VoiceConversationPhase {
  idle,
  listening,
  countdown,
  review,
  sending,
  waitingForConnection,
  thinking,
  speaking,
}

enum VoiceStopReason {
  userEnded,
  stopWord,
  silence,
  error,
}

typedef VoiceSendCallback =
    PendingSend Function({
      required String text,
      required String? threadId,
      required String idempotencyKey,
    });

String generateUuidV4([Random? random]) {
  final rng = random ?? Random.secure();
  final bytes = List<int>.generate(16, (_) => rng.nextInt(256));
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  String hex(int b) => b.toRadixString(16).padLeft(2, '0');
  return '${hex(bytes[0])}${hex(bytes[1])}${hex(bytes[2])}${hex(bytes[3])}-'
      '${hex(bytes[4])}${hex(bytes[5])}-'
      '${hex(bytes[6])}${hex(bytes[7])}-'
      '${hex(bytes[8])}${hex(bytes[9])}-'
      '${hex(bytes[10])}${hex(bytes[11])}${hex(bytes[12])}'
      '${hex(bytes[13])}${hex(bytes[14])}${hex(bytes[15])}';
}

class VoiceConversationController extends ChangeNotifier {
  VoiceConversationController({
    required this.speechInput,
    required this.speechOutput,
    required this.sendVoiceMessage,
    DateTime Function()? clock,
    String Function()? uuidGenerator,
  }) : _clock = clock ?? DateTime.now,
       _uuidGenerator = uuidGenerator ?? generateUuidV4;

  static const Duration countdownDuration = Duration(milliseconds: 1500);

  static const Set<String> stopCommands = <String>{
    '그만',
    '그만해',
    '끝내기',
    '끝',
    '종료',
    '대화 종료',
    'stop',
    'end',
    'end conversation',
  };

  final SpeechInput speechInput;
  final SpeechOutput speechOutput;
  final VoiceSendCallback sendVoiceMessage;
  final DateTime Function() _clock;
  final String Function() _uuidGenerator;

  VoiceConversationPhase _phase = VoiceConversationPhase.idle;
  String? _threadId;
  String _localeId = 'ko-KR';
  bool _autoSend = true;
  bool _readRepliesAloud = true;
  String _transcript = '';
  String? _pendingIdempotencyKey;
  PendingSend? _pendingSend;
  DateTime? _sentWatermark;
  final Set<String> _seenReplyIds = <String>{};
  String? _lastError;
  VoiceStopReason? _lastStopReason;
  Timer? _countdownTimer;
  int _turnToken = 0;
  bool _disposed = false;

  VoiceConversationPhase get phase => _phase;
  bool get isActive => _phase != VoiceConversationPhase.idle;
  String? get threadId => _threadId;
  String get transcript => _transcript;
  String? get lastError => _lastError;
  VoiceStopReason? get lastStopReason => _lastStopReason;

  String get koreanPhaseLabel => switch (_phase) {
    VoiceConversationPhase.idle => '',
    VoiceConversationPhase.listening => '듣는 중…',
    VoiceConversationPhase.countdown => '곧 보냅니다…',
    VoiceConversationPhase.review => '내용을 확인해 주세요',
    VoiceConversationPhase.sending => '보내는 중…',
    VoiceConversationPhase.waitingForConnection => '전송 대기 중',
    VoiceConversationPhase.thinking => '생각 중',
    VoiceConversationPhase.speaking => '읽는 중…',
  };

  static bool isStopPhrase(String raw) {
    var normalized = raw.trim().toLowerCase();
    while (normalized.isNotEmpty) {
      final last = normalized[normalized.length - 1];
      if (last == '.' ||
          last == '!' ||
          last == '?' ||
          last == '。' ||
          last == ',' ||
          last == ' ') {
        normalized = normalized.substring(0, normalized.length - 1);
      } else {
        break;
      }
    }
    return stopCommands.contains(normalized);
  }

  Future<void> start({
    String? threadId,
    required String localeId,
    required bool autoSend,
    required bool readRepliesAloud,
    Iterable<ChatMessage> existingMessages = const <ChatMessage>[],
  }) async {
    if (isActive) return;
    _threadId = threadId;
    _localeId = localeId;
    _autoSend = autoSend;
    _readRepliesAloud = readRepliesAloud;
    _lastError = null;
    _lastStopReason = null;
    _sentWatermark = null;
    _seenReplyIds
      ..clear()
      ..addAll(
        existingMessages
            .where((m) => m.role == ChatMessageRole.dori)
            .map((m) => m.id),
      );
    await _beginListening();
  }

  void updatePreferences({
    String? localeId,
    bool? autoSend,
    bool? readRepliesAloud,
  }) {
    if (localeId != null) _localeId = localeId;
    if (autoSend != null) _autoSend = autoSend;
    if (readRepliesAloud != null) _readRepliesAloud = readRepliesAloud;
  }

  Future<void> _beginListening() async {
    _countdownTimer?.cancel();
    _countdownTimer = null;
    await speechOutput.stop();
    final token = ++_turnToken;
    _transcript = '';
    _pendingIdempotencyKey = null;
    _phase = VoiceConversationPhase.listening;
    _notify();

    final started = await speechInput.startListening(
      localeId: _localeId,
      onResult: (update) => _onSpeechResult(token, update),
      onEndedWithoutSpeech: () => _onSilence(token),
      onError: (err) => _onEngineError(token, err),
    );
    if (!started && token == _turnToken && isActive) {
      await _finish(VoiceStopReason.error, error: _lastError ?? '음성 인식을 시작하지 못했습니다.');
    }
  }

  void _onSpeechResult(int token, SpeechCaptureUpdate update) {
    if (token != _turnToken || _phase != VoiceConversationPhase.listening) {
      return;
    }
    _transcript = update.text;
    if (!update.isFinal) {
      _notify();
      return;
    }

    final trimmed = update.text.trim();
    if (trimmed.isEmpty) {
      unawaited(_finish(VoiceStopReason.silence));
      return;
    }
    if (isStopPhrase(trimmed)) {
      unawaited(_finish(VoiceStopReason.stopWord));
      return;
    }

    _transcript = trimmed;
    _pendingIdempotencyKey = _uuidGenerator();
    unawaited(speechInput.stopListening());

    if (!_autoSend) {
      _phase = VoiceConversationPhase.review;
      _notify();
      return;
    }

    _phase = VoiceConversationPhase.countdown;
    _notify();
    _countdownTimer?.cancel();
    _countdownTimer = Timer(countdownDuration, () {
      if (token != _turnToken || _phase != VoiceConversationPhase.countdown) {
        return;
      }
      unawaited(_submitCapturedTurn(token));
    });
  }

  void _onSilence(int token) {
    if (token != _turnToken || _phase != VoiceConversationPhase.listening) {
      return;
    }
    unawaited(_finish(VoiceStopReason.silence));
  }

  void _onEngineError(int token, String koreanError) {
    if (token != _turnToken || !isActive) return;
    unawaited(_finish(VoiceStopReason.error, error: koreanError));
  }

  /// Cancels the 1.5s countdown (or review) without sending, and resumes listening.
  Future<void> undoPendingSend() async {
    if (_phase != VoiceConversationPhase.countdown &&
        _phase != VoiceConversationPhase.review) {
      return;
    }
    _countdownTimer?.cancel();
    _countdownTimer = null;
    _transcript = '';
    _pendingIdempotencyKey = null;
    await _beginListening();
  }

  /// Explicitly submits when `autoSend` is off and phase is `review` (or immediately during countdown).
  Future<void> sendNow() async {
    if (_phase != VoiceConversationPhase.review &&
        _phase != VoiceConversationPhase.countdown) {
      return;
    }
    _countdownTimer?.cancel();
    _countdownTimer = null;
    await _submitCapturedTurn(_turnToken);
  }

  /// Resends the turn that is waiting for the connection to come back.
  void retrySend() => _pendingSend?.retryNow();

  Future<void> _submitCapturedTurn(int token) async {
    final text = _transcript.trim();
    if (text.isEmpty) {
      await _finish(VoiceStopReason.silence);
      return;
    }
    final key = _pendingIdempotencyKey ?? _uuidGenerator();
    _pendingIdempotencyKey = key;
    _phase = VoiceConversationPhase.sending;
    _notify();

    final sendStartedAt = _clock().toUtc();
    try {
      final pending = sendVoiceMessage(
        text: text,
        threadId: _threadId,
        idempotencyKey: key,
      );
      _pendingSend = pending;
      pending.addListener(() {
        if (token != _turnToken) return;
        _phase = pending.waiting
            ? VoiceConversationPhase.waitingForConnection
            : VoiceConversationPhase.sending;
        _notify();
      });
      final result = await pending.result;
      if (token != _turnToken) return;
      _pendingSend = null;
      _threadId = result.threadId;
      _sentWatermark = sendStartedAt;
      _pendingIdempotencyKey = null;
      _phase = VoiceConversationPhase.thinking;
      _notify();
    } on Object {
      if (token != _turnToken || !isActive) return;
      await _finish(
        VoiceStopReason.error,
        error: '메시지를 보내지 못했습니다. 다시 시도해 주세요.',
      );
    }
  }

  /// Feed updated thread messages whenever `threads.get` refreshes.
  Future<void> onMessagesUpdated(List<ChatMessage> messages) async {
    if (_phase != VoiceConversationPhase.thinking) return;
    final watermark = _sentWatermark;
    ChatMessage? nextReply;
    for (final msg in messages) {
      if (msg.role != ChatMessageRole.dori) continue;
      if (_seenReplyIds.contains(msg.id)) continue;
      if (watermark != null &&
          msg.createdAt.toUtc().isBefore(
            watermark.subtract(const Duration(seconds: 2)),
          )) {
        _seenReplyIds.add(msg.id);
        continue;
      }
      nextReply = msg;
      break;
    }
    if (nextReply == null) return;

    _seenReplyIds.add(nextReply.id);
    for (final msg in messages) {
      if (msg.role == ChatMessageRole.dori) {
        _seenReplyIds.add(msg.id);
      }
    }

    if (!_readRepliesAloud || nextReply.plainText.isEmpty) {
      await _beginListening();
      return;
    }

    final token = ++_turnToken;
    _transcript = nextReply.plainText;
    _phase = VoiceConversationPhase.speaking;
    _notify();

    await speechOutput.speak(
      text: nextReply.plainText,
      localeId: _localeId,
      onComplete: () {
        if (token != _turnToken || _phase != VoiceConversationPhase.speaking) {
          return;
        }
        unawaited(_beginListening());
      },
      onError: (_) {
        if (token != _turnToken || _phase != VoiceConversationPhase.speaking) {
          return;
        }
        unawaited(_beginListening());
      },
    );
  }

  Future<void> endConversation() async {
    await _finish(VoiceStopReason.userEnded);
  }

  Future<void> _finish(VoiceStopReason reason, {String? error}) async {
    _turnToken += 1;
    _countdownTimer?.cancel();
    _countdownTimer = null;
    final wasActive = isActive;
    _phase = VoiceConversationPhase.idle;
    _transcript = '';
    _pendingIdempotencyKey = null;
    _pendingSend?.cancel();
    _pendingSend = null;
    _lastStopReason = reason;
    _lastError = error;
    await Future.wait([
      speechInput.cancelListening(),
      speechOutput.stop(),
    ]);
    if (wasActive || error != null) {
      _notify();
    }
  }

  void _notify() {
    if (!_disposed) {
      notifyListeners();
    }
  }

  @override
  void dispose() {
    _disposed = true;
    _turnToken += 1;
    _countdownTimer?.cancel();
    _pendingSend?.cancel();
    unawaited(speechInput.cancelListening());
    unawaited(speechOutput.stop());
    super.dispose();
  }
}
