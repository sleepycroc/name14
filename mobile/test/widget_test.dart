// allow: SIZE_OK — widget tests covering pairing, devices, and settings screens together
import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:name14/app.dart';
import 'package:name14/core/api_client.dart';
import 'package:name14/core/identity.dart';
import 'package:name14/core/pairing_state.dart';
import 'package:name14/core/settings_store.dart';
import 'package:name14/features/devices/devices_screen.dart';
import 'package:name14/features/pairing/pairing_screen.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'helpers/faulty_storage.dart';

class _FakeBridgeApiClient extends BridgeApiClient {
  _FakeBridgeApiClient({
    required super.secureStore,
    required super.settingsStore,
    BridgeConnectionPhase initialPhase = BridgeConnectionPhase.unpaired,
    PairingRecord? initialPairing,
    List<DeviceInfo>? devices,
  }) : _fakePhase = initialPhase,
       _fakePairing = initialPairing,
       _fakeDevices = devices ?? const <DeviceInfo>[],
       super(
         connectivityStream: const Stream<List<ConnectivityResult>>.empty(),
       );

  BridgeConnectionPhase _fakePhase;
  PairingRecord? _fakePairing;
  List<DeviceInfo> _fakeDevices;
  PairSubmission? lastSubmission;
  final List<String> revokedIds = <String>[];
  bool offline = false;

  @override
  Future<void> transitionToUnpaired({String? notice}) async {
    _fakePairing = null;
    _fakePhase = BridgeConnectionPhase.unpaired;
    notifyListeners();
  }

  @override
  BridgeConnectionPhase get phase => _fakePhase;

  @override
  PairingRecord? get pairing => _fakePairing;

  @override
  Future<PairingRecord> pair(
    PairSubmission submission, {
    bool connectEvents = true,
  }) async {
    lastSubmission = submission;
    final record = PairingRecord(
      deviceId: 'dev_01',
      pairingId: 'pair_01',
      hosts: submission.link.hosts,
      port: submission.link.port,
      fingerprint: submission.link.fingerprint,
      macName: submission.link.macName,
      retention: submission.retention,
    );
    _fakePairing = record;
    _fakePhase = BridgeConnectionPhase.paired;
    notifyListeners();
    return record;
  }

  @override
  Future<List<DeviceInfo>> listDevices() async => _fakeDevices;

  @override
  Future<void> revokeDevice(String deviceId, {required bool isCurrent}) async {
    revokedIds.add(deviceId);
    if (offline) throw const BridgeNetworkException('offline');
    if (isCurrent) {
      _fakePairing = null;
      _fakePhase = BridgeConnectionPhase.unpaired;
      notifyListeners();
      return;
    }
    _fakeDevices = _fakeDevices.where((d) => d.id != deviceId).toList();
  }

  @override
  Future<Map<String, dynamic>> callApp(
    String app,
    String method,
    Map<String, dynamic> params,
  ) async {
    return switch (method) {
      'spaces.list' => <String, dynamic>{
        'spaces': <Map<String, dynamic>>[
          <String, dynamic>{'id': 'work', 'name': '업무', 'selected': true},
        ],
      },
      'threads.list' => <String, dynamic>{'threads': <Map<String, dynamic>>[]},
      _ => const <String, dynamic>{},
    };
  }
}

Future<_FakeBridgeApiClient> _buildFakeClient({
  BridgeConnectionPhase initialPhase = BridgeConnectionPhase.unpaired,
  PairingRecord? initialPairing,
  List<DeviceInfo>? devices,
}) async {
  SharedPreferences.setMockInitialValues(<String, Object>{});
  final prefs = await SharedPreferences.getInstance();
  return _FakeBridgeApiClient(
    secureStore: InMemorySecureStore(),
    settingsStore: AppSettingsStore(prefs),
    initialPhase: initialPhase,
    initialPairing: initialPairing,
    devices: devices,
  );
}

void main() {
  const validFp =
      'c0ffee00112233445566778899aabbccddeeff00112233445566778899aabbcc';
  const validCode = 'MFRGGZDFMZTWQ2LKNNWG23TPOBYXE43U';
  const validLink =
      'name14://pair?v=1&h=100.104.202.112&p=7414&fp=$validFp&c=$validCode&n=MacBook';

  testWidgets('startup storage failure offers retry instead of pairing', (
    tester,
  ) async {
    SharedPreferences.setMockInitialValues({});
    final storage = FaultyStorage()..inaccessible = PairingStore.storageKey;
    final client = BridgeApiClient(
      secureStore: FlutterKeyValueSecureStore(storage),
      settingsStore: AppSettingsStore(await SharedPreferences.getInstance()),
    );
    addTearDown(client.dispose);
    await client.initialize();
    await tester.pumpWidget(Name14App(apiClient: client));
    expect(find.text('Mac과 연결하기'), findsNothing);
    storage.inaccessible = null;
    await tester.tap(find.text('다시 시도'));
    await tester.pumpAndSettle();
    expect(find.text('Mac과 연결하기'), findsOneWidget);
  });

  testWidgets(
    'offline self disconnect requires a second local-only confirmation',
    (tester) async {
      tester.view.physicalSize = const Size(390, 844);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final client = await _buildFakeClient(
        initialPhase: BridgeConnectionPhase.paired,
        initialPairing: const PairingRecord(
          deviceId: 'self',
          pairingId: 'pair_self',
          hosts: ['localhost'],
          port: 7414,
          fingerprint: validFp,
          macName: 'Mac',
          retention: RetentionPolicy.forever,
        ),
      );
      client.offline = true;
      addTearDown(client.dispose);
      await tester.pumpWidget(Name14App(apiClient: client));
      await tester.tap(find.byTooltip('설정'));
      await tester.pumpAndSettle();
      for (final action in ['취소', '이 휴대폰에서만 지우기']) {
        await tester.tap(
          find.byKey(const Key('settings_disconnect_self_tile')),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.widgetWithText(FilledButton, '연결 끊기'));
        await tester.pumpAndSettle();
        expect(
          find.text('Mac에 연결할 수 없어 연결을 끊지 못했어요. 다시 시도해 주세요.'),
          findsOneWidget,
        );
        expect(find.textContaining('Mac의 기기 목록에 계속 표시'), findsOneWidget);
        expect(client.pairing, isNotNull);
        await tester.tap(find.text(action));
        await tester.pumpAndSettle();
        if (action == '취소') expect(client.pairing, isNotNull);
      }
      expect(find.text('Mac과 연결하기'), findsOneWidget);
    },
  );

  testWidgets(
    'pairing screen shows Korean retention options with 30 days preselected and submits pairing',
    (tester) async {
      final client = await _buildFakeClient();
      addTearDown(client.dispose);

      await tester.pumpWidget(
        MaterialApp(
          home: PairingScreen(
            apiClient: client,
            initialDeviceName: '내 iPhone',
            platformOverride: 'ios',
            onOpenQrScanner: (_) async => validLink,
          ),
        ),
      );

      expect(find.text('Mac과 연결하기'), findsOneWidget);
      expect(find.text('QR 코드 스캔'), findsOneWidget);
      expect(find.text('7일 동안 사용하지 않으면 해제'), findsOneWidget);
      expect(find.text('30일 동안 사용하지 않으면 해제'), findsOneWidget);
      expect(find.text('90일 동안 사용하지 않으면 해제'), findsOneWidget);
      expect(find.text('직접 연결을 끊을 때까지'), findsOneWidget);

      final radioGroup = tester.widget<RadioGroup<RetentionPolicy>>(
        find.byType(RadioGroup<RetentionPolicy>),
      );
      expect(radioGroup.groupValue, RetentionPolicy.idle30Days);

      // Scan populates the link field.
      await tester.tap(find.byKey(const Key('pairing_qr_scan_button')));
      await tester.pumpAndSettle();

      final connectButton = find.byKey(const Key('pairing_connect_button'));
      await tester.scrollUntilVisible(
        connectButton,
        200,
        scrollable: find.byType(Scrollable).first,
      );
      await tester.tap(connectButton);
      await tester.pumpAndSettle();

      expect(client.lastSubmission, isNotNull);
      expect(client.lastSubmission!.deviceName, '내 iPhone');
      expect(client.lastSubmission!.retention, RetentionPolicy.idle30Days);
      expect(client.phase, BridgeConnectionPhase.paired);
    },
  );

  testWidgets(
    'pairing screen shows Korean validation error on malformed link and allows retention change',
    (tester) async {
      final client = await _buildFakeClient();
      addTearDown(client.dispose);

      await tester.pumpWidget(
        MaterialApp(
          home: PairingScreen(
            apiClient: client,
            initialDeviceName: 'Pixel',
            platformOverride: 'android',
          ),
        ),
      );

      await tester.enterText(
        find.byKey(const Key('pairing_link_field')),
        'https://wrong.example.com',
      );
      final scrollable = find.byType(Scrollable).first;
      final foreverOption = find.text('직접 연결을 끊을 때까지');
      await tester.scrollUntilVisible(
        foreverOption,
        150,
        scrollable: scrollable,
      );
      await tester.tap(foreverOption);
      await tester.pumpAndSettle();

      final connectButton = find.byKey(const Key('pairing_connect_button'));
      await tester.scrollUntilVisible(
        connectButton,
        200,
        scrollable: scrollable,
      );
      await tester.tap(connectButton);
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('pairing_error_text')), findsOneWidget);
      expect(client.lastSubmission, isNull);

      final linkField = find.byKey(const Key('pairing_link_field'));
      await tester.scrollUntilVisible(linkField, -200, scrollable: scrollable);
      await tester.enterText(linkField, validLink);
      await tester.scrollUntilVisible(
        connectButton,
        200,
        scrollable: scrollable,
      );
      await tester.tap(connectButton);
      await tester.pumpAndSettle();

      expect(client.lastSubmission?.retention, RetentionPolicy.forever);
    },
  );

  testWidgets(
    'devices screen marks current device with 이 기기 and confirms before disconnecting',
    (tester) async {
      final devices = <DeviceInfo>[
        DeviceInfo(
          id: 'dev_self',
          name: '내 iPhone',
          platform: 'ios',
          createdAt: DateTime.utc(2026, 12, 20),
          lastSeenAt: DateTime.utc(2026, 12, 25, 9, 0),
          retention: RetentionPolicy.idle30Days,
          current: true,
        ),
        DeviceInfo(
          id: 'dev_other',
          name: 'Pixel',
          platform: 'android',
          createdAt: DateTime.utc(2026, 12, 21),
          lastSeenAt: DateTime.utc(2026, 12, 25, 8, 0),
          retention: RetentionPolicy.forever,
          current: false,
        ),
      ];
      final client = await _buildFakeClient(
        initialPhase: BridgeConnectionPhase.paired,
        devices: devices,
      );
      addTearDown(client.dispose);

      await tester.pumpWidget(
        MaterialApp(home: DevicesScreen(apiClient: client)),
      );
      await tester.pumpAndSettle();

      expect(find.text('내 iPhone'), findsOneWidget);
      expect(find.text('Pixel'), findsOneWidget);
      expect(find.text('이 기기'), findsOneWidget);
      expect(find.text('연결 끊기'), findsNWidgets(2));

      // Disconnect the other device via confirmation dialog.
      await tester.tap(find.byKey(const Key('disconnect_device_dev_other')));
      await tester.pumpAndSettle();

      expect(find.text('"Pixel" 기기의 연결을 끊을까요?'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, '연결 끊기'));
      await tester.pumpAndSettle();

      expect(client.revokedIds, <String>['dev_other']);
      expect(find.text('Pixel'), findsNothing);
    },
  );

  testWidgets(
    'settings screen persists voice preferences in SharedPreferences and routes app root on disconnect',
    (tester) async {
      const record = PairingRecord(
        deviceId: 'dev_self',
        pairingId: 'pair_self',
        hosts: <String>['100.104.202.112'],
        port: 7414,
        fingerprint: validFp,
        macName: 'MacBook Pro',
        retention: RetentionPolicy.idle30Days,
      );
      final client = await _buildFakeClient(
        initialPhase: BridgeConnectionPhase.paired,
        initialPairing: record,
      );
      addTearDown(client.dispose);

      await tester.pumpWidget(Name14App(apiClient: client));
      await tester.pumpAndSettle();

      expect(find.text('아직 대화가 없습니다.'), findsOneWidget);

      await tester.tap(find.byTooltip('설정'));
      await tester.pumpAndSettle();

      expect(find.text('답장 소리 내어 읽기'), findsOneWidget);
      expect(find.text('말을 멈추면 자동으로 보내기'), findsOneWidget);

      await tester.tap(find.byKey(const Key('settings_read_aloud_switch')));
      await tester.pumpAndSettle();
      expect(client.settingsStore.load().readRepliesAloud, isFalse);

      // Disconnect self returns to pairing screen.
      await tester.tap(find.byKey(const Key('settings_disconnect_self_tile')));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(FilledButton, '연결 끊기'));
      await tester.pumpAndSettle();

      expect(client.phase, BridgeConnectionPhase.unpaired);
      expect(find.text('Mac과 연결하기'), findsOneWidget);
    },
  );
}
