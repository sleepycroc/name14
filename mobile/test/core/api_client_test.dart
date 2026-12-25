// allow: SIZE_OK — end-to-end BridgeApiClient tests with local TLS and WebSocket fake daemon
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/events.dart';
import 'package:name14/core/identity.dart';
import 'package:name14/core/pairing_link.dart';
import 'package:name14/core/pairing_state.dart';
import 'package:name14/core/settings_store.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../helpers/test_tls_server.dart';

class _FakeBridgeDaemon {
  _FakeBridgeDaemon._(this.cert, this.server);

  final SelfSignedCertBundle cert;
  final HttpServer server;

  String authOutcome = 'active';
  int sessionCalls = 0;
  int devicesCalls = 0;
  int deleteSelfCalls = 0;
  Map<String, dynamic>? lastPairBody;
  Map<String, dynamic>? lastAppCallBody;
  Map<String, dynamic>? lastPushTokenBody;
  Map<String, dynamic>? lastDevPushTokenBody;
  final Map<String, List<int>> blobs = <String, List<int>>{};
  final List<WebSocket> activeSockets = <WebSocket>[];
  final List<int> seenEventSinceValues = <int>[];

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
    await server.close(force: true);
    await cert.dispose();
  }

  Future<void> _handleRequest(HttpRequest req) async {
    final path = req.uri.path;

    if (req.method == 'POST' && path == '/v1/pair') {
      final raw = await utf8.decoder.bind(req).join();
      lastPairBody = jsonDecode(raw) as Map<String, dynamic>;
      _writeJson(req, 200, <String, dynamic>{
        'deviceId': 'dev_test_01',
        'macName': '테스트 MacBook',
      });
      return;
    }

    if (req.method == 'POST' && path == '/v1/session') {
      sessionCalls += 1;
      if (authOutcome == 'revoked' || authOutcome == 'expired') {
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
      ws.done.whenComplete(() => activeSockets.remove(ws));
      return;
    }

    if (req.method == 'GET' && path == '/v1/devices') {
      devicesCalls += 1;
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
      req.response.statusCode = 204;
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
    required InMemorySecureStore secureStore,
    List<Duration>? backoff,
  }) async {
    final prefs = await SharedPreferences.getInstance();
    return BridgeApiClient(
      secureStore: secureStore,
      settingsStore: AppSettingsStore(prefs),
      cacheCleaner: DirectoryCacheCleaner(cacheTempDir),
      connectivityStream: const Stream<List<ConnectivityResult>>.empty(),
      eventsBackoffSchedule:
          backoff ?? const <Duration>[Duration(milliseconds: 40)],
    );
  }

  test(
    'fails over across hosts, renews sessions, calls apps, and uploads/downloads blobs',
    () async {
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
    },
  );

  test(
    'restores pairing silently at startup without re-pairing',
    () async {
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
      final devices = await client2.listDevices();
      expect(devices.single.current, isTrue);
    },
  );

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
            isA<BridgeApiException>().having(
              (e) => e.code,
              'code',
              errorCode,
            ),
          ),
        );

        expect(client.phase, BridgeConnectionPhase.unpaired);
        expect(client.pairing, isNull);
        expect(secureStore.snapshot, isEmpty);
        expect(await cached.exists(), isFalse);
      },
    );
  }

  test(
    'events WebSocket persists since, reconnects with updated seq, and treats close 4401 as Unpaired',
    () async {
      final secureStore = InMemorySecureStore();
      final client = await createClient(secureStore: secureStore);
      addTearDown(client.dispose);

      final link = PairingLink.parse(
        'name14://pair?v=1&h=127.0.0.1&p=${daemon.port}'
        '&fp=${daemon.cert.fingerprintHex}&c=$validCode&n=Mac',
      );

      final received = <BridgeEvent>[];
      final sub = client.events.listen(received.add);
      addTearDown(sub.cancel);

      await client.pair(
        PairSubmission(
          link: link,
          deviceName: '내 iPhone',
          platform: 'ios',
          retention: RetentionPolicy.idle30Days,
        ),
        connectEvents: true,
      );

      // Wait for first WebSocket connection.
      await _waitFor(() => daemon.activeSockets.length == 1);
      expect(daemon.seenEventSinceValues.first, 0);

      daemon.activeSockets.first.add(
        jsonEncode(<String, dynamic>{
          'seq': 12,
          'type': 'devices.changed',
          'app': null,
          'space': null,
          'payload': const <String, dynamic>{},
        }),
      );

      await _waitFor(() => received.any((e) => e.seq == 12));
      expect(client.settingsStore.loadLastEventSeq('dev_test_01'), 12);

      // Normal close triggers reconnect with since=12.
      await daemon.activeSockets.first.close(1001, 'restart');
      await _waitFor(
        () =>
            daemon.seenEventSinceValues.length >= 2 &&
            daemon.activeSockets.length == 1,
      );
      expect(daemon.seenEventSinceValues.last, 12);

      // Close code 4401 transitions client to Unpaired and wipes keys.
      await daemon.activeSockets.first.close(
        EventsConnection.revokedCloseCode,
        'revoked',
      );
      await _waitFor(() => client.phase == BridgeConnectionPhase.unpaired);

      expect(client.phase, BridgeConnectionPhase.unpaired);
      expect(secureStore.snapshot, isEmpty);
    },
  );
}

Future<void> _waitFor(
  bool Function() predicate, {
  Duration timeout = const Duration(seconds: 5),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (!predicate()) {
    if (DateTime.now().isAfter(deadline)) {
      fail('Timed out waiting for condition');
    }
    await Future<void>.delayed(const Duration(milliseconds: 15));
  }
}
