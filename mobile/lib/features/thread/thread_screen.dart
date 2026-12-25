// allow: SIZE_OK — cohesive ThreadScreen owning live message updates, markSeen, attachment opening, and bottom composer
import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/events.dart';
import '../../core/pairing_state.dart';
import '../composer/composer.dart';
import '../threads/thread_widgets.dart';
import 'attachment_opener.dart';
import 'message_widgets.dart';

class ThreadScreen extends StatefulWidget {
  const ThreadScreen({
    super.key,
    required this.apiClient,
    required this.space,
    this.spaceName,
    this.threadId,
    this.initialTitle,
    this.attachmentOpener = const PlatformAttachmentOpener(),
    this.composerBuilder,
    this.onSpeakMessage,
    this.speakingMessageId,
    this.headerActions,
    this.onMessagesChanged,
  });

  final BridgeApiClient apiClient;
  final String space;
  final String? spaceName;
  final String? threadId;
  final String? initialTitle;
  final AttachmentOpener attachmentOpener;
  final Widget Function({
    required String space,
    String? thread,
    required void Function(String threadId) onSent,
  })? composerBuilder;
  final void Function(ChatMessage message)? onSpeakMessage;
  final String? speakingMessageId;
  final List<Widget>? headerActions;
  final void Function(List<ChatMessage> messages)? onMessagesChanged;

  @override
  State<ThreadScreen> createState() => ThreadScreenState();
}

class ThreadScreenState extends State<ThreadScreen> {
  final ScrollController _scrollController = ScrollController();
  StreamSubscription<BridgeEvent>? _eventsSub;

  String? _activeThreadId;
  ChatThread? _thread;
  List<ChatMessage> _messages = const <ChatMessage>[];
  bool _loading = false;
  String? _errorMessage;
  int _revision = 0;

  /// The thread this screen shows, including one created after it opened.
  String? get activeThreadId => _activeThreadId;

  @override
  void initState() {
    super.initState();
    _activeThreadId = widget.threadId;
    _eventsSub = widget.apiClient.events.listen(_handleEvent);
    if (_activeThreadId != null) {
      unawaited(_loadThread(markSeen: true));
    }
  }

  @override
  void dispose() {
    unawaited(_eventsSub?.cancel());
    _scrollController.dispose();
    super.dispose();
  }

  void _handleEvent(BridgeEvent event) {
    final threadId = _activeThreadId;
    if (threadId == null) return;
    if (event.type == 'resync') {
      unawaited(_loadThread(silent: true, markSeen: true));
      return;
    }
    if ((event.type == 'thread.changed' || event.type == 'thread.done') &&
        (event.app == null || event.app == doriDockAppId) &&
        (event.space == null || event.space == widget.space)) {
      final rawThread = event.payload['thread'];
      if (rawThread is Map && rawThread['id'] != null) {
        if (rawThread['id'] != threadId) return;
      }
      unawaited(
        _loadThread(
          silent: true,
          markSeen: event.type == 'thread.done',
        ),
      );
    }
  }

  Future<void> _loadThread({
    bool silent = false,
    bool markSeen = false,
  }) async {
    final threadId = _activeThreadId;
    if (threadId == null) return;
    final rev = ++_revision;
    if (!silent && mounted) {
      setState(() {
        _loading = true;
        _errorMessage = null;
      });
    }

    try {
      final res = await widget.apiClient.callApp(
        doriDockAppId,
        'threads.get',
        <String, dynamic>{
          'space': widget.space,
          'thread': threadId,
        },
      );
      if (!mounted || rev != _revision) return;
      final detail = ChatThreadDetail.fromJson(res);
      final previousCount = _messages.length;
      setState(() {
        _thread = detail.thread;
        _messages = detail.messages;
        _loading = false;
        _errorMessage = null;
      });
      widget.onMessagesChanged?.call(detail.messages);
      if (detail.messages.length != previousCount) {
        _scrollToBottomSoon();
      }
      if (markSeen) {
        unawaited(_markSeen(threadId));
      }
    } on BridgeApiException catch (e) {
      if (!mounted || rev != _revision) return;
      setState(() {
        _loading = false;
        _errorMessage = e.koreanMessage;
      });
    } on BridgeNetworkException catch (e) {
      if (!mounted || rev != _revision) return;
      setState(() {
        _loading = false;
        _errorMessage = e.koreanMessage;
      });
    } on Object {
      if (!mounted || rev != _revision) return;
      setState(() {
        _loading = false;
        _errorMessage = '대화를 불러오지 못했습니다.';
      });
    }
  }

  Future<void> _markSeen(String threadId) async {
    try {
      await widget.apiClient.callApp(
        doriDockAppId,
        'threads.markSeen',
        <String, dynamic>{
          'space': widget.space,
          'thread': threadId,
        },
      );
    } on Object {
      // Non-fatal: thread messages remain visible even if markSeen fails transiently.
    }
  }

  void _scrollToBottomSoon() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !_scrollController.hasClients) return;
      final target = _scrollController.position.maxScrollExtent;
      _scrollController.jumpTo(target);
    });
  }

  Future<void> _handleOpenBlob(BlobMetadata blob) async {
    try {
      final file = await widget.apiClient.downloadBlobToCache(blob);
      await widget.attachmentOpener.openFile(file, mimeType: blob.mime);
    } on BridgeApiException catch (e) {
      _showSnack(e.koreanMessage);
    } on BridgeNetworkException catch (e) {
      _showSnack(e.koreanMessage);
    } on Object {
      _showSnack('파일을 열지 못했습니다.');
    }
  }

  Future<void> _handleOpenUrl(String rawUrl) async {
    final uri = Uri.tryParse(rawUrl);
    if (uri == null) {
      _showSnack('올바르지 않은 링크입니다.');
      return;
    }
    try {
      final ok = await widget.attachmentOpener.openUrl(uri);
      if (!ok) {
        _showSnack('링크를 열지 못했습니다.');
      }
    } on Object {
      _showSnack('링크를 열지 못했습니다.');
    }
  }

  void _showSnack(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(content: Text(message)),
    );
  }

  void reloadThreadForSent(String threadId) {
    _handleSent(threadId);
  }

  void _handleSent(String threadId) {
    final wasNew = _activeThreadId == null;
    if (_activeThreadId != threadId) {
      setState(() {
        _activeThreadId = threadId;
      });
    }
    unawaited(_loadThread(silent: !wasNew, markSeen: true));
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final titleText =
        _thread?.displayTitle ??
        widget.initialTitle ??
        (_activeThreadId == null ? '새 대화' : '대화');
    final composerBuilder = widget.composerBuilder;

    return Scaffold(
      appBar: AppBar(
        title: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              titleText,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: theme.textTheme.titleMedium?.copyWith(
                fontWeight: FontWeight.w600,
              ),
            ),
            if (widget.spaceName != null &&
                widget.spaceName!.trim().isNotEmpty)
              Text(
                widget.spaceName!,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: theme.textTheme.labelSmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
          ],
        ),
        actions: [
          if (_thread != null)
            Padding(
              padding: const EdgeInsets.only(right: 8),
              child: ThreadStatusChip(status: _thread!.status),
            ),
          if (widget.headerActions != null) ...widget.headerActions!,
        ],
      ),
      body: SafeArea(
        child: Column(
          children: [
            Expanded(child: _buildMessagesArea(theme)),
            if (composerBuilder != null)
              composerBuilder(
                space: widget.space,
                thread: _activeThreadId,
                onSent: _handleSent,
              )
            else
              Composer(
                space: widget.space,
                thread: _activeThreadId,
                onSent: _handleSent,
                apiClient: widget.apiClient,
              ),
          ],
        ),
      ),
    );
  }

  Widget _buildMessagesArea(ThemeData theme) {
    if (_activeThreadId == null) {
      final doriLabel = widget.spaceName ?? 'Dori';
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                Icons.chat_bubble_outline,
                size: 40,
                color: theme.colorScheme.primary,
              ),
              const SizedBox(height: 12),
              Text(
                '$doriLabel에게 무엇이든 물어보세요',
                style: theme.textTheme.titleMedium,
                textAlign: TextAlign.center,
              ),
              const SizedBox(height: 6),
              Text(
                '아래 입력창에서 텍스트나 음성, 파일로 새 대화를 시작할 수 있습니다.',
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
                textAlign: TextAlign.center,
              ),
            ],
          ),
        ),
      );
    }

    if (_loading && _messages.isEmpty) {
      return const Center(child: CircularProgressIndicator());
    }

    if (_errorMessage != null && _messages.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                _errorMessage!,
                textAlign: TextAlign.center,
                style: theme.textTheme.bodyMedium,
              ),
              const SizedBox(height: 16),
              OutlinedButton(
                onPressed: () => _loadThread(markSeen: true),
                child: const Text('다시 시도'),
              ),
            ],
          ),
        ),
      );
    }

    if (_messages.isEmpty) {
      return RefreshIndicator(
        onRefresh: () => _loadThread(markSeen: true),
        child: ListView(
          children: const [
            SizedBox(height: 120),
            Center(child: Text('아직 메시지가 없습니다.')),
          ],
        ),
      );
    }

    return RefreshIndicator(
      onRefresh: () => _loadThread(markSeen: true),
      child: ListView.separated(
        controller: _scrollController,
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 16),
        itemCount: _messages.length,
        separatorBuilder: (_, _) => const SizedBox(height: 14),
        itemBuilder: (context, index) {
          final msg = _messages[index];
          final speakCallback = widget.onSpeakMessage;
          return MessageRowWidget(
            message: msg,
            apiClient: widget.apiClient,
            onOpenBlob: _handleOpenBlob,
            onOpenUrl: _handleOpenUrl,
            onSpeakReply: speakCallback != null
                ? () => speakCallback(msg)
                : null,
            isSpeaking: widget.speakingMessageId == msg.id,
          );
        },
      ),
    );
  }
}
