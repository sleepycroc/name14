import 'package:material_ui/material_ui.dart';

import 'voice_conversation_controller.dart';

class VoiceConversationBanner extends StatelessWidget {
  const VoiceConversationBanner({
    super.key,
    required this.controller,
  });

  final VoiceConversationController controller;

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: controller,
      builder: (context, _) {
        if (!controller.isActive) {
          return const SizedBox.shrink();
        }
        final theme = Theme.of(context);
        final scheme = theme.colorScheme;
        final phase = controller.phase;
        final icon = switch (phase) {
          VoiceConversationPhase.listening => Icons.mic,
          VoiceConversationPhase.countdown => Icons.timer_outlined,
          VoiceConversationPhase.review => Icons.edit_note,
          VoiceConversationPhase.sending => Icons.upload_outlined,
          VoiceConversationPhase.waitingForConnection =>
            Icons.cloud_off_outlined,
          VoiceConversationPhase.thinking => Icons.psychology_outlined,
          VoiceConversationPhase.speaking => Icons.volume_up,
          VoiceConversationPhase.idle => Icons.mic_none,
        };

        return Container(
          key: const Key('voice_conversation_banner'),
          margin: const EdgeInsets.fromLTRB(12, 6, 12, 4),
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
          decoration: BoxDecoration(
            color: scheme.primaryContainer,
            borderRadius: BorderRadius.circular(16),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  Icon(icon, size: 20, color: scheme.onPrimaryContainer),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      controller.koreanPhaseLabel,
                      key: const Key('voice_conversation_phase_label'),
                      style: theme.textTheme.titleSmall?.copyWith(
                        color: scheme.onPrimaryContainer,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ),
                  if (phase == VoiceConversationPhase.countdown ||
                      phase == VoiceConversationPhase.review) ...[
                    TextButton(
                      key: const Key('voice_conversation_undo_button'),
                      onPressed: controller.undoPendingSend,
                      child: const Text('취소'),
                    ),
                    const SizedBox(width: 4),
                  ],
                  if (phase == VoiceConversationPhase.review) ...[
                    FilledButton.tonal(
                      key: const Key('voice_conversation_send_button'),
                      onPressed: controller.sendNow,
                      child: const Text('보내기'),
                    ),
                    const SizedBox(width: 4),
                  ],
                  if (phase == VoiceConversationPhase.waitingForConnection) ...[
                    TextButton(
                      key: const Key('voice_conversation_retry_button'),
                      onPressed: controller.retrySend,
                      child: const Text('다시 보내기'),
                    ),
                    const SizedBox(width: 4),
                  ],
                  FilledButton(
                    key: const Key('voice_conversation_end_button'),
                    onPressed: controller.endConversation,
                    style: FilledButton.styleFrom(
                      backgroundColor: scheme.error,
                      foregroundColor: scheme.onError,
                      visualDensity: VisualDensity.compact,
                    ),
                    child: const Text('끝내기'),
                  ),
                ],
              ),
              if (controller.transcript.trim().isNotEmpty) ...[
                const SizedBox(height: 8),
                Text(
                  controller.transcript,
                  key: const Key('voice_conversation_transcript'),
                  maxLines: 3,
                  overflow: TextOverflow.ellipsis,
                  style: theme.textTheme.bodyMedium?.copyWith(
                    color: scheme.onPrimaryContainer,
                  ),
                ),
              ],
            ],
          ),
        );
      },
    );
  }
}
