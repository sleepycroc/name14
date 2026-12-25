import Foundation
import UserNotifications

/// The pairing whose pushes this phone accepts, shared by the app and its notification service
/// extension. Without one, for example after unpairing, every push is foreign.
struct PushPairing {
  static let appGroup = "group.com.sleepycroc.name14"
  static let hiddenBody = "다른 연결에서 온 알림을 숨겼어요."
  private static let key = "name14.push.pairing"

  private let defaults: UserDefaults?

  init(defaults: UserDefaults? = UserDefaults(suiteName: appGroup)) {
    self.defaults = defaults
  }

  var current: String? { defaults?.string(forKey: Self.key) }

  func set(_ pairing: String?) { defaults?.set(pairing, forKey: Self.key) }

  /// The thread data of a push sent to the current pairing, or nil for any other push.
  func route(in userInfo: [AnyHashable: Any]) -> [String: Any]? {
    guard let route = userInfo["name14"] as? [String: Any],
      let pairing = route["pairing"] as? String,
      pairing == current
    else { return nil }
    return route
  }

  /// What iOS may show for a push: all of it, or a silent notice when it is for another pairing.
  ///
  /// The notice must have text. Without the `com.apple.developer.usernotifications.filtering`
  /// entitlement, iOS answers empty content by showing the original push.
  func visibleContent(of content: UNNotificationContent) -> UNNotificationContent {
    if route(in: content.userInfo) != nil { return content }
    let notice = UNMutableNotificationContent()
    notice.body = Self.hiddenBody
    notice.interruptionLevel = .passive
    return notice
  }
}
