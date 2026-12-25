// allow: SIZE_OK — cohesive Composer widget owning text input, attachment upload chips, dictation review, and hands-free voice conversation trigger
import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/pairing_state.dart';
import '../voice/speech_engine.dart';
import '../voice/voice_conversation_banner.dart';
import '../voice/voice_conversation_controller.dart';
import 'attachment_picker.dart';
import 'composer_draft.dart';

class Composer extends StatefulWidget {
  const Composer({
    super.key,
    required this.space,
    this.thread,
    required this.onSent,
    this.apiClient,
    this.filePicker,
    this.speechInput,
    this.voiceController,
    this.onToggleVoiceConversation,
    this.onSendingChanged,
    this.initialAttachments = const <BlobMetadata>[],
  });

  final String space;
  final String? thread;
  final void Function(String threadId) onSent;
  final BridgeApiClient? apiClient;
  final ComposerFilePicker? filePicker;
  final SpeechInput? speechInput;
  final VoiceConversationController? voiceController;
  final VoidCallback? onToggleVoiceConversation;
  final ValueChanged<bool>? onSendingChanged;
  final List<BlobMetadata> initialAttachments;

  @override
  State<Composer> createState() => _ComposerState();
}

class _ComposerState extends State<Composer> {
  final TextEditingController _textController = TextEditingController();
  late ComposerDraftController _draft;
  late ComposerFilePicker _filePicker;
  late SpeechInput _speechInput;

  bool _dictating = false;
  String _dictationPreview = '';

  BridgeApiClient get _resolvedClient {
    final direct = widget.apiClient;
    if (direct != null) return direct;
    final inherited = ComposerScope.maybeOf(context);
    if (inherited != null) return inherited.apiClient;
    throw StateError('Composer requires an apiClient or ComposerScope');
  }

  @override
  void initState() {
    super.initState();
    _filePicker = widget.filePicker ?? PlatformComposerFilePicker();
    _speechInput = widget.speechInput ?? PlatformSpeechInput();
    widget.voiceController?.addListener(_handleVoiceChange);
  }

  void _handleVoiceChange() {
    setState(() {
      // The conversation takes over the microphone from dictation.
      if (widget.voiceController!.isActive) {
        _dictating = false;
        _dictationPreview = '';
      }
    });
  }

  ComposerDraftController _createDraft() => ComposerDraftController(
    apiClient: _resolvedClient,
    space: widget.space,
    thread: widget.thread,
    onSendStateChanged: () {
      if (mounted) setState(() {});
    },
  );

  bool _draftInitialized = false;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (!_draftInitialized) {
      _draft = _createDraft();
      for (final blob in widget.initialAttachments) {
        _draft.addUploadedBlob(blob);
      }
      _draftInitialized = true;
    }
  }

  @override
  void didUpdateWidget(covariant Composer oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.voiceController != widget.voiceController) {
      oldWidget.voiceController?.removeListener(_handleVoiceChange);
      widget.voiceController?.addListener(_handleVoiceChange);
    }
    if (oldWidget.space != widget.space) {
      _draft.cancelSend();
      _draft = _createDraft();
      _textController.clear();
    } else if (oldWidget.thread != widget.thread && widget.thread != null) {
      _draft.thread = widget.thread;
    }
  }

  @override
  void dispose() {
    widget.voiceController?.removeListener(_handleVoiceChange);
    _draft.cancelSend();
    if (_dictating) {
      unawaited(_speechInput.cancelListening());
    }
    _textController.dispose();
    super.dispose();
  }

  Future<void> _openAttachmentSheet() async {
    if (_draft.sending || _draft.uploading || _dictating) return;
    final choice = await showModalBottomSheet<String>(
      context: context,
      showDragHandle: true,
      builder: (sheetContext) {
        return SafeArea(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              ListTile(
                key: const Key('composer_pick_photo_option'),
                leading: const Icon(Icons.photo_library_outlined),
                title: const Text('사진'),
                onTap: () => Navigator.of(sheetContext).pop('photo'),
              ),
              ListTile(
                key: const Key('composer_pick_file_option'),
                leading: const Icon(Icons.folder_open_outlined),
                title: const Text('파일'),
                onTap: () => Navigator.of(sheetContext).pop('file'),
              ),
              const SizedBox(height: 8),
            ],
          ),
        );
      },
    );
    if (choice == null || !mounted) return;
    if (choice == 'photo') {
      await _pickAndUpload(_filePicker.pickPhotos);
    } else if (choice == 'file') {
      await _pickAndUpload(_filePicker.pickFiles);
    }
  }

  Future<void> _pickAndUpload(
    Future<List<PickedLocalFile>> Function() pickFn,
  ) async {
    List<PickedLocalFile> files;
    try {
      files = await pickFn();
    } on Object {
      if (!mounted) return;
      setState(() {
        _draft.setError('파일을 불러오지 못했습니다.');
      });
      return;
    }
    if (files.isEmpty || !mounted) return;

    setState(() {
      _draft.setUploading(true);
      _draft.setError(null);
    });

    try {
      final client = _resolvedClient;
      for (final file in files) {
        final uploaded = await client.uploadBlob(
          bytes: file.bytes,
          filename: file.name,
          mimeType: file.mimeType,
        );
        if (!mounted) return;
        setState(() {
          _draft.addUploadedBlob(uploaded);
        });
      }
    } on BridgeApiException catch (e) {
      if (mounted) {
        setState(() {
          _draft.setError(e.koreanMessage);
        });
      }
    } on BridgeNetworkException catch (e) {
      if (mounted) {
        setState(() {
          _draft.setError(e.koreanMessage);
        });
      }
    } on Object {
      if (mounted) {
        setState(() {
          _draft.setError('파일 업로드에 실패했습니다.');
        });
      }
    } finally {
      if (mounted) {
        setState(() {
          _draft.setUploading(false);
        });
      }
    }
  }

  Future<void> _toggleDictation() async {
    if (_draft.sending || _draft.uploading) return;
    if (widget.voiceController?.isActive == true) {
      await widget.voiceController!.endConversation();
    }

    if (_dictating) {
      await _speechInput.stopListening();
      if (!mounted) return;
      setState(() {
        if (_dictationPreview.trim().isNotEmpty) {
          _draft.setDictatedText(_dictationPreview);
          _textController.text = _draft.text;
          _textController.selection = TextSelection.collapsed(
            offset: _textController.text.length,
          );
        }
        _dictating = false;
        _dictationPreview = '';
      });
      return;
    }

    final locale = _resolvedClient.settingsStore.load().speechLocale;
    setState(() {
      _dictating = true;
      _dictationPreview = '';
      _draft.setError(null);
    });

    final ok = await _speechInput.startListening(
      localeId: locale,
      onResult: (update) {
        if (!mounted || !_dictating) return;
        setState(() {
          _dictationPreview = update.text;
          if (update.isFinal) {
            _dictating = false;
            _dictationPreview = '';
            _draft.setDictatedText(update.text);
            _textController.text = _draft.text;
            _textController.selection = TextSelection.collapsed(
              offset: _textController.text.length,
            );
          }
        });
      },
      onEndedWithoutSpeech: () {
        if (!mounted) return;
        setState(() {
          _dictating = false;
          _dictationPreview = '';
        });
      },
      onError: (koreanError) {
        if (!mounted) return;
        setState(() {
          _dictating = false;
          _dictationPreview = '';
          _draft.setError(koreanError);
        });
      },
    );
    if (!ok && mounted) {
      setState(() {
        _dictating = false;
      });
    }
  }

  // Until a new conversation has its thread, only one of typing and voice may
  // send, otherwise each would create a thread of its own.
  bool get _canSend =>
      _draft.canSubmit &&
      !_dictating &&
      !(_draft.thread == null && widget.voiceController?.isActive == true);

  Future<void> _handleSend() async {
    if (!_canSend) return;
    final submission = _draft.submit();
    setState(() {});
    widget.onSendingChanged?.call(true);
    try {
      final res = await submission;
      if (!mounted) return;
      _textController.clear();
      setState(() {});
      widget.onSent(res.threadId);
    } on Object {
      if (mounted) {
        setState(() {});
      }
    } finally {
      if (mounted) widget.onSendingChanged?.call(false);
    }
  }

  List<(int, String, BlobMetadata)> _numberedAttachments() {
    var img = 0;
    var vid = 0;
    var fil = 0;
    final list = <(int, String, BlobMetadata)>[];
    final items = _draft.attachments;
    for (var i = 0; i < items.length; i++) {
      final blob = items[i];
      final kind = ChatAttachmentKind.classify(
        mime: blob.mime,
        name: blob.name,
      );
      final n = switch (kind) {
        ChatAttachmentKind.image => ++img,
        ChatAttachmentKind.video => ++vid,
        ChatAttachmentKind.file => ++fil,
      };
      list.add((i, kind.tokenForIndex(n), blob));
    }
    return list;
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final voiceCtrl = widget.voiceController;
    final attachments = _numberedAttachments();
    final canSend = _canSend;

    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (voiceCtrl != null) VoiceConversationBanner(controller: voiceCtrl),
        Container(
          decoration: BoxDecoration(
            color: scheme.surface,
            border: Border(top: BorderSide(color: scheme.outlineVariant)),
          ),
          padding: const EdgeInsets.fromLTRB(10, 8, 10, 10),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              if (_draft.waitingForConnection)
                Padding(
                  padding: const EdgeInsets.only(left: 6, bottom: 6),
                  child: Row(
                    children: [
                      Icon(
                        Icons.cloud_off_outlined,
                        size: 16,
                        color: scheme.onSurfaceVariant,
                      ),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(
                          '전송 대기 중',
                          key: const Key('composer_waiting_text'),
                          style: theme.textTheme.labelMedium,
                        ),
                      ),
                      TextButton(
                        key: const Key('composer_retry_button'),
                        onPressed: _draft.retryNow,
                        child: const Text('다시 보내기'),
                      ),
                    ],
                  ),
                ),
              if (_draft.errorMessage != null)
                Padding(
                  padding: const EdgeInsets.only(left: 6, right: 6, bottom: 6),
                  child: Text(
                    _draft.errorMessage!,
                    key: const Key('composer_error_text'),
                    style: theme.textTheme.labelMedium?.copyWith(
                      color: scheme.error,
                    ),
                  ),
                ),
              if (_dictating)
                Padding(
                  padding: const EdgeInsets.only(left: 6, right: 6, bottom: 6),
                  child: Row(
                    children: [
                      Icon(Icons.graphic_eq, size: 16, color: scheme.error),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(
                          _dictationPreview.trim().isEmpty
                              ? '음성을 듣고 있습니다…'
                              : _dictationPreview,
                          key: const Key('composer_dictation_preview'),
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: theme.textTheme.bodySmall?.copyWith(
                            color: scheme.onSurfaceVariant,
                          ),
                        ),
                      ),
                    ],
                  ),
                )
              else if (_draft.source == 'voice' &&
                  _draft.text.trim().isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(left: 6, right: 6, bottom: 6),
                  child: Text(
                    '음성 입력 내용을 확인한 뒤 보내기를 눌러 주세요.',
                    key: const Key('composer_voice_review_hint'),
                    style: theme.textTheme.labelSmall?.copyWith(
                      color: scheme.onSurfaceVariant,
                    ),
                  ),
                ),
              if (attachments.isNotEmpty || _draft.uploading)
                Padding(
                  padding: const EdgeInsets.only(left: 4, right: 4, bottom: 8),
                  child: Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      for (final (idx, token, blob) in attachments)
                        InputChip(
                          key: Key('composer_attachment_chip_${blob.sha256}'),
                          label: Text('$token ${blob.name}'),
                          onDeleted: _draft.sending
                              ? null
                              : () {
                                  setState(() {
                                    _draft.removeAttachmentAt(idx);
                                  });
                                },
                          deleteButtonTooltipMessage: '첨부 삭제',
                        ),
                      if (_draft.uploading)
                        const Padding(
                          padding: EdgeInsets.symmetric(horizontal: 6),
                          child: SizedBox(
                            width: 16,
                            height: 16,
                            child: CircularProgressIndicator(strokeWidth: 2),
                          ),
                        ),
                    ],
                  ),
                ),
              Row(
                crossAxisAlignment: CrossAxisAlignment.end,
                children: [
                  IconButton(
                    key: const Key('composer_attach_button'),
                    tooltip: '파일 첨부',
                    onPressed:
                        (_draft.sending || _draft.uploading || _dictating)
                        ? null
                        : _openAttachmentSheet,
                    icon: const Icon(Icons.attach_file),
                  ),
                  IconButton(
                    key: const Key('composer_mic_button'),
                    tooltip: _dictating ? '음성 입력 멈추기' : '음성 입력',
                    onPressed: (_draft.sending || _draft.uploading)
                        ? null
                        : _toggleDictation,
                    icon: Icon(
                      _dictating ? Icons.stop_circle : Icons.mic_none,
                      color: _dictating ? scheme.error : null,
                    ),
                  ),
                  if (voiceCtrl != null)
                    ListenableBuilder(
                      listenable: voiceCtrl,
                      builder: (context, _) {
                        final active = voiceCtrl.isActive;
                        return IconButton(
                          key: const Key('composer_voice_mode_button'),
                          tooltip: active ? '음성 대화 끝내기' : '대화 모드',
                          onPressed: _draft.sending
                              ? null
                              : widget.onToggleVoiceConversation,
                          icon: Icon(
                            active
                                ? Icons.record_voice_over
                                : Icons.headset_mic_outlined,
                            color: active ? scheme.primary : null,
                          ),
                        );
                      },
                    ),
                  Expanded(
                    child: TextField(
                      key: const Key('composer_text_field'),
                      controller: _textController,
                      enabled: !_draft.sending && !_dictating,
                      minLines: 1,
                      maxLines: 5,
                      textInputAction: TextInputAction.newline,
                      onChanged: (val) {
                        setState(() {
                          _draft.updateTextFromKeyboard(val);
                        });
                      },
                      decoration: InputDecoration(
                        hintText:
                            (_draft.thread ?? widget.thread) == null
                            ? '새 메시지 입력'
                            : '답장 입력',
                        isDense: true,
                        contentPadding: const EdgeInsets.symmetric(
                          horizontal: 12,
                          vertical: 10,
                        ),
                        filled: true,
                        fillColor: scheme.surfaceContainerHighest.withValues(
                          alpha: 0.45,
                        ),
                        border: OutlineInputBorder(
                          borderRadius: BorderRadius.circular(18),
                          borderSide: BorderSide.none,
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(width: 4),
                  IconButton.filled(
                    key: const Key('composer_send_button'),
                    tooltip: '보내기',
                    onPressed: canSend ? _handleSend : null,
                    icon: _draft.sending
                        ? SizedBox(
                            width: 18,
                            height: 18,
                            child: CircularProgressIndicator(
                              strokeWidth: 2,
                              color: scheme.onPrimary,
                            ),
                          )
                        : const Icon(Icons.arrow_upward),
                  ),
                ],
              ),
            ],
          ),
        ),
      ],
    );
  }
}

class ComposerScope extends InheritedWidget {
  const ComposerScope({
    super.key,
    required this.apiClient,
    required super.child,
  });

  final BridgeApiClient apiClient;

  static ComposerScope? maybeOf(BuildContext context) {
    return context.dependOnInheritedWidgetOfExactType<ComposerScope>();
  }

  @override
  bool updateShouldNotify(ComposerScope oldWidget) =>
      !identical(oldWidget.apiClient, apiClient);
}
