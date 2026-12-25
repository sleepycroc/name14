// Verbatim copy of lib/features/push/push_payload.dart at efed66b, the last
// client that paired without a push key. Phones still run it, so do not edit:
// it decides whether they show a push.
import 'dart:convert';

import 'package:flutter/foundation.dart';

/// Destination route opened when a user taps a push notification.
@immutable
class PushThreadRoute {
  const PushThreadRoute({
    required this.app,
    required this.space,
    required this.threadId,
    this.seq,
    this.pairing,
  });

  final String app;
  final String space;
  final String threadId;
  final int? seq;

  /// Device id of the pairing the notification was shown under. The phone adds
  /// it; it is null when that pairing is unknown.
  final String? pairing;

  @override
  bool operator ==(Object other) {
    return other is PushThreadRoute &&
        other.app == app &&
        other.space == space &&
        other.threadId == threadId &&
        other.seq == seq &&
        other.pairing == pairing;
  }

  @override
  int get hashCode => Object.hash(app, space, threadId, seq, pairing);

  @override
  String toString() =>
      'PushThreadRoute(app: $app, space: $space, threadId: $threadId, seq: $seq, '
      'pairing: $pairing)';
}

/// Alert fields plus routing data parsed from an FCM data-only payload.
@immutable
class FcmNotificationPayload {
  const FcmNotificationPayload({
    required this.title,
    required this.body,
    required this.route,
    required this.notificationId,
    required this.serializedPayload,
  });

  final String title;
  final String body;
  final PushThreadRoute route;
  final int notificationId;
  final String serializedPayload;
}

/// Pure function mapping either an APNs payload map, an FCM data map, or a
/// JSON-encoded string of either shape into a [PushThreadRoute].
///
/// Supported shapes:
/// - APNs: `{"aps": {...}, "name14": {"app": "...", "space": "...", "thread": "...", "seq": 42}}`
/// - FCM: `{"title": "...", "body": "...", "app": "...", "space": "...", "thread": "...", "seq": "42"}`
///
/// Either shape may carry a `pairing` key next to these, see
/// [PushThreadRoute.pairing].
///
/// Returns `null` when required routing fields (`space`, `thread`) are missing,
/// empty, or malformed.
PushThreadRoute? parsePushThreadRoute(Object? rawPayload) {
  final map = _coerceStringKeyedMap(rawPayload);
  if (map == null) {
    return null;
  }

  final nested = map['name14'];
  if (map.containsKey('name14')) {
    final name14Map = _coerceDynamicMap(nested);
    if (name14Map == null) {
      return null;
    }
    return _extractRouteFromFields(name14Map, map['pairing']);
  }

  return _extractRouteFromFields(map, map['pairing']);
}

FcmNotificationPayload? parseFcmNotificationPayload(
  Map<String, dynamic> rawData, {
  required String pairing,
}) {
  final route = parsePushThreadRoute(rawData);
  if (route == null) {
    return null;
  }
  final titleRaw = rawData['title'];
  final bodyRaw = rawData['body'];
  if (titleRaw is! String || titleRaw.trim().isEmpty) {
    return null;
  }
  if (bodyRaw != null && bodyRaw is! String) {
    return null;
  }
  final title = titleRaw.trim();
  final body = (bodyRaw as String?) ?? '';
  final idSeed = route.seq ?? Object.hash(route.space, route.threadId);
  final notificationId = idSeed.abs() & 0x7fffffff;
  final serialized = jsonEncode(<String, dynamic>{
    'app': route.app,
    'space': route.space,
    'thread': route.threadId,
    if (route.seq != null) 'seq': route.seq.toString(),
    'pairing': pairing,
  });
  return FcmNotificationPayload(
    title: title,
    body: body,
    route: route,
    notificationId: notificationId,
    serializedPayload: serialized,
  );
}

Map<String, dynamic>? _coerceStringKeyedMap(Object? raw) {
  if (raw == null) {
    return null;
  }
  if (raw is String) {
    final trimmed = raw.trim();
    if (trimmed.isEmpty) {
      return null;
    }
    try {
      final decoded = jsonDecode(trimmed);
      return _coerceDynamicMap(decoded);
    } on FormatException {
      return null;
    }
  }
  return _coerceDynamicMap(raw);
}

Map<String, dynamic>? _coerceDynamicMap(Object? raw) {
  if (raw is! Map) {
    return null;
  }
  final result = <String, dynamic>{};
  for (final entry in raw.entries) {
    final key = entry.key;
    if (key is! String) {
      return null;
    }
    result[key] = entry.value;
  }
  return result;
}

PushThreadRoute? _extractRouteFromFields(
  Map<String, dynamic> fields,
  Object? pairing,
) {
  final space = _nonEmptyString(fields['space']);
  final thread = _nonEmptyString(fields['thread']);
  if (space == null || thread == null) {
    return null;
  }

  final rawApp = fields['app'];
  if (rawApp != null && _nonEmptyString(rawApp) == null) {
    return null;
  }
  final app = _nonEmptyString(rawApp) ?? 'dori-dock';

  int? seq;
  if (fields.containsKey('seq') && fields['seq'] != null) {
    seq = _parsePositiveSeq(fields['seq']);
    if (seq == null) {
      return null;
    }
  }

  return PushThreadRoute(
    app: app,
    space: space,
    threadId: thread,
    seq: seq,
    pairing: _nonEmptyString(pairing),
  );
}

String? _nonEmptyString(Object? value) {
  if (value is! String) {
    return null;
  }
  final trimmed = value.trim();
  return trimmed.isEmpty ? null : trimmed;
}

int? _parsePositiveSeq(Object? raw) {
  if (raw is int) {
    return raw >= 1 ? raw : null;
  }
  if (raw is String) {
    if (!RegExp(r'^[1-9][0-9]*$').hasMatch(raw)) {
      return null;
    }
    return int.tryParse(raw);
  }
  return null;
}
