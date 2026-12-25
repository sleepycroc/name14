import 'dart:io';

import 'package:device_info_plus/device_info_plus.dart';

class DevicePlatformInfo {
  const DevicePlatformInfo({
    required this.platform,
    required this.defaultDeviceName,
  });

  final String platform;
  final String defaultDeviceName;

  static Future<DevicePlatformInfo> detect([DeviceInfoPlugin? plugin]) async {
    final info = plugin ?? DeviceInfoPlugin();
    try {
      if (Platform.isIOS) {
        final ios = await info.iosInfo;
        final name = ios.name.trim().isNotEmpty
            ? ios.name.trim()
            : ios.utsname.machine.trim();
        return DevicePlatformInfo(
          platform: 'ios',
          defaultDeviceName: name.isNotEmpty ? name : 'iPhone',
        );
      }
      if (Platform.isAndroid) {
        final android = await info.androidInfo;
        final model = android.model.trim();
        return DevicePlatformInfo(
          platform: 'android',
          defaultDeviceName: model.isNotEmpty ? model : 'Android',
        );
      }
    } on Object {
      // Fall back to static defaults when platform channels are unavailable.
    }

    if (Platform.isIOS) {
      return const DevicePlatformInfo(
        platform: 'ios',
        defaultDeviceName: 'iPhone',
      );
    }
    if (Platform.isAndroid) {
      return const DevicePlatformInfo(
        platform: 'android',
        defaultDeviceName: 'Android',
      );
    }
    return const DevicePlatformInfo(
      platform: 'other',
      defaultDeviceName: '내 기기',
    );
  }
}
