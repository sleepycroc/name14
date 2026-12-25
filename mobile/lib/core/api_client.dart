// allow: SIZE_OK — unified bridge API client owning pairing, session renewal, host failover, blobs, and events
import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter/foundation.dart';
import 'package:http/http.dart' as http;

import 'events.dart';
import 'identity.dart';
import 'pairing_link.dart';
import 'pairing_state.dart';
import 'pending_revokes.dart';
import 'pinned_http.dart';
import 'settings_store.dart';

enum BridgeConnectionPhase { initializing, storageError, unpaired, paired }

class BridgeApiException implements Exception {
  const BridgeApiException({
    required this.code,
    required this.statusCode,
    required this.koreanMessage,
  });

  final String code;
  final int statusCode;
  final String koreanMessage;

  static String koreanMessageForCode(String code, int statusCode) {
    return switch (code) {
      'unauthorized' => '인증에 실패했습니다. 페어링 코드를 다시 확인해 주세요.',
      'revoked' => '이 기기의 연결이 해제되었습니다.',
      'expired' => '사용하지 않은 기간이 지나 연결이 해제되었습니다.',
      'bad_request' => switch (statusCode) {
        413 => '파일 크기가 허용 한도를 초과했습니다.',
        416 => '요청한 파일 범위가 올바르지 않습니다.',
        426 => '실시간 이벤트 연결 형식이 올바르지 않습니다.',
        _ => '요청 형식이 올바르지 않습니다.',
      },
      'not_found' => '요청한 항목을 찾을 수 없습니다.',
      'app_error' => 'Mac 프로그램 처리 중 오류가 발생했습니다.',
      _ => 'Mac과 통신하는 중 오류가 발생했습니다.',
    };
  }

  @override
  String toString() => 'BridgeApiException($statusCode, $code): $koreanMessage';
}

class BridgeNetworkException implements Exception {
  const BridgeNetworkException(this.koreanMessage, [this.cause]);

  static const disconnectFailed = 'Mac에 연결할 수 없어 연결을 끊지 못했어요. 다시 시도해 주세요.';

  final String koreanMessage;
  final Object? cause;

  @override
  String toString() => 'BridgeNetworkException: $koreanMessage ($cause)';
}

class _SessionToken {
  const _SessionToken({required this.token, required this.expiresAt});

  final String token;
  final DateTime expiresAt;

  bool isFreshAt(DateTime now) {
    return now.isBefore(expiresAt.subtract(const Duration(seconds: 30)));
  }
}

class PairSubmission {
  const PairSubmission({
    required this.link,
    required this.deviceName,
    required this.platform,
    required this.retention,
  });

  final PairingLink link;
  final String deviceName;
  final String platform;
  final RetentionPolicy retention;
}

class BridgeApiClient extends ChangeNotifier {
  BridgeApiClient({
    required KeyValueSecureStore secureStore,
    required this.settingsStore,
    CacheDirectoryCleaner? cacheCleaner,
    PinnedHttpClientFactory? pinnedHttpClientFactory,
    WebSocketChannelFactory? webSocketChannelFactory,
    Stream<List<ConnectivityResult>>? connectivityStream,
    List<Duration>? eventsBackoffSchedule,
    DateTime Function()? clock,
    Timer Function(Duration delay, void Function() callback)? startTimer,
    Random? random,
  }) : _secureStore = secureStore,
       _identityStore = IdentityStore(secureStore),
       _pairingStore = PairingStore(secureStore),
       _pendingRevokes = PendingRevokeStore(secureStore),
       _cacheCleaner = cacheCleaner ?? const PlatformCacheDirectoryCleaner(),
       _clock = clock ?? DateTime.now,
       _startTimer = startTimer ?? Timer.new,
       _random = random ?? Random.secure() {
    _pinnedHttpClientFactory = pinnedHttpClientFactory;
    _webSocketChannelFactory = webSocketChannelFactory;
    _connectivityStream = connectivityStream;
    _eventsBackoffSchedule = eventsBackoffSchedule;
  }

  final KeyValueSecureStore _secureStore;
  final IdentityStore _identityStore;
  final PairingStore _pairingStore;
  final PendingRevokeStore _pendingRevokes;
  final AppSettingsStore settingsStore;
  final CacheDirectoryCleaner _cacheCleaner;
  late final PinnedHttpClientFactory? _pinnedHttpClientFactory;
  late final WebSocketChannelFactory? _webSocketChannelFactory;
  late final Stream<List<ConnectivityResult>>? _connectivityStream;
  late final List<Duration>? _eventsBackoffSchedule;
  final DateTime Function() _clock;
  final Timer Function(Duration delay, void Function() callback) _startTimer;
  final Random _random;

  final StreamController<BridgeEvent> _eventsController =
      StreamController<BridgeEvent>.broadcast();
  final _deviceUpdates = StreamController<List<DeviceInfo>>.broadcast();
  Stream<List<DeviceInfo>> get deviceUpdates => _deviceUpdates.stream;
  final _connectionRestored = StreamController<void>.broadcast();

  /// Fires on every sign that the Mac can be reached again: the events socket
  /// connects or delivers an event, the phone comes online, or a request is
  /// answered.
  Stream<void> get connectionRestored => _connectionRestored.stream;

  BridgeConnectionPhase _phase = BridgeConnectionPhase.initializing;
  PairingRecord? _pairing;
  String? _unpairedNotice;
  PinnedTransport? _transport;
  _SessionToken? _sessionToken;
  Future<String>? _inFlightSession;
  String? _preferredHost;
  EventsConnection? _eventsConnection;
  StreamSubscription<BridgeEvent>? _eventsSub;
  int _generation = 0;
  bool _disposed = false;
  bool _restoring = false;
  String? _unpairedDeviceId;
  Future<void>? _revokeRun;
  bool _revokeRequested = false;
  StreamSubscription<List<ConnectivityResult>>? _revokeOnConnectivity;
  Timer? _revokeRetry;
  int _revokeRetries = 0;
  bool _inForeground = true;
  bool _cleanupPending = false;
  bool get cleanupPending => _cleanupPending;

  BridgeConnectionPhase get phase => _phase;
  PairingRecord? get pairing => _pairing;
  String? get unpairedNotice => _unpairedNotice;
  Stream<BridgeEvent> get events => _eventsController.stream;

  void clearUnpairedNotice() {
    if (_unpairedNotice != null) {
      _unpairedNotice = null;
      notifyListeners();
    }
  }

  Future<void> initialize({bool connectEvents = true}) async {
    if (_restoring || _pairing != null) return;
    _restoring = true;
    try {
      // Either store can outlive a rollback or failure of the other.
      _unpairedDeviceId ??=
          settingsStore.unpairedDeviceId ??
          await _secureStore.read(AppSettingsStore.unpairedKey);
      if (_unpairedDeviceId != null) {
        await transitionToUnpaired();
        return;
      }
      final saved = await _pairingStore.load();
      if (saved == null) {
        _phase = BridgeConnectionPhase.unpaired;
      } else {
        await _identityStore.loadRegistered();
        _activatePairing(saved, connectEvents: connectEvents);
        return;
      }
    } on Exception {
      _phase = BridgeConnectionPhase.storageError;
    } finally {
      _restoring = false;
      unawaited(_revokePending());
    }
    if (!_disposed) notifyListeners();
  }

  Future<PairingRecord> pair(
    PairSubmission submission, {
    bool connectEvents = true,
  }) async {
    if (_phase == BridgeConnectionPhase.initializing) {
      await initialize(connectEvents: false);
    }
    if (cleanupPending ||
        _restoring ||
        _phase == BridgeConnectionPhase.storageError) {
      throw const BridgeNetworkException('저장된 연결 정보를 확인할 수 없습니다. 다시 시도해 주세요.');
    }
    final identity = await _identityStore.loadOrCreate();
    final tempTransport = PinnedTransport(
      fingerprintHex: submission.link.fingerprint,
      factory: _pinnedHttpClientFactory,
    );

    try {
      final pushKey = _randomBase64(32);
      final body = jsonEncode(<String, dynamic>{
        'code': submission.link.code,
        'publicKey': identity.publicKeyBase64,
        'name': submission.deviceName.trim(),
        'platform': submission.platform,
        'retention': submission.retention.toJson(),
        'pushKey': pushKey,
      });

      final response = await _sendAcrossHosts(
        transport: tempTransport,
        hosts: submission.link.hosts,
        port: submission.link.port,
        preferredHost: null,
        buildRequest: (baseUri) async {
          final req = http.Request('POST', baseUri.replace(path: '/v1/pair'));
          req.headers['Content-Type'] = 'application/json';
          req.body = body;
          return req;
        },
      );

      if (response.statusCode != 200) {
        throw _parseApiException(response);
      }

      final decoded = _decodeJsonObject(response.body);
      final record = PairingRecord(
        deviceId: decoded['deviceId'] as String,
        pairingId: decoded['pairing'] as String?,
        pushKey: pushKey,
        hosts: submission.link.hosts,
        port: submission.link.port,
        fingerprint: submission.link.fingerprint,
        macName: (decoded['macName'] as String?)?.trim().isNotEmpty == true
            ? decoded['macName'] as String
            : submission.link.macName,
        retention: submission.retention,
      );

      await _pairingStore.save(record);
      if (_unpairedDeviceId != null) {
        // Only a confirmed, saved registration supersedes revocation.
        if (!await settingsStore.clearUnpairedMarker()) {
          throw const BridgeNetworkException('새 연결 정보를 저장하지 못했어요. 다시 시도해 주세요.');
        }
        await _secureStore.delete(AppSettingsStore.unpairedKey);
        if (await _secureStore.read(AppSettingsStore.unpairedKey) != null) {
          throw const BridgeNetworkException('새 연결 정보를 저장하지 못했어요. 다시 시도해 주세요.');
        }
        _unpairedDeviceId = null;
      }
      _unpairedNotice = null;
      _activatePairing(record, connectEvents: connectEvents);
      unawaited(_revokePending());
      return record;
    } finally {
      tempTransport.close();
    }
  }

  Future<List<DeviceInfo>> listDevices() async {
    final response = await _authorizedRequest(
      buildRequest: (baseUri) async =>
          http.Request('GET', baseUri.replace(path: '/v1/devices')),
    );
    final decoded = jsonDecode(response.body);
    if (decoded is! List) {
      throw const FormatException('Expected devices JSON array');
    }
    return decoded
        .map(
          (item) => DeviceInfo.fromJson(Map<String, dynamic>.from(item as Map)),
        )
        .toList();
  }

  Future<void> revokeDevice(String deviceId, {required bool isCurrent}) async {
    if (isCurrent) {
      final generation = _generation;
      final http.Response response;
      try {
        response = await _authorizedRequest(
          buildRequest: (baseUri) async =>
              http.Request('DELETE', baseUri.replace(path: '/v1/devices/self')),
        );
      } on BridgeApiException catch (e) {
        if (e.statusCode == 401 &&
            (e.code == 'revoked' || e.code == 'expired')) {
          // The session/request handler already performed the wipe.
          return;
        }
        throw BridgeNetworkException(
          BridgeNetworkException.disconnectFailed,
          e,
        );
      } on BridgeNetworkException catch (e) {
        throw BridgeNetworkException(
          BridgeNetworkException.disconnectFailed,
          e,
        );
      }
      if (response.statusCode != 204) {
        throw const BridgeNetworkException(
          BridgeNetworkException.disconnectFailed,
        );
      }
      if (_generation == generation) await transitionToUnpaired();
      return;
    }

    await _authorizedRequest(
      buildRequest: (baseUri) async => http.Request(
        'DELETE',
        baseUri.replace(path: '/v1/devices/${Uri.encodeComponent(deviceId)}'),
      ),
    );
  }

  Future<List<AppSummary>> listApps() async {
    final response = await _authorizedRequest(
      buildRequest: (baseUri) async =>
          http.Request('GET', baseUri.replace(path: '/v1/apps')),
    );
    final decoded = jsonDecode(response.body);
    if (decoded is! List) {
      throw const FormatException('Expected apps JSON array');
    }
    return decoded
        .map(
          (item) => AppSummary.fromJson(Map<String, dynamic>.from(item as Map)),
        )
        .toList();
  }

  Future<Map<String, dynamic>> callApp(
    String app,
    String method,
    Map<String, dynamic> params,
  ) async {
    final encodedApp = Uri.encodeComponent(app);
    final payload = jsonEncode(<String, dynamic>{
      'method': method,
      'params': params,
    });
    final response = await _authorizedRequest(
      buildRequest: (baseUri) async {
        final req = http.Request(
          'POST',
          baseUri.replace(path: '/v1/apps/$encodedApp/call'),
        );
        req.headers['Content-Type'] = 'application/json';
        req.body = payload;
        return req;
      },
    );
    return _decodeJsonObject(response.body);
  }

  Future<void> registerPushToken({
    required String provider,
    required String token,
  }) async {
    final payload = jsonEncode(<String, dynamic>{
      'provider': provider,
      'token': token,
    });
    await _authorizedRequest(
      buildRequest: (baseUri) async {
        final req = http.Request(
          'POST',
          baseUri.replace(path: '/v1/push-token'),
        );
        req.headers['Content-Type'] = 'application/json';
        req.body = payload;
        return req;
      },
    );
  }

  Future<void> registerDevPushToken({
    required String provider,
    required String token,
  }) async {
    final payload = jsonEncode(<String, dynamic>{
      'provider': provider,
      'token': token,
    });
    await _authorizedRequest(
      buildRequest: (baseUri) async {
        final req = http.Request(
          'POST',
          baseUri.replace(path: '/v1/dev/push-token'),
        );
        req.headers['Content-Type'] = 'application/json';
        req.body = payload;
        return req;
      },
    );
  }

  Future<Map<String, dynamic>> fetchPushConfig() async {
    final response = await _authorizedRequest(
      buildRequest: (baseUri) async =>
          http.Request('GET', baseUri.replace(path: '/v1/push-config')),
    );
    return _decodeJsonObject(response.body);
  }

  Future<BlobMetadata> uploadBlob({
    required List<int> bytes,
    required String filename,
    required String mimeType,
  }) async {
    final encodedName = Uri.encodeComponent(filename);
    final response = await _authorizedRequest(
      buildRequest: (baseUri) async {
        final req = http.Request('PUT', baseUri.replace(path: '/v1/blobs'));
        req.headers['Content-Type'] = mimeType;
        req.headers['X-Name14-Filename'] = encodedName;
        req.bodyBytes = bytes;
        return req;
      },
    );
    return BlobMetadata.fromJson(_decodeJsonObject(response.body));
  }

  Future<Uint8List> downloadBlobBytes(String sha256) async {
    final encodedSha = Uri.encodeComponent(sha256);
    final response = await _authorizedRequest(
      buildRequest: (baseUri) async =>
          http.Request('GET', baseUri.replace(path: '/v1/blobs/$encodedSha')),
    );
    return response.bodyBytes;
  }

  Future<File> downloadBlobToCache(BlobMetadata blob) async {
    final cache = await _cacheCleaner.blobCacheDirectory();
    final safeName = blob.name.replaceAll(RegExp(r'[/\\]'), '_');
    // Viewers show the name of the file they open, so the hash names only its directory.
    final target = File('${cache.path}/${blob.sha256}/$safeName');
    if (await target.exists()) {
      return target;
    }
    final bytes = await downloadBlobBytes(blob.sha256);
    await target.parent.create(recursive: true);
    final temp = File('${target.path}.part');
    await temp.writeAsBytes(bytes, flush: true);
    return temp.rename(target.path);
  }

  void onAppPaused() {
    _inForeground = false;
    _revokeRetry?.cancel();
  }

  void onAppResumed() {
    _inForeground = true;
    unawaited(_revokePending());
    if (cleanupPending || _phase == BridgeConnectionPhase.storageError) {
      unawaited(initialize());
      return;
    }
    _eventsConnection?.onAppResumed();
  }

  /// Erases this phone's registration when the Mac cannot be told. The Mac is
  /// told as soon as it can be reached, also after pairing with another one.
  Future<void> eraseLocally() async {
    final pairing = _pairing;
    String? notice;
    if (pairing != null) {
      try {
        final identity = await _identityStore.loadRegistered();
        await _pendingRevokes.add(
          PendingRevoke(
            deviceId: pairing.deviceId,
            hosts: pairing.hosts,
            port: pairing.port,
            fingerprint: pairing.fingerprint,
            seedBase64: base64Encode(await identity.extractSeed()),
          ),
        );
      } on Exception {
        // The erase itself must not depend on this.
        notice = 'Mac에 연결 해제를 알릴 수 없어요. Mac의 기기 목록에서 이 기기를 직접 지워 주세요.';
      }
    }
    await transitionToUnpaired(notice: notice);
    unawaited(_revokePending());
  }

  static const List<Duration> _revokeRetryDelays = [
    Duration(seconds: 30),
    Duration(minutes: 1),
    Duration(minutes: 2),
    Duration(minutes: 5),
  ];

  /// Asks the Mac of every erased registration to forget it. What cannot be
  /// reached stays queued and is tried again on the next start, resume or
  /// connectivity change, and on a timer while the app is in the foreground:
  /// nothing else tells the phone that a Mac came back.
  ///
  /// Calls during a run make it go round once more, and get its future.
  Future<void> _revokePending({bool isRetry = false}) async {
    if (_disposed) return;
    _revokeRetry?.cancel();
    if (!isRetry) _revokeRetries = 0;
    _revokeRequested = true;
    await (_revokeRun ??= _runRevokes());
  }

  /// Completes when the current run is over and its retry is scheduled.
  @visibleForTesting
  Future<void> get revokesSettled async => _revokeRun;

  Future<void> _runRevokes() async {
    // Also when secure storage is locked or failing, which hides the queue.
    var tryAgain = true;
    try {
      while (_revokeRequested && !_disposed) {
        _revokeRequested = false;
        final pending = await _pendingRevokes.load();
        if (_disposed) return;
        if (pending.isEmpty) {
          tryAgain = false;
          await _revokeOnConnectivity?.cancel();
          _revokeOnConnectivity = null;
          continue;
        }
        tryAgain = true;
        _revokeOnConnectivity ??=
            (_connectivityStream ?? Connectivity().onConnectivityChanged)
                .listen((results) {
                  if (results.any((r) => r != ConnectivityResult.none)) {
                    unawaited(_revokePending());
                  }
                });
        final forgotten = await Future.wait(pending.map(_revokeErased));
        // Reads the queue once more, which ends the triggers when it is empty.
        if (forgotten.every((done) => done)) _revokeRequested = true;
      }
    } on Exception {
      tryAgain = true;
    } finally {
      // Here, not when the future completes: a call in between would be lost.
      _revokeRun = null;
      if (tryAgain && _inForeground && !_disposed) {
        final step = min(_revokeRetries++, _revokeRetryDelays.length - 1);
        _revokeRetry = _startTimer(
          _revokeRetryDelays[step],
          () => unawaited(_revokePending(isRetry: true)),
        );
      }
    }
  }

  /// Returns whether the Mac no longer knows the registration.
  Future<bool> _revokeErased(PendingRevoke entry) async {
    final transport = PinnedTransport(
      fingerprintHex: entry.fingerprint,
      factory: _pinnedHttpClientFactory,
    );
    Future<http.Response> send(
      Future<http.BaseRequest> Function(Uri baseUri) buildRequest,
    ) => _sendAcrossHosts(
      transport: transport,
      hosts: entry.hosts,
      port: entry.port,
      preferredHost: null,
      buildRequest: buildRequest,
    );
    try {
      var response = await _requestSession(
        identity: await DeviceIdentity.fromSeed(base64Decode(entry.seedBase64)),
        deviceId: entry.deviceId,
        fingerprint: entry.fingerprint,
        send: send,
      );
      if (response.statusCode == 200) {
        final token = _decodeJsonObject(response.body)['token'] as String;
        response = await send(
          (baseUri) async =>
              http.Request('DELETE', baseUri.replace(path: '/v1/devices/self'))
                ..headers['Authorization'] = 'Bearer $token',
        );
      }
      final forgotten = switch (response.statusCode) {
        204 => true,
        401 => const {
          'revoked',
          'expired',
        }.contains(_extractErrorCode(response.body)),
        _ => false,
      };
      if (forgotten) await _pendingRevokes.remove(entry.deviceId);
      return forgotten;
    } on BridgeNetworkException {
      return false;
    } finally {
      transport.close();
    }
  }

  Future<void>? _wiping;

  Future<void> transitionToUnpaired({String? notice}) {
    return _wiping ??= _unpair(notice).whenComplete(() => _wiping = null);
  }

  Future<void> _unpair(String? notice) async {
    final oldDeviceId = _unpairedDeviceId ??= _pairing?.deviceId ?? '';
    _cleanupPending = true;
    _generation += 1;
    _sessionToken = null;
    _inFlightSession = null;
    _preferredHost = null;
    _pairing = null;
    _phase = BridgeConnectionPhase.unpaired;
    _unpairedNotice = notice;
    final teardown = _teardownActiveTransport();
    var preferencesMarked = false;
    var secureMarked = false;
    for (var attempt = 0; attempt < 2; attempt++) {
      // A failed marker must never veto the other write or credential deletion.
      if (!preferencesMarked) {
        try {
          preferencesMarked = await settingsStore.markUnpaired(oldDeviceId);
        } on Exception {
          preferencesMarked = false;
        }
      }
      if (!secureMarked) {
        try {
          await _secureStore.write(AppSettingsStore.unpairedKey, oldDeviceId);
          secureMarked =
              await _secureStore.read(AppSettingsStore.unpairedKey) ==
              oldDeviceId;
        } on Exception {
          secureMarked = false;
        }
      }
      try {
        await teardown;
        await Future.wait([
          _identityStore.wipe(),
          _pairingStore.clear(),
          _cacheCleaner.wipeCachedFiles(),
          settingsStore.clearLastEventSeq(oldDeviceId),
          settingsStore.clearPushState(oldDeviceId),
        ]);
        final remaining = await Future.wait([
          _secureStore.read(IdentityStore.seedStorageKey),
          _secureStore.read(PairingStore.storageKey),
        ]);
        if (remaining.every((value) => value == null) &&
            preferencesMarked &&
            secureMarked) {
          _cleanupPending = false;
          break;
        }
      } on Exception {
        // Retry once now, then from the tombstone on resume or next launch.
      }
    }
    if (cleanupPending) {
      _unpairedNotice = '연결은 해제됐지만 저장된 정보를 지우지 못했어요.';
    }

    if (!_disposed) {
      notifyListeners();
    }
  }

  void _activatePairing(PairingRecord record, {required bool connectEvents}) {
    _generation += 1;
    final activeGen = _generation;
    unawaited(_teardownActiveTransport());

    final transport = PinnedTransport(
      fingerprintHex: record.fingerprint,
      factory: _pinnedHttpClientFactory,
    );
    _pairing = record;
    _transport = transport;
    _sessionToken = null;
    _inFlightSession = null;
    _preferredHost = record.hosts.first;
    _phase = BridgeConnectionPhase.paired;

    if (connectEvents) {
      final initialSeq = settingsStore.loadLastEventSeq(record.deviceId);
      final eventsConn = EventsConnection(
        initialSeq: initialSeq,
        refreshDevices: () async {
          final devices = await listDevices();
          if (!_disposed && _generation == activeGen) {
            _deviceUpdates.add(devices);
          }
        },
        persistSeq: (seq) =>
            settingsStore.saveLastEventSeq(record.deviceId, seq),
        resolveEndpoint: (sinceSeq) =>
            _resolveEventsEndpoint(activeGen, sinceSeq),
        onUnpaired: () async {
          if (_generation == activeGen) {
            await transitionToUnpaired(notice: '이 기기의 연결이 해제되었습니다.');
          }
        },
        onReachable: () => _announceReachable(activeGen),
        onConnectFailed: () {
          if (_generation == activeGen) {
            _sessionToken = null;
          }
        },
        connectivityStream:
            _connectivityStream ?? Connectivity().onConnectivityChanged,
        channelFactory: _webSocketChannelFactory,
        backoffSchedule: _eventsBackoffSchedule,
      );
      _eventsConnection = eventsConn;
      _eventsSub = eventsConn.stream.listen((event) {
        if (!_eventsController.isClosed) {
          _eventsController.add(event);
        }
      });
      eventsConn.start();
    }

    if (!_disposed) {
      notifyListeners();
    }
  }

  void _announceReachable(int generation) {
    if (!_disposed && _generation == generation) {
      _connectionRestored.add(null);
    }
  }

  Future<void> _teardownActiveTransport() async {
    final sub = _eventsSub;
    _eventsSub = null;
    final conn = _eventsConnection;
    _eventsConnection = null;
    final transport = _transport;
    _transport = null;

    await sub?.cancel();
    await conn?.dispose();
    transport?.close();
  }

  Future<EventsEndpoint?> _resolveEventsEndpoint(
    int expectedGen,
    int sinceSeq,
  ) async {
    if (_generation != expectedGen || _phase != BridgeConnectionPhase.paired) {
      return null;
    }
    final token = await _ensureSessionToken(expectedGen);
    if (_generation != expectedGen) {
      return null;
    }
    final activePairing = _pairing;
    final activeTransport = _transport;
    if (activePairing == null || activeTransport == null) {
      return null;
    }
    final host = _preferredHost ?? activePairing.hosts.first;
    final uri = Uri(
      scheme: 'wss',
      host: host,
      port: activePairing.port,
      path: '/v1/events',
      queryParameters: <String, String>{'since': '$sinceSeq'},
    );
    return EventsEndpoint(
      uri: uri,
      token: token,
      httpClient: activeTransport.rawHttpClient,
    );
  }

  Future<http.Response> _authorizedRequest({
    required Future<http.BaseRequest> Function(Uri baseUri) buildRequest,
  }) async {
    final startGen = _generation;
    final activePairing = _pairing;
    final activeTransport = _transport;
    if (_phase != BridgeConnectionPhase.paired ||
        activePairing == null ||
        activeTransport == null) {
      throw const BridgeApiException(
        code: 'unauthorized',
        statusCode: 401,
        koreanMessage: '페어링된 Mac이 없습니다.',
      );
    }

    var token = await _ensureSessionToken(startGen);
    final activePairingAfterSession = _pairing;
    final activeTransportAfterSession = _transport;
    if (_generation != startGen ||
        _phase != BridgeConnectionPhase.paired ||
        activePairingAfterSession == null ||
        activeTransportAfterSession == null) {
      throw const BridgeApiException(
        code: 'unauthorized',
        statusCode: 401,
        koreanMessage: '연결 상태가 변경되었습니다.',
      );
    }
    var response = await _sendAuthedOnce(
      transport: activeTransportAfterSession,
      pairing: activePairingAfterSession,
      token: token,
      buildRequest: buildRequest,
    );

    if (response.statusCode == 401) {
      final errorCode = _extractErrorCode(response.body);
      if (errorCode == 'revoked' || errorCode == 'expired') {
        if (_generation == startGen) {
          await transitionToUnpaired(
            notice: BridgeApiException.koreanMessageForCode(errorCode, 401),
          );
        }
        throw _parseApiException(response);
      }

      if (_generation == startGen) {
        _sessionToken = null;
        token = await _ensureSessionToken(startGen, forceRefresh: true);
        if (_generation != startGen || _phase != BridgeConnectionPhase.paired) {
          throw const BridgeApiException(
            code: 'unauthorized',
            statusCode: 401,
            koreanMessage: '연결 상태가 변경되었습니다.',
          );
        }
        response = await _sendAuthedOnce(
          transport: activeTransportAfterSession,
          pairing: activePairingAfterSession,
          token: token,
          buildRequest: buildRequest,
        );
      }
    }
    _announceReachable(startGen);

    if (response.statusCode == 401) {
      final errorCode = _extractErrorCode(response.body);
      if ((errorCode == 'revoked' || errorCode == 'expired') &&
          _generation == startGen) {
        await transitionToUnpaired(
          notice: BridgeApiException.koreanMessageForCode(errorCode, 401),
        );
      }
      throw _parseApiException(response);
    }

    if (response.statusCode < 200 || response.statusCode >= 300) {
      throw _parseApiException(response);
    }

    return response;
  }

  Future<http.Response> _sendAuthedOnce({
    required PinnedTransport transport,
    required PairingRecord pairing,
    required String token,
    required Future<http.BaseRequest> Function(Uri baseUri) buildRequest,
  }) {
    return _sendAcrossHosts(
      transport: transport,
      hosts: pairing.hosts,
      port: pairing.port,
      preferredHost: _preferredHost,
      onHostSucceeded: (host) {
        _preferredHost = host;
      },
      buildRequest: (baseUri) async {
        final req = await buildRequest(baseUri);
        req.headers['Authorization'] = 'Bearer $token';
        return req;
      },
    );
  }

  Future<String> _ensureSessionToken(
    int expectedGen, {
    bool forceRefresh = false,
  }) async {
    final existing = _sessionToken;
    if (!forceRefresh && existing != null && existing.isFreshAt(_clock())) {
      return existing.token;
    }

    final inflight = _inFlightSession;
    if (!forceRefresh && inflight != null) {
      return inflight;
    }

    final future = _createNewSession(expectedGen);
    _inFlightSession = future;
    try {
      return await future;
    } finally {
      if (identical(_inFlightSession, future)) {
        _inFlightSession = null;
      }
    }
  }

  Future<String> _createNewSession(int expectedGen) async {
    final activePairing = _pairing;
    final activeTransport = _transport;
    if (_generation != expectedGen ||
        activePairing == null ||
        activeTransport == null) {
      throw const BridgeApiException(
        code: 'unauthorized',
        statusCode: 401,
        koreanMessage: '연결 상태가 변경되었습니다.',
      );
    }

    final response = await _requestSession(
      identity: await _identityStore.loadRegistered(),
      deviceId: activePairing.deviceId,
      fingerprint: activePairing.fingerprint,
      send: (buildRequest) => _sendAcrossHosts(
        transport: activeTransport,
        hosts: activePairing.hosts,
        port: activePairing.port,
        preferredHost: _preferredHost,
        onHostSucceeded: (host) {
          if (_generation == expectedGen) {
            _preferredHost = host;
          }
        },
        buildRequest: buildRequest,
      ),
    );

    if (response.statusCode == 401) {
      final code = _extractErrorCode(response.body);
      if ((code == 'revoked' || code == 'expired') &&
          _generation == expectedGen) {
        await transitionToUnpaired(
          notice: BridgeApiException.koreanMessageForCode(code, 401),
        );
      }
      throw _parseApiException(response);
    }

    if (response.statusCode != 200) {
      throw _parseApiException(response);
    }

    final decoded = _decodeJsonObject(response.body);
    final token = decoded['token'] as String;
    final expiresAt = DateTime.parse(decoded['expiresAt'] as String);

    if (_generation == expectedGen && _phase == BridgeConnectionPhase.paired) {
      _sessionToken = _SessionToken(token: token, expiresAt: expiresAt);
    }
    return token;
  }

  String _randomBase64(int length) =>
      base64Encode(List.generate(length, (_) => _random.nextInt(256)));

  Future<http.Response> _requestSession({
    required DeviceIdentity identity,
    required String deviceId,
    required String fingerprint,
    required Future<http.Response> Function(
      Future<http.BaseRequest> Function(Uri baseUri) buildRequest,
    )
    send,
  }) async {
    final timestamp = _formatRfc3339Utc(_clock().toUtc());
    final nonceBase64 = _randomBase64(16);

    final signatureBase64 = await identity.signSessionBase64(
      SessionSignInput(
        deviceId: deviceId,
        timestamp: timestamp,
        nonce: nonceBase64,
        certFingerprint: fingerprint,
      ),
    );

    final payload = jsonEncode(<String, dynamic>{
      'deviceId': deviceId,
      'timestamp': timestamp,
      'nonce': nonceBase64,
      'signature': signatureBase64,
    });
    return send((baseUri) async {
      final req = http.Request('POST', baseUri.replace(path: '/v1/session'));
      req.headers['Content-Type'] = 'application/json';
      req.body = payload;
      return req;
    });
  }

  Future<http.Response> _sendAcrossHosts({
    required PinnedTransport transport,
    required List<String> hosts,
    required int port,
    required String? preferredHost,
    required Future<http.BaseRequest> Function(Uri baseUri) buildRequest,
    void Function(String host)? onHostSucceeded,
  }) async {
    final orderedHosts = <String>[
      if (preferredHost != null && hosts.contains(preferredHost)) preferredHost,
      for (final h in hosts)
        if (h != preferredHost) h,
    ];

    Object? lastError;
    for (final host in orderedHosts) {
      final baseUri = Uri(scheme: 'https', host: host, port: port);
      try {
        final request = await buildRequest(baseUri);
        final streamed = await transport.httpClient
            .send(request)
            .timeout(const Duration(seconds: 15));
        final response = await http.Response.fromStream(streamed);
        onHostSucceeded?.call(host);
        return response;
      } on HandshakeException catch (e) {
        lastError = e;
      } on TlsException catch (e) {
        lastError = e;
      } on SocketException catch (e) {
        lastError = e;
      } on TimeoutException catch (e) {
        lastError = e;
      } on http.ClientException catch (e) {
        lastError = e;
      }
    }

    if (lastError is HandshakeException || lastError is TlsException) {
      throw BridgeNetworkException(
        'Mac 인증서 확인에 실패했습니다. 페어링 정보를 다시 확인해 주세요.',
        lastError,
      );
    }
    throw BridgeNetworkException(
      'Mac에 연결할 수 없습니다. Tailscale 연결과 Mac 실행 상태를 확인해 주세요.',
      lastError,
    );
  }

  static String _formatRfc3339Utc(DateTime utc) {
    String two(int n) => n.toString().padLeft(2, '0');
    final y = utc.year.toString().padLeft(4, '0');
    return '$y-${two(utc.month)}-${two(utc.day)}'
        'T${two(utc.hour)}:${two(utc.minute)}:${two(utc.second)}Z';
  }

  static Map<String, dynamic> _decodeJsonObject(String raw) {
    if (raw.trim().isEmpty) {
      return const <String, dynamic>{};
    }
    final decoded = jsonDecode(raw);
    if (decoded is! Map) {
      throw const FormatException('Expected JSON object');
    }
    return Map<String, dynamic>.from(decoded);
  }

  static String _extractErrorCode(String body) {
    try {
      final decoded = jsonDecode(body);
      if (decoded is Map && decoded['error'] is String) {
        return decoded['error'] as String;
      }
    } on FormatException {
      // Fall back to generic code below.
    }
    return 'unknown';
  }

  static BridgeApiException _parseApiException(http.Response response) {
    final code = _extractErrorCode(response.body);
    return BridgeApiException(
      code: code,
      statusCode: response.statusCode,
      koreanMessage: BridgeApiException.koreanMessageForCode(
        code,
        response.statusCode,
      ),
    );
  }

  @override
  void dispose() {
    _disposed = true;
    unawaited(_revokeOnConnectivity?.cancel());
    _revokeRetry?.cancel();
    unawaited(_teardownActiveTransport());
    unawaited(_eventsController.close());
    unawaited(_deviceUpdates.close());
    unawaited(_connectionRestored.close());
    super.dispose();
  }
}
