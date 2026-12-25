// allow: SIZE_OK — cohesive DevicesScreen widget with live refresh and revoke confirmation
import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/pairing_state.dart';
import 'disconnect_self.dart';

class DevicesScreen extends StatefulWidget {
  const DevicesScreen({super.key, required this.apiClient});

  final BridgeApiClient apiClient;

  @override
  State<DevicesScreen> createState() => _DevicesScreenState();
}

class _DevicesScreenState extends State<DevicesScreen> {
  List<DeviceInfo>? _devices;
  String? _errorMessage;
  bool _loading = true;
  String? _revokingDeviceId;
  StreamSubscription<List<DeviceInfo>>? _eventsSub;
  int _revision = 0;

  @override
  void initState() {
    super.initState();
    _eventsSub = widget.apiClient.deviceUpdates.listen(_showDevices);
    unawaited(_loadDevices());
  }

  @override
  void dispose() {
    unawaited(_eventsSub?.cancel());
    super.dispose();
  }

  void _showDevices(List<DeviceInfo> devices) {
    _revision++;
    setState(() {
      _devices = devices;
      _loading = false;
      _errorMessage = null;
    });
  }

  Future<void> _loadDevices({bool silent = false}) async {
    final revision = ++_revision;
    if (!silent && mounted) {
      setState(() {
        _loading = true;
        _errorMessage = null;
      });
    }

    try {
      final list = await widget.apiClient.listDevices();
      if (mounted && revision == _revision) _showDevices(list);
    } on BridgeApiException catch (e) {
      if (!mounted || revision != _revision) {
        return;
      }
      setState(() {
        _loading = false;
        _errorMessage = e.koreanMessage;
      });
    } on BridgeNetworkException catch (e) {
      if (!mounted || revision != _revision) {
        return;
      }
      setState(() {
        _loading = false;
        _errorMessage = e.koreanMessage;
      });
    } on Object {
      if (!mounted || revision != _revision) {
        return;
      }
      setState(() {
        _loading = false;
        _errorMessage = '기기 목록을 불러오지 못했습니다.';
      });
    }
  }

  Future<void> _confirmAndDisconnect(DeviceInfo device) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) {
        return AlertDialog(
          title: const Text('연결 끊기'),
          content: Text(
            device.current
                ? '이 기기의 연결을 끊을까요? 다시 사용하려면 Mac에서 새로 페어링해야 합니다.'
                : '"${device.name}" 기기의 연결을 끊을까요?',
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
      _revokingDeviceId = device.id;
    });

    try {
      await widget.apiClient.revokeDevice(device.id, isCurrent: device.current);
      if (!mounted || device.current) return;
      await _loadDevices(silent: true);
    } on BridgeApiException catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.koreanMessage)));
      }
    } on BridgeNetworkException catch (e) {
      if (mounted && device.current) {
        setState(() => _revokingDeviceId = null);
        await confirmLocalErase(context, widget.apiClient);
        return;
      }
      if (mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(SnackBar(content: Text(e.koreanMessage)));
      }
    } finally {
      if (mounted) {
        setState(() {
          _revokingDeviceId = null;
        });
      }
    }
  }

  static String _platformKoreanLabel(String platform) {
    return switch (platform) {
      'ios' => 'iPhone',
      'android' => 'Android',
      _ => '기타 기기',
    };
  }

  static String _formatTimestamp(DateTime utcTime) {
    final local = utcTime.toLocal();
    String two(int n) => n.toString().padLeft(2, '0');
    return '${local.year}.${two(local.month)}.${two(local.day)} '
        '${two(local.hour)}:${two(local.minute)}';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Scaffold(
      appBar: AppBar(title: const Text('연결된 기기')),
      body: _buildBody(theme),
    );
  }

  Widget _buildBody(ThemeData theme) {
    if (_loading && _devices == null) {
      return const Center(child: CircularProgressIndicator());
    }

    if (_errorMessage != null && _devices == null) {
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
                onPressed: _loadDevices,
                child: const Text('다시 시도'),
              ),
            ],
          ),
        ),
      );
    }

    final list = _devices ?? const <DeviceInfo>[];
    if (list.isEmpty) {
      return RefreshIndicator(
        onRefresh: _loadDevices,
        child: ListView(
          children: const [
            SizedBox(height: 120),
            Center(child: Text('연결된 기기가 없습니다.')),
          ],
        ),
      );
    }

    return RefreshIndicator(
      onRefresh: _loadDevices,
      child: ListView.separated(
        padding: const EdgeInsets.all(16),
        itemCount: list.length,
        separatorBuilder: (_, _) => const SizedBox(height: 12),
        itemBuilder: (context, index) {
          final device = list[index];
          final isRevoking = _revokingDeviceId == device.id;
          return Card(
            margin: EdgeInsets.zero,
            elevation: 0,
            color: theme.colorScheme.surfaceContainerLow,
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(12),
              side: BorderSide(color: theme.colorScheme.outlineVariant),
            ),
            child: Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: Wrap(
                          spacing: 8,
                          runSpacing: 4,
                          crossAxisAlignment: WrapCrossAlignment.center,
                          children: [
                            Text(
                              device.name,
                              style: theme.textTheme.titleMedium,
                            ),
                            if (device.current)
                              Container(
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 8,
                                  vertical: 2,
                                ),
                                decoration: BoxDecoration(
                                  color: theme.colorScheme.secondaryContainer,
                                  borderRadius: BorderRadius.circular(8),
                                ),
                                child: Text(
                                  '이 기기',
                                  style: theme.textTheme.labelSmall?.copyWith(
                                    color:
                                        theme.colorScheme.onSecondaryContainer,
                                  ),
                                ),
                              ),
                          ],
                        ),
                      ),
                      TextButton(
                        key: Key('disconnect_device_${device.id}'),
                        onPressed: isRevoking
                            ? null
                            : () => _confirmAndDisconnect(device),
                        style: TextButton.styleFrom(
                          foregroundColor: theme.colorScheme.error,
                        ),
                        child: isRevoking
                            ? const SizedBox(
                                width: 16,
                                height: 16,
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                ),
                              )
                            : const Text('연결 끊기'),
                      ),
                    ],
                  ),
                  const SizedBox(height: 6),
                  Text(
                    '${_platformKoreanLabel(device.platform)} · '
                    '최근 연결 ${_formatTimestamp(device.lastSeenAt)}',
                    style: theme.textTheme.bodySmall?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
                  const SizedBox(height: 2),
                  Text(
                    '유지 기간: ${device.retention.koreanLabel}',
                    style: theme.textTheme.bodySmall?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
                ],
              ),
            ),
          );
        },
      ),
    );
  }
}
