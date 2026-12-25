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
  PlatformComposerFilePicker([ImagePicker? imagePicker])
    : _imagePicker = imagePicker ?? ImagePicker();

  final ImagePicker _imagePicker;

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

  @override
  Future<List<PickedLocalFile>> pickPhotos() async {
    final picked = await _imagePicker.pickMultiImage();
    if (picked.isEmpty) return const <PickedLocalFile>[];
    final results = <PickedLocalFile>[];
    for (final xfile in picked) {
      final bytes = await xfile.readAsBytes();
      final name = xfile.name.trim().isEmpty ? 'photo.jpg' : xfile.name.trim();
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
