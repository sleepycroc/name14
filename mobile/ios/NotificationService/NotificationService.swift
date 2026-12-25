import UserNotifications

/// iOS runs this for every push with `mutable-content` before showing it, also when the app is
/// not running. It answers at once, so the system's time limit never applies.
final class NotificationService: UNNotificationServiceExtension {
  override func didReceive(
    _ request: UNNotificationRequest,
    withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void
  ) {
    contentHandler(PushPairing().visibleContent(of: request.content))
  }
}
