import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/pairing_state.dart';
import '../voice/voice_conversation_controller.dart';
import 'pending_send.dart';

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
  final List<BlobMetadata> _attachments = <BlobMetadata>[];
  bool _sending = false;
  PendingSend? _pendingSend;
  bool _uploading = false;
  String? _errorMessage;

  String get idempotencyKey => _idempotencyKey;
  String get text => _text;
  String get source => _source;
  List<BlobMetadata> get attachments => List<BlobMetadata>.unmodifiable(_attachments);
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
    _attachments.add(blob);
    _errorMessage = null;
  }

  void removeAttachmentAt(int index) {
    if (index < 0 || index >= _attachments.length) return;
    _attachments.removeAt(index);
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
      attachments: _attachments.map((b) => b.sha256).toList(),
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
