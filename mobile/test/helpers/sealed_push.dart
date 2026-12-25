import 'dart:convert';

import 'package:cryptography/cryptography.dart';

final String testPushKey = base64Encode(List.filled(32, 7));

/// Encrypts [content] the way the Mac does, see proto/v1/push-sealed.
Future<String> sealPush(
  Map<String, Object?> content, {
  required String pairing,
  String? key,
}) async {
  final box = await AesGcm.with256bits().encrypt(
    utf8.encode(jsonEncode(content)),
    secretKey: SecretKey(base64Decode(key ?? testPushKey)),
    aad: utf8.encode(pairing),
  );
  return base64Encode(box.concatenation());
}
