import 'dart:io';

import 'package:name14/core/pinned_http.dart';

class SelfSignedCertBundle {
  const SelfSignedCertBundle({
    required this.securityContext,
    required this.fingerprintHex,
    required this.tempDir,
  });

  final SecurityContext securityContext;
  final String fingerprintHex;
  final Directory tempDir;

  Future<void> dispose() async {
    if (await tempDir.exists()) {
      await tempDir.delete(recursive: true);
    }
  }

  static Future<SelfSignedCertBundle> generate() async {
    final dir = await Directory.systemTemp.createTemp('name14_test_cert_');
    final keyPath = '${dir.path}/key.pem';
    final certPath = '${dir.path}/cert.pem';
    final derPath = '${dir.path}/cert.der';

    final genResult = await Process.run('openssl', [
      'req',
      '-x509',
      '-newkey',
      'ec',
      '-pkeyopt',
      'ec_paramgen_curve:prime256v1',
      '-keyout',
      keyPath,
      '-out',
      certPath,
      '-days',
      '1',
      '-nodes',
      '-subj',
      '/CN=127.0.0.1',
      '-addext',
      'subjectAltName=IP:127.0.0.1',
    ]);
    if (genResult.exitCode != 0) {
      await dir.delete(recursive: true);
      throw StateError('openssl req failed: ${genResult.stderr}');
    }

    final derResult = await Process.run('openssl', [
      'x509',
      '-in',
      certPath,
      '-outform',
      'DER',
      '-out',
      derPath,
    ]);
    if (derResult.exitCode != 0) {
      await dir.delete(recursive: true);
      throw StateError('openssl x509 DER failed: ${derResult.stderr}');
    }

    final derBytes = await File(derPath).readAsBytes();
    final fingerprint = sha256HexOfDer(derBytes);
    final ctx = SecurityContext()
      ..useCertificateChain(certPath)
      ..usePrivateKey(keyPath);

    return SelfSignedCertBundle(
      securityContext: ctx,
      fingerprintHex: fingerprint,
      tempDir: dir,
    );
  }
}
