// allow: SIZE_OK — cohesive SettingsScreen widget for voice preferences and device management
import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/settings_store.dart';

class SettingsScreen extends StatefulWidget {
  const SettingsScreen({
    super.key,
    required this.apiClient,
    this.onOpenDevices,
  });

  final BridgeApiClient apiClient;
  final VoidCallback? onOpenDevices;

  static const List<(String, String)> supportedSpeechLocales = [
    ('ko-KR', '한국어 (대한민국)'),
    ('en-US', '영어 (미국)'),
    ('ja-JP', '일본어 (일본)'),
  ];

  @override
  State<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends State<SettingsScreen> {
  late AppSettings _settings;
  bool _disconnecting = false;

  @override
  void initState() {
    super.initState();
    _settings = widget.apiClient.settingsStore.load();
  }

  Future<void> _updateLocale(String? locale) async {
    if (locale == null) {
      return;
    }
    await widget.apiClient.settingsStore.setSpeechLocale(locale);
    if (!mounted) {
      return;
    }
    setState(() {
      _settings = _settings.copyWith(speechLocale: locale);
    });
  }

  Future<void> _updateReadRepliesAloud(bool enabled) async {
    await widget.apiClient.settingsStore.setReadRepliesAloud(enabled);
    if (!mounted) {
      return;
    }
    setState(() {
      _settings = _settings.copyWith(readRepliesAloud: enabled);
    });
  }

  Future<void> _updateAutoSend(bool enabled) async {
    await widget.apiClient.settingsStore.setAutoSendOnSpeechPause(enabled);
    if (!mounted) {
      return;
    }
    setState(() {
      _settings = _settings.copyWith(autoSendOnSpeechPause: enabled);
    });
  }

  Future<void> _confirmDisconnectThisDevice() async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) {
        return AlertDialog(
          title: const Text('이 기기 연결 끊기'),
          content: const Text(
            '이 기기의 연결을 끊을까요? 저장된 인증 키와 캐시된 파일이 삭제됩니다.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.of(dialogContext).pop(false),
              child: const Text('취소'),
            ),
            FilledButton(
              onPressed: () => Navigator.of(dialogContext).pop(true),
              style: FilledButton.styleFrom(
                backgroundColor: Theme.of(dialogContext).colorScheme.error,
                foregroundColor: Theme.of(dialogContext).colorScheme.onError,
              ),
              child: const Text('연결 끊기'),
            ),
          ],
        );
      },
    );

    if (confirmed != true || !mounted) {
      return;
    }

    setState(() {
      _disconnecting = true;
    });

    try {
      final pairing = widget.apiClient.pairing;
      if (pairing != null) {
        await widget.apiClient.revokeDevice(
          pairing.deviceId,
          isCurrent: true,
        );
      } else {
        await widget.apiClient.transitionToUnpaired();
      }
      if (mounted) {
        Navigator.of(context).popUntil((route) => route.isFirst);
      }
    } on BridgeNetworkException {
      // Even when offline, allow local unpair if server cannot be reached?
      // No: wis Must-not-happen says disconnecting on one side must disallow the other side;
      // show network error so the user knows the Mac wasn't notified yet.
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('Mac에 연결할 수 없어 연결 해제를 완료하지 못했습니다.'),
          ),
        );
      }
    } on BridgeApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text(e.koreanMessage)),
        );
      }
    } finally {
      if (mounted) {
        setState(() {
          _disconnecting = false;
        });
      }
    }
  }

  void _openDevices() {
    final callback = widget.onOpenDevices;
    if (callback != null) {
      callback();
      return;
    }
    Navigator.of(context).pushNamed('/devices');
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pairing = widget.apiClient.pairing;
    final currentLocale = SettingsScreen.supportedSpeechLocales.any(
      (entry) => entry.$1 == _settings.speechLocale,
    )
        ? _settings.speechLocale
        : 'ko-KR';

    return Scaffold(
      appBar: AppBar(title: const Text('설정')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 28),
          children: [
            if (pairing != null) ...[
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 6),
                child: Text('연결 정보', style: theme.textTheme.titleSmall),
              ),
              Card(
                margin: EdgeInsets.zero,
                elevation: 0,
                color: theme.colorScheme.surfaceContainerLow,
                shape: RoundedRectangleBorder(
                  borderRadius: BorderRadius.circular(12),
                  side: BorderSide(color: theme.colorScheme.outlineVariant),
                ),
                child: ListTile(
                  title: Text(pairing.macName),
                  subtitle: Text('유지 기간: ${pairing.retention.koreanLabel}'),
                ),
              ),
              const SizedBox(height: 20),
            ],
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 6),
              child: Text('음성 대화', style: theme.textTheme.titleSmall),
            ),
            Card(
              margin: EdgeInsets.zero,
              elevation: 0,
              color: theme.colorScheme.surfaceContainerLow,
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(12),
                side: BorderSide(color: theme.colorScheme.outlineVariant),
              ),
              child: Column(
                children: [
                  ListTile(
                    title: const Text('음성 인식 언어'),
                    trailing: DropdownButtonHideUnderline(
                      child: DropdownButton<String>(
                        key: const Key('settings_speech_locale_dropdown'),
                        value: currentLocale,
                        onChanged: _updateLocale,
                        items: [
                          for (final (code, label)
                              in SettingsScreen.supportedSpeechLocales)
                            DropdownMenuItem<String>(
                              value: code,
                              child: Text(label),
                            ),
                        ],
                      ),
                    ),
                  ),
                  Divider(height: 1, color: theme.colorScheme.outlineVariant),
                  SwitchListTile(
                    key: const Key('settings_read_aloud_switch'),
                    title: const Text('답장 소리 내어 읽기'),
                    value: _settings.readRepliesAloud,
                    onChanged: _updateReadRepliesAloud,
                  ),
                  Divider(height: 1, color: theme.colorScheme.outlineVariant),
                  SwitchListTile(
                    key: const Key('settings_auto_send_switch'),
                    title: const Text('말을 멈추면 자동으로 보내기'),
                    value: _settings.autoSendOnSpeechPause,
                    onChanged: _updateAutoSend,
                  ),
                ],
              ),
            ),
            const SizedBox(height: 20),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 6),
              child: Text('기기 관리', style: theme.textTheme.titleSmall),
            ),
            Card(
              margin: EdgeInsets.zero,
              elevation: 0,
              color: theme.colorScheme.surfaceContainerLow,
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(12),
                side: BorderSide(color: theme.colorScheme.outlineVariant),
              ),
              child: Column(
                children: [
                  ListTile(
                    key: const Key('settings_open_devices_tile'),
                    title: const Text('연결된 기기'),
                    trailing: const Icon(Icons.chevron_right),
                    onTap: _openDevices,
                  ),
                  Divider(height: 1, color: theme.colorScheme.outlineVariant),
                  ListTile(
                    key: const Key('settings_disconnect_self_tile'),
                    title: Text(
                      '이 기기 연결 끊기',
                      style: TextStyle(color: theme.colorScheme.error),
                    ),
                    trailing: _disconnecting
                        ? const SizedBox(
                            width: 18,
                            height: 18,
                            child: CircularProgressIndicator(strokeWidth: 2),
                          )
                        : null,
                    onTap: _disconnecting ? null : _confirmDisconnectThisDevice,
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
