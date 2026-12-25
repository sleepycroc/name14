// allow: SIZE_OK — cohesive PairingScreen stateful form widget and retention selector
import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/device_platform.dart';
import '../../core/pairing_link.dart';
import '../../core/pairing_state.dart';
import 'qr_scan_screen.dart';

class PairingScreen extends StatefulWidget {
  const PairingScreen({
    super.key,
    required this.apiClient,
    this.initialDeviceName,
    this.platformOverride,
    this.onOpenQrScanner,
  });

  final BridgeApiClient apiClient;
  final String? initialDeviceName;
  final String? platformOverride;
  final Future<String?> Function(BuildContext context)? onOpenQrScanner;

  @override
  State<PairingScreen> createState() => _PairingScreenState();
}

class _PairingScreenState extends State<PairingScreen> {
  final TextEditingController _linkController = TextEditingController();
  final TextEditingController _deviceNameController = TextEditingController();

  RetentionPolicy _selectedRetention = RetentionPolicy.idle30Days;
  String _platform = 'other';
  bool _submitting = false;
  String? _errorMessage;

  @override
  void initState() {
    super.initState();
    final initialName = widget.initialDeviceName;
    final platformOverride = widget.platformOverride;
    if (initialName != null && initialName.trim().isNotEmpty) {
      _deviceNameController.text = initialName.trim();
    }
    if (platformOverride != null) {
      _platform = platformOverride;
    }
    if (initialName == null || platformOverride == null) {
      unawaited(_loadPlatformDefaults());
    }
  }

  Future<void> _loadPlatformDefaults() async {
    final detected = await DevicePlatformInfo.detect();
    if (!mounted) {
      return;
    }
    setState(() {
      if (widget.platformOverride == null) {
        _platform = detected.platform;
      }
      if (_deviceNameController.text.trim().isEmpty) {
        _deviceNameController.text = detected.defaultDeviceName;
      }
    });
  }

  @override
  void dispose() {
    _linkController.dispose();
    _deviceNameController.dispose();
    super.dispose();
  }

  Future<void> _scanQr() async {
    final customScanner = widget.onOpenQrScanner;
    final scanned = customScanner != null
        ? await customScanner(context)
        : await Navigator.of(context).push<String>(
            MaterialPageRoute<String>(
              builder: (_) => const QrScanScreen(),
            ),
          );
    if (!mounted || scanned == null || scanned.trim().isEmpty) {
      return;
    }
    setState(() {
      _linkController.text = scanned.trim();
      _errorMessage = null;
    });
  }

  Future<void> _pasteFromClipboard() async {
    final clip = await Clipboard.getData(Clipboard.kTextPlain);
    final text = clip?.text?.trim();
    if (!mounted || text == null || text.isEmpty) {
      return;
    }
    setState(() {
      _linkController.text = text;
      _errorMessage = null;
    });
  }

  Future<void> _submitPairing() async {
    if (_submitting) {
      return;
    }

    widget.apiClient.clearUnpairedNotice();
    final deviceName = _deviceNameController.text.trim();
    if (deviceName.isEmpty) {
      setState(() {
        _errorMessage = '기기 이름을 입력해 주세요.';
      });
      return;
    }

    final PairingLink parsedLink;
    try {
      parsedLink = PairingLink.parse(_linkController.text);
    } on PairingLinkException catch (e) {
      setState(() {
        _errorMessage = e.message;
      });
      return;
    }

    setState(() {
      _submitting = true;
      _errorMessage = null;
    });

    try {
      await widget.apiClient.pair(
        PairSubmission(
          link: parsedLink,
          deviceName: deviceName,
          platform: _platform,
          retention: _selectedRetention,
        ),
      );
    } on BridgeApiException catch (e) {
      if (mounted) {
        setState(() {
          _errorMessage = e.koreanMessage;
        });
      }
    } on BridgeNetworkException catch (e) {
      if (mounted) {
        setState(() {
          _errorMessage = e.koreanMessage;
        });
      }
    } on Object {
      if (mounted) {
        setState(() {
          _errorMessage = '연결 중 알 수 없는 오류가 발생했습니다.';
        });
      }
    } finally {
      if (mounted) {
        setState(() {
          _submitting = false;
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final notice = widget.apiClient.unpairedNotice;
    final activeError = _errorMessage ?? notice;

    return Scaffold(
      appBar: AppBar(title: const Text('Mac과 연결하기')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(20, 12, 20, 28),
          children: [
            Text(
              'Mac 터미널에서 name14 pair 명령을 실행한 뒤 QR 코드를 스캔하거나 연결 링크를 붙여넣어 주세요.',
              style: theme.textTheme.bodyMedium?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
            const SizedBox(height: 20),
            OutlinedButton.icon(
              key: const Key('pairing_qr_scan_button'),
              onPressed: _submitting ? null : _scanQr,
              icon: const Icon(Icons.qr_code_scanner),
              label: const Text('QR 코드 스캔'),
              style: OutlinedButton.styleFrom(
                minimumSize: const Size.fromHeight(48),
              ),
            ),
            const SizedBox(height: 16),
            TextField(
              key: const Key('pairing_link_field'),
              controller: _linkController,
              enabled: !_submitting,
              keyboardType: TextInputType.url,
              autocorrect: false,
              enableSuggestions: false,
              minLines: 1,
              maxLines: 3,
              decoration: InputDecoration(
                labelText: '연결 링크',
                hintText: 'name14://pair?v=1&...',
                border: const OutlineInputBorder(),
                suffixIcon: IconButton(
                  tooltip: '붙여넣기',
                  onPressed: _submitting ? null : _pasteFromClipboard,
                  icon: const Icon(Icons.content_paste),
                ),
              ),
            ),
            const SizedBox(height: 16),
            TextField(
              key: const Key('pairing_device_name_field'),
              controller: _deviceNameController,
              enabled: !_submitting,
              textInputAction: TextInputAction.done,
              maxLength: 100,
              decoration: const InputDecoration(
                labelText: '기기 이름',
                border: OutlineInputBorder(),
                counterText: '',
              ),
            ),
            const SizedBox(height: 24),
            Text(
              '연결 유지 기간',
              style: theme.textTheme.titleMedium,
            ),
            const SizedBox(height: 8),
            Card(
              margin: EdgeInsets.zero,
              elevation: 0,
              color: theme.colorScheme.surfaceContainerLow,
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(12),
                side: BorderSide(color: theme.colorScheme.outlineVariant),
              ),
              child: RadioGroup<RetentionPolicy>(
                groupValue: _selectedRetention,
                onChanged: (value) {
                  if (_submitting || value == null) {
                    return;
                  }
                  setState(() {
                    _selectedRetention = value;
                  });
                },
                child: Column(
                  children: [
                    for (var i = 0; i < RetentionPolicy.options.length; i++) ...[
                      if (i > 0)
                        Divider(
                          height: 1,
                          color: theme.colorScheme.outlineVariant,
                        ),
                      RadioListTile<RetentionPolicy>(
                        value: RetentionPolicy.options[i],
                        enabled: !_submitting,
                        title: Text(RetentionPolicy.options[i].koreanLabel),
                      ),
                    ],
                  ],
                ),
              ),
            ),
            if (activeError != null) ...[
              const SizedBox(height: 16),
              DecoratedBox(
                decoration: BoxDecoration(
                  color: theme.colorScheme.errorContainer,
                  borderRadius: BorderRadius.circular(12),
                ),
                child: Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 14,
                    vertical: 12,
                  ),
                  child: Text(
                    activeError,
                    key: const Key('pairing_error_text'),
                    style: theme.textTheme.bodyMedium?.copyWith(
                      color: theme.colorScheme.onErrorContainer,
                    ),
                  ),
                ),
              ),
            ],
            const SizedBox(height: 24),
            FilledButton(
              key: const Key('pairing_connect_button'),
              onPressed: _submitting ? null : _submitPairing,
              style: FilledButton.styleFrom(
                minimumSize: const Size.fromHeight(50),
              ),
              child: _submitting
                  ? SizedBox(
                      width: 20,
                      height: 20,
                      child: CircularProgressIndicator(
                        strokeWidth: 2,
                        color: theme.colorScheme.onPrimary,
                      ),
                    )
                  : const Text('연결하기'),
            ),
          ],
        ),
      ),
    );
  }
}
