import 'dart:async';
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../../core/api_client.dart';
import '../../core/chat_models.dart';
import '../../core/pairing_state.dart';

class NumberedFileSegment {
  const NumberedFileSegment({
    required this.blob,
    required this.kind,
    required this.token,
  });

  final BlobMetadata blob;
  final ChatAttachmentKind kind;
  final String token;
}

class FileSegmentView extends StatelessWidget {
  const FileSegmentView({
    super.key,
    required this.numbered,
    required this.apiClient,
    required this.chipBackground,
    required this.chipForeground,
    required this.onTap,
  });

  final NumberedFileSegment numbered;
  final BridgeApiClient apiClient;
  final Color chipBackground;
  final Color chipForeground;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final icon = switch (numbered.kind) {
      ChatAttachmentKind.image => Icons.image_outlined,
      ChatAttachmentKind.video => Icons.videocam_outlined,
      ChatAttachmentKind.file => Icons.attach_file,
    };

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (numbered.kind == ChatAttachmentKind.image) ...[
          GestureDetector(
            key: Key('image_thumbnail_${numbered.blob.sha256}'),
            onTap: onTap,
            child: ClipRRect(
              borderRadius: BorderRadius.circular(10),
              child: _InlineBlobImageThumbnail(
                apiClient: apiClient,
                blob: numbered.blob,
              ),
            ),
          ),
          const SizedBox(height: 6),
        ],
        Material(
          color: chipBackground,
          borderRadius: BorderRadius.circular(8),
          child: InkWell(
            key: Key('file_token_${numbered.blob.sha256}'),
            borderRadius: BorderRadius.circular(8),
            onTap: onTap,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(icon, size: 16, color: chipForeground),
                  const SizedBox(width: 6),
                  Flexible(
                    child: Text(
                      '${numbered.token} ${numbered.blob.name}',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: theme.textTheme.labelMedium?.copyWith(
                        color: chipForeground,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ],
    );
  }
}

class _InlineBlobImageThumbnail extends StatefulWidget {
  const _InlineBlobImageThumbnail({
    required this.apiClient,
    required this.blob,
  });

  final BridgeApiClient apiClient;
  final BlobMetadata blob;

  @override
  State<_InlineBlobImageThumbnail> createState() =>
      _InlineBlobImageThumbnailState();
}

class _InlineBlobImageThumbnailState extends State<_InlineBlobImageThumbnail> {
  static final Map<String, Uint8List> _memoryCache = <String, Uint8List>{};

  Uint8List? _bytes;
  bool _failed = false;

  @override
  void initState() {
    super.initState();
    final cached = _memoryCache[widget.blob.sha256];
    if (cached != null) {
      _bytes = cached;
    } else {
      unawaited(_load());
    }
  }

  @override
  void didUpdateWidget(covariant _InlineBlobImageThumbnail oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.blob.sha256 != widget.blob.sha256) {
      final cached = _memoryCache[widget.blob.sha256];
      setState(() {
        _bytes = cached;
        _failed = false;
      });
      if (cached == null) {
        unawaited(_load());
      }
    }
  }

  Future<void> _load() async {
    try {
      final data = await widget.apiClient.downloadBlobBytes(widget.blob.sha256);
      _memoryCache[widget.blob.sha256] = data;
      if (mounted) {
        setState(() {
          _bytes = data;
        });
      }
    } on Object {
      if (mounted) {
        setState(() {
          _failed = true;
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final data = _bytes;
    if (data != null) {
      return Image.memory(
        data,
        width: 220,
        height: 140,
        fit: BoxFit.cover,
        errorBuilder: (_, _, _) =>
            _placeholder(scheme, Icons.broken_image_outlined),
      );
    }
    if (_failed) {
      return _placeholder(scheme, Icons.image_not_supported_outlined);
    }
    return Container(
      width: 220,
      height: 140,
      color: scheme.surfaceContainerHighest,
      alignment: Alignment.center,
      child: const SizedBox(
        width: 20,
        height: 20,
        child: CircularProgressIndicator(strokeWidth: 2),
      ),
    );
  }

  Widget _placeholder(ColorScheme scheme, IconData icon) {
    return Container(
      width: 220,
      height: 100,
      color: scheme.surfaceContainerHighest,
      alignment: Alignment.center,
      child: Icon(icon, color: scheme.onSurfaceVariant),
    );
  }
}
