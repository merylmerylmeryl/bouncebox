import Foundation
import Security

/// Where the bucket settings are kept. The Keychain in the app, memory in the tests.
@MainActor
protocol SettingsStore: AnyObject {
    func load() -> BucketSettings?
    func save(_ settings: BucketSettings) throws
    func delete()
}

/// One Keychain item. Readable only while the phone is unlocked, never synced to iCloud, and
/// never restored to another device.
final class Keychain: SettingsStore {
    private let query: [CFString: Any]

    init(account: String = "bucket") {
        query = [
            kSecClass: kSecClassGenericPassword,
            kSecAttrService: "local.bouncebox.player",
            kSecAttrAccount: account,
        ]
    }

    func load() -> BucketSettings? {
        var result: CFTypeRef?
        let status = SecItemCopyMatching(query.merging([kSecReturnData: true]) { $1 } as CFDictionary, &result)
        guard status == errSecSuccess, let data = result as? Data else { return nil }
        return try? JSONDecoder().decode(BucketSettings.self, from: data)
    }

    func save(_ settings: BucketSettings) throws {
        let values: [CFString: Any] = [
            kSecValueData: try JSONEncoder().encode(settings),
            kSecAttrAccessible: kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
        ]
        var status = SecItemUpdate(query as CFDictionary, values as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(query.merging(values) { $1 } as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw Failure(status: status) }
    }

    func delete() {
        SecItemDelete(query as CFDictionary)
    }

    struct Failure: LocalizedError {
        let status: OSStatus
        var errorDescription: String? { "The Keychain refused to save the key (error \(status))." }
    }
}
