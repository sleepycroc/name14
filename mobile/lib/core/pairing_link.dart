class PairingLinkException implements Exception {
  const PairingLinkException(this.message);

  final String message;

  @override
  String toString() => 'PairingLinkException: $message';
}

final RegExp _fingerprintPattern = RegExp(r'^[0-9a-f]{64}$');
final RegExp _codePattern = RegExp(r'^[A-Z2-7]{32}$');

class PairingLink {
  const PairingLink({
    required this.hosts,
    required this.port,
    required this.fingerprint,
    required this.code,
    required this.macName,
  });

  final List<String> hosts;
  final int port;
  final String fingerprint;
  final String code;
  final String macName;

  static PairingLink parse(String rawInput) {
    final trimmed = rawInput.trim();
    if (trimmed.isEmpty) {
      throw const PairingLinkException('연결 링크를 입력해 주세요.');
    }

    final Uri uri;
    try {
      uri = Uri.parse(trimmed);
    } on FormatException {
      throw const PairingLinkException('올바른 연결 링크 형식이 아닙니다.');
    }

    if (uri.scheme != 'name14' || uri.host != 'pair') {
      throw const PairingLinkException('name14://pair 형식의 연결 링크가 아닙니다.');
    }

    final params = uri.queryParameters;
    final version = params['v'];
    if (version != '1') {
      throw const PairingLinkException('지원하지 않는 연결 링크 버전입니다.');
    }

    final rawHosts = params['h'];
    if (rawHosts == null || rawHosts.trim().isEmpty) {
      throw const PairingLinkException('연결 링크에 호스트 정보가 없습니다.');
    }
    final hosts = <String>[];
    for (final entry in rawHosts.split(',')) {
      final host = entry.trim();
      if (host.isEmpty || host.contains('/') || host.contains(' ')) {
        throw const PairingLinkException('연결 링크의 호스트 형식이 올바르지 않습니다.');
      }
      if (!hosts.contains(host)) {
        hosts.add(host);
      }
    }
    if (hosts.isEmpty) {
      throw const PairingLinkException('연결 링크에 호스트 정보가 없습니다.');
    }

    final portStr = params['p'];
    final port = portStr == null || portStr.isEmpty ? 7414 : int.tryParse(portStr);
    if (port == null || port < 1 || port > 65535) {
      throw const PairingLinkException('연결 링크의 포트 번호가 올바르지 않습니다.');
    }

    final fingerprint = params['fp']?.trim().toLowerCase();
    if (fingerprint == null || !_fingerprintPattern.hasMatch(fingerprint)) {
      throw const PairingLinkException('연결 링크의 인증서 지문이 올바르지 않습니다.');
    }

    final code = params['c']?.trim().toUpperCase();
    if (code == null || !_codePattern.hasMatch(code)) {
      throw const PairingLinkException('연결 링크의 페어링 코드가 올바르지 않습니다.');
    }

    final macName = params['n']?.trim();
    final resolvedMacName = (macName == null || macName.isEmpty) ? 'Mac' : macName;

    return PairingLink(
      hosts: List<String>.unmodifiable(hosts),
      port: port,
      fingerprint: fingerprint,
      code: code,
      macName: resolvedMacName,
    );
  }
}
