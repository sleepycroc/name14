import 'dart:convert';

import 'identity.dart';

/// A registration this phone erased while its Mac could not be told. It keeps
/// the old signing key only so the phone can still ask that Mac to forget it.
class PendingRevoke {
  const PendingRevoke({
    required this.deviceId,
    required this.hosts,
    required this.port,
    required this.fingerprint,
    required this.seedBase64,
  });

  final String deviceId;
  final List<String> hosts;
  final int port;
  final String fingerprint;
  final String seedBase64;

  Map<String, dynamic> toJson() => {
    'deviceId': deviceId,
    'hosts': hosts,
    'port': port,
    'fingerprint': fingerprint,
    'seed': seedBase64,
  };

  factory PendingRevoke.fromJson(Map<String, dynamic> json) => PendingRevoke(
    deviceId: json['deviceId'] as String,
    hosts: (json['hosts'] as List<dynamic>).cast<String>(),
    port: json['port'] as int,
    fingerprint: json['fingerprint'] as String,
    seedBase64: json['seed'] as String,
  );
}

class PendingRevokeStore {
  PendingRevokeStore(this._store);

  static const String storageKey = 'name14.pending_revokes_json';

  final KeyValueSecureStore _store;
  Future<void> _lastUpdate = Future<void>.value();

  Future<List<PendingRevoke>> load() async {
    final raw = await _store.read(storageKey);
    if (raw == null) return const [];
    return [
      for (final entry in jsonDecode(raw) as List<dynamic>)
        PendingRevoke.fromJson(entry as Map<String, dynamic>),
    ];
  }

  Future<void> add(PendingRevoke entry) => _update(
    (entries) => [...entries.where((e) => e.deviceId != entry.deviceId), entry],
  );

  Future<void> remove(String deviceId) =>
      _update((entries) => [...entries.where((e) => e.deviceId != deviceId)]);

  /// One update at a time: an erase and a finished revoke can overlap, and
  /// each rewrites the whole list.
  Future<void> _update(
    List<PendingRevoke> Function(List<PendingRevoke> entries) change,
  ) {
    final update = _lastUpdate.then((_) async {
      final entries = change(await load());
      if (entries.isEmpty) {
        await _store.delete(storageKey);
      } else {
        await _store.write(storageKey, jsonEncode(entries));
      }
    });
    // The caller gets the error; the next update must still run.
    _lastUpdate = update.then((_) {}, onError: (_) {});
    return update;
  }
}
