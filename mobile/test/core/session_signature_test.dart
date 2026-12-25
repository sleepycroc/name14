import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:name14/core/identity.dart';

Uint8List _hexToBytes(String hex) {
  final result = Uint8List(hex.length ~/ 2);
  for (var i = 0; i < result.length; i++) {
    result[i] = int.parse(hex.substring(i * 2, i * 2 + 2), radix: 16);
  }
  return result;
}

String _bytesToHex(List<int> bytes) {
  final sb = StringBuffer();
  for (final b in bytes) {
    sb.write(b.toRadixString(16).padLeft(2, '0'));
  }
  return sb.toString();
}

void main() {
  test(
    'session signature message and Ed25519 signature match proto/fixtures/session-signature.json byte for byte',
    () async {
      final fixtureFile = File('../proto/fixtures/session-signature.json');
      final fixture =
          jsonDecode(await fixtureFile.readAsString()) as Map<String, dynamic>;

      final seedBytes = _hexToBytes(fixture['seedHex'] as String);
      final identity = await DeviceIdentity.fromSeed(seedBytes);

      expect(identity.publicKeyBase64, fixture['publicKey']);

      final input = SessionSignInput(
        deviceId: fixture['deviceId'] as String,
        timestamp: fixture['timestamp'] as String,
        nonce: fixture['nonce'] as String,
        certFingerprint: fixture['certFingerprint'] as String,
      );

      final messageBytes = buildSessionSignatureMessage(input);
      expect(_bytesToHex(messageBytes), fixture['messageHex']);

      final signatureBase64 = await identity.signSessionBase64(input);
      expect(signatureBase64, fixture['signature']);
    },
  );

  test(
    'IdentityStore persists Ed25519 seed in secure store and wipes it cleanly',
    () async {
      final secureStore = InMemorySecureStore();
      final store1 = IdentityStore(secureStore);
      final id1 = await store1.loadOrCreate();

      expect(secureStore.snapshot, contains(IdentityStore.seedStorageKey));

      final store2 = IdentityStore(secureStore);
      final id2 = await store2.loadOrCreate();
      expect(id2.publicKeyBase64, id1.publicKeyBase64);

      await store2.wipe();
      expect(secureStore.snapshot, isEmpty);

      final id3 = await store2.loadOrCreate();
      expect(id3.publicKeyBase64, isNot(id1.publicKeyBase64));
    },
  );
}
