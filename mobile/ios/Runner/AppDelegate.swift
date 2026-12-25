import Flutter
import UIKit
import UserNotifications

/// Hands APNs tokens and notification taps to Dart (`MethodChannelIosPushPlatformDriver`).
/// Whatever arrives before Dart calls `initialize` is kept and delivered then.
///
/// A push that `PushPairing` cannot read is not shown while the app is open, and its tap is ignored.
/// `NotificationService` handles the other times.
final class PushNotificationBridge {
  private var channel: FlutterMethodChannel?
  private var dartReady = false
  private var token: String?
  private var pendingTap: [String: Any]?
  private let pairing = PushPairing()

  func attach(messenger: FlutterBinaryMessenger) {
    let channel = FlutterMethodChannel(name: "com.sleepycroc.name14/push", binaryMessenger: messenger)
    channel.setMethodCallHandler { [weak self] call, result in
      switch call.method {
      case "initialize":
        self?.dartReady = true
        self?.flush()
        result(nil)
      case "requestPermission":
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { _, error in
          DispatchQueue.main.async {
            result(error.map { FlutterError(code: "permission", message: $0.localizedDescription, details: nil) })
          }
        }
      case "register":
        let arguments = call.arguments as! [String: Any]
        do {
          try self?.register(
            pairing: arguments["pairing"] as! String,
            key: (arguments["key"] as? String).flatMap { Data(base64Encoded: $0) })
          result(nil)
        } catch {
          result(FlutterError(code: "keychain", message: error.localizedDescription, details: nil))
        }
      case "stop":
        self?.stop()
        result(nil)
      default:
        result(FlutterMethodNotImplemented)
      }
    }
    self.channel = channel
  }

  private func register(pairing: String, key: Data?) throws {
    try self.pairing.set(pairing: pairing, key: key)
    UIApplication.shared.registerForRemoteNotifications()
  }

  private func stop() {
    do {
      try pairing.clear()
    } catch {
      // Without a current pairing the key is never used, and the next pairing replaces it.
      NSLog("name14: push key not deleted: %@", error.localizedDescription)
    }
    token = nil
    pendingTap = nil
    UIApplication.shared.unregisterForRemoteNotifications()
    UNUserNotificationCenter.current().removeAllDeliveredNotifications()
  }

  func received(deviceToken: Data) {
    token = deviceToken.map { String(format: "%02x", $0) }.joined()
    flush()
  }

  func accepts(_ notification: UNNotification) -> Bool {
    pairing.read(notification.request.content.userInfo) != .foreign
  }

  func tapped(_ notification: UNNotification) {
    guard case .opened(let push) = pairing.read(notification.request.content.userInfo),
      let current = pairing.current
    else { return }
    pendingTap = [
      "pairing": current, "app": push.app, "space": push.space, "thread": push.thread, "seq": push.seq,
    ]
    flush()
  }

  private func flush() {
    guard dartReady, let channel else { return }
    if let token {
      channel.invokeMethod("onToken", arguments: token)
      self.token = nil
    }
    if let pendingTap {
      channel.invokeMethod("onNotificationTap", arguments: pendingTap)
      self.pendingTap = nil
    }
  }
}

@main
@objc class AppDelegate: FlutterAppDelegate, FlutterImplicitEngineDelegate {
  private let push = PushNotificationBridge()

  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    // Set before launch ends, so iOS also reports the tap that launched the app.
    UNUserNotificationCenter.current().delegate = self
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }

  func didInitializeImplicitFlutterEngine(_ engineBridge: FlutterImplicitEngineBridge) {
    GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)
    if let registrar = engineBridge.pluginRegistry.registrar(forPlugin: "Name14Push") {
      push.attach(messenger: registrar.messenger())
    }
  }

  override func application(
    _ application: UIApplication,
    didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data
  ) {
    push.received(deviceToken: deviceToken)
    super.application(application, didRegisterForRemoteNotificationsWithDeviceToken: deviceToken)
  }

  override func application(
    _ application: UIApplication,
    didFailToRegisterForRemoteNotificationsWithError error: Error
  ) {
    // Expected on a build without the push entitlement; the app works without a token.
    NSLog("name14: no APNs token: %@", error.localizedDescription)
    super.application(application, didFailToRegisterForRemoteNotificationsWithError: error)
  }

  override func userNotificationCenter(
    _ center: UNUserNotificationCenter,
    willPresent notification: UNNotification,
    withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
  ) {
    completionHandler(push.accepts(notification) ? [.banner, .list, .sound] : [])
  }

  override func userNotificationCenter(
    _ center: UNUserNotificationCenter,
    didReceive response: UNNotificationResponse,
    withCompletionHandler completionHandler: @escaping () -> Void
  ) {
    push.tapped(response.notification)
    completionHandler()
  }
}
