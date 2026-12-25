import 'dart:async';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/services.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';

import 'android_push_background.dart';
import 'push_config.dart';

abstract interface class IosPushPlatformDriver {
  /// Starts delivering tokens and taps, including the tap that launched the app.
  Future<void> initialize({
    required void Function(String token) onToken,
    required void Function(Object? payload) onNotificationTap,
  });

  Future<void> requestPermission();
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
}

abstract interface class AndroidPushPlatformDriver {
  /// Starts showing messages that arrive while the app is open and delivering
  /// taps, including the tap that launched the app.
  Future<void> initialize({
    required void Function(Object? payload) onNotificationTap,
  });

  Future<void> requestPermission();

  /// Starts FCM with [config] and returns the current token.
  Future<String?> startFirebase({
    required AndroidPushConfig config,
    required void Function(String token) onTokenRefresh,
  });

  Future<void> stopFirebase();
}

class RealAndroidPushPlatformDriver implements AndroidPushPlatformDriver {
  final FlutterLocalNotificationsPlugin _notifications =
      FlutterLocalNotificationsPlugin();
  StreamSubscription<String>? _tokenRefreshes;

  @override
  Future<void> initialize({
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
        showAndroidNotificationForData(_notifications, message.data),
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
  Future<String?> startFirebase({
    required AndroidPushConfig config,
    required void Function(String token) onTokenRefresh,
  }) async {
    await ensureAndroidFirebaseInitialized(config);
    _tokenRefreshes ??= FirebaseMessaging.instance.onTokenRefresh.listen(
      onTokenRefresh,
    );
    return FirebaseMessaging.instance.getToken();
  }

  @override
  Future<void> stopFirebase() async {
    final tokenRefreshes = _tokenRefreshes;
    _tokenRefreshes = null;
    await tokenRefreshes?.cancel();
  }
}
