import 'dart:async';

import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/services.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';

import '../../core/pairing_state.dart';
import 'android_push_background.dart';
import 'push_config.dart';

abstract interface class IosPushPlatformDriver {
  /// Starts delivering tokens and taps, including the tap that launched the app.
  Future<void> initialize({
    required void Function(String token) onToken,
    required void Function(Object? payload) onNotificationTap,
  });

  Future<void> requestPermission();

  /// Asks for the push token. From now on, only pushes that carry [pairing] and
  /// can be decrypted with [key] are shown, and only their taps are delivered,
  /// with the decrypted route. Throws when the phone cannot store the key.
  Future<void> register({required String pairing, required String? key});

  /// Stops pushes and removes every notification and undelivered tap.
  Future<void> stop();
}

/// Talks to `PushNotificationBridge` in AppDelegate.swift.
class MethodChannelIosPushPlatformDriver implements IosPushPlatformDriver {
  static const MethodChannel _channel = MethodChannel(
    'com.sleepycroc.name14/push',
  );

  @override
  Future<void> initialize({
    required void Function(String token) onToken,
    required void Function(Object? payload) onNotificationTap,
  }) async {
    _channel.setMethodCallHandler((call) async {
      switch (call.method) {
        case 'onToken':
          onToken(call.arguments as String);
        case 'onNotificationTap':
          onNotificationTap(call.arguments);
        default:
          throw MissingPluginException('Unknown push call ${call.method}');
      }
    });
    await _channel.invokeMethod<void>('initialize');
  }

  @override
  Future<void> requestPermission() =>
      _channel.invokeMethod<void>('requestPermission');

  @override
  Future<void> register({required String pairing, required String? key}) =>
      _channel.invokeMethod<void>('register', {'pairing': pairing, 'key': key});

  @override
  Future<void> stop() => _channel.invokeMethod<void>('stop');
}

abstract interface class AndroidPushPlatformDriver {
  /// Starts showing messages that arrive while the app is open and are for the
  /// current pairing, and delivering taps, including the tap that launched
  /// the app.
  Future<void> initialize({
    required PairingRecord? Function() currentPairing,
    required void Function(Object? payload) onNotificationTap,
  });

  Future<void> requestPermission();

  Future<void> cancelNotifications();

  Future<void> startFirebase({
    required AndroidPushConfig config,
    required void Function(String token) onTokenRefresh,
  });

  Future<String?> getToken();

  /// Makes FCM reject the current token. Returns false when Firebase has not
  /// been started, and throws when FCM cannot be reached.
  Future<bool> deleteToken();

  Future<void> stopFirebase();
}

class RealAndroidPushPlatformDriver implements AndroidPushPlatformDriver {
  final FlutterLocalNotificationsPlugin _notifications =
      FlutterLocalNotificationsPlugin();
  StreamSubscription<String>? _tokenRefreshes;

  @override
  Future<void> initialize({
    required PairingRecord? Function() currentPairing,
    required void Function(Object? payload) onNotificationTap,
  }) async {
    await initializeAndroidNotifications(
      _notifications,
      onNotificationTap: onNotificationTap,
    );
    // Not in startFirebase: a message can arrive while the Mac is still being
    // asked for push-config, and one that nobody listens for is lost.
    FirebaseMessaging.onMessage.listen(
      (message) => unawaited(
        showAndroidNotification(_notifications, message, currentPairing),
      ),
    );
    final launch = await _notifications.getNotificationAppLaunchDetails();
    if (launch != null && launch.didNotificationLaunchApp) {
      onNotificationTap(launch.notificationResponse?.payload);
    }
  }

  @override
  Future<void> requestPermission() async {
    await _notifications
        .resolvePlatformSpecificImplementation<
          AndroidFlutterLocalNotificationsPlugin
        >()
        ?.requestNotificationsPermission();
  }

  @override
  Future<void> cancelNotifications() => _notifications.cancelAll();

  @override
  Future<void> startFirebase({
    required AndroidPushConfig config,
    required void Function(String token) onTokenRefresh,
  }) async {
    await ensureAndroidFirebaseInitialized(config);
    _tokenRefreshes ??= FirebaseMessaging.instance.onTokenRefresh.listen(
      onTokenRefresh,
    );
  }

  @override
  Future<String?> getToken() => FirebaseMessaging.instance.getToken();

  @override
  Future<bool> deleteToken() async {
    if (Firebase.apps.isEmpty) {
      return false;
    }
    await FirebaseMessaging.instance.deleteToken();
    return true;
  }

  @override
  Future<void> stopFirebase() async {
    final tokenRefreshes = _tokenRefreshes;
    _tokenRefreshes = null;
    await tokenRefreshes?.cancel();
  }
}
