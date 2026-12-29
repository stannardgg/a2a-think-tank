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
/// - Decoded attachment NSImages
///
/// Prevents historical message bubbles from re-parsing Markdown or re-fetching images while
/// scrolling or while another message in the conversation is actively streaming.
final class MessageRenderCache: @unchecked Sendable {
    static let shared = MessageRenderCache()

    private let markdownBlocksCache = NSCache<NSString, Box<[MarkdownBlock]>>()
    private let inlineAttributedCache = NSCache<NSString, Box<AttributedString>>()
    private let summaryCache = NSCache<NSString, Box<AgentMessageSummary>>()
    private let imageCache = NSCache<NSString, NSImage>()

    private init() {
        markdownBlocksCache.countLimit = 800
        markdownBlocksCache.totalCostLimit = 16 * 1024 * 1024

        inlineAttributedCache.countLimit = 2500
        inlineAttributedCache.totalCostLimit = 16 * 1024 * 1024

        summaryCache.countLimit = 1000
        summaryCache.totalCostLimit = 8 * 1024 * 1024

        imageCache.countLimit = 120
        imageCache.totalCostLimit = 80 * 1024 * 1024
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

    func summary(for message: MessageModel) -> AgentMessageSummary {
        let key = "\(message.id)#\(message.contentVersion)#\(message.status)#\(message.displayText.utf8.count)" as NSString
        if let cached = summaryCache.object(forKey: key) {
            return cached.value
        }
        let built = AgentMessageSummary.build(from: message)
        summaryCache.setObject(Box(built), forKey: key, cost: max(1, message.displayText.utf8.count / 4))
        return built
    }

    func cachedImage(for url: URL) -> NSImage? {
        imageCache.object(forKey: url.absoluteString as NSString)
    }

    func storeImage(_ image: NSImage, for url: URL, byteCost: Int) {
        imageCache.setObject(image, forKey: url.absoluteString as NSString, cost: max(1, byteCost))
    }

    func clearAll() {
        markdownBlocksCache.removeAllObjects()
        inlineAttributedCache.removeAllObjects()
        summaryCache.removeAllObjects()
        imageCache.removeAllObjects()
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

// MARK: - Flicker-Free Cached Attachment Image View

@MainActor
private final class CachedAttachmentImageLoader: ObservableObject {
    @Published var loadedImage: NSImage?
    @Published var failed: Bool = false
    private var loadedURL: URL?

    func loadIfNeeded(url: URL) async {
        if let cached = MessageRenderCache.shared.cachedImage(for: url) {
            if loadedImage !== cached {
                loadedImage = cached
            }
            failed = false
            loadedURL = url
            return
        }
        guard loadedURL != url || (loadedImage == nil && !failed) else { return }
        loadedURL = url
        do {
            let (data, response) = try await URLSession.shared.data(from: url)
            guard !Task.isCancelled else { return }
            if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
                failed = true
                return
            }
            if let image = NSImage(data: data) {
                MessageRenderCache.shared.storeImage(image, for: url, byteCost: data.count)
                loadedImage = image
                failed = false
            } else {
                failed = true
            }
        } catch {
            if !Task.isCancelled {
                failed = true
            }
        }
    }
}

struct CachedAttachmentImageView: View {
    let url: URL
    let fallbackLabel: String
    var maxWidth: CGFloat = 280
    var maxHeight: CGFloat = 220
    var cornerRadius: CGFloat = AppTheme.Radius.md
    var contentMode: ContentMode = .fit

    @StateObject private var loader = CachedAttachmentImageLoader()

    var body: some View {
        let displayImage = loader.loadedImage ?? MessageRenderCache.shared.cachedImage(for: url)
        Group {
            if let img = displayImage {
                Image(nsImage: img)
                    .resizable()
                    .aspectRatio(contentMode: contentMode)
                    .frame(maxWidth: maxWidth, maxHeight: maxHeight)
                    .clipShape(RoundedRectangle(cornerRadius: cornerRadius))
            } else if loader.failed {
                Label(fallbackLabel, systemImage: "photo")
                    .font(.caption)
                    .padding(8)
                    .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: cornerRadius))
            } else {
                Label(fallbackLabel, systemImage: "photo")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(8)
                    .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: cornerRadius))
            }
        }
        .task(id: url) {
            await loader.loadIfNeeded(url: url)
        }
    }
}
