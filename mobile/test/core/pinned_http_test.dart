import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/io_client.dart';
import 'package:name14/core/pinned_http.dart';
import 'package:web_socket_channel/io.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

import '../helpers/test_tls_server.dart';

void main() {
  late SelfSignedCertBundle serverCert;
  late SelfSignedCertBundle wrongCert;
  late HttpServer server;

  setUpAll(() async {
    serverCert = await SelfSignedCertBundle.generate();
    wrongCert = await SelfSignedCertBundle.generate();

    server = await HttpServer.bindSecure(
      InternetAddress.loopbackIPv4,
      0,
      serverCert.securityContext,
    );
    server.listen((HttpRequest req) async {
      if (req.uri.path == '/v1/events' &&
          WebSocketTransformer.isUpgradeRequest(req)) {
        final ws = await WebSocketTransformer.upgrade(req);
        ws.add('{"seq":1,"type":"devices.changed","app":null,"space":null,"payload":{}}');
        await ws.close(1000, 'normal');
        return;
      }
      req.response
        ..statusCode = 200
        ..headers.contentType = ContentType.json
        ..write(jsonEncode({'ok': true}));
      await req.response.close();
    });
  });

  tearDownAll(() async {
    await server.close(force: true);
    await serverCert.dispose();
    await wrongCert.dispose();
  });

  test('accepts HTTPS and WSS when server certificate matches pinned SHA-256 fingerprint', () async {
    final rawClient = createPinnedHttpClient(serverCert.fingerprintHex);
    final httpClient = IOClient(rawClient);
    addTearDown(() {
      httpClient.close();
      rawClient.close(force: true);
    });

    final httpsRes = await httpClient.get(
      Uri.parse('https://127.0.0.1:${server.port}/v1/apps'),
    );
    expect(httpsRes.statusCode, 200);

    final wsChannel = IOWebSocketChannel.connect(
      Uri.parse('wss://127.0.0.1:${server.port}/v1/events?since=0'),
      customClient: rawClient,
    );
    await wsChannel.ready;
    final firstFrame = await wsChannel.stream.first;
    expect(firstFrame, contains('devices.changed'));
  });

  test('rejects HTTPS and WSS when server certificate fingerprint differs from pinned value', () async {
    final rawClient = createPinnedHttpClient(wrongCert.fingerprintHex);
    final httpClient = IOClient(rawClient);
    addTearDown(() {
      httpClient.close();
      rawClient.close(force: true);
    });

    await expectLater(
      () => httpClient.get(
        Uri.parse('https://127.0.0.1:${server.port}/v1/apps'),
      ),
      throwsA(anyOf(isA<HandshakeException>(), isA<TlsException>(), isA<Exception>())),
    );

    final wsChannel = IOWebSocketChannel.connect(
      Uri.parse('wss://127.0.0.1:${server.port}/v1/events?since=0'),
      customClient: rawClient,
    );
    await expectLater(
      () => wsChannel.ready,
      throwsA(anyOf(isA<WebSocketChannelException>(), isA<HandshakeException>())),
    );
  });
}
