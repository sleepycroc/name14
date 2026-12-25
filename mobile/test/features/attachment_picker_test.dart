import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:image_picker/image_picker.dart';
import 'package:name14/features/composer/attachment_picker.dart';

class _FakeImagePicker extends ImagePicker {
  _FakeImagePicker(this.names);

  final List<String> names;

  @override
  Future<List<XFile>> pickMultiImage({
    double? maxWidth,
    double? maxHeight,
    int? imageQuality,
    int? limit,
    bool requestFullMetadata = true,
  }) async => <XFile>[
    for (final name in names)
      XFile.fromData(Uint8List.fromList(<int>[1]), path: '/cache/$name'),
  ];
}

Future<List<PickedLocalFile>> _pick(List<String> names) =>
    PlatformComposerFilePicker(
      imagePicker: _FakeImagePicker(names),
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

  test('photos named in one pick get different names', () async {
    final photos = await _pick(<String>['20.png', 'IMG_1.jpg', '21.png']);
    expect(photos.map((p) => p.name), <String>[
      '사진_20260102_030405.png',
      'IMG_1.jpg',
      '사진_20260102_030405_2.png',
    ]);
  });
}
