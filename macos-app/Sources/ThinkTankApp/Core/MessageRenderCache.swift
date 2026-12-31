import AppKit
import Foundation
import SwiftUI

// MARK: - Memory-Bounded Render & Parse Caches

private final class Box<T>: NSObject {
    let value: T
    init(_ value: T) { self.value = value }
}

/// Thread-safe, memory-pressure-aware caches for expensive per-message parsing and rendering:
/// - Block-level Markdown ASTs
/// - Inline Markdown AttributedStrings (including search highlights)
/// - Structured AgentMessageSummary extraction
///
/// Prevents historical message bubbles from re-parsing Markdown while
/// scrolling or while another message in the conversation is actively streaming.
final class MessageRenderCache: @unchecked Sendable {
    static let shared = MessageRenderCache()

    private let markdownBlocksCache = NSCache<NSString, Box<[MarkdownBlock]>>()
    private let inlineAttributedCache = NSCache<NSString, Box<AttributedString>>()
    private let codeHighlightCache = NSCache<NSString, Box<AttributedString>>()
    private let summaryCache = NSCache<NSString, Box<AgentMessageSummary>>()

    private init() {
        markdownBlocksCache.countLimit = 800
        markdownBlocksCache.totalCostLimit = 16 * 1024 * 1024

        inlineAttributedCache.countLimit = 2500
        inlineAttributedCache.totalCostLimit = 16 * 1024 * 1024

        codeHighlightCache.countLimit = 600
        codeHighlightCache.totalCostLimit = 12 * 1024 * 1024

        summaryCache.countLimit = 1000
        summaryCache.totalCostLimit = 8 * 1024 * 1024
    }

    func markdownBlocks(for text: String, cacheKey: String?) -> [MarkdownBlock] {
        let key: NSString
        if let cacheKey, !cacheKey.isEmpty {
            key = "\(cacheKey)|\(text.utf8.count)" as NSString
        } else {
            key = Self.contentFingerprintKey(prefix: "md", text: text, extra: "")
        }

        if let cached = markdownBlocksCache.object(forKey: key) {
            return cached.value
        }
        let parsed = MarkdownBlockParser.parse(text)
        markdownBlocksCache.setObject(Box(parsed), forKey: key, cost: max(1, text.utf8.count))
        return parsed
    }

    func inlineAttributedString(for text: String, highlightQuery: String) -> AttributedString {
        // Avoid bloating cache with huge single-line blobs (> 16KB).
        guard text.utf8.count <= 16_384 else {
            return MarkdownInlineRenderer.buildAttributedStringUncached(for: text, highlightQuery: highlightQuery)
        }
        let key = Self.contentFingerprintKey(prefix: "in", text: text, extra: highlightQuery)
        if let cached = inlineAttributedCache.object(forKey: key) {
            return cached.value
        }
        let built = MarkdownInlineRenderer.buildAttributedStringUncached(for: text, highlightQuery: highlightQuery)
        inlineAttributedCache.setObject(Box(built), forKey: key, cost: max(1, text.utf8.count))
        return built
    }

    func highlightedCode(for code: String, language: String?, highlightQuery: String) -> AttributedString {
        guard code.utf8.count <= 24_576 else {
            return CodeSyntaxHighlighter.buildPlainAttributedString(code: code, highlightQuery: highlightQuery)
        }
        let langKey = (language ?? "").lowercased()
        let key = Self.contentFingerprintKey(prefix: "cd", text: code, extra: "\(langKey)|\(highlightQuery)")
        if let cached = codeHighlightCache.object(forKey: key) {
            return cached.value
        }
        let built = CodeSyntaxHighlighter.highlight(code: code, language: language, highlightQuery: highlightQuery)
        codeHighlightCache.setObject(Box(built), forKey: key, cost: max(1, code.utf8.count))
        return built
    }

    func summary(for message: MessageModel) -> AgentMessageSummary {
        let key = "\(message.id)#\(message.contentVersion)#\(message.status)#\(message.displayText.utf8.count)" as NSString
        if let cached = summaryCache.object(forKey: key) {
            return cached.value
        }
        let built = AgentMessageSummary.build(from: message)
        summaryCache.setObject(Box(built), forKey: key, cost: max(1, message.displayText.utf8.count / 4))
        return built
    }

    func clearAll() {
        markdownBlocksCache.removeAllObjects()
        inlineAttributedCache.removeAllObjects()
        codeHighlightCache.removeAllObjects()
        summaryCache.removeAllObjects()
    }

    private static func contentFingerprintKey(prefix: String, text: String, extra: String) -> NSString {
        // For short strings use exact key; for longer strings combine length + FNV-1a 64-bit hash + head/tail.
        if text.utf8.count <= 192 {
            return "\(prefix)|\(extra)|\(text)" as NSString
        }
        var hash: UInt64 = 14695981039346656037
        for byte in text.utf8 {
            hash ^= UInt64(byte)
            hash = hash &* 1099511628211
        }
        let head = text.prefix(24)
        let tail = text.suffix(24)
        return "\(prefix)|\(extra)|\(text.utf8.count)|\(hash)|\(head)|\(tail)" as NSString
    }
}
