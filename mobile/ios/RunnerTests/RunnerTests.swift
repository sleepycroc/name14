import Foundation
import Testing
import UserNotifications

@testable import Runner

struct PushPairingTests {
  private let pairing: PushPairing

  init() {
    pairing = PushPairing(defaults: UserDefaults(suiteName: UUID().uuidString))
  }

  private func push(pairing: Any?) -> UNNotificationContent {
    var name14: [String: Any] = ["app": "dori-dock", "space": "work", "thread": "4F0C2B9A", "seq": 42]
    name14["pairing"] = pairing
    let content = UNMutableNotificationContent()
    content.title = "Dori"
    content.body = "secret"
    content.sound = .default
    content.userInfo = ["name14": name14]
    return content
  }

  @Test func showsAPushOfTheCurrentPairingUnchanged() {
    pairing.set("mine")
    let visible = pairing.visibleContent(of: push(pairing: "mine"))
    #expect(visible.title == "Dori")
    #expect(visible.body == "secret")
    #expect(visible.sound != nil)
    #expect(pairing.route(in: visible.userInfo)?["thread"] as? String == "4F0C2B9A")
  }

  @Test(arguments: ["other", "", nil] as [String?])
  func hidesAnyOtherPush(named: String?) {
    pairing.set("mine")
    expectHidden(push(pairing: named))
  }

  @Test func hidesAPushWithoutThreadData() {
    pairing.set("mine")
    let content = UNMutableNotificationContent()
    content.body = "secret"
    expectHidden(content)
  }

  @Test func hidesEveryPushOnceUnpaired() {
    pairing.set("mine")
    pairing.set(nil)
    expectHidden(push(pairing: "mine"))
    expectHidden(push(pairing: nil))
  }

  private func expectHidden(_ content: UNNotificationContent) {
    let visible = pairing.visibleContent(of: content)
    #expect(visible.title.isEmpty)
    #expect(visible.subtitle.isEmpty)
    #expect(visible.body == PushPairing.hiddenBody)
    #expect(visible.interruptionLevel == .passive)
    #expect(visible.sound == nil)
    #expect(visible.userInfo.isEmpty)
    #expect(pairing.route(in: content.userInfo) == nil)
  }
}
