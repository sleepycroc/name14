import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/pairing_state.dart';
import '../voice/voice_conversation_controller.dart';
import 'pending_send.dart';

/// One attached file. Attaching equal files gives one entry each, so [id] and
/// not the blob tells them apart.
class DraftAttachment {
  const DraftAttachment(this.id, this.blob);

  final int id;
  final BlobMetadata blob;
}

class ComposerDraftController {
  ComposerDraftController({
    required this.apiClient,
    required this.space,
    this.thread,
    this.onSendStateChanged,
    String Function()? uuidGenerator,
  }) : _uuidGenerator = uuidGenerator ?? generateUuidV4,
       _idempotencyKey = (uuidGenerator ?? generateUuidV4)();

  final BridgeApiClient apiClient;
  final String space;
  String? thread;
  final void Function()? onSendStateChanged;
  final String Function() _uuidGenerator;

  String _idempotencyKey;
  String _text = '';
  String _source = 'text';
  final List<DraftAttachment> _attachments = <DraftAttachment>[];
  int _nextAttachmentId = 0;
  bool _sending = false;
  PendingSend? _pendingSend;
  bool _uploading = false;
  String? _errorMessage;

  String get idempotencyKey => _idempotencyKey;
  String get text => _text;
  String get source => _source;
  List<DraftAttachment> get attachments =>
      List<DraftAttachment>.unmodifiable(_attachments);
  bool get sending => _sending;
  bool get waitingForConnection => _pendingSend?.waiting ?? false;
  bool get uploading => _uploading;
  String? get errorMessage => _errorMessage;

  bool get canSubmit =>
      !_sending &&
      !_uploading &&
      (_text.trim().isNotEmpty || _attachments.isNotEmpty);

  void updateTextFromKeyboard(String next) {
    if (next == _text) return;
    _text = next;
    if (next.trim().isEmpty && _attachments.isEmpty) {
      _source = 'text';
    }
    _errorMessage = null;
  }

  void setDictatedText(String dictated) {
    final trimmed = dictated.trim();
    if (trimmed.isEmpty) return;
    if (_text.trim().isEmpty) {
      _text = trimmed;
    } else {
      _text = '${_text.trimRight()} $trimmed';
    }
    _source = 'voice';
    _errorMessage = null;
  }

  void addUploadedBlob(BlobMetadata blob) {
    _attachments.add(DraftAttachment(_nextAttachmentId++, blob));
    _errorMessage = null;
  }

  void removeAttachment(int id) {
    _attachments.removeWhere((attachment) => attachment.id == id);
  }

  void setUploading(bool value) {
    _uploading = value;
  }

  void setError(String? message) {
    _errorMessage = message;
  }

  void retryNow() => _pendingSend?.retryNow();

  void cancelSend() => _pendingSend?.cancel();

  /// Sends the current draft, waiting out connection failures. Reuses the same
  /// [idempotencyKey] when the owner sends again after another error, rotating
  /// it only after a success or explicit discard.
  Future<ChatSendResult> submit() async {
    if (!canSubmit) {
      throw StateError('Draft cannot be submitted while empty or busy');
    }
    _sending = true;
    _errorMessage = null;
    final pending = PendingSend.toThread(
      apiClient: apiClient,
      space: space,
      thread: thread,
      text: _text.trim(),
      source: _source,
      attachments: [for (final attachment in _attachments) attachment.blob],
      idempotencyKey: _idempotencyKey,
    )..addListener(() => onSendStateChanged?.call());
    _pendingSend = pending;

    try {
      final result = await pending.result;
      thread = result.threadId;
      _resetForNextDraft();
      return result;
    } on BridgeApiException catch (e) {
      _errorMessage = e.koreanMessage;
      rethrow;
    } on Object {
      _errorMessage = '메시지를 보내지 못했습니다.';
      rethrow;
    } finally {
      _sending = false;
      _pendingSend = null;
    }
  }

  void discard() {
    _resetForNextDraft();
  }

  void _resetForNextDraft() {
    _text = '';
    _source = 'text';
    _attachments.clear();
    _errorMessage = null;
    _idempotencyKey = _uuidGenerator();
  }
}
