// allow: SIZE_OK — cohesive message role bubble/card layout and evidence list for owner, dori, lane, and system roles
import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/pairing_state.dart';
import 'file_segment_widgets.dart';

class MessageRowWidget extends StatelessWidget {
  const MessageRowWidget({
    super.key,
    required this.message,
    required this.apiClient,
    required this.onOpenBlob,
    required this.onOpenUrl,
    this.onSpeakReply,
    this.isSpeaking = false,
  });

  final ChatMessage message;
  final BridgeApiClient apiClient;
  final Future<void> Function(BlobMetadata blob) onOpenBlob;
  final Future<void> Function(String url) onOpenUrl;
  final VoidCallback? onSpeakReply;
  final bool isSpeaking;

  static String formatMessageTime(DateTime utcTime) {
    final local = utcTime.toLocal();
    String two(int n) => n.toString().padLeft(2, '0');
    return '${two(local.hour)}:${two(local.minute)}';
  }

  List<Object> _numberSegments() {
    var imageCount = 0;
    var videoCount = 0;
    var fileCount = 0;
    final items = <Object>[];
    for (final seg in message.segments) {
      switch (seg) {
        case TextChatSegment():
          if (seg.text.isNotEmpty) items.add(seg);
        case FileChatSegment():
          final kind = seg.kind;
          final idx = switch (kind) {
            ChatAttachmentKind.image => ++imageCount,
            ChatAttachmentKind.video => ++videoCount,
            ChatAttachmentKind.file => ++fileCount,
          };
          items.add(
            NumberedFileSegment(
              blob: seg.blob,
              kind: kind,
              token: kind.tokenForIndex(idx),
            ),
          );
        case MissingFileChatSegment():
          items.add(seg);
      }
    }
    return items;
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return switch (message.role) {
      ChatMessageRole.owner => _buildOwnerBubble(theme),
      ChatMessageRole.dori => _buildDoriBubble(theme),
      ChatMessageRole.lane => _buildLaneCard(theme),
      ChatMessageRole.system => _buildSystemNote(theme),
    };
  }

  Widget _buildOwnerBubble(ThemeData theme) {
    final scheme = theme.colorScheme;
    return Align(
      alignment: Alignment.centerRight,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 310),
        child: Column(
          key: Key('message_owner_${message.id}'),
          crossAxisAlignment: CrossAxisAlignment.end,
          children: [
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (message.source == 'voice') ...[
                  Icon(Icons.mic, size: 13, color: scheme.onSurfaceVariant),
                  const SizedBox(width: 3),
                ],
                Text(
                  '나 · ${formatMessageTime(message.createdAt)}',
                  style: theme.textTheme.labelSmall?.copyWith(
                    color: scheme.onSurfaceVariant,
                  ),
                ),
              ],
            ),
            const SizedBox(height: 4),
            DecoratedBox(
              decoration: BoxDecoration(
                color: scheme.primary,
                borderRadius: const BorderRadius.only(
                  topLeft: Radius.circular(16),
                  topRight: Radius.circular(4),
                  bottomLeft: Radius.circular(16),
                  bottomRight: Radius.circular(16),
                ),
              ),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 14,
                  vertical: 10,
                ),
                child: _buildSegmentsColumn(
                  theme: theme,
                  textColor: scheme.onPrimary,
                  chipBackground: scheme.onPrimary.withValues(alpha: 0.16),
                  chipForeground: scheme.onPrimary,
                ),
              ),
            ),
            if (message.evidence.isNotEmpty) ...[
              const SizedBox(height: 6),
              _buildEvidenceColumn(theme),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildDoriBubble(ThemeData theme) {
    final scheme = theme.colorScheme;
    return Align(
      alignment: Alignment.centerLeft,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 320),
        child: Column(
          key: Key('message_dori_${message.id}'),
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  'Dori',
                  style: theme.textTheme.labelMedium?.copyWith(
                    fontWeight: FontWeight.w700,
                    color: scheme.primary,
                  ),
                ),
                const SizedBox(width: 6),
                Text(
                  formatMessageTime(message.createdAt),
                  style: theme.textTheme.labelSmall?.copyWith(
                    color: scheme.onSurfaceVariant,
                  ),
                ),
                if (onSpeakReply != null && message.plainText.isNotEmpty) ...[
                  const SizedBox(width: 4),
                  InkWell(
                    key: Key('message_speak_${message.id}'),
                    borderRadius: BorderRadius.circular(12),
                    onTap: onSpeakReply,
                    child: Padding(
                      padding: const EdgeInsets.all(4),
                      child: Icon(
                        isSpeaking
                            ? Icons.stop_circle_outlined
                            : Icons.volume_up_outlined,
                        size: 16,
                        color: isSpeaking
                            ? scheme.primary
                            : scheme.onSurfaceVariant,
                      ),
                    ),
                  ),
                ],
              ],
            ),
            const SizedBox(height: 4),
            DecoratedBox(
              decoration: BoxDecoration(
                color: scheme.surfaceContainerHigh,
                borderRadius: const BorderRadius.only(
                  topLeft: Radius.circular(4),
                  topRight: Radius.circular(16),
                  bottomLeft: Radius.circular(16),
                  bottomRight: Radius.circular(16),
                ),
              ),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 14,
                  vertical: 10,
                ),
                child: _buildSegmentsColumn(
                  theme: theme,
                  textColor: scheme.onSurface,
                  chipBackground: scheme.surfaceContainerHighest,
                  chipForeground: scheme.primary,
                ),
              ),
            ),
            if (message.evidence.isNotEmpty) ...[
              const SizedBox(height: 6),
              _buildEvidenceColumn(theme),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildLaneCard(ThemeData theme) {
    final scheme = theme.colorScheme;
    final laneKey = message.laneKey?.trim();
    return Card(
      key: Key('message_lane_${message.id}'),
      margin: EdgeInsets.zero,
      elevation: 0,
      color: scheme.surfaceContainerLow,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: scheme.outlineVariant),
      ),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(
                  Icons.handyman_outlined,
                  size: 15,
                  color: scheme.secondary,
                ),
                const SizedBox(width: 6),
                Text(
                  '레인 보고',
                  style: theme.textTheme.labelMedium?.copyWith(
                    fontWeight: FontWeight.w700,
                    color: scheme.secondary,
                  ),
                ),
                if (laneKey != null && laneKey.isNotEmpty) ...[
                  const SizedBox(width: 6),
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 6,
                      vertical: 2,
                    ),
                    decoration: BoxDecoration(
                      color: scheme.secondaryContainer,
                      borderRadius: BorderRadius.circular(6),
                    ),
                    child: Text(
                      laneKey,
                      style: theme.textTheme.labelSmall?.copyWith(
                        color: scheme.onSecondaryContainer,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ],
                const Spacer(),
                Text(
                  formatMessageTime(message.createdAt),
                  style: theme.textTheme.labelSmall?.copyWith(
                    color: scheme.onSurfaceVariant,
                  ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            _buildSegmentsColumn(
              theme: theme,
              textColor: scheme.onSurface,
              chipBackground: scheme.surfaceContainerHighest,
              chipForeground: scheme.primary,
            ),
            if (message.evidence.isNotEmpty) ...[
              const SizedBox(height: 10),
              Divider(height: 1, color: scheme.outlineVariant),
              const SizedBox(height: 8),
              _buildEvidenceColumn(theme),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildSystemNote(ThemeData theme) {
    final text = message.plainText;
    return Padding(
      key: Key('message_system_${message.id}'),
      padding: const EdgeInsets.symmetric(vertical: 4, horizontal: 16),
      child: Center(
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
          decoration: BoxDecoration(
            color: theme.colorScheme.surfaceContainerLow,
            borderRadius: BorderRadius.circular(999),
          ),
          child: Text(
            text.isEmpty ? '시스템 알림' : '시스템 · $text',
            textAlign: TextAlign.center,
            style: theme.textTheme.labelSmall?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
        ),
      ),
    );
  }

  Widget _buildSegmentsColumn({
    required ThemeData theme,
    required Color textColor,
    required Color chipBackground,
    required Color chipForeground,
  }) {
    final items = _numberSegments();
    if (items.isEmpty) return const SizedBox.shrink();

    final children = <Widget>[];
    for (var i = 0; i < items.length; i++) {
      if (i > 0) children.add(const SizedBox(height: 8));
      final item = items[i];
      if (item is TextChatSegment) {
        children.add(
          SelectableText(
            item.text.trim(),
            style: theme.textTheme.bodyMedium?.copyWith(
              color: textColor,
              height: 1.4,
            ),
          ),
        );
      } else if (item is NumberedFileSegment) {
        children.add(
          FileSegmentView(
            numbered: item,
            apiClient: apiClient,
            chipBackground: chipBackground,
            chipForeground: chipForeground,
            onTap: () => onOpenBlob(item.blob),
          ),
        );
      } else if (item is MissingFileChatSegment) {
        children.add(
          Container(
            key: Key('missing_file_${message.id}_${item.name}'),
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
            decoration: BoxDecoration(
              color: theme.colorScheme.errorContainer,
              borderRadius: BorderRadius.circular(8),
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Icon(
                  Icons.broken_image_outlined,
                  size: 16,
                  color: theme.colorScheme.onErrorContainer,
                ),
                const SizedBox(width: 6),
                Flexible(
                  child: Text(
                    '파일 없음 (${item.name})',
                    style: theme.textTheme.labelMedium?.copyWith(
                      color: theme.colorScheme.onErrorContainer,
                    ),
                  ),
                ),
              ],
            ),
          ),
        );
      }
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: children,
    );
  }

  Widget _buildEvidenceColumn(ThemeData theme) {
    final scheme = theme.colorScheme;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (var i = 0; i < message.evidence.length; i++) ...[
          if (i > 0) const SizedBox(height: 6),
          switch (message.evidence[i]) {
            final UrlChatEvidence ev => InkWell(
              key: Key('evidence_url_${message.id}_$i'),
              borderRadius: BorderRadius.circular(8),
              onTap: () => onOpenUrl(ev.url),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 4, horizontal: 4),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(Icons.link, size: 16, color: scheme.primary),
                    const SizedBox(width: 6),
                    Flexible(
                      child: Text(
                        ev.url,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: scheme.primary,
                          decoration: TextDecoration.underline,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
            final FileChatEvidence ev => InkWell(
              key: Key('evidence_file_${message.id}_${ev.blob.sha256}'),
              borderRadius: BorderRadius.circular(8),
              onTap: () => onOpenBlob(ev.blob),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 4, horizontal: 4),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(
                      Icons.insert_drive_file_outlined,
                      size: 16,
                      color: scheme.primary,
                    ),
                    const SizedBox(width: 6),
                    Flexible(
                      child: Text(
                        ev.blob.name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: scheme.primary,
                          decoration: TextDecoration.underline,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
            final TextChatEvidence ev => Padding(
              padding: const EdgeInsets.symmetric(vertical: 2, horizontal: 4),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Icon(
                    Icons.notes_outlined,
                    size: 15,
                    color: scheme.onSurfaceVariant,
                  ),
                  const SizedBox(width: 6),
                  Expanded(
                    child: SelectableText(
                      ev.text,
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: scheme.onSurfaceVariant,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          },
        ],
      ],
    );
  }
}
