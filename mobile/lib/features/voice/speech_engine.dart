// allow: SIZE_OK — SpeechInput and SpeechOutput interfaces plus speech_to_text and flutter_tts platform adapters
import 'dart:async';

import 'package:flutter_tts/flutter_tts.dart';
import 'package:speech_to_text/speech_recognition_error.dart';
import 'package:speech_to_text/speech_recognition_result.dart';
import 'package:speech_to_text/speech_to_text.dart';

class SpeechCaptureUpdate {
  const SpeechCaptureUpdate({
    required this.text,
    required this.isFinal,
  });

  final String text;
  final bool isFinal;
}

abstract interface class SpeechInput {
  Future<bool> startListening({
    required String localeId,
    required void Function(SpeechCaptureUpdate update) onResult,
    required void Function() onEndedWithoutSpeech,
    required void Function(String koreanError) onError,
  });

  Future<void> stopListening();
  Future<void> cancelListening();
}

abstract interface class SpeechOutput {
  Future<void> speak({
    required String text,
    required String localeId,
    required void Function() onComplete,
    required void Function(String koreanError) onError,
  });

  Future<void> stop();
}

/// One listen call. The plugin is an app-wide singleton, so its callbacks reach
/// a capture only while that capture is the current one of its owner.
class _SpeechCapture {
  _SpeechCapture({
    required this.onResult,
    required this.onEndedWithoutSpeech,
    required this.onError,
  });

  final void Function(SpeechCaptureUpdate update) onResult;
  final void Function() onEndedWithoutSpeech;
  final void Function(String koreanError) onError;
  bool _ended = false;
  String _latestWords = '';

  void handleResult(SpeechRecognitionResult result) {
    if (_ended) return;
    _latestWords = result.recognizedWords;
    _ended = result.finalResult;
    onResult(
      SpeechCaptureUpdate(
        text: result.recognizedWords,
        isFinal: result.finalResult,
      ),
    );
  }

  void handleStatus(String status) {
    if (status == SpeechToText.doneStatus) _endWithLatestWords();
  }

  void handleError(SpeechRecognitionError error) {
    final code = error.errorMsg.toLowerCase();
    if (code.contains('no_match') || code.contains('speech_timeout')) {
      _endWithLatestWords();
    } else {
      fail('음성 인식 중 오류가 발생했습니다.');
    }
  }

  void fail(String koreanError) {
    if (_ended) return;
    _ended = true;
    onError(koreanError);
  }

  void _endWithLatestWords() {
    if (_ended) return;
    _ended = true;
    if (_latestWords.trim().isEmpty) {
      onEndedWithoutSpeech();
    } else {
      onResult(SpeechCaptureUpdate(text: _latestWords, isFinal: true));
    }
  }
}

class PlatformSpeechInput implements SpeechInput {
  PlatformSpeechInput([SpeechToText? plugin])
    : _speech = plugin ?? SpeechToText();

  final SpeechToText _speech;
  _SpeechCapture? _capture;
  SpeechStatusListener? _boundListener;

  /// False once another input (a newer screen) has taken the plugin over.
  bool get _ownsPlugin =>
      _boundListener != null &&
      identical(_speech.statusListener, _boundListener);

  @override
  Future<bool> startListening({
    required String localeId,
    required void Function(SpeechCaptureUpdate update) onResult,
    required void Function() onEndedWithoutSpeech,
    required void Function(String koreanError) onError,
  }) async {
    final capture = _SpeechCapture(
      onResult: onResult,
      onEndedWithoutSpeech: onEndedWithoutSpeech,
      onError: onError,
    );
    _capture = capture;
    bool isCurrent() => identical(_capture, capture);

    try {
      final available = await _speech.initialize();
      if (!isCurrent()) return false;
      if (!available) {
        capture.fail('음성 인식 권한을 확인해 주세요.');
        return false;
      }
      if (_speech.isListening) {
        _speech.statusListener = null;
        _speech.errorListener = null;
        await _speech.cancel();
        if (!isCurrent()) return false;
      }

      // initialize() ignores listeners after its first success, so bind them
      // here on every start.
      void onStatus(String status) {
        if (isCurrent()) capture.handleStatus(status);
      }

      _boundListener = onStatus;
      _speech.statusListener = onStatus;
      _speech.errorListener = (error) {
        if (isCurrent()) capture.handleError(error);
      };
      await _speech.listen(
        onResult: (result) {
          if (isCurrent()) capture.handleResult(result);
        },
        listenOptions: SpeechListenOptions(
          localeId: localeId,
          partialResults: true,
          listenMode: ListenMode.dictation,
          pauseFor: const Duration(seconds: 2),
          cancelOnError: true,
        ),
      );
      return isCurrent();
    } on Object {
      if (isCurrent()) capture.fail('음성 인식을 시작하지 못했습니다.');
      return false;
    }
  }

  @override
  Future<void> stopListening() async {
    if (_ownsPlugin) await _speech.stop();
  }

  @override
  Future<void> cancelListening() async {
    _capture = null;
    if (_ownsPlugin) await _speech.cancel();
  }
}

class PlatformSpeechOutput implements SpeechOutput {
  PlatformSpeechOutput([FlutterTts? tts]) : _tts = tts ?? FlutterTts() {
    _tts.setCompletionHandler(_handleComplete);
    _tts.setCancelHandler(_handleCancel);
    _tts.setErrorHandler(_handleError);
  }

  final FlutterTts _tts;
  void Function()? _onComplete;
  void Function(String koreanError)? _onError;
  bool _speaking = false;

  @override
  Future<void> speak({
    required String text,
    required String localeId,
    required void Function() onComplete,
    required void Function(String koreanError) onError,
  }) async {
    await stop();
    final cleaned = cleanSpokenText(text);
    if (cleaned.isEmpty) {
      onComplete();
      return;
    }
    _onComplete = onComplete;
    _onError = onError;
    _speaking = true;
    try {
      await _tts.setLanguage(localeId);
      await _tts.awaitSpeakCompletion(false);
      await _tts.speak(cleaned);
    } on Object {
      _speaking = false;
      _onComplete = null;
      _onError = null;
      onError('답장을 소리 내어 읽지 못했습니다.');
    }
  }

  void _handleComplete() {
    if (!_speaking) return;
    _speaking = false;
    final cb = _onComplete;
    _onComplete = null;
    _onError = null;
    cb?.call();
  }

  void _handleCancel() {
    _speaking = false;
    _onComplete = null;
    _onError = null;
  }

  void _handleError(dynamic _) {
    if (!_speaking) return;
    _speaking = false;
    final cb = _onError;
    _onComplete = null;
    _onError = null;
    cb?.call('답장을 소리 내어 읽는 중 오류가 발생했습니다.');
  }

  @override
  Future<void> stop() async {
    final wasSpeaking = _speaking;
    _speaking = false;
    _onComplete = null;
    _onError = null;
    if (wasSpeaking) {
      try {
        await _tts.stop();
      } on Object {
        // Ignore platform stop errors on teardown.
      }
    }
  }

  static String cleanSpokenText(String markdown) {
    final lines = markdown.split('\n');
    final buffer = StringBuffer();
    String? fence;
    for (final rawLine in lines) {
      final line = rawLine.trim();
      if (fence != null) {
        if (line.startsWith(fence)) {
          fence = null;
        }
        continue;
      }
      if (line.startsWith('```') || line.startsWith('~~~')) {
        fence = line.substring(0, 3);
        continue;
      }
      if (line.isEmpty || line.startsWith('|')) continue;
      var cleaned = line
          .replaceFirst(RegExp(r'^(?:>\s*|#{1,6}\s+|(?:[-*+]|\d+\.)\s+)+'), '')
          .replaceAll(RegExp(r'!\[[^\]]*\]\([^)]*\)'), ' ')
          .replaceAllMapped(RegExp(r'\[([^\]]+)\]\([^)]*\)'), (m) => m[1]!)
          .replaceAll(RegExp(r'https?://\S+'), ' ')
          .replaceAllMapped(RegExp(r'`+([^`]+)`+'), (m) => m[1]!)
          .replaceAll(RegExp(r'[*_~]+'), '');
      cleaned = cleaned.replaceAll(RegExp(r'\s+'), ' ').trim();
      if (cleaned.isEmpty) continue;
      if (buffer.isNotEmpty) buffer.write(' ');
      buffer.write(cleaned);
      if (buffer.length >= 600) break;
    }
    final result = buffer.toString().trim();
    return result.length > 600 ? result.substring(0, 600) : result;
  }
}
