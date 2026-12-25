import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';

Future<void> confirmLocalErase(
  BuildContext context,
  BridgeApiClient client,
) async {
  final pairing = client.pairing;
  if (pairing == null) return;
  final erase = await showDialog<bool>(
    context: context,
    builder: (dialog) => AlertDialog(
      scrollable: true,
      title: const Text('연결을 끊지 못했어요'),
      content: const Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(BridgeNetworkException.disconnectFailed),
          SizedBox(height: 12),
          Text(
            '이 휴대폰에서만 지우면 Mac의 기기 목록에 계속 표시됩니다. '
            '나중에 앱이 그 Mac에 다시 연결할 수 있을 때 자동으로 연결을 해제합니다.',
          ),
        ],
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(dialog).pop(false),
          child: const Text('취소'),
        ),
        TextButton(
          onPressed: () => Navigator.of(dialog).pop(true),
          style: TextButton.styleFrom(
            foregroundColor: Theme.of(dialog).colorScheme.error,
          ),
          child: const Text('이 휴대폰에서만 지우기'),
        ),
      ],
    ),
  );
  if (erase == true && context.mounted && client.pairing == pairing) {
    await client.eraseLocally();
  }
}
