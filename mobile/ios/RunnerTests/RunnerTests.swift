import CryptoKit
import Foundation
import Testing
import UserNotifications

@testable import Runner

private struct Vector: Decodable {
  let key: Data
  let pairing: String
  let sealed: String
  let content: PushContent

  static func load() throws -> Vector {
    let fixture = URL(fileURLWithPath: #filePath)
      .appendingPathComponent("../../../../proto/fixtures/push-sealed.json").standardizedFileURL
    return try JSONDecoder().decode(Vector.self, from: Data(contentsOf: fixture))
  }
}

final class PushPairingTests {
  private let vector: Vector
  private let pairing: PushPairing

  init() throws {
    let name = UUID().uuidString
    vector = try Vector.load()
    pairing = PushPairing(defaults: UserDefaults(suiteName: name), keychainService: name)
  }

  deinit { try? pairing.clear() }

  private func push(pairing: Any?, sealed: Any?) -> UNNotificationContent {
    let content = UNMutableNotificationContent()
    content.title = "Dori 작업 완료"
    content.sound = .default
    var name14: [String: Any] = [:]
    name14["pairing"] = pairing
    name14["sealed"] = sealed
    content.userInfo = ["name14": name14]
    return content
  }

  @Test func showsTheThreadOfAPushItCanDecrypt() throws {
    try pairing.set(pairing: vector.pairing, key: vector.key)
    let content = push(pairing: vector.pairing, sealed: vector.sealed)
    let visible = pairing.visibleContent(of: content)
    #expect(visible.title == "Dori 작업 완료")
    #expect(visible.body == vector.content.title)
    #expect(visible.sound != nil)
    #expect(pairing.read(visible.userInfo) == .opened(vector.content))
  }

  @Test func hidesAPushOfAnotherPairing() throws {
    try pairing.set(pairing: "other", key: vector.key)
    expectHidden(push(pairing: vector.pairing, sealed: vector.sealed))
    expectHidden(push(pairing: nil, sealed: vector.sealed))
    // The ciphertext is bound to the pairing it was made for.
    expectHidden(push(pairing: "other", sealed: vector.sealed))
  }

  @Test func hidesAPushItCannotDecrypt() throws {
    try pairing.set(pairing: vector.pairing, key: SymmetricKey(size: .bits256).withUnsafeBytes { Data($0) })
    expectHidden(push(pairing: vector.pairing, sealed: vector.sealed))
    try pairing.set(pairing: vector.pairing, key: nil)
    expectHidden(push(pairing: vector.pairing, sealed: vector.sealed))
  }

  @Test(arguments: [nil, "", "AAAA", "not base64"] as [String?])
  func hidesAMalformedPush(sealed: String?) throws {
    try pairing.set(pairing: vector.pairing, key: vector.key)
    expectHidden(push(pairing: vector.pairing, sealed: sealed))
  }

  @Test func showsTheGenericAlertToAPairingWithoutAKey() throws {
    try pairing.set(pairing: vector.pairing, key: nil)
    let content = push(pairing: vector.pairing, sealed: nil)
    #expect(pairing.read(content.userInfo) == .generic)
    let visible = pairing.visibleContent(of: content)
    #expect(visible.title == "Dori 작업 완료")
    #expect(visible.body.isEmpty)
  }

  @Test func hidesEveryPushOnceUnpaired() throws {
    try pairing.set(pairing: vector.pairing, key: vector.key)
    try pairing.clear()
    expectHidden(push(pairing: vector.pairing, sealed: vector.sealed))
    // Clearing also removed the key.
    try pairing.set(pairing: vector.pairing, key: nil)
    expectHidden(push(pairing: vector.pairing, sealed: vector.sealed))
  }

  private func expectHidden(_ content: UNNotificationContent) {
    let visible = pairing.visibleContent(of: content)
    #expect(visible.title.isEmpty)
    #expect(visible.subtitle.isEmpty)
    #expect(visible.body == PushPairing.hiddenBody)
    #expect(visible.interruptionLevel == .passive)
    #expect(visible.sound == nil)
    #expect(visible.userInfo.isEmpty)
    #expect(pairing.read(content.userInfo) == .foreign)
  }
}
