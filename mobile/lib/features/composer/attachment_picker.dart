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
      'avif' => 'image/avif',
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
    r'^(\d+|image_picker(_[^.]*)?)?(\.[^.]*)?$',
  );

  /// What the Mac refuses in a file name: separators and control characters.
  static final RegExp _forbiddenInName = RegExp(
    r'[/\\\x00-\x1f\x7f-\x9f]',
  );

  static String _cleanName(String name) =>
      name.trim().replaceAll(_forbiddenInName, '_');

  /// The extension of the image format [bytes] start with, or null.
  static String? _imageExtension(Uint8List bytes) {
    final head = String.fromCharCodes(bytes.take(12));
    if (head.startsWith('\x89PNG')) return '.png';
    if (head.startsWith('\xFF\xD8\xFF')) return '.jpg';
    if (head.startsWith('GIF8')) return '.gif';
    if (head.startsWith('RIFF') && head.endsWith('WEBP')) return '.webp';
    if (head.length < 12 || head.substring(4, 8) != 'ftyp') return null;
    return switch (head.substring(8)) {
      'heic' || 'heix' || 'hevc' || 'hevx' => '.heic',
      'mif1' || 'msf1' => '.heif',
      'avif' || 'avis' => '.avif',
      _ => null,
    };
  }

  static String? _extensionForMimeType(String? mimeType) => switch (mimeType) {
    'image/jpeg' => '.jpg',
    'image/png' => '.png',
    'image/gif' => '.gif',
    'image/webp' => '.webp',
    'image/heic' => '.heic',
    'image/heif' => '.heif',
    'image/avif' => '.avif',
    _ => null,
  };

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
      var name = _cleanName(xfile.name);
      var mimeType = inferMimeType(name, hint: xfile.mimeType);
      final generated = _generatedPhotoName.firstMatch(name);
      if (generated != null) {
        final extension =
            _imageExtension(bytes) ??
            _extensionForMimeType(xfile.mimeType) ??
            generated.group(3) ??
            '';
        name = _photoName(pickedAt, ++named, extension);
        mimeType = inferMimeType(name);
      }
      results.add(
        PickedLocalFile(
          name: name,
          bytes: bytes,
          mimeType: mimeType,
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
      final name = file.name.trim().isEmpty
          ? 'attachment.bin'
          : _cleanName(file.name);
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
