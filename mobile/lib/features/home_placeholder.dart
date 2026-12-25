import 'package:material_ui/material_ui.dart';

import '../core/api_client.dart';

/// Public placeholder home screen replaced by `features/threads` in todo 8.
class HomePlaceholderScreen extends StatelessWidget {
  const HomePlaceholderScreen({super.key, required this.apiClient});

  final BridgeApiClient apiClient;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final macName = apiClient.pairing?.macName ?? 'Mac';

    return Scaffold(
      appBar: AppBar(
        title: Text(macName),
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
      body: Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                '$macName에 연결됨',
                style: theme.textTheme.titleMedium,
              ),
              const SizedBox(height: 8),
              Text(
                '대화 목록을 준비하고 있습니다.',
                style: theme.textTheme.bodyMedium?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
