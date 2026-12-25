import 'dart:convert';

import 'package:firebase_core/firebase_core.dart';
import 'package:flutter/foundation.dart';

/// Validated Android Firebase options returned by `GET /v1/push-config`.
@immutable
class AndroidPushConfig {
  const AndroidPushConfig({
    required this.apiKey,
    required this.appId,
    required this.senderId,
    required this.projectId,
  });

  final String apiKey;
  final String appId;
  final String senderId;
  final String projectId;

  FirebaseOptions toFirebaseOptions() {
    return FirebaseOptions(
      apiKey: apiKey,
      appId: appId,
      messagingSenderId: senderId,
      projectId: projectId,
    );
  }

  Map<String, String> toJson() {
    return <String, String>{
      'apiKey': apiKey,
      'appId': appId,
      'senderId': senderId,
      'projectId': projectId,
    };
  }

  String encode() => jsonEncode(toJson());

  /// Parses the daemon's `GET /v1/push-config` response.
  /// Returns `null` when push is unconfigured (`{}`) or any required key is
  /// missing or empty.
  static AndroidPushConfig? tryParse(Map<String, dynamic> json) {
    if (json.isEmpty) {
      return null;
    }
    final apiKey = _nonEmpty(json['apiKey']);
    final appId = _nonEmpty(json['appId']);
    final senderId = _nonEmpty(json['senderId']);
    final projectId = _nonEmpty(json['projectId']);
    if (apiKey == null ||
        appId == null ||
        senderId == null ||
        projectId == null) {
      return null;
    }
    return AndroidPushConfig(
      apiKey: apiKey,
      appId: appId,
      senderId: senderId,
      projectId: projectId,
    );
  }

  static AndroidPushConfig? tryDecode(String? raw) {
    if (raw == null || raw.trim().isEmpty) {
      return null;
    }
    try {
      final decoded = jsonDecode(raw);
      if (decoded is! Map) {
        return null;
      }
      return tryParse(Map<String, dynamic>.from(decoded));
    } on FormatException {
      return null;
    }
  }

  static String? _nonEmpty(Object? raw) {
    if (raw is! String) {
      return null;
    }
    final trimmed = raw.trim();
    return trimmed.isEmpty ? null : trimmed;
  }

  @override
  bool operator ==(Object other) {
    return other is AndroidPushConfig &&
        other.apiKey == apiKey &&
        other.appId == appId &&
        other.senderId == senderId &&
        other.projectId == projectId;
  }

  @override
  int get hashCode => Object.hash(apiKey, appId, senderId, projectId);
}
