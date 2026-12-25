// allow: SIZE_OK — unified bridge WebSocket event stream and reconnect state machine
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:web_socket_channel/io.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

class BridgeEvent {
  const BridgeEvent({
    required this.seq,
    required this.type,
    required this.app,
    required this.space,
    required this.payload,
  });

  final int seq;
  final String type;
  final String? app;
  final String? space;
  final Map<String, dynamic> payload;

  factory BridgeEvent.fromJson(Map<String, dynamic> json) {
    final rawPayload = json['payload'];
    return BridgeEvent(
      seq: (json['seq'] as num).toInt(),
      type: json['type'] as String,
      app: json['app'] as String?,
      space: json['space'] as String?,
      payload: rawPayload is Map
          ? Map<String, dynamic>.from(rawPayload)
          : const <String, dynamic>{},
    );
  }
}

class EventsEndpoint {
  const EventsEndpoint({
    required this.uri,
    required this.token,
    required this.httpClient,
  });

  final Uri uri;
  final String token;
  final HttpClient httpClient;
}

typedef WebSocketChannelFactory = WebSocketChannel Function(
  Uri uri, {
  required Map<String, dynamic> headers,
  required HttpClient customClient,
});

WebSocketChannel _defaultWebSocketFactory(
  Uri uri, {
  required Map<String, dynamic> headers,
  required HttpClient customClient,
}) {
  return IOWebSocketChannel.connect(
    uri,
    headers: headers,
    customClient: customClient,
    pingInterval: const Duration(seconds: 25),
    connectTimeout: const Duration(seconds: 10),
  );
}

class EventsConnection {
  EventsConnection({
    required this.initialSeq,
    required this.persistSeq,
    required this.refreshDevices,
    required this.resolveEndpoint,
    required this.onUnpaired,
    this.onReachable,
    this.onConnectFailed,
    Stream<List<ConnectivityResult>>? connectivityStream,
    WebSocketChannelFactory? channelFactory,
    List<Duration>? backoffSchedule,
  }) : _lastSeq = initialSeq,
       _channelFactory = channelFactory ?? _defaultWebSocketFactory,
       _backoffSchedule = backoffSchedule ?? defaultBackoffSchedule {
    _connectivityStream = connectivityStream;
  }

  static const int revokedCloseCode = 4401;

  static const List<Duration> defaultBackoffSchedule = [
    Duration(seconds: 1),
    Duration(seconds: 2),
    Duration(seconds: 5),
    Duration(seconds: 10),
    Duration(seconds: 30),
  ];

  final int initialSeq;
  final Future<void> Function(int seq) persistSeq;
  final Future<void> Function() refreshDevices;
  final Future<EventsEndpoint?> Function(int sinceSeq) resolveEndpoint;
  final Future<void> Function() onUnpaired;

  /// Called on every sign that the Mac can be reached: a socket handshake, a
  /// received event, or the phone coming online while the socket survived.
  final void Function()? onReachable;
  final void Function()? onConnectFailed;
  late final Stream<List<ConnectivityResult>>? _connectivityStream;
  final WebSocketChannelFactory _channelFactory;
  final List<Duration> _backoffSchedule;

  final StreamController<BridgeEvent> _controller =
      StreamController<BridgeEvent>.broadcast();

  StreamSubscription<dynamic>? _socketSub;
  StreamSubscription<List<ConnectivityResult>>? _connectivitySub;
  WebSocketChannel? _channel;
  Timer? _reconnectTimer;

  int _lastSeq;
  int _attempt = 0;
  bool _running = false;
  bool _connecting = false;
  bool _disposed = false;

  Stream<BridgeEvent> get stream => _controller.stream;
  int get lastSeq => _lastSeq;

  void start() {
    if (_disposed || _running) {
      return;
    }
    _running = true;
    final connStream = _connectivityStream;
    if (connStream != null) {
      _connectivitySub = connStream.listen((results) {
        if (!_running || _disposed) {
          return;
        }
        final hasNetwork = results.any((r) => r != ConnectivityResult.none);
        if (hasNetwork) {
          reconnectNow();
          onReachable?.call();
        }
      });
    }
    unawaited(_connect());
  }

  void onAppResumed() {
    if (!_running || _disposed) {
      return;
    }
    if (_channel == null && !_connecting) {
      reconnectNow();
    }
  }

  void reconnectNow() {
    if (!_running || _disposed) {
      return;
    }
    _reconnectTimer?.cancel();
    _reconnectTimer = null;
    _attempt = 0;
    if (_channel == null && !_connecting) {
      unawaited(_connect());
    }
  }

  Future<void> stop() async {
    _running = false;
    _reconnectTimer?.cancel();
    _reconnectTimer = null;
    await _connectivitySub?.cancel();
    _connectivitySub = null;
    await _closeSocket();
  }

  Future<void> dispose() async {
    if (_disposed) {
      return;
    }
    _disposed = true;
    await stop();
    await _controller.close();
  }

  Future<void> _closeSocket() async {
    final sub = _socketSub;
    _socketSub = null;
    final ch = _channel;
    _channel = null;
    await sub?.cancel();
    try {
      await ch?.sink.close();
    } on Object {
      // Ignore socket close errors on teardown.
    }
  }

  Future<void> _connect() async {
    if (!_running || _disposed || _connecting || _channel != null) {
      return;
    }
    _connecting = true;
    try {
      final endpoint = await resolveEndpoint(_lastSeq);
      if (endpoint == null || !_running || _disposed) {
        _connecting = false;
        return;
      }

      final channel = _channelFactory(
        endpoint.uri,
        headers: <String, dynamic>{'Authorization': 'Bearer ${endpoint.token}'},
        customClient: endpoint.httpClient,
      );

      await channel.ready;
      if (!_running || _disposed) {
        await channel.sink.close();
        _connecting = false;
        return;
      }

      _channel = channel;
      _attempt = 0;
      _connecting = false;

      // Serialize application and storage. On failure, cancel the subscription
      // so no later frame can acknowledge a gap before replay.
      _socketSub = channel.stream
          .asyncMap<void>(_onFrame)
          .listen(
            null,
            onError: (_) {
              unawaited(_handleDisconnect(channel));
            },
            onDone: () {
              unawaited(_handleDisconnect(channel));
            },
            cancelOnError: true,
          );
      onReachable?.call();
    } on Object {
      _connecting = false;
      onConnectFailed?.call();
      _scheduleReconnect();
    }
  }

  Future<void> _onFrame(Object? raw) async {
    if (raw is! String || !_running || _disposed) {
      return;
    }
    final Object? decoded;
    try {
      decoded = jsonDecode(raw);
    } on FormatException {
      return;
    }
    if (decoded is! Map) {
      return;
    }

    final BridgeEvent event;
    try {
      event = BridgeEvent.fromJson(Map<String, dynamic>.from(decoded));
    } on Object {
      return;
    }

    if (event.type == 'revoked') {
      if (!_controller.isClosed) {
        _controller.add(event);
      }
      unawaited(_triggerUnpaired());
      return;
    }

    if (event.type == 'resync' || event.type == 'devices.changed') {
      await refreshDevices();
      if (!_running || _disposed) return;
    }
    if (event.seq > _lastSeq) {
      await persistSeq(event.seq);
      _lastSeq = event.seq;
    }

    if (!_controller.isClosed) {
      _controller.add(event);
    }
    onReachable?.call();
  }

  Future<void> _handleDisconnect(WebSocketChannel disconnected) async {
    if (!identical(_channel, disconnected)) {
      return;
    }
    final closeCode = disconnected.closeCode;
    await _closeSocket();
    if (!_running || _disposed) {
      return;
    }
    if (closeCode == revokedCloseCode) {
      await _triggerUnpaired();
      return;
    }
    _scheduleReconnect();
  }

  Future<void> _triggerUnpaired() async {
    await stop();
    await onUnpaired();
  }

  void _scheduleReconnect() {
    if (!_running || _disposed || _reconnectTimer != null) {
      return;
    }
    final index = _attempt < _backoffSchedule.length
        ? _attempt
        : _backoffSchedule.length - 1;
    final delay = _backoffSchedule[index];
    _attempt += 1;
    _reconnectTimer = Timer(delay, () {
      _reconnectTimer = null;
      unawaited(_connect());
    });
  }
}
