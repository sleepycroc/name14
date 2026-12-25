import 'package:name14/features/voice/speech_engine.dart';

class FakeSpeechInput implements SpeechInput {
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

class FakeSpeechOutput implements SpeechOutput {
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
