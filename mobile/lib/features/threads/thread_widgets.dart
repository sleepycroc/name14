import 'package:material_ui/material_ui.dart';

import '../../core/chat_models.dart';

class ThreadStatusChip extends StatelessWidget {
  const ThreadStatusChip({super.key, required this.status});

  final ChatThreadStatus status;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;
    final (Color bg, Color fg, IconData icon) = switch (status) {
      ChatThreadStatus.working => (
        isDark ? const Color(0xFF1A3A5C) : const Color(0xFFE3F2FD),
        isDark ? const Color(0xFF90CAF9) : const Color(0xFF0D47A1),
        Icons.sync,
      ),
      ChatThreadStatus.waiting => (
        isDark ? const Color(0xFF4A2F0C) : const Color(0xFFFFF3E0),
        isDark ? const Color(0xFFFFCC80) : const Color(0xFFE65100),
        Icons.chat_bubble_outline,
      ),
      ChatThreadStatus.done => (
        isDark ? const Color(0xFF163D22) : const Color(0xFFE8F5E9),
        isDark ? const Color(0xFFA5D6A7) : const Color(0xFF1B5E20),
        Icons.check_circle_outline,
      ),
    };

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(999),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(icon, size: 13, color: fg),
          const SizedBox(width: 4),
          Text(
            status.koreanLabel,
            style: theme.textTheme.labelSmall?.copyWith(
              color: fg,
              fontWeight: FontWeight.w600,
            ),
          ),
        ],
      ),
    );
  }
}

class ThreadRowTile extends StatelessWidget {
  const ThreadRowTile({
    super.key,
    required this.thread,
    required this.onTap,
    this.now,
  });

  final ChatThread thread;
  final VoidCallback onTap;
  final DateTime? now;

  static String formatTimestamp(DateTime utcTime, {DateTime? now}) {
    final local = utcTime.toLocal();
    final ref = (now ?? DateTime.now()).toLocal();
    String two(int n) => n.toString().padLeft(2, '0');
    final sameDay =
        local.year == ref.year &&
        local.month == ref.month &&
        local.day == ref.day;
    if (sameDay) {
      return '${two(local.hour)}:${two(local.minute)}';
    }
    return '${local.month}.${local.day} ${two(local.hour)}:${two(local.minute)}';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Card(
      key: Key('thread_tile_${thread.id}'),
      margin: EdgeInsets.zero,
      elevation: 0,
      color: theme.colorScheme.surfaceContainerLow,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: theme.colorScheme.outlineVariant),
      ),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        if (thread.unseenDone) ...[
                          Semantics(
                            label: '새 완료 알림',
                            child: Container(
                              key: Key('thread_unseen_dot_${thread.id}'),
                              width: 9,
                              height: 9,
                              decoration: const BoxDecoration(
                                color: Color(0xFF2E7D32),
                                shape: BoxShape.circle,
                              ),
                            ),
                          ),
                          const SizedBox(width: 8),
                        ],
                        Expanded(
                          child: Text(
                            thread.displayTitle,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: theme.textTheme.titleSmall?.copyWith(
                              fontWeight: thread.unseenDone
                                  ? FontWeight.w700
                                  : FontWeight.w500,
                            ),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 6),
                    Row(
                      children: [
                        ThreadStatusChip(status: thread.status),
                        const SizedBox(width: 8),
                        Text(
                          formatTimestamp(thread.updatedAt, now: now),
                          style: theme.textTheme.bodySmall?.copyWith(
                            color: theme.colorScheme.onSurfaceVariant,
                          ),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 6),
              Icon(
                Icons.chevron_right,
                color: theme.colorScheme.onSurfaceVariant,
                size: 20,
              ),
            ],
          ),
        ),
      ),
    );
  }
}
