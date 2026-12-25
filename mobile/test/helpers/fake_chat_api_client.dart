import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';
import 'dart:typed_data';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:crypto/crypto.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/events.dart';
import 'package:name14/core/identity.dart';
import 'package:name14/core/pairing_state.dart';
import 'package:name14/core/settings_store.dart';
import 'package:shared_preferences/shared_preferences.dart';

class RecordedAppCall {
  const RecordedAppCall(this.app, this.method, this.params);
  final String app;
  final String method;
  final Map<String, dynamic> params;
}

class FakeChatApiClient extends BridgeApiClient {
  FakeChatApiClient({
    required super.secureStore,
    required super.settingsStore,
    List<Map<String, dynamic>>? spaces,
    Map<String, List<Map<String, dynamic>>>? threadsBySpace,
    Map<String, List<Map<String, dynamic>>>? messagesByThread,
  }) : spaces =
           spaces ??
           <Map<String, dynamic>>[
             <String, dynamic>{
               'id': 'work',
               'name': '업무 Dori',
               'selected': true,
             },
             <String, dynamic>{
               'id': 'personal',
               'name': '개인 Dori',
               'selected': false,
             },
           ],
       threadsBySpace =
           threadsBySpace ?? <String, List<Map<String, dynamic>>>{},
       messagesByThread =
           messagesByThread ?? <String, List<Map<String, dynamic>>>{},
       super(
         connectivityStream: const Stream<List<ConnectivityResult>>.empty(),
       );

  static const String samplePngBase64 =
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2ZkAAAAASUVORK5CYII=';

  final List<Map<String, dynamic>> spaces;
  final Map<String, List<Map<String, dynamic>>> threadsBySpace;
  final Map<String, List<Map<String, dynamic>>> messagesByThread;

  final List<RecordedAppCall> calls = <RecordedAppCall>[];
  final List<BlobMetadata> uploadedBlobs = <BlobMetadata>[];
  final StreamController<BridgeEvent> eventBus =
      StreamController<BridgeEvent>.broadcast();

  Map<String, dynamic> pushConfig = const <String, dynamic>{};
  final List<(String provider, String token)> postedPushTokens =
      <(String, String)>[];
  final StreamController<void> connectionBus =
      StreamController<void>.broadcast();
  final List<String> downloadedShas = <String>[];
  final Map<String, String> _threadByIdempotencyKey = <String, String>{};

  Iterable<RecordedAppCall> get sends =>
      calls.where((c) => c.method == 'threads.send');

  Object? nextSendError;

  /// Holds or fails the next request for older messages.
  Completer<void>? olderPageGate;
  Directory? tempCacheDir;

  static Future<FakeChatApiClient> create({
    List<Map<String, dynamic>>? spaces,
    Map<String, List<Map<String, dynamic>>>? threadsBySpace,
    Map<String, List<Map<String, dynamic>>>? messagesByThread,
  }) async {
    SharedPreferences.setMockInitialValues(<String, Object>{});
    final prefs = await SharedPreferences.getInstance();
    return FakeChatApiClient(
      secureStore: InMemorySecureStore(),
      settingsStore: AppSettingsStore(prefs),
      spaces: spaces,
      threadsBySpace: threadsBySpace,
      messagesByThread: messagesByThread,
    );
  }

  @override
  BridgeConnectionPhase get phase => BridgeConnectionPhase.paired;

  @override
  PairingRecord? get pairing => const PairingRecord(
    deviceId: 'dev_test',
    pairingId: 'pair_test',
    hosts: <String>['100.104.202.112'],
    port: 7414,
    fingerprint:
        'c0ffee00112233445566778899aabbccddeeff00112233445566778899aabbcc',
    macName: 'MacBook Pro',
    retention: RetentionPolicy.idle30Days,
  );

  @override
  Stream<BridgeEvent> get events => eventBus.stream;

  @override
  Stream<void> get connectionRestored => connectionBus.stream;

  void emitEvent(BridgeEvent event) {
    eventBus.add(event);
  }

  @override
  Future<Map<String, dynamic>> fetchPushConfig() async => pushConfig;

  @override
  Future<void> registerPushToken({
    required String provider,
    required String token,
  }) async {
    postedPushTokens.add((provider, token));
  }

  @override
  Future<Map<String, dynamic>> callApp(
    String app,
    String method,
    Map<String, dynamic> params,
  ) async {
    calls.add(RecordedAppCall(app, method, Map<String, dynamic>.from(params)));
    return switch (method) {
      'spaces.list' => <String, dynamic>{'spaces': spaces},
      'threads.list' => _handleListThreads(params),
      'threads.get' => await _handleGetThread(params),
      'threads.markSeen' => <String, dynamic>{},
      'threads.send' => _handleSend(params),
      _ => <String, dynamic>{},
    };
  }

  Map<String, dynamic> _handleListThreads(Map<String, dynamic> params) {
    final space = params['space'] as String;
    final query = (params['query'] as String? ?? '').trim().toLowerCase();
    final raw = threadsBySpace[space] ?? const <Map<String, dynamic>>[];
    final filtered = query.isEmpty
        ? raw
        : raw
              .where(
                (t) => (t['displayTitle'] as String)
                    .toLowerCase()
                    .contains(query),
              )
              .toList();
    return <String, dynamic>{'threads': filtered};
  }

  Future<Map<String, dynamic>> _handleGetThread(
    Map<String, dynamic> params,
  ) async {
    final space = params['space'] as String;
    final threadId = params['thread'] as String;
    final list = threadsBySpace[space] ?? const <Map<String, dynamic>>[];
    final thread = list.firstWhere(
      (t) => t['id'] == threadId,
      orElse: () => <String, dynamic>{
        'id': threadId,
        'title': '대화 $threadId',
        'displayTitle': '대화 $threadId',
        'status': 'working',
        'createdAt': '2026-12-26T00:00:00Z',
        'updatedAt': '2026-12-26T00:00:00Z',
        'finishedAt': null,
        'lastSeenAt': null,
        'laneKey': null,
        'laneStatus': null,
        'unseenDone': false,
      },
    );
    final messages =
        messagesByThread[threadId] ?? const <Map<String, dynamic>>[];
    final before = params['before'] as String?;
    var end = messages.length;
    if (before != null) {
      final gate = olderPageGate;
      olderPageGate = null;
      await gate?.future;
      end = messages.indexWhere((m) => m['id'] == before);
    }
    final start = max(0, end - (params['limit'] as int? ?? 200));
    return <String, dynamic>{
      'thread': thread,
      'messages': messages.sublist(start, end),
      'hasMore': start > 0,
      'before': start > 0 ? messages[start]['id'] : null,
    };
  }

  Map<String, dynamic> _handleSend(Map<String, dynamic> params) {
    final err = nextSendError;
    if (err != null) {
      nextSendError = null;
      if (err is Exception) throw err;
      throw StateError('$err');
    }
    final msgId = params['idempotencyKey'] as String;
    final threadId =
        (params['thread'] as String?) ??
        _threadByIdempotencyKey.putIfAbsent(
          msgId,
          () => 'NEW_THREAD_${_threadByIdempotencyKey.length + 1}',
        );
    return <String, dynamic>{
      'threadId': threadId,
      'messageId': msgId,
      'status': 'working',
    };
  }

  @override
  Future<BlobMetadata> uploadBlob({
    required List<int> bytes,
    required String filename,
    required String mimeType,
  }) async {
    final blob = BlobMetadata(
      sha256: sha256.convert(bytes).toString(),
      size: bytes.length,
      name: filename,
      mime: mimeType,
    );
    uploadedBlobs.add(blob);
    return blob;
  }

  @override
  Future<Uint8List> downloadBlobBytes(String sha256) async {
    return base64Decode(samplePngBase64);
  }

  @override
  Future<File> downloadBlobToCache(BlobMetadata blob) async {
    downloadedShas.add(blob.sha256);
    return File('/tmp/name14_fake_cache_${blob.sha256}_${blob.name}');
  }

  @override
  void dispose() {
    unawaited(eventBus.close());
    unawaited(connectionBus.close());
    final dir = tempCacheDir;
    if (dir != null && dir.existsSync()) {
      dir.deleteSync(recursive: true);
    }
    super.dispose();
  }
}
