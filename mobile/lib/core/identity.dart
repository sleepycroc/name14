import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:cryptography/cryptography.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

abstract interface class KeyValueSecureStore {
  Future<String?> read(String key);
  Future<void> write(String key, String value);
  Future<void> delete(String key);
  Future<void> deleteAll();
}

class FlutterKeyValueSecureStore implements KeyValueSecureStore {
  const FlutterKeyValueSecureStore([
    this._storage = const FlutterSecureStorage(),
  ]);

  final FlutterSecureStorage _storage;

  @override
  Future<String?> read(String key) async {
    try {
      return await _storage.read(key: key);
    } on Object {
      return _fallbackForSimulator()?.read(key);
    }
  }

  @override
  Future<void> write(String key, String value) async {
    try {
      await _storage.write(key: key, value: value);
    } on Object {
      final fallback = _fallbackForSimulator();
      if (fallback != null) {
        await fallback.write(key, value);
        return;
      }
      rethrow;
    }
  }

  @override
  Future<void> delete(String key) async {
    try {
      await _storage.delete(key: key);
    } on Object {
      await _fallbackForSimulator()?.delete(key);
    }
  }

  @override
  Future<void> deleteAll() async {
    try {
      await _storage.deleteAll();
    } on Object {
      await _fallbackForSimulator()?.deleteAll();
    }
  }

  static final InMemorySecureStore _simulatorMemoryFallback =
      InMemorySecureStore();

  static InMemorySecureStore? _fallbackForSimulator() {
    // Unsigned `--no-codesign` iOS simulator binaries lack keychain entitlements
    // (-34018 errSecMissingEntitlement). Fall back to in-memory storage ONLY in
    // debug builds running inside the iOS simulator; never write keys to disk
    // or shared_preferences.
    var isDebug = false;
    assert(() {
      isDebug = true;
      return true;
    }());
    if (!isDebug) {
      return null;
    }
    if (Platform.environment.containsKey('SIMULATOR_DEVICE_NAME') ||
        Platform.environment.containsKey('SIMULATOR_UDID')) {
      return _simulatorMemoryFallback;
    }
    return null;
  }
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
    final existing = _cached;
    if (existing != null) {
      return existing;
    }

    final encoded = await _store.read(seedStorageKey);
    if (encoded != null && encoded.isNotEmpty) {
      final seed = base64Decode(encoded);
      if (seed.length == 32) {
        final identity = await DeviceIdentity.fromSeed(seed);
        _cached = identity;
        return identity;
      }
    }

    final created = await DeviceIdentity.generate();
    final seed = await created.extractSeed();
    await _store.write(seedStorageKey, base64Encode(seed));
    _cached = created;
    return created;
  }

  Future<void> wipe() async {
    _cached = null;
    await _store.delete(seedStorageKey);
  }
}
