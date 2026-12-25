import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:image_picker/image_picker.dart';
import 'package:name14/features/composer/attachment_picker.dart';

class _FakeImagePicker extends ImagePicker {
  _FakeImagePicker(this.names, this.bytes, this.mimeType);

  final List<String> names;
  final List<int> bytes;
  final String? mimeType;

  @override
  Future<List<XFile>> pickMultiImage({
    double? maxWidth,
    double? maxHeight,
    int? imageQuality,
    int? limit,
    bool requestFullMetadata = true,
  }) async => <XFile>[
    for (final name in names)
      XFile.fromData(
        Uint8List.fromList(bytes),
        path: '/cache/$name',
        mimeType: mimeType,
      ),
  ];
}

Future<List<PickedLocalFile>> _pick(
  List<String> names, {
  List<int> bytes = const <int>[1],
  String? mimeType,
}) => PlatformComposerFilePicker(
  imagePicker: _FakeImagePicker(names, bytes, mimeType),
  now: () => DateTime(2026, 1, 2, 3, 4, 5),
).pickPhotos();

void main() {
  test('a photo keeps the original name the platform gives', () async {
    for (final name in <String>['IMG_0042.HEIC', '20261226_103000.jpg', '휴가.png']) {
      expect((await _pick(<String>[name])).single.name, name);
    }
  });

  test('a photo without an original name is named after the pick time', () async {
    for (final (name, expected) in <(String, String)>[
      ('20.png', '사진_20260102_030405.png'),
      ('image_picker_05C12326-6F9A-38516.jpg', '사진_20260102_030405.jpg'),
      ('image_picker.webp', '사진_20260102_030405.webp'),
    ]) {
      expect((await _pick(<String>[name])).single.name, expected);
    }
  });

  test('a generated name and type follow the format of the photo', () async {
    const ios = 'image_picker_05C12326-6F9A-38516';
    final heic = <int>[0, 0, 0, 24, ...'ftypheic'.codeUnits];
    final webp = <int>[...'RIFF'.codeUnits, 0, 0, 0, 0, ...'WEBP'.codeUnits];
    for (final (name, bytes, hint, extension, mimeType)
        in <(String, List<int>, String?, String, String)>[
          // The content decides, whatever the name or the platform says.
          ('$ios.jpg', <int>[0x89, 0x50, 0x4E, 0x47], null, '.png', 'image/png'),
          ('$ios.jpg', 'GIF89a'.codeUnits, 'image/jpeg', '.gif', 'image/gif'),
          ('20.jpg', heic, null, '.heic', 'image/heic'),
          ('20', webp, null, '.webp', 'image/webp'),
          ('$ios.png', <int>[0xFF, 0xD8, 0xFF], null, '.jpg', 'image/jpeg'),
          // Unknown content falls back to the platform's type, then the name.
          (ios, <int>[1], 'image/heif', '.heif', 'image/heif'),
          ('$ios.png', <int>[1], null, '.png', 'image/png'),
          ('$ios.gif', <int>[1], null, '.gif', 'image/gif'),
          (ios, <int>[1], null, '', 'application/octet-stream'),
        ]) {
      final photo = (await _pick(
        <String>[name],
        bytes: bytes,
        mimeType: hint,
      )).single;
      expect(photo.name, '사진_20260102_030405$extension');
      expect(photo.mimeType, mimeType);
    }
  });

  test('separators and control characters never reach the name', () async {
    final photo = (await _pick(<String>['album\\휴가\u0000\n\u0085.png'])).single;
    expect(photo.name, 'album_휴가___.png');
  });

  test('photos named in one pick get different names', () async {
    final photos = await _pick(<String>['20.png', 'IMG_1.jpg', '21.png']);
    expect(photos.map((p) => p.name), <String>[
      '사진_20260102_030405.png',
      'IMG_1.jpg',
      '사진_20260102_030405_2.png',
    ]);
  });
}
