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

class PlatformSpeechInput implements SpeechInput {
  PlatformSpeechInput([SpeechToText? plugin])
    : _speech = plugin ?? SpeechToText();

  final SpeechToText _speech;
  bool _initialized = false;
  bool _active = false;
  bool _deliveredFinal = false;
  String _latestWords = '';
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
    _onResult = onResult;
    _onEndedWithoutSpeech = onEndedWithoutSpeech;
    _onError = onError;
    _deliveredFinal = false;
    _latestWords = '';

    if (!_initialized) {
      _initialized = await _speech.initialize(
        onStatus: _handleStatus,
        onError: _handleError,
      );
    }
    if (!_initialized) {
      _active = false;
      onError('음성 인식 권한을 확인해 주세요.');
      return false;
    }

    _active = true;
    try {
      await _speech.listen(
        onResult: _handleResult,
        listenOptions: SpeechListenOptions(
          localeId: localeId,
          partialResults: true,
          listenMode: ListenMode.dictation,
          pauseFor: const Duration(seconds: 2),
          cancelOnError: true,
        ),
      );
      return true;
    } on Object {
      _active = false;
      onError('음성 인식을 시작하지 못했습니다.');
      return false;
    }
  }

  void _handleResult(SpeechRecognitionResult result) {
    if (!_active) return;
    _latestWords = result.recognizedWords;
    if (result.finalResult) {
      _deliveredFinal = true;
      _active = false;
    }
    _onResult?.call(
      SpeechCaptureUpdate(
        text: result.recognizedWords,
        isFinal: result.finalResult,
      ),
    );
  }

  void _handleStatus(String status) {
    if (!_active) return;
    if (status == SpeechToText.doneStatus || status == 'doneNoResult') {
      _active = false;
      if (_deliveredFinal) return;
      _deliveredFinal = true;
      if (_latestWords.trim().isNotEmpty) {
        _onResult?.call(
          SpeechCaptureUpdate(text: _latestWords, isFinal: true),
        );
      } else {
        _onEndedWithoutSpeech?.call();
      }
    }
  }

  void _handleError(SpeechRecognitionError error) {
    if (!_active) return;
    _active = false;
    final code = error.errorMsg.toLowerCase();
    if (code.contains('no_match') || code.contains('speech_timeout')) {
      if (_latestWords.trim().isNotEmpty && !_deliveredFinal) {
        _deliveredFinal = true;
        _onResult?.call(
          SpeechCaptureUpdate(text: _latestWords, isFinal: true),
        );
      } else {
        _onEndedWithoutSpeech?.call();
      }
      return;
    }
    _onError?.call('음성 인식 중 오류가 발생했습니다.');
  }

  @override
  Future<void> stopListening() async {
    if (!_initialized) return;
    await _speech.stop();
  }

  @override
  Future<void> cancelListening() async {
    _active = false;
    _onResult = null;
    _onEndedWithoutSpeech = null;
    _onError = null;
    if (!_initialized) return;
    await _speech.cancel();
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
