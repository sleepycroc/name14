import 'package:shared_preferences/shared_preferences.dart';

class AppSettings {
  const AppSettings({
    this.speechLocale = 'ko-KR',
    this.readRepliesAloud = true,
    this.autoSendOnSpeechPause = true,
  });

  final String speechLocale;
  final bool readRepliesAloud;
  final bool autoSendOnSpeechPause;

  AppSettings copyWith({
    String? speechLocale,
    bool? readRepliesAloud,
    bool? autoSendOnSpeechPause,
  }) {
    return AppSettings(
      speechLocale: speechLocale ?? this.speechLocale,
      readRepliesAloud: readRepliesAloud ?? this.readRepliesAloud,
      autoSendOnSpeechPause:
          autoSendOnSpeechPause ?? this.autoSendOnSpeechPause,
    );
  }
}

class AppSettingsStore {
  const AppSettingsStore(this._prefs);

  static const String speechLocaleKey = 'name14.settings.speech_locale';
  static const String readRepliesAloudKey =
      'name14.settings.read_replies_aloud';
  static const String autoSendOnSpeechPauseKey =
      'name14.settings.auto_send_on_speech_pause';
  static const String lastEventSeqPrefix = 'name14.events.last_seq.';

  final SharedPreferences _prefs;

  AppSettings load() {
    return AppSettings(
      speechLocale: _prefs.getString(speechLocaleKey) ?? 'ko-KR',
      readRepliesAloud: _prefs.getBool(readRepliesAloudKey) ?? true,
      autoSendOnSpeechPause: _prefs.getBool(autoSendOnSpeechPauseKey) ?? true,
    );
  }

  Future<void> setSpeechLocale(String locale) async {
    await _prefs.setString(speechLocaleKey, locale);
  }

  Future<void> setReadRepliesAloud(bool enabled) async {
    await _prefs.setBool(readRepliesAloudKey, enabled);
  }

  Future<void> setAutoSendOnSpeechPause(bool enabled) async {
    await _prefs.setBool(autoSendOnSpeechPauseKey, enabled);
  }

  int loadLastEventSeq(String deviceId) {
    return _prefs.getInt('$lastEventSeqPrefix$deviceId') ?? 0;
  }

  Future<void> saveLastEventSeq(String deviceId, int seq) async {
    await _prefs.setInt('$lastEventSeqPrefix$deviceId', seq);
  }

  Future<void> clearLastEventSeq(String deviceId) async {
    await _prefs.remove('$lastEventSeqPrefix$deviceId');
  }
}
