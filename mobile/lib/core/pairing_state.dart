import 'dart:convert';
import 'dart:io';

import 'package:path_provider/path_provider.dart';

import 'identity.dart';

sealed class RetentionPolicy {
  const RetentionPolicy();

  String get koreanLabel;
  Map<String, dynamic> toJson();

  static const RetentionPolicy idle7Days = IdleRetentionPolicy(7);
  static const RetentionPolicy idle30Days = IdleRetentionPolicy(30);
  static const RetentionPolicy idle90Days = IdleRetentionPolicy(90);
  static const RetentionPolicy forever = ForeverRetentionPolicy();

  static const List<RetentionPolicy> options = [
    idle7Days,
    idle30Days,
    idle90Days,
    forever,
  ];

  static RetentionPolicy fromJson(Map<String, dynamic> json) {
    final kind = json['kind'];
    return switch (kind) {
      'idle' => switch (json['days']) {
        7 => idle7Days,
        30 => idle30Days,
        90 => idle90Days,
        final Object? other => throw FormatException(
          'Invalid idle retention days: $other',
        ),
      },
      'forever' => forever,
      final Object? other => throw FormatException(
        'Invalid retention kind: $other',
      ),
    };
  }
}

final class IdleRetentionPolicy extends RetentionPolicy {
  const IdleRetentionPolicy(this.days);

  final int days;

  @override
  String get koreanLabel => '$days일 동안 사용하지 않으면 해제';

  @override
  Map<String, dynamic> toJson() => {'kind': 'idle', 'days': days};

  @override
  bool operator ==(Object other) =>
      other is IdleRetentionPolicy && other.days == days;

  @override
  int get hashCode => days.hashCode;
}

final class ForeverRetentionPolicy extends RetentionPolicy {
  const ForeverRetentionPolicy();

  @override
  String get koreanLabel => '직접 연결을 끊을 때까지';

  @override
  Map<String, dynamic> toJson() => {'kind': 'forever'};

  @override
  bool operator ==(Object other) => other is ForeverRetentionPolicy;

  @override
  int get hashCode => 0;
}

class DeviceInfo {
  const DeviceInfo({
    required this.id,
    required this.name,
    required this.platform,
    required this.createdAt,
    required this.lastSeenAt,
    required this.retention,
    required this.current,
  });

  final String id;
  final String name;
  final String platform;
  final DateTime createdAt;
  final DateTime lastSeenAt;
  final RetentionPolicy retention;
  final bool current;

  factory DeviceInfo.fromJson(Map<String, dynamic> json) {
    return DeviceInfo(
      id: json['id'] as String,
      name: json['name'] as String,
      platform: json['platform'] as String,
      createdAt: DateTime.parse(json['createdAt'] as String),
      lastSeenAt: DateTime.parse(json['lastSeenAt'] as String),
      retention: RetentionPolicy.fromJson(
        Map<String, dynamic>.from(json['retention'] as Map),
      ),
      current: json['current'] as bool,
    );
  }
}

class BlobMetadata {
  const BlobMetadata({
    required this.sha256,
    required this.size,
    required this.name,
    required this.mime,
  });

  final String sha256;
  final int size;
  final String name;
  final String mime;

  factory BlobMetadata.fromJson(Map<String, dynamic> json) {
    return BlobMetadata(
      sha256: json['sha256'] as String,
      size: (json['size'] as num).toInt(),
      name: json['name'] as String,
      mime: json['mime'] as String,
    );
  }

  Map<String, dynamic> toJson() => {
    'sha256': sha256,
    'size': size,
    'name': name,
    'mime': mime,
  };
}

class AppSummary {
  const AppSummary({required this.id, required this.contract});

  final String id;
  final String contract;

  factory AppSummary.fromJson(Map<String, dynamic> json) {
    return AppSummary(
      id: json['id'] as String,
      contract: json['contract'] as String,
    );
  }
}

class PairingRecord {
  const PairingRecord({
    required this.deviceId,
    required this.pairingId,
    required this.hosts,
    required this.port,
    required this.fingerprint,
    required this.macName,
    required this.retention,
    this.pushKey,
  });

  final String deviceId;

  /// The random value every push for this pairing carries. Null for a pairing
  /// made before the Mac sent one; such a phone accepts no pushes.
  final String? pairingId;
  final List<String> hosts;
  final int port;
  final String fingerprint;
  final String macName;
  final RetentionPolicy retention;

  /// base64 of the 32-byte key that decrypts pushes. Null for a pairing made
  /// before phones sent one; its pushes only say that something finished.
  final String? pushKey;

  Map<String, dynamic> toJson() => {
    'deviceId': deviceId,
    'pairingId': pairingId,
    'pushKey': pushKey,
    'hosts': hosts,
    'port': port,
    'fingerprint': fingerprint,
    'macName': macName,
    'retention': retention.toJson(),
  };

  factory PairingRecord.fromJson(Map<String, dynamic> json) {
    final rawHosts = json['hosts'] as List<dynamic>;
    return PairingRecord(
      deviceId: json['deviceId'] as String,
      pairingId: json['pairingId'] as String?,
      pushKey: json['pushKey'] as String?,
      hosts: List<String>.unmodifiable(rawHosts.map((e) => e as String)),
      port: (json['port'] as num).toInt(),
      fingerprint: (json['fingerprint'] as String).toLowerCase(),
      macName: json['macName'] as String,
      retention: RetentionPolicy.fromJson(
        Map<String, dynamic>.from(json['retention'] as Map),
      ),
    );
  }
}

class PairingStore {
  const PairingStore(this._store);

  static const String storageKey = 'name14.pairing_record_json';

  final KeyValueSecureStore _store;

  Future<PairingRecord?> load() async {
    final raw = await _store.read(storageKey);
    if (raw == null) return null;
    final decoded = jsonDecode(raw);
    if (decoded is! Map<String, dynamic>) {
      throw const FormatException('Invalid pairing record');
    }
    return PairingRecord.fromJson(decoded);
  }

  Future<void> save(PairingRecord record) async {
    await _store.write(storageKey, jsonEncode(record.toJson()));
  }

  Future<void> clear() => _store.delete(storageKey);
}

abstract interface class CacheDirectoryCleaner {
  Future<Directory> blobCacheDirectory();
  Future<void> wipeCachedFiles();
}

class PlatformCacheDirectoryCleaner implements CacheDirectoryCleaner {
  const PlatformCacheDirectoryCleaner();

  @override
  Future<Directory> blobCacheDirectory() async {
    final base = await getTemporaryDirectory();
    final dir = Directory('${base.path}/name14_blobs');
    if (!await dir.exists()) {
      await dir.create(recursive: true);
    }
    return dir;
  }

  @override
  Future<void> wipeCachedFiles() async {
    final base = await getTemporaryDirectory();
    final dir = Directory('${base.path}/name14_blobs');
    if (await dir.exists()) {
      await dir.delete(recursive: true);
    }
  }
}

class DirectoryCacheCleaner implements CacheDirectoryCleaner {
  DirectoryCacheCleaner(this._root);

  final Directory _root;

  @override
  Future<Directory> blobCacheDirectory() async {
    final dir = Directory('${_root.path}/name14_blobs');
    if (!await dir.exists()) {
      await dir.create(recursive: true);
    }
    return dir;
  }

  @override
  Future<void> wipeCachedFiles() async {
    final dir = Directory('${_root.path}/name14_blobs');
    if (await dir.exists()) {
      await dir.delete(recursive: true);
    }
  }
}
