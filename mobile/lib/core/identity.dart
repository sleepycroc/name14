import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:cryptography/cryptography.dart';
import 'package:flutter/foundation.dart' show kDebugMode;
import 'package:flutter/services.dart' show PlatformException;
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

abstract interface class KeyValueSecureStore {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
  Future<void> deleteAll();
}

bool allowsSimulatorFallback(
  ({bool debug, bool ios, bool simulator}) platform,
  PlatformException error,
) =>
    platform.debug &&
    platform.ios &&
    platform.simulator &&
    error.code == 'Unexpected security result code' &&
    error.details is int &&
    error.details == -34018; // errSecMissingEntitlement

class FlutterKeyValueSecureStore implements KeyValueSecureStore {
  const FlutterKeyValueSecureStore([
    this._storage = const FlutterSecureStorage(),
  ]);

  final FlutterSecureStorage _storage;

  Future<T> _access<T>(
    Future<T> Function() operation,
    Future<T> Function(KeyValueSecureStore) fallback,
  ) async {
    try {
      return await operation();
    } on PlatformException catch (error) {
      final platform = (
        debug: kDebugMode,
        ios: Platform.isIOS,
        simulator:
            kDebugMode &&
            Platform.isIOS &&
            (Platform.environment['SIMULATOR_UDID']?.isNotEmpty ?? false),
      );
      if (!allowsSimulatorFallback(platform, error)) rethrow;
      return fallback(_simulatorMemoryFallback);
    }
  }

  @override
  Future<String?> read(String key) =>
      _access(() => _storage.read(key: key), (store) => store.read(key));

  @override
  Future<void> write(String key, String value) => _access(
    () => _storage.write(key: key, value: value),
    (store) => store.write(key, value),
  );

  @override
  Future<void> delete(String key) =>
      _access(() => _storage.delete(key: key), (store) => store.delete(key));

  @override
  Future<void> deleteAll() =>
      _access(() => _storage.deleteAll(), (store) => store.deleteAll());

  static final InMemorySecureStore _simulatorMemoryFallback =
      InMemorySecureStore();
}

class InMemorySecureStore implements KeyValueSecureStore {
  InMemorySecureStore([Map<String, String>? initial])
    : _data = Map<String, String>.from(initial ?? const {});

  final Map<String, String> _data;

  Map<String, String> get snapshot => Map<String, String>.unmodifiable(_data);

  @override
  Future<String?> read(String key) async => _data[key];

  @override
  Future<void> write(String key, String value) async {
    _data[key] = value;
  }

  @override
  Future<void> delete(String key) async {
    _data.remove(key);
  }

  @override
  Future<void> deleteAll() async {
    _data.clear();
  }
}

class SessionSignInput {
  const SessionSignInput({
    required this.deviceId,
    required this.timestamp,
    required this.nonce,
    required this.certFingerprint,
  });

  final String deviceId;
  final String timestamp;
  final String nonce;
  final String certFingerprint;
}

Uint8List buildSessionSignatureMessage(SessionSignInput input) {
  final canonical =
      'name14-session-v1\n'
      '${input.deviceId}\n'
      '${input.timestamp}\n'
      '${input.nonce}\n'
      '${input.certFingerprint}';
  return Uint8List.fromList(utf8.encode(canonical));
}

class DeviceIdentity {
  DeviceIdentity._(this._algorithm, this._keyPair, this.publicKeyBytes);

  final Ed25519 _algorithm;
  final SimpleKeyPair _keyPair;
  final Uint8List publicKeyBytes;

  String get publicKeyBase64 => base64Encode(publicKeyBytes);

  static Future<DeviceIdentity> fromSeed(List<int> seedBytes) async {
    if (seedBytes.length != 32) {
      throw ArgumentError.value(
        seedBytes.length,
        'seedBytes.length',
        'Ed25519 seed must be 32 bytes',
      );
    }
    final algorithm = Ed25519();
    final keyPair = await algorithm.newKeyPairFromSeed(seedBytes);
    final publicKey = await keyPair.extractPublicKey();
    return DeviceIdentity._(
      algorithm,
      keyPair,
      Uint8List.fromList(publicKey.bytes),
    );
  }

  static Future<DeviceIdentity> generate() async {
    final algorithm = Ed25519();
    final keyPair = await algorithm.newKeyPair();
    final publicKey = await keyPair.extractPublicKey();
    return DeviceIdentity._(
      algorithm,
      keyPair,
      Uint8List.fromList(publicKey.bytes),
    );
  }

  Future<Uint8List> extractSeed() async {
    final bytes = await _keyPair.extractPrivateKeyBytes();
    return Uint8List.fromList(bytes);
  }

  Future<Uint8List> signBytes(List<int> message) async {
    final signature = await _algorithm.sign(message, keyPair: _keyPair);
    return Uint8List.fromList(signature.bytes);
  }

  Future<String> signSessionBase64(SessionSignInput input) async {
    final message = buildSessionSignatureMessage(input);
    final sig = await signBytes(message);
    return base64Encode(sig);
  }
}

class IdentityStore {
  IdentityStore(this._store);

  static const String seedStorageKey = 'name14.ed25519_seed_b64';

  final KeyValueSecureStore _store;
  DeviceIdentity? _cached;

  Future<DeviceIdentity> loadOrCreate() async {
    final existing = await _load();
    if (existing != null) return existing;
    final created = await DeviceIdentity.generate();
    final seed = await created.extractSeed();
    await _store.write(seedStorageKey, base64Encode(seed));
    return _cached = created;
  }

  Future<DeviceIdentity> loadRegistered() async {
    return await _load() ??
        (throw const FormatException('Missing device seed'));
  }

  Future<DeviceIdentity?> _load() async {
    final existing = _cached;
    if (existing != null) {
      return existing;
    }

    final encoded = await _store.read(seedStorageKey);
    if (encoded == null) return null;
    final seed = base64Decode(encoded);
    if (seed.length != 32) {
      throw const FormatException('Invalid device seed');
    }
    return _cached = await DeviceIdentity.fromSeed(seed);
  }

  Future<void> wipe() async {
    _cached = null;
    await _store.delete(seedStorageKey);
  }
}
