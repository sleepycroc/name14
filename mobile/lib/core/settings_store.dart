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
  static const String selectedSpaceKey = 'name14.chat.selected_space';
  static const String androidPushConfigKey = 'name14.push.android_config';
  static const String staleFcmTokenKey = 'name14.push.stale_fcm_token';
  static const String registeredPushTokenPrefix =
      'name14.push.registered_token.';
  static const unpairedKey = 'name14.unpaired';

  final SharedPreferences _prefs;

  // Remains readable even if secure storage is unavailable during revocation.
  String? get unpairedDeviceId => _prefs.getString(unpairedKey);

  Future<bool> markUnpaired(String deviceId) =>
      _prefs.setString(unpairedKey, deviceId);

  Future<bool> clearUnpairedMarker() => _prefs.remove(unpairedKey);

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
    if (!await _prefs.setInt('$lastEventSeqPrefix$deviceId', seq)) {
      throw StateError('Failed to save event cursor');
    }
  }

  Future<void> clearLastEventSeq(String deviceId) async {
    await _prefs.remove('$lastEventSeqPrefix$deviceId');
  }

  String? loadSelectedSpace() => _prefs.getString(selectedSpaceKey);

  Future<void> saveSelectedSpace(String spaceId) async {
    await _prefs.setString(selectedSpaceKey, spaceId);
  }

  String? loadPersistedAndroidPushConfig() =>
      _prefs.getString(androidPushConfigKey);

  Future<void> savePersistedAndroidPushConfig(String encodedConfig) async {
    await _prefs.setString(androidPushConfigKey, encodedConfig);
  }

  Future<void> clearPersistedAndroidPushConfig() async {
    await _prefs.remove(androidPushConfigKey);
  }

  String? loadRegisteredPushToken({
    required String deviceId,
    required String provider,
  }) {
    return _prefs.getString('$registeredPushTokenPrefix$deviceId.$provider');
  }

  Future<void> saveRegisteredPushToken({
    required String deviceId,
    required String provider,
    required String token,
  }) async {
    await _prefs.setString(
      '$registeredPushTokenPrefix$deviceId.$provider',
      token,
    );
  }

  /// Whether FCM still has to be told to reject an ended pairing's token.
  bool get hasStaleFcmToken => _prefs.getBool(staleFcmTokenKey) ?? false;

  Future<void> clearStaleFcmToken() async {
    await _prefs.remove(staleFcmTokenKey);
  }

  Future<void> clearPushState(String deviceId) async {
    // Deleting the token needs these options and the network, so what is left
    // to do has to outlive them.
    if (_prefs.containsKey(androidPushConfigKey)) {
      await _prefs.setBool(staleFcmTokenKey, true);
    }
    await _prefs.remove(androidPushConfigKey);
    if (deviceId.isNotEmpty) {
      await _prefs.remove('$registeredPushTokenPrefix$deviceId.apns');
      await _prefs.remove('$registeredPushTokenPrefix$deviceId.fcm');
    }
  }
}
