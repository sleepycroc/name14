import 'dart:async';

import 'package:flutter/foundation.dart';

import '../../core/api_client.dart';
import 'push_config.dart';
import 'push_payload.dart';
import 'push_platform_driver.dart';

/// Asks for notification permission after pairing, registers this phone's push
/// token with the Mac, and holds the thread a tapped notification asks for.
class PushNotificationController extends ChangeNotifier {
  PushNotificationController({
    required this.apiClient,
    TargetPlatform? platform,
    IosPushPlatformDriver? iosDriver,
    AndroidPushPlatformDriver? androidDriver,
  }) : _platform = platform ?? defaultTargetPlatform,
       _iosDriver = iosDriver ?? MethodChannelIosPushPlatformDriver(),
       _androidDriver = androidDriver ?? RealAndroidPushPlatformDriver() {
    _lastPhase = apiClient.phase;
    _lastDeviceId = apiClient.pairing?.deviceId;
    apiClient.addListener(_handleClientChange);
  }

  static const String needsFirebaseMessage = '알림 설정 필요 (Mac에서 Firebase 설정)';
  static const String connectFailedMessage = '알림을 연결하지 못했어요. 앱을 다시 열면 다시 시도해요.';

  final BridgeApiClient apiClient;
  final TargetPlatform _platform;
  final IosPushPlatformDriver _iosDriver;
  final AndroidPushPlatformDriver _androidDriver;

  late BridgeConnectionPhase _lastPhase;
  String? _lastDeviceId;
  bool _disposed = false;
  bool _postingToken = false;
  int _syncRevision = 0;
  String? _token;
  String? _statusMessage;
  PushThreadRoute? _pendingRoute;

  /// What the owner has to know about notifications, or null when all is well.
  String? get statusMessage => _statusMessage;

  String get _provider => _platform == TargetPlatform.iOS ? 'apns' : 'fcm';

  /// Returns the thread the last tapped notification asked for, once.
  PushThreadRoute? takePendingRoute() {
    final route = _pendingRoute;
    _pendingRoute = null;
    return route;
  }

  Future<void> initialize() async {
    if (_platform == TargetPlatform.iOS) {
      await _iosDriver.initialize(
        onToken: _handleToken,
        onNotificationTap: _handleTap,
      );
    } else if (_platform == TargetPlatform.android) {
      await _androidDriver.initialize(onNotificationTap: _handleTap);
    }
    await sync();
  }

  Future<void> requestPermission() async {
    if (_platform == TargetPlatform.iOS) {
      await _iosDriver.requestPermission();
    } else if (_platform == TargetPlatform.android) {
      await _androidDriver.requestPermission();
    }
  }

  /// Brings push registration up to date with the Mac. Safe to call at any
  /// time; when calls overlap, the latest one decides.
  Future<void> sync() async {
    if (_disposed || apiClient.phase != BridgeConnectionPhase.paired) {
      return;
    }
    if (_platform == TargetPlatform.android) {
      await _syncAndroid(++_syncRevision);
    } else {
      await _postToken();
    }
  }

  Future<void> _syncAndroid(int revision) async {
    final store = apiClient.settingsStore;
    AndroidPushConfig? config;
    try {
      config = AndroidPushConfig.tryParse(await apiClient.fetchPushConfig());
      if (_isStale(revision)) return;
      if (config == null) {
        await store.clearPersistedAndroidPushConfig();
      } else {
        await store.savePersistedAndroidPushConfig(config.encode());
      }
    } on Exception {
      // The Mac is unreachable: keep receiving with the options it gave before.
      config = AndroidPushConfig.tryDecode(
        store.loadPersistedAndroidPushConfig(),
      );
      if (_isStale(revision)) return;
      if (config == null) {
        _setStatus(connectFailedMessage);
        return;
      }
    }
    if (_isStale(revision)) return;

    if (config == null) {
      _token = null;
      _setStatus(needsFirebaseMessage);
      await _androidDriver.stopFirebase();
      return;
    }

    try {
      final token = await _androidDriver.startFirebase(
        config: config,
        onTokenRefresh: _handleToken,
      );
      if (_isStale(revision)) return;
      _token = token ?? _token;
    } on Exception {
      if (!_isStale(revision)) _setStatus(connectFailedMessage);
      return;
    }
    _setStatus(null);
    await _postToken();
  }

  bool _isStale(int revision) => _disposed || revision != _syncRevision;

  void _handleClientChange() {
    final previousPhase = _lastPhase;
    final previousDeviceId = _lastDeviceId;
    final paired = apiClient.phase == BridgeConnectionPhase.paired;
    _lastPhase = apiClient.phase;
    _lastDeviceId = paired ? apiClient.pairing?.deviceId : null;

    if (!paired) {
      if (previousPhase == BridgeConnectionPhase.paired) {
        _syncRevision += 1;
        _setStatus(null);
        if (_platform == TargetPlatform.android) {
          unawaited(_androidDriver.stopFirebase());
        }
      }
      return;
    }
    if (_lastDeviceId == null || _lastDeviceId == previousDeviceId) {
      return;
    }
    // A pairing restored from storage is not a new one, so it does not ask.
    final justPaired =
        previousPhase == BridgeConnectionPhase.unpaired ||
        previousPhase == BridgeConnectionPhase.paired;
    unawaited(_startForDevice(askPermission: justPaired));
  }

  Future<void> _startForDevice({required bool askPermission}) async {
    if (askPermission) {
      await requestPermission();
    }
    await sync();
  }

  void _handleTap(Object? payload) {
    final route = parsePushThreadRoute(payload);
    if (_disposed || route == null) {
      return;
    }
    _pendingRoute = route;
    notifyListeners();
  }

  void _handleToken(String token) {
    _token = token;
    unawaited(_postToken());
  }

  /// Posts the current token unless the Mac already has it. One run at a time,
  /// so a token that changes during a request is always the last one posted.
  Future<void> _postToken() async {
    if (_postingToken) {
      return;
    }
    _postingToken = true;
    try {
      while (!_disposed && apiClient.phase == BridgeConnectionPhase.paired) {
        final token = _token;
        final deviceId = apiClient.pairing?.deviceId;
        if (token == null || deviceId == null) return;
        final registered = apiClient.settingsStore.loadRegisteredPushToken(
          deviceId: deviceId,
          provider: _provider,
        );
        if (registered == token) {
          _setStatus(null);
          return;
        }
        await apiClient.registerPushToken(provider: _provider, token: token);
        if (apiClient.pairing?.deviceId == deviceId) {
          await apiClient.settingsStore.saveRegisteredPushToken(
            deviceId: deviceId,
            provider: _provider,
            token: token,
          );
        }
      }
    } on Exception {
      _setStatus(connectFailedMessage);
    } finally {
      _postingToken = false;
    }
  }

  void _setStatus(String? next) {
    if (_disposed || _statusMessage == next) {
      return;
    }
    _statusMessage = next;
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    apiClient.removeListener(_handleClientChange);
    unawaited(_androidDriver.stopFirebase());
    super.dispose();
  }
}
