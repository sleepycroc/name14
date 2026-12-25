import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/pairing_state.dart';
import '../composer/attachment_picker.dart';
import '../composer/composer.dart';
import '../thread/attachment_opener.dart';
import '../thread/thread_screen.dart';
import 'speech_engine.dart';
import 'voice_conversation_controller.dart';

class VoiceThreadSessionScreen extends StatefulWidget {
  const VoiceThreadSessionScreen({
    super.key,
    required this.apiClient,
    required this.space,
    this.spaceName,
    this.threadId,
    this.initialTitle,
    this.attachmentOpener = const PlatformAttachmentOpener(),
    this.speechInput,
    this.speechOutput,
    this.filePicker,
    this.initialAttachments = const <BlobMetadata>[],
    this.autoStartVoiceConversation = false,
  });

  final BridgeApiClient apiClient;
  final String space;
  final String? spaceName;
  final String? threadId;
  final String? initialTitle;
  final AttachmentOpener attachmentOpener;
  final SpeechInput? speechInput;
  final SpeechOutput? speechOutput;
  final ComposerFilePicker? filePicker;
  final List<BlobMetadata> initialAttachments;
  final bool autoStartVoiceConversation;

  @override
  State<VoiceThreadSessionScreen> createState() =>
      _VoiceThreadSessionScreenState();
}

class _VoiceThreadSessionScreenState extends State<VoiceThreadSessionScreen> {
  final GlobalKey<ThreadScreenState> _threadKey =
      GlobalKey<ThreadScreenState>();

  late final SpeechInput _speechInput;
  late final SpeechOutput _speechOutput;
  late final VoiceConversationController _voiceController;
  String? _manualSpeakingMessageId;
  List<ChatMessage> _latestMessages = const <ChatMessage>[];

  @override
  void initState() {
    super.initState();
    _speechInput = widget.speechInput ?? PlatformSpeechInput();
    _speechOutput = widget.speechOutput ?? PlatformSpeechOutput();
    _voiceController = VoiceConversationController(
      speechInput: _speechInput,
      speechOutput: _speechOutput,
      sendVoiceMessage: _sendVoiceMessage,
    );

    if (widget.autoStartVoiceConversation) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        unawaited(_toggleVoiceConversation());
      });
    }
  }

  @override
  void dispose() {
    _voiceController.dispose();
    super.dispose();
  }

  Future<ChatSendResult> _sendVoiceMessage({
    required String text,
    required String? threadId,
    required String idempotencyKey,
  }) async {
    final raw = await widget.apiClient.callApp(
      doriDockAppId,
      'threads.send',
      <String, dynamic>{
        'space': widget.space,
        'thread': ?threadId,
        'text': text,
        'source': 'voice',
        'attachments': const <String>[],
        'idempotencyKey': idempotencyKey,
      },
    );
    final res = ChatSendResult.fromJson(raw);
    _threadKey.currentState?.reloadThreadForSent(res.threadId);
    return res;
  }

  Future<void> _toggleVoiceConversation() async {
    if (_manualSpeakingMessageId != null) {
      await _speechOutput.stop();
      setState(() {
        _manualSpeakingMessageId = null;
      });
    }
    if (_voiceController.isActive) {
      await _voiceController.endConversation();
      return;
    }
    final settings = widget.apiClient.settingsStore.load();
    await _voiceController.start(
      threadId: widget.threadId,
      localeId: settings.speechLocale,
      autoSend: settings.autoSendOnSpeechPause,
      readRepliesAloud: settings.readRepliesAloud,
      existingMessages: _latestMessages,
    );
  }

  Future<void> _handleManualSpeak(ChatMessage message) async {
    if (_voiceController.isActive) {
      await _voiceController.endConversation();
    }
    if (_manualSpeakingMessageId == message.id) {
      await _speechOutput.stop();
      if (mounted) {
        setState(() {
          _manualSpeakingMessageId = null;
        });
      }
      return;
    }
    final locale = widget.apiClient.settingsStore.load().speechLocale;
    setState(() {
      _manualSpeakingMessageId = message.id;
    });
    await _speechOutput.speak(
      text: message.plainText,
      localeId: locale,
      onComplete: () {
        if (mounted && _manualSpeakingMessageId == message.id) {
          setState(() {
            _manualSpeakingMessageId = null;
          });
        }
      },
      onError: (koreanError) {
        if (!mounted) return;
        if (_manualSpeakingMessageId == message.id) {
          setState(() {
            _manualSpeakingMessageId = null;
          });
        }
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text(koreanError)),
        );
      },
    );
  }

  void _handleMessagesChanged(List<ChatMessage> messages) {
    _latestMessages = messages;
    unawaited(_voiceController.onMessagesUpdated(messages));
  }

  @override
  Widget build(BuildContext context) {
    return ComposerScope(
      apiClient: widget.apiClient,
      child: ThreadScreen(
        key: _threadKey,
        apiClient: widget.apiClient,
        space: widget.space,
        spaceName: widget.spaceName,
        threadId: widget.threadId,
        initialTitle: widget.initialTitle,
        attachmentOpener: widget.attachmentOpener,
        onSpeakMessage: _handleManualSpeak,
        speakingMessageId: _manualSpeakingMessageId,
        onMessagesChanged: _handleMessagesChanged,
        headerActions: [
          ListenableBuilder(
            listenable: _voiceController,
            builder: (context, _) {
              final active = _voiceController.isActive;
              return Padding(
                padding: const EdgeInsets.only(right: 6),
                child: TextButton.icon(
                  key: const Key('thread_header_voice_button'),
                  onPressed: _toggleVoiceConversation,
                  icon: Icon(
                    active
                        ? Icons.record_voice_over
                        : Icons.headset_mic_outlined,
                    size: 18,
                  ),
                  label: Text(active ? '대화 중' : '대화'),
                ),
              );
            },
          ),
        ],
        composerBuilder: ({
          required String space,
          String? thread,
          required void Function(String threadId) onSent,
        }) {
          return Composer(
            space: space,
            thread: thread,
            onSent: onSent,
            apiClient: widget.apiClient,
            filePicker: widget.filePicker,
            speechInput: _speechInput,
            voiceController: _voiceController,
            initialAttachments: widget.initialAttachments,
          );
        },
      ),
    );
  }
}
