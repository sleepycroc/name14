// allow: SIZE_OK — end-to-end BridgeApiClient tests with local TLS and WebSocket fake daemon
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/events.dart';
import 'package:name14/core/identity.dart';
import 'package:name14/core/pairing_link.dart';
import 'package:name14/core/pairing_state.dart';
import 'package:name14/core/pending_revokes.dart';
import 'package:name14/core/settings_store.dart';
import 'package:name14/features/composer/pending_send.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../helpers/fake_timers.dart';
import '../helpers/faulty_storage.dart';
import '../helpers/test_tls_server.dart';

class _RejectMarkers extends AppSettingsStore {
  _RejectMarkers(super.prefs);

  @override
  Future<bool> markUnpaired(String deviceId) async => false;
}

class _FakeBridgeDaemon {
  _FakeBridgeDaemon._(this.cert, this.server);

  final SelfSignedCertBundle cert;
  final HttpServer server;

  String authOutcome = 'active';
  bool unreachable = false;
  int droppedRequests = 0;
  bool rejectPair = false;
  int sessionCalls = 0;
  int devicesCalls = 0;
  int deleteSelfCalls = 0;
  int deleteStatus = 204;
  bool failRefresh = false;
  Map<String, dynamic>? lastPairBody;
  Map<String, dynamic>? lastAppCallBody;
  bool dropSends = false;
  final List<Object?> sendParams = <Object?>[];
  Map<String, dynamic>? lastPushTokenBody;
  Map<String, dynamic>? lastDevPushTokenBody;
  final Map<String, List<int>> blobs = <String, List<int>>{};
  final List<WebSocket> activeSockets = <WebSocket>[];
  final List<int> seenEventSinceValues = <int>[];
  final _accepted = StreamController<WebSocket>.broadcast();

  /// The next events socket that connects. Ask before causing the connection.
  Future<WebSocket> get nextSocket =>
      _accepted.stream.first.timeout(const Duration(seconds: 5));

  int get port => server.port;

  static Future<_FakeBridgeDaemon> start() async {
    final cert = await SelfSignedCertBundle.generate();
    final server = await HttpServer.bindSecure(
      InternetAddress.loopbackIPv4,
      0,
      cert.securityContext,
    );
    final daemon = _FakeBridgeDaemon._(cert, server);
    server.listen(daemon._handleRequest);
    return daemon;
  }

  Future<void> close() async {
    for (final ws in List<WebSocket>.from(activeSockets)) {
      await ws.close();
    }
    activeSockets.clear();
    await _accepted.close();
    await server.close(force: true);
    await cert.dispose();
  }

  Future<void> _handleRequest(HttpRequest req) async {
    final path = req.uri.path;
    if (unreachable) {
      droppedRequests += 1;
      (await req.response.detachSocket(writeHeaders: false)).destroy();
      return;
    }

    if (req.method == 'POST' && path == '/v1/pair') {
      final raw = await utf8.decoder.bind(req).join();
      lastPairBody = jsonDecode(raw) as Map<String, dynamic>;
      if (rejectPair) {
        _writeJson(req, 401, {'error': 'unauthorized'});
        return;
      }
      _writeJson(req, 200, <String, dynamic>{
        'deviceId': 'dev_test_01',
        'macName': '테스트 MacBook',
        'pairing': 'pair_test_01',
      });
      return;
    }

    if (req.method == 'POST' && path == '/v1/session') {
      sessionCalls += 1;
      if (authOutcome != 'active') {
        _writeJson(req, 401, <String, dynamic>{'error': authOutcome});
        return;
      }
      _writeJson(req, 200, <String, dynamic>{
        'token': 'tok_$sessionCalls',
        'expiresAt': '2030-01-01T00:00:00Z',
      });
      return;
    }

    if (authOutcome == 'revoked' || authOutcome == 'expired') {
      _writeJson(req, 401, <String, dynamic>{'error': authOutcome});
      return;
    }

    final authHeader = req.headers.value(HttpHeaders.authorizationHeader) ?? '';
    if (!authHeader.startsWith('Bearer tok_')) {
      _writeJson(req, 401, <String, dynamic>{'error': 'unauthorized'});
      return;
    }

    if (path == '/v1/events' && WebSocketTransformer.isUpgradeRequest(req)) {
      final since = int.tryParse(req.uri.queryParameters['since'] ?? '0') ?? 0;
      seenEventSinceValues.add(since);
      final ws = await WebSocketTransformer.upgrade(req);
      activeSockets.add(ws);
      _accepted.add(ws);
      ws.done.whenComplete(() => activeSockets.remove(ws));
      return;
    }

    if (req.method == 'GET' && path == '/v1/devices') {
      devicesCalls += 1;
      if (failRefresh) {
        _writeJson(req, 502, {'error': 'app_error'});
        return;
      }
      _writeJson(req, 200, <Map<String, dynamic>>[
        <String, dynamic>{
          'id': 'dev_test_01',
          'name': '내 iPhone',
          'platform': 'ios',
          'createdAt': '2026-12-25T09:00:00Z',
          'lastSeenAt': '2026-12-25T09:05:00Z',
          'retention': <String, dynamic>{'kind': 'idle', 'days': 30},
          'current': true,
        },
      ]);
      return;
    }

    if (req.method == 'DELETE' && path == '/v1/devices/self') {
      deleteSelfCalls += 1;
      req.response.statusCode = deleteStatus;
      await req.response.close();
      return;
    }

    if (req.method == 'POST' && path == '/v1/push-token') {
      final raw = await utf8.decoder.bind(req).join();
      lastPushTokenBody = jsonDecode(raw) as Map<String, dynamic>;
      req.response.statusCode = 204;
      await req.response.close();
      return;
    }

    if (req.method == 'POST' && path == '/v1/dev/push-token') {
      final raw = await utf8.decoder.bind(req).join();
      lastDevPushTokenBody = jsonDecode(raw) as Map<String, dynamic>;
      req.response.statusCode = 204;
      await req.response.close();
      return;
    }

    if (req.method == 'GET' && path == '/v1/push-config') {
      _writeJson(req, 200, const <String, dynamic>{});
      return;
    }

    if (req.method == 'POST' && path == '/v1/apps/dori-dock/call') {
      final raw = await utf8.decoder.bind(req).join();
      lastAppCallBody = jsonDecode(raw) as Map<String, dynamic>;
      if (lastAppCallBody!['method'] == 'threads.send') {
        sendParams.add(lastAppCallBody!['params']);
        if (dropSends) {
          (await req.response.detachSocket(writeHeaders: false)).destroy();
          return;
        }
        _writeJson(req, 200, <String, dynamic>{
          'threadId': 'th_1',
          'messageId': 'm_1',
          'status': 'working',
        });
        return;
      }
      _writeJson(req, 200, <String, dynamic>{
        'spaces': <Map<String, dynamic>>[
          <String, dynamic>{'id': 'work', 'name': 'Work', 'selected': true},
        ],
      });
      return;
    }

    if (req.method == 'PUT' && path == '/v1/blobs') {
      final bytes = await req.fold<List<int>>(
        <int>[],
        (acc, chunk) => acc..addAll(chunk),
      );
      const sha =
          '60303ae22b998861bce3b28f33eec1be758a213c86c93c076dbe9f558c11c752';
      blobs[sha] = bytes;
      final name = Uri.decodeComponent(
        req.headers.value('X-Name14-Filename') ?? 'file.bin',
      );
      final mime =
          req.headers.contentType?.mimeType ?? 'application/octet-stream';
      _writeJson(req, 200, <String, dynamic>{
        'sha256': sha,
        'size': bytes.length,
        'name': name,
        'mime': mime,
      });
      return;
    }

    if (req.method == 'GET' && path.startsWith('/v1/blobs/')) {
      final sha = path.substring('/v1/blobs/'.length);
      final data = blobs[sha];
      if (data == null) {
        _writeJson(req, 404, <String, dynamic>{'error': 'not_found'});
        return;
      }
      req.response
        ..statusCode = 200
        ..add(data);
      await req.response.close();
      return;
    }

    _writeJson(req, 404, <String, dynamic>{'error': 'not_found'});
  }

  static void _writeJson(HttpRequest req, int status, Object body) {
    req.response
      ..statusCode = status
      ..headers.contentType = ContentType.json
      ..write(jsonEncode(body));
    unawaited(req.response.close());
  }
}

void main() {
  const validCode = 'MFRGGZDFMZTWQ2LKNNWG23TPOBYXE43U';
  const onlyRevocationMarker = {'name14.unpaired': 'dev_test_01'};

  late _FakeBridgeDaemon daemon;
  late Directory cacheTempDir;

  setUp(() async {
    SharedPreferences.setMockInitialValues(<String, Object>{});
    daemon = await _FakeBridgeDaemon.start();
    cacheTempDir = await Directory.systemTemp.createTemp('name14_cache_test_');
  });

  tearDown(() async {
    await daemon.close();
    if (await cacheTempDir.exists()) {
      await cacheTempDir.delete(recursive: true);
    }
  });

  Future<BridgeApiClient> createClient({
    required KeyValueSecureStore secureStore,
    bool rejectMarkers = false,
    List<Duration>? backoff,
    Stream<List<ConnectivityResult>> connectivity = const Stream.empty(),
    FakeTimers? timers,
  }) async {
    final prefs = await SharedPreferences.getInstance();
    return BridgeApiClient(
      secureStore: secureStore,
      settingsStore: rejectMarkers
          ? _RejectMarkers(prefs)
          : AppSettingsStore(prefs),
      cacheCleaner: DirectoryCacheCleaner(cacheTempDir),
      connectivityStream: connectivity,
      startTimer: timers?.start,
      eventsBackoffSchedule:
          backoff ?? const <Duration>[Duration(milliseconds: 40)],
    );
  }

  Future<BridgeApiClient> register(
    KeyValueSecureStore store, {
    bool rejectMarkers = false,
    _FakeBridgeDaemon? mac,
    Stream<List<ConnectivityResult>> connectivity = const Stream.empty(),
    FakeTimers? timers,
  }) async {
    final target = mac ?? daemon;
    final client = await createClient(
      secureStore: store,
      rejectMarkers: rejectMarkers,
      connectivity: connectivity,
      timers: timers,
    );
    addTearDown(client.dispose);
    await client.pair(
      PairSubmission(
        link: PairingLink.parse(
          'name14://pair?v=1&h=127.0.0.1&p=${target.port}'
          '&fp=${target.cert.fingerprintHex}&c=$validCode&n=Mac',
        ),
        deviceName: 'Phone',
        platform: 'ios',
        retention: RetentionPolicy.forever,
      ),
      connectEvents: false,
    );
    return client;
  }

  test(
    'only debug iOS simulator missing-entitlement errors permit fallback',
    () {
      const flags = [false, true];
      final accepted = <(bool, bool, bool, Object)>[];
      for (final debug in flags) {
        for (final ios in flags) {
          for (final simulator in flags) {
            for (final status in <Object>[-34018, -25308, '-34018', -340180]) {
              final error = PlatformException(
                code: 'Unexpected security result code',
                details: status,
              );
              if (allowsSimulatorFallback((
                debug: debug,
                ios: ios,
                simulator: simulator,
              ), error)) {
                accepted.add((debug, ios, simulator, status));
              }
            }
          }
        }
      }
      expect(accepted, [(true, true, true, -34018)]);
    },
  );

  test(
    'host cannot enable simulator fallback via environment markers',
    () async {
      final storage = FaultyStorage()
        ..inaccessible = 'probe'
        ..status = -34018;
      await expectLater(
        FlutterKeyValueSecureStore(storage).read('probe'),
        throwsA(isA<PlatformException>()),
      );
    },
  );

  for (final key in [IdentityStore.seedStorageKey, PairingStore.storageKey]) {
    test('read error on $key preserves registration until retry', () async {
      final storage = FaultyStorage();
      final store = FlutterKeyValueSecureStore(storage);
      await register(store);
      final original = Map.of(storage.values);
      storage.inaccessible = key;
      final client = await createClient(secureStore: store);
      addTearDown(client.dispose);
      await client.initialize(connectEvents: false);
      expect(storage.values, original);
      expect(client.phase, BridgeConnectionPhase.storageError);
      storage.inaccessible = null;
      await client.initialize(connectEvents: false);
      expect(client.phase, BridgeConnectionPhase.paired);
      expect(storage.values, original);
    });
  }

  Future<BridgeApiClient> restart(KeyValueSecureStore store) async {
    await (await SharedPreferences.getInstance()).reload();
    final client = await createClient(secureStore: store);
    addTearDown(client.dispose);
    await client.initialize(connectEvents: false);
    return client;
  }

  test(
    'revocation blocks a restored secure snapshot until new pairing succeeds',
    () async {
      final store = InMemorySecureStore();
      final client = await register(store);
      final snapshot = store.snapshot;
      daemon.authOutcome = 'revoked';
      await expectLater(
        client.listDevices(),
        throwsA(isA<BridgeApiException>()),
      );
      expect(client.cleanupPending, isFalse);
      expect(store.snapshot, isNot(contains(IdentityStore.seedStorageKey)));
      final replay = InMemorySecureStore(snapshot);
      final restored = await restart(replay);
      expect(restored.phase, BridgeConnectionPhase.unpaired);
      expect(replay.snapshot, isNot(contains(PairingStore.storageKey)));
      expect(restored.cleanupPending, isFalse);

      daemon.authOutcome = 'active';
      daemon.rejectPair = true;
      await expectLater(register(replay), throwsA(isA<BridgeApiException>()));
      final secondReplay = InMemorySecureStore(snapshot);
      expect(
        (await restart(secondReplay)).phase,
        BridgeConnectionPhase.unpaired,
      );
      daemon.rejectPair = false;
      await register(secondReplay);
      expect(
        secondReplay.snapshot[IdentityStore.seedStorageKey],
        isNot(snapshot[IdentityStore.seedStorageKey]),
      );
      expect((await restart(secondReplay)).phase, BridgeConnectionPhase.paired);
    },
  );

  for (final failedDeletes in [false, true]) {
    test(
      'rejected preference markers still erase and block restore (failed deletes: $failedDeletes)',
      () async {
        final storage = FaultyStorage()..ignoreDeletes = failedDeletes;
        final store = FlutterKeyValueSecureStore(storage);
        final client = await register(store, rejectMarkers: true);
        daemon.authOutcome = 'expired';
        await expectLater(
          client.listDevices(),
          throwsA(isA<BridgeApiException>()),
        );
        expect(client.phase, BridgeConnectionPhase.unpaired);
        expect(
          storage.deletes,
          containsAll([IdentityStore.seedStorageKey, PairingStore.storageKey]),
        );
        if (!failedDeletes) {
          expect(storage.values, isNot(contains(IdentityStore.seedStorageKey)));
          expect(storage.values, isNot(contains(PairingStore.storageKey)));
        }
        storage.ignoreDeletes = false;
        final fresh = await restart(store);
        expect(fresh.phase, BridgeConnectionPhase.unpaired);
        expect(storage.values, isNot(contains(IdentityStore.seedStorageKey)));
        expect(storage.values, isNot(contains(PairingStore.storageKey)));
      },
    );
  }

  test(
    'both marker backends failing cannot prevent credential deletion',
    () async {
      final storage = FaultyStorage();
      final store = FlutterKeyValueSecureStore(storage);
      final client = await register(store, rejectMarkers: true);
      storage.throwOnWrite = true;
      daemon.authOutcome = 'revoked';
      await expectLater(
        client.listDevices(),
        throwsA(isA<BridgeApiException>()),
      );
      expect(client.phase, BridgeConnectionPhase.unpaired);
      expect(storage.values, isEmpty);
      expect((await restart(store)).phase, BridgeConnectionPhase.unpaired);
    },
  );

  for (final throws in [true, false]) {
    test(
      'revocation survives restart when deletes ${throws ? "throw" : "silently fail"}',
      () async {
        final storage = FaultyStorage()
          ..throwOnDelete = throws
          ..ignoreDeletes = true;
        final store = FlutterKeyValueSecureStore(storage);
        final client = await register(store);
        daemon.authOutcome = 'revoked';
        await expectLater(
          client.listDevices(),
          throwsA(isA<BridgeApiException>()),
        );
        await (await SharedPreferences.getInstance()).reload();
        final restarted = await createClient(secureStore: store);
        addTearDown(restarted.dispose);
        await restarted.initialize(connectEvents: false);
        expect(restarted.phase, BridgeConnectionPhase.unpaired);
        expect(restarted.unpairedNotice, isNotNull);
        expect(
          storage.deletes
              .where((k) => k == IdentityStore.seedStorageKey)
              .length,
          greaterThan(2),
        );
        storage.throwOnDelete = storage.ignoreDeletes = false;
        await restarted.initialize(connectEvents: false);
        expect(storage.values, onlyRevocationMarker);
        expect(restarted.phase, BridgeConnectionPhase.unpaired);
      },
    );
  }

  for (final outcome in [
    'unauthorized',
    'DELETE 401',
    'offline',
    'unexpected 200',
  ]) {
    test('self disconnect retains registration on $outcome', () async {
      final store = InMemorySecureStore();
      final client = await register(store);
      final original = store.snapshot;
      switch (outcome) {
        case 'offline':
          await daemon.server.close(force: true);
        case 'unauthorized':
          daemon.authOutcome = outcome;
        case 'DELETE 401':
          daemon.deleteStatus = 401;
        case 'unexpected 200':
          daemon.deleteStatus = 200;
      }
      await expectLater(
        client.revokeDevice('dev_test_01', isCurrent: true),
        throwsA(
          isA<BridgeNetworkException>().having(
            (e) => e.koreanMessage,
            'retry message',
            'Mac에 연결할 수 없어 연결을 끊지 못했어요. 다시 시도해 주세요.',
          ),
        ),
      );
      expect(client.phase, BridgeConnectionPhase.paired);
      expect(store.snapshot, original);
      if (outcome == 'DELETE 401') {
        expect(daemon.deleteSelfCalls, 2);
        daemon.deleteStatus = 204;
        await client.revokeDevice('dev_test_01', isCurrent: true);
        expect(store.snapshot, onlyRevocationMarker);
      }
    });
  }

  for (final outcome in ['active', 'revoked', 'expired']) {
    test(
      'self disconnect clears registration after $outcome response',
      () async {
        final store = InMemorySecureStore();
        final client = await register(store);
        daemon.authOutcome = outcome;
        await client.revokeDevice('dev_test_01', isCurrent: true);
        expect(daemon.sessionCalls, 1);
        expect(daemon.deleteSelfCalls, outcome == 'active' ? 1 : 0);
        expect(client.phase, BridgeConnectionPhase.unpaired);
        expect(store.snapshot, onlyRevocationMarker);
      },
    );
  }

  /// Waits for the revoke attempts that the last trigger started.
  Future<void> settled(BridgeApiClient client) =>
      client.revokesSettled.timeout(const Duration(seconds: 5));

  group('a registration erased while its Mac was unreachable', () {
    late StreamController<List<ConnectivityResult>> connectivity;
    late InMemorySecureStore store;
    late BridgeApiClient client;
    late FakeTimers timers;

    setUp(() async {
      timers = FakeTimers();
      connectivity = StreamController.broadcast(sync: true);
      addTearDown(connectivity.close);
      store = InMemorySecureStore();
      client = await register(
        store,
        connectivity: connectivity.stream,
        timers: timers,
      );
      daemon.unreachable = true;
      await client.eraseLocally();
      await settled(client);
      expect(daemon.droppedRequests, 1);
    });

    bool isQueued() => store.snapshot.containsKey(PendingRevokeStore.storageKey);

    test('keeps only what the revocation needs', () {
      expect(client.phase, BridgeConnectionPhase.unpaired);
      expect(client.unpairedNotice, isNull);
      expect(store.snapshot.keys, {
        AppSettingsStore.unpairedKey,
        PendingRevokeStore.storageKey,
      });
    });

    test('is revoked once its Mac answers again, with no other event', () async {
      var tries = daemon.droppedRequests;
      for (final delay in const [
        Duration(seconds: 30),
        Duration(minutes: 1),
        Duration(minutes: 2),
        Duration(minutes: 5),
        Duration(minutes: 5),
      ]) {
        expect(timers.remaining, [delay]);
        timers.elapse(delay);
        await settled(client);
        expect(daemon.droppedRequests, tries += 1);
      }

      daemon.unreachable = false;
      timers.elapse(const Duration(minutes: 5) - const Duration(seconds: 1));
      expect(timers.remaining, [const Duration(seconds: 1)]);
      timers.elapse(const Duration(seconds: 1));
      await settled(client);
      expect(isQueued(), isFalse);
      expect(daemon.deleteSelfCalls, 1);
      expect(store.snapshot, onlyRevocationMarker);
      expect(timers.remaining, isEmpty);
      expect(connectivity.hasListener, isFalse);
    });

    test('is revoked by the timer while another Mac is paired', () async {
      final other = await _FakeBridgeDaemon.start();
      addTearDown(other.close);
      final pairedTimers = FakeTimers();
      final paired = await register(store, mac: other, timers: pairedTimers);
      await settled(paired);
      expect(isQueued(), isTrue);
      expect(pairedTimers.remaining, [const Duration(seconds: 30)]);

      daemon.unreachable = false;
      pairedTimers.elapse(const Duration(seconds: 30));
      await settled(paired);
      expect(isQueued(), isFalse);
      expect((daemon.deleteSelfCalls, other.deleteSelfCalls), (1, 0));
      expect(paired.phase, BridgeConnectionPhase.paired);
      await paired.listDevices();
    });

    test('is not retried in the background, and starts over on resume', () async {
      timers.elapse(const Duration(seconds: 30));
      await settled(client);
      expect(timers.remaining, [const Duration(minutes: 1)]);
      client.onAppPaused();
      expect(timers.remaining, isEmpty);
      connectivity.add([ConnectivityResult.wifi]);
      await settled(client);
      expect(daemon.droppedRequests, 3);
      expect(timers.remaining, isEmpty);

      client.onAppResumed();
      await settled(client);
      expect(daemon.droppedRequests, 4);
      expect(timers.remaining, [const Duration(seconds: 30)]);
    });

    test('is revoked when the network returns, after failed tries', () async {
      connectivity.add([ConnectivityResult.wifi]);
      await settled(client);
      expect(daemon.droppedRequests, 2);
      expect(isQueued(), isTrue);

      daemon.unreachable = false;
      connectivity.add([ConnectivityResult.wifi]);
      await settled(client);
      expect(isQueued(), isFalse);
      expect(daemon.deleteSelfCalls, 1);
      expect(store.snapshot, onlyRevocationMarker);
    });

    test('is revoked when the app resumes', () async {
      daemon.unreachable = false;
      client.onAppResumed();
      await settled(client);
      expect(isQueued(), isFalse);
      expect(daemon.deleteSelfCalls, 1);
    });

    test('is revoked at the next app start', () async {
      daemon.unreachable = false;
      final restarted = await createClient(secureStore: store);
      addTearDown(restarted.dispose);
      await restarted.initialize(connectEvents: false);
      await settled(restarted);
      expect(isQueued(), isFalse);
      expect(daemon.deleteSelfCalls, 1);
    });

    for (final outcome in ['revoked', 'expired']) {
      test('is forgotten when the Mac answers $outcome', () async {
        daemon
          ..unreachable = false
          ..authOutcome = outcome;
        client.onAppResumed();
        await settled(client);
        expect(isQueued(), isFalse);
        expect(daemon.deleteSelfCalls, 0);
      });
    }

    test('stays queued while the Mac does not confirm it', () async {
      daemon
        ..unreachable = false
        ..deleteStatus = 502;
      client.onAppResumed();
      await settled(client);
      expect(daemon.deleteSelfCalls, 1);
      expect(isQueued(), isTrue);
      daemon.authOutcome = 'unauthorized';
      client.onAppResumed();
      await settled(client);
      expect(daemon.sessionCalls, 2);
      expect(isQueued(), isTrue);

      daemon
        ..authOutcome = 'active'
        ..deleteStatus = 204;
      client.onAppResumed();
      await settled(client);
      expect(isQueued(), isFalse);
    });

    test('is revoked after pairing with another Mac, which stays paired', () async {
      final other = await _FakeBridgeDaemon.start();
      addTearDown(other.close);
      final paired = await register(store, mac: other);
      expect(
        other.lastPairBody?['pushKey'],
        isNot(daemon.lastPairBody?['pushKey']),
      );
      await settled(paired);
      expect(daemon.droppedRequests, greaterThan(1));
      expect(isQueued(), isTrue);

      daemon.unreachable = false;
      paired.onAppResumed();
      await settled(paired);
      expect(isQueued(), isFalse);
      expect(daemon.deleteSelfCalls, 1);
      expect(other.deleteSelfCalls, 0);
      expect(paired.phase, BridgeConnectionPhase.paired);
      await paired.listDevices();
    });
  });

  test('a local erase that cannot be queued still erases and says so', () async {
    final storage = FaultyStorage();
    final client = await register(FlutterKeyValueSecureStore(storage));
    storage.inaccessible = PendingRevokeStore.storageKey;
    await client.eraseLocally();
    expect(client.phase, BridgeConnectionPhase.unpaired);
    expect(storage.values, onlyRevocationMarker);
    expect(client.unpairedNotice, contains('직접 지워'));
  });

  const frame =
      '{"type":"resync","seq":20,"app":null,"space":null,"payload":{}}';
  test('failed resync retries without advancing the cursor', () async {
    final store = InMemorySecureStore();
    await register(store);
    final client = await createClient(secureStore: store);
    addTearDown(client.dispose);
    final connected = daemon.nextSocket;
    await client.initialize();
    final socket = await connected;
    daemon.failRefresh = true;
    final reconnected = daemon.nextSocket;
    socket.add(frame);
    socket.add(
      '{"type":"thread.changed","seq":21,"app":"chat","space":"work","payload":{}}',
    );
    await reconnected;
    expect(daemon.seenEventSinceValues, [0, 0]);
    expect(client.settingsStore.loadLastEventSeq('dev_test_01'), 0);
  });

  test('resync resumes at 20 across reconnect and restart', () async {
    final store = InMemorySecureStore();
    await register(store);
    final client = await createClient(secureStore: store);
    final connected = daemon.nextSocket;
    await client.initialize();
    final socket = await connected;
    final applied = client.events.first;
    final refreshed = client.deviceUpdates.first;
    socket.add(frame);
    expect((await applied.timeout(const Duration(seconds: 5))).seq, 20);
    expect(
      (await refreshed.timeout(const Duration(seconds: 5))).single.current,
      isTrue,
    );
    final reconnected = daemon.nextSocket;
    await socket.close(1001);
    await reconnected;
    final resumed = daemon.seenEventSinceValues.last;
    client.dispose();
    expect(resumed, 20);
    await (await SharedPreferences.getInstance()).reload();
    final restarted = await createClient(secureStore: store);
    addTearDown(restarted.dispose);
    final connectedAgain = daemon.nextSocket;
    await restarted.initialize();
    await connectedAgain;
    expect(daemon.seenEventSinceValues, [0, 20, 20]);
  });

  test('fails over across hosts, renews sessions, calls apps, and uploads/downloads blobs', () async {
    final secureStore = InMemorySecureStore();
    final client = await createClient(secureStore: secureStore);
    addTearDown(client.dispose);

    await client.initialize(connectEvents: false);
    expect(client.phase, BridgeConnectionPhase.unpaired);

    // First host refuses connections (port closed on 127.0.0.2 or unreachable port check:
    // use an invalid IPv6 loopback vs IPv4 loopback where daemon only bound IPv4).
    final link = PairingLink.parse(
      'name14://pair?v=1&h=::1,127.0.0.1&p=${daemon.port}'
      '&fp=${daemon.cert.fingerprintHex}&c=$validCode&n=Mac',
    );

    final record = await client.pair(
      PairSubmission(
        link: link,
        deviceName: '내 iPhone',
        platform: 'ios',
        retention: RetentionPolicy.idle30Days,
      ),
      connectEvents: false,
    );

    expect(client.phase, BridgeConnectionPhase.paired);
    expect(record.deviceId, 'dev_test_01');
    expect(record.pairingId, 'pair_test_01');
    expect(base64Decode(record.pushKey!), hasLength(32));
    expect(daemon.lastPairBody?['pushKey'], record.pushKey);
    expect(record.macName, '테스트 MacBook');
    expect(daemon.lastPairBody?['retention'], <String, dynamic>{
      'kind': 'idle',
      'days': 30,
    });

    final callRes = await client.callApp(
      'dori-dock',
      'spaces.list',
      const <String, dynamic>{},
    );
    expect(daemon.sessionCalls, 1);
    expect(daemon.lastAppCallBody, <String, dynamic>{
      'method': 'spaces.list',
      'params': const <String, dynamic>{},
    });
    expect((callRes['spaces'] as List).single['id'], 'work');

    final uploaded = await client.uploadBlob(
      bytes: <int>[1, 2, 3, 4, 5],
      filename: '메모.txt',
      mimeType: 'text/plain',
    );
    expect(uploaded.name, '메모.txt');
    expect(uploaded.size, 5);

    final cachedFile = await client.downloadBlobToCache(uploaded);
    expect(await cachedFile.exists(), isTrue);
    expect(await cachedFile.readAsBytes(), <int>[1, 2, 3, 4, 5]);
    // The platform viewer shows the name of the file it opens as its title.
    expect(cachedFile.uri.pathSegments.last, '메모.txt');

    await client.registerPushToken(provider: 'apns', token: 'apns_tok');
    expect(daemon.lastPushTokenBody, <String, dynamic>{
      'provider': 'apns',
      'token': 'apns_tok',
    });

    await client.registerDevPushToken(provider: 'fcm', token: 'dev_fcm_tok');
    expect(daemon.lastDevPushTokenBody, <String, dynamic>{
      'provider': 'fcm',
      'token': 'dev_fcm_tok',
    });

    final pushConfig = await client.fetchPushConfig();
    expect(pushConfig, isEmpty);
  });

  test('restores pairing silently at startup without re-pairing', () async {
    final secureStore = InMemorySecureStore();
    final client1 = await createClient(secureStore: secureStore);

    final link = PairingLink.parse(
      'name14://pair?v=1&h=127.0.0.1&p=${daemon.port}'
      '&fp=${daemon.cert.fingerprintHex}&c=$validCode&n=Mac',
    );
    await client1.pair(
      PairSubmission(
        link: link,
        deviceName: '내 iPhone',
        platform: 'ios',
        retention: RetentionPolicy.idle30Days,
      ),
      connectEvents: false,
    );
    client1.dispose();

    // Simulate app restart with the same secure store.
    final client2 = await createClient(secureStore: secureStore);
    addTearDown(client2.dispose);
    await client2.initialize(connectEvents: false);

    expect(client2.phase, BridgeConnectionPhase.paired);
    expect(client2.pairing?.deviceId, 'dev_test_01');
    expect(client2.pairing?.pairingId, 'pair_test_01');
    expect(client2.pairing?.pushKey, daemon.lastPairBody?['pushKey']);
    final devices = await client2.listDevices();
    expect(devices.single.current, isTrue);
  });

  for (final errorCode in <String>['revoked', 'expired']) {
    test(
      '401 $errorCode transitions to Unpaired and wipes secure keys and cached files',
      () async {
        final secureStore = InMemorySecureStore();
        final client = await createClient(secureStore: secureStore);
        addTearDown(client.dispose);

        final link = PairingLink.parse(
          'name14://pair?v=1&h=127.0.0.1&p=${daemon.port}'
          '&fp=${daemon.cert.fingerprintHex}&c=$validCode&n=Mac',
        );
        await client.pair(
          PairSubmission(
            link: link,
            deviceName: '내 iPhone',
            platform: 'ios',
            retention: RetentionPolicy.idle30Days,
          ),
          connectEvents: false,
        );

        final blob = await client.uploadBlob(
          bytes: <int>[9, 8, 7],
          filename: 'secret.bin',
          mimeType: 'application/octet-stream',
        );
        final cached = await client.downloadBlobToCache(blob);
        expect(await cached.exists(), isTrue);
        expect(secureStore.snapshot, isNotEmpty);

        daemon.authOutcome = errorCode;

        await expectLater(
          client.listDevices,
          throwsA(
            isA<BridgeApiException>().having((e) => e.code, 'code', errorCode),
          ),
        );

        expect(client.phase, BridgeConnectionPhase.unpaired);
        expect(client.pairing, isNull);
        expect(secureStore.snapshot, onlyRevocationMarker);
        expect(await cached.exists(), isFalse);
      },
    );
  }

  group('a send that failed while the events socket stayed up', () {
    late StreamController<List<ConnectivityResult>> connectivity;
    late BridgeApiClient client;
    late StreamIterator<BridgeEvent> events;
    late PendingSend pending;
    var seq = 0;

    Future<void> deliverEvent() async {
      seq += 1;
      daemon.activeSockets.single.add(
        jsonEncode(<String, dynamic>{
          'seq': seq,
          'type': 'thread.changed',
          'app': 'dori-dock',
          'space': 'work',
          'payload': const <String, dynamic>{},
        }),
      );
      await events.moveNext().timeout(const Duration(seconds: 5));
    }

    setUp(() async {
      seq = 0;
      connectivity = StreamController<List<ConnectivityResult>>.broadcast();
      addTearDown(connectivity.close);
      client = await createClient(
        secureStore: InMemorySecureStore(),
        connectivity: connectivity.stream,
      );
      addTearDown(client.dispose);
      events = StreamIterator<BridgeEvent>(client.events);
      addTearDown(events.cancel);
      final connected = client.connectionRestored.first;
      await client.pair(
        PairSubmission(
          link: PairingLink.parse(
            'name14://pair?v=1&h=127.0.0.1&p=${daemon.port}'
            '&fp=${daemon.cert.fingerprintHex}&c=$validCode&n=Mac',
          ),
          deviceName: 'Phone',
          platform: 'ios',
          retention: RetentionPolicy.forever,
        ),
      );
      await connected.timeout(const Duration(seconds: 5));

      connectivity.add(<ConnectivityResult>[ConnectivityResult.none]);
      daemon.dropSends = true;
      pending = PendingSend.toThread(
        apiClient: client,
        space: 'work',
        thread: 'th_1',
        text: '끊겨도 한 번만',
        source: 'text',
        idempotencyKey: 'key-1',
      );
      addTearDown(pending.cancel);
      final waiting = Completer<void>();
      pending.addListener(() {
        if (pending.waiting && !waiting.isCompleted) waiting.complete();
      });
      await waiting.future.timeout(const Duration(seconds: 5));
      daemon.dropSends = false;
      expect(daemon.sendParams, hasLength(1));
    });

    final recoveries = <String, Future<void> Function()>{
      'the phone comes online and a live event arrives': () async {
        connectivity.add(<ConnectivityResult>[ConnectivityResult.wifi]);
        await deliverEvent();
      },
      'only the phone comes online': () async =>
          connectivity.add(<ConnectivityResult>[ConnectivityResult.wifi]),
      'only a live event arrives': deliverEvent,
      'only another request is answered': () async => client.listDevices(),
    };
    for (final MapEntry(key: name, value: recover) in recoveries.entries) {
      test('is resent exactly once with the same key when $name', () async {
        await recover();
        await pending.result.timeout(const Duration(seconds: 5));

        // Later signs of the same recovery send nothing more.
        connectivity.add(<ConnectivityResult>[ConnectivityResult.wifi]);
        await deliverEvent();
        await client.listDevices();

        expect(daemon.sendParams, hasLength(2));
        expect(daemon.sendParams.last, daemon.sendParams.first);
        expect((daemon.sendParams.last! as Map)['idempotencyKey'], 'key-1');
        expect(daemon.seenEventSinceValues, hasLength(1));
      });
    }
  });

  test('events WebSocket persists since, reconnects with updated seq, and treats close 4401 as Unpaired', () async {
    final secureStore = InMemorySecureStore();
    final client = await createClient(secureStore: secureStore);
    addTearDown(client.dispose);

    final link = PairingLink.parse(
      'name14://pair?v=1&h=127.0.0.1&p=${daemon.port}'
      '&fp=${daemon.cert.fingerprintHex}&c=$validCode&n=Mac',
    );

    final firstSocket = daemon.nextSocket;
    final firstConnection = client.connectionRestored.first;

    await client.pair(
      PairSubmission(
        link: link,
        deviceName: '내 iPhone',
        platform: 'ios',
        retention: RetentionPolicy.idle30Days,
      ),
      connectEvents: true,
    );
    await firstConnection.timeout(const Duration(seconds: 5));

    final socket = await firstSocket;
    expect(daemon.seenEventSinceValues, [0]);

    final received = client.events.firstWhere((e) => e.seq == 12);
    socket.add(
      jsonEncode(<String, dynamic>{
        'seq': 12,
        'type': 'devices.changed',
        'app': null,
        'space': null,
        'payload': const <String, dynamic>{},
      }),
    );

    await received.timeout(const Duration(seconds: 5));
    expect(client.settingsStore.loadLastEventSeq('dev_test_01'), 12);

    // Normal close triggers reconnect with since=12 and announces it.
    final reconnection = client.connectionRestored.first;
    final secondSocket = daemon.nextSocket;
    await socket.close(1001, 'restart');
    final reconnected = await secondSocket;
    expect(daemon.seenEventSinceValues, [0, 12]);
    await reconnection.timeout(const Duration(seconds: 5));

    // Close code 4401 transitions client to Unpaired and wipes keys.
    final unpaired = Completer<void>();
    client.addListener(unpaired.complete);
    await reconnected.close(EventsConnection.revokedCloseCode, 'revoked');
    await unpaired.future.timeout(const Duration(seconds: 5));

    expect(client.phase, BridgeConnectionPhase.unpaired);
    expect(secureStore.snapshot, onlyRevocationMarker);
  });
}
