// allow: SIZE_OK — cohesive ThreadScreen owning live message updates, markSeen, attachment opening, and bottom composer
import 'dart:async';
import 'dart:math';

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
  static const double _autoLoadExtent = 300;

  final ScrollController _scrollController = ScrollController();
  final Key _latestPageKey = UniqueKey();
  StreamSubscription<BridgeEvent>? _eventsSub;

  String? _activeThreadId;
  ChatThread? _thread;
  List<ChatMessage> _messages = const <ChatMessage>[];

  /// How many of [_messages] came from older pages. They grow upward from the
  /// first message after them, so loading them does not move what is on screen.
  int _olderCount = 0;
  String? _olderCursor;
  bool _loadingOlder = false;
  String? _olderError;
  bool _scrollAfterLoad = true;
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
      final following = _olderCount == 0 || _isNearBottom;
      setState(() {
        _thread = detail.thread;
        _showLatestPage(detail);
        _loading = false;
        _errorMessage = null;
      });
      widget.onMessagesChanged?.call(detail.messages);
      if (_scrollAfterLoad ||
          following && _messages.length != previousCount) {
        _scrollAfterLoad = false;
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

  /// Replaces the messages that the latest page covers and keeps older ones.
  void _showLatestPage(ChatThreadDetail latest) {
    final covered = latest.messages.isEmpty
        ? -1
        : _messages.indexWhere((m) => m.id == latest.messages.first.id);
    if (covered > 0) {
      _messages = <ChatMessage>[
        ..._messages.take(covered),
        ...latest.messages,
      ];
      _olderCount = min(_olderCount, covered);
      return;
    }
    // Nothing older is loaded, or a gap separates it from this page.
    _messages = latest.messages;
    _olderCount = 0;
    _olderCursor = latest.olderCursor;
    _olderError = null;
  }

  Future<void> _loadOlder() async {
    final threadId = _activeThreadId;
    final cursor = _olderCursor;
    if (threadId == null || cursor == null || _loadingOlder) return;
    setState(() {
      _loadingOlder = true;
      _olderError = null;
    });
    ChatThreadDetail? page;
    String? error;
    try {
      page = ChatThreadDetail.fromJson(
        await widget.apiClient.callApp(
          doriDockAppId,
          'threads.get',
          <String, dynamic>{
            'space': widget.space,
            'thread': threadId,
            'before': cursor,
          },
        ),
      );
    } on BridgeApiException catch (e) {
      error = e.koreanMessage;
    } on BridgeNetworkException catch (e) {
      error = e.koreanMessage;
    } on Object {
      error = '이전 메시지를 불러오지 못했습니다.';
    }
    if (!mounted) return;
    setState(() {
      _loadingOlder = false;
      // A refresh can have replaced the messages this page belongs before.
      if (cursor != _olderCursor) return;
      _olderError = error;
      if (page == null) return;
      _messages = <ChatMessage>[...page.messages, ..._messages];
      _olderCount += page.messages.length;
      _olderCursor = page.olderCursor;
    });
  }

  bool _handleScroll(ScrollUpdateNotification notification) {
    if (notification.depth == 0 &&
        notification.metrics.extentBefore < _autoLoadExtent &&
        _olderError == null) {
      unawaited(_loadOlder());
    }
    return false;
  }

  bool get _isNearBottom =>
      _scrollController.hasClients &&
      _scrollController.position.extentAfter < _autoLoadExtent;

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
      final position = _scrollController.position;
      if (position.pixels >= position.maxScrollExtent) return;
      _scrollController.jumpTo(position.maxScrollExtent);
      // The extent is an estimate until the last message is laid out.
      _scrollToBottomSoon();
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
    _scrollAfterLoad = true;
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
      child: NotificationListener<ScrollUpdateNotification>(
        onNotification: _handleScroll,
        child: CustomScrollView(
          controller: _scrollController,
          center: _latestPageKey,
          slivers: [
            if (_olderCursor != null)
              SliverToBoxAdapter(child: _buildOlderHeader(theme)),
            // Slivers before the center lay out upward, nearest message first.
            SliverPadding(
              padding: const EdgeInsets.symmetric(horizontal: 16),
              sliver: SliverList.builder(
                itemCount: _olderCount,
                itemBuilder: (context, index) => Padding(
                  padding: const EdgeInsets.only(top: 14),
                  child: _buildMessage(_messages[_olderCount - 1 - index]),
                ),
              ),
            ),
            SliverPadding(
              key: _latestPageKey,
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 16),
              sliver: SliverList.separated(
                itemCount: _messages.length - _olderCount,
                separatorBuilder: (_, _) => const SizedBox(height: 14),
                itemBuilder: (context, index) =>
                    _buildMessage(_messages[_olderCount + index]),
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildMessage(ChatMessage message) {
    final speakCallback = widget.onSpeakMessage;
    return MessageRowWidget(
      message: message,
      apiClient: widget.apiClient,
      onOpenBlob: _handleOpenBlob,
      onOpenUrl: _handleOpenUrl,
      onSpeakReply: speakCallback != null ? () => speakCallback(message) : null,
      isSpeaking: widget.speakingMessageId == message.id,
    );
  }

  Widget _buildOlderHeader(ThemeData theme) {
    final error = _olderError;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
      child: Column(
        children: [
          if (error != null)
            Text(
              error,
              textAlign: TextAlign.center,
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.error,
              ),
            ),
          TextButton(
            key: const Key('thread_load_older_button'),
            onPressed: _loadingOlder ? null : _loadOlder,
            child: Text(
              _loadingOlder ? '이전 메시지를 불러오는 중…' : '이전 메시지 불러오기',
            ),
          ),
        ],
      ),
    );
  }
}
