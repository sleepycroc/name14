import 'package:flutter_test/flutter_test.dart';
import 'package:name14/core/pairing_link.dart';

void main() {
  const validFp =
      'c0ffee00112233445566778899aabbccddeeff00112233445566778899aabbcc';
  const validCode = 'MFRGGZDFMZTWQ2LKNNWG23TPOBYXE43U';

  group('PairingLink.parse', () {
    test('parses multiple hosts, port, fingerprint, code, and Mac name', () {
      final link = PairingLink.parse(
        '  name14://pair?v=1&h=100.104.202.112,127.0.0.1,10.0.2.2'
        '&p=7414&fp=${validFp.toUpperCase()}&c=$validCode&n=MacBook%20Pro  ',
      );

      expect(link.hosts, ['100.104.202.112', '127.0.0.1', '10.0.2.2']);
      expect(link.port, 7414);
      expect(link.fingerprint, validFp);
      expect(link.code, validCode);
      expect(link.macName, 'MacBook Pro');
    });

    test('deduplicates repeated hosts and defaults port to 7414 when omitted', () {
      final link = PairingLink.parse(
        'name14://pair?v=1&h=100.104.202.112,100.104.202.112'
        '&fp=$validFp&c=$validCode',
      );

      expect(link.hosts, ['100.104.202.112']);
      expect(link.port, 7414);
      expect(link.macName, 'Mac');
    });

    final invalidLinks = <(String, String)>[
      ('empty string', '   '),
      ('wrong scheme', 'https://pair?v=1&h=127.0.0.1&p=7414&fp=$validFp&c=$validCode'),
      ('wrong host', 'name14://connect?v=1&h=127.0.0.1&p=7414&fp=$validFp&c=$validCode'),
      ('unsupported version', 'name14://pair?v=2&h=127.0.0.1&p=7414&fp=$validFp&c=$validCode'),
      ('missing hosts', 'name14://pair?v=1&p=7414&fp=$validFp&c=$validCode'),
      ('out-of-range port', 'name14://pair?v=1&h=127.0.0.1&p=70000&fp=$validFp&c=$validCode'),
      ('short fingerprint', 'name14://pair?v=1&h=127.0.0.1&p=7414&fp=c0ffee&c=$validCode'),
      ('non-base32 code', 'name14://pair?v=1&h=127.0.0.1&p=7414&fp=$validFp&c=INVALID_CODE_WITH_0189'),
    ];

    for (final (reason, raw) in invalidLinks) {
      test('rejects $reason with PairingLinkException', () {
        expect(
          () => PairingLink.parse(raw),
          throwsA(isA<PairingLinkException>()),
        );
      });
    }
  });
}
