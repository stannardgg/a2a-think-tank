import AppKit
import Foundation
import SwiftUI

/// Loads attachment images with the local Bearer token and caches decoded NSImages by
/// attachment ID. Decoding runs off the main actor so large screenshots never hitch scrolling.
final class AttachmentImageService: @unchecked Sendable {
    static let shared = AttachmentImageService()

    private let cache = NSCache<NSString, NSImage>()
    private let stateLock = NSLock()
    private var baseURL: URL?
    private var authToken: String = ""
    private var inFlight: [String: Task<NSImage?, Never>] = [:]

    private init() {
        cache.countLimit = 120
        cache.totalCostLimit = 80 * 1024 * 1024
    }

    func configure(baseURL: URL, authToken: String) {
        stateLock.withLock {
            self.baseURL = baseURL
            self.authToken = authToken
        }
    }

    func cachedImage(for attachmentID: String) -> NSImage? {
        cache.object(forKey: attachmentID as NSString)
    }

    /// Returns the decoded image for attachmentID, coalescing concurrent requests for the same ID.
    func image(for attachmentID: String) async -> NSImage? {
        if let cached = cachedImage(for: attachmentID) {
            return cached
        }
        enum Lookup {
            case existing(Task<NSImage?, Never>)
            case start(URL, String)
            case unavailable
        }
        let lookup: Lookup = stateLock.withLock {
            if let existing = inFlight[attachmentID] {
                return .existing(existing)
            }
            guard let base = baseURL else { return .unavailable }
            return .start(base, authToken)
        }
        let task: Task<NSImage?, Never>
        switch lookup {
        case .unavailable:
            return nil
        case .existing(let existing):
            return await existing.value
        case .start(let base, let token):
            let newTask = Task<NSImage?, Never> { [weak self] in
                await Self.fetchImage(baseURL: base, authToken: token, attachmentID: attachmentID, cache: self?.cache)
            }
            let inserted: Bool = stateLock.withLock {
                if inFlight[attachmentID] != nil { return false }
                inFlight[attachmentID] = newTask
                return true
            }
            if !inserted {
                // Another caller won the race; await its task instead.
                let winner: Task<NSImage?, Never>? = stateLock.withLock { inFlight[attachmentID] }
                return await (winner ?? newTask).value
            }
            task = newTask
        }

        let image = await task.value
        _ = stateLock.withLock {
            inFlight.removeValue(forKey: attachmentID)
        }
        return image
    }

    private static func fetchImage(baseURL: URL, authToken: String, attachmentID: String, cache: NSCache<NSString, NSImage>?) async -> NSImage? {
        let url = baseURL.appendingPathComponent("attachments/\(attachmentID)/content")
        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        if !authToken.isEmpty {
            request.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization")
        }
        request.cachePolicy = .returnCacheDataElseLoad
        do {
            let (data, response) = try await URLSession.shared.data(for: request)
            guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
                return nil
            }
            // Decode AppKit images off the main actor; NSImage(data:) can lazily decode on draw,
            // so force a bitmap representation to keep the first paint cheap.
            let image: NSImage? = await Task.detached(priority: .userInitiated) {
                guard let img = NSImage(data: data) else { return nil }
                if let rep = NSBitmapImageRep(data: data) {
                    img.addRepresentation(rep)
                }
                return img
            }.value
            if let image {
                cache?.setObject(image, forKey: attachmentID as NSString, cost: max(1, data.count))
            }
            return image
        } catch {
            return nil
        }
    }
}

@MainActor
final class AttachmentImageLoadState: ObservableObject {
    @Published var image: NSImage?
    @Published var isLoading: Bool = false
    @Published var didFail: Bool = false
}

/// Flicker-free attachment image view keyed by attachment ID (never by a token-bearing URL).
struct AttachmentImageView: View {
    let attachmentID: String
    var fallbackLabel: String = "图片"
    var maxWidth: CGFloat = 280
    var maxHeight: CGFloat = 220
    var fixedWidth: CGFloat?
    var fixedHeight: CGFloat?
    var cornerRadius: CGFloat = AppTheme.Radius.md
    var contentMode: ContentMode = .fit
    var showsFallbackLabel: Bool = true

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @StateObject private var loadState = AttachmentImageLoadState()

    private var image: NSImage? {
        loadState.image ?? AttachmentImageService.shared.cachedImage(for: attachmentID)
    }

    var body: some View {
        ZStack {
            if let img = image {
                Image(nsImage: img)
                    .resizable()
                    .aspectRatio(contentMode: contentMode)
                    .frame(width: fixedWidth, height: fixedHeight)
                    .frame(maxWidth: fixedWidth == nil ? maxWidth : nil, maxHeight: fixedHeight == nil ? maxHeight : nil)
                    .clipShape(RoundedRectangle(cornerRadius: cornerRadius))
                    .transition(.opacity)
            } else if loadState.isLoading {
                loadingPlaceholder
                    .transition(.opacity)
            } else if loadState.didFail {
                failedPlaceholder
                    .transition(.opacity)
            } else {
                loadingPlaceholder
                    .transition(.opacity)
            }
        }
        .animation(AppTheme.Motion.surfaceCrossfade(reduceMotion: reduceMotion), value: image != nil)
        .animation(AppTheme.Motion.state(reduceMotion: reduceMotion), value: loadState.didFail)
        .task(id: attachmentID) {
            if let cached = AttachmentImageService.shared.cachedImage(for: attachmentID) {
                loadState.isLoading = false
                loadState.didFail = false
                loadState.image = cached
                return
            }
            loadState.image = nil
            loadState.didFail = false
            loadState.isLoading = true
            let loaded = await AttachmentImageService.shared.image(for: attachmentID)
            guard !Task.isCancelled else { return }
            loadState.isLoading = false
            if let loaded {
                loadState.image = loaded
                loadState.didFail = false
            } else {
                loadState.didFail = true
            }
        }
    }

    @ViewBuilder
    private var loadingPlaceholder: some View {
        if let fixedWidth, let fixedHeight {
            ZStack {
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(AppTheme.subtleFill)
                RotatingArcSpinner(size: min(fixedWidth, fixedHeight) <= 28 ? 11 : 15, lineWidth: 1.6, tint: .secondary)
            }
            .frame(width: fixedWidth, height: fixedHeight)
        } else {
            VStack(spacing: 6) {
                RotatingArcSpinner(size: 16, lineWidth: 1.8, tint: .secondary)
                if showsFallbackLabel {
                    Text(fallbackLabel.isEmpty ? "加载图片…" : fallbackLabel)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            .frame(width: min(maxWidth, 160), height: min(maxHeight, 96))
            .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .strokeBorder(AppTheme.subtleBorder.opacity(0.65), lineWidth: 0.75)
            )
        }
    }

    @ViewBuilder
    private var failedPlaceholder: some View {
        if showsFallbackLabel {
            Label("图片加载失败", systemImage: "photo.badge.exclamationmark")
                .font(.caption)
                .foregroundStyle(.secondary)
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .background(AppTheme.subtleFill, in: RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                        .strokeBorder(AppTheme.subtleBorder, lineWidth: 0.75)
                )
        } else {
            Image(systemName: "photo")
                .font(.caption)
                .foregroundStyle(.secondary)
                .frame(width: fixedWidth, height: fixedHeight)
                .background(AppTheme.subtleFill)
                .clipShape(RoundedRectangle(cornerRadius: cornerRadius))
        }
    }
}
