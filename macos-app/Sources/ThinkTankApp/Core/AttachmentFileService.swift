import Foundation

/// Downloads authenticated conversation attachments to a bounded local cache so non-image
/// attachment chips can be opened via the unified `ConversationLinkRouter`.
final class AttachmentFileService: @unchecked Sendable {
    static let shared = AttachmentFileService()

    enum ServiceError: LocalizedError, Sendable {
        case notConfigured
        case invalidResponse
        case httpStatus(Int)
        case emptyData

        var errorDescription: String? {
            switch self {
            case .notConfigured:
                return "本地服务尚未就绪，请稍后重试"
            case .invalidResponse:
                return "服务端返回了无效响应"
            case .httpStatus(let code):
                return "附件下载失败（HTTP \(code)）"
            case .emptyData:
                return "附件内容为空"
            }
        }
    }

    private let stateLock = NSLock()
    private var baseURL: URL?
    private var authToken: String = ""
    private var inFlight: [String: Task<URL, Error>] = [:]

    private static let maxCacheBytes: Int64 = 100 * 1024 * 1024

    private var cacheRoot: URL {
        let caches = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
        return caches
            .appendingPathComponent("ThinkTank", isDirectory: true)
            .appendingPathComponent("attachment-open", isDirectory: true)
    }

    private init() {}

    func configure(baseURL: URL, authToken: String) {
        stateLock.withLock {
            self.baseURL = baseURL
            self.authToken = authToken
        }
    }

    func localFileURL(for attachmentID: String, fileName: String?) async throws -> URL {
        let safeID = Self.sanitizeComponent(attachmentID, fallback: "attachment")
        let safeName = Self.sanitizeFileName(fileName)
        let root = cacheRoot
        let directory = root.appendingPathComponent(safeID, isDirectory: true)
        let targetURL = directory.appendingPathComponent(safeName, isDirectory: false)

        if Self.isUsableCachedFile(targetURL) {
            try? FileManager.default.setAttributes([.modificationDate: Date()], ofItemAtPath: targetURL.path)
            return targetURL
        }

        enum Lookup {
            case existing(Task<URL, Error>)
            case start(URL, String)
            case unavailable
        }

        let lookup: Lookup = stateLock.withLock {
            if let existing = inFlight[safeID] {
                return .existing(existing)
            }
            guard let base = baseURL else { return .unavailable }
            return .start(base, authToken)
        }

        let task: Task<URL, Error>
        let ownsTask: Bool
        switch lookup {
        case .unavailable:
            throw ServiceError.notConfigured
        case .existing(let existing):
            return try await existing.value
        case .start(let base, let token):
            let newTask = Task<URL, Error> {
                try await Self.download(
                    baseURL: base,
                    authToken: token,
                    attachmentID: attachmentID,
                    targetURL: targetURL,
                    cacheRoot: root
                )
            }
            let inserted: Bool = stateLock.withLock {
                if inFlight[safeID] != nil { return false }
                inFlight[safeID] = newTask
                return true
            }
            if !inserted {
                let winner: Task<URL, Error>? = stateLock.withLock { inFlight[safeID] }
                guard let winner else { return try await newTask.value }
                return try await winner.value
            }
            task = newTask
            ownsTask = true
        }

        do {
            let url = try await task.value
            if ownsTask {
                stateLock.withLock { _ = inFlight.removeValue(forKey: safeID) }
            }
            return url
        } catch {
            if ownsTask {
                stateLock.withLock { _ = inFlight.removeValue(forKey: safeID) }
            }
            throw error
        }
    }

    func clearCache() {
        let fileManager = FileManager.default
        let root = cacheRoot
        guard fileManager.fileExists(atPath: root.path) else { return }
        do {
            try fileManager.removeItem(at: root)
        } catch {
            // Best-effort cleanup: cache directory removal failures are non-fatal.
        }
    }

    // MARK: - Download

    private static func download(
        baseURL: URL,
        authToken: String,
        attachmentID: String,
        targetURL: URL,
        cacheRoot: URL
    ) async throws -> URL {
        let url = baseURL
            .appendingPathComponent("attachments", isDirectory: true)
            .appendingPathComponent(attachmentID, isDirectory: false)
            .appendingPathComponent("content", isDirectory: false)

        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        if !authToken.isEmpty {
            request.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization")
        }

        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw ServiceError.invalidResponse
        }
        guard (200..<300).contains(http.statusCode) else {
            throw ServiceError.httpStatus(http.statusCode)
        }
        guard !data.isEmpty else {
            throw ServiceError.emptyData
        }

        let fileManager = FileManager.default
        let directory = targetURL.deletingLastPathComponent()
        try fileManager.createDirectory(at: directory, withIntermediateDirectories: true)
        try data.write(to: targetURL, options: .atomic)
        pruneIfNeeded(cacheRoot: cacheRoot, keeping: targetURL)
        return targetURL
    }

    // MARK: - Cache helpers

    private static func isUsableCachedFile(_ url: URL) -> Bool {
        guard let attributes = try? FileManager.default.attributesOfItem(atPath: url.path),
              let type = attributes[.type] as? FileAttributeType,
              type == .typeRegular,
              let size = attributes[.size] as? NSNumber else {
            return false
        }
        return size.int64Value > 0
    }

    /// Removes the oldest files by modification date when the cache exceeds 100 MB, never
    /// deleting the file that was just written.
    private static func pruneIfNeeded(cacheRoot: URL, keeping keptURL: URL) {
        let fileManager = FileManager.default
        guard let enumerator = fileManager.enumerator(
            at: cacheRoot,
            includingPropertiesForKeys: [.isRegularFileKey, .fileSizeKey, .contentModificationDateKey],
            options: [.skipsHiddenFiles]
        ) else {
            return
        }

        var entries: [(url: URL, size: Int64, date: Date)] = []
        var totalSize: Int64 = 0
        for case let fileURL as URL in enumerator {
            guard let values = try? fileURL.resourceValues(forKeys: [.isRegularFileKey, .fileSizeKey, .contentModificationDateKey]),
                  values.isRegularFile == true else {
                continue
            }
            let size = Int64(values.fileSize ?? 0)
            totalSize += size
            entries.append((fileURL, size, values.contentModificationDate ?? .distantPast))
        }

        guard totalSize > Self.maxCacheBytes else { return }
        let keptPath = keptURL.standardizedFileURL.path
        for entry in entries.sorted(by: { $0.date < $1.date }) {
            if totalSize <= Self.maxCacheBytes { break }
            if entry.url.standardizedFileURL.path == keptPath { continue }
            try? fileManager.removeItem(at: entry.url)
            totalSize -= entry.size
        }
    }

    // MARK: - Filename sanitization

    /// Sanitizes a filename for local cache storage while preserving its extension and preventing
    /// path traversal (`/`, `\`, `:`, `..`, NUL and control characters are replaced).
    static func sanitizeFileName(_ rawName: String?) -> String {
        let trimmed = (rawName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "attachment" }
        var result = sanitizedCharacters(trimmed)
        while result.contains("..") {
            result = result.replacingOccurrences(of: "..", with: "_")
        }
        result = result.trimmingCharacters(in: CharacterSet(charactersIn: "."))
        if result.isEmpty { return "attachment" }
        return result
    }

    private static func sanitizeComponent(_ raw: String, fallback: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return fallback }
        var result = sanitizedCharacters(trimmed)
        while result.contains("..") {
            result = result.replacingOccurrences(of: "..", with: "_")
        }
        result = result.trimmingCharacters(in: CharacterSet(charactersIn: "."))
        return result.isEmpty ? fallback : result
    }

    private static func sanitizedCharacters(_ input: String) -> String {
        var output = ""
        output.reserveCapacity(input.count)
        for scalar in input.unicodeScalars {
            let value = scalar.value
            let isControl = value < 0x20 || value == 0x7F || (0x80...0x9F).contains(value)
            let isForbidden = scalar == "/" || scalar == "\\" || scalar == ":"
            if isControl || isForbidden {
                output.append("_")
            } else {
                output.unicodeScalars.append(scalar)
            }
        }
        return output
    }
}
