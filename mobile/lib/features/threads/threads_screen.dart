// allow: SIZE_OK — cohesive ThreadsScreen stateful widget owning Dori switcher, search query, section grouping, and live refresh
import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/composer_stub.dart';
import '../../core/events.dart';
import 'thread_widgets.dart';

typedef OpenThreadCallback =
    Future<void> Function(
      BuildContext context, {
      required String space,
      required String spaceName,
      String? threadId,
      String? initialTitle,
    });

class ThreadsScreen extends StatefulWidget {
  const ThreadsScreen({
    super.key,
    required this.apiClient,
    this.onOpenThread,
    this.composerBuilder,
  });

  final BridgeApiClient apiClient;
  final OpenThreadCallback? onOpenThread;
  final Widget Function({
    required String space,
    String? thread,
    required void Function(String threadId) onSent,
  })? composerBuilder;

  @override
  State<ThreadsScreen> createState() => _ThreadsScreenState();
}

class _ThreadsScreenState extends State<ThreadsScreen> {
  final TextEditingController _searchController = TextEditingController();
  StreamSubscription<BridgeEvent>? _eventsSub;
  Timer? _searchDebounce;

  List<ChatSpace> _spaces = const <ChatSpace>[];
  String? _selectedSpaceId;
  List<ChatThread>? _threads;
  String? _errorMessage;
  bool _loading = true;
  String _appliedQuery = '';
  int _spaceRevision = 0;
  int _threadsRevision = 0;

  ChatSpace? get _selectedSpace {
    final id = _selectedSpaceId;
    if (id == null) return null;
    for (final space in _spaces) {
      if (space.id == id) return space;
    }
    return _spaces.isNotEmpty ? _spaces.first : null;
  }

  @override
  void initState() {
    super.initState();
    _eventsSub = widget.apiClient.events.listen(_handleEvent);
    unawaited(_loadSpacesAndThreads());
  }

  @override
  void dispose() {
    _searchDebounce?.cancel();
    unawaited(_eventsSub?.cancel());
    _searchController.dispose();
    super.dispose();
  }

  void _handleEvent(BridgeEvent event) {
    if (event.type == 'resync') {
      unawaited(_loadSpacesAndThreads(silent: true));
      return;
    }
    if ((event.type == 'thread.changed' || event.type == 'thread.done') &&
        (event.app == null || event.app == doriDockAppId)) {
      if (event.space == null || event.space == _selectedSpaceId) {
        unawaited(_loadThreads(silent: true));
      }
    }
  }

  Future<void> _loadSpacesAndThreads({bool silent = false}) async {
    final rev = ++_spaceRevision;
    if (!silent && mounted) {
      setState(() {
        _loading = true;
        _errorMessage = null;
      });
    }

    try {
      final res = await widget.apiClient.callApp(
        doriDockAppId,
        'spaces.list',
        const <String, dynamic>{},
      );
      if (!mounted || rev != _spaceRevision) return;
      final rawSpaces = res['spaces'] as List<dynamic>? ?? const <dynamic>[];
      final spaces = rawSpaces
          .map(
            (item) =>
                ChatSpace.fromJson(Map<String, dynamic>.from(item as Map)),
          )
          .toList();

      String? chosenId;
      final savedId = widget.apiClient.settingsStore.loadSelectedSpace();
      if (savedId != null && spaces.any((s) => s.id == savedId)) {
        chosenId = savedId;
      } else if (_selectedSpaceId != null &&
          spaces.any((s) => s.id == _selectedSpaceId)) {
        chosenId = _selectedSpaceId;
      } else {
        for (final space in spaces) {
          if (space.selected) {
            chosenId = space.id;
            break;
          }
        }
        chosenId ??= spaces.isNotEmpty ? spaces.first.id : null;
      }

      if (chosenId != null) {
        unawaited(widget.apiClient.settingsStore.saveSelectedSpace(chosenId));
      }

      setState(() {
        _spaces = spaces;
        _selectedSpaceId = chosenId;
      });

      if (chosenId == null) {
        setState(() {
          _threads = const <ChatThread>[];
          _loading = false;
        });
        return;
      }
      await _loadThreads(silent: silent);
    } on BridgeApiException catch (e) {
      if (!mounted || rev != _spaceRevision) return;
      setState(() {
        _loading = false;
        _errorMessage = e.koreanMessage;
      });
    } on BridgeNetworkException catch (e) {
      if (!mounted || rev != _spaceRevision) return;
      setState(() {
        _loading = false;
        _errorMessage = e.koreanMessage;
      });
    } on Object {
      if (!mounted || rev != _spaceRevision) return;
      setState(() {
        _loading = false;
        _errorMessage = '대화 목록을 불러오지 못했습니다.';
      });
    }
  }

  Future<void> _loadThreads({bool silent = false}) async {
    final spaceId = _selectedSpaceId;
    if (spaceId == null) return;
    final rev = ++_threadsRevision;
    if (!silent && mounted) {
      setState(() {
        _loading = true;
        _errorMessage = null;
      });
    }

    try {
      final query = _appliedQuery.trim();
      final params = <String, dynamic>{
        'space': spaceId,
        if (query.isNotEmpty) 'query': query,
      };
      final res = await widget.apiClient.callApp(
        doriDockAppId,
        'threads.list',
        params,
      );
      if (!mounted || rev != _threadsRevision || spaceId != _selectedSpaceId) {
        return;
      }
      final rawThreads = res['threads'] as List<dynamic>? ?? const <dynamic>[];
      final threads = rawThreads
          .map(
            (item) =>
                ChatThread.fromJson(Map<String, dynamic>.from(item as Map)),
          )
          .toList();
      setState(() {
        _threads = threads;
        _loading = false;
        _errorMessage = null;
      });
    } on BridgeApiException catch (e) {
      if (!mounted || rev != _threadsRevision) return;
      setState(() {
        _loading = false;
        _errorMessage = e.koreanMessage;
      });
    } on BridgeNetworkException catch (e) {
      if (!mounted || rev != _threadsRevision) return;
      setState(() {
        _loading = false;
        _errorMessage = e.koreanMessage;
      });
    } on Object {
      if (!mounted || rev != _threadsRevision) return;
      setState(() {
        _loading = false;
        _errorMessage = '대화 목록을 불러오지 못했습니다.';
      });
    }
  }

  Future<void> _selectSpace(String spaceId) async {
    if (spaceId == _selectedSpaceId) return;
    await widget.apiClient.settingsStore.saveSelectedSpace(spaceId);
    if (!mounted) return;
    setState(() {
      _selectedSpaceId = spaceId;
      _threads = null;
      _loading = true;
      _errorMessage = null;
    });
    await _loadThreads();
  }

  void _onSearchChanged(String raw) {
    setState(() {});
    _searchDebounce?.cancel();
    _searchDebounce = Timer(const Duration(milliseconds: 200), () {
      if (!mounted) return;
      _appliedQuery = raw;
      unawaited(_loadThreads(silent: true));
    });
  }

  void _clearSearch() {
    _searchDebounce?.cancel();
    _searchController.clear();
    setState(() {
      _appliedQuery = '';
    });
    unawaited(_loadThreads(silent: true));
  }

  Future<void> _openThread(ChatThread? thread) async {
    final space = _selectedSpace;
    if (space == null) return;
    final opener = widget.onOpenThread;
    if (opener != null) {
      await opener(
        context,
        space: space.id,
        spaceName: space.name,
        threadId: thread?.id,
        initialTitle: thread?.displayTitle,
      );
      if (mounted) {
        await _loadThreads(silent: true);
      }
      return;
    }

    await Navigator.of(context).push<void>(
      MaterialPageRoute<void>(
        builder: (sheetContext) => _NewConversationFallbackScreen(
          space: space,
          composerBuilder: widget.composerBuilder,
          onSent: (threadId) {
            Navigator.of(sheetContext).pop();
          },
        ),
      ),
    );
    if (mounted) {
      await _loadThreads(silent: true);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final selectedSpace = _selectedSpace;
    final macName = widget.apiClient.pairing?.macName ?? 'Mac';

    return Scaffold(
      appBar: AppBar(
        title: _buildSpaceTitle(theme, selectedSpace, macName),
        actions: [
          IconButton(
            tooltip: '연결된 기기',
            onPressed: () => Navigator.of(context).pushNamed('/devices'),
            icon: const Icon(Icons.devices),
          ),
          IconButton(
            tooltip: '설정',
            onPressed: () => Navigator.of(context).pushNamed('/settings'),
            icon: const Icon(Icons.settings),
          ),
        ],
      ),
      body: SafeArea(
        child: Column(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
              child: TextField(
                key: const Key('threads_search_field'),
                controller: _searchController,
                onChanged: _onSearchChanged,
                textInputAction: TextInputAction.search,
                onSubmitted: (value) {
                  _searchDebounce?.cancel();
                  _appliedQuery = value;
                  unawaited(_loadThreads());
                },
                decoration: InputDecoration(
                  hintText: '대화 검색',
                  prefixIcon: const Icon(Icons.search),
                  suffixIcon: _searchController.text.isNotEmpty
                      ? IconButton(
                          tooltip: '검색어 지우기',
                          onPressed: _clearSearch,
                          icon: const Icon(Icons.clear),
                        )
                      : null,
                  isDense: true,
                  filled: true,
                  fillColor: theme.colorScheme.surfaceContainerHighest
                      .withValues(alpha: 0.45),
                  border: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(12),
                    borderSide: BorderSide.none,
                  ),
                ),
              ),
            ),
            Expanded(child: _buildThreadsBody(theme, selectedSpace)),
          ],
        ),
      ),
      floatingActionButton: selectedSpace == null
          ? null
          : FloatingActionButton.extended(
              key: const Key('threads_new_conversation_button'),
              onPressed: () => _openThread(null),
              icon: const Icon(Icons.edit_outlined),
              label: const Text('새 대화'),
            ),
    );
  }

  Widget _buildSpaceTitle(
    ThemeData theme,
    ChatSpace? selected,
    String fallbackTitle,
  ) {
    if (_spaces.isEmpty || selected == null) {
      return Text(fallbackTitle);
    }
    if (_spaces.length == 1) {
      return Text(selected.name);
    }
    return PopupMenuButton<String>(
      key: const Key('dori_space_switcher'),
      tooltip: 'Dori 전환',
      onSelected: _selectSpace,
      itemBuilder: (context) => [
        for (final space in _spaces)
          PopupMenuItem<String>(
            key: Key('dori_space_item_${space.id}'),
            value: space.id,
            child: Row(
              children: [
                Icon(
                  space.id == selected.id ? Icons.check : null,
                  size: 18,
                  color: theme.colorScheme.primary,
                ),
                const SizedBox(width: 8),
                Text(space.name),
              ],
            ),
          ),
      ],
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: 6, horizontal: 4),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Flexible(
              child: Text(
                selected.name,
                overflow: TextOverflow.ellipsis,
                style: theme.textTheme.titleLarge,
              ),
            ),
            const SizedBox(width: 4),
            Icon(
              Icons.unfold_more,
              size: 20,
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildThreadsBody(ThemeData theme, ChatSpace? selectedSpace) {
    if (_loading && _threads == null) {
      return const Center(child: CircularProgressIndicator());
    }
    if (_errorMessage != null && _threads == null) {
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
                onPressed: _loadSpacesAndThreads,
                child: const Text('다시 시도'),
              ),
            ],
          ),
        ),
      );
    }

    if (selectedSpace == null) {
      return RefreshIndicator(
        onRefresh: _loadSpacesAndThreads,
        child: ListView(
          children: const [
            SizedBox(height: 120),
            Center(
              child: Padding(
                padding: EdgeInsets.symmetric(horizontal: 24),
                child: Text(
                  '등록된 Dori가 없습니다. Mac의 dori-dock 설정에서 프로필을 추가해 주세요.',
                  textAlign: TextAlign.center,
                ),
              ),
            ),
          ],
        ),
      );
    }

    final list = _threads ?? const <ChatThread>[];
    if (list.isEmpty) {
      final hasQuery = _appliedQuery.trim().isNotEmpty;
      return RefreshIndicator(
        onRefresh: _loadSpacesAndThreads,
        child: ListView(
          children: [
            const SizedBox(height: 120),
            Center(
              child: Text(
                hasQuery ? '검색 결과가 없습니다.' : '아직 대화가 없습니다.',
                style: theme.textTheme.bodyMedium?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
            ),
          ],
        ),
      );
    }

    final working = list
        .where((t) => t.status == ChatThreadStatus.working)
        .toList();
    final waiting = list
        .where((t) => t.status == ChatThreadStatus.waiting)
        .toList();
    final done = list.where((t) => t.status == ChatThreadStatus.done).toList();

    final sections = <(String, String, List<ChatThread>)>[
      if (working.isNotEmpty) ('working', '진행 중', working),
      if (waiting.isNotEmpty) ('waiting', '대기', waiting),
      if (done.isNotEmpty) ('done', '완료', done),
    ];

    return RefreshIndicator(
      onRefresh: _loadSpacesAndThreads,
      child: ListView(
        padding: const EdgeInsets.fromLTRB(16, 4, 16, 88),
        children: [
          for (var s = 0; s < sections.length; s++) ...[
            if (s > 0) const SizedBox(height: 18),
            Padding(
              key: Key('threads_section_${sections[s].$1}'),
              padding: const EdgeInsets.only(left: 4, bottom: 8),
              child: Text(
                '${sections[s].$2} (${sections[s].$3.length})',
                style: theme.textTheme.titleSmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
            for (var i = 0; i < sections[s].$3.length; i++) ...[
              if (i > 0) const SizedBox(height: 8),
              ThreadRowTile(
                thread: sections[s].$3[i],
                onTap: () => _openThread(sections[s].$3[i]),
              ),
            ],
          ],
        ],
      ),
    );
  }
}

class _NewConversationFallbackScreen extends StatelessWidget {
  const _NewConversationFallbackScreen({
    required this.space,
    required this.onSent,
    this.composerBuilder,
  });

  final ChatSpace space;
  final void Function(String threadId) onSent;
  final Widget Function({
    required String space,
    String? thread,
    required void Function(String threadId) onSent,
  })? composerBuilder;

  @override
  Widget build(BuildContext context) {
    final builder = composerBuilder;
    return Scaffold(
      appBar: AppBar(title: const Text('새 대화')),
      body: SafeArea(
        child: Column(
          children: [
            const Expanded(
              child: Center(child: Text('새 메시지를 입력해 대화를 시작해 보세요.')),
            ),
            if (builder != null)
              builder(space: space.id, thread: null, onSent: onSent)
            else
              Composer(
                space: space.id,
                onSent: onSent,
              ),
          ],
        ),
      ),
    );
  }
}
