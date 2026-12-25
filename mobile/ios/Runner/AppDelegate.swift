import Flutter
import UIKit
import UserNotifications

/// Hands APNs tokens and notification taps to Dart (`MethodChannelIosPushPlatformDriver`).
/// Whatever arrives before Dart calls `initialize` is kept and delivered then.
///
/// iOS shows a push without running the app, so a notification cannot be tagged with its pairing.
/// Its arrival time tells instead: only what arrived since the pairing began belongs to it.
final class PushNotificationBridge {
  private var channel: FlutterMethodChannel?
  private var dartReady = false
  private var token: String?
  private var pendingTap: [String: Any]?
  private let defaults = UserDefaults.standard
  private let pairingKey = "name14.push.pairing"
  private let pairedSinceKey = "name14.push.paired_since"

  var isPaired: Bool { defaults.string(forKey: pairingKey) != nil }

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
        self?.register(pairing: call.arguments as! String)
        result(nil)
      case "stop":
        self?.stop()
        result(nil)
      default:
        result(FlutterMethodNotImplemented)
      }
    }
    self.channel = channel
  }

  private func register(pairing: String) {
    if defaults.string(forKey: pairingKey) != pairing {
      defaults.set(pairing, forKey: pairingKey)
      defaults.set(Date(), forKey: pairedSinceKey)
    }
    UIApplication.shared.registerForRemoteNotifications()
  }

  private func stop() {
    defaults.removeObject(forKey: pairingKey)
    defaults.removeObject(forKey: pairedSinceKey)
    token = nil
    pendingTap = nil
    UIApplication.shared.unregisterForRemoteNotifications()
    UNUserNotificationCenter.current().removeAllDeliveredNotifications()
  }

  func received(deviceToken: Data) {
    token = deviceToken.map { String(format: "%02x", $0) }.joined()
    flush()
  }

  func tapped(_ notification: UNNotification) {
    guard let route = notification.request.content.userInfo["name14"],
      let pairing = defaults.string(forKey: pairingKey),
      let since = defaults.object(forKey: pairedSinceKey) as? Date,
      notification.date >= since
    else { return }
    pendingTap = ["name14": route, "pairing": pairing]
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
    completionHandler(push.isPaired ? [.banner, .list, .sound] : [])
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
