import 'dart:typed_data';

import 'package:file_picker/file_picker.dart';
import 'package:image_picker/image_picker.dart';

class PickedLocalFile {
  const PickedLocalFile({
    required this.name,
    required this.bytes,
    required this.mimeType,
  });

  final String name;
  final Uint8List bytes;
  final String mimeType;
}

abstract interface class ComposerFilePicker {
  Future<List<PickedLocalFile>> pickPhotos();
  Future<List<PickedLocalFile>> pickFiles();
}

class PlatformComposerFilePicker implements ComposerFilePicker {
  PlatformComposerFilePicker({
    ImagePicker? imagePicker,
    this._now = DateTime.now,
  }) : _imagePicker = imagePicker ?? ImagePicker();

  final ImagePicker _imagePicker;
  final DateTime Function() _now;

  static String inferMimeType(String filename, {String? hint}) {
    if (hint != null && hint.trim().isNotEmpty) {
      return hint.trim();
    }
    final dot = filename.lastIndexOf('.');
    final ext = dot >= 0 ? filename.substring(dot + 1).toLowerCase() : '';
    return switch (ext) {
      'png' => 'image/png',
      'jpg' || 'jpeg' => 'image/jpeg',
      'gif' => 'image/gif',
      'webp' => 'image/webp',
      'heic' => 'image/heic',
      'heif' => 'image/heif',
      'mp4' => 'video/mp4',
      'mov' => 'video/quicktime',
      'webm' => 'video/webm',
      'pdf' => 'application/pdf',
      'txt' || 'log' || 'md' => 'text/plain',
      'json' => 'application/json',
      'csv' => 'text/csv',
      'zip' => 'application/zip',
      _ => 'application/octet-stream',
    };
  }

  /// Names the platform made up: Android's photo picker gives a numeric ID, and
  /// image_picker uses its own name when it knows no other, as always on iOS.
  static final RegExp _generatedPhotoName = RegExp(
    r'^(\d+|image_picker(_.*)?)?(\.[^.]*)?$',
  );

  static String _photoName(DateTime pickedAt, int number, String extension) {
    String pad(int value) => value.toString().padLeft(2, '0');
    final date = '${pickedAt.year}${pad(pickedAt.month)}${pad(pickedAt.day)}';
    final time =
        '${pad(pickedAt.hour)}${pad(pickedAt.minute)}${pad(pickedAt.second)}';
    final suffix = number == 1 ? '' : '_$number';
    return '사진_${date}_$time$suffix$extension';
  }

  @override
  Future<List<PickedLocalFile>> pickPhotos() async {
    final picked = await _imagePicker.pickMultiImage();
    if (picked.isEmpty) return const <PickedLocalFile>[];
    final pickedAt = _now();
    var named = 0;
    final results = <PickedLocalFile>[];
    for (final xfile in picked) {
      final bytes = await xfile.readAsBytes();
      var name = xfile.name.trim();
      final generated = _generatedPhotoName.firstMatch(name);
      if (generated != null) {
        name = _photoName(pickedAt, ++named, generated.group(3) ?? '.jpg');
      }
      results.add(
        PickedLocalFile(
          name: name,
          bytes: bytes,
          mimeType: inferMimeType(name, hint: xfile.mimeType),
        ),
      );
    }
    return results;
  }

  @override
  Future<List<PickedLocalFile>> pickFiles() async {
    final files = await FilePicker.pickFiles();
    if (files.isEmpty) return const <PickedLocalFile>[];
    final results = <PickedLocalFile>[];
    for (final file in files) {
      final bytes = await file.readAsBytes();
      final name = file.name.trim().isEmpty ? 'attachment.bin' : file.name.trim();
      results.add(
        PickedLocalFile(
          name: name,
          bytes: bytes,
          mimeType: inferMimeType(name),
        ),
      );
    }
    return results;
  }
}
