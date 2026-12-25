import 'dart:io';
import 'dart:typed_data';

import 'package:crypto/crypto.dart' as crypto;
import 'package:http/http.dart' as http;
import 'package:http/io_client.dart';

String sha256HexOfDer(List<int> derBytes) {
  return crypto.sha256.convert(derBytes).toString().toLowerCase();
}

bool constantTimeEqualsAscii(String a, String b) {
  if (a.length != b.length) {
    return false;
  }
  var diff = 0;
  for (var i = 0; i < a.length; i++) {
    diff |= a.codeUnitAt(i) ^ b.codeUnitAt(i);
  }
  return diff == 0;
}

bool verifyCertificatePin(Uint8List derBytes, String expectedFingerprintHex) {
  final normalizedExpected = expectedFingerprintHex.trim().toLowerCase();
  if (normalizedExpected.length != 64) {
    return false;
  }
  final actualHex = sha256HexOfDer(derBytes);
  return constantTimeEqualsAscii(actualHex, normalizedExpected);
}

HttpClient createPinnedHttpClient(
  String expectedFingerprintHex, {
  Duration connectionTimeout = const Duration(seconds: 8),
}) {
  final normalizedPin = expectedFingerprintHex.trim().toLowerCase();
  final context = SecurityContext(withTrustedRoots: false);
  final client = HttpClient(context: context)
    ..connectionTimeout = connectionTimeout
    ..idleTimeout = const Duration(seconds: 30)
    ..badCertificateCallback = (X509Certificate cert, String host, int port) {
      return verifyCertificatePin(cert.der, normalizedPin);
    };
  return client;
}

typedef PinnedHttpClientFactory = HttpClient Function(String fingerprintHex);

class PinnedTransport {
  PinnedTransport({
    required this.fingerprintHex,
    PinnedHttpClientFactory? factory,
  }) : _ioHttpClient = (factory ?? createPinnedHttpClient)(fingerprintHex) {
    httpClient = IOClient(_ioHttpClient);
  }

  final String fingerprintHex;
  final HttpClient _ioHttpClient;
  late final http.Client httpClient;

  HttpClient get rawHttpClient => _ioHttpClient;

  void close() {
    httpClient.close();
    _ioHttpClient.close(force: true);
  }
}
