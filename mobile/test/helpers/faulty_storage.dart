import 'package:flutter/services.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

class FaultyStorage extends FlutterSecureStorage {
  final values = <String, String>{};
  String? inaccessible;
  int status = -25308;
  bool ignoreDeletes = false;
  bool throwOnDelete = false;
  bool throwOnWrite = false;
  final deletes = <String>[];

  PlatformException get failure => PlatformException(
    code: 'Unexpected security result code',
    details: status,
  );

  @override
  Future<String?> read({
    required String key,
    Object? iOptions,
    Object? aOptions,
    Object? lOptions,
    Object? webOptions,
    Object? mOptions,
    Object? wOptions,
  }) async {
    if (key == inaccessible) throw failure;
    return values[key];
  }

  @override
  Future<void> write({
    required String key,
    required String? value,
    Object? iOptions,
    Object? aOptions,
    Object? lOptions,
    Object? webOptions,
    Object? mOptions,
    Object? wOptions,
  }) async {
    if (throwOnWrite) throw failure;
    if (value != null) values[key] = value;
  }

  @override
  Future<void> delete({
    required String key,
    Object? iOptions,
    Object? aOptions,
    Object? lOptions,
    Object? webOptions,
    Object? mOptions,
    Object? wOptions,
  }) async {
    deletes.add(key);
    if (throwOnDelete) throw failure;
    if (!ignoreDeletes) values.remove(key);
  }

  @override
  Future<void> deleteAll({
    Object? iOptions,
    Object? aOptions,
    Object? lOptions,
    Object? webOptions,
    Object? mOptions,
    Object? wOptions,
  }) async {
    if (throwOnDelete) throw failure;
    if (!ignoreDeletes) values.clear();
  }
}
