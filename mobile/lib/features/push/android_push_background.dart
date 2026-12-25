import 'dart:async';

import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../../core/identity.dart';
import '../../core/pairing_state.dart';
import '../../core/settings_store.dart';
import 'push_config.dart';
import 'push_payload.dart';

const AndroidNotificationChannel _channel = AndroidNotificationChannel(
  'name14_dori_done',
  'Dori 작업 알림',
  description: 'Dori 작업 완료 알림을 표시합니다.',
  importance: Importance.high,
);

Future<void> initializeAndroidNotifications(
  FlutterLocalNotificationsPlugin plugin, {
  void Function(Object? payload)? onNotificationTap,
}) async {
  await plugin.initialize(
    settings: const InitializationSettings(
      android: AndroidInitializationSettings('@mipmap/ic_launcher'),
    ),
    onDidReceiveNotificationResponse: (response) =>
        onNotificationTap?.call(response.payload),
  );
  await plugin
      .resolvePlatformSpecificImplementation<
        AndroidFlutterLocalNotificationsPlugin
      >()
      ?.createNotificationChannel(_channel);
}

Future<void> ensureAndroidFirebaseInitialized(AndroidPushConfig config) async {
  if (Firebase.apps.isEmpty) {
    await Firebase.initializeApp(options: config.toFirebaseOptions());
  }
}

/// Shows the notification for a data-only FCM message, or nothing when the
/// message does not carry the pairing id [currentPairing] returns. The same
/// message always gets the same notification id, so a repeated delivery
/// replaces the first.
Future<void> showAndroidNotificationForData(
  FlutterLocalNotificationsPlugin plugin,
  Map<String, dynamic> data,
  FutureOr<String?> Function() currentPairing,
) async {
  final pairing = await currentPairing();
  if (pairing == null) {
    return;
  }
  final notification = parseFcmNotificationPayload(data);
  if (notification == null || notification.route.pairing != pairing) {
    return;
  }
  await plugin.show(
    id: notification.notificationId,
    title: notification.title,
    body: notification.body,
    notificationDetails: NotificationDetails(
      android: AndroidNotificationDetails(
        _channel.id,
        _channel.name,
        channelDescription: _channel.description,
        importance: _channel.importance,
        priority: Priority.high,
        onlyAlertOnce: true,
      ),
    ),
    payload: notification.serializedPayload,
  );
  // Unpairing cancels what is on screen, which misses one still being shown.
  if (await currentPairing() != pairing) {
    await plugin.cancel(id: notification.notificationId);
  }
}

/// The stored pairing's id, or null when either store says it ended.
Future<String?> _storedPairing() async {
  final prefs = await SharedPreferences.getInstance();
  // This isolate outlives a message, and the app writes from another one.
  await prefs.reload();
  const secureStore = FlutterKeyValueSecureStore();
  if (AppSettingsStore(prefs).unpairedDeviceId != null ||
      await secureStore.read(AppSettingsStore.unpairedKey) != null) {
    return null;
  }
  return (await const PairingStore(secureStore).load())?.pairingId;
}

/// Runs in its own isolate when a message arrives while the app is not open.
@pragma('vm:entry-point')
Future<void> firebaseMessagingBackgroundHandler(RemoteMessage message) async {
  WidgetsFlutterBinding.ensureInitialized();
  if (await _storedPairing() == null) {
    return;
  }
  final prefs = await SharedPreferences.getInstance();
  final config = AndroidPushConfig.tryDecode(
    AppSettingsStore(prefs).loadPersistedAndroidPushConfig(),
  );
  if (config != null) {
    await ensureAndroidFirebaseInitialized(config);
  }

  final plugin = FlutterLocalNotificationsPlugin();
  await initializeAndroidNotifications(plugin);
  await showAndroidNotificationForData(plugin, message.data, _storedPairing);
}
