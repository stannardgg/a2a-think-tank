import Foundation

/// Abstraction over local file existence checks so detection logic stays 100% deterministic in tests.
public protocol FileExistenceChecking: Sendable {
    func fileExists(atAbsolutePath path: String) -> Bool
}

/// Bounded, TTL-based `stat` cache that skips potentially slow network mounts entirely.
public final class CachedFileExistenceChecker: FileExistenceChecking, @unchecked Sendable {
    public static let shared = CachedFileExistenceChecker()

    private struct Entry {
        let exists: Bool
        let expiresAt: Date
        let storedAt: Date
    }

    private let lock = NSLock()
    private var cache: [String: Entry] = [:]
    private let maxEntries: Int
    private let ttlSeconds: TimeInterval

    public init(maxEntries: Int = 2048, ttlSeconds: TimeInterval = 5.0) {
        self.maxEntries = max(1, maxEntries)
        self.ttlSeconds = max(0, ttlSeconds)
    }

    public func fileExists(atAbsolutePath path: String) -> Bool {
        // Never block the main thread on potentially slow mounted volumes.
        if path.hasPrefix("/Volumes/") || path.hasPrefix("/Network/") {
            return false
        }

        let now = Date()
        lock.lock()
        if let entry = cache[path], entry.expiresAt > now {
            lock.unlock()
            return entry.exists
        }
        lock.unlock()

        let exists = FileManager.default.fileExists(atPath: path)

        lock.lock()
        cache[path] = Entry(exists: exists, expiresAt: now.addingTimeInterval(ttlSeconds), storedAt: now)
        if cache.count > maxEntries {
            for (key, entry) in cache where entry.expiresAt <= now {
                cache.removeValue(forKey: key)
            }
            if cache.count > maxEntries {
                let overflow = cache.count - maxEntries
                let oldest = cache.sorted { $0.value.storedAt < $1.value.storedAt }.prefix(overflow)
                for (key, _) in oldest {
                    cache.removeValue(forKey: key)
                }
            }
        }
        lock.unlock()
        return exists
    }

    public func clear() {
        lock.lock()
        cache.removeAll(keepingCapacity: false)
        lock.unlock()
    }
}
