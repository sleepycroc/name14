// allow: SIZE_OK — complete chat@1 wire data models, exhaustive segment and evidence variants, and JSON parsers
import 'pairing_state.dart';

const String doriDockAppId = 'dori-dock';

class ChatSpace {
  const ChatSpace({
    required this.id,
    required this.name,
    required this.selected,
  });

  final String id;
  final String name;
  final bool selected;

  factory ChatSpace.fromJson(Map<String, dynamic> json) {
    return ChatSpace(
      id: json['id'] as String,
      name: json['name'] as String,
      selected: json['selected'] as bool,
    );
  }
}

enum ChatThreadStatus {
  working,
  waiting,
  done;

  String get koreanLabel => switch (this) {
    ChatThreadStatus.working => '진행 중',
    ChatThreadStatus.waiting => '대기',
    ChatThreadStatus.done => '완료',
  };

  static ChatThreadStatus fromWire(String raw) => switch (raw) {
    'working' => ChatThreadStatus.working,
    'waiting' => ChatThreadStatus.waiting,
    'done' => ChatThreadStatus.done,
    final other => throw FormatException('Unknown thread status: $other'),
  };

  String get wireValue => switch (this) {
    ChatThreadStatus.working => 'working',
    ChatThreadStatus.waiting => 'waiting',
    ChatThreadStatus.done => 'done',
  };
}

class ChatThread {
  const ChatThread({
    required this.id,
    required this.title,
    required this.displayTitle,
    required this.status,
    required this.createdAt,
    required this.updatedAt,
    required this.finishedAt,
    required this.lastSeenAt,
    required this.laneKey,
    required this.laneStatus,
    required this.unseenDone,
  });

  final String id;
  final String? title;
  final String displayTitle;
  final ChatThreadStatus status;
  final DateTime createdAt;
  final DateTime updatedAt;
  final DateTime? finishedAt;
  final DateTime? lastSeenAt;
  final String? laneKey;
  final String? laneStatus;
  final bool unseenDone;

  factory ChatThread.fromJson(Map<String, dynamic> json) {
    return ChatThread(
      id: json['id'] as String,
      title: json['title'] as String?,
      displayTitle: json['displayTitle'] as String,
      status: ChatThreadStatus.fromWire(json['status'] as String),
      createdAt: DateTime.parse(json['createdAt'] as String),
      updatedAt: DateTime.parse(json['updatedAt'] as String),
      finishedAt: json['finishedAt'] == null
          ? null
          : DateTime.parse(json['finishedAt'] as String),
      lastSeenAt: json['lastSeenAt'] == null
          ? null
          : DateTime.parse(json['lastSeenAt'] as String),
      laneKey: json['laneKey'] as String?,
      laneStatus: json['laneStatus'] as String?,
      unseenDone: json['unseenDone'] as bool,
    );
  }

  Map<String, dynamic> toJson() => <String, dynamic>{
    'id': id,
    'title': title,
    'displayTitle': displayTitle,
    'status': status.wireValue,
    'createdAt': createdAt.toUtc().toIso8601String(),
    'updatedAt': updatedAt.toUtc().toIso8601String(),
    'finishedAt': finishedAt?.toUtc().toIso8601String(),
    'lastSeenAt': lastSeenAt?.toUtc().toIso8601String(),
    'laneKey': laneKey,
    'laneStatus': laneStatus,
    'unseenDone': unseenDone,
  };
}

enum ChatMessageRole {
  owner,
  dori,
  lane,
  system;

  static ChatMessageRole fromWire(String raw) => switch (raw) {
    'owner' => ChatMessageRole.owner,
    'dori' => ChatMessageRole.dori,
    'lane' => ChatMessageRole.lane,
    'system' => ChatMessageRole.system,
    final other => throw FormatException('Unknown message role: $other'),
  };
}

enum ChatAttachmentKind {
  image,
  video,
  file;

  String get koreanPrefix => switch (this) {
    ChatAttachmentKind.image => '이미지',
    ChatAttachmentKind.video => '동영상',
    ChatAttachmentKind.file => '파일',
  };

  String tokenForIndex(int index) => '[$koreanPrefix$index]';

  static ChatAttachmentKind classify({
    required String mime,
    required String name,
  }) {
    final lowerMime = mime.toLowerCase().trim();
    if (lowerMime.startsWith('image/')) return ChatAttachmentKind.image;
    if (lowerMime.startsWith('video/')) return ChatAttachmentKind.video;

    final dot = name.lastIndexOf('.');
    final ext = dot >= 0 ? name.substring(dot + 1).toLowerCase() : '';
    return switch (ext) {
      'png' ||
      'jpg' ||
      'jpeg' ||
      'gif' ||
      'webp' ||
      'heic' ||
      'heif' ||
      'bmp' ||
      'svg' => ChatAttachmentKind.image,
      'mp4' ||
      'mov' ||
      'm4v' ||
      'webm' ||
      'avi' ||
      'mkv' => ChatAttachmentKind.video,
      _ => ChatAttachmentKind.file,
    };
  }
}

sealed class ChatSegment {
  const ChatSegment();

  factory ChatSegment.fromJson(Map<String, dynamic> json) {
    return switch (json['type']) {
      'text' => TextChatSegment(json['text'] as String),
      'file' => FileChatSegment(
        BlobMetadata.fromJson(Map<String, dynamic>.from(json['blob'] as Map)),
      ),
      'missing_file' => MissingFileChatSegment(json['name'] as String),
      final other => throw FormatException('Unknown segment type: $other'),
    };
  }
}

final class TextChatSegment extends ChatSegment {
  const TextChatSegment(this.text);
  final String text;
}

final class FileChatSegment extends ChatSegment {
  const FileChatSegment(this.blob);
  final BlobMetadata blob;

  ChatAttachmentKind get kind =>
      ChatAttachmentKind.classify(mime: blob.mime, name: blob.name);
}

final class MissingFileChatSegment extends ChatSegment {
  const MissingFileChatSegment(this.name);
  final String name;
}

sealed class ChatEvidence {
  const ChatEvidence();

  factory ChatEvidence.fromJson(Map<String, dynamic> json) {
    return switch (json['type']) {
      'url' => UrlChatEvidence(json['url'] as String),
      'file' => FileChatEvidence(
        BlobMetadata.fromJson(Map<String, dynamic>.from(json['blob'] as Map)),
      ),
      'text' => TextChatEvidence(json['text'] as String),
      final other => throw FormatException('Unknown evidence type: $other'),
    };
  }
}

final class UrlChatEvidence extends ChatEvidence {
  const UrlChatEvidence(this.url);
  final String url;
}

final class FileChatEvidence extends ChatEvidence {
  const FileChatEvidence(this.blob);
  final BlobMetadata blob;
}

final class TextChatEvidence extends ChatEvidence {
  const TextChatEvidence(this.text);
  final String text;
}

class ChatMessage {
  const ChatMessage({
    required this.id,
    required this.role,
    required this.source,
    required this.createdAt,
    required this.laneKey,
    required this.segments,
    required this.evidence,
  });

  final String id;
  final ChatMessageRole role;
  final String source;
  final DateTime createdAt;
  final String? laneKey;
  final List<ChatSegment> segments;
  final List<ChatEvidence> evidence;

  String get plainText {
    final buffer = StringBuffer();
    for (final segment in segments) {
      if (segment is TextChatSegment) {
        buffer.write(segment.text);
      }
    }
    return buffer.toString().trim();
  }

  factory ChatMessage.fromJson(Map<String, dynamic> json) {
    final rawSegments = json['segments'] as List<dynamic>? ?? const <dynamic>[];
    final rawEvidence = json['evidence'] as List<dynamic>? ?? const <dynamic>[];
    return ChatMessage(
      id: json['id'] as String,
      role: ChatMessageRole.fromWire(json['role'] as String),
      source: json['source'] as String? ?? 'text',
      createdAt: DateTime.parse(json['createdAt'] as String),
      laneKey: json['laneKey'] as String?,
      segments: List<ChatSegment>.unmodifiable(
        rawSegments.map(
          (item) =>
              ChatSegment.fromJson(Map<String, dynamic>.from(item as Map)),
        ),
      ),
      evidence: List<ChatEvidence>.unmodifiable(
        rawEvidence.map(
          (item) =>
              ChatEvidence.fromJson(Map<String, dynamic>.from(item as Map)),
        ),
      ),
    );
  }
}

class ChatThreadDetail {
  const ChatThreadDetail({
    required this.thread,
    required this.messages,
    this.olderCursor,
  });

  final ChatThread thread;
  final List<ChatMessage> messages;

  /// The `before` parameter for the page of older messages, or null at the start of the thread.
  final String? olderCursor;

  factory ChatThreadDetail.fromJson(Map<String, dynamic> json) {
    final rawMessages = json['messages'] as List<dynamic>? ?? const <dynamic>[];
    return ChatThreadDetail(
      thread: ChatThread.fromJson(
        Map<String, dynamic>.from(json['thread'] as Map),
      ),
      messages: List<ChatMessage>.unmodifiable(
        rawMessages.map(
          (item) =>
              ChatMessage.fromJson(Map<String, dynamic>.from(item as Map)),
        ),
      ),
      olderCursor: json['hasMore'] == true ? json['before'] as String? : null,
    );
  }
}

class ChatSendResult {
  const ChatSendResult({
    required this.threadId,
    required this.messageId,
    required this.status,
  });

  final String threadId;
  final String messageId;
  final ChatThreadStatus status;

  factory ChatSendResult.fromJson(Map<String, dynamic> json) {
    return ChatSendResult(
      threadId: json['threadId'] as String,
      messageId: json['messageId'] as String,
      status: ChatThreadStatus.fromWire(json['status'] as String),
    );
  }
}
