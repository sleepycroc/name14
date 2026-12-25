import 'dart:async';

import 'package:flutter/foundation.dart';

import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/pairing_state.dart';

/// One logical message delivery. A connection failure keeps it waiting and
/// each sign that the Mac is reachable again resends it at most once, with an
/// unchanged payload.
/// Any other failure ends it.
class PendingSend extends ChangeNotifier {
  PendingSend({
    required this._attempt,
    required Stream<void> connectionRestored,
  }) {
    _restoredSub = connectionRestored.listen((_) {
      _restored = true;
      _resume();
    });
    result = _run();
  }

  factory PendingSend.toThread({
    required BridgeApiClient apiClient,
    required String space,
    required String? thread,
    required String text,
    required String source,
    required String idempotencyKey,
    List<BlobMetadata> attachments = const <BlobMetadata>[],
  }) {
    final params = <String, dynamic>{
      'space': space,
      'thread': ?thread,
      'text': text,
      'source': source,
      'attachments': <String>[for (final blob in attachments) blob.sha256],
      if (attachments.isNotEmpty)
        'attachmentNames': <String>[for (final blob in attachments) blob.name],
      'idempotencyKey': idempotencyKey,
    };
    return PendingSend(
      connectionRestored: apiClient.connectionRestored,
      attempt: () async => ChatSendResult.fromJson(
        await apiClient.callApp(doriDockAppId, 'threads.send', params),
      ),
    );
  }

  final Future<ChatSendResult> Function() _attempt;
  late final StreamSubscription<void> _restoredSub;
  late final Future<ChatSendResult> result;
  Completer<void>? _wake;
  bool _restored = false;
  bool _cancelled = false;

  bool get waiting => _wake != null;

  void retryNow() => _resume();

  /// Stops resending. A request already on the wire still decides [result].
  void cancel() {
    _cancelled = true;
    _resume();
  }

  void _resume() {
    final wake = _wake;
    _wake = null;
    wake?.complete();
  }

  Future<ChatSendResult> _run() async {
    try {
      while (true) {
        _restored = false;
        try {
          return await _attempt();
        } on BridgeNetworkException {
          if (_cancelled) rethrow;
          // A connection restored while this attempt was timing out already
          // announced itself, so waiting for the next one could last forever.
          if (!_restored) {
            final wake = _wake = Completer<void>();
            notifyListeners();
            await wake.future;
            if (_cancelled) rethrow;
            notifyListeners();
          }
        }
      }
    } finally {
      unawaited(_restoredSub.cancel());
    }
  }
}
